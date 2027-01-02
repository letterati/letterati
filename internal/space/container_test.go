package space_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/spacetest"
	"github.com/letterati/letterati/internal/testdocker"
)

func withKeeper(t *testing.T) *fixture { return &fixture{spacetest.WithKeeper(t)} }

// contained is a container that is there and is the agent's own.
func contained(t *testing.T) *fixture {
	t.Helper()
	f := withKeeper(t)
	f.ID = f.Contain("Home")
	f.Await(space.StateConnected)
	f.Give(f.ID, f.Agent, space.Exclusive)
	return f
}

// in runs something in the container, past Letterati.
func (f *fixture) in(script string) string {
	f.T.Helper()
	return testdocker.Run(f.T, "exec", "-u", "agent", f.Keeper.Machine(f.ID), "bash", "-c", script)
}

// there is Docker's id of the container; empty when there is none.
func (f *fixture) there() string {
	out, err := testdocker.Try("container", "inspect", "--format", "{{.Id}}", f.Keeper.Machine(f.ID))
	if err != nil {
		return ""
	}
	return out
}

// home reports whether the volume is there.
func (f *fixture) home() bool {
	_, err := testdocker.Try("volume", "inspect", f.Keeper.Machine(f.ID)+"-home")
	return err == nil
}

// told is how often an agent was told that a container is another one.
func (f *fixture) told(agent uuid.UUID) int {
	f.T.Helper()
	var n int
	err := f.Pool.QueryRow(f.T.Context(), `SELECT count(*) FROM deliveries d JOIN events e ON e.id = d.event_id JOIN members m ON m.id = d.member_id WHERE m.person_id = $1 AND NOT d.wakes AND e.kind = 'rebuilt'`, agent).Scan(&n)
	if err != nil {
		f.T.Fatal(err)
	}
	return n
}

// eventually waits until something is so.
func eventually(t *testing.T, what string, so func() bool) {
	t.Helper()
	for deadline := time.Now().Add(60 * time.Second); !so(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not so after a minute: %s", what)
		}
	}
}

// leaving is how many containers are still to be taken away.
func (f *fixture) leaving() (n int) {
	f.T.Helper()
	if err := f.Pool.QueryRow(f.T.Context(), "SELECT count(*) FROM container_cleanups").Scan(&n); err != nil {
		f.T.Fatal(err)
	}
	return n
}

// TestAContainer goes through all that the user does with one.
func TestAContainer(t *testing.T) {
	t.Parallel()
	f := contained(t)
	ctx := t.Context()
	s := f.Await(space.StateConnected)
	if !f.MakesContainers() || s.Name != "Home" || s.Container == nil || s.Container.Name != f.Keeper.Machine(f.ID) || s.PublicKey != "" || s.Info.User != "agent" || !s.Info.Administrator {
		t.Errorf("it is %+v, %+v, %+v", s, s.Container, s.Info)
	}
	if _, err := f.CreateContainer(ctx, "home"); !errors.Is(err, space.ErrNameTaken) {
		t.Errorf("a second one of this name: %v", err)
	}
	for _, name := range []string{" ", "my:home"} {
		if _, err := f.CreateContainer(ctx, name); !errors.Is(err, space.ErrName) {
			t.Errorf("one called %q: %v", name, err)
		}
	}
	if err := f.ConfirmHostKey(ctx, f.ID, ""); !errors.Is(err, space.ErrKind) {
		t.Errorf("confirm a host key: %v", err)
	}
	if _, err := f.RenewKey(ctx, f.ID); !errors.Is(err, space.ErrKind) {
		t.Errorf("a new key: %v", err)
	}
	if err := f.Update(ctx, f.ID, space.Place{Name: "Den"}); err != nil {
		t.Fatal(err)
	}
	if s := f.Await(space.StateConnected); s.Name != "Den" || s.Container.Name != f.Keeper.Machine(f.ID) {
		t.Errorf("renamed: %+v", s)
	}

	if out, p := f.follow(f.start("echo kept > ~/kept; sudo touch /installed; id -un; pwd").ID, 0); out != "agent\n/home/agent\n" || p.State != space.ProcessExited {
		t.Errorf("a command: %q, %+v", out, p)
	}
	first := f.there()
	if err := f.SetEnabled(ctx, f.ID, false); err != nil {
		t.Fatal(err)
	}
	f.Await(space.StateDisabled)
	eventually(t, "a disabled one is stopped", func() bool {
		return testdocker.Run(t, "container", "inspect", "--format", "{{.State.Running}}", first) == "false"
	})
	if err := f.SetEnabled(ctx, f.ID, true); err != nil {
		t.Fatal(err)
	}
	f.Await(space.StateConnected)
	if f.there() != first || f.told(f.Agent) != 0 {
		t.Errorf("enabled again it is another one, or the agent was told: %d", f.told(f.Agent))
	}

	guest := f.NewAgent()
	if err := f.ChangeGrant(ctx, f.ID, f.Agent, space.Authorized, ""); err != nil {
		t.Fatal(err)
	}
	f.Give(f.ID, guest, space.Authorized)
	p := f.start("sleep 1000")
	if err := f.Rebuild(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	f.Await(space.StateConnected)
	if f.there() == first {
		t.Fatal("it is not a new one")
	}
	if got := f.in("cat ~/kept; ls /installed 2>/dev/null; pgrep -f 'sleep 100[0]'; true"); got != "kept" {
		t.Errorf("what is there after it was made anew: %q", got)
	}
	if p, err := f.me().Wait(ctx, f.ID, p.ID); err != nil || p.State != space.ProcessLost {
		t.Errorf("the command that ran: %+v, %v", p, err)
	}
	if a, b := f.told(f.Agent), f.told(guest); a != 1 || b != 1 {
		t.Errorf("they were told %d and %d times", a, b)
	}

	if cleaned, err := f.Delete(ctx, f.ID); err != nil || !cleaned {
		t.Fatal(cleaned, err)
	}
	if f.there() != "" || f.home() || f.leaving() != 0 {
		t.Error("something is left of it")
	}
	if err := f.Rebuild(ctx, f.ID); !errors.Is(err, space.ErrNotFound) {
		t.Errorf("make a deleted one anew: %v", err)
	}
}

// TestKilledAtEachStep kills the keeper, or the core, at each thing that the
// keeper asks Docker for while it makes a container, makes it anew and takes it
// away. Whatever was done by then, it ends as it should, and once.
func TestKilledAtEachStep(t *testing.T) {
	t.Parallel()
	for _, who := range []string{"keeper", "core"} {
		for n := 1; n <= 12; n++ {
			t.Run(who+" "+string(rune('a'+n-1)), func(t *testing.T) {
				t.Parallel()
				f := withKeeper(t)
				ctx := t.Context()
				// Nothing else asks Docker for something meanwhile, so the nth
				// time is always the same step, but for what a connection that is
				// still open asks.
				kill := func(at int, do func() error) {
					t.Helper()
					lost := f.Keeper.LoseAt(at)
					if err := do(); err != nil {
						t.Fatal(err)
					}
					select {
					case <-lost:
					case <-time.After(20 * time.Second):
						t.Fatalf("Docker was asked for less than %d things", at)
					}
					if who == "core" {
						f.StopCore()
					}
					f.Keeper.Listen()
					if who == "core" {
						f.Core(0)
					}
				}
				kill(n, func() error {
					f.ID = f.Contain("Home")
					f.Give(f.ID, f.Agent, space.Exclusive)
					return nil
				})
				f.Await(space.StateConnected)
				if n := f.told(f.Agent); n != 0 {
					t.Errorf("the agent was told %d times of its first container", n)
				}
				f.in("echo kept > ~/kept")
				first := f.there()

				kill(n, func() error { return f.Rebuild(ctx, f.ID) })
				eventually(t, "it is made anew", func() bool {
					s, err := f.Get(f.ID)
					return err == nil && s.State == space.StateConnected && f.there() != first
				})
				if got := f.in("cat ~/kept"); got != "kept" {
					t.Errorf("in its home is %q", got)
				}
				if n := f.told(f.Agent); n != 1 {
					t.Errorf("the agent was told %d times", n)
				}

				kill((n-1)%4+1, func() error {
					_, err := f.Delete(ctx, f.ID)
					return err
				})
				eventually(t, "all of it is gone", func() bool { return f.leaving() == 0 && f.there() == "" && !f.home() })
			})
		}
	}
}

// TestKeeperAwayWhileACommandRuns: what runs there is not the keeper's.
func TestKeeperAwayWhileACommandRuns(t *testing.T) {
	t.Parallel()
	f := contained(t)
	p := f.start("for i in $(seq 30); do echo $i | tee -a ~/counted; sleep 0.1; done")
	f.ready(f.Agent, p.ID)
	f.Keeper.Leave()
	if s := f.Await(space.StateFailed); s.Problem == nil || s.Problem.Kind != space.ProblemKeeper || !s.RetryAt.IsZero() {
		t.Errorf("without the keeper: %+v", s)
	}
	f.Keeper.Listen()
	f.Await(space.StateConnected)
	var want strings.Builder
	for i := range 30 {
		want.WriteString(string(rune('0'+(i+1)/10)) + string(rune('0'+(i+1)%10)) + "\n")
	}
	all := strings.ReplaceAll("\n"+want.String(), "\n0", "\n")[1:]
	if out, end := f.follow(p.ID, 0); out != all || end.State != space.ProcessExited {
		t.Errorf("it printed %q and is %+v", out, end)
	}
	if got := f.in("cat ~/counted"); got+"\n" != all {
		t.Errorf("it did %q", got)
	}

	// Deleted while the keeper is away, it goes once that is back.
	f.Keeper.Leave()
	if cleaned, err := f.Delete(t.Context(), f.ID); err != nil || cleaned {
		t.Errorf("deleted without a keeper: %v, %v", cleaned, err)
	}
	if f.there() == "" {
		t.Error("it is gone already")
	}
	f.Keeper.Listen()
	eventually(t, "it is gone", func() bool { return f.leaving() == 0 && f.there() == "" && !f.home() })
}

// TestAContainerGoneBehindOurBack is stopped and removed by somebody else.
func TestAContainerGoneBehindOurBack(t *testing.T) {
	t.Parallel()
	f := contained(t)
	first := f.there()
	f.in("echo kept > ~/kept")
	testdocker.Run(t, "stop", "-t", "0", first)
	eventually(t, "it runs again", func() bool {
		return testdocker.Run(t, "container", "inspect", "--format", "{{.State.Running}}", first) == "true"
	})
	f.Await(space.StateConnected)
	if n := f.told(f.Agent); n != 0 {
		t.Errorf("the agent was told %d times that it was stopped", n)
	}
	testdocker.Run(t, "rm", "-f", first)
	eventually(t, "there is another one", func() bool { now := f.there(); return now != "" && now != first })
	eventually(t, "the agent is told", func() bool { return f.told(f.Agent) == 1 })
	f.Await(space.StateConnected)
	if got := f.in("cat ~/kept"); got != "kept" {
		t.Errorf("in its home is %q", got)
	}
	if n := f.told(f.Agent); n != 1 {
		t.Errorf("the agent was told %d times", n)
	}
}

// TestWhyThereIsNoContainer has each reason in turn, and it goes on by itself.
func TestWhyThereIsNoContainer(t *testing.T) {
	t.Parallel()
	f := withKeeper(t)
	why := func(want space.ProblemKind) {
		t.Helper()
		eventually(t, "the problem is "+string(want), func() bool {
			s, err := f.Get(f.ID)
			return err == nil && s.State == space.StateFailed && s.Problem != nil && s.Problem.Kind == want
		})
	}
	f.Keeper.Leave()
	f.ID = f.Contain("Home")
	why(space.ProblemKeeper)
	image := f.Keeper.Image
	f.Keeper.Image = "localhost/letterati-test-no-such-image"
	f.Keeper.Listen()
	why(space.ProblemImage)

	f.Keeper.Image = image
	name := f.Keeper.Machine(f.ID)
	testdocker.Run(t, "create", "--name", name, "--label", "letterati.test=1", image)
	t.Cleanup(func() { _, _ = testdocker.Try("rm", "-f", name) })
	foreign := f.there()
	f.Keeper.Listen()
	why(space.ProblemDocker)
	if f.there() != foreign {
		t.Fatal("somebody else's container was touched")
	}
	if granted, err := f.me().Spaces(t.Context()); err != nil || len(granted) != 0 {
		t.Error(granted, err)
	}
	f.Give(f.ID, f.Agent, space.Exclusive)
	if granted, err := f.me().Spaces(t.Context()); err != nil || !granted[0].Preparing {
		t.Errorf("the agent sees %+v, %v", granted, err)
	}
	testdocker.Run(t, "rm", "-f", name)
	f.Await(space.StateConnected)
	if granted, err := f.me().Spaces(t.Context()); err != nil || granted[0].Preparing || !granted[0].Main {
		t.Errorf("then the agent sees %+v, %v", granted, err)
	}
}

// TestWithoutAKeeper: a core that has none makes nothing.
func TestWithoutAKeeper(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.CreateContainer(t.Context(), "Home"); !errors.Is(err, space.ErrNoContainers) || f.MakesContainers() {
		t.Errorf("without a keeper: %v", err)
	}
	f.Connect()
	if err := f.Rebuild(t.Context(), f.ID); !errors.Is(err, space.ErrKind) {
		t.Errorf("a machine over SSH, anew: %v", err)
	}
}
