package wake

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/timeline"
)

// serve does something that a model is asked for: with the first of the agent's list
// that can be asked. Everything goes on with each as if the user had chosen it just now,
// its context too.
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
		if last = e; t.Same(w.first) {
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
// it is what became of the first one, which is what there is to do something about.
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
	var first llm.Target
	if len(line) > 0 {
		first = line[0]
	}
	if !first.Same(w.first) { // the user chose another
		w.first, w.served, w.absent = first, llm.Target{}, nil
	}
	if first.Provider == "" {
		w.absent = &llm.Error{Kind: llm.KindNotConnected}
	} else if trouble, is := w.r.Outages.Of(first); is {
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

// insteadOf is the first model of the list, where the one in use answers in its place;
// nil when it is that one itself.
func (w *wake) insteadOf() *timeline.Absent {
	if w.model.Same(w.first) || w.absent == nil {
		return nil
	}
	return &timeline.Absent{Provider: w.first.Provider, Model: w.first.Model, Kind: w.absent.Kind}
}

// tellReplaced tells the user in the conversation that another model answers there from
// this step on, if the first one needs them. It is told once, and not again before the
// first one has answered there. What passes by itself is no news, and is on the timeline.
func (w *wake) tellReplaced(tx pgx.Tx, step int64) error {
	q, instead := dbq.New(tx), w.insteadOf()
	if instead == nil {
		return q.SetReplaced(w.ctx, dbq.SetReplacedParams{MemberID: w.agent.Member})
	}
	if !instead.Kind.NeedsUser() {
		return nil
	}
	raw, err := json.Marshal(instead)
	if err != nil {
		return err
	}
	if news, err := q.IsReplacedNews(w.ctx, dbq.IsReplacedNewsParams{MemberID: w.agent.Member, Replaced: raw}); err != nil || !news {
		return err
	}
	// Several agents of a room may share a list, and the user needs one word for all. They
	// may come here at once, and then the second waits until the first is seen. The lock
	// comes before the member, as everybody who needs both does.
	if err := q.LockInstallation(w.ctx); err != nil {
		return err
	}
	if err := q.SetReplaced(w.ctx, dbq.SetReplacedParams{MemberID: w.agent.Member, Replaced: raw}); err != nil {
		return err
	}
	if told, err := q.IsReplacedToo(w.ctx, dbq.IsReplacedTooParams{ConversationID: w.agent.Conversation, MemberID: w.agent.Member, Replaced: raw}); err != nil || told {
		return err
	}
	_, _, err = events.Record(w.ctx, tx, events.New{
		RequestID: "replaced:" + w.agent.ID.String() + ":" + strconv.FormatInt(step, 10), Kind: events.KindReplaced,
		Conversation: w.agent.Conversation, Author: w.agent.Member, At: w.r.Clock.Now(), TZ: w.zone,
		Payload: events.Replaced{Provider: w.first.Provider, Model: w.first.Model, Kind: string(instead.Kind), Name: w.absent.Name, By: w.model.Model, ByProvider: w.model.Provider},
	})
	return err
}

func problem(e *llm.Error) agents.Problem {
	p := agents.Problem{Kind: e.Kind, Provider: e.Provider, Name: e.Name}
	if e.Err != nil {
		p.Detail = e.Err.Error()
	}
	return p
}
