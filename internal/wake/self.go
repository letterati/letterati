package wake

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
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

// noHue is what an agent writes for no colour, since null leaves it as it is.
const noHue = -1

// hueOf reads a hue as models write it: also as a string. It is not given when it is null,
// and not ok when it is none.
func hueOf(raw json.RawMessage) (hue int, given, ok bool) {
	if raw == nil || string(raw) == "null" {
		return 0, false, true
	}
	var n json.Number
	if json.Unmarshal(raw, &n) != nil {
		return 0, true, false
	}
	hue, err := strconv.Atoi(n.String())
	return hue, true, err == nil && hue >= noHue && hue <= agents.LastHue
}

// recolour gives the agent a colour of its own, or none.
func (w *wake) recolour(tx pgx.Tx, hue int) error {
	return agents.SetHue(w.ctx, tx, w.agent.ID, coloured(hue))
}

// coloured is a hue as it is kept: nil for none.
func coloured(hue int) *int {
	if hue == noHue {
		return nil
	}
	return &hue
}

// self tells the agent what it is now, but for the words on that, which it has before it.
func (w *wake) self(tx pgx.Tx) (string, bool, error) {
	q := dbq.New(tx)
	// The user may have given it another colour or avatar since this wake began.
	a, err := q.GetAgent(w.ctx, w.agent.ID)
	if err != nil {
		return "", false, err
	}
	avatars, err := q.Avatars(w.ctx, w.agent.ID)
	if err != nil {
		return "", false, err
	}
	out := prompt.Self{Handle: w.agent.Handle, Calls: w.agent.Calls(), Unsaid: w.agent.UserName == "", Avatar: len(avatars) > 0 && avatars[0].FileID != nil}
	if a.Hue != nil {
		hue := int(*a.Hue)
		out.Hue = &hue
	}
	if w.r.IM != nil {
		on, err := w.r.IM.Standing(w.ctx, tx, w.agent.ID)
		if err != nil {
			return "", false, err
		}
		for _, p := range on {
			var avatar *uuid.UUID
			if out.Avatar {
				avatar = avatars[0].FileID
			}
			out.Bots = append(out.Bots, bot(p, w.agent.Name, avatar))
		}
	}
	voice := w.voice
	voice.Name = w.agent.Name // which it may have changed in this wake
	return voice.SelfNow(out), true, nil
}

// bot says how far the agent's account on a platform is with its name and its avatar, which
// is nil where it has none.
func bot(p im.Platform, name string, avatar *uuid.UUID) prompt.Bot {
	a := p.Account
	out := prompt.Bot{
		Platform: p.Name, Called: a.Bot(), Name: prompt.Shown{Has: a.Name == name},
		// An organisation there may have a say in what an account shows.
		Reviewed: p.Name == "Feishu",
	}
	if a.Misnamed && !out.Name.Has {
		out.Name.Refused, out.Name.Detail = true, a.NameDetail
	}
	if avatar != nil {
		out.Avatar = &prompt.Shown{Has: a.AvatarGiven == *avatar}
		if a.AvatarBehind && !out.Avatar.Has {
			out.Avatar.Refused, out.Avatar.Detail = true, a.AvatarDetail
		}
	}
	return out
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
		Name string          `json:"name"`
		User *string         `json:"user_name"`
		Hue  json.RawMessage `json:"hue"`
		Old  string          `json:"old_text"`
		New  *string         `json:"new_text"`
		// Restore is the version to go back to, and 0 to see which there are.
		Restore *int `json:"restore"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return w.voice.Say("bad_arguments"), false, nil
	}
	hue, recolours, ok := hueOf(args.Hue)
	if !ok {
		return w.voice.Say("color_invalid"), false, nil
	}
	if events.Clean(args.Name) == "" && args.User == nil && !recolours && args.Old == "" && (args.New == nil || *args.New == "") && args.Restore == nil {
		return w.self(tx)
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
			return w.voice.NoVersion(*args.Restore), false, nil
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
		if recolours {
			return w.voice.Recoloured(coloured(hue)), true, w.recolour(tx, hue)
		}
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
		return w.voice.NameTaken(to.Name), false, nil
	case errors.Is(err, agents.ErrMoved):
		return w.voice.Say("self_moved"), false, nil
	case err != nil:
		return "", false, err
	}
	// Last, since a call that is refused changes nothing at all.
	if recolours {
		if err := w.recolour(tx, hue); err != nil {
			return "", false, err
		}
	}
	var back *prompt.Version
	if edit.Restored > 0 {
		// It may have meant another one, and would otherwise take this for that.
		back = &prompt.Version{Number: earlier.Version, When: w.voice.Time(earlier.At, w.zone), BySelf: earlier.BySelf, Began: rooms.Plain(earlier.About, mostDiffers)}
	}
	stale := to.Name != w.agent.Name && w.agent.Handle == "" && len(w.voice.Spaces) > 0
	w.agent.Name, w.agent.About, w.agent.UserName = to.Name, to.About, to.UserName
	w.agent.Version++
	return w.voice.SelfChanged(back, stale), true, nil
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
