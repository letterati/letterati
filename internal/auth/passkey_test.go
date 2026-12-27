package auth_test

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/auth"
	"github.com/letterati/letterati/internal/testpasskey"
)

var (
	home  = auth.Place{Host: "letterati.example.com", Origin: "https://letterati.example.com"}
	moved = auth.Place{Host: "letterati.example.net", Origin: "https://letterati.example.net"}
)

func byCode(t *testing.T, s *auth.Service) string {
	t.Helper()
	token, err := s.Login(t.Context(), issue(t, s, auth.CodeTTL))
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func silent(pgx.Tx, auth.Passkey) error { return nil }

func add(t *testing.T, s *auth.Service, token string, k *testpasskey.Key) (auth.Passkey, error) {
	t.Helper()
	c, err := s.BeginPasskey(t.Context(), home, token, "Marie")
	if err != nil {
		return auth.Passkey{}, err
	}
	return s.AddPasskey(t.Context(), home, token, c.ID, k.Create(t, c.Options), "Firefox", silent)
}

func added(t *testing.T, s *auth.Service, token string) (auth.Passkey, *testpasskey.Key) {
	t.Helper()
	k := testpasskey.New(t, home.Origin)
	p, err := add(t, s, token, k)
	if err != nil {
		t.Fatal(err)
	}
	return p, k
}

// begin gives out a challenge, of which begun is what BeginPasskeyLogin or BeginProof
// returned.
func begin(t *testing.T) func(auth.Challenge, error) auth.Challenge {
	return func(c auth.Challenge, err error) auth.Challenge {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
}

func byPasskey(t *testing.T, s *auth.Service, at auth.Place, k *testpasskey.Key) (string, error) {
	t.Helper()
	c := begin(t)(s.BeginPasskeyLogin(at))
	return s.PasskeyLogin(t.Context(), at, c.ID, k.Get(t, c.Options))
}

func TestAPasskeyLogsInWhereItWasMade(t *testing.T) {
	s, clk, _ := service(t)
	token := byCode(t, s)
	p, k := added(t, s, token)
	if _, err := add(t, s, token, k); !errors.Is(err, auth.ErrPasskeyExists) {
		t.Errorf("the same once more: %v", err)
	}
	opened, err := byPasskey(t, s, home, k)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(t.Context(), opened); err != nil {
		t.Errorf("its session: %v", err)
	}

	for name, change := range map[string]func(k *testpasskey.Key){
		"a page below the host": func(k *testpasskey.Key) { k.Origin = "https://blog.letterati.example.com" },
		"another port":          func(k *testpasskey.Key) { k.Origin = "https://letterati.example.com:8443" },
		"a frame elsewhere":     func(k *testpasskey.Key) { k.Framed = true },
		"nobody verified":       func(k *testpasskey.Key) { k.Unverified = true },
	} {
		used, made := *k, testpasskey.New(t, home.Origin)
		change(&used)
		change(made)
		if _, err := byPasskey(t, s, home, &used); !errors.Is(err, auth.ErrPasskey) {
			t.Errorf("%s: logged in: %v", name, err)
		}
		if _, err := add(t, s, token, made); !errors.Is(err, auth.ErrPasskey) {
			t.Errorf("%s: added: %v", name, err)
		}
	}
	there := *k
	there.Origin = moved.Origin
	if _, err := byPasskey(t, s, moved, &there); !errors.Is(err, auth.ErrPasskey) {
		t.Errorf("at another host: %v", err)
	}

	k.Counter = 5
	if _, err := byPasskey(t, s, home, k); err != nil {
		t.Fatal(err)
	}
	k.Counter = 4
	if _, err := byPasskey(t, s, home, k); !errors.Is(err, auth.ErrPasskey) {
		t.Errorf("its counter went back: %v", err)
	}
	k.Counter = 6
	clk.Advance(time.Minute)
	if err := s.DeletePasskey(t.Context(), token, p.ID, silent); err != nil {
		t.Fatal(err)
	}
	if _, err := byPasskey(t, s, home, k); !errors.Is(err, auth.ErrPasskey) {
		t.Errorf("deleted: %v", err)
	}
}

func TestAChallengeIsGoodForOneThing(t *testing.T) {
	s, clk, _ := service(t)
	token, other := byCode(t, s), byCode(t, s)
	_, k := added(t, s, token)

	c := begin(t)(s.BeginPasskeyLogin(home))
	answer := k.Get(t, c.Options)
	if _, err := s.PasskeyLogin(t.Context(), home, c.ID, answer); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PasskeyLogin(t.Context(), home, c.ID, answer); !errors.Is(err, auth.ErrPasskey) {
		t.Errorf("answered twice: %v", err)
	}
	c = begin(t)(s.BeginPasskeyLogin(home))
	if err := s.ProveByPasskey(t.Context(), home, token, c.ID, k.Get(t, c.Options)); !errors.Is(err, auth.ErrPasskey) {
		t.Errorf("one to log in proves: %v", err)
	}
	c = begin(t)(s.BeginProof(home, token))
	if err := s.ProveByPasskey(t.Context(), home, other, c.ID, k.Get(t, c.Options)); !errors.Is(err, auth.ErrPasskey) {
		t.Errorf("one of another session proves: %v", err)
	}
	c = begin(t)(s.BeginPasskeyLogin(home))
	clk.Advance(5 * time.Minute)
	if _, err := s.PasskeyLogin(t.Context(), home, c.ID, k.Get(t, c.Options)); !errors.Is(err, auth.ErrPasskey) {
		t.Errorf("an old one: %v", err)
	}
}

func TestPasskeysChangeOnlyRightAfterAProof(t *testing.T) {
	s, clk, _ := service(t)
	token := byCode(t, s)
	p, k := added(t, s, token)
	refused := func(when string) {
		t.Helper()
		if _, err := add(t, s, token, testpasskey.New(t, home.Origin)); !errors.Is(err, auth.ErrNeedsProof) {
			t.Errorf("%s: added: %v", when, err)
		}
		if err := s.DeletePasskey(t.Context(), token, p.ID, silent); !errors.Is(err, auth.ErrNeedsProof) {
			t.Errorf("%s: deleted: %v", when, err)
		}
	}
	clk.Advance(auth.ProofTTL)
	refused("long after the login")
	if err := s.ProveByCode(t.Context(), token, "0000-0000-0000"); !errors.Is(err, auth.ErrInvalidCode) {
		t.Errorf("a wrong code: %v", err)
	}
	byCode(t, s) // proves nothing in this session
	refused("after a wrong code")
	if err := s.ProveByCode(t.Context(), token, issue(t, s, auth.CodeTTL)); err != nil {
		t.Fatal(err)
	}
	added(t, s, token)

	clk.Advance(auth.ProofTTL)
	refused("long after the code")
	c := begin(t)(s.BeginProof(home, token))
	if err := s.ProveByPasskey(t.Context(), home, token, c.ID, k.Get(t, c.Options)); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePasskey(t.Context(), token, p.ID, silent); err != nil {
		t.Errorf("after the passkey: %v", err)
	}
}

func TestCodesAndPasskeysAreLimitedApart(t *testing.T) {
	s, clk, _ := service(t)
	_, k := added(t, s, byCode(t, s))
	stranger := testpasskey.New(t, home.Origin)
	for range 20 {
		if _, err := byPasskey(t, s, home, stranger); !errors.Is(err, auth.ErrPasskey) {
			t.Fatal(err)
		}
	}
	if _, err := s.BeginPasskeyLogin(home); !errors.Is(err, auth.ErrTooManyFailures) {
		t.Errorf("no limit for passkeys: %v", err)
	}
	byCode(t, s)

	clk.Advance(15 * time.Minute)
	for range 10 {
		if _, err := s.Login(t.Context(), "0000-0000-0000"); !errors.Is(err, auth.ErrInvalidCode) {
			t.Fatal(err)
		}
	}
	if _, err := byPasskey(t, s, home, k); err != nil {
		t.Errorf("after too many wrong codes: %v", err)
	}
}
