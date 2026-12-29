package spacetools_test

import (
	"log/slog"
	"testing"
	"time"

	kibotos "github.com/felinics/kibotos-sdk/sdks/go"

	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/spacetest"
	"github.com/letterati/letterati/internal/spacetools"
)

// newCloudBench is a bench whose Space is a machine of Kibotos Cloud, and the
// agent's own.
func newCloudBench(t *testing.T) *bench {
	t.Helper()
	t.Parallel()
	f := spacetest.InCloud(t)
	b := newBenchAt(t, f, f.Moving)
	b.Rent("Cloud")
	return b
}

// runs is how often the machine was started, and whether it runs.
func (b *bench) runs() (int, bool) {
	b.t.Helper()
	all := b.Cloud.All()
	if len(all) != 1 {
		b.t.Fatalf("there are %d machines", len(all))
	}
	return all[0].Runs, all[0].Status == kibotos.WorkspaceStatusAvailable
}

func (b *bench) sleeps() {
	b.t.Helper()
	b.Pass(31 * time.Minute)
	b.Await(space.StateStopped)
	b.until("it is stopped", func() bool { return b.Cloud.All()[0].Status == kibotos.WorkspaceStatusStopped })
}

// TestAMachineThatStops: what an agent does there starts it, and a look at what runs
// does not.
func TestAMachineThatStops(t *testing.T) {
	b := newCloudBench(t)
	if got := b.run("echo kept > ~/kept", nil); got.Refused || got.Command.State != "exited" {
		t.Fatalf("it ran %+v", got)
	}
	stops := func() bool {
		places, err := b.tools.Places(t.Context(), b.Agent)
		if err != nil || len(places) != 1 {
			t.Fatalf("places %+v, %v", places, err)
		}
		return places[0].Stops
	}
	if !stops() {
		t.Error("the agent is not told that it stops")
	}
	b.sleeps()
	if got := b.process("list", "", nil); got.Refused || len(got.Lists) != 1 || got.Lists[0].State != space.StateStopped {
		t.Errorf("listed %+v", got)
	}
	if n, runs := b.runs(); runs || n != 1 {
		t.Errorf("a look at it started it: %d", n)
	}
	if got := b.run("cat ~/kept", nil); got.Refused || got.Command.Output != "kept" {
		t.Errorf("after it stopped it ran %+v", got)
	}
	if n, runs := b.runs(); !runs || n != 2 {
		t.Errorf("it was started %d times", n)
	}

	// One that takes long: the agent is told so, and nothing was run.
	b.sleeps()
	letGo := b.Cloud.Hold(kibotos.WorkspaceStatusStarting)
	done := make(chan spacetools.Result, 1)
	go func() { done <- b.run("touch ~/never", nil) }()
	b.until("it starts", func() bool { return b.Cloud.All()[0].Status == kibotos.WorkspaceStatusStarting })
	for len(done) == 0 {
		b.clock.Advance(5 * time.Second)
		time.Sleep(10 * time.Millisecond)
	}
	if got := <-done; got.Say != "space_away" || got.State != space.StateStarting || !got.Refused {
		t.Errorf("while it starts: %+v", got)
	}
	letGo()
	b.Await(space.StateConnected)
	if got := b.run("ls ~", nil); got.Command.Output != "kept" {
		t.Errorf("then there is %q", got.Command.Output)
	}
	if err := b.SetAlways(t.Context(), b.ID, true); err != nil {
		t.Fatal(err)
	}
	if stops() {
		t.Error("the agent is told that it stops, and it runs all the time")
	}
}

// TestACommandKeepsTheMachine: one in the background does, and when the machine
// stops all the same, since there was no core, the agent is told.
func TestACommandKeepsTheMachine(t *testing.T) {
	b := newCloudBench(t)
	id := b.run("sleep 6000", args{"wait_seconds": 0}).Command.ID
	b.Pass(3 * time.Hour)
	if n, runs := b.runs(); !runs || n != 1 {
		t.Fatalf("with a command it runs: %v, and was started %d times", runs, n)
	}
	b.StopCore()
	for range 61 {
		b.clock.Advance(time.Minute)
	}
	b.until("it stops by itself", func() bool { _, runs := b.runs(); return !runs })
	b.Core(0)
	b.tools = spacetools.New(spacetools.Options{Pool: b.Pool, Clock: b.clock, Log: slog.New(slog.NewTextHandler(t.Output(), nil)), Bell: b.Bell, Spaces: b.Manager, Files: b.files})
	b.watch()
	if c := b.hears(id); c.State != "lost" || c.Space != "Cloud" || c.Command != "sleep 6000" {
		t.Errorf("told %+v", c)
	}
}
