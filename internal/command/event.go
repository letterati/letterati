package command

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

// MaxUnheard is how much of what programs say may wait for an agent to read it, so
// that a program gone wild does not fill what the agent has before it.
const MaxUnheard = 100

// take writes down what a program left for an agent with `letterati event`, once,
// however often it comes, and wakes the agent.
func (c *Commands) take(ctx context.Context, e space.ProgramEvent) (refused string, err error) {
	err = pgx.BeginFunc(ctx, c.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		request := "program:" + e.Space.String() + ":" + e.ID
		// Before anything else: whoever it was for may not have the Space any more.
		if known, err := q.HasEvent(ctx, request); err != nil || known {
			return err
		}
		by, why, err := who(ctx, tx, e.Space, e.Agent, e.Conversation)
		if err != nil || why != "" {
			refused = why
			return err
		}
		voice := prompt.Voice{Language: by.Language}
		if by.parting {
			refused = voice.Asked("asked_parting", "")
			return nil
		}
		// What was left while the core was away was taken with a promise.
		if !e.Kept {
			n, err := q.CountUnheardPrograms(ctx, by.Agent)
			if err != nil {
				return err
			}
			if n >= MaxUnheard {
				refused = voice.Asked("asked_full", "")
				return nil
			}
		}
		return rooms.FromProgram(ctx, tx, by.started, request, events.Program{Text: e.Text, Space: by.called}, e.At, c.Clock.Now())
	})
	if err != nil || refused != "" {
		return refused, err
	}
	c.Bell.Ring()
	return "", nil
}
