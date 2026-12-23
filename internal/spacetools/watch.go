package spacetools

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

const (
	// lookEvery is how often Run looks for commands though nothing rang, in
	// case a ring got lost with the database.
	lookEvery = 30 * time.Second
	// pause comes before trying again what failed.
	pause = 5 * time.Second
)

// Run waits for the end of every command that runs in the background, those
// from before the core started among them, and tells the agents, until ctx
// ends.
func (t *Tools) Run(ctx context.Context) {
	type key struct {
		space   uuid.UUID
		process string
	}
	var (
		all     sync.WaitGroup
		mu      sync.Mutex
		waiting = map[key]bool{}
	)
	defer all.Wait()
	for ctx.Err() == nil {
		ring := t.Bell.Next()
		rows, err := dbq.New(t.Pool).ListBackground(ctx)
		if err != nil && ctx.Err() == nil {
			t.Log.Error("list the commands in the background", "err", err)
		}
		for _, row := range rows {
			k := key{row.BackgroundCommand.SpaceID, row.BackgroundCommand.ProcessID}
			mu.Lock()
			found := waiting[k]
			waiting[k] = true
			mu.Unlock()
			if found {
				continue
			}
			all.Go(func() {
				t.follow(ctx, row.AgentID, row.BackgroundCommand)
				mu.Lock()
				defer mu.Unlock()
				delete(waiting, k)
			})
		}
		select {
		case <-ctx.Done():
		case <-ring:
		case <-t.Clock.After(lookEvery):
		}
	}
}

// follow waits for the end of one command until the agent has been told of it.
func (t *Tools) follow(ctx context.Context, agent uuid.UUID, b dbq.BackgroundCommand) {
	h := here{t.Spaces.As(agent), t, b.SpaceID, b.SpaceName}
	for ctx.Err() == nil {
		ring, was := t.Bell.Next(), t.Spaces.Revision()
		err := t.finish(ctx, h, b)
		switch {
		case err == nil || ctx.Err() != nil:
			return
		case errors.Is(err, space.ErrNotConnected):
			// Nobody tries to connect until the user does something.
			for t.Spaces.Revision() == was {
				select {
				case <-ctx.Done():
					return
				case <-ring:
					ring = t.Bell.Next()
				}
			}
		default:
			t.Log.Warn("wait for a command in the background", "id", b.ProcessID, "err", err)
			_ = clock.Sleep(ctx, t.Clock, pause)
		}
	}
}

// finish tells the agent how a command ended, once it has, unless somebody
// else did.
func (t *Tools) finish(ctx context.Context, h here, b dbq.BackgroundCommand) error {
	c, at, err := h.outcome(ctx, b)
	if errors.Is(err, space.ErrNotFound) {
		c, at, err = events.Command{ID: b.ProcessID, Space: b.SpaceName, Command: b.Command, State: events.CommandGone}, t.Clock.Now(), nil
	}
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, t.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		n, err := q.TakeFromBackground(ctx, dbq.TakeFromBackgroundParams{SpaceID: b.SpaceID, ProcessID: b.ProcessID})
		if err != nil || n == 0 {
			return err
		}
		return rooms.Ended(ctx, tx, b.MemberID, c, c.State == events.CommandGone, at, t.Clock.Now())
	})
	if err != nil {
		return fmt.Errorf("tell how command %s ended: %w", b.ProcessID, err)
	}
	t.Bell.Ring()
	return nil
}

// outcome waits for a command's end, and returns when that was.
func (h here) outcome(ctx context.Context, b dbq.BackgroundCommand) (events.Command, time.Time, error) {
	p, err := h.Wait(ctx, h.id, b.ProcessID)
	if errors.Is(err, space.ErrMissing) {
		return events.Command{ID: b.ProcessID, Space: h.name, Command: b.Command, State: events.CommandUnknown}, h.t.Clock.Now(), nil
	}
	if err != nil {
		return events.Command{}, time.Time{}, err
	}
	reading, read := within(ctx, answerWithin)
	defer read()
	c, err := h.end(reading, p)
	if errors.Is(err, space.ErrNotFound) {
		return events.Command{}, time.Time{}, err
	}
	if err != nil {
		// Not for the user to put right, as when nobody tries to connect.
		return events.Command{}, time.Time{}, fmt.Errorf("read the end of its output: %v", err) //nolint:errorlint // see above
	}
	// The machine has a clock of its own: the end is not before the command
	// went to the background, and not still to come.
	at, now := p.EndedAt, h.t.Clock.Now()
	if at.Before(b.StartedAt) {
		at = b.StartedAt
	}
	if at.After(now) {
		at = now
	}
	return c, at, nil
}
