package auth_test

import (
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/auth"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/testpg"
)

var start = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

func service(t *testing.T) (*auth.Service, *clock.Fake, *dbq.Queries) {
	t.Helper()
	t.Parallel()
	pool, clk := testpg.Pool(t), clock.NewFake(start)
	q := dbq.New(pool)
	if _, err := q.EnsureInstallation(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	return auth.New(pool, clk, slog.New(slog.DiscardHandler)), clk, q
}

func issue(t *testing.T, s *auth.Service, ttl time.Duration) string {
	t.Helper()
	code, err := s.IssueCode(t.Context(), ttl)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func TestACodeWorksOnceHoweverItIsTyped(t *testing.T) {
	s, _, _ := service(t)
	for _, typed := range []func(string) string{
		func(c string) string { return c },
		strings.ToLower,
		func(c string) string { return " " + strings.ReplaceAll(c, "-", "") + "\n" },
		func(c string) string { return strings.NewReplacer("0", "o", "1", "l").Replace(c) },
	} {
		code := typed(issue(t, s, 0))
		token, err := s.Login(t.Context(), code)
		if err != nil {
			t.Fatalf("login with %q: %v", code, err)
		}
		if err := s.Check(t.Context(), token); err != nil {
			t.Errorf("the session of %q: %v", code, err)
		}
		if _, err := s.Login(t.Context(), code); !errors.Is(err, auth.ErrInvalidCode) {
			t.Errorf("%q worked twice: %v", code, err)
		}
	}
}

func TestANewCodeReplacesTheOldOne(t *testing.T) {
	s, _, _ := service(t)
	old := issue(t, s, 0)
	issue(t, s, auth.CodeTTL)
	if _, err := s.Login(t.Context(), old); !errors.Is(err, auth.ErrInvalidCode) {
		t.Errorf("the replaced code: %v", err)
	}
}

func TestTheFirstCodeLeavesOneThatWasAskedFor(t *testing.T) {
	s, _, _ := service(t)
	issue(t, s, 0) // of a start before
	asked := issue(t, s, auth.CodeTTL)
	if code := issue(t, s, 0); code != "" {
		t.Errorf("there is another: %q", code)
	}
	if _, err := s.Login(t.Context(), asked); err != nil {
		t.Errorf("the code that was asked for: %v", err)
	}
	if code := issue(t, s, 0); code == "" {
		t.Error("none, though the other is used")
	}
}

func TestCodesExpire(t *testing.T) {
	s, clk, _ := service(t)
	code := issue(t, s, auth.CodeTTL)
	clk.Advance(auth.CodeTTL)
	if _, err := s.Login(t.Context(), code); !errors.Is(err, auth.ErrInvalidCode) {
		t.Errorf("an expired code: %v", err)
	}
	// The code of a new installation waits.
	code = issue(t, s, 0)
	clk.Advance(365 * 24 * time.Hour)
	if _, err := s.Login(t.Context(), code); err != nil {
		t.Errorf("a code without an end: %v", err)
	}
}

func TestTheFirstLoginClaimsTheInstallation(t *testing.T) {
	s, clk, q := service(t)
	for range 2 {
		clk.Advance(time.Hour)
		if _, err := s.Login(t.Context(), issue(t, s, 0)); err != nil {
			t.Fatal(err)
		}
	}
	inst, err := q.EnsureInstallation(t.Context(), clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	if inst.ClaimedAt == nil || !inst.ClaimedAt.Equal(start.Add(time.Hour)) {
		t.Errorf("claimed at %v", inst.ClaimedAt)
	}
}

func TestFailuresCloseTheDoorForAWhile(t *testing.T) {
	s, clk, _ := service(t)
	code := issue(t, s, 0)
	for range 10 {
		if _, err := s.Login(t.Context(), "0000-0000-0000"); !errors.Is(err, auth.ErrInvalidCode) {
			t.Fatal(err)
		}
	}
	if _, err := s.Login(t.Context(), code); !errors.Is(err, auth.ErrTooManyFailures) {
		t.Errorf("after ten failures: %v", err)
	}
	clk.Advance(15 * time.Minute)
	if _, err := s.Login(t.Context(), code); err != nil {
		t.Errorf("after waiting: %v", err)
	}
}

func TestSessionsLastWhileUsed(t *testing.T) {
	s, clk, _ := service(t)
	token, err := s.Login(t.Context(), issue(t, s, 0))
	if err != nil {
		t.Fatal(err)
	}
	if renewed, err := s.Use(t.Context(), token); err != nil || renewed {
		t.Errorf("at once: %v %v", renewed, err)
	}
	for range 3 {
		clk.Advance(auth.SessionTTL - time.Hour)
		if renewed, err := s.Use(t.Context(), token); err != nil || !renewed {
			t.Fatalf("within its time: %v %v", renewed, err)
		}
	}
	clk.Advance(auth.SessionTTL)
	if _, err := s.Use(t.Context(), token); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("unused for too long: %v", err)
	}
}

func TestLogoutEndsOneSession(t *testing.T) {
	s, _, _ := service(t)
	var tokens [2]string
	for i := range tokens {
		var err error
		if tokens[i], err = s.Login(t.Context(), issue(t, s, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Logout(t.Context(), tokens[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(t.Context(), tokens[0]); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("the ended session: %v", err)
	}
	if err := s.Check(t.Context(), tokens[1]); err != nil {
		t.Errorf("the other session: %v", err)
	}
}
