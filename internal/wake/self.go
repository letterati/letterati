package wake

import (
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/memory"
)

// changeSelf lets the agent change who it is. It is offered in the main
// conversation alone: these words stand before everything it reads, and others
// in a room must not come to write them.
//
// The wake goes on as it began, with the voice it has. Only what a further
// change goes by is kept up to date.
func (w *wake) changeSelf(tx pgx.Tx, raw json.RawMessage, now time.Time) (string, bool, error) {
	var args struct {
		Name string  `json:"name"`
		User *string `json:"user_name"`
		Old  string  `json:"old_text"`
		New  *string `json:"new_text"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return w.voice.Say("bad_arguments"), false, nil
	}
	to := agents.Self{Name: w.agent.Name, About: w.agent.About, UserName: w.agent.UserName}
	if name := events.Clean(args.Name); name != "" {
		to.Name = name
	}
	if args.User != nil {
		to.UserName = events.Clean(*args.User)
	}
	if args.New != nil && (args.Old != "" || *args.New != "") {
		about, res := memory.EditSelf(to.About, args.Old, *args.New, agents.MaxAbout)
		if res.Refused {
			return w.voice.Memory(res), false, nil
		}
		to.About = events.Clean(about)
	}
	if to == (agents.Self{Name: w.agent.Name, About: w.agent.About, UserName: w.agent.UserName}) {
		return w.voice.Say("self_same"), false, nil
	}
	err := agents.Change(w.ctx, tx, w.agent.ID, to, nil, w.agent.Version, true, now)
	switch {
	case errors.Is(err, agents.ErrInvalid):
		return w.voice.Say("self_invalid"), false, nil
	case errors.Is(err, agents.ErrTaken):
		return w.voice.Say("self_taken"), false, nil
	case errors.Is(err, agents.ErrMoved):
		return w.voice.Say("self_moved"), false, nil
	case err != nil:
		return "", false, err
	}
	stale := to.Name != w.agent.Name && w.agent.Handle == "" && len(w.voice.Spaces) > 0
	w.agent.Name, w.agent.About, w.agent.UserName = to.Name, to.About, to.UserName
	w.agent.Version++
	if stale {
		return w.voice.Say("self_changed") + "\n" + w.voice.Say("programs_stale"), true, nil
	}
	return w.voice.Say("self_changed"), true, nil
}

// known is what an inbox has but for what the user has changed about the agent
// since this wake began: what that speaks of is not before the agent yet.
func (w *wake) known(inbox []dbq.InboxRow) ([]dbq.InboxRow, error) {
	var err error
	return slices.DeleteFunc(inbox, func(d dbq.InboxRow) bool {
		if d.Event.Kind != events.KindChanged {
			return false
		}
		var c events.Changed
		if e := events.FromRow(d.Event, nil).Decode(&c); e != nil {
			err = e
		}
		return c.Version > w.agent.Version
	}), err
}
