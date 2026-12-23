package wake

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

func (w *wake) spaceCall(step int64, i int, c llm.ToolCall) spacetools.Call {
	return spacetools.Call{
		Agent: w.agent.ID, Member: w.agent.Member, ID: w.call(step, i).ID, Name: c.Name, Args: c.Args,
		At: func(space string) { w.r.goesTo(w.agent.Member, space) },
	}
}

// actInSpace runs one call that works in a Space. A machine takes its time, so
// the work comes first, without a transaction, and its result after it, with
// what has to be true together with that. When there is no result, because the
// core stops or the room was stopped, closeCalls tells the agent what is known
// the next time it wakes.
func (w *wake) actInSpace(step int64, i int, c llm.ToolCall) error {
	// What it thought of before its room was stopped has no effect.
	if err := w.stands(w.r.Pool); err != nil {
		return err
	}
	call := w.spaceCall(step, i, c)
	res, err := w.r.Spaces.Do(w.ctx, call)
	w.r.goesTo(w.agent.Member, "")
	if err == nil {
		err = w.answer(c, func(tx pgx.Tx, _ *timeline.Writer) (string, bool, error) {
			res, err := w.r.Spaces.Settle(w.ctx, tx, res)
			if err != nil {
				return "", false, err
			}
			return w.voice.Space(res), !res.Refused, nil
		})
	}
	if errors.Is(err, errHalted) || errors.Is(context.Cause(w.ctx), errHalted) {
		w.r.Spaces.Halt(w.ctx, call)
	}
	return err
}
