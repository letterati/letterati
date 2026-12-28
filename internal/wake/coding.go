package wake

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/notation"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

// workplace is where a room could work, with what makes a coding agent one there if one
// is wanted, or no more than why it cannot.
type workplace struct {
	rooms.Place
	make    codingagent.Maker
	refused string
}

// toWork does those calls for which a machine is asked first: it brings a coding agent
// into a room that the agent opens, or into the one it is in, or says where a room
// works. It reports false when the call wants neither and is for run. The machine is
// asked without a transaction. That changes nothing there, so a core killed before the
// rest is written down has done none of it, and the agent is told that nothing was done.
func (w *wake) toWork(step int64, i int, c llm.ToolCall) (bool, error) {
	var a struct {
		Topic     string        `json:"topic"`
		With      texts         `json:"with"`
		Name      string        `json:"name"`
		Text      string        `json:"text"`
		Space     string        `json:"space"`
		Directory string        `json:"directory"`
		Room      notation.Text `json:"room"`
		Action    string        `json:"action"`
	}
	if json.Unmarshal(c.Args, &a) != nil {
		return false, nil
	}
	call := w.call(step, i)
	invite, change := c.Name == toolInvite, c.Name == toolChangeRoom
	if invite {
		a.With = texts{a.Name}
	}
	var vendor string
	alone := true
	if !change {
		var err error
		if vendor, alone, err = call.Brings(w.ctx, w.r.Pool, a.With); err != nil {
			return false, err
		}
	}
	if vendor != "" && !invite && !w.voice.MeetsCoders {
		return false, nil // it knows of none, and is told that there is no such agent
	}
	// Whoever names no place wants none, but for a coding agent.
	if vendor == "" && (invite || change && a.Action != roomPlace || !change && strings.TrimSpace(a.Space+a.Directory) == "") {
		return false, nil
	}
	text := events.Clean(a.Text)
	var at workplace
	var no *rooms.Result
	var placed rooms.Place
	var err error
	switch {
	case invite:
		if no, err = call.NoCoding(w.ctx, w.r.Pool); err == nil {
			placed, err = rooms.PlaceOf(w.ctx, w.r.Pool, w.agent.Conversation)
		}
	case change:
		// Before a machine is started for nothing.
		err = pgx.BeginFunc(w.ctx, w.r.Pool, func(tx pgx.Tx) (err error) {
			no, err = call.CanPlace(w.ctx, tx, string(a.Room))
			return err
		})
	}
	if err != nil {
		return true, err
	}
	switch {
	case no != nil:
		at.refused = w.voice.Room(*no)
	case vendor != "" && !alone:
		at.refused = w.voice.Say("coding_with_others")
	case !invite && !change && (text == "" || utf8.RuneCountInString(text) > maxSay):
		at.refused = w.voice.Say("room_empty")
	default:
		if at, err = w.workplace(vendor, a.Space, a.Directory, placed); err != nil {
			return true, err
		}
	}
	return true, w.answer(c, func(tx pgx.Tx, _ *timeline.Writer) (string, bool, error) {
		if at.refused != "" {
			return at.refused, false, nil
		}
		// The Space may have been taken back since, or be shared now. How the agent
		// has it at this moment says how the coding agent works there.
		q := dbq.New(tx)
		if err := q.LockInstallation(w.ctx); err != nil {
			return "", false, err
		}
		mode, err := q.HoldGrant(w.ctx, dbq.HoldGrantParams{SpaceID: at.Space, AgentID: w.agent.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return w.voice.Space(spacetools.Result{Say: "space_gone", Space: at.Name}), false, nil
		}
		if err != nil {
			return "", false, err
		}
		var coming rooms.Coming
		if vendor != "" {
			coming = at.make(w.ctx, mode == string(space.Exclusive))
		}
		var res rooms.Result
		switch {
		case invite:
			res, err = call.InviteCoding(w.ctx, tx, vendor, coming)
		case change:
			res, err = call.SetPlace(w.ctx, tx, string(a.Room), at.Place)
		case vendor != "":
			res, err = call.OpenCoding(w.ctx, tx, a.Topic, vendor, text, coming)
		default:
			call.Coding = w.voice.MeetsCoders
			res, err = call.Open(w.ctx, tx, a.Topic, a.With, text, at.Place)
		}
		return w.voice.Room(res), !res.Refused, err
	})
}

// workplace looks for the Space that is meant and the directory in it, and, with a
// vendor, whether its program can work there. What is not named is where the room works, if it
// has a place. It tells nothing of a Space that the agent does not have.
func (w *wake) workplace(vendor, name, directory string, placed rooms.Place) (workplace, error) {
	all, err := w.r.Coding.Spaces.As(w.agent.ID).Spaces(w.ctx)
	if err != nil {
		return workplace{}, err
	}
	has := make([]string, len(all))
	for i, s := range all {
		has[i] = spacetools.Called(s)
	}
	no := func(r spacetools.Result) (workplace, error) { return workplace{refused: w.voice.Space(r)}, nil }
	if len(has) == 0 {
		return workplace{refused: w.voice.Say("coding_nowhere")}, nil // they were taken back since it woke
	}
	name = strings.TrimSpace(name)
	if placed.Space != uuid.Nil {
		i := slices.IndexFunc(all, func(s space.Granted) bool { return s.ID == placed.Space })
		if i < 0 {
			return workplace{refused: w.voice.Room(rooms.Result{Say: "room_placed_elsewhere", Refused: true})}, nil
		}
		name = cmp.Or(name, has[i])
		if strings.TrimSpace(directory) == "" {
			directory = placed.Directory
		}
	}
	if name == "" {
		if len(has) > 1 {
			return no(spacetools.Result{Say: "space_which", Names: has})
		}
		name = has[0]
	}
	i := slices.IndexFunc(all, func(s space.Granted) bool { return strings.EqualFold(spacetools.Called(s), rooms.Plain(name, 1000)) })
	if i < 0 {
		return no(spacetools.Result{Say: "space_unknown", Space: rooms.Plain(name, 60), Names: has})
	}
	in := all[i]
	told := prompt.Coding{Name: rooms.CodingNames[vendor], Space: spacetools.Called(in), Names: has, Own: in.Mode == space.Exclusive}
	wrong := func(say string) (workplace, error) {
		told.Say = say
		return workplace{refused: w.voice.Coding(told)}, nil
	}
	if in, err = w.r.Coding.Spaces.As(w.agent.ID).Started(w.ctx, in); errors.Is(err, space.ErrNotFound) {
		return no(spacetools.Result{Say: "space_gone", Space: told.Space})
	} else if err != nil {
		return workplace{}, err
	}
	if in.State != space.StateConnected {
		return no(spacetools.Result{Say: "space_away", Space: told.Space, State: in.State})
	}
	place := codingagent.Place{Agent: w.agent.ID, Space: in.ID, Own: told.Own, Directory: directory, Vendor: vendor, Language: w.agent.Language}
	out := workplace{Place: rooms.Place{Space: in.ID, Name: told.Space}}
	var stands codingagent.Standing
	if vendor == "" {
		out.Directory, err = w.r.Coding.Find(w.ctx, place)
	} else {
		stands, out.make, err = w.r.Coding.Prepare(w.ctx, place)
	}
	if err != nil {
		if w.ctx.Err() != nil {
			return workplace{}, w.ctx.Err()
		}
		bad, isBad := errors.AsType[*space.InvalidError](err)
		switch {
		case errors.Is(err, codingagent.ErrNoDirectory):
			told.Directory = rooms.Plain(directory, 300)
			return wrong("coding_no_directory")
		case isBad:
			return no(spacetools.Result{Say: "space_refused", Space: told.Space, Reason: bad.Reason})
		case errors.Is(err, space.ErrNotFound), errors.Is(err, space.ErrExclusive):
			return no(spacetools.Result{Say: "space_gone", Space: told.Space})
		case errors.Is(err, space.ErrNotConnected), errors.Is(err, space.ErrUncertain), errors.Is(err, context.DeadlineExceeded):
			return no(spacetools.Result{Say: "space_away", Space: told.Space, State: in.State})
		}
		return workplace{}, err
	}
	if vendor == "" {
		return out, nil
	}
	setup, err := w.r.Coding.Setup(w.ctx, in.ID, vendor)
	if err != nil {
		return workplace{}, err
	}
	told.Outside, told.Cloud = setup.Host, setup.Cloud
	switch {
	case stands.Failure != "":
		told.Reason = rooms.Plain(stands.Failure, 300)
		return wrong("coding_unclear")
	case !stands.Installed:
		if told.Command = setup.Install; told.Own {
			told.Command = setup.Here
		}
		return wrong("coding_missing")
	case !stands.SignedIn:
		told.Command = setup.SignIn
		return wrong("coding_signed_out")
	}
	return out, nil
}

// history reads a room: what was said there, and how a coding agent there stands
// now, or what that did in one of its turns.
func (w *wake) history(tx pgx.Tx, call rooms.Call, room, turn string, before int64) (string, bool, error) {
	in, found, err := call.Reads(w.ctx, tx, room)
	if err != nil {
		return "", false, err
	}
	if turn != "" && found && w.r.Coding != nil {
		return w.r.Coding.Turn(w.ctx, tx, w.voice, in.ID, turn, before)
	}
	res, err := call.History(w.ctx, tx, room, before)
	if err != nil {
		return "", false, err
	}
	text, err := w.lines(tx, res)
	if err != nil {
		return "", false, err
	}
	if res.Refused || before > 0 || w.r.Coding == nil {
		return text, !res.Refused, nil
	}
	now, err := w.r.Coding.Now(w.ctx, tx, w.voice, in.ID)
	if now != "" {
		text += "\n\n" + now
	}
	return text, true, err
}
