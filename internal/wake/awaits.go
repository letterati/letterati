package wake

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/rooms"
)

// callAwaits tells the agents what they waited for that time brings about: a room is
// quiet, or it took too long. It returns when to look again.
func (r *Runner) callAwaits(ctx context.Context) (time.Duration, error) {
	now, sleep := r.Clock.Now(), longestSleep
	due, err := rooms.AwaitsBy(ctx, r.Pool, now.Add(longestSleep))
	if err != nil {
		return sleep, fmt.Errorf("look for what agents wait for: %w", err)
	}
	for _, d := range due {
		if wait := d.DueAt.Sub(now); wait > 0 {
			return wait, err
		}
		if e := pgx.BeginFunc(ctx, r.Pool, func(tx pgx.Tx) error { return rooms.Awaited(ctx, tx, d, now) }); e != nil {
			err = errors.Join(err, fmt.Errorf("tell agent %s of wait %d: %w", d.AgentID, d.Number, e))
		}
	}
	return sleep, err
}
