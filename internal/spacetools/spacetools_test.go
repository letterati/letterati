package spacetools_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/spacetest"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/tests3"
)

var start = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

// bench is an agent with a Space, and no model: the test makes the calls.
type bench struct {
	*spacetest.Fixture
	t     *testing.T
	clock *clock.Fake
	tools *spacetools.Tools
	agent agents.Agent
	// files are kept in the storage, those of at most a megabyte.
	files *files.Store
}

func newBench(t *testing.T) *bench {
	t.Helper()
	t.Parallel()
	return newBenchAt(t, spacetest.New(t), clock.NewFake(start))
}

func newBenchAt(t *testing.T, f *spacetest.Fixture, clk *clock.Fake) *bench {
	t.Helper()
	b := &bench{Fixture: f, t: t, clock: clk}
	if _, err := dbq.New(b.Pool).EnsureInstallation(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	b.agent = b.somebody("Ada")
	b.Agent = b.agent.ID
	b.files, _ = tests3.Files(t, b.Pool, b.clock, 1<<20)
	b.tools = spacetools.New(spacetools.Options{Pool: b.Pool, Clock: b.clock, Log: slog.New(slog.NewTextHandler(t.Output(), nil)), Bell: b.Bell, Spaces: b.Manager, Files: b.files})
	return b
}

func (b *bench) somebody(name string) agents.Agent {
	b.t.Helper()
	store, id := agents.New(b.Pool, b.clock, b.Bell), uuid.New()
	if err := store.Write(b.t.Context(), agents.First{Agent: id, Letter: events.Letter{To: name, Text: "Hello."}, Language: "en"}); err != nil {
		b.t.Fatal(err)
	}
	all, err := store.List(b.t.Context())
	for _, a := range all {
		if a.ID == id {
			return a
		}
	}
	b.t.Fatalf("no %s among %v %v", name, all, err)
	return agents.Agent{}
}

// watch looks after the commands in the background until the test ends.
func (b *bench) watch() {
	ctx, cancel := context.WithCancel(context.Background())
	var done sync.WaitGroup
	done.Go(func() { b.tools.Run(ctx) })
	b.t.Cleanup(func() { cancel(); done.Wait() })
}

type args = map[string]any

// call is one of the agent's. Where it does not say so, it is for the Space that Connect gives.
func (b *bench) call(name string, a args) spacetools.Call {
	if _, said := a["space"]; !said && name == spacetools.RunCommand {
		if a = maps.Clone(a); a == nil {
			a = args{}
		}
		a["space"] = "Test"
	}
	raw, err := json.Marshal(a)
	if err != nil {
		b.t.Error(err)
	}
	return spacetools.Call{Agent: b.agent.ID, Member: b.agent.Member, ID: uuid.NewString(), Name: name, Args: raw}
}

// make makes a call, as a wake does.
func (b *bench) make(c spacetools.Call) spacetools.Result {
	b.t.Helper()
	res, err := b.tools.Do(b.t.Context(), c)
	if err == nil {
		err = pgx.BeginFunc(b.t.Context(), b.Pool, func(tx pgx.Tx) error {
			res, err = b.tools.Settle(b.t.Context(), tx, res)
			return err
		})
	}
	if err != nil {
		b.t.Errorf("%s: %v", c.Name, err)
	}
	b.Bell.Ring()
	return res
}

func (b *bench) run(command string, more args) spacetools.Result {
	b.t.Helper()
	a := args{"command": command}
	for k, v := range more {
		a[k] = v
	}
	return b.make(b.call(spacetools.RunCommand, a))
}

func (b *bench) process(tool, id string, more args) spacetools.Result {
	b.t.Helper()
	a := args{"process": id}
	for k, v := range more {
		a[k] = v
	}
	return b.make(b.call(tool, a))
}

func (b *bench) until(what string, true func() bool) {
	b.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !true(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			b.t.Fatalf("never: %s", what)
		}
	}
}

func (b *bench) count(query string, with ...any) int {
	b.t.Helper()
	var n int
	if err := b.Pool.QueryRow(b.t.Context(), query, with...).Scan(&n); err != nil {
		b.t.Fatal(err)
	}
	return n
}

// told is what the agent was told of a command that was in the background.
func (b *bench) told(id string) []events.Command {
	b.t.Helper()
	rows, err := b.Pool.Query(b.t.Context(), "SELECT payload FROM events WHERE kind = 'command' AND payload->>'id' = $1", id)
	if err != nil {
		b.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[events.Command])
	if err != nil {
		b.t.Fatal(err)
	}
	return out
}

func (b *bench) hears(id string) events.Command {
	b.t.Helper()
	b.until("told how "+id+" ended", func() bool { return len(b.told(id)) > 0 })
	return b.told(id)[0]
}

func TestCommands(t *testing.T) {
	b := newBench(t)
	if got := b.run("true", nil); got.Say != "space_none" || !got.Refused {
		t.Errorf("without a Space: %+v", got)
	}
	b.Connect()

	got := b.run("echo hello; pwd", nil)
	if c := got.Command; got.Say != "command_state" || got.Refused || c.State != "exited" || c.ExitCode != 0 || c.Output != "hello\n"+b.Machine.Home || c.Cut {
		t.Errorf("a short one: %+v", got)
	}
	if got := b.process(spacetools.ReadOutput, got.Command.ID, nil); got.Command.Output != "hello\n"+b.Machine.Home || got.Command.State != "exited" {
		t.Errorf("its output, once more: %+v", got)
	}
	if got := b.run("pwd; cat; exit 3", args{"directory": "/tmp", "input": "from me"}); got.Refused || got.Command.ExitCode != 3 || got.Command.Output != "/tmp\nfrom me" {
		t.Errorf("somewhere else, with input: %+v", got)
	}
	if got := b.run("true", args{"directory": "nowhere"}); !got.Refused {
		t.Errorf("in no directory: %+v", got)
	}
	if got := b.run("sleep 60", args{"timeout_seconds": 1}); got.Command.State != string(space.ProcessTimedOut) {
		t.Errorf("beyond its time: %+v", got)
	}
	long := b.run("seq 1 20000; echo 尾", nil)
	if c := long.Command; !c.Cut || !strings.HasPrefix(c.Output, "1\n2\n") || !strings.HasSuffix(long.End, "20000\n尾") || c.Size < 100_000 || c.Path == "" ||
		utf8.RuneCountInString(c.Output+long.End) > 10_000 {
		t.Errorf("a long output: %+v", long)
	}
	bar := `printf '1%%\r50%%\r100%%\r\nbuilt\r\n9%%\r'`
	if got := b.run(bar, nil); got.Command.Output != "100%\r\nbuilt\r\n9%" || got.Command.Cut {
		t.Errorf("lines that were written over: %+v", got)
	}
	for say, a := range map[string]args{
		"command_empty":  {"command": " "},
		"input_too_long": {"command": "cat", "input": strings.Repeat("x", 1<<20+1)},
		"negative":       {"command": "true", "wait_seconds": -1},
	} {
		if got := b.make(b.call(spacetools.RunCommand, a)); got.Say != say || !got.Refused {
			t.Errorf("want %s: %+v", say, got)
		}
	}

	// One that asks and waits for an answer.
	b.watch()
	asks := b.run("read a; echo got $a; cat", args{"keep_input": true, "wait_seconds": 0})
	id := asks.Command.ID
	if asks.Say != "command_background" || asks.Refused || len(id) != 8 {
		t.Fatalf("in the background: %+v", asks)
	}
	if all, unreachable, err := b.tools.Processes(t.Context(), b.agent.ID); err != nil || len(all) < 2 || all[0].ID != id || all[0].State != "running" || all[0].Space != "Test" || all[1].State == "running" || len(unreachable) != 0 {
		t.Errorf("listed: %+v %+v %v", all, unreachable, err)
	}
	if got := b.process(spacetools.WriteInput, id, nil); got.Say != "input_empty" {
		t.Errorf("nothing written: %+v", got)
	}
	if got := b.process(spacetools.WriteInput, strings.ToUpper(id), args{"text": "this\n"}); got.Say != "input_written" {
		t.Errorf("written: %+v", got)
	}
	if got := b.process(spacetools.WriteInput, id, args{"text": "that", "end_input": true}); got.Say != "input_ended" {
		t.Errorf("written to the end: %+v", got)
	}
	if c := b.hears(id); c.State != "exited" || c.Output != "got this\nthat" || c.Space != "Test" || c.Command != "read a; echo got $a; cat" || c.Room != "" {
		t.Errorf("told %+v", c)
	}
	if got := b.process(spacetools.StopProcess, id, nil); got.Say != "process_told" || got.Refused {
		t.Errorf("stopped too late: %+v", got)
	}

	// What another agent runs there is not there for this one.
	ada := b.agent
	b.agent = b.somebody("Bea")
	if err := b.ChangeGrant(t.Context(), b.ID, ada.ID, space.Authorized, ""); err != nil {
		t.Fatal(err)
	}
	b.Give(b.ID, b.agent.ID, space.Authorized)
	for _, tool := range []string{spacetools.ReadOutput, spacetools.WriteInput, spacetools.StopProcess} {
		if got := b.process(tool, id, args{"text": "x"}); got.Say != "process_unknown" || got.Command.ID != id {
			t.Errorf("%s by another: %+v", tool, got)
		}
	}
	if all, unreachable, err := b.tools.Processes(t.Context(), b.agent.ID); err != nil || len(all)+len(unreachable) != 0 {
		t.Errorf("another sees %+v %+v %v", all, unreachable, err)
	}
}

func TestWhichSpace(t *testing.T) {
	b := newBench(t)
	b.Attach()
	b.Give(b.ID, b.Agent, space.Authorized)
	other, _ := b.AttachAnother("Attic")
	b.Give(other.ID, b.Agent, space.Exclusive)
	whoami := func(name string) spacetools.Result { return b.run("whoami", args{"space": name}) }
	if got := whoami(" aTTic "); got.Command.Output != other.User || got.Space != "Attic" {
		t.Errorf("by name: %+v", got)
	}
	if got := whoami("Cellar"); got.Say != "space_unknown" || got.Space != "Cellar" || len(got.Names) != 2 {
		t.Errorf("one there is not: %+v", got)
	}
	places, err := b.tools.Places(t.Context(), b.Agent)
	if err != nil || len(places) != 2 {
		t.Fatalf("places %+v %v", places, err)
	}
	if got := whoami(""); got.Say != "space_which" || len(got.Names) != 2 {
		t.Errorf("without a name: %+v, places %+v", got, places)
	}
	if err := b.ChangeGrant(t.Context(), other.ID, b.Agent, space.Authorized, "Be quick."); err != nil {
		t.Fatal(err)
	}
	if places, err = b.tools.Places(t.Context(), b.Agent); err != nil || places[0].Default || places[1].Default || places[0].Own || places[0].Note+places[1].Note != "Be quick." {
		t.Errorf("places %+v %v", places, err)
	}
	if err := b.SetEnabled(t.Context(), other.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := whoami("Attic"); got.Say != "space_away" || got.State != space.StateDisabled {
		t.Errorf("switched off: %+v", got)
	}
	// What runs there is not known, which is not the same as nothing.
	if all, unreachable, err := b.tools.Processes(t.Context(), b.Agent); err != nil || len(all) != 0 || len(unreachable) != 1 || unreachable[0].Space != "Attic" || unreachable[0].State != space.StateDisabled {
		t.Errorf("listed: %+v %+v %v", all, unreachable, err)
	}
}

func TestFiles(t *testing.T) {
	b := newBench(t)
	b.Connect()
	read := func(path string, more args) spacetools.Result {
		a := args{"path": "Test:" + path}
		for k, v := range more {
			a[k] = v
		}
		return b.make(b.call(spacetools.ReadFile, a))
	}
	edit := func(path, old, text string) spacetools.Result {
		return b.make(b.call(spacetools.EditFile, args{"path": "Test:" + path, "old_text": old, "new_text": text}))
	}
	want := func(say string, got spacetools.Result) {
		t.Helper()
		if got.Say != say || got.Refused == (say == "file_page" || say == "file_empty" || say == "edit_created" || say == "edit_saved") {
			t.Errorf("want %s: %+v", say, got)
		}
	}
	made := edit("new/a.txt", "", "one\ntwo\nthree\ntwo\n")
	want("edit_created", made)
	if made.File.Lines != 4 || made.File.Path != "Test:"+b.Machine.Home+"/new/a.txt" {
		t.Errorf("made %+v", made.File)
	}
	want("edit_exists", edit("new/a.txt", "", "other"))
	want("edit_not_found", edit("new/a.txt", "four", "4"))
	if got := edit("new/a.txt", "two", "2"); got.Say != "edit_ambiguous" || got.File.Times != 2 {
		t.Errorf("twice: %+v", got)
	}
	want("edit_same", edit("new/a.txt", "two", "two"))
	want("file_no_path", edit(" ", "", "x"))
	want("file_missing", edit("new/b.txt", "x", "y"))
	if got := edit("new/a.txt", "two\nthree", "2\n3\n3½"); got.Say != "edit_saved" || got.File.First != 2 || got.File.Last != 4 {
		t.Errorf("changed: %+v", got)
	}
	if got := read("new/a.txt", nil); got.Say != "file_page" || got.File.Text != "1\tone\n2\t2\n3\t3\n4\t3½\n5\ttwo" || got.File.Next != 0 {
		t.Errorf("read: %+v", got)
	}
	if got := read("new/a.txt", args{"start_line": 2, "lines": 2}); got.File.Text != "2\t2\n3\t3" || got.File.Next != 4 || got.File.Last != 3 {
		t.Errorf("a part: %+v", got)
	}
	if got := read("new/a.txt", args{"start_line": 9}); got.Say != "file_no_line" || got.File.Lines != 5 {
		t.Errorf("behind the end: %+v", got)
	}
	want("bad_arguments", read("new/a.txt", args{"start_line": "two"}))
	want("file_missing", read("nothing", nil))
	b.Machine.Root("cd " + b.Machine.Home + " && : > empty && printf '\\211PNG\\r\\n\\032\\n\\0\\0' > picture && seq 1 5000 > long && head -c 9000 /dev/zero | tr '\\0' 尾 > wide && head -c 5000000 /dev/zero | tr '\\0' x > large && mkdir dir")
	want("file_empty", read("empty", nil))
	for say, got := range map[string]spacetools.Result{"file_picture_shut": read("picture", nil), "file_binary": edit("picture", "PNG", "GIF")} {
		if got.Say != say || got.File.Kind != "image/png" {
			t.Errorf("a broken picture: %+v", got)
		}
	}
	got := read("long", nil)
	if n := utf8.RuneCountInString(got.File.Text); n > 20_000 || n < 19_800 || got.File.Next != got.File.Last+1 {
		t.Errorf("a long file: %d characters, %d to %d, next %d", n, got.File.First, got.File.Last, got.File.Next)
	}
	if got := read("long", args{"start_line": got.File.Next, "lines": 1}); got.File.Text != fmt.Sprintf("%d\t%d", got.File.First, got.File.First) {
		t.Errorf("read on: %+v", got)
	}
	if got := read("large", nil); !got.File.Cut || !strings.HasSuffix(got.File.Text, "x…") || got.File.Next != 0 {
		t.Errorf("a long line: %d characters, %+v", len(got.File.Text), got.File.Next)
	}
	want("edit_too_large", edit("large", "x", "y"))
	b.Machine.Root("chown " + b.Machine.User + " " + b.Machine.Home + "/dir")
	want("edit_created", edit("dir/a.txt", "", "one"))
	b.Machine.Root("mkdir " + b.Machine.Home + "/dir/b")
	if got := read("dir", nil); got.Say != "file_directory" || got.File.Path != "Test:"+b.Machine.Home+"/dir" || len(got.Listed) != 2 || got.Listed[0].Name != "a.txt" || got.Listed[0].Size != 3 || !got.Listed[1].Dir {
		t.Errorf("a directory: %+v", got)
	}
	if got := b.Machine.Root("stat -c %U " + b.Machine.Home + "/new/a.txt"); got != b.Machine.User {
		t.Errorf("it belongs to %s", got)
	}
}

// However a stop and the end of the command itself meet, the agent is told
// once.
func TestAStopRacesWithTheEnd(t *testing.T) {
	b := newBench(t)
	b.Connect()
	b.watch()
	for n := range 12 {
		began := b.run(fmt.Sprintf("sleep 0.%02d", n*3), args{"wait_seconds": 0})
		if began.Say != "command_background" {
			continue // it was over at once, and that has been told
		}
		id := began.Command.ID
		got := b.process(spacetools.StopProcess, id, nil)
		if left := b.count("SELECT count(*) FROM background_commands WHERE process_id = $1", id); left != 0 {
			t.Errorf("after the stop it is still in the background")
		}
		switch told := b.told(id); {
		case got.Say == "command_state" && len(told) == 0 && !got.Refused:
		case got.Say == "process_told" && len(told) == 1:
		default:
			t.Errorf("%d: the call says %+v, and told was %+v", n, got, told)
		}
	}
	b.until("nothing is waited for", func() bool { return b.count("SELECT count(*) FROM background_commands") == 0 })
	if n := b.count("SELECT count(*) - count(DISTINCT payload->>'id') FROM events WHERE kind = 'command'"); n != 0 {
		t.Errorf("%d were told twice", n)
	}
}

// waits makes a call that waits for its command, and returns once that runs.
func (b *bench) waits(command string) <-chan spacetools.Result {
	b.t.Helper()
	out, mark := make(chan spacetools.Result, 1), uuid.NewString()
	c := b.call(spacetools.RunCommand, args{"command": "touch " + mark + "; " + command, "wait_seconds": 100})
	go func() { out <- b.make(c) }()
	b.until("it runs", func() bool {
		return b.Machine.Root("test -e "+b.Machine.Home+"/"+mark+" && echo yes || echo no") == "yes"
	})
	return out
}

func TestASpaceThatIsSwitchedOff(t *testing.T) {
	b := newBench(t)
	b.Connect()
	b.watch()
	waiting := b.waits("until [ -e go ]; do sleep 0.05; done; echo went")
	if err := b.SetEnabled(t.Context(), b.ID, false); err != nil {
		t.Fatal(err)
	}
	got := <-waiting
	// The command may run before the answer to its start has arrived. Then it is not
	// certain, and looked after all the same.
	if certain := got.Say == "command_background" && !got.Refused; !certain && got.Say != "command_uncertain" || got.State != space.StateDisabled {
		t.Fatalf("switched off while a call waits: %+v", got)
	}
	b.Machine.Root("touch " + b.Machine.Home + "/go")
	if n := b.count("SELECT count(*) FROM background_commands"); n != 1 {
		t.Errorf("%d in the background", n)
	}
	if err := b.SetEnabled(t.Context(), b.ID, true); err != nil {
		t.Fatal(err)
	}
	if c := b.hears(got.Command.ID); c.State != "exited" || c.Output != "went" {
		t.Errorf("told %+v", c)
	}
}

func TestASpaceThatIsTakenBack(t *testing.T) {
	b := newBench(t)
	b.Connect()
	b.watch()
	behind := b.run("sleep 600", args{"wait_seconds": 0}).Command.ID
	waiting := b.waits("sleep 600")
	if err := b.Revoke(t.Context(), b.ID, b.Agent); err != nil {
		t.Fatal(err)
	}
	if got := <-waiting; got.Say != "space_gone" || !got.Refused || got.Space != "Test" {
		t.Errorf("while a call waits: %+v", got)
	}
	if c := b.hears(behind); c.State != events.CommandGone || c.Space != "Test" || c.Command != "sleep 600" {
		t.Errorf("told %+v", c)
	}
	// It is no reason to wake.
	if n := b.count("SELECT count(*) FROM deliveries d JOIN events e ON e.id = d.event_id WHERE e.kind = 'command' AND NOT d.wakes"); n != 1 {
		t.Errorf("%d deliveries that wake nobody", n)
	}
	if got := b.run("true", nil); got.Say != "space_none" {
		t.Errorf("afterwards: %+v", got)
	}
	if got := b.process(spacetools.ReadOutput, behind, nil); got.Say != "process_unknown" {
		t.Errorf("its output: %+v", got)
	}

	// The same for one that is deleted.
	b.Give(b.ID, b.Agent, space.Authorized)
	behind = b.run("sleep 600", args{"wait_seconds": 0}).Command.ID
	if _, err := b.Delete(t.Context(), b.ID); err != nil {
		t.Fatal(err)
	}
	if c := b.hears(behind); c.State != events.CommandGone {
		t.Errorf("told %+v", c)
	}
}

// What is said of a call whose core was killed is what the machine and the
// database know.
func TestACallWithoutAResult(t *testing.T) {
	b := newBench(t)
	b.Connect()
	broken := func(c spacetools.Call) (got spacetools.Result) {
		t.Helper()
		err := pgx.BeginFunc(t.Context(), b.Pool, func(tx pgx.Tx) (err error) {
			got, err = b.tools.Interrupted(t.Context(), tx, c)
			return err
		})
		if err != nil || !got.Refused {
			t.Errorf("%+v %v", got, err)
		}
		return got
	}
	never := b.call(spacetools.RunCommand, args{"command": "true"})
	if got := broken(never); got.Say != "command_no_trace" {
		t.Errorf("never begun: %+v", got)
	}
	began := b.call(spacetools.RunCommand, args{"command": "echo done"})
	if _, err := b.tools.Do(t.Context(), began); err != nil { // and its result is lost
		t.Fatal(err)
	}
	got := broken(began)
	if got.Say != "command_uncertain" {
		t.Errorf("begun: %+v", got)
	}
	b.watch()
	if c := b.hears(got.Command.ID); c.State != "exited" || c.Output != "done" {
		t.Errorf("told %+v", c)
	}
	for say, c := range map[string]spacetools.Call{
		"edit_uncertain":    b.call(spacetools.EditFile, args{"path": "Test:a"}),
		"process_uncertain": b.call(spacetools.StopProcess, args{}),
		"interrupted":       b.call(spacetools.ReadFile, args{"path": "Test:a"}),
	} {
		if got := broken(c); got.Say != say {
			t.Errorf("want %s: %+v", say, got)
		}
	}
	// The machine forgot, or never knew.
	if _, err := b.Pool.Exec(t.Context(), `INSERT INTO space_commands (space_id, process_id, agent_id, started_at) VALUES ($1, 'lost2345', $2, now())`, b.ID, b.Agent); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Pool.Exec(t.Context(), `INSERT INTO background_commands (process_id, space_id, space_name, command, member_id, started_at) VALUES ('lost2345', $1, 'Test', 'make', $2, now())`, b.ID, b.agent.Member); err != nil {
		t.Fatal(err)
	}
	b.Bell.Ring()
	if c := b.hears("lost2345"); c.State != events.CommandUnknown || c.Command != "make" {
		t.Errorf("told %+v", c)
	}
}
