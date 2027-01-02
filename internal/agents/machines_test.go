package agents_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/spacetest"
	"github.com/letterati/letterati/internal/testdocker"
)

// TestALetterWithAMachine: it comes with the letter, and goes with it.
func TestALetterWithAMachine(t *testing.T) {
	t.Parallel()
	f, ctx := spacetest.WithKeeper(t), t.Context()
	if _, err := dbq.New(f.Pool).EnsureInstallation(ctx, start); err != nil {
		t.Fatal(err)
	}
	s := agents.New(f.Pool, clock.Real{}, &bell.Bell{})
	s.Machines = f.Manager
	made := space.Own{New: space.NewContainer}
	write := func(id uuid.UUID, to string, own space.Own) {
		t.Helper()
		first := letter(id, to, "Kim")
		first.Own = own
		if err := s.Write(ctx, first); err != nil {
			t.Fatal(err)
		}
	}
	// fail has nobody read the letter, so that it can be written anew.
	fail := func(id uuid.UUID) {
		t.Helper()
		for _, a := range list(t, s) {
			if a.ID == id {
				if _, err := s.Fail(ctx, a.Member, agents.Problem{Kind: "limit"}, time.Minute, nil); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	has := func(id uuid.UUID) *space.Granted {
		t.Helper()
		all, err := f.As(id).Spaces(ctx)
		if err != nil || len(all) > 1 {
			t.Fatal(all, err)
		}
		if len(all) == 0 {
			return nil
		}
		f.Keeper.Mine(all[0].ID)
		return &all[0]
	}
	gone := func(id uuid.UUID) {
		t.Helper()
		name := f.Keeper.Machine(id)
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			_, container := testdocker.Try("container", "inspect", name)
			_, volume := testdocker.Try("volume", "inspect", name+"-home")
			if container != nil && volume != nil {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s is still there", name)
			}
		}
	}

	// The keeper is away: the letter is sent all the same.
	f.Keeper.Leave()
	first, second, third := uuid.New(), uuid.New(), uuid.New()
	write(first, "Ferney", made)
	a := has(first)
	if a == nil || a.Name != "Ferney" || a.Mode != space.Exclusive || !a.Main || !a.Preparing {
		t.Fatalf("the first has %+v", a)
	}
	f.Keeper.Listen()
	f.AwaitSpace(a.ID, space.StateConnected)
	long := strings.Repeat("Ferney", 10)
	// What is another agent's name may be a Space's.
	if _, err := f.Pool.Exec(t.Context(), "UPDATE persons SET name = 'Someone' WHERE id = $1", first); err != nil {
		t.Fatal(err)
	}
	write(second, "ferney", made)
	write(third, long, made)
	b, c := has(second), has(third)
	if b == nil || b.Name != "ferney 2" || c == nil || c.Name != long[:40] {
		t.Fatalf("the others have %+v, %+v", b, c)
	}

	// Written anew, it keeps the machine, which is called what the agent is, but for what
	// its tools take for the Drive.
	fail(first)
	write(first, "Drive", space.Own{})
	if now := has(first); now == nil || now.ID != a.ID || now.Name != "Drive 2" {
		t.Errorf("then the first has %+v", now)
	}
	fail(first)
	write(first, "Vera", space.Own{})
	if now := has(first); now == nil || now.ID != a.ID || now.Name != "Vera" {
		t.Errorf("then the first has %+v", now)
	}

	fail(second)
	if err := s.Withdraw(ctx, second); err != nil {
		t.Fatal(err)
	}
	gone(b.ID)

	// One that somebody else has as well is no longer the letter's to take.
	if err := f.ChangeGrant(ctx, c.ID, third, space.Authorized, ""); err != nil {
		t.Fatal(err)
	}
	f.Give(c.ID, first, space.Authorized)
	fail(third)
	if err := s.Withdraw(ctx, third); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Get(c.ID); err != nil {
		t.Errorf("the machine that two had: %v", err)
	}
}

// TestALetterWithASpace: one that is there goes to the agent alone, or the letter is not
// sent. It is not the letter's to take away.
func TestALetterWithASpace(t *testing.T) {
	t.Parallel()
	f, ctx := spacetest.New(t), t.Context()
	if _, err := dbq.New(f.Pool).EnsureInstallation(ctx, start); err != nil {
		t.Fatal(err)
	}
	s := agents.New(f.Pool, clock.Real{}, &bell.Bell{})
	s.Machines = f.Manager
	id, err := f.Create(ctx, f.Place())
	if err != nil {
		t.Fatal(err)
	}
	write := func(to string, own space.Own) (uuid.UUID, error) {
		first := letter(uuid.New(), to, "")
		first.Own = own
		return first.Agent, s.Write(ctx, first)
	}
	if _, err := write("Ferney", space.Own{New: space.NewContainer}); !errors.Is(err, space.ErrNoContainers) {
		t.Errorf("a container where none can be made: %v", err)
	}

	terminal := uuid.New()
	if _, err := f.Pool.Exec(ctx, "INSERT INTO terminals (id, space_id, opened_at) VALUES ($1, $2, now())", terminal, id); err != nil {
		t.Fatal(err)
	}
	if _, err := write("Ferney", space.Own{Space: id}); !errors.Is(err, space.ErrTerminalLeft) {
		t.Errorf("with a terminal of the user's there: %v", err)
	}
	if _, err := f.Pool.Exec(ctx, "DELETE FROM terminals"); err != nil {
		t.Fatal(err)
	}
	if all := list(t, s); len(all) != 0 {
		t.Fatalf("there are %+v", all)
	}

	first, err := write("Ferney", space.Own{Space: id})
	if err != nil {
		t.Fatal(err)
	}
	if has, err := f.As(first).Spaces(ctx); err != nil || len(has) != 1 || has[0].ID != id || has[0].Mode != space.Exclusive || !has[0].Main {
		t.Errorf("it has %+v, %v", has, err)
	}
	if _, err := write("Vera", space.Own{Space: id}); !errors.Is(err, space.ErrExclusive) {
		t.Errorf("one that an agent has: %v", err)
	}
	if _, err := s.Fail(ctx, list(t, s)[0].Member, agents.Problem{Kind: "limit"}, time.Minute, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Withdraw(ctx, first); err != nil {
		t.Fatal(err)
	}
	if left, err := f.Get(id); err != nil || len(left.Grants) != 0 {
		t.Errorf("taken back, the letter leaves %+v, %v", left, err)
	}
}
