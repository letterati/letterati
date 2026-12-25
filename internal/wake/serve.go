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
			// What the user has to know is what became of the main one.
			return cmp.Or(w.absent, last)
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
		if len(line) > 1 {
			w.r.Log.Warn("a model of several failed", "agent", w.agent.ID, "model", t.String(), "err", err)
		}
		if !e.Elsewhere() {
			return cmp.Or(w.absent, last)
		}
		w.r.Outages.Failed(t, e)
		asked[t.String()] = true
		if e.Kind.OfProvider() {
			asked[t.Provider] = true
		}
	}
}

// line reads whom the user lets the agent ask, in the order in which that is done now.
func (w *wake) line() ([]llm.Target, error) {
	line, err := w.r.Line(w.ctx, w.agent.ID)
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
