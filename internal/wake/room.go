package wake

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/spacetools"
)

// call is what the agent does with one call of a tool, by the step and its
// place in that.
func (w *wake) call(step int64, i int) rooms.Call {
	return rooms.Call{
		Agent: w.agent.ID, Member: w.agent.Member, Conversation: w.agent.Conversation,
		ID: fmt.Sprintf("%s:%d:%d", w.agent.ID, step, i), Now: w.r.Clock.Now(),
		User: w.voice.Say("user"), Self: w.voice.Say("you"), Coding: w.voice.Coders,
	}
}

// meet finds out whom the agent can bring together, and whether rooms concern
// it at all. A coding agent it can bring only where the user works too.
func (w *wake) meet() error {
	call := w.call(0, 0)
	others, err := call.Others(w.ctx, w.r.Pool)
	if err != nil {
		return err
	}
	w.voice.Others = others
	if w.agent.Room {
		w.voice.Beside, err = call.Beside(w.ctx, w.r.Pool)
		w.turns = w.voice.Beside != ""
		return err
	}
	w.voice.Coders = w.r.Coding != nil && slices.ContainsFunc(w.voice.Spaces, func(p spacetools.Place) bool { return !p.Own })
	listed, err := call.List(w.ctx, w.r.Pool)
	w.voice.Rooms = len(others) > 0 || len(listed.Listed) > 0 || w.voice.Coders
	w.turns = w.voice.Coders || slices.ContainsFunc(listed.Listed, func(l rooms.Listed) bool { return l.Coding })
	return err
}

// stands returns errHalted when the member's work in its room is over.
func (w *wake) stands(tx dbq.DBTX) error {
	if !w.agent.Room {
		return nil
	}
	all, err := rooms.Stand(w.ctx, tx, w.agent.Member)
	if err != nil {
		return err
	}
	s := all[w.agent.Member]
	if w.mark < 0 {
		w.mark = s.Halted
		w.r.began(w.agent.Member, w.mark)
	}
	if s.Out || s.Halted != w.mark {
		return errHalted
	}
	return nil
}

// catchUp is what an agent that was brought into a room is told of what was
// said there before; empty when somebody else was, or nothing was said.
func (w *wake) catchUp(tx pgx.Tx, e events.Event) (string, error) {
	var joined events.Member
	if err := e.Decode(&joined); err != nil || joined.Member != w.agent.Member {
		return "", err
	}
	res, err := w.call(0, 0).Before(w.ctx, tx, e.ID)
	if err != nil || len(res.Page.Lines) == 0 {
		return "", err
	}
	return w.voice.Room(res), nil
}

// names is a list of names. Some models give a single one without the list.
type names []string

func (n *names) UnmarshalJSON(raw []byte) error {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		*n = nil
		if one != "" {
			*n = names{one}
		}
		return nil
	}
	return json.Unmarshal(raw, (*[]string)(n))
}
