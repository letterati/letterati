package spacetools_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/spacetools"
)

func (b *bench) log(agent *uuid.UUID, before int64) spacetools.Log {
	b.t.Helper()
	l, err := spacetools.ReadLog(b.t.Context(), b.Pool, b.ID, agent, before)
	if err != nil {
		b.t.Fatal(err)
	}
	return l
}

// newest is all that is known of what was begun last.
func (b *bench) newest() spacetools.Entry {
	b.t.Helper()
	l := b.log(nil, 0)
	if len(l.Entries) == 0 {
		b.t.Fatal("nothing is in the log")
	}
	e, err := spacetools.ReadEntry(b.t.Context(), b.Pool, l.Entries[0].ID)
	if err != nil {
		b.t.Fatal(err)
	}
	return e
}

// closed is the same once its end is known.
func (b *bench) closed() (e spacetools.Entry) {
	b.t.Helper()
	b.until("nothing in the log is open", func() bool {
		return b.count("SELECT count(*) FROM space_log WHERE state = 'running'") == 0
	})
	return b.newest()
}

func (b *bench) write(path, old, text string) spacetools.Result {
	b.t.Helper()
	return b.make(b.call(spacetools.EditFile, args{"path": path, "old_text": old, "new_text": text}))
}

func TestTheLogOfASpace(t *testing.T) {
	b := newBench(t)
	b.Connect()
	b.watch()

	b.run("echo hello; pwd", args{"directory": "/tmp"})
	if e := b.closed(); e.Kind != spacetools.KindCommand || e.Agent != b.Agent || e.What != "echo hello; pwd" || e.Cut || e.Directory != "/tmp" || e.Input ||
		e.State != "exited" || e.ExitCode != 0 || e.Output != "hello\n/tmp" || e.OutputCut || e.EndedAt == nil || e.Room != nil {
		t.Errorf("one that went well: %+v", e)
	}
	b.run("cat >/dev/null; exit 3", args{"input": "a password"})
	if e := b.closed(); e.State != "exited" || e.ExitCode != 3 || !e.Input {
		t.Errorf("one that failed: %+v", e)
	}
	if n := b.count("SELECT count(*) FROM space_log l WHERE l::text LIKE '%a password%'"); n != 0 {
		t.Error("the input is in the log")
	}
	b.run("sleep 60", args{"timeout": 1})
	if e := b.closed(); e.State != string(space.ProcessTimedOut) {
		t.Errorf("one that took too long: %+v", e)
	}
	b.run("true", args{"directory": "nowhere"})
	if e := b.closed(); e.State != string(space.ProcessFailed) || e.Reason == "" {
		t.Errorf("one that did not start: %+v", e)
	}
	script := "seq 1 5000\n#" + strings.Repeat("尾", 5000)
	b.run(script, nil)
	if e := b.closed(); e.State != "exited" || !e.Cut || e.What != string([]rune(script)[:4000]) || !e.OutputCut || utf8.RuneCountInString(e.Output) > 2000 || !strings.HasSuffix(e.Output, "\n5000") {
		t.Errorf("a long one: %s with %d, %d characters and %q", e.State, e.ExitCode, utf8.RuneCountInString(e.What), e.Output)
	}
	if e := b.log(nil, 0).Entries[0]; !strings.HasPrefix(e.What, "seq 1 5000 #尾") || utf8.RuneCountInString(e.What) > 201 || e.Output != "" {
		t.Errorf("a long one in the list: %+v", e)
	}
	id := b.run("echo begun; exec sleep 600", args{"wait": 0}).Command.ID
	if e := b.newest(); e.State != "running" || e.EndedAt != nil {
		t.Errorf("one that runs: %+v", e)
	}
	b.until("it says something", func() bool { return b.process("output", id, nil).Command.Output == "begun" })
	b.process("stop", id, nil)
	if e := b.closed(); e.State != string(space.ProcessStopped) || e.Output != "begun" {
		t.Errorf("one that was stopped: %+v", e)
	}
	b.run("printf 'a\\0b\\377'", nil)
	if e := b.closed(); e.Output != "a\uFFFDb\uFFFD" {
		t.Errorf("strange output: %q", e.Output)
	}

	// To look at something is no deed, nor is what never got as far.
	deeds := b.count("SELECT count(*) FROM space_log")
	b.make(b.call(spacetools.ReadFile, args{"path": "nothing"}))
	b.process("list", "", nil)
	b.run(" ", nil)
	b.write("nothing", "x", "y")
	if n := b.count("SELECT count(*) FROM space_log"); n != deeds {
		t.Errorf("%d more in the log", n-deeds)
	}
	b.write("notes/a.txt", "", "a secret\n")
	if e := b.closed(); e.Kind != spacetools.KindCreate || e.State != spacetools.StateDone || e.What != b.Machine.Home+"/notes/a.txt" || e.EndedAt == nil || e.Output != "" {
		t.Errorf("a new file: %+v", e)
	}
	b.write("notes/a.txt", "secret", "poem")
	if e := b.closed(); e.Kind != spacetools.KindChange || e.State != spacetools.StateDone {
		t.Errorf("a file that was changed: %+v", e)
	}
	b.write("notes/a.txt", "", "other")
	if e := b.closed(); e.Kind != spacetools.KindCreate || e.State != string(space.ProcessFailed) || e.Reason == "" {
		t.Errorf("a file that was there: %+v", e)
	}
	b.Machine.Root("chmod 500 " + b.Machine.Home + "/notes")
	b.write("notes/a.txt", "poem", "x")
	if e := b.closed(); e.Kind != spacetools.KindChange || e.State != string(space.ProcessFailed) || !strings.Contains(e.Reason, "permission denied") {
		t.Errorf("a file that cannot be changed: %+v", e)
	}
	if n := b.count("SELECT count(*) FROM space_log l WHERE l::text LIKE '%secret%'"); n != 0 {
		t.Error("what is in a file is in the log")
	}

	// The machine cannot begin anything.
	b.Machine.Root("chmod 500 " + b.Machine.Home + "/.letterati/processes")
	if got := b.run("true", nil); got.Say != "space_refused" {
		t.Errorf("without a place for it: %+v", got)
	}
	if e := b.closed(); e.State != string(space.ProcessFailed) || !strings.Contains(e.Reason, "permission denied") {
		t.Errorf("without a place for it: %+v", e)
	}
	b.Machine.Root("chmod 700 " + b.Machine.Home + "/.letterati/processes")
	// What it keeps of a command is broken.
	id = b.run("exec sleep 600", args{"wait": 0}).Command.ID
	b.Machine.Root("echo { > " + b.Machine.Home + "/.letterati/processes/" + id + "/exit.json")
	b.until("nobody knows", func() bool { b.clock.Advance(5 * time.Second); return b.newest().State != "running" })
	if e := b.closed(); e.State != spacetools.StateUnknown || e.EndedAt != nil {
		t.Errorf("one whose record is broken: %+v", e)
	}
	if e := b.log(nil, 0).Entries[0]; e.State != spacetools.StateUnknown {
		t.Errorf("listed: %+v", e)
	}
}

func TestTheLogStaysWhenASpaceIsTakenBack(t *testing.T) {
	b := newBench(t)
	b.Connect()
	b.watch()
	b.run("echo begun; exec sleep 600", args{"wait": 0})
	waiting := b.waits("exec sleep 600")
	if err := b.Revoke(t.Context(), b.ID, b.Agent); err != nil {
		t.Fatal(err)
	}
	<-waiting
	b.closed()
	for _, e := range b.log(nil, 0).Entries {
		if e.State != string(space.ProcessStopped) || e.EndedAt == nil {
			t.Errorf("%+v", e)
		}
	}

	// Out of reach, the command goes on until the machine is back.
	b.Give(b.ID, b.Agent, space.Authorized)
	b.run("exec sleep 600", args{"wait": 0})
	if err := b.SetEnabled(t.Context(), b.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := b.Revoke(t.Context(), b.ID, b.Agent); err != nil {
		t.Fatal(err)
	}
	if e := b.newest(); e.State != "running" {
		t.Errorf("out of reach: %+v", e)
	}
	if err := b.SetEnabled(t.Context(), b.ID, true); err != nil {
		t.Fatal(err)
	}
	if e := b.closed(); e.State != string(space.ProcessStopped) {
		t.Errorf("back in reach: %+v", e)
	}

	entry := b.newest().ID
	if _, err := b.Delete(t.Context(), b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := spacetools.ReadLog(t.Context(), b.Pool, b.ID, nil, 0); !errors.Is(err, space.ErrNotFound) {
		t.Errorf("the log of a Space that is gone: %v", err)
	}
	if _, err := spacetools.ReadEntry(t.Context(), b.Pool, entry); !errors.Is(err, spacetools.ErrNoEntry) {
		t.Errorf("an entry of a Space that is gone: %v", err)
	}
}

// What a core that was killed left open is closed by the next one, though the
// agent never wakes again.
func TestTheLogAfterACoreWasKilled(t *testing.T) {
	b := newBench(t)
	b.Connect()
	ended := b.run("echo done", nil).Command.ID // nobody watches yet
	open := func(call, kind string) {
		t.Helper()
		if _, err := b.Pool.Exec(t.Context(), `INSERT INTO space_log (space_id, agent_id, member_id, call_id, kind, what, cut, directory, input, started_at)
			VALUES ($1, $2, $3, $4, $5, 'x', false, '', false, $6)`, b.ID, b.Agent, b.agent.Member, call, kind, start); err != nil {
			t.Fatal(err)
		}
	}
	open("never234", spacetools.KindCommand)
	open("maybe234", spacetools.KindChange)
	b.watch()
	b.closed()
	var got []string
	for _, e := range b.log(nil, 0).Entries {
		got = append(got, e.State)
	}
	if want := []string{spacetools.StateUnknown, spacetools.StateUnknown, "exited"}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v (%s)", got, want, ended)
	}
}

func TestTheLogOfSeveralAgents(t *testing.T) {
	b := newBench(t)
	b.Attach()
	b.watch()
	b.clock.Advance(time.Second)
	ada, bea := b.agent, b.somebody("Bea")
	b.Give(b.ID, ada.ID, space.Authorized)
	b.Give(b.ID, bea.ID, space.Authorized)
	if l := b.log(nil, 0); len(l.Entries) != 0 || len(l.Agents) != 0 || l.More {
		t.Errorf("before anything was done: %+v", l)
	}
	b.run("echo ada", nil)
	b.agent = bea
	b.run("echo bea", nil)
	b.closed()
	if l := b.log(nil, 0); len(l.Entries) != 2 || l.Entries[0].Agent != bea.ID || l.Entries[1].Agent != ada.ID || !slices.Equal(l.Agents, []uuid.UUID{ada.ID, bea.ID}) {
		t.Errorf("of both: %+v", l)
	}
	if l := b.log(&ada.ID, 0); len(l.Entries) != 1 || l.Entries[0].What != "echo ada" || len(l.Agents) != 2 {
		t.Errorf("of one: %+v", l)
	}
	if n := b.count("SELECT count(*) FROM events WHERE kind = $1", events.KindCommand); n != 0 {
		t.Errorf("%d agents were told", n)
	}

	// All at the same time.
	if _, err := b.Pool.Exec(t.Context(), `INSERT INTO space_log (space_id, agent_id, member_id, call_id, kind, what, cut, directory, input, state, started_at, ended_at)
		SELECT $1, $2, $3, 'call', 'command', n, false, '', false, 'exited', $4, $4 FROM generate_series(1, 118) n`, b.ID, ada.ID, ada.Member, start); err != nil {
		t.Fatal(err)
	}
	var sizes []int
	seen, before := map[string]bool{}, int64(0)
	for {
		l := b.log(nil, before)
		sizes = append(sizes, len(l.Entries))
		for _, e := range l.Entries {
			seen[e.What] = true
		}
		if !l.More {
			break
		}
		before = l.Entries[len(l.Entries)-1].ID
	}
	if fmt.Sprint(sizes) != "[50 50 20]" || len(seen) != 120 {
		t.Errorf("pages of %v with %d different entries", sizes, len(seen))
	}
}
