// Package presence knows whether the user is at a page of the Web UI, and has
// one page make a sound when an agent spoke to them, or a coding agent is done or
// needs them.
//
// A page tells of itself every few seconds while it can be seen. All of it is
// kept in memory: it is only true for some seconds anyway, and after a start of
// the core the pages tell it anew.
package presence

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
)

const (
	// inUse is how long after the user last did something at a page they still
	// count as being there, unless they chose otherwise.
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
	// Session is what the login is known by that the page has: auth.SessionKey. All tabs of
	// a browser have one.
	Session string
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

// shows says whether what agents say can be seen on the page, though perhaps nobody looks.
func (p page) shows() bool { return p.Visible && !p.InAdministration }

// Options configures a Service.
type Options struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
	Log   *slog.Logger
	Bell  *bell.Bell
	// InUse is how long after the user last did something at a page they still count as
	// being there; 15 minutes when it is not set.
	InUse time.Duration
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
	// shown is when a page last reported that it can be seen, by its session.
	shown map[string]time.Time
	sound Sound
	// sounded is when the last sound of a message was made.
	sounded time.Time
	coding  codingSounds
}

// New returns a service that knows of no page yet.
func New(o Options) *Service {
	o.InUse = cmp.Or(o.InUse, inUse)
	return &Service{Options: o, since: o.Clock.Now(), pages: map[uuid.UUID]page{}, shown: map[string]time.Time{}}
}

// AwayAfter is how long after the user last did something at a page they still count as
// being there.
func (s *Service) AwayAfter() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.InUse
}

// SetAwayAfter makes that 10 or 15 minutes, for all pages and for whatever goes by it.
func (s *Service) SetAwayAfter(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := dbq.New(s.Pool).SetAwayMinutes(ctx, int32(d/time.Minute)); err != nil { //nolint:gosec // 10 or 15
		return fmt.Errorf("set when the user counts as away: %w", err)
	}
	s.InUse = d
	if len(s.present()) > 0 {
		s.seen = s.Clock.Now()
	}
	s.came.Ring()
	s.Bell.Ring()
	return nil
}

// Report takes in what a page says of itself.
func (s *Service) Report(r Report) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Clock.Now()
	for id, p := range s.pages {
		// By then its last use is too long ago, whatever it still says.
		if now.Sub(p.at) >= s.InUse {
			delete(s.pages, id)
		}
	}
	maps.DeleteFunc(s.shown, func(_ string, at time.Time) bool { return now.Sub(at) >= inUse })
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
	if p.shows() {
		s.shown[r.Session] = now
	}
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

// Seen is when a page last reported that the user is there, and when one last reported that
// it can be seen, by its session. Both only go forward, and nobody knows of what was before
// the core started.
func (s *Service) Seen() (at time.Time, shown map[string]time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seen, maps.Clone(s.shown)
}

// Showing are the sessions of the pages that can be seen now, whether or not the user does
// anything there.
func (s *Service) Showing() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, out := s.Clock.Now(), [][]byte{}
	for _, p := range s.pages {
		if p.shows() && now.Sub(p.at) < lease {
			out = append(out, []byte(p.Session))
		}
	}
	return out
}

// Came returns a channel that closes with the next report of any page.
func (s *Service) Came() <-chan struct{} { return s.came.Next() }

func (s *Service) present() []page {
	now := s.Clock.Now()
	var out []page
	for _, p := range s.pages {
		if p.shows() && now.Sub(p.at) < lease && p.used.After(s.elsewhere) && now.Sub(p.used) < s.InUse {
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
