package driver_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/codingagent/driver"
)

// fakes builds the program that speaks as all of them do, once.
var fakes = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "fake")
	if err != nil {
		return "", err
	}
	out, err := exec.CommandContext(context.Background(), "go", "build", "-o", filepath.Join(dir, "codex"), "./fake").CombinedOutput() //nolint:gosec // a path of its own
	if err != nil {
		return "", errors.New(string(out))
	}
	for _, name := range []string{"claude", "agy", "pi"} {
		err = errors.Join(err, os.Link(filepath.Join(dir, "codex"), filepath.Join(dir, name)))
	}
	return dir, err
})

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "room-server" {
		roomServer()
		return
	}
	code := m.Run()
	if dir, err := fakes(); err == nil {
		_ = os.RemoveAll(dir)
	}
	os.Exit(code)
}

// each runs a test with each driver and its program.
func each(t *testing.T, f func(t *testing.T, h *host)) {
	t.Helper()
	bin, err := fakes()
	if err != nil {
		t.Fatal(err)
	}
	for name, d := range map[string]driver.Driver{"codex": driver.Codex(), "claude": driver.Claude(), "antigravity": driver.Antigravity(), "pi": driver.Pi()} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := &host{t: t, name: name, d: d, home: t.TempDir()}
			h.env = []string{"HOME=" + h.home, "PATH=" + bin + ":" + os.Getenv("PATH")}
			h.open = driver.Open{Directory: t.TempDir(), Phrases: phrases, Instructions: "It's \"quoted\"\nand has $lines."}
			f(t, h)
		})
	}
}

// steps are the last a turn told of each step, in order.
func steps(what []driver.Happening) []driver.Step {
	var out []driver.Step
	for _, one := range what {
		if d, ok := one.(driver.Did); ok {
			i := slices.IndexFunc(out, func(s driver.Step) bool { return s.Key == d.Step.Key })
			if i < 0 {
				out = append(out, d.Step)
			} else {
				out[i] = d.Step
			}
		}
	}
	return out
}

func TestTurn(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, h *host) {
		h.start(h.open)
		file := filepath.Join(h.open.Directory, "a.txt")
		e, what := h.turn(strings.Join([]string{
			"say First.", "think Hm.", "run echo \"it's\"; exit 3", "edit a.txt one", "edit a.txt two", "read " + file,
			"web https://example.com", "tool look here", "plan a; b; c", "subagent run echo sub; say Report.", "compact", "say Done.",
		}, "\n"), driver.Settings{Free: true})
		if e.State != driver.Done || e.Say != "Done." || e.Problem != nil {
			t.Fatalf("ended with %+v", e)
		}
		all := steps(what)
		var kinds []string
		for _, s := range all {
			if s.State == driver.Running {
				t.Errorf("still running: %+v", s)
			}
			kinds = append(kinds, string(s.Kind))
		}
		want := "words thought command edit edit look web tool plan agent command compact"
		switch h.name {
		case "antigravity": // which says no more of a subagent, and nothing of the other
			want = strings.TrimSuffix(want, " command compact")
		case "pi": // which has less
			want = "words thought command edit edit look tool compact"
		}
		if got := strings.Join(kinds, " "); got != want {
			t.Fatalf("steps %s, want %s", got, want)
		}
		ran := all[2]
		if ran.Command != `echo "it's"; exit 3` || ran.ExitCode == nil || *ran.ExitCode != 3 || strings.TrimSpace(ran.Output) != "it's" || ran.State != driver.Failed {
			t.Errorf("command %+v", ran)
		}
		if f := all[3].Files; len(f) != 1 || f[0] != (driver.File{Path: file, Kind: "create", Diff: "@@ -0,0 +1,1 @@\n+one\n", Added: 1}) {
			t.Errorf("created %+v", f)
		}
		if f := all[4].Files; len(f) != 1 || f[0] != (driver.File{Path: file, Kind: "change", Diff: "@@ -1,1 +1,1 @@\n-one\n+two\n", Added: 1, Removed: 1}) {
			t.Errorf("changed %+v", f)
		}
		if tool := all[slices.Index(kinds, "tool")]; tool.Name != "fake.look" || tool.Output != "look had here" {
			t.Errorf("tool %+v", tool)
		}
		planned := []driver.Item{{Text: "a", State: "done"}, {Text: "b", State: "doing"}, {Text: "c", State: "open"}}
		switch {
		case h.name == "pi":
		case !slices.Equal(all[8].Items, planned):
			t.Errorf("plan %+v", all[8].Items)
		case h.name == "antigravity":
			if all[9].State != driver.Unanswered || all[9].Name != "subagent" || all[9].Text != "run echo sub\nsay Report." {
				t.Errorf("subagent %+v", all[9])
			}
		case all[9].Output != "Report." || all[10].Parent != all[9].Key:
			t.Errorf("subagent %+v with %+v", all[9], all[10])
		}
		if h.s.Busy() || h.s.Unanswered() {
			t.Error("it goes on")
		}
		if e, _ := h.turn("instructions", driver.Settings{}); e.Say != h.open.Instructions {
			t.Errorf("instructions %q", e.Say)
		}
		// Not a command of the program's.
		if e, _ := h.turn("/clear", driver.Settings{}); e.Say != "heard: /clear" {
			t.Errorf("a slash became %q", e.Say)
		}
	})
}

// roomServer is this program as an MCP server with the tools of a room, which
// repeats what it is given.
func roomServer() {
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Version   string          `json:"protocolVersion"`
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			} `json:"params"`
		}
		_ = json.Unmarshal(in.Bytes(), &m)
		result := map[string]any{}
		switch m.Method {
		case "initialize":
			result["protocolVersion"], result["capabilities"] = m.Params.Version, map[string]any{"tools": map[string]any{}}
			result["serverInfo"] = map[string]any{"name": "letterati", "version": "1"}
		case "tools/list":
			var tools []any
			for _, name := range []string{"room_say", "room_history"} {
				tools = append(tools, map[string]any{
					"name": name, "inputSchema": map[string]any{"type": "object"}, "_meta": map[string]any{"antigravity/alwaysLoad": true},
				})
			}
			result["tools"] = tools
		case "tools/call":
			if m.Params.Name == "room_history" {
				continue // it takes for ever
			}
			result["content"] = []any{map[string]any{"type": "text", "text": os.Args[2] + " " + string(m.Params.Arguments)}}
			result["isError"] = strings.Contains(string(m.Params.Arguments), "nobody")
		}
		if m.ID != nil {
			b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result})
			fmt.Println(string(b))
		}
	}
}

// The tools of the room are there from the start and need no approval, in a
// conversation that is gone on with too.
func TestRoomTools(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, h *host) {
		h.start(h.open)
		if e, _ := h.turn("tools", driver.Settings{}); e.Say != "no tools" {
			t.Errorf("without a server: %q", e.Say)
		}
		h.open.Tools = &driver.Tools{Name: "letterati", Command: []string{os.Args[0], "room-server", "it's"}, Has: []string{"room_say", "room_history"}}
		for range 2 {
			h.again()
			e, what := h.turn("call room_say {\"text\":\"Hi.\"}\ncall room_say {\"to\":\"nobody\"}\ntools", driver.Settings{})
			if e.Say != "room_say, room_history" {
				t.Errorf("with a server: %q", e.Say)
			}
			if has(any1[driver.Asked])(what) {
				t.Error("it asks")
			}
			all := steps(what)
			if len(all) != 2 || all[0].Name != "room_say" || all[0].Kind != driver.Tool || all[0].State != driver.Done || all[0].Output != `it's {"text":"Hi."}` ||
				string(all[0].Input) != `{"text":"Hi."}` || all[1].State != driver.Failed {
				t.Errorf("steps %+v", all)
			}
		}
		from := len(h.what)
		h.say("call room_history {}\nsay No.", driver.Settings{})
		h.until("the call", from, did(func(s driver.Step) bool { return s.Name == "room_history" }))
		h.do(h.s.Stop())
		if e, _ := h.end(from); e.State != driver.Stopped || h.s.Busy() {
			t.Errorf("ended with %+v", e)
		}
	})
}

func TestApprovals(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, h *host) {
		h.start(h.open)
		var answer driver.Result
		// The core writes an answer again when it cannot know whether it
		// arrived. The programs have to make nothing of the second, whether
		// the turn goes on or has ended.
		twice := func() { _, _ = h.in.Write(answer.Write) }
		asked := func(from int, then driver.Decision) driver.Request {
			t.Helper()
			h.until("a request", from, has(any1[driver.Asked]))
			for _, one := range h.what[from:] {
				if a, ok := one.(driver.Asked); ok {
					answer = h.s.Answer(a.Request.ID, then)
					h.do(answer)
					h.do(h.s.Answer(a.Request.ID, then)) // twice is once
					twice()
					return a.Request
				}
			}
			panic("unreachable")
		}

		from := len(h.what)
		h.say("ask echo a > a\nsay on", driver.Settings{})
		r := asked(from, driver.Decision{How: driver.Approve})
		if r.Kind != driver.Command || r.Command != "echo a > a" || r.Scope == "" || r.Step == "" {
			t.Errorf("request %+v", r)
		}
		if e, _ := h.end(from); e.Say != "on" {
			t.Errorf("ended with %+v", e)
		}
		twice()

		from = len(h.what)
		h.say("ask echo b > b", driver.Settings{})
		asked(from, driver.Decision{How: driver.Deny, Reason: "not b"})
		e, what := h.end(from)
		if e.State != driver.Done || !strings.Contains(e.Say, "DENIED BECAUSE not b") || steps(what)[0].State != driver.Stopped {
			t.Errorf("a refusal ended with %+v after\n%s", e, shown(what))
		}
		twice()

		for _, what := range []string{"ask echo c > c", "asktool look c"} {
			from = len(h.what)
			h.say(what, driver.Settings{})
			asked(from, driver.Decision{How: driver.ApproveRoom})
			h.end(from)
			if !has(any1[driver.Granted])(h.what[from:]) {
				t.Fatal("nothing granted")
			}
		}
		from = len(h.what)
		h.say("askedit d.txt d", driver.Settings{})
		if r := asked(from, driver.Decision{How: driver.Approve}); r.Kind != driver.Edit || len(r.Files) != 1 || !strings.Contains(r.Files[0].Diff, "+d\n") {
			t.Errorf("request %+v", r)
		}
		h.end(from)

		// What was granted holds, now and for the next process.
		for range 2 {
			if _, what := h.turn("ask echo c > c\nasktool look c\nsay on", driver.Settings{}); has(any1[driver.Asked])(what) {
				t.Error("it asked again")
			}
			h.again()
		}

		// One that nobody answers is withdrawn with the end of the turn.
		from = len(h.what)
		h.say("ask echo e > e", driver.Settings{})
		h.until("a request", from, has(any1[driver.Asked]))
		if !h.s.Busy() {
			t.Error("it waits, and is not busy")
		}
		h.do(h.s.Stop())
		h.do(h.s.Stop())
		if e, what := h.end(from); e.State != driver.Stopped || !has(any1[driver.Withdrawn])(what) {
			t.Errorf("stopped %s", shown(what))
		}
		if _, err := os.Stat(filepath.Join(h.open.Directory, "b")); err == nil {
			t.Error("it did what was refused")
		}
	})
}

func TestStop(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, h *host) {
		h.start(h.open)
		from := len(h.what)
		left := filepath.Join(h.open.Directory, "left")
		h.say("background sleep 2; echo x > "+left+"\nbackground subagent run sleep 61\nsay Now.\nrun sleep 62", driver.Settings{Free: true})
		// What it does below, and what it leaves, is not everybody's to tell or
		// to spare, and Pi does neither.
		all := h.name != "antigravity" && h.name != "pi"
		h.until("all to run", from, func(what []driver.Happening) bool {
			return (!all || did(func(s driver.Step) bool { return s.Command == "sleep 61" })(what)) && did(func(s driver.Step) bool { return s.Command == "sleep 62" })(what)
		})
		// Said while it runs, and not heard before it was stopped.
		late := h.say("say late", driver.Settings{Free: true})
		h.do(h.s.Stop())
		e, what := h.end(from)
		if e.State != driver.Stopped || e.Say != "" {
			t.Errorf("ended with %+v", e)
		}
		if !did(func(s driver.Step) bool { return s.Kind == driver.Words && s.Text == "Now." })(what) {
			t.Error("what it said is gone")
		}
		what = h.until("the late one", from, has(func(taken driver.Taken) bool { return taken.Input == late }))
		if h.name == "pi" {
			h.until("rest", from, func([]driver.Happening) bool { return !h.s.Busy() })
			return
		}
		h.until("the end of the subagent", from, did(func(s driver.Step) bool { return s.Kind == driver.Agent && s.State == driver.Stopped }))
		if strings.Contains(shown(what), "HEARD") {
			t.Error("taken for one it knew")
		}
		for _, c := range []string{"sleep 61", "sleep 62"} {
			if !all && c == "sleep 61" {
				continue
			}
			h.until(c+" to end", from, did(func(s driver.Step) bool { return s.Command == c && s.State == driver.Stopped }))
		}
		h.until("the end of what was left", from, func(what []driver.Happening) bool { return !h.s.Busy() })
		if _, err := os.Stat(left); (err == nil) != all {
			t.Errorf("of the command in the background there is %v", err)
		}
	})
}

// One of the things that go on is ended, once and alone, whether a turn runs or not.
func TestEndOne(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, h *host) {
		h.start(h.open)
		h.turn("background sleep 71\nbackground sleep 72\nsay Off they go.", driver.Settings{Free: true})
		if h.name == "pi" {
			if got := h.s.Tasks(); len(got) != 0 {
				t.Errorf("there goes on %+v", got)
			}
			return
		}
		is := func(command string) func(driver.Step) bool {
			return func(s driver.Step) bool { return s.Command == command && s.State != driver.Running }
		}
		tasks := h.s.Tasks()
		if len(tasks) != 2 || !tasks[0].CanEnd || !tasks[1].CanEnd {
			t.Fatalf("there goes on %+v", tasks)
		}
		var key string
		for _, one := range h.what {
			if d, ok := one.(driver.Did); ok && is("sleep 71")(d.Step) {
				key = d.Step.Key
			}
		}
		from := len(h.what)
		h.do(h.s.End(key))
		h.do(h.s.End(key))
		what := h.until("the end of one", from, did(is("sleep 71")))
		if len(what) != 1 || what[0].(driver.Did).Step.State != driver.Stopped {
			t.Errorf("there was\n%s", shown(what))
		}
		if left := h.s.Tasks(); len(left) != 1 || left[0].Key == key {
			t.Errorf("then there goes on %+v", left)
		}
		if got := h.s.Untold(); len(got) != 1 || got[0] != "`sleep 71`" {
			t.Errorf("it is to be told of %q", got)
		}
		from = len(h.what)
		h.say("background subagent ask sleep 73\nrun sleep 1\nsay Done.", driver.Settings{})
		h.until("a request", from, has(any1[driver.Asked]))
		var agent driver.Task
		for _, one := range h.s.Tasks() {
			if did(func(s driver.Step) bool { return s.Kind == driver.Agent && s.Key == one.Key })(h.what[from:]) {
				agent = one
			}
		}
		if !agent.CanEnd {
			t.Fatalf("there goes on %+v", h.s.Tasks())
		}
		h.do(h.s.End(agent.Key))
		e, what := h.end(from)
		want := "heard: STOPPED subagent"
		if h.name == "claude" {
			want = "Done." // it tells its model by itself
		}
		if e.State != driver.Done || e.Say != want || !did(func(s driver.Step) bool { return s.Key == agent.Key && s.State == driver.Stopped })(what) || !has(any1[driver.Withdrawn])(what) {
			t.Errorf("ended with %+v after\n%s", e, shown(what))
		}
		if left := h.s.Tasks(); len(left) != 1 {
			t.Errorf("in the end there goes on %+v", left)
		}
	})
}

func TestTold(t *testing.T) {
	bin, err := fakes()
	if err != nil {
		t.Fatal(err)
	}
	h := &host{t: t, d: driver.Codex(), env: []string{"HOME=" + t.TempDir(), "PATH=" + bin + ":" + os.Getenv("PATH")}}
	h.start(driver.Open{Directory: t.TempDir(), Phrases: phrases})
	from := len(h.what)
	h.say("run sleep 60", driver.Settings{Free: true})
	h.until("it runs", from, did(func(s driver.Step) bool { return s.Command != "" }))
	h.do(h.s.Stop())
	h.end(from)
	if e, _ := h.turn("Go on.", driver.Settings{}); e.Say != "heard: STOPPED `sleep 60` Go on." {
		t.Errorf("it heard %q", e.Say)
	}
	if e, _ := h.turn("Go on.", driver.Settings{}); e.Say != "heard: Go on." {
		t.Errorf("it heard %q", e.Say)
	}
}

func TestSettings(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, h *host) {
		h.stands(map[string]any{"model": "fake-small", "effort": "high"})
		h.start(h.open)
		check := func(st driver.Settings, want string) {
			t.Helper()
			st.Model = h.model(st.Model)
			if h.name == "antigravity" { // it asks, and the driver says yes
				want = strings.Replace(want, ", free", ", asks", 1)
			}
			if e, _ := h.turn("settings", st); e.Say != want {
				t.Errorf("with %+v it has %q, want %q", st, e.Say, want)
			}
		}
		check(driver.Settings{}, "model fake-small, effort high, asks")
		check(driver.Settings{Model: "fake-large", Effort: "low", Free: true}, "model fake-large, effort low, free")
		check(driver.Settings{Model: "fake-large"}, "model fake-large, effort high, asks")
		check(driver.Settings{Free: true}, "model fake-small, effort high, free")
		h.again()
		check(driver.Settings{}, "model fake-small, effort high, asks")
		h.do(h.s.Settle(driver.Settings{Model: h.model("fake-large")}))
		check(driver.Settings{Model: "fake-large"}, "model fake-large, effort high, asks")
	})
}

func TestMeanwhile(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, h *host) {
		h.start(h.open)
		from := len(h.what)
		// Two at once, before it has even begun, and one more later.
		h.say("run true\nsay one", driver.Settings{})
		h.say("sleep 0.5\nsay two", driver.Settings{})
		h.until("a command", from, did(func(s driver.Step) bool { return s.Kind == driver.Command }))
		h.say("say three", driver.Settings{})
		h.until("all of it", from, func(what []driver.Happening) bool {
			n := 0
			for _, one := range what {
				if _, ok := one.(driver.Taken); ok {
					n++
				}
			}
			return n == 3 && !h.s.Busy()
		})
		// Each began a turn, or went into one, and all was said.
		got := shown(h.what[from:])
		for _, want := range []string{"one", "two", "three"} {
			if !strings.Contains(got, `"`+want+`"`) {
				t.Errorf("%s is missing in\n%s", want, got)
			}
		}
	})
}

// Making the conversation shorter is no turn. It waits for the one that runs, and what is
// said meanwhile waits for it; it is told of once, whatever becomes of it.
func TestCompact(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, h *host) {
		h.start(h.open)
		compacted := func(from int) driver.Compacted {
			t.Helper()
			var over []driver.Compacted
			for _, one := range h.until("the end of it", from, func(what []driver.Happening) bool { return has(any1[driver.Compacted])(what) && !h.s.Busy() }) {
				if c, ok := one.(driver.Compacted); ok {
					over = append(over, c)
				}
			}
			if len(over) != 1 {
				t.Errorf("it ended %d times", len(over))
			}
			return over[0]
		}
		order := func(from int) string {
			var out []string
			for _, one := range h.what[from:] {
				switch one := one.(type) {
				case driver.TurnBegan:
					out = append(out, "began")
				case driver.TurnEnded:
					out = append(out, "ended "+one.Say)
				case driver.Compacting:
					out = append(out, "compacting")
				case driver.Compacted:
					out = append(out, "compacted")
				}
			}
			return strings.Join(out, ", ")
		}

		h.say("context 90000\nrun true\nsleep 0.3\nsay one", driver.Settings{})
		h.until("a command", 0, did(func(s driver.Step) bool { return s.Kind == driver.Command }))
		h.do(h.s.Compact())
		h.do(h.s.Compact())
		h.until("the turn to end", 0, has(any1[driver.TurnEnded]))
		h.say("say two", driver.Settings{})
		if c := compacted(0); c.State != driver.Done || c.Problem != nil {
			t.Errorf("ended with %+v, %+v", c, c.Problem)
		}
		h.until("what was said", 0, has(func(e driver.TurnEnded) bool { return e.Say == "two" }))
		if got := order(0); got != "began, ended one, compacting, compacted, began, ended two" {
			t.Errorf("there was %s", got)
		}
		if all := steps(h.what); slices.ContainsFunc(all, func(s driver.Step) bool { return s.Kind == driver.Compact }) {
			t.Errorf("a step tells of it: %+v", all)
		}

		h.turn("compacting it is broken\nsay ok", driver.Settings{})
		from := len(h.what)
		h.do(h.s.Compact())
		if c := compacted(from); c.State != driver.Failed || c.Problem == nil || !strings.Contains(c.Problem.Detail, "it is broken") {
			t.Errorf("ended with %+v, %+v", c, c.Problem)
		}

		h.turn("compacting waits\nsay ok", driver.Settings{})
		from = len(h.what)
		h.do(h.s.Compact())
		h.until("it to begin", from, has(any1[driver.Compacting]))
		h.do(h.s.Stop())
		if c := compacted(from); c.State != driver.Stopped || c.Problem != nil {
			t.Errorf("ended with %+v, %+v", c, c.Problem)
		}
		// Told to stop before it has even begun.
		from = len(h.what)
		h.do(h.s.Compact())
		h.do(h.s.Stop())
		if c := compacted(from); c.State != driver.Stopped {
			t.Errorf("ended with %+v", c)
		}
		if e, _ := h.turn("say three", driver.Settings{}); e.Say != "three" {
			t.Errorf("afterwards a turn ended with %+v", e)
		}

		h.turn("compacting dies\nsay ok", driver.Settings{})
		from = len(h.what)
		h.do(h.s.Compact())
		for line := range h.lines {
			h.do(h.s.Line(line))
		}
		h.do(h.s.Ended("oh no"))
		if c := compacted(from); c.State != driver.Failed || *c.Problem != (driver.Problem{Kind: driver.ProblemEnded, Detail: "oh no"}) {
			t.Errorf("ended with %+v, %+v", c, c.Problem)
		}
	})
}

func TestAlone(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, h *host) {
		if h.name == "pi" {
			return // it leaves nothing behind that could wake it: see TestPiAlone
		}
		h.start(h.open)
		from := len(h.what)
		e, _ := h.turn("background sleep 0.5; exit 4\nsay Off it goes.", driver.Settings{Free: true})
		if e.Say != "Off it goes." || !h.s.Busy() {
			t.Errorf("ended with %+v, busy %v", e, h.s.Busy())
		}
		what := h.until("the end of the command", from, did(func(s driver.Step) bool { return s.ExitCode != nil && *s.ExitCode == 4 }))
		if s := steps(what)[0]; s.State != driver.Failed {
			t.Errorf("command %+v", s)
		}
		if h.name != "codex" {
			from = len(h.what)
			h.until("a turn of its own", from, has(func(b driver.TurnBegan) bool { return b.Alone }))
			if e, _ := h.end(from); !strings.HasSuffix(e.Say, "ended") {
				t.Errorf("ended with %+v", e)
			}
		}
		h.until("rest", len(h.what), func([]driver.Happening) bool { return !h.s.Busy() })
	})
}

// A core that was killed gives again what it has no sign of.
func TestNothingTwice(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, h *host) {
		h.start(h.open)
		h.turn("say hello", driver.Settings{})

		// It began, and nobody read that.
		from := len(h.what)
		id := driver.Input{ID: "7b0d3c1e-3e0b-4a57-9f7b-0d8c7d1f4a11", Text: "run echo x >> once; sleep 60"}
		h.do(h.s.Say(id, driver.Settings{Free: true}))
		state, err := json.Marshal(h.s)
		if err != nil {
			t.Fatal(err)
		}
		h.until("it runs", from, did(func(s driver.Step) bool { return s.Kind == driver.Command }))
		time.Sleep(300 * time.Millisecond)
		h.kill()
		if h.s, err = h.d.Load(state); err != nil {
			t.Fatal(err)
		}
		h.do(h.s.Ended("killed"))
		h.start(h.open)
		from = len(h.what)
		h.do(h.s.Say(id, driver.Settings{Free: true}))
		once := "x\n"
		if h.name == "antigravity" {
			// It keeps no id of what it was told, so it does that again.
			h.until("it runs again", from, did(func(s driver.Step) bool { return s.Kind == driver.Command }))
			time.Sleep(300 * time.Millisecond)
			h.do(h.s.Stop())
			once = "x\nx\n"
		}
		e, what := h.end(from)
		if h.name == "antigravity" {
			if e.State != driver.Stopped {
				t.Errorf("stopped it ended with %+v", e)
			}
		} else if e.State != driver.Done || !has(func(taken driver.Taken) bool { return taken.Input == id.ID })(what) || !did(func(s driver.Step) bool { return s.Kind == driver.Notice && s.Text == "HEARD BEFORE" })(what) {
			t.Errorf("given again:\n%s", shown(what))
		}
		if b, _ := os.ReadFile(filepath.Join(h.open.Directory, "once")); string(b) != once {
			t.Errorf("it ran %q", b)
		}

		// It never arrived.
		in := h.in
		h.in = nothing{}
		from = len(h.what)
		lost := driver.Input{ID: "7b0d3c1e-3e0b-4a57-9f7b-0d8c7d1f4a12", Text: "say there"}
		h.do(h.s.Say(lost, driver.Settings{}))
		if !h.s.Unanswered() {
			t.Error("nothing is missing")
		}
		_ = in.Close()
		h.do(h.s.Ended(""))
		h.start(h.open)
		h.do(h.s.Say(lost, driver.Settings{}))
		if e, _ := h.end(from); e.Say != "there" {
			t.Errorf("given again it ended with %+v", e)
		}
	})
}

type nothing struct{}

func (nothing) Write(b []byte) (int, error) { return len(b), nil }
func (nothing) Close() error                { return nil }

func TestEnds(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, h *host) {
		h.start(h.open)
		for why, want := range map[string]string{"limit": driver.ProblemLimit, "busy": driver.ProblemBusy, "it is broken": driver.ProblemOther} {
			e, _ := h.turn("say before\nfail "+why, driver.Settings{})
			if e.State != driver.Failed || e.Say != "" || e.Problem == nil || e.Problem.Kind != want || e.Problem.Detail == "" {
				t.Errorf("%s ended with %+v, %+v", why, e, e.Problem)
			}
		}
		if e, _ := h.turn("say x", driver.Settings{Model: "none"}); e.Problem == nil || e.Problem.Kind != driver.ProblemModel {
			t.Errorf("a model that is not there ended with %+v", e)
		}
		h.stands(map[string]any{"signed_out": true})
		if e, _ := h.turn("say x", driver.Settings{}); e.Problem == nil || e.Problem.Kind != driver.ProblemSignedOut {
			t.Errorf("signed out ended with %+v", e)
		}
		h.stands(nil)
		if h.name == "pi" { // it knows only what there was when it began, and so it leaves
			for line := range h.lines {
				h.do(h.s.Line(line))
			}
			h.again()
		}

		from := len(h.what)
		h.say("say before\nrun true\ndie", driver.Settings{})
		for line := range h.lines {
			h.do(h.s.Line(line))
		}
		h.do(h.s.Ended("  oh no\n"))
		e, _ := h.end(from)
		if e.State != driver.Failed || *e.Problem != (driver.Problem{Kind: driver.ProblemEnded, Detail: "oh no"}) || h.s.Busy() {
			t.Errorf("ended with %+v", e)
		}

		if err := os.RemoveAll(filepath.Join(h.home, ".fake-coding")); err != nil {
			t.Fatal(err)
		}
		from = len(h.what)
		h.start(h.open)
		h.say("say x", driver.Settings{})
		what := h.until("it is lost", from, has(any1[driver.Lost]))
		if has(any1[driver.Taken])(what) {
			t.Error("it took something")
		}
	})
}

func TestNotFree(t *testing.T) {
	bin, err := fakes()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	h := &host{t: t, name: "claude", d: driver.Claude(), home: home, env: []string{"HOME=" + home, "PATH=" + bin + ":" + os.Getenv("PATH")}}
	h.stands(map[string]any{"not_free": true})
	h.start(driver.Open{Directory: t.TempDir()})
	if e, _ := h.turn("say x", driver.Settings{Free: true}); e.State != driver.Failed || e.Problem.Kind != driver.ProblemNotFree {
		t.Errorf("ended with %+v", e)
	}
	if e, _ := h.turn("say x", driver.Settings{}); e.Say != "x" {
		t.Errorf("ended with %+v", e)
	}
}

// runs runs short commands, as a machine does for the core.
func (h *host) runs(env []string) driver.Run {
	return func(command, input string) (string, int, error) {
		ctx, cancel := context.WithTimeout(h.t.Context(), patience)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/bin/bash", "-c", command) //nolint:gosec // that is what is tested
		cmd.Env, cmd.Dir, cmd.Stdin = env, h.home, strings.NewReader(input)
		out, err := cmd.Output()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return string(out), exit.ExitCode(), nil
		}
		return string(out), 0, err
	}
}

func TestLook(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, h *host) {
		look := func(env []string) driver.Standing {
			t.Helper()
			st, err := h.d.Look(h.runs(env))
			if err != nil {
				t.Fatal(err)
			}
			return st
		}
		h.stands(map[string]any{"model": "fake-small", "effort": "high"})
		st := look(h.env)
		if !st.Installed || !st.SignedIn || st.Version == "" || st.Model != h.model("fake-small") || st.Effort != "high" || st.NotFree != "" {
			t.Errorf("it stands %+v", st)
		}
		if m := st.Models[len(st.Models)-1]; m.ID != h.model("fake-small") || m.Name != "Fake-small" || !slices.Equal(m.Efforts, []string{"low", "high"}) || slices.ContainsFunc(st.Models, func(m driver.Model) bool { return m.Default }) != (h.name != "antigravity") {
			t.Errorf("models %+v", st.Models)
		}
		h.stands(map[string]any{"signed_out": true, "not_free": true})
		if st := look(h.env); !st.Installed || st.SignedIn || (h.name == "claude") != (st.NotFree != "") {
			t.Errorf("signed out it stands %+v", st)
		}
		empty := t.TempDir()
		for _, tool := range []string{"mktemp", "mkfifo", "cat", "rm", "id", "tail", "grep"} {
			at, err := exec.LookPath(tool)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(at, filepath.Join(empty, tool)); err != nil {
				t.Fatal(err)
			}
		}
		if st := look([]string{"HOME=" + h.home, "PATH=" + empty}); st.Installed {
			t.Errorf("without the program it stands %+v", st)
		}
	})
}

// TestQuota compares all of what is returned: there is nothing in it of whose account
// it is, which the programs do say.
func TestQuota(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, h *host) {
		first, second := time.Date(2030, 1, 1, 5, 0, 0, 0, time.UTC), time.Date(2030, 1, 8, 0, 0, 0, 0, time.UTC)
		asked := func(how map[string]any) (driver.Account, int) {
			t.Helper()
			h.stands(how)
			a := h.d.Quota(h.runs(h.env))
			for i := range a.Windows {
				a.Windows[i].Resets = a.Windows[i].Resets.UTC()
			}
			counted := filepath.Join(h.home, ".fake-coding", "quotas")
			times, err := os.ReadFile(counted) //nolint:gosec // in the test's own directory
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			_ = os.Remove(counted)
			return a, strings.Count(string(times), h.name)
		}
		signedIn := driver.Account{Installed: true, SignedIn: true, Paid: driver.BySubscription}
		hours := driver.Window{Minutes: 300, Used: 12.5, Resets: first}
		week := driver.Window{Minutes: 10080, Used: 90, Resets: second}
		want, times := signedIn, 1
		switch h.name {
		case "codex":
			want.Plan, want.Windows = "pro", []driver.Window{hours, week}
		case "claude":
			large := week
			large.Group, large.Used = "Fake Large", 40
			want.Plan, want.Windows = "max", []driver.Window{hours, week, large}
		case "antigravity":
			others := week
			hours.Group, week.Group, others.Group = "Fake models", "Fake models", "Other models"
			want.Windows = []driver.Window{hours, week, others}
		case "pi": // which has none to ask for
			want.Paid, want.Unknown, times = "", driver.ReasonNoWay, 0
		}
		if a, n := asked(map[string]any{"resets": []time.Time{first, second}}); !reflect.DeepEqual(a, want) || n != times {
			t.Errorf("asked %d times, it has %+v, want %+v", n, a, want)
		}
		if a, n := asked(map[string]any{"signed_out": true}); !reflect.DeepEqual(a, driver.Account{Installed: true}) || n != 0 {
			t.Errorf("signed out and asked %d times, it has %+v", n, a)
		}
		if h.name == "pi" {
			return
		}
		byUse := driver.Account{Installed: true, SignedIn: true, Paid: driver.ByUse}
		if a, n := asked(map[string]any{"pays": "key"}); !reflect.DeepEqual(a, byUse) || n != 0 {
			t.Errorf("paid by use and asked %d times, it has %+v", n, a)
		}
		if h.name == "claude" {
			if a, _ := asked(map[string]any{"pays": "key besides"}); !reflect.DeepEqual(a, byUse) {
				t.Errorf("with a key besides the login it has %+v", a)
			}
		}
		for said, why := range map[string]driver.Reason{
			"429 Too Many Requests, someone@example.com":        driver.ReasonTooOften,
			"401 Unauthorized: the token of someone is expired": driver.ReasonSignedOut,
			"something else about someone@example.com":          driver.ReasonOther,
		} {
			want := signedIn
			want.Plan, want.Unknown = map[string]string{"codex": "pro", "claude": "max"}[h.name], why
			if a, _ := asked(map[string]any{"refuses": said}); !reflect.DeepEqual(a, want) {
				t.Errorf("when the vendor says %q it has %+v, want %+v", said, a, want)
			}
		}
	})
}
