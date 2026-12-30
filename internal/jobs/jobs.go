// Package jobs does what Letterati does by itself with a model, in the background: nobody
// waits for it, and nobody misses it when it comes to nothing. A room gets its title so.
//
// Each kind of job says in one place what it asks and what becomes of the answer (Kind). All
// the rest is the same for every kind and is here: a job is written down in the transaction of
// what it comes of, waits its turn, asks the models that the user chose for this use one after
// another, is tried again later when none of them can be asked, and is given up when nobody
// has a use for it any more. Each call is in the records of internal/calls.
//
// A core that is killed goes on with what is left. It may have to ask a model again, but what
// comes of a job is kept once: its row goes in the same transaction.
package jobs

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/calls"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
)

const (
	// atOnce is how many jobs are done at the same time.
	atOnce = 3
	// forOne is how long one model has to answer. Some think for long.
	forOne = 2 * time.Minute
	// firstWait is how long a job waits after no model could be asked. That doubles, up to
	// lastWait.
	firstWait = time.Minute
	lastWait  = 15 * time.Minute
	// longestSleep is how long the runner sleeps at most, in case a ring got lost with the
	// database.
	longestSleep = 30 * time.Second
)

// ErrUseless is what Kind.Keep returns for an answer that is none. The job is over then.
var ErrUseless = errors.New("the answer is of no use")

// errNobody means that no model is chosen for this use, nor for conversations: only coding
// agents are here. Whoever connects a provider later does not miss what was not done before.
var errNobody = errors.New("no model is chosen")

// Kind is one sort of job. Each costs money without anybody having asked for it, so whatever
// queues one has to see to it that there cannot be any number of them, and to say why not.
type Kind struct {
	// Name is what the database and the records of the calls know it by, where it is the
	// purpose.
	Name string
	// Within is how long after it was queued there is still a use for it.
	Within time.Duration
	// Ask makes the request, of what is there now. It is nil when there is nothing to do any
	// more.
	Ask func(ctx context.Context, db dbq.DBTX, j Job) (*llm.Request, error)
	// Keep writes down what came of it, unless that has been overtaken meanwhile.
	Keep func(ctx context.Context, tx pgx.Tx, j Job, answer string) error
}

// Job is one of them.
type Job struct {
	// Agent is whose models do it; uuid.Nil for the default ones.
	Agent uuid.UUID
	// About is what it is about, by an id that its kind knows.
	About string
}

// Options configures a Runner.
type Options struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
	Log   *slog.Logger
	Bell  *bell.Bell
	Model interface {
		Generate(ctx context.Context, t llm.Target, req llm.Request) (llm.Result, error)
	}
	// Line returns the models to ask for an agent, or for uuid.Nil the default ones, in their
	// order.
	Line    func(ctx context.Context, agent uuid.UUID, usage string) ([]llm.Target, error)
	Outages *models.Outages
	Kinds   []Kind
}

// Runner does the jobs.
type Runner struct {
	Options
	kinds map[string]Kind
}

// New returns a runner.
func New(o Options) *Runner {
	r := &Runner{Options: o, kinds: map[string]Kind{}}
	for _, k := range o.Kinds {
		r.kinds[k.Name] = k
	}
	return r
}

// Queue writes down a job of a kind, in the transaction of what it comes of. The bell has to
// be rung after that. There is one job of a kind about the same thing at a time.
func Queue(ctx context.Context, tx pgx.Tx, k Kind, j Job, now time.Time) error {
	err := dbq.New(tx).QueueJob(ctx, dbq.QueueJobParams{Kind: k.Name, AgentID: idOf(j.Agent), About: j.About, Now: now, ExpiresAt: now.Add(k.Within)})
	if err != nil {
		return fmt.Errorf("queue a job for %s: %w", k.Name, err)
	}
	return nil
}

func idOf(agent uuid.UUID) *uuid.UUID {
	if agent == uuid.Nil {
		return nil
	}
	return &agent
}

// Run does what there is to do until ctx ends.
func (r *Runner) Run(ctx context.Context) {
	var doing sync.WaitGroup
	defer doing.Wait()
	running, over := map[int64]bool{}, make(chan int64)
	for ctx.Err() == nil {
		ring := r.Bell.Next()
		begin, wait, err := r.next(ctx, running)
		if err != nil && ctx.Err() == nil {
			r.Log.Error("look for background jobs", "err", err)
		}
		for _, row := range begin {
			running[row.ID] = true
			doing.Go(func() {
				r.do(ctx, row)
				select {
				case over <- row.ID:
				case <-ctx.Done():
				}
			})
		}
		select {
		case <-ctx.Done():
		case <-ring:
		case id := <-over:
			delete(running, id)
		case <-r.Clock.After(wait):
		}
	}
}

// next returns the jobs to begin with now, and how long there is nothing more to do.
func (r *Runner) next(ctx context.Context, running map[int64]bool) (begin []dbq.BackgroundJob, wait time.Duration, err error) {
	q, now, busy := dbq.New(r.Pool), r.Clock.Now(), slices.AppendSeq([]int64{}, maps.Keys(running))
	late, err := q.LeaveJobs(ctx, dbq.LeaveJobsParams{Now: now, Running: busy})
	if err != nil {
		return nil, longestSleep, err
	}
	for _, j := range late {
		r.Log.Warn("a background job was given up", "job", j.ID, "kind", j.Kind, "tries", j.Tries)
	}
	if len(running) >= atOnce {
		return nil, longestSleep, nil
	}
	rows, err := q.NextJobs(ctx, dbq.NextJobsParams{Kinds: slices.Collect(maps.Keys(r.kinds)), Running: busy, Most: int32(atOnce - len(running))}) //nolint:gosec // a few
	if err != nil {
		return nil, longestSleep, err
	}
	for _, row := range rows {
		if row.DueAt.After(now) {
			return begin, min(row.DueAt.Sub(now), longestSleep), nil
		}
		begin = append(begin, row)
	}
	return begin, longestSleep, nil
}

// do does one job, and leaves it for later when that cannot be done now.
func (r *Runner) do(ctx context.Context, row dbq.BackgroundJob) {
	j, k := Job{About: row.About}, r.kinds[row.Kind]
	if row.AgentID != nil {
		j.Agent = *row.AgentID
	}
	log := r.Log.With("job", row.ID, "kind", row.Kind)
	err := r.try(ctx, k, row.ID, j)
	if err == nil || ctx.Err() != nil { // whoever runs next goes on with it
		return
	}
	over := errors.Is(err, ErrUseless) || errors.Is(err, errNobody)
	if e, ok := errors.AsType[*llm.Error](err); ok && !e.Elsewhere() {
		over = true // it would be refused again
	}
	level := slog.LevelWarn
	if errors.Is(err, errNobody) {
		level = slog.LevelDebug // nothing is wrong
	}
	log.Log(ctx, level, "a background job came to nothing", "tries", row.Tries+1, "over", over, "err", err)
	if over {
		_, err = dbq.New(r.Pool).EndJob(ctx, row.ID)
	} else {
		wait := min(firstWait<<min(row.Tries, 10), lastWait)
		err = dbq.New(r.Pool).DelayJob(ctx, dbq.DelayJobParams{ID: row.ID, DueAt: r.Clock.Now().Add(wait)})
	}
	if err != nil {
		log.Error("write down what became of a background job", "err", err)
		_ = clock.Sleep(ctx, r.Clock, longestSleep) // or it would begin again at once
	}
}

func (r *Runner) try(ctx context.Context, k Kind, id int64, j Job) error {
	req, err := k.Ask(ctx, r.Pool, j)
	if err != nil {
		return err
	}
	if req == nil {
		_, err := dbq.New(r.Pool).EndJob(ctx, id)
		return err
	}
	answer, err := r.ask(ctx, k, j, *req)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, r.Pool, func(tx pgx.Tx) error {
		if err := k.Keep(ctx, tx, j, answer); err != nil {
			return err
		}
		_, err := dbq.New(tx).EndJob(ctx, id)
		return err
	})
	if err == nil {
		r.Bell.Ring()
	}
	return err
}

// ask asks one model after another until one answers. The error is that of the first.
func (r *Runner) ask(ctx context.Context, k Kind, j Job, req llm.Request) (string, error) {
	var first error
	for round := r.Outages.Round(); ; {
		line, err := r.Line(ctx, j.Agent, models.Background)
		if err != nil {
			return "", err
		}
		t, ok := round.Next(line)
		if !ok {
			return "", cmp.Or(first, errNobody)
		}
		answer, err := r.call(ctx, k, j, t, req)
		if err == nil {
			round.Worked(t)
			return answer, nil
		}
		e, known := errors.AsType[*llm.Error](err)
		late := !known && errors.Is(err, context.DeadlineExceeded)
		if ctx.Err() != nil || !known && !late || known && !e.Elsewhere() {
			return "", err
		}
		if first == nil {
			first = err
		}
		if known {
			round.Failed(t, e)
		} else {
			// It may only have thought for long. That is no reason for a conversation to go on
			// with another one.
			round.Leave(t)
		}
	}
}

func (r *Runner) call(ctx context.Context, k Kind, j Job, t llm.Target, req llm.Request) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, forOne)
	defer cancel()
	res, err := calls.Do(ctx, calls.Store{Pool: r.Pool, Clock: r.Clock, Log: r.Log}, calls.Call{Agent: j.Agent, Purpose: k.Name, Model: t},
		func() (llm.Result, calls.Outcome, error) {
			res, err := r.Model.Generate(ctx, t, req)
			return res, calls.Outcome{Usage: res.Usage, Empty: strings.TrimSpace(res.Text) == ""}, err
		})
	return res.Text, err
}
