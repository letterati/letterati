// Package presence knows whether the user is at a page of the Web UI, and has
// one page make a sound when an agent spoke to them, or a coding agent is done or
// needs them.
//
// A page tells of itself every few seconds while it can be seen. All of it is
// kept in memory: it is only true for some seconds anyway, and after a start of
// the core the pages tell it anew.
package presence

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
)

const (
	// inUse is how long after the user last did something at a page they still
	// count as being there.
	inUse = 15 * time.Minute
	// lease is how long a report holds. A page reports every five seconds, so one
	// report may get lost.
	lease = 15 * time.Second
	// open is how long a page that has not said that it went away still counts as showing
	// what it showed: whoever loses the connection for a moment has not left.
	open = 3 * time.Minute
	// first is how long after a start of the core it takes until every page that
	// is open has reported.
	first = 10 * time.Second
)

// Report is what a page says of itself.
type Report struct {
	Page uuid.UUID
	// Number counts the page's reports. One that arrives behind a later one says
	// nothing any more.
	Number int64
	// Visible says that the page can be seen on the screen.
	Visible bool
	// Uses counts how often the user did something at the page, and Idle is how
	// long ago the last time was. With 0 uses it means nothing.
	Uses int64
	Idle time.Duration
	// Focused says that the window it is in has the focus.
	Focused bool
	// InAdministration says that it is a page of the administration, where nobody sees
	// what agents say.
	InAdministration bool
	// Open is the conversation the page shows, whatever the user does; Nil when it
	// shows none.
	Open uuid.UUID
	// MessageSounds says that the page may make the sound of a new message, and can.
	MessageSounds bool
}

type page struct {
	Report
	at, used time.Time
}

// Options configures a Service.
type Options struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
	Log   *slog.Logger
	Bell  *bell.Bell
}

// Service knows the pages.
type Service struct {
	Options
	// since is when it began to listen, and came rings with each report.
	since time.Time
	came  bell.Bell

	mu    sync.Mutex
	pages map[uuid.UUID]page
	// elsewhere is when the user last spoke on a messaging platform, and seen when a page
	// last reported that they are there.
	elsewhere, seen time.Time
	sound           Sound
	// sounded is when the last sound of a message was made.
	sounded time.Time
	coding  codingSounds
}

// New returns a service that knows of no page yet.
func New(o Options) *Service {
	return &Service{Options: o, since: o.Clock.Now(), pages: map[uuid.UUID]page{}}
}

// Report takes in what a page says of itself.
func (s *Service) Report(r Report) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Clock.Now()
	for id, p := range s.pages {
		// By then its last use is too long ago, whatever it still says.
		if now.Sub(p.at) >= inUse {
			delete(s.pages, id)
		}
	}
	old, known := s.pages[r.Page]
	if known && r.Number <= old.Number {
		return
	}
	p := page{Report: r, at: now}
	if r.Uses > 0 {
		p.used = now.Add(-max(0, r.Idle))
		// The same use, told again by a report that took longer to get here, was
		// no later for that.
		if known && r.Uses == old.Uses && old.used.Before(p.used) {
			p.used = old.used
		}
	}
	s.pages[r.Page] = p
	if len(s.present()) > 0 {
		s.seen = now
	}
	s.came.Ring()
}

// Elsewhere says that the user spoke on a messaging platform then. They have left
// every page they did nothing at since, though it may still be on a screen.
func (s *Service) Elsewhere(at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if at.After(s.elsewhere) {
		s.elsewhere = at
	}
}

// Present reports whether the user is at any page now where they talk with agents:
// they can see it, and did something there not long ago, and later than they spoke
// elsewhere.
func (s *Service) Present() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.present()) > 0
}

// PresentSince reports whether the user is at a page now, as Present does, or was at some
// time after another.
func (s *Service) PresentSince(at time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.present()) > 0 || s.seen.After(at)
}

func (s *Service) present() []page {
	now := s.Clock.Now()
	var out []page
	for _, p := range s.pages {
		if p.Visible && !p.InAdministration && now.Sub(p.at) < lease && p.used.After(s.elsewhere) && now.Sub(p.used) < inUse {
			out = append(out, p)
		}
	}
	return out
}

// At reports whether some page shows a conversation, and can be seen. It does not matter
// whether the user does anything there: whoever has it on the screen may be reading.
func (s *Service) At(conversation uuid.UUID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Clock.Now()
	for _, p := range s.pages {
		if p.Visible && p.Open == conversation && now.Sub(p.at) < open {
			return true
		}
	}
	return false
}

// Known reports whether it can be told that the user is at no page. Right after
// a start of the core the pages have not reported yet.
func (s *Service) Known() bool { return s.Clock.Now().Sub(s.since) >= first || s.Present() }

// Wait waits until it is Known.
func (s *Service) Wait(ctx context.Context) error {
	for {
		came := s.came.Next()
		if s.Known() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-came:
		case <-s.Clock.After(first - s.Clock.Now().Sub(s.since)):
		}
	}
}
