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
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

// workplace is where a coding agent could go to work, with what makes it one, or
// no more than why there is none.
type workplace struct {
	space   uuid.UUID
	name    string
	make    codingagent.Maker
	refused string
}

// bringCoding brings a coding agent into a room it opens, or into the one the agent
// is in. It reports false when the call names none and is for run. The machine is
// asked first, without a transaction. That changes nothing there, so a core killed
// before the coding agent is written down has brought none, and the agent is told
// that nothing was done.
func (w *wake) bringCoding(step int64, i int, c llm.ToolCall) (bool, error) {
	var a struct {
		Topic     string `json:"topic"`
		With      texts  `json:"with"`
		Name      string `json:"name"`
		Text      string `json:"text"`
		Space     string `json:"space"`
		Directory string `json:"directory"`
	}
	if json.Unmarshal(c.Args, &a) != nil {
		return false, nil
	}
	call := w.call(step, i)
	invite := c.Name == toolInvite
	if invite {
		a.With = texts{a.Name}
	}
	vendor, alone, err := call.Brings(w.ctx, w.r.Pool, a.With)
	if err != nil || vendor == "" {
		return false, err
	}
	text := events.Clean(a.Text)
	var at workplace
	var no *rooms.Result
	var placed rooms.Place
	if invite {
		if no, err = call.NoCoding(w.ctx, w.r.Pool); err != nil {
			return true, err
		}
		if placed, err = rooms.PlaceOf(w.ctx, w.r.Pool, w.agent.Conversation); err != nil {
			return true, err
		}
	}
	switch {
	case no != nil:
		at.refused = w.voice.Room(*no)
	case !alone:
		at.refused = w.voice.Say("coding_with_others")
	case !invite && (text == "" || utf8.RuneCountInString(text) > maxSay):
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
		mode, err := q.HoldGrant(w.ctx, dbq.HoldGrantParams{SpaceID: at.space, AgentID: w.agent.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return w.voice.Space(spacetools.Result{Say: "space_gone", Space: at.name}), false, nil
		}
		if err != nil {
			return "", false, err
		}
		coming := at.make(w.ctx, mode == string(space.Exclusive))
		var res rooms.Result
		if invite {
			res, err = call.InviteCoding(w.ctx, tx, vendor, coming)
		} else {
			res, err = call.OpenCoding(w.ctx, tx, a.Topic, vendor, text, coming)
		}
		return w.voice.Room(res), !res.Refused, err
	})
}

// workplace looks for the Space that is meant and the directory in it, and
// whether the program can work there. What is not named is where the room works, if it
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
	stands, maker, err := w.r.Coding.Prepare(w.ctx, codingagent.Place{
		Agent: w.agent.ID, Space: in.ID, Own: told.Own, Directory: directory, Vendor: vendor, Language: w.agent.Language,
	})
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
	return workplace{space: in.ID, name: told.Space, make: maker}, nil
}

// history reads a room: what was said there, and how a coding agent there stands
// now, or what that did in one of its turns.
func (w *wake) history(tx pgx.Tx, call rooms.Call, room, turn string, before int64) (string, bool, error) {
	in, found, err := call.Where(w.ctx, tx, room)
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
	text := w.voice.Room(res)
	if res.Refused || before > 0 || w.r.Coding == nil {
		return text, !res.Refused, nil
	}
	now, err := w.r.Coding.Now(w.ctx, tx, w.voice, in.ID)
	if now != "" {
		text += "\n\n" + now
	}
	return text, true, err
}
