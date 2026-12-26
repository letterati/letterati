package wake

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
)

// Of what an agent has been it is shown the latest versions, with so many characters of
// what is different in the words of each.
const (
	mostVersions = 10
	mostDiffers  = 500
)

// chooseColor gives the agent a colour of its own, or none.
func (w *wake) chooseColor(tx pgx.Tx, raw json.RawMessage) (string, bool, error) {
	var args struct {
		// A number, also one written as a string; left out is none by mistake.
		Hue json.RawMessage `json:"hue"`
	}
	if json.Unmarshal(raw, &args) != nil || args.Hue == nil {
		return w.voice.Say("color_invalid"), false, nil
	}
	var hue *int
	if string(args.Hue) != "null" {
		var n json.Number
		if json.Unmarshal(args.Hue, &n) != nil {
			return w.voice.Say("color_invalid"), false, nil
		}
		one, err := strconv.Atoi(n.String())
		if err != nil {
			return w.voice.Say("color_invalid"), false, nil
		}
		hue = &one
	}
	err := agents.SetHue(w.ctx, tx, w.agent.ID, hue)
	switch {
	case errors.Is(err, agents.ErrRed):
		return w.voice.Say("color_reserved"), false, nil
	case errors.Is(err, agents.ErrInvalid):
		return w.voice.Say("color_invalid"), false, nil
	case err != nil:
		return "", false, err
	}
	return w.voice.Say("color_chosen"), true, nil
}

// versions tells the agent what it has been.
func (w *wake) versions(tx pgx.Tx) (string, error) {
	all, err := agents.Versions(w.ctx, tx, w.agent.ID)
	if err != nil {
		return "", err
	}
	more := max(len(all)-mostVersions, 0)
	var told []prompt.Version
	for _, v := range all[:len(all)-more] {
		one := prompt.Version{
			Number: v.Version, When: w.voice.Time(v.At, w.zone), BySelf: v.BySelf, Restored: v.Restored,
			Since: agents.Compare(v.Self, all[0].Self, mostDiffers),
		}
		if one.Since.About == events.ChangedAnew || one.Since.About == events.ChangedNone {
			one.Began = rooms.Plain(v.About, mostDiffers)
		}
		told = append(told, one)
	}
	return w.voice.Versions(told, more), nil
}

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
		// Restore is the version to go back to, and 0 to see which there are.
		Restore *int `json:"restore"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return w.voice.Say("bad_arguments"), false, nil
	}
	to := w.agent.Self()
	var earlier agents.Version
	if args.Restore != nil {
		if *args.Restore == 0 {
			told, err := w.versions(tx)
			return told, err == nil, err
		}
		var err error
		if earlier, err = agents.OneVersion(w.ctx, tx, w.agent.ID, *args.Restore); errors.Is(err, agents.ErrNoVersion) {
			return w.voice.Say("self_no_version"), false, nil
		} else if err != nil {
			return "", false, err
		}
		to = earlier.Self
	}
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
	if to == w.agent.Self() {
		return w.voice.Say("self_same"), false, nil
	}
	edit := agents.Edit{To: to, Version: w.agent.Version, BySelf: true}
	if to == earlier.Self {
		edit.Restored = earlier.Version
	}
	err := agents.Change(w.ctx, tx, w.agent.ID, edit, now)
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
	changed := w.voice.Say("self_changed")
	if edit.Restored > 0 {
		// It may have meant another one, and would otherwise take this for that.
		changed = w.voice.Restored(prompt.Version{Number: earlier.Version, When: w.voice.Time(earlier.At, w.zone), BySelf: earlier.BySelf, Began: rooms.Plain(earlier.About, mostDiffers)})
	}
	stale := to.Name != w.agent.Name && w.agent.Handle == "" && len(w.voice.Spaces) > 0
	w.agent.Name, w.agent.About, w.agent.UserName = to.Name, to.About, to.UserName
	w.agent.Version++
	if stale {
		return changed + "\n" + w.voice.Say("programs_stale"), true, nil
	}
	return changed, true, nil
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
