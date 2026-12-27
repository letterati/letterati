// Package auth logs the owner in. An installation has one owner, and there is
// no password: whoever can read the core's log or run commands beside it gets
// a one-time code, and the code opens a session. So does a passkey that was
// added in one; the code is what is left when that is lost.
//
// Codes and session tokens are only compared, never read back, so the
// database holds nothing but their hashes.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
)

const (
	// CodeTTL is how long a code asked for on the command line works.
	CodeTTL = 15 * time.Minute

	// SessionTTL is how long a session lasts without being used. Using it
	// extends it, at most once per renewEvery.
	SessionTTL = 30 * 24 * time.Hour
	renewEvery = 24 * time.Hour

	// Failed logins are counted together, wherever they come from: there is
	// one owner, and behind a proxy all addresses may look the same.
	failureLimit  = 10
	failureWindow = 15 * time.Minute

	// Crockford's base32 leaves out I, L, O and U, so a code survives being
	// read off a terminal and typed by hand.
	codeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	codeLength   = 12
)

var (
	// ErrInvalidCode means the code is wrong, used, replaced or expired.
	ErrInvalidCode = errors.New("invalid, used or expired login code")
	// ErrTooManyFailures means logging in is closed for a while.
	ErrTooManyFailures = errors.New("too many failed logins; wait and try again")
	// ErrNoSession means the token belongs to no live session.
	ErrNoSession = errors.New("no session")
)

// Service issues codes and keeps sessions.
type Service struct {
	pool  *pgxpool.Pool
	clock clock.Clock
	log   *slog.Logger

	mu sync.Mutex
	// failures are the codes that were wrong, and begun the logins with a
	// passkey. Each has its own limit: whoever uses up the one leaves the other.
	failures, begun window
	// challenges are those that no browser has answered yet, by their ids. A
	// core that starts anew knows none, and one tries again.
	challenges map[string]challenge
}

// New returns the service.
func New(pool *pgxpool.Pool, c clock.Clock, log *slog.Logger) *Service {
	return &Service{pool: pool, clock: c, log: log, challenges: map[string]challenge{}}
}

// window counts what happens within failureWindow, from the first of it on.
type window struct {
	count int
	from  time.Time
}

func (w *window) so(now time.Time) int {
	if !now.Before(w.from.Add(failureWindow)) {
		w.count = 0
	}
	return w.count
}

func (w *window) add(now time.Time) int {
	if w.so(now) == 0 {
		w.from = now
	}
	w.count++
	return w.count
}

// IssueCode returns a new login code, which takes the place of any other. A
// ttl of 0 is for the code that a new installation tells by itself: it works
// until it is used or replaced, and there is none, "", while one that was asked
// for still works. Whoever starts a new core and asks for a code at once would
// otherwise get one that the core replaces a moment later.
func (s *Service) IssueCode(ctx context.Context, ttl time.Duration) (string, error) {
	code, now := newCode(), s.clock.Now()
	var expires *time.Time
	if ttl > 0 {
		at := now.Add(ttl)
		expires = &at
	}
	n, err := dbq.New(s.pool).PutLoginCode(ctx, dbq.PutLoginCodeParams{CodeHash: hash(code), ExpiresAt: expires, Now: now})
	if err != nil {
		return "", fmt.Errorf("store the login code: %w", err)
	}
	if n == 0 {
		return "", nil
	}
	return code[:4] + "-" + code[4:8] + "-" + code[8:], nil
}

// Login uses up a code and opens a session. It returns the session's token.
func (s *Service) Login(ctx context.Context, code string) (token string, err error) {
	err = s.useCode(ctx, code, func(q *dbq.Queries) error {
		if err := q.ClaimInstallation(ctx, s.clock.Now()); err != nil {
			return err
		}
		token, err = s.open(ctx, q)
		return err
	})
	if err != nil {
		return "", err
	}
	s.log.Info("logged in to the Web UI")
	return token, nil
}

// useCode uses up a code, and does then in the same transaction.
func (s *Service) useCode(ctx context.Context, code string, then func(q *dbq.Queries) error) error {
	if s.closed() {
		return ErrTooManyFailures
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		n, err := q.UseLoginCode(ctx, dbq.UseLoginCodeParams{CodeHash: hash(normalize(code)), Now: s.clock.Now()})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrInvalidCode
		}
		return then(q)
	})
	switch {
	case errors.Is(err, ErrInvalidCode):
		s.failed()
		return err
	case err != nil:
		return fmt.Errorf("use a login code: %w", err)
	}
	return nil
}

// open begins a session and returns its token.
func (s *Service) open(ctx context.Context, q *dbq.Queries) (string, error) {
	token, now := newToken(), s.clock.Now()
	if err := q.DeleteExpiredWebSessions(ctx, now); err != nil {
		return "", err
	}
	return token, q.InsertWebSession(ctx, dbq.InsertWebSessionParams{TokenHash: hash(token), CreatedAt: now, ExpiresAt: now.Add(SessionTTL)})
}

// closed reports whether too many codes were wrong in the current window.
func (s *Service) closed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failures.so(s.clock.Now()) >= failureLimit
}

func (s *Service) failed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failures.add(s.clock.Now()) == failureLimit {
		s.log.Warn("too many failed logins; refusing more for a while", "failures", failureLimit, "window", failureWindow)
	}
}

// Check reports whether token belongs to a live session, with ErrNoSession
// when it does not.
func (s *Service) Check(ctx context.Context, token string) error {
	_, err := s.expiry(ctx, token)
	return err
}

// Use is Check for a session that is being used. It reports whether that
// extended the session by another SessionTTL, so the cookie can follow.
func (s *Service) Use(ctx context.Context, token string) (renewed bool, err error) {
	expires, err := s.expiry(ctx, token)
	if err != nil {
		return false, err
	}
	next := s.clock.Now().Add(SessionTTL)
	if next.Sub(expires) < renewEvery {
		return false, nil
	}
	if err := dbq.New(s.pool).RenewWebSession(ctx, dbq.RenewWebSessionParams{TokenHash: hash(token), ExpiresAt: next}); err != nil {
		return false, fmt.Errorf("renew the session: %w", err)
	}
	return true, nil
}

func (s *Service) expiry(ctx context.Context, token string) (time.Time, error) {
	at, err := dbq.New(s.pool).WebSessionExpiry(ctx, dbq.WebSessionExpiryParams{TokenHash: hash(token), Now: s.clock.Now()})
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, ErrNoSession
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("look up the session: %w", err)
	}
	return at, nil
}

// Logout ends the session of token, if there is one.
func (s *Service) Logout(ctx context.Context, token string) error {
	if err := dbq.New(s.pool).DeleteWebSession(ctx, hash(token)); err != nil {
		return fmt.Errorf("log out: %w", err)
	}
	return nil
}

// SessionKey is what the database knows the session of token by, for what is to end
// together with it.
func SessionKey(token string) []byte { return hash(token) }

// hash needs no salt or stretching: codes have 60 random bits and work once,
// tokens have 256.
func hash(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

func newCode() string {
	b := make([]byte, codeLength)
	_, _ = rand.Read(b) // never fails
	for i := range b {
		b[i] = codeAlphabet[b[i]&31]
	}
	return string(b)
}

func newToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails
	return base64.RawURLEncoding.EncodeToString(b)
}

// normalize accepts lower case, any grouping, and the letters people take for
// digits.
func normalize(code string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '-', ' ', '\t', '\r', '\n':
			return -1
		case 'O':
			return '0'
		case 'I', 'L':
			return '1'
		}
		return r
	}, strings.ToUpper(code))
}
