// Package jobs writes down the calls of a model that are made for an agent beside its own
// steps: to search the web, to draw, to say something aloud. The user looks up there how many
// there were, what they cost and how they ended. Nothing of what was asked or answered is
// written down, and of an error only its kind.
//
// Each is there before the provider is asked, and is completed when that is over. So one that
// may have to be paid for is never missing, whatever became of the core meanwhile.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
)

// What a job is for. With Speak each voice that is asked is one of its own.
const (
	Search = "search"
	Draw   = "draw"
	Speak  = "speak"
)

// How a job ended. Where the provider did not do it, that is an llm.ErrorKind instead.
const (
	OK = "ok"
	// Empty is one that was answered with nothing.
	Empty = "empty"
	// Late is one that was not answered in time.
	Late = "late"
	// Stopped is one whose agent the user stopped.
	Stopped = "stopped"
	// Interrupted is one that nobody waited for any more: the core was stopped, or the
	// Space it was asked for from went away.
	Interrupted = "interrupted"
)

// endWithin is how long it may take to write down how a job ended.
const endWithin = 10 * time.Second

// ErrUnwritten means that a job could not be written down, and that nobody was asked.
var ErrUnwritten = errors.New("a job could not be written down")

// Store keeps the jobs in the database.
type Store struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
	Log   *slog.Logger
}

// Job is one call of a model for an agent.
type Job struct {
	Agent   uuid.UUID
	Purpose string
	Model   llm.Target
}

// Outcome is what there is to write down of an answer.
type Outcome struct {
	Usage llm.Usage
	// Cost is in dollars, where Priced says that it is known. Otherwise it goes by Usage.
	Cost   float64
	Priced bool
	// Empty says that there was nothing in the answer.
	Empty bool
}

// Do has ask call the model of a job. The job is written down before that, and completed
// after it whatever has become of ctx. An error is that of ask, or ErrUnwritten.
func Do[T any](ctx context.Context, s Store, j Job, ask func() (T, Outcome, error)) (T, error) {
	began := s.Clock.Now()
	id, err := dbq.New(s.Pool).BeginJob(ctx, dbq.BeginJobParams{
		AgentID: j.Agent, Purpose: j.Purpose, Provider: j.Model.Provider, Model: j.Model.Model, Now: began,
	})
	if err != nil {
		var none T
		// Only its words: that a database is late must not pass for a model being so.
		return none, fmt.Errorf("%w: %s", ErrUnwritten, err.Error())
	}
	var o Outcome
	result := Interrupted // unless ask returns
	defer func() { s.end(context.WithoutCancel(ctx), id, j, began, result, o) }()
	answer, o, err := ask()
	result = resultOf(ctx, o, err)
	return answer, err
}

func resultOf(ctx context.Context, o Outcome, err error) string {
	switch e, refused := errors.AsType[*llm.Error](err); {
	case err == nil && !o.Empty:
		return OK
	case err == nil, errors.Is(err, llm.ErrNoPicture):
		return Empty
	case refused:
		return string(e.Kind)
	case errors.Is(err, context.DeadlineExceeded):
		return Late
	case ctx.Err() != nil && !errors.Is(context.Cause(ctx), context.Canceled):
		return Stopped // somebody had a reason to
	}
	return Interrupted
}

func (s Store) end(ctx context.Context, id int64, j Job, began time.Time, result string, o Outcome) {
	p := dbq.EndJobParams{ID: id, Result: result, TookMs: s.Clock.Now().Sub(began).Milliseconds()}
	if u := o.Usage; u.Input > 0 { // no call has none: then nothing was counted
		p.InputTokens, p.OutputTokens = &u.Input, &u.Output
		if !u.CachedUnreported {
			p.CachedTokens = &u.Cached
		}
	}
	if !o.Priced {
		o.Cost, o.Priced = j.Model.Cost(o.Usage, began)
	}
	if o.Priced {
		p.Cost = &o.Cost
	}
	ctx, cancel := context.WithTimeout(ctx, endWithin)
	defer cancel()
	if err := dbq.New(s.Pool).EndJob(ctx, p); err != nil {
		// It stays open, and counts as interrupted from the next start on.
		s.Log.Error("write down how a job ended", "job", id, "agent", j.Agent, "result", result, "err", err)
	}
}

// Interrupt says of all jobs that are open that they were interrupted. It is for a core that
// starts, when nobody can be doing them any more.
func Interrupt(ctx context.Context, pool *pgxpool.Pool) error {
	if err := dbq.New(pool).InterruptJobs(ctx, Interrupted); err != nil {
		return fmt.Errorf("mark the jobs that were interrupted: %w", err)
	}
	return nil
}
