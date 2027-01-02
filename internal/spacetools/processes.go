package spacetools

import (
	"context"
	"errors"
	"sync"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/space"
)

// Processes are the commands that an agent ran in its Spaces, in the order of these: of each
// those that run and the last that ended, the newest first. All machines are asked at once, and
// none is started for it, since where one is stopped nothing runs. unreachable are the Spaces
// that gave no answer, each with how it stands: nobody can say what runs there.
func (t *Tools) Processes(ctx context.Context, agent uuid.UUID) (all []events.Command, unreachable []Result, err error) {
	as := t.Spaces.As(agent).Quietly()
	spaces, err := as.Spaces(ctx)
	if err != nil {
		return nil, nil, err
	}
	limited, over := within(ctx, answerWithin)
	defer over()
	type answer struct {
		commands []events.Command
		err      error
	}
	answers := make([]answer, len(spaces))
	var asked sync.WaitGroup
	for i, s := range spaces {
		if s.State != space.StateConnected {
			answers[i].err = space.ErrNotConnected
			continue
		}
		asked.Go(func() {
			h := here{Agent: as, t: t, id: s.ID, name: Called(s)}
			ps, err := as.Processes(limited, s.ID)
			for _, p := range ps {
				answers[i].commands = append(answers[i].commands, h.about(p, maxCommand))
			}
			answers[i].err = err
		})
	}
	asked.Wait()
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	for i, s := range spaces {
		err := answers[i].err
		_, refused := errors.AsType[*space.InvalidError](err)
		switch {
		case err == nil:
			all = append(all, answers[i].commands...)
		case errors.Is(err, space.ErrNotFound):
			// It was taken back just now.
		case refused, errors.Is(err, space.ErrNotConnected), limited.Err() != nil:
			unreachable = append(unreachable, Result{Space: Called(s), State: s.State})
		default:
			return nil, nil, err
		}
	}
	return all, unreachable, nil
}
