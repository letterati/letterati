package forward

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
)

// What was let through goes on for as long as it may, and no longer: a WebSocket stays
// open for days. So all that goes on is looked at again whenever anything has changed.

const (
	// lookEvery is when it is looked at again although nobody said that anything has
	// changed, such as that a session has run out.
	lookEvery = 15 * time.Second
	// lookWithin bounds that. What was not looked at by then is cut off.
	lookWithin = 10 * time.Second
	// strangers is how many requests of others than the user go to one Space at once.
	// The rest wait, so that the user always gets through.
	strangers = 64
)

// errCut is why a request is over that may not go on.
var errCut = errors.New("this may not go on")

// pass is a request that goes on, and by what it was let through: a sign-in, or none,
// as anybody.
type pass struct {
	forward     uuid.UUID
	name, token string
	cut         context.CancelCauseFunc
}

type live struct {
	mu sync.Mutex
	// round counts how often all was looked at: a request that was let through by what
	// was read before the last time may have been so wrongly.
	round uint64
	all   map[*pass]struct{}
	turns map[uuid.UUID]*turns
}

// turns are the requests of strangers to one Space, how many of them there are, and
// room for those that go on.
type turns struct {
	n    int
	room chan struct{}
}

func (l *live) now() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.round
}

// add has a request go on that was let through in a round. It fails when that round is
// over, and all has to be looked up again.
func (l *live) add(ctx context.Context, round uint64, p *pass) (context.Context, func(), bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.round != round {
		return nil, nil, false
	}
	ctx, p.cut = context.WithCancelCause(ctx)
	if l.all == nil {
		l.all = map[*pass]struct{}{}
	}
	l.all[p] = struct{}{}
	return ctx, func() {
		p.cut(nil)
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.all, p)
	}, true
}

// turn waits until a stranger's request may go to a Space, and returns what to call
// when it is over.
func (l *live) turn(ctx context.Context, space uuid.UUID) (func(), error) {
	l.mu.Lock()
	t := l.turns[space]
	if t == nil {
		if l.turns == nil {
			l.turns = map[uuid.UUID]*turns{}
		}
		t = &turns{room: make(chan struct{}, strangers)}
		l.turns[space] = t
	}
	t.n++
	l.mu.Unlock()
	over := func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if t.n--; t.n == 0 {
			delete(l.turns, space)
		}
	}
	select {
	case t.room <- struct{}{}:
		return func() { <-t.room; over() }, nil
	case <-ctx.Done():
		over()
		return nil, ctx.Err()
	}
}

// next begins a round and returns what goes on.
func (l *live) next() []*pass {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.round++
	out := make([]*pass, 0, len(l.all))
	for p := range l.all {
		out = append(out, p)
	}
	return out
}

// Recheck cuts off what may no longer go on, and what nobody can look up. It is called
// after a change was committed, and returns once that holds.
func (s *Service) Recheck(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lookWithin)
	defer cancel()
	type way struct {
		forward uuid.UUID
		token   string
	}
	may, n := map[way]bool{}, 0
	for _, p := range s.live.next() {
		w := way{p.forward, p.token}
		if _, looked := may[w]; !looked {
			f, err := s.find(ctx, p.name)
			ok := err == nil && f.ID == p.forward
			if ok && !f.Public {
				ok, err = s.signedIn(ctx, f.ID, p.token)
			}
			if err != nil && !errors.Is(err, ErrNotFound) {
				s.o.Log.Error("look whether a port forward may go on", "forward", p.forward, "err", err)
			}
			may[w] = ok && err == nil
		}
		if !may[w] {
			p.cut(errCut)
			n++
		}
	}
	if n > 0 {
		s.o.Log.Info("requests to port forwards cut off", "requests", n)
	}
}

// Run looks at what goes on whenever something changes, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	for {
		rung := s.o.Bell.Next()
		s.Recheck(ctx)
		select {
		case <-ctx.Done():
			return
		case <-rung:
		case <-s.o.Clock.After(lookEvery):
		}
	}
}
