package models

import (
	"slices"
	"time"

	"github.com/letterati/letterati/internal/llm"
)

// Round is one way through a list, until a model has done what it is for. Whoever has more
// than one model to ask goes by the same rules with it: in the order of the user, but for
// those that are known to be in trouble.
type Round struct {
	outages *Outages
	asked   map[string]bool // by model, or by provider where none of its can be asked
	allDown bool
}

// Round begins one.
func (o *Outages) Round() *Round { return &Round{outages: o, asked: map[string]bool{}} }

// Next is whom to ask now: the first that was not asked yet and is not known to be in
// trouble. When all are from the beginning, they are asked all the same, first the one that
// may be asked again the soonest: that is better than to do nothing. It is false when
// nobody is left. The list may be another one each time, since a call may take minutes to
// fail, and what the user has taken out of it meanwhile must not be asked any more.
func (r *Round) Next(line []llm.Target) (llm.Target, bool) {
	t, well := r.soonest(line)
	r.allDown = r.allDown || len(r.asked) == 0 && !well
	return t, t.Provider != "" && (well || r.allDown)
}

func (r *Round) soonest(line []llm.Target) (t llm.Target, well bool) {
	var soonest time.Time
	for _, one := range line {
		if r.was(one) {
			continue
		}
		trouble, is := r.outages.Of(one)
		if !is {
			return one, true
		}
		if t.Provider == "" || trouble.Until.Before(soonest) {
			t, soonest = one, trouble.Until
		}
	}
	return t, false
}

// Worked notes that a model answered.
func (r *Round) Worked(t llm.Target) { r.outages.Worked(t) }

// Failed notes that a model could not be asked, so that the others are.
func (r *Round) Failed(t llm.Target, err *llm.Error) {
	r.outages.Failed(t, err)
	r.Leave(t)
	if err.Kind.OfProvider() {
		r.asked[t.Provider] = true
	}
}

// Leave has the others asked, without a word on whether the model is in trouble.
func (r *Round) Leave(t llm.Target) { r.asked[t.String()] = true }

// Passes reports whether one of those that were left alone is in trouble that passes.
func (r *Round) Passes(line []llm.Target) bool {
	return slices.ContainsFunc(line, func(t llm.Target) bool {
		trouble, is := r.outages.Of(t)
		return is && !r.was(t) && trouble.Err.Kind.Passes()
	})
}

func (r *Round) was(t llm.Target) bool { return r.asked[t.String()] || r.asked[t.Provider] }
