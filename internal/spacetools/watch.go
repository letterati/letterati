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

// Run waits for the end of every command, those from before the core started
// among them, until ctx ends. It tells the agents how those ended that went to
// the background, and writes down for the user how all of them did.
func (t *Tools) Run(ctx context.Context) {
	var both sync.WaitGroup
	both.Go(func() { t.watch(ctx, t.background) })
	both.Go(func() { t.watch(ctx, t.unfinished) })
	both.Wait()
}

// job is something to do once a command has ended.
type job struct {
	// key tells it from the others in the same list.
	key any
	id  string
	do  func(context.Context) error
}

// watch does every job on a list, each until it is done, and looks for new
// ones whenever the bell rings.
func (t *Tools) watch(ctx context.Context, list func(context.Context) ([]job, error)) {
	var (
		all   sync.WaitGroup
		mu    sync.Mutex
		doing = map[any]bool{}
	)
	defer all.Wait()
	for ctx.Err() == nil {
		ring := t.Bell.Next()
		jobs, err := list(ctx)
		if err != nil && ctx.Err() == nil {
			t.Log.Error("list the commands that have not ended", "err", err)
		}
		for _, j := range jobs {
			mu.Lock()
			found := doing[j.key]
			doing[j.key] = true
			mu.Unlock()
			if found {
				continue
			}
			all.Go(func() {
				t.insist(ctx, j)
				mu.Lock()
				defer mu.Unlock()
				delete(doing, j.key)
			})
		}
		select {
		case <-ctx.Done():
		case <-ring:
		case <-t.Clock.After(lookEvery):
		}
	}
}

// insist does a job until it is done.
func (t *Tools) insist(ctx context.Context, j job) {
	for ctx.Err() == nil {
		ring, was := t.Bell.Next(), t.Spaces.Revision()
		err := j.do(ctx)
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
			t.Log.Warn("wait for the end of a command", "id", j.id, "err", err)
			_ = clock.Sleep(ctx, t.Clock, pause)
		}
	}
}

// background are the commands whose end an agent has to be told of.
func (t *Tools) background(ctx context.Context) ([]job, error) {
	type key struct {
		space   uuid.UUID
		process string
	}
	rows, err := dbq.New(t.Pool).ListBackground(ctx)
	jobs := make([]job, len(rows))
	for i, row := range rows {
		b := row.BackgroundCommand
		h := here{Agent: t.Spaces.As(row.AgentID), t: t, id: b.SpaceID, name: b.SpaceName}
		jobs[i] = job{key{b.SpaceID, b.ProcessID}, b.ProcessID, func(ctx context.Context) error { return t.finish(ctx, h, b) }}
	}
	return jobs, err
}

// finish tells the agent how a command ended, once it has, unless somebody
// else did.
func (t *Tools) finish(ctx context.Context, h here, b dbq.BackgroundCommand) error {
	c, at, err := h.outcome(ctx, b.ProcessID, b.Command, b.StartedAt)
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

// outcome waits for a command's end, and returns when that was. began is when
// the core knows that it had not ended yet, and command how it begins, in case
// the machine knows nothing of it.
func (h here) outcome(ctx context.Context, id, command string, began time.Time) (events.Command, time.Time, error) {
	p, err := h.Wait(ctx, h.id, id)
	if errors.Is(err, space.ErrMissing) {
		return events.Command{ID: id, Space: h.name, Command: command, State: events.CommandUnknown}, h.t.Clock.Now(), nil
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
	// The machine has a clock of its own: the end is not before that, and not
	// still to come.
	at, now := p.EndedAt, h.t.Clock.Now()
	if at.Before(began) {
		at = began
	}
	if at.After(now) {
		at = now
	}
	return c, at, nil
}
