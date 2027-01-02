package wake

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

func (w *wake) spaceCall(step int64, i int, c llm.ToolCall) spacetools.Call {
	within := ""
	if w.outside() {
		within = rooms.Directory(w.agent.Conversation)
	}
	var hurry <-chan struct{}
	if w.doing != nil && w.in == nil {
		hurry = w.doing.hurry
	}
	return spacetools.Call{
		Within: within, Hurry: hurry,
		Agent: w.agent.ID, Member: w.agent.Member, Conversation: w.agent.Conversation, ID: w.call(step, i).ID, Name: c.Name, Args: c.Args, Code: w.in != nil, Zone: w.zone,
		At: func(space string) {
			w.goesTo(space)
			// The machine is there, and nothing was done on it yet: one that was away
			// or stopped when the agent woke is given its Skills before the agent looks.
			if !w.looked && w.in != nil {
				w.in.looked.Do(w.syncSkills)
			} else if !w.looked {
				w.syncSkills()
			}
		},
	}
}

// fetch takes the files of a message out of a Space or the Drive, before the message is said
// and without a transaction, as actInSpace does. When one of them cannot be had,
// the call is answered with why, and done is true.
func (w *wake) fetch(step int64, i int, c llm.ToolCall) (ids []uuid.UUID, done bool, err error) {
	var args struct {
		Files texts `json:"files"`
	}
	if c.Name != toolSay || !w.voice.Drive || c.Raw != "" || json.Unmarshal(c.Args, &args) != nil || len(args.Files) == 0 {
		return nil, false, nil
	}
	if err := w.stands(w.r.Pool); err != nil {
		return nil, false, err
	}
	ids, res, err := w.r.Spaces.Send(w.ctx, w.spaceCall(step, i, c), args.Files)
	w.goesTo("")
	if err != nil || !res.Refused {
		return ids, false, err
	}
	return nil, true, w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) {
		return w.voice.Unsent(res), false, nil
	})
}

// actInSpace runs one call that works in a Space or the Drive. A machine takes its time, so
// the work comes first, without a transaction, and its result after it, with
// what has to be true together with that. When there is no result, because the
// core stops or the user stopped the agent, closeCalls tells the agent what is known
// the next time it wakes.
func (w *wake) actInSpace(step int64, i int, c llm.ToolCall) error {
	// What it thought of before it was stopped has no effect.
	if err := w.stands(w.r.Pool); err != nil {
		return err
	}
	call := w.spaceCall(step, i, c)
	res, err := w.r.Spaces.Do(w.ctx, call)
	w.goesTo("")
	if err == nil {
		err = w.answer(c, func(tx pgx.Tx, t *timeline.Writer) (string, bool, error) {
			res, err := w.r.Spaces.Settle(w.ctx, tx, res)
			if err != nil {
				return "", false, err
			}
			w.pictures, w.still = res.Pictures(), res.GoesOn()
			return w.voice.Space(res), !res.Refused, w.sawFiles(t, step, res.Seen)
		})
	}
	if errors.Is(err, errHalted) || errors.Is(context.Cause(w.ctx), errHalted) {
		w.r.Spaces.Halt(w.ctx, call)
	}
	return err
}
