package space_test

import (
	"errors"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/testdocker"
)

// people are the agents, and the test's one among them has woken before.
func (f *fixture) people() *agents.Store {
	f.T.Helper()
	if _, err := f.Pool.Exec(f.T.Context(), "UPDATE agents SET awake_at = now() WHERE person_id = $1", f.Agent); err != nil {
		f.T.Fatal(err)
	}
	s := agents.New(f.Pool, clock.Real{}, f.Bell)
	s.Machines = f.Manager
	return s
}

// TestCommandsEndWithAPause: the commands of a dormant agent end, also where
// nobody was connected as it was paused, and those of others go on. It begins none.
func TestCommandsEndWithAPause(t *testing.T) {
	t.Parallel()
	for name, connected := range map[string]bool{"connected": true, "away": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.Attach()
			ctx, other, people := t.Context(), f.NewAgent(), f.people()
			f.Give(f.ID, f.Agent, space.Authorized)
			f.Give(f.ID, other, space.Authorized)
			p := f.start(f.marked("mine"))
			f.startAs(other, f.marked("theirs"))
			if !connected {
				if err := f.SetEnabled(ctx, f.ID, false); err != nil {
					t.Fatal(err)
				}
				f.Await(space.StateDisabled)
			}
			if err := people.Pause(ctx, f.Agent); err != nil {
				t.Fatal(err)
			}
			if !connected {
				if !f.runs("mine") {
					t.Error("it ended with nobody there")
				}
				// It goes on before the Space is back, and still it ended.
				if err := people.Resume(ctx, f.Agent); err != nil {
					t.Fatal(err)
				}
				f.Core(1)
				if err := f.SetEnabled(ctx, f.ID, true); err != nil {
					t.Fatal(err)
				}
				f.Await(space.StateConnected)
				if f.runs("mine") {
					t.Error("it runs, though the Space is connected")
				}
			}
			f.awaitGone("mine")
			if !f.runs("theirs") {
				t.Error("that of the other ended too")
			}
			if s := f.Await(space.StateConnected); !s.Enabled {
				t.Errorf("the user's machine is %+v", s)
			}
			if connected {
				if _, err := f.me().Start(ctx, f.ID, space.Command{Command: "touch ~/intruder"}); !errors.Is(err, space.ErrNotFound) {
					t.Errorf("a command while it is dormant: %v", err)
				}
				if err := people.Resume(ctx, f.Agent); err != nil {
					t.Fatal(err)
				}
			}
			// It can find out what became of it.
			if p, err := f.me().Process(ctx, f.ID, p.ID); err != nil || p.State != space.ProcessStopped {
				t.Errorf("then it is %+v, %v", p, err)
			}
			if out, _ := f.follow(f.start("echo again").ID, 0); out != "again\n" {
				t.Errorf("then it prints %q", out)
			}
		})
	}
}

// TestADormantAgentGetsNoSpace: what it has it keeps.
func TestADormantAgentGetsNoSpace(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Attach()
	ctx, people := t.Context(), f.people()
	if err := people.Pause(ctx, f.Agent); err != nil {
		t.Fatal(err)
	}
	if err := f.Grant(ctx, f.ID, f.Agent, space.Authorized, ""); !errors.Is(err, space.ErrNoAgent) {
		t.Errorf("given: %v", err)
	}
	if err := people.Resume(ctx, f.Agent); err != nil {
		t.Fatal(err)
	}
	f.Give(f.ID, f.Agent, space.Authorized)
	if err := people.Pause(ctx, f.Agent); err != nil {
		t.Fatal(err)
	}
	if err := f.ChangeGrant(ctx, f.ID, f.Agent, space.Exclusive, "Yours."); err != nil {
		t.Errorf("changed: %v", err)
	}
	if err := f.Revoke(ctx, f.ID, f.Agent); err != nil {
		t.Errorf("taken back: %v", err)
	}
}

// running reports whether the container is.
func (f *fixture) running() bool {
	out, err := testdocker.Try("container", "inspect", "--format", "{{.State.Running}}", f.Keeper.Machine(f.ID))
	return err == nil && out == "true"
}

// TestAContainerRests: the container that a dormant agent has to itself is stopped
// and comes back with the agent, as it was. That is not what the user has set.
func TestAContainerRests(t *testing.T) {
	t.Parallel()
	f := contained(t)
	ctx, people := t.Context(), f.people()
	pause := func() {
		t.Helper()
		if err := people.Pause(ctx, f.Agent); err != nil {
			t.Fatal(err)
		}
	}
	resume := func() {
		t.Helper()
		if err := people.Resume(ctx, f.Agent); err != nil {
			t.Fatal(err)
		}
	}
	f.in("echo kept > ~/kept; sudo touch /installed")
	first, p := f.there(), f.start("trap 'echo bye > ~/bye; exit' TERM; echo ready; while :; do sleep 0.05; done")
	f.ready(f.Agent, p.ID)
	pause()
	if s := f.Await(space.StateDisabled); !s.Enabled {
		t.Error("it is written down as if the user had disabled it")
	}
	eventually(t, "it is stopped", func() bool { return !f.running() })
	// Another core finds that out again.
	f.Core(0)
	people.Machines = f.Manager
	f.Await(space.StateDisabled)
	time.Sleep(200 * time.Millisecond)
	if f.running() {
		t.Error("another core has started it")
	}
	resume()
	f.Await(space.StateConnected)
	if got := f.in("cat ~/kept ~/bye; ls /installed"); got != "kept\nbye\n/installed" || f.there() != first || f.told(f.Agent) != 0 {
		t.Errorf("then there is %q, told %d times", got, f.told(f.Agent))
	}
	if p, err := f.me().Process(ctx, f.ID, p.ID); err != nil || p.State != space.ProcessStopped {
		t.Errorf("its command is %+v, %v", p, err)
	}

	// Again and again, and what counts is how it ends.
	for i := range 5 {
		pause()
		time.Sleep(time.Duration(i) * 5 * time.Millisecond) // into the round that stops it
		resume()
	}
	f.Await(space.StateConnected)
	eventually(t, "it answers", func() bool {
		_, err := f.me().Stat(ctx, f.ID, "~")
		return err == nil
	})

	// One that the user has disabled stays so.
	pause()
	if err := f.SetEnabled(ctx, f.ID, false); err != nil {
		t.Fatal(err)
	}
	resume()
	if s := f.Await(space.StateDisabled); s.Enabled {
		t.Error("it is enabled")
	}
	eventually(t, "it is stopped again", func() bool { return !f.running() })
	if err := f.SetEnabled(ctx, f.ID, true); err != nil {
		t.Fatal(err)
	}
	f.Await(space.StateConnected)

	// Taken back from the agent it is nobody's, and is there for whoever gets it.
	pause()
	f.Await(space.StateDisabled)
	if err := f.Revoke(ctx, f.ID, f.Agent); err != nil {
		t.Fatal(err)
	}
	f.Await(space.StateConnected)
}

// TestPausingWhileAContainerIsPrepared stops it as soon as it is there.
func TestPausingWhileAContainerIsPrepared(t *testing.T) {
	t.Parallel()
	f := withKeeper(t)
	ctx, people := t.Context(), f.people()
	f.ID = f.Contain("Home")
	f.Give(f.ID, f.Agent, space.Exclusive)
	if err := people.Pause(ctx, f.Agent); err != nil {
		t.Fatal(err)
	}
	f.Await(space.StateDisabled)
	eventually(t, "none is running", func() bool { return !f.running() })
	if err := people.Resume(ctx, f.Agent); err != nil {
		t.Fatal(err)
	}
	f.Await(space.StateConnected)
	if out, _ := f.follow(f.start("echo here").ID, 0); out != "here\n" {
		t.Errorf("it prints %q", out)
	}
}
