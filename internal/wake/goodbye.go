package wake

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
)

// callGoodbyes ends the goodbyes that have had their time, and returns when to look
// again. When each began is in the database, so that it ends in time whatever
// became of the core meanwhile.
func (r *Runner) callGoodbyes(ctx context.Context) (time.Duration, error) {
	rows, err := dbq.New(r.Pool).ListGoodbyes(ctx)
	if err != nil {
		return longestSleep, fmt.Errorf("look for agents that are saying goodbye: %w", err)
	}
	now, sleep := r.Clock.Now(), longestSleep
	for _, one := range rows {
		if wait := one.At.Add(events.GoodbyeWithin).Sub(now); wait > 0 {
			sleep = min(sleep, wait)
			continue
		}
		if _, e := r.Agents.EndGoodbye(ctx, one.PersonID, agents.Late); e != nil {
			err = errors.Join(err, e)
		}
	}
	return sleep, err
}

// saidGoodbye has an agent and the user part if the wake that has just ended was
// its goodbye: when it rests, or when it failed for a reason that does not pass by
// itself. With any other it is tried again, as long as there is time. It reports
// whether they have parted.
func (r *Runner) saidGoodbye(ctx context.Context, member uuid.UUID, failed error) (bool, error) {
	why := agents.Rested
	if failed != nil {
		e, ok := errors.AsType[*llm.Error](failed)
		if !ok || e.Kind == llm.KindUnknown || e.Kind == llm.KindUnavailable || e.Kind == llm.KindRateLimited {
			return false, nil
		}
		why = agents.Unable
	}
	a, err := r.Agents.OfMember(ctx, member)
	if err != nil || a.Room {
		return false, err
	}
	return r.Agents.EndGoodbye(ctx, a.ID, why)
}
