package space_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/space"
)

// own starts a command of the user's own, which counts as marked, and waits until it runs.
func (f *fixture) own(id string) {
	f.T.Helper()
	if _, err := f.ForUser().Start(f.T.Context(), f.ID, space.Command{ID: id, Command: "echo ready; " + f.marked(id), KeepInput: true}); err != nil {
		f.T.Fatal(err)
	}
	enough := errors.New("enough")
	ctx, cancel := context.WithTimeout(f.T.Context(), 30*time.Second)
	defer cancel()
	if _, err := f.ForUser().Follow(ctx, f.ID, id, 0, func([]byte) error { return enough }); !errors.Is(err, enough) {
		f.T.Fatal(err)
	}
}

func TestTheUsersOwnCommands(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Attach()
	ctx, mine := t.Context(), f.ForUser()
	if !f.Connected(f.ID) {
		t.Error("a connected Space counts as away")
	}
	f.Give(f.ID, f.Agent, space.Authorized)
	f.own("mine")

	// Neither the agent nor the log of what agents did knows of it, and the
	// agent's is none of the user's.
	if _, err := f.As(f.Agent).Process(ctx, f.ID, "mine"); !errors.Is(err, space.ErrMissing) {
		t.Errorf("an agent sees the user's: %v", err)
	}
	if _, err := f.As(f.Agent).Start(ctx, f.ID, space.Command{ID: "mine", Command: "true"}); err == nil {
		t.Error("an agent took the user's process id")
	}
	if _, err := f.As(f.Agent).Start(ctx, f.ID, space.Command{ID: "theirs", Command: "sleep 600"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mine.Process(ctx, f.ID, "theirs"); !errors.Is(err, space.ErrMissing) {
		t.Errorf("the user's own include an agent's: %v", err)
	}
	if err := mine.WriteInput(ctx, f.ID, "mine", []byte("x\n"), false); err != nil {
		t.Error(err)
	}

	// Taking the Space back from the agent leaves it alone.
	if err := f.Revoke(ctx, f.ID, f.Agent); err != nil {
		t.Fatal(err)
	}
	if p, err := mine.Process(ctx, f.ID, "mine"); err != nil || p.State != space.ProcessRunning {
		t.Errorf("after the agent's end: %s, %v", p.State, err)
	}
	if p, err := mine.Stop(ctx, f.ID, "mine"); err != nil || p.State != space.ProcessStopped {
		t.Errorf("stopped: %s, %v", p.State, err)
	}
}

func TestASpaceForOneAloneEndsTheUsersCommands(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Attach()
	ctx, mine, other := t.Context(), f.ForUser(), f.NewAgent()
	f.own("mine")

	// A grant that cannot be ends nothing.
	f.Give(f.ID, other, space.Authorized)
	if err := f.Grant(ctx, f.ID, f.Agent, space.Exclusive, ""); !errors.Is(err, space.ErrNotAlone) {
		t.Fatalf("two have it, one of them alone: %v", err)
	}
	if !f.runs("mine") {
		t.Fatal("a grant that failed ended the user's command")
	}
	if err := f.Revoke(ctx, f.ID, other); err != nil {
		t.Fatal(err)
	}
	f.Give(f.ID, f.Agent, space.Exclusive)
	if f.runs("mine") {
		t.Error("the user's command goes on in a Space that is an agent's alone")
	}
	if _, err := mine.Start(ctx, f.ID, space.Command{Command: "true"}); !errors.Is(err, space.ErrExclusive) {
		t.Errorf("started there: %v", err)
	}
	if _, err := mine.Process(ctx, f.ID, "mine"); !errors.Is(err, space.ErrExclusive) {
		t.Errorf("looked there: %v", err)
	}
	if err := f.Revoke(ctx, f.ID, f.Agent); err != nil {
		t.Fatal(err)
	}
	f.own("again")

	// While the machine is away it is ended as soon as it is back.
	f.Wire.Silence(true)
	f.Wire.Cut()
	f.Await(space.StateFailed)
	if f.Connected(f.ID) {
		t.Error("a Space that is away counts as connected")
	}
	if err := f.Grant(ctx, f.ID, f.Agent, space.Exclusive, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := mine.Process(ctx, f.ID, "again"); !errors.Is(err, space.ErrExclusive) {
		t.Errorf("looked there: %v", err)
	}
	f.Wire.Silence(false)
	f.awaitGone("again")
}

func TestADeletedSpaceEndsTheUsersCommands(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Attach()
	f.own("mine")
	if _, err := f.Delete(t.Context(), f.ID); err != nil {
		t.Fatal(err)
	}
	if f.runs("mine") {
		t.Error("it goes on")
	}
	if _, err := f.ForUser().Stat(t.Context(), f.ID, "~"); !errors.Is(err, space.ErrNotFound) {
		t.Errorf("the Space is still there: %v", err)
	}
}
