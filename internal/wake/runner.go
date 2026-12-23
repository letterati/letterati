// Package wake runs the agents: one wakes when something reached it, is
// shown its context, runs the tools the model calls, and rests when there is
// nothing left to do.
//
// Everything is written down before it counts. A core that starts again
// finds what an agent was doing and goes on, and does nothing twice. There
// is one core on a database, so what is awake is kept in memory.
package wake

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"runtime/debug"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
)

// Model answers requests; llm.Client is one.
type Model interface {
	Generate(ctx context.Context, t llm.Target, req llm.Request) (llm.Result, error)
}

// Options configures a Runner.
type Options struct {
	Pool   *pgxpool.Pool
	Clock  clock.Clock
	Log    *slog.Logger
	Bell   *bell.Bell
	Agents *agents.Store
	Model  Model
	// Target returns the model an agent talks with; its Provider is empty
	// when none is chosen.
	Target func(ctx context.Context, agent uuid.UUID) (llm.Target, error)
	// MaxContext is how many tokens a context may take before the agent
	// sums it up, and Keep how many of the latest it then still sees in
	// full. Zero means the defaults.
	MaxContext, Keep int
}

// The models people connect take 128,000 tokens and more. This leaves room
// for one long message and the answer.
const (
	defaultMaxContext = 100_000
	defaultKeep       = 20_000
)

// Runner wakes the agents.
type Runner struct {
	Options
	mu sync.Mutex
	// awake are the members that are awake now.
	awake map[uuid.UUID]*state
	// failed counts the wakes in a row that failed, for the members that try
	// again.
	failed map[uuid.UUID]int
	wg     sync.WaitGroup
}

type state struct{ workingSince time.Time }

// New returns a runner.
func New(o Options) *Runner {
	o.MaxContext, o.Keep = cmp.Or(o.MaxContext, defaultMaxContext), cmp.Or(o.Keep, defaultKeep)
	return &Runner{Options: o, awake: map[uuid.UUID]*state{}, failed: map[uuid.UUID]int{}}
}

// longestSleep is how long the runner sleeps at most, in case a ring got
// lost with the database.
const longestSleep = 30 * time.Second

// Run wakes whoever is due until ctx ends, and then waits for those awake to
// stop.
func (r *Runner) Run(ctx context.Context) {
	defer r.wg.Wait()
	for ctx.Err() == nil {
		ring := r.Bell.Next()
		sleep, err := r.wakeDue(ctx)
		if err != nil && ctx.Err() == nil {
			r.Log.Error("look for agents to wake", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-ring:
		case <-r.Clock.After(sleep):
		}
	}
}

// wakeDue wakes those who are due and returns when to look again.
func (r *Runner) wakeDue(ctx context.Context) (time.Duration, error) {
	// Whoever rests while the wakes are read may still be among them. The
	// letter of one that failed would then be read again, though it is the
	// user's to rewrite or to take back.
	r.mu.Lock()
	awake := maps.Clone(r.awake)
	r.mu.Unlock()
	// Before the wakes, since a nap is a reason for one.
	sleep, napErr := r.callNaps(ctx)
	rows, err := dbq.New(r.Pool).ListWakes(ctx)
	now := r.Clock.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, row := range rows {
		if awake[row.MemberID] != nil {
			continue // it rings when it rests
		}
		if wait := row.DueAt.Sub(now); wait > 0 {
			sleep = min(sleep, wait)
			continue
		}
		r.awake[row.MemberID] = &state{}
		r.wg.Go(func() {
			r.run(ctx, row)
			r.mu.Lock()
			delete(r.awake, row.MemberID)
			r.mu.Unlock()
			r.Bell.Ring()
		})
	}
	return sleep, errors.Join(napErr, err)
}

// How long after a wake that failed the next one comes: it doubles.
const (
	firstRetry = time.Minute
	lastRetry  = 30 * time.Minute
)

// run is one wake and what becomes of it.
func (r *Runner) run(ctx context.Context, row dbq.Wake) {
	log := r.Log.With("member", row.MemberID)
	err := r.safely(ctx, row.MemberID)
	if ctx.Err() != nil {
		return // the core is stopping; the next one goes on
	}
	r.mu.Lock()
	if r.failed[row.MemberID]++; err == nil {
		delete(r.failed, row.MemberID)
	}
	failures := r.failed[row.MemberID]
	r.mu.Unlock()
	if err == nil {
		_, err = dbq.New(r.Pool).EndWake(ctx, dbq.EndWakeParams{MemberID: row.MemberID, DueAt: row.DueAt})
	} else {
		wait := lastRetry
		if failures <= 5 {
			wait = firstRetry << (failures - 1)
		}
		log.Warn("a wake failed", "err", err)
		var again bool
		if again, err = r.fail(ctx, row, err, wait); !again {
			r.mu.Lock()
			delete(r.failed, row.MemberID)
			r.mu.Unlock()
		}
	}
	if err != nil {
		log.Error("write down how a wake ended", "err", err)
		// The database is away, and this wake is still due in it.
		_ = clock.Sleep(ctx, r.Clock, firstRetry)
	}
}

func (r *Runner) safely(ctx context.Context, member uuid.UUID) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v\n%s", p, debug.Stack())
		}
	}()
	return r.wake(ctx, member)
}

// fail writes down why an agent cannot go on. It tries again later, but for
// a first letter: the user has that back, and sends it again. It reports
// whether it will.
func (r *Runner) fail(ctx context.Context, row dbq.Wake, cause error, wait time.Duration) (bool, error) {
	problem := agents.Problem{Kind: llm.KindUnknown}
	if e, ok := errors.AsType[*llm.Error](cause); ok {
		problem.Kind, problem.Provider = e.Kind, e.Provider
		if e.Err != nil {
			problem.Detail = e.Err.Error()
		}
	}
	return r.Agents.Fail(ctx, row.MemberID, problem, wait)
}

// WorkingSince returns since when an agent has been thinking or acting; zero
// when it is not.
func (r *Runner) WorkingSince(member uuid.UUID) time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.awake[member]; s != nil {
		return s.workingSince
	}
	return time.Time{}
}

// working says that the agent has something to do.
func (r *Runner) working(member uuid.UUID) {
	r.mu.Lock()
	s := r.awake[member]
	fresh := s != nil && s.workingSince.IsZero()
	if fresh {
		s.workingSince = r.Clock.Now()
	}
	r.mu.Unlock()
	if fresh {
		r.Bell.Ring()
	}
}
