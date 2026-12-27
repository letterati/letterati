package wake

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/rooms"
)

// callAway tells agents what has waited for the user in rooms for a while, all that is due
// in one go. When the user is at a page, or was at one since, they are told nothing. It
// returns when to look again.
func (r *Runner) callAway(ctx context.Context) (time.Duration, error) {
	if r.Presence == nil {
		return longestSleep, nil
	}
	all, err := rooms.WaitsForUser(ctx, r.Pool)
	if err != nil {
		return longestSleep, fmt.Errorf("look for what waits for the user: %w", err)
	}
	now, sleep := r.Clock.Now(), longestSleep
	var due []int64
	for _, w := range all {
		if wait := w.Since.Add(rooms.AwayFor).Sub(now); wait > 0 {
			sleep = min(sleep, wait)
			break
		}
		due = append(due, w.ID)
	}
	if len(due) == 0 {
		return sleep, nil
	}
	if !r.Presence.Known() {
		return min(sleep, time.Second), nil // the pages have yet to report after a start
	}
	if err := pgx.BeginFunc(ctx, r.Pool, func(tx pgx.Tx) error {
		return rooms.TellAway(ctx, tx, due, r.Presence.PresentSince, now)
	}); err != nil {
		return sleep, fmt.Errorf("tell agents what waits for the user: %w", err)
	}
	return sleep, nil
}
