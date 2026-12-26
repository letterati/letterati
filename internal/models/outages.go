package models

import (
	"sync"
	"time"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/llm"
)

// How long a model is left alone after a failure of which its provider does not say
// how long it lasts: it doubles.
const (
	firstWait = time.Minute
	lastWait  = 30 * time.Minute
)

// Outage is what is known of a model that could not be asked.
type Outage struct {
	// Model is empty where it is the same with all of its provider's. Effort is not where
	// it is only that which the model does not take: with another it can be asked.
	Provider, Model, Effort string
	Err                     *llm.Error
	// Until is when it is asked again. It may be over: then nobody has asked since.
	Until time.Time
	// Named says that the provider named that time, and so expects to be well then.
	Named bool

	wait time.Duration
}

// Outages keeps which models are in trouble, for all agents together, so that not
// each of them has to find out by itself. That is in memory: a core that starts
// again asks once more, and knows.
type Outages struct {
	clock clock.Clock
	mu    sync.Mutex
	known map[llm.Target]Outage
}

// NewOutages returns one that knows of none.
func NewOutages(c clock.Clock) *Outages {
	return &Outages{clock: c, known: map[llm.Target]Outage{}}
}

// places are where an outage of a model may be kept.
func places(t llm.Target) []llm.Target {
	out := []llm.Target{{Provider: t.Provider}, {Provider: t.Provider, Model: t.Model}}
	if t.Effort != "" {
		out = append(out, llm.Target{Provider: t.Provider, Model: t.Model, Effort: t.Effort})
	}
	return out
}

// Of returns what keeps a model from being asked now, for the longest; false when
// nothing does.
func (o *Outages) Of(t llm.Target) (Outage, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	var most Outage
	for _, at := range places(t) {
		if one := o.known[at]; one.Until.After(o.clock.Now()) && one.Until.After(most.Until) {
			most = one
		}
	}
	return most, most.Err != nil
}

// Failed notes that a model could not be asked.
func (o *Outages) Failed(t llm.Target, err *llm.Error) {
	at := llm.Target{Provider: t.Provider, Model: t.Model}
	switch {
	case err.Kind.OfProvider():
		at.Model = ""
	case err.Kind == llm.KindEffort:
		at.Effort = t.Effort
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	now, was := o.clock.Now(), o.known[at]
	next := Outage{Provider: at.Provider, Model: at.Model, Effort: at.Effort, Err: err, Until: was.Until, wait: was.wait}
	switch {
	case err.RetryAfter > 0:
		next.Until, next.Named = now.Add(err.RetryAfter), true
	case !was.Until.After(now):
		next.wait = min(max(2*was.wait, firstWait), lastWait)
		next.Until = now.Add(next.wait)
	default:
		// Several agents asked at once, or all there is was in trouble: that is still
		// the same failure.
		next.Named = was.Named
	}
	o.known[at] = next
}

// Worked notes that a model answered.
func (o *Outages) Worked(t llm.Target) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, at := range places(t) {
		delete(o.known, at)
	}
}

// forget has all models of a provider asked again at once.
func (o *Outages) forget(provider string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for at := range o.known {
		if at.Provider == provider {
			delete(o.known, at)
		}
	}
}

// List returns what there is to tell of: what keeps a model from being asked now, and
// what stays as it is until the user does something about it.
func (o *Outages) List() []Outage {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []Outage
	for _, one := range o.known {
		if now := o.clock.Now(); one.Until.After(now) || one.Err.Kind.NeedsUser() && !one.Named {
			out = append(out, one)
		}
	}
	return out
}
