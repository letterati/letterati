// Package push has the user's browsers show a notification when an agent wrote and they are
// at no page. It goes through the push service of each browser (Web Push), says which agent
// wrote and never what.
//
// A notification may be lost, and is then not made up for: the words stand on the web in any
// case. None is ever sent twice.
package push

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/presence"
	"github.com/letterati/letterati/internal/vault"
)

const (
	// after is how long it takes until a notification goes: whoever is about to look needs
	// none, and what an agent says meanwhile goes with it.
	after = 10 * time.Second
	// lapse is how long after the words it may go at the latest.
	lapse = 10 * time.Minute
	// most is how often it is tried when the push service asks for that.
	most = 3
	// longestSleep is how long the worker sleeps at most, in case a ring got lost with the
	// database.
	longestSleep = 30 * time.Second
)

// The states of a push in the database.
const (
	waiting = "waiting"
	over    = "over"
)

// Options configures a Service.
type Options struct {
	Pool  *pgxpool.Pool
	Vault *vault.Vault
	Clock clock.Clock
	Log   *slog.Logger
	Bell  *bell.Bell
	// Presence knows whether the user is at a page.
	Presence *presence.Service
	// Origin is that of the Web UI, by which the push services know who sends. Without it
	// there are no notifications.
	Origin string
}

// Service keeps the devices and sends to them.
type Service struct {
	Options
	keys   keys
	client pusher
	// signing is held while the authorization for a push service is looked up or renewed.
	signing sync.Mutex
}

// New returns a service. It makes the keys it signs with when there are none yet.
func New(ctx context.Context, o Options) (*Service, error) {
	s := &Service{Options: o, client: newClient()}
	if o.Origin == "" {
		return s, nil
	}
	if err := s.loadKeys(ctx); err != nil {
		return nil, fmt.Errorf("the keys of browser notifications: %w", err)
	}
	return s, nil
}

// PublicKey is what a browser subscribes with; empty when there are no notifications.
func (s *Service) PublicKey() string { return s.keys.Public }

// Receives reports whether any device receives notifications now.
func (s *Service) Receives(ctx context.Context, tx pgx.Tx) (bool, error) {
	if s.PublicKey() == "" {
		return false, nil
	}
	return dbq.New(tx).PushReceives(ctx, s.Clock.Now())
}

// Queue writes down that the user's devices are to tell of what an agent has just said in
// its main conversation, in the transaction that says it. It is for what stands on the web
// alone. It reports whether any device may do so. Whatever goes wrong with it, the words
// are said.
func (s *Service) Queue(ctx context.Context, tx pgx.Tx, agent uuid.UUID, said []int64) bool {
	if s.PublicKey() == "" || s.Presence.Present() {
		return false
	}
	var n int64
	now := s.Clock.Now()
	err := pgx.BeginFunc(ctx, tx, func(tx pgx.Tx) (err error) {
		n, err = dbq.New(tx).QueuePushes(ctx, dbq.QueuePushesParams{
			AgentID: agent, Events: said, Showing: s.Presence.Showing(), Now: now, DueAt: now.Add(after), ExpiresAt: now.Add(lapse),
		})
		return err
	})
	if err != nil {
		s.Log.Warn("write down a browser notification", "agent", agent, "err", err)
		return false
	}
	return n > 0
}

// Run sends what is due until ctx ends.
func (s *Service) Run(ctx context.Context) {
	if s.PublicKey() == "" {
		return
	}
	// Until then it cannot tell whether the user is at a page.
	if s.Presence.Wait(ctx) != nil {
		return
	}
	for ctx.Err() == nil {
		ring, came := s.Bell.Next(), s.Presence.Came()
		wait, err := s.next(ctx)
		if err != nil && ctx.Err() == nil {
			s.Log.Error("send a browser notification", "err", err)
			wait = longestSleep
		}
		if wait <= 0 {
			continue
		}
		select {
		case <-ctx.Done():
		case <-ring:
		case <-came:
		case <-s.Clock.After(min(wait, longestSleep)):
		}
	}
}

// next sends to one device what one agent said, and returns how long there is nothing more
// to do. Only Run calls it, so that nothing else is being sent at the time.
func (s *Service) next(ctx context.Context) (time.Duration, error) {
	q := dbq.New(s.Pool)
	if err := q.LeavePushes(ctx); err != nil {
		return 0, err
	}
	if err := s.withdraw(ctx, q); err != nil {
		return 0, err
	}
	row, err := q.NextPush(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return longestSleep, nil
	}
	if err != nil {
		return 0, err
	}
	now := s.Clock.Now()
	if row.DueAt.After(now) {
		return row.DueAt.Sub(now), nil
	}
	claimed, err := q.ClaimPushes(ctx, dbq.ClaimPushesParams{DeviceID: row.DeviceID, AgentID: row.AgentID, Now: now})
	if err != nil {
		return 0, err
	}
	end := dbq.EndPushesParams{DeviceID: row.DeviceID, AgentID: row.AgentID, State: over, DueAt: now}
	to, err := q.PushToSend(ctx, dbq.PushToSendParams{DeviceID: row.DeviceID, AgentID: row.AgentID, EventID: claimed.EventID, Now: now})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && s.sees(to.PushDevice.Session) {
		return 0, q.EndPushes(ctx, end)
	}
	if err != nil {
		return 0, err
	}
	n := notification{Agent: row.AgentID.String(), Name: to.AgentName, Event: claimed.EventID, Unread: to.Unread}
	if to.Handle != nil {
		n.Handle = *to.Handle
	}
	// Once it is on its way, what becomes of it is worth waiting for though the core stops.
	ctx = context.WithoutCancel(ctx)
	result, retryAfter := s.send(ctx, to.PushDevice, n, claimed.ExpiresAt.Sub(now))
	if result == Busy && claimed.Attempts < most {
		wait := 5 * time.Second
		if claimed.Attempts > 1 {
			wait = 30 * time.Second
		}
		if due := s.Clock.Now().Add(max(wait, retryAfter)); due.Before(claimed.ExpiresAt) {
			end.State, end.DueAt = waiting, due
		}
	}
	return 0, pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := s.record(ctx, tx, to.PushDevice, result); err != nil {
			return err
		}
		return dbq.New(tx).EndPushes(ctx, end)
	})
}

// withdraw takes back what is not to go any more since the user was at a page after it was
// said, or it could be seen in the same browser.
func (s *Service) withdraw(ctx context.Context, q *dbq.Queries) error {
	at, shown := s.Presence.Seen()
	if err := q.WithdrawPushes(ctx, dbq.WithdrawPushesParams{PresentAt: at, Now: s.Clock.Now()}); err != nil {
		return err
	}
	for session, at := range shown {
		if err := q.WithdrawPushesOf(ctx, dbq.WithdrawPushesOfParams{Session: []byte(session), ShownAt: at}); err != nil {
			return err
		}
	}
	return nil
}

// sees reports whether the user is at a page now, or one can be seen in the browser with
// that session.
func (s *Service) sees(session []byte) bool {
	if s.Presence.Present() {
		return true
	}
	for _, one := range s.Presence.Showing() {
		if string(one) == string(session) {
			return true
		}
	}
	return false
}

// record writes down what became of the last thing that was sent to a device.
func (s *Service) record(ctx context.Context, tx pgx.Tx, d dbq.PushDevice, r Result) error {
	return dbq.New(tx).RecordPushResult(ctx, dbq.RecordPushResultParams{ID: d.ID, Revision: d.Revision, Result: string(r), Gone: r == Gone})
}
