package wake

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"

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
	line, err := w.r.Line(w.ctx, w.agent.ID)
	if err != nil {
		return err
	}
	if main := line[0]; !main.Same(w.main) {
		w.main, w.served, w.absent = main, llm.Target{}, nil // the user chose another
	}
	if w.main.Provider == "" {
		w.absent = &llm.Error{Kind: llm.KindNotConnected}
	}
	line = slices.DeleteFunc(line, func(t llm.Target) bool { return t.Provider == "" })
	if i := slices.IndexFunc(line, w.served.Same); i > 0 {
		line = slices.Concat(line[i:i+1], line[:i], line[i+1:])
	}

	down := map[string]bool{} // the providers of which none can be asked, as was found just now
	for _, t := range w.reachable(line) {
		if down[t.Provider] {
			continue
		}
		w.use(t)
		err := do()
		if err == nil {
			w.r.Outages.Worked(t)
			w.served = t
			return nil
		}
		e, ok := errors.AsType[*llm.Error](err)
		if !ok {
			return err
		}
		main := t.Same(w.main)
		if main {
			w.absent = e
		}
		if !e.Elsewhere() {
			if !main {
				w.r.Log.Warn("a backup model refused a request", "agent", w.agent.ID, "model", t.String(), "err", err)
				return w.absent // what the user has to know is what became of the first
			}
			return err
		}
		w.r.Outages.Failed(t, e)
		down[t.Provider] = e.Kind.OfProvider()
		if len(line) > 1 {
			w.r.Log.Warn("a model cannot be asked", "agent", w.agent.ID, "model", t.String(), "err", err)
		}
	}
	return w.absent
}

// reachable are those of a line that are not known to be in trouble. When all are, it is
// all of them, and first those that may be well again the soonest: to ask is better
// than to do nothing.
func (w *wake) reachable(line []llm.Target) []llm.Target {
	var out []llm.Target
	until := map[string]int64{}
	for _, t := range line {
		trouble, is := w.r.Outages.Of(t)
		if !is {
			out = append(out, t)
			continue
		}
		until[t.String()] = trouble.Until.UnixNano()
		if t.Same(w.main) {
			w.absent = trouble.Err
		}
	}
	if len(out) > 0 {
		return out
	}
	return slices.SortedStableFunc(slices.Values(line), func(a, b llm.Target) int {
		return cmp.Compare(until[a.String()], until[b.String()])
	})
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
