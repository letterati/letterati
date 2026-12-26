package presence

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
)

// The sounds for coding agents are heard wherever the user looks, on a page behind
// another tab too, and such a page does not report. So it is not known here which
// pages could make one: all are told of it, those that can ask for it, and the one
// that was used last gets it. One that is asleep does not ask, and is not waited for.

const (
	// gathers is how long the pages have to ask before one is chosen.
	gathers = 500 * time.Millisecond
	// expires is how long there is a sound to ask for.
	expires = 3 * time.Second
)

// CodingSound is one that is to be made for a coding agent.
type CodingSound struct {
	// Number is a higher one for each.
	Number int64
	ID     uuid.UUID
	// NeedsUser says that something failed or waits for approval. Otherwise it is done.
	NeedsUser bool
}

type codingSounds struct {
	// number is that of the last one, and open are those that may still be made.
	number int64
	open   []*offer
	// last is when the last one was made, and lastNeed the last that needs the user.
	last, lastNeed time.Time
}

type offer struct {
	CodingSound
	at time.Time
	// claims are the pages that ask for it, with how long ago each was used.
	claims map[*claim]time.Duration
	// settled says that a page makes it, or that nobody does.
	settled bool
}

// claim is a page that asks. It is not empty, so that each has another address.
type claim struct{ _ byte }

// offer tells the pages of a sound.
func (s *Service) offer(needsUser bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Clock.Now()
	c := &s.coding
	c.open = slices.DeleteFunc(c.open, func(o *offer) bool { return now.Sub(o.at) >= expires })
	c.number++
	c.open = append(c.open, &offer{CodingSound: CodingSound{Number: c.number, ID: uuid.New(), NeedsUser: needsUser}, at: now, claims: map[*claim]time.Duration{}})
	s.Bell.Ring()
}

// CodingSounds returns those that came after one, and the number of the last there
// was.
func (s *Service) CodingSounds(after int64) ([]CodingSound, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []CodingSound
	for _, o := range s.coding.open {
		if o.Number > after {
			out = append(out, o.CodingSound)
		}
	}
	return out, s.coding.number
}

// ClaimCodingSound says whether the page that asks, and was used idle ago, makes a
// sound. It waits until the others had their chance.
func (s *Service) ClaimCodingSound(ctx context.Context, id uuid.UUID, idle time.Duration) bool {
	me := &claim{}
	s.mu.Lock()
	i := slices.IndexFunc(s.coding.open, func(o *offer) bool { return o.ID == id })
	if i < 0 || s.coding.open[i].settled {
		s.mu.Unlock()
		return false
	}
	o := s.coding.open[i]
	o.claims[me] = idle
	chosen := s.Clock.After(o.at.Add(gathers).Sub(s.Clock.Now()))
	s.mu.Unlock()
	select {
	case <-chosen:
	case <-ctx.Done():
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		delete(o.claims, me)
		return false
	}
	now := s.Clock.Now()
	if o.settled || now.Sub(o.at) >= expires {
		return false
	}
	for _, other := range o.claims {
		if other < idle {
			return false
		}
	}
	o.settled = true
	// One that needs the user is not lost behind one that says that something is done.
	before := s.coding.last
	if o.NeedsUser {
		before = s.coding.lastNeed
	}
	if !before.IsZero() && now.Sub(before) < apart {
		return false
	}
	s.coding.last = now
	if o.NeedsUser {
		s.coding.lastNeed = now
	}
	return true
}
