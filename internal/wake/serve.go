package wake

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/timeline"
)

// serve does something that a model is asked for: with the agent's own, or when that
// cannot be asked, with the first of the user's backups that can. Everything goes on
// with each as if the user had chosen it just now, its context too.
//
// Within a wake the one that answered last goes on, as long as it can: another one
// would have to read everything anew, and speaks in another voice in the middle of a
// thought. The next wake begins with the first again.
//
// Nothing is written down of a model that failed, so a core that is killed in between
// asks again and has done nothing twice.
func (w *wake) serve(do func() error) error {
	asked := map[string]bool{} // by model, or by provider where none of its can be asked
	var last *llm.Error
	passes := false
	for allDown := false; ; {
		// Read again each time: a call may take minutes to fail, and what the user has
		// taken out of the list meanwhile must not be asked any more.
		line, err := w.line()
		if err != nil {
			return err
		}
		t, well := w.next(line, asked)
		// To ask one that is known to be in trouble is better than to do nothing.
		allDown = allDown || len(asked) == 0 && !well
		if t.Provider == "" || !well && !allDown {
			return w.unserved(last, passes || w.waits(line, asked))
		}
		w.use(t)
		err = do()
		if err == nil {
			w.r.Outages.Worked(t)
			w.served = t
			return nil
		}
		e, ok := errors.AsType[*llm.Error](err)
		if !ok {
			return err
		}
		if last = e; t.Same(w.main) {
			w.absent = e
		}
		passes = passes || e.Kind.Passes()
		if len(line) > 1 {
			w.r.Log.Warn("a model of several failed", "agent", w.agent.ID, "model", t.String(), "err", err)
		}
		if !e.Elsewhere() {
			// It would be refused again, unless one before this one is asked by then.
			before := line[:slices.IndexFunc(line, t.Same)]
			return w.unserved(last, passes || w.waits(before, asked))
		}
		w.r.Outages.Failed(t, e)
		asked[t.String()] = true
		if e.Kind.OfProvider() {
			asked[t.Provider] = true
		}
	}
}

// unservedError is that none of an agent's models did what it was to do. To the user
// it is what became of the main one, which is what there is to do something about.
type unservedError struct {
	of *llm.Error
	// Whether any of them may do it in a while, without the user.
	passes bool
}

func (e *unservedError) Error() string { return e.of.Error() }
func (e *unservedError) Unwrap() error { return e.of }

func (w *wake) unserved(last *llm.Error, passes bool) error {
	of := cmp.Or(w.absent, last)
	return &unservedError{of, passes || of.Kind.Passes()}
}

// waits reports whether one of those that were left alone is in trouble that passes.
func (w *wake) waits(line []llm.Target, asked map[string]bool) bool {
	return slices.ContainsFunc(line, func(t llm.Target) bool {
		trouble, is := w.r.Outages.Of(t)
		return is && !asked[t.String()] && !asked[t.Provider] && trouble.Err.Kind.Passes()
	})
}

// passes reports whether what a wake failed for may be over in a while by itself. With
// several models that is so as long as it is with any one of them.
func passes(failed error) bool {
	if e, ok := errors.AsType[*unservedError](failed); ok {
		return e.passes
	}
	e, ok := errors.AsType[*llm.Error](failed)
	return !ok || e.Kind.Passes()
}

// line reads whom the user lets the agent ask, in the order in which that is done now.
func (w *wake) line() ([]llm.Target, error) {
	line, err := w.r.Line(w.ctx, w.agent.ID, usage(w.agent))
	if err != nil {
		return nil, err
	}
	if !line[0].Same(w.main) { // the user chose another
		w.main, w.served, w.absent = line[0], llm.Target{}, nil
	}
	if w.main.Provider == "" {
		w.absent, line = &llm.Error{Kind: llm.KindNotConnected}, line[1:]
	} else if trouble, is := w.r.Outages.Of(w.main); is {
		w.absent = trouble.Err
	}
	if i := slices.IndexFunc(line, w.served.Same); i > 0 {
		line = slices.Concat(line[i:i+1], line[:i], line[i+1:])
	}
	return line, nil
}

// next is the first of those not asked yet that is not known to be in trouble. When all
// are, it is the one that may be asked again the soonest, and not well.
func (w *wake) next(line []llm.Target, asked map[string]bool) (t llm.Target, well bool) {
	var soonest time.Time
	for _, one := range line {
		if asked[one.String()] || asked[one.Provider] {
			continue
		}
		trouble, is := w.r.Outages.Of(one)
		if !is {
			return one, true
		}
		if t.Provider == "" || trouble.Until.Before(soonest) {
			t, soonest = one, trouble.Until
		}
	}
	return t, false
}

// insteadOf is the model that the one in use answers for; nil when it is the main one.
func (w *wake) insteadOf() *timeline.Absent {
	if w.model.Same(w.main) || w.absent == nil {
		return nil
	}
	return &timeline.Absent{Provider: w.main.Provider, Model: w.main.Model, Kind: w.absent.Kind}
}

// tellStandIn keeps for the user that a backup answers here, if the main model needs
// them. What passes by itself is no news, and is on the timeline.
func (w *wake) tellStandIn(tx pgx.Tx) error {
	var raw []byte
	if w.insteadOf() != nil && w.absent.Kind.NeedsUser() {
		in := agents.StandIn{
			Provider: w.model.Provider, Model: w.model.Model, For: w.main.Model,
			Problem: problem(w.absent),
		}
		if trouble, is := w.r.Outages.Of(w.main); is && trouble.Named {
			in.Until = trouble.Until
		}
		var err error
		if raw, err = json.Marshal(in); err != nil {
			return err
		}
	}
	return dbq.New(tx).SetStandIn(w.ctx, dbq.SetStandInParams{MemberID: w.agent.Member, StandIn: raw})
}

func problem(e *llm.Error) agents.Problem {
	p := agents.Problem{Kind: e.Kind, Provider: e.Provider, Name: e.Name}
	if e.Err != nil {
		p.Detail = e.Err.Error()
	}
	return p
}
