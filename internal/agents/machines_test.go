package agents_test

import (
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
	write := func(id uuid.UUID, to string, machine bool) {
		t.Helper()
		first := letter(id, to, "Kim")
		first.Machine = machine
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
	write(first, "Ferney", true)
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
	write(second, "ferney", true)
	write(third, long, true)
	b, c := has(second), has(third)
	if b == nil || b.Name != "ferney 2" || c == nil || c.Name != long[:40] {
		t.Fatalf("the others have %+v, %+v", b, c)
	}

	// Written anew, it keeps the machine, which is called what the agent is.
	fail(first)
	write(first, "Vera", true)
	if now := has(first); now == nil || now.ID != a.ID || now.Name != "Vera" {
		t.Errorf("then the first has %+v", now)
	}
	fail(first)
	write(first, "Vera", false)
	if now := has(first); now != nil {
		t.Errorf("without a machine it has %+v", now)
	}
	gone(a.ID)
	fail(first)
	write(first, "Vera", true)
	if now := has(first); now == nil || now.ID == a.ID || !now.Main {
		t.Errorf("with one again it has %+v", now)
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

func TestALetterWhereThereAreNoMachines(t *testing.T) {
	t.Parallel()
	f, ctx := spacetest.New(t), t.Context()
	if _, err := dbq.New(f.Pool).EnsureInstallation(ctx, start); err != nil {
		t.Fatal(err)
	}
	s := agents.New(f.Pool, clock.Real{}, &bell.Bell{})
	s.Machines = f.Manager
	first := letter(uuid.New(), "Ferney", "")
	first.Machine = true
	if err := s.Write(ctx, first); err != nil {
		t.Fatal(err)
	}
	if all, err := f.Spaces(ctx); err != nil || len(all) != 0 {
		t.Errorf("there are %+v, %v", all, err)
	}
}
