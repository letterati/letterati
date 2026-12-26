package space_test

import (
	"testing"

	"github.com/letterati/letterati/internal/space"
)

// The user goes to the terminal of any Space, and there is one. Only the agent that has
// the Space to itself is told, of no more than that, and is not woken.
func TestAnAgentIsToldOfTheTerminalInItsOwnSpace(t *testing.T) {
	f := newFixture(t)
	f.Attach()
	ctx, own := t.Context(), f.OwnTerminal(f.ID)
	open := func() space.Terminal {
		t.Helper()
		one, err := own.Open(ctx, nil, 80, 24)
		if err != nil {
			t.Fatal(err)
		}
		return one
	}
	told := func(wakes bool) (payloads []string) {
		t.Helper()
		rows, err := f.Pool.Query(ctx, "SELECT e.payload::text FROM events e JOIN deliveries d ON d.event_id = e.id JOIN members m ON m.id = d.member_id WHERE e.kind = 'terminal' AND m.person_id = $1 AND d.wakes = $2", f.Agent, wakes)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				t.Fatal(err)
			}
			payloads = append(payloads, p)
		}
		return payloads
	}

	first := open()
	f.Give(f.ID, f.Agent, space.Authorized)
	if again := open(); again.ID != first.ID {
		t.Errorf("there are two: %s and %s", first.ID, again.ID)
	}
	if err := own.End(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	open()
	if got := told(false); len(got) != 0 {
		t.Errorf("a guest on the user's machine is told %s", got)
	}

	if err := f.ChangeGrant(ctx, f.ID, f.Agent, space.Exclusive, ""); err != nil {
		t.Fatal(err)
	}
	if left, err := own.List(ctx); err != nil || len(left) != 0 {
		t.Fatalf("with the machine go %+v, %v", left, err)
	}
	open()
	open()
	if got := told(false); len(got) != 1 || got[0] != `{"space": "Test"}` {
		t.Errorf("the agent is told %s", got)
	}
	if got := told(true); len(got) != 0 {
		t.Errorf("it wakes for %s", got)
	}
}
