package space_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/space"
)

// stubborn ignores the request to end, so ending it takes a while.
func (f *fixture) stubborn() string {
	return `trap "" TERM; echo ready; ` + f.marked("stubborn")
}

// runs reports whether a command with this mark runs on the machine, which
// other tests use as well. The pattern does not find itself.
func (f *fixture) runs(mark string) bool {
	f.T.Helper()
	mark += "-" + f.Machine.User
	return f.Machine.Root("pgrep -u root,"+f.Machine.User+" -f '["+mark[:1]+"]"+mark[1:]+"' || true") != ""
}

// marked is a command that can be told from the others.
func (f *fixture) marked(mark string) string {
	return "exec -a " + mark + "-" + f.Machine.User + " sleep 600"
}

func (f *fixture) awaitGone(mark string) {
	f.T.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if !f.runs(mark) {
			return
		}
	}
	f.T.Fatalf("%s still runs", mark)
}

// ready waits until a command has printed something.
func (f *fixture) ready(agent uuid.UUID, id string) {
	f.T.Helper()
	enough := errors.New("enough")
	ctx, cancel := context.WithTimeout(f.T.Context(), 30*time.Second)
	defer cancel()
	if _, err := f.As(agent).Follow(ctx, f.ID, id, 0, func([]byte) error { return enough }); !errors.Is(err, enough) {
		f.T.Fatal(err)
	}
}

// has returns how an agent has the Space, or nil.
func (f *fixture) has(agent uuid.UUID) *space.Granted {
	f.T.Helper()
	all, err := f.As(agent).Spaces(f.T.Context())
	if err != nil {
		f.T.Fatal(err)
	}
	for _, g := range all {
		if g.ID == f.ID {
			return &g
		}
	}
	return nil
}

// left is how many commands are written down.
func (f *fixture) left() int {
	f.T.Helper()
	var n int
	if err := f.Pool.QueryRow(f.T.Context(), "SELECT count(*) FROM space_processes").Scan(&n); err != nil {
		f.T.Fatal(err)
	}
	return n
}

// everything is all an agent can do in a Space.
func everything(ctx context.Context, a space.Agent, id uuid.UUID, process string) map[string]error {
	out := map[string]error{}
	_, out["start"] = a.Start(ctx, id, space.Command{Command: "touch ~/intruder"})
	_, out["process"] = a.Process(ctx, id, process)
	_, out["processes"] = a.Processes(ctx, id)
	_, out["wait"] = a.Wait(ctx, id, process)
	out["write input"] = a.WriteInput(ctx, id, process, []byte("x"), true)
	_, out["follow"] = a.Follow(ctx, id, process, 0, func([]byte) error { return nil })
	_, out["output"] = a.Output(ctx, id, process, 0, 1)
	_, out["stop"] = a.Stop(ctx, id, process)
	_, out["stat"] = a.Stat(ctx, id, "~")
	_, _, out["list"] = a.List(ctx, id, "~")
	_, _, out["open file"] = a.OpenFile(ctx, id, "~/.profile", 0, 0)
	_, out["write file"] = a.WriteFile(ctx, id, "~/intruder", strings.NewReader(""), 0, false)
	return out
}

// TestNoGrantIsNoSpace: an agent without a Space cannot tell it from one
// that does not exist, connected or not.
func TestNoGrantIsNoSpace(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Connect()
	ctx := t.Context()
	p := f.start(f.marked("precious"))
	stranger := f.As(f.NewAgent())
	compare := func(when string) {
		t.Helper()
		none := everything(ctx, stranger, uuid.New(), p.ID)
		for what, err := range everything(ctx, stranger, f.ID, p.ID) {
			if !errors.Is(err, space.ErrNotFound) || err.Error() != none[what].Error() {
				t.Errorf("%s, %s: %v; with no such Space: %v", when, what, err, none[what])
			}
		}
		if all, err := stranger.Spaces(ctx); err != nil || len(all) != 0 {
			t.Errorf("%s, Spaces: %+v, %v", when, all, err)
		}
	}
	compare("connected")
	if !f.runs("precious") {
		t.Error("a stranger ended a command")
	}
	f.Machine.Root("[ ! -e " + f.Machine.Home + "/intruder ]")
	if err := f.SetEnabled(ctx, f.ID, false); err != nil {
		t.Fatal(err)
	}
	f.Await(space.StateDisabled)
	compare("disabled")
}

// TestWhoHasASpace covers the two ways of having one, and the main one.
func TestWhoHasASpace(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	a, b := f.Agent, f.NewAgent()
	var ids []uuid.UUID
	for i := range 3 {
		p := f.Place()
		p.Name = strconv.Itoa(i)
		id, err := f.Create(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	// check compares who has what, as "agent mode main" for each Space.
	check := func(want ...string) {
		t.Helper()
		all, err := f.Spaces(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for i, s := range all {
			var have []string
			for _, g := range s.Grants {
				one := map[uuid.UUID]string{a: "a ", b: "b "}[g.Agent] + string(g.Mode)
				if g.Main {
					one += " main"
				}
				have = append(have, one)
			}
			slices.Sort(have)
			if got := strings.Join(have, ", "); got != want[i] {
				t.Errorf("Space %d: %q, want %q", i, got, want[i])
			}
		}
	}
	grant := func(want error, i int, agent uuid.UUID, mode space.Mode) {
		t.Helper()
		if err := f.Grant(ctx, ids[i], agent, mode, ""); !errors.Is(err, want) {
			t.Errorf("give %d as %s: %v, want %v", i, mode, err, want)
		}
	}
	change := func(want error, i int, agent uuid.UUID, mode space.Mode) {
		t.Helper()
		if err := f.ChangeGrant(ctx, ids[i], agent, mode, ""); !errors.Is(err, want) {
			t.Errorf("change %d to %s: %v, want %v", i, mode, err, want)
		}
	}
	main := func(want error, i int, agent uuid.UUID) {
		t.Helper()
		if err := f.SetMain(ctx, ids[i], agent); !errors.Is(err, want) {
			t.Errorf("make %d the main one: %v, want %v", i, err, want)
		}
	}
	check("", "", "")
	grant(nil, 0, a, space.Authorized)
	grant(nil, 1, a, space.Exclusive)
	grant(nil, 2, a, space.Exclusive)
	check("a authorized", "a exclusive main", "a exclusive")
	grant(space.ErrGranted, 0, a, space.Authorized)
	grant(space.ErrGranted, 0, a, space.Exclusive)
	grant(space.ErrNotAlone, 0, b, space.Exclusive)
	grant(space.ErrExclusive, 1, b, space.Authorized)
	grant(space.ErrExclusive, 1, b, space.Exclusive)
	grant(space.ErrNoAgent, 0, uuid.New(), space.Authorized)
	grant(nil, 0, b, space.Authorized)
	check("a authorized, b authorized", "a exclusive main", "a exclusive")

	// With somebody else there, nobody gets it alone.
	change(space.ErrNotAlone, 0, a, space.Exclusive)
	change(space.ErrNotGranted, 1, b, space.Authorized)
	main(space.ErrNotExclusive, 0, a)
	main(space.ErrNotGranted, 1, b)
	if err := f.Revoke(ctx, ids[0], b); err != nil {
		t.Fatal(err)
	}
	change(nil, 0, a, space.Exclusive)
	check("a exclusive", "a exclusive main", "a exclusive")
	main(nil, 2, a)
	main(nil, 2, a)
	check("a exclusive", "a exclusive", "a exclusive main")

	// Nobody becomes the main one by itself.
	if err := f.Revoke(ctx, ids[2], a); err != nil {
		t.Fatal(err)
	}
	if err := f.Revoke(ctx, ids[2], a); !errors.Is(err, space.ErrNotGranted) {
		t.Errorf("taken back twice: %v", err)
	}
	check("a exclusive", "a exclusive", "")
	grant(nil, 2, a, space.Exclusive)
	check("a exclusive", "a exclusive", "a exclusive")
	main(nil, 0, a)
	change(nil, 0, a, space.Exclusive) // another note, no other mode
	check("a exclusive main", "a exclusive", "a exclusive")
	change(nil, 0, a, space.Authorized)
	check("a authorized", "a exclusive", "a exclusive")

	// The agent sees its main one first, and nothing of who else is there.
	main(nil, 2, a)
	grant(nil, 0, b, space.Authorized)
	mine, err := f.As(a).Spaces(ctx)
	if err != nil || len(mine) != 3 || mine[0].ID != ids[2] || !mine[0].Main || mine[0].Name != "2" {
		t.Errorf("Spaces of a: %+v, %v", mine, err)
	}
	if err := f.ChangeGrant(ctx, ids[0], b, space.Authorized, strings.Repeat("x", 1001)); !errors.Is(err, space.ErrNote) {
		t.Errorf("a long note: %v", err)
	}
	if err := f.ChangeGrant(ctx, ids[0], b, space.Authorized, "  mind the cat \n"); err != nil {
		t.Fatal(err)
	}
	if theirs, err := f.As(b).Spaces(ctx); err != nil || len(theirs) != 1 || theirs[0].Note != "mind the cat" {
		t.Errorf("Spaces of b: %+v, %v", theirs, err)
	}
}

// TestGrantsAtOnce: of several agents given a Space for themselves at the
// same time, one gets it; of several Spaces given to an agent, one is the
// main one.
// Where an agent is alone, coding agents ask nobody: what the user chose for a machine
// of their own does not hold there.
func TestConnectorsOfASpace(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	id, err := f.Create(ctx, f.Place())
	if err != nil {
		t.Fatal(err)
	}
	check := func(codex, claude driver.Connectors) {
		t.Helper()
		all, err := f.Spaces(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := all[0].Connectors; got["codex"] != codex || got["claude"] != claude {
			t.Errorf("they are %v, want %s and %s", got, codex, claude)
		}
	}
	set := func(c driver.Connectors) {
		t.Helper()
		if err := f.SetConnectors(ctx, id, "claude", c); err != nil {
			t.Fatal(err)
		}
	}
	check(driver.ConnectorsConfigured, driver.ConnectorsConfigured)
	set(driver.ConnectorsOn)
	check(driver.ConnectorsConfigured, driver.ConnectorsOn)
	if err := f.Grant(ctx, id, f.Agent, space.Authorized, ""); err != nil {
		t.Fatal(err)
	}
	check(driver.ConnectorsConfigured, driver.ConnectorsOn)
	if err := f.ChangeGrant(ctx, id, f.Agent, space.Exclusive, ""); err != nil {
		t.Fatal(err)
	}
	check(driver.ConnectorsOff, driver.ConnectorsOff)
	set(driver.ConnectorsOn)
	if err := f.ChangeGrant(ctx, id, f.Agent, space.Exclusive, "a note"); err != nil {
		t.Fatal(err)
	}
	check(driver.ConnectorsOff, driver.ConnectorsOn)
	if err := f.SetConnectors(ctx, id, "pi", driver.ConnectorsOn); !errors.Is(err, space.ErrConnectors) {
		t.Errorf("one that has none: %v", err)
	}
}

func TestGrantsAtOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	id, err := f.Create(ctx, f.Place())
	if err != nil {
		t.Fatal(err)
	}
	var all sync.WaitGroup
	for i := range 6 {
		mode := []space.Mode{space.Exclusive, space.Authorized}[i%2]
		agent := f.NewAgent()
		p := f.Place()
		p.Name = strconv.Itoa(i)
		own, err := f.Create(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		all.Go(func() {
			if err := f.Grant(ctx, id, agent, mode, ""); err != nil && !errors.Is(err, space.ErrExclusive) && !errors.Is(err, space.ErrNotAlone) {
				t.Error(err)
			}
		})
		all.Go(func() {
			if err := f.Grant(ctx, own, f.Agent, space.Exclusive, ""); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	s, err := f.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	alone := slices.ContainsFunc(s.Grants, func(g space.Grant) bool { return g.Mode == space.Exclusive })
	if len(s.Grants) == 0 || (alone && len(s.Grants) > 1) {
		t.Errorf("who has it: %+v", s.Grants)
	}
	mine, err := f.me().Spaces(ctx)
	if err != nil || len(mine) != 6 || !mine[0].Main || mine[1].Main {
		t.Errorf("Spaces: %+v, %v", mine, err)
	}
}

// TestOnlyOnesOwnCommands covers two agents on one machine.
func TestOnlyOnesOwnCommands(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Attach()
	ctx := t.Context()
	other := f.NewAgent()
	f.Give(f.ID, f.Agent, space.Authorized)
	f.Give(f.ID, other, space.Authorized)
	mine, theirs := f.start(f.marked("mine")), f.startAs(other, f.marked("theirs"))
	for agent, own := range map[uuid.UUID]string{f.Agent: mine.ID, other: theirs.ID} {
		if ps, err := f.As(agent).Processes(ctx, f.ID); err != nil || len(ps) != 1 || ps[0].ID != own {
			t.Errorf("listed %+v, %v, want %s", ps, err, own)
		}
	}
	unknown := everything(ctx, f.me(), f.ID, "none")
	calls := everything(ctx, f.me(), f.ID, theirs.ID)
	for _, what := range []string{"process", "wait", "write input", "follow", "output", "stop"} {
		if err := calls[what]; !errors.Is(err, space.ErrMissing) || strings.ReplaceAll(err.Error(), theirs.ID, "none") != unknown[what].Error() {
			t.Errorf("%s: %v; of an unknown one: %v", what, err, unknown[what])
		}
	}
	// Its id is no way in either.
	var bad *space.InvalidError
	if p, err := f.me().Start(ctx, f.ID, space.Command{ID: theirs.ID, Command: "true"}); !errors.As(err, &bad) {
		t.Errorf("starting with another's id: %+v, %v", p, err)
	}

	// Taken back from one, the other goes on.
	if err := f.Revoke(ctx, f.ID, f.Agent); err != nil {
		t.Fatal(err)
	}
	if f.runs("mine") || !f.runs("theirs") {
		t.Errorf("mine runs: %v, theirs: %v", f.runs("mine"), f.runs("theirs"))
	}
	if _, err := f.As(other).Process(ctx, f.ID, theirs.ID); err != nil {
		t.Error(err)
	}
	if n := f.left(); n != 1 {
		t.Errorf("%d commands written down", n)
	}
}

// TestRevoke covers taking a Space back while it is connected.
func TestRevoke(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Connect()
	ctx := t.Context()
	f.Machine.Root("echo kept > " + f.Machine.Home + "/file")
	ended := f.start("true")
	f.follow(ended.ID, 0)
	running := []string{f.start(f.marked("plain")).ID, f.start("sudo -n bash -c '" + f.marked("asroot") + "'").ID, f.start("timeout 600 bash -c '" + f.marked("nested") + "'").ID, f.start(f.stubborn()).ID}
	f.ready(f.Agent, running[3])
	waited := make(chan error, 1)
	go func() {
		_, err := f.me().Wait(ctx, f.ID, running[0])
		waited <- err
	}()
	// The page that asked is closed at once.
	closed, cancel := context.WithCancel(ctx)
	cancel()
	if err := f.Revoke(closed, f.ID, f.Agent); err != nil {
		t.Fatal(err)
	}
	for _, mark := range []string{"plain", "asroot", "nested", "stubborn"} {
		if f.runs(mark) {
			t.Errorf("%s still runs", mark)
		}
	}
	// How it ended, or that the Space is gone.
	if err := <-waited; err != nil && !errors.Is(err, space.ErrNotFound) {
		t.Errorf("who waited: %v", err)
	}
	if got := f.Machine.Root("cat " + f.Machine.Home + "/file"); got != "kept" {
		t.Errorf("the file has %q", got)
	}
	if f.has(f.Agent) != nil || f.left() != 0 {
		t.Errorf("has it: %+v, %d commands written down", f.has(f.Agent), f.left())
	}
	// Whoever has it next finds none of them, and neither does the agent when
	// it has it again.
	f.Give(f.ID, f.Agent, space.Exclusive)
	if ps, err := f.me().Processes(ctx, f.ID); err != nil || len(ps) != 0 {
		t.Errorf("processes: %+v, %v", ps, err)
	}
	if _, err := f.me().Process(ctx, f.ID, ended.ID); !errors.Is(err, space.ErrMissing) {
		t.Errorf("an ended one: %v", err)
	}
}

// TestRevokeFails covers a command nobody can end: root's, which ignores the
// request to end, where the user is no administrator any more.
func TestRevokeFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Connect()
	ctx := t.Context()
	rules := "/etc/sudoers.d/" + f.Machine.User
	p := f.start("sudo -n bash -c 'trap \"\" TERM; echo ready; " + f.marked("rooted") + "'")
	f.ready(f.Agent, p.ID)
	f.Machine.Root("mv " + rules + " /root/" + f.Machine.User)
	if err := f.Revoke(ctx, f.ID, f.Agent); !errors.Is(err, space.ErrStillRunning) {
		t.Errorf("taken back: %v", err)
	}
	if _, err := f.Delete(ctx, f.ID); !errors.Is(err, space.ErrStillRunning) {
		t.Errorf("deleted: %v", err)
	}
	if g := f.has(f.Agent); g == nil || !g.Main || g.Mode != space.Exclusive || g.State != space.StateConnected {
		t.Errorf("afterwards: %+v", g)
	}
	if now, err := f.me().Process(ctx, f.ID, p.ID); err != nil || now.State != space.ProcessRunning {
		t.Errorf("the command: %+v, %v", now, err)
	}
	f.Machine.Root("mv /root/" + f.Machine.User + " " + rules)
	if err := f.Revoke(ctx, f.ID, f.Agent); err != nil {
		t.Fatal(err)
	}
	if f.runs("rooted") {
		t.Error("the command still runs")
	}
}

// TestRevokeOffline: the grant goes at once, the commands when the machine is
// back, whatever happens in between.
func TestRevokeOffline(t *testing.T) {
	t.Parallel()
	for name, between := range map[string]func(*fixture, uuid.UUID){
		"nothing": func(*fixture, uuid.UUID) {},
		"given to the same agent again": func(f *fixture, _ uuid.UUID) {
			f.Give(f.ID, f.Agent, space.Authorized)
		},
		"given to another": func(f *fixture, _ uuid.UUID) {
			f.Give(f.ID, f.NewAgent(), space.Exclusive)
		},
		"another core": func(f *fixture, _ uuid.UUID) { f.Core(1) },
		"taken back from the other too": func(f *fixture, other uuid.UUID) {
			if err := f.Revoke(f.T.Context(), f.ID, other); err != nil {
				f.T.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.Attach()
			ctx, other := t.Context(), f.NewAgent()
			f.Give(f.ID, f.Agent, space.Authorized)
			if name == "taken back from the other too" {
				f.Give(f.ID, other, space.Authorized)
				f.startAs(other, f.marked("theirs"))
			}
			p := f.start(f.marked("offline"))
			if err := f.SetEnabled(ctx, f.ID, false); err != nil {
				t.Fatal(err)
			}
			f.Await(space.StateDisabled)
			if err := f.Revoke(ctx, f.ID, f.Agent); err != nil {
				t.Fatal(err)
			}
			if f.has(f.Agent) != nil {
				t.Error("the agent still has it")
			}
			if !f.runs("offline") {
				t.Error("the command ended with nobody there")
			}
			between(f, other)
			if s, err := f.Get(f.ID); err != nil || s.Ending < 1 {
				t.Errorf("to end: %d, %v", s.Ending, err)
			}
			if err := f.SetEnabled(ctx, f.ID, true); err != nil {
				t.Fatal(err)
			}
			// Before anybody can use it.
			s := f.Await(space.StateConnected)
			if f.runs("offline") || f.runs("theirs") {
				t.Error("connected, and a command of before still runs")
			}
			if s.Ending != 0 || f.left() != 0 {
				t.Errorf("connected, and left: %d to end, %d written down", s.Ending, f.left())
			}
			if f.has(f.Agent) != nil {
				if _, err := f.me().Process(ctx, f.ID, p.ID); !errors.Is(err, space.ErrMissing) {
					t.Errorf("the old command: %v", err)
				}
			}
		})
	}
}

// TestRevokeInterrupted breaks things while a command that takes its time is
// being ended: the Space is taken back in the end, and the command ends.
func TestRevokeInterrupted(t *testing.T) {
	t.Parallel()
	for name, breakIt := range map[string]func(*fixture){
		"wire cut":      func(f *fixture) { f.Wire.Cut() },
		"wire silent":   func(f *fixture) { f.Wire.Silence(true); time.Sleep(4 * time.Second); f.Wire.Silence(false) },
		"daemon killed": func(f *fixture) { f.killDaemon() },
		"core stopped":  func(f *fixture) { f.StopCore() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.Connect()
			p := f.start(f.stubborn())
			f.ready(f.Agent, p.ID)
			done := make(chan error, 1)
			go func() { done <- f.Revoke(t.Context(), f.ID, f.Agent) }()
			time.Sleep(300 * time.Millisecond)
			breakIt(f)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if f.has(f.Agent) != nil {
				t.Error("the agent still has it")
			}
			if name == "core stopped" {
				f.Core(0)
			}
			f.awaitGone("stubborn")
			for deadline := time.Now().Add(30 * time.Second); f.left() != 0; time.Sleep(50 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("%d commands written down", f.left())
				}
			}
		})
	}
}

func (f *fixture) killDaemon() {
	f.T.Helper()
	f.Machine.Root("pkill -KILL -u " + f.Machine.User + " -f 'letterati-spaced serve'")
}

// TestCoreKilledMeanwhile puts into the database what a core leaves that is
// killed at the worst moments, and has the next one go on.
func TestCoreKilledMeanwhile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Connect()
	ctx := t.Context()
	record := func(id string) {
		t.Helper()
		if _, err := f.Pool.Exec(ctx, "INSERT INTO space_processes (space_id, process_id, agent_id, started_at) VALUES ($1, $2, $3, now())", f.ID, id, f.Agent); err != nil {
			t.Fatal(err)
		}
	}
	// Written down, and the daemon never heard of it: the same id starts it.
	record("lost")
	if _, err := f.me().Process(ctx, f.ID, "lost"); !errors.Is(err, space.ErrMissing) {
		t.Errorf("one that never started: %v", err)
	}
	if p, err := f.me().Start(ctx, f.ID, space.Command{ID: "lost", Command: f.marked("found")}); err != nil || p.State != space.ProcessRunning {
		t.Errorf("started again: %+v, %v", p, err)
	}
	// Killed while taking back: some have ended, the agent still has it.
	record("other")
	if _, err := f.me().Stop(ctx, f.ID, "lost"); err != nil {
		t.Fatal(err)
	}
	f.Core(0)
	f.Await(space.StateConnected)
	if err := f.Revoke(ctx, f.ID, f.Agent); err != nil {
		t.Fatal(err)
	}
	if f.runs("found") || f.left() != 0 {
		t.Errorf("%d commands written down", f.left())
	}
	// A request to start that was still on its way starts nothing.
	f.Give(f.ID, f.Agent, space.Exclusive)
	if p, err := f.me().Start(ctx, f.ID, space.Command{ID: "other", Command: f.marked("late")}); err != nil || p.State != space.ProcessStopped {
		t.Errorf("a late start: %+v, %v", p, err)
	}
	if f.runs("late") {
		t.Error("a late start ran")
	}
}

// TestStartWhileTakenBack starts commands all the time while the Space is
// taken back: none is left.
func TestStartWhileTakenBack(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Connect()
	ctx := t.Context()
	var starters sync.WaitGroup
	var begun sync.WaitGroup
	for range 4 {
		begun.Add(1)
		starters.Go(func() {
			for first := true; ; first = false {
				_, err := f.me().Start(ctx, f.ID, space.Command{Command: f.marked("racer")})
				if first {
					begun.Done()
				}
				if errors.Is(err, space.ErrNotFound) || errors.Is(err, space.ErrNotConnected) {
					return
				}
				if err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	begun.Wait()
	if err := f.Revoke(ctx, f.ID, f.Agent); err != nil {
		t.Error(err)
		f.StopCore()
	}
	if f.runs("racer") || f.left() != 0 {
		t.Errorf("%d commands written down", f.left())
	}
	starters.Wait()
	if f.runs("racer") {
		t.Error("one started afterwards")
	}
}

// TestStartUncertain cuts the wire for good while a command starts.
func TestStartUncertain(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Connect()
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	c := space.Command{ID: "maybe", Command: f.marked("maybe")}
	f.Wire.Silence(true)
	if _, err := f.me().Start(ctx, f.ID, c); !errors.Is(err, space.ErrUncertain) {
		t.Errorf("with nobody to answer: %v", err)
	}
	f.Wire.Silence(false)
	f.Wire.Cut()
	// Asked again, it runs once.
	if p, err := f.me().Start(t.Context(), f.ID, c); err != nil && !errors.Is(err, space.ErrNotConnected) {
		t.Errorf("again: %+v, %v", p, err)
	}
	f.Await(space.StateConnected)
	if p, err := f.me().Start(t.Context(), f.ID, c); err != nil || p.State != space.ProcessRunning {
		t.Errorf("once more: %+v, %v", p, err)
	}
	// It is written down as running before the shell has come to what it is to do.
	count := func() string { return f.Machine.Root("pgrep -c -u " + f.Machine.User + " -x sleep || true") }
	n := count()
	for deadline := time.Now().Add(30 * time.Second); n == "0" && time.Now().Before(deadline); n = count() {
		time.Sleep(50 * time.Millisecond)
	}
	if n != "1" {
		t.Errorf("%s of them run", n)
	}
}

// TestDelete covers a Space several agents have.
func TestDelete(t *testing.T) {
	t.Parallel()
	for name, online := range map[string]bool{"connected": true, "not connected": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.Attach()
			ctx, other := t.Context(), f.NewAgent()
			f.Give(f.ID, f.Agent, space.Authorized)
			f.Give(f.ID, other, space.Authorized)
			f.start(f.marked("mine"))
			f.startAs(other, f.marked("theirs"))
			if !online {
				if err := f.SetEnabled(ctx, f.ID, false); err != nil {
					t.Fatal(err)
				}
				f.Await(space.StateDisabled)
			}
			cleaned, err := f.Delete(ctx, f.ID)
			if err != nil || cleaned != online {
				t.Fatalf("cleaned: %v, %v", cleaned, err)
			}
			if f.runs("mine") == online || f.runs("theirs") == online {
				t.Errorf("mine runs: %v, theirs: %v", f.runs("mine"), f.runs("theirs"))
			}
			file := f.Machine.Home + "/" + registered
			if there := f.Machine.Root("[ -e "+file+" ] && echo yes || true") != ""; there == online {
				t.Errorf("registered: %v", there)
			}
			if _, err := f.Get(f.ID); !errors.Is(err, space.ErrNotFound) {
				t.Errorf("after deleting: %v", err)
			}
			if f.has(f.Agent) != nil || f.left() != 0 {
				t.Error("something is left of it")
			}
			if _, err := f.me().Start(ctx, f.ID, space.Command{Command: "true"}); !errors.Is(err, space.ErrNotFound) {
				t.Errorf("a command there: %v", err)
			}
		})
	}
}

// TestAgentGone: the commands of an agent that is taken out of the database
// end, and the Space can be given to another.
func TestAgentGone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Connect()
	ctx := t.Context()
	f.start(f.marked("orphan"))
	if _, err := f.Pool.Exec(ctx, "DELETE FROM agents WHERE person_id = $1", f.Agent); err != nil {
		t.Fatal(err)
	}
	f.Give(f.ID, f.NewAgent(), space.Exclusive)
	f.awaitGone("orphan")
}

// TestForgetOldCommands: what the machine has forgotten is no longer written
// down here, and the rest stays however old it is.
func TestForgetOldCommands(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Connect()
	ctx := t.Context()
	running := f.start(f.marked("old"))
	if _, err := f.Pool.Exec(ctx, "INSERT INTO space_processes (space_id, process_id, agent_id, started_at) VALUES ($1, 'forgotten', $2, now())", f.ID, f.Agent); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Pool.Exec(ctx, "UPDATE space_processes SET started_at = now() - interval '8 days'"); err != nil {
		t.Fatal(err)
	}
	f.Core(0)
	f.Await(space.StateConnected)
	if n := f.left(); n != 1 {
		t.Errorf("%d commands written down", n)
	}
	if ps, err := f.me().Processes(ctx, f.ID); err != nil || len(ps) != 1 || ps[0].ID != running.ID {
		t.Errorf("processes: %+v, %v", ps, err)
	}
}
