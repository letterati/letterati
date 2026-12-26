package driver_test

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/codingagent/driver"
)

// told is a conversation written by hand: lines the program prints, and what
// is done to the session between them. In a line, <name> is the id of the last
// request of that name that was written to the program, and <name/2> of the
// second.
type told []any

type act func(s driver.Session) driver.Result

func say(id, text string, st driver.Settings) act {
	return func(s driver.Session) driver.Result { return s.Say(driver.Input{ID: id, Text: text}, st) }
}

func stop(s driver.Session) driver.Result { return s.Stop() }

func endOne(key string) act {
	return func(s driver.Session) driver.Result { return s.End(key) }
}

func ended(s driver.Session) driver.Result { return s.Ended("cut off") }

var (
	made = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[0-9a-f]{4}-[0-9a-f]{12}`)
	name = regexp.MustCompile(`<[\w/]+>`)
)

// play goes through a conversation and says what came of it, each thing on a
// line. The ids a session makes are numbered.
func (c told) play(t *testing.T, d driver.Driver, o driver.Open, each func(driver.Session) driver.Session) string {
	t.Helper()
	o.Phrases = phrases
	var (
		out   strings.Builder
		ids   = map[string]string{}
		count = map[string]int{}
		asked,
		last = map[string]string{}, ""
	)
	take := func(r driver.Result) {
		for line := range strings.Lines(string(r.Write)) {
			var w struct {
				ID, Method, Type string
				RequestID        string `json:"request_id"`
				Request          struct{ Subtype string }
			}
			_ = json.Unmarshal([]byte(line), &w)
			if w.Request.Subtype != "" || w.Type == "extension_ui_response" { // of Claude Code's, and an answer to Pi's
				w.Type = ""
			}
			if w.ID+w.RequestID != "" && w.Method+w.Request.Subtype+w.Type != "" {
				id, method := w.ID+w.RequestID, w.Method+w.Request.Subtype+w.Type
				count[method]++
				asked["<"+method+">"], asked[fmt.Sprintf("<%s/%d>", method, count[method])] = id, id
			}
			out.WriteString("> " + line)
		}
		for range r.Run {
			out.WriteString("$ a command\n")
		}
		for _, h := range r.What {
			b, err := json.Marshal(h)
			if err != nil {
				t.Fatal(err)
			}
			if a, ok := h.(driver.Asked); ok {
				last = a.Request.ID
			}
			fmt.Fprintf(&out, "%s %s\n", strings.TrimPrefix(fmt.Sprintf("%T", h), "driver."), b)
		}
	}
	s, r := d.Begin(o)
	take(r)
	for _, step := range c {
		s = each(s)
		switch step := step.(type) {
		case string:
			if step[0] == '#' {
				out.WriteString(step + "\n")
				continue
			}
			take(s.Line([]byte(name.ReplaceAllStringFunc(step, func(n string) string { return asked[n] }))))
		case driver.Decision:
			take(s.Answer(last, step))
		case act:
			take(step(s))
		case func(driver.Session) driver.Result:
			take(step(s))
		default:
			t.Fatalf("what is %T?", step)
		}
	}
	// What is expected is written between the quotes that this has too.
	return made.ReplaceAllStringFunc(strings.ReplaceAll(out.String(), "`", "'"), func(id string) string {
		if ids[id] == "" {
			ids[id] = fmt.Sprintf("#%d", len(ids)+1)
		}
		return ids[id]
	})
}

// check plays a conversation as it is and with the session written down and
// read again after everything that happens, which must make no difference, and
// compares what came of it after the line "# from here".
func (c told) check(t *testing.T, d driver.Driver, o driver.Open, want string) {
	t.Helper()
	got := c.play(t, d, o, func(s driver.Session) driver.Session { return s })
	if other := c.play(t, d, o, func(s driver.Session) driver.Session { return again(t, d, s) }); other != got {
		t.Errorf("written down and read again it differs:\n%s\ninstead of\n%s", other, got)
	}
	if i := strings.LastIndex(got, "# from here\n"); i >= 0 {
		got = got[i+len("# from here\n"):]
	}
	if got, want = strings.TrimSpace(got), strings.TrimSpace(want); got != want {
		t.Errorf("got\n%s\n\nwant\n%s", got, want)
	}
}

// A long output is passed on once, and not kept in what is written down after
// every line.
func TestLong(t *testing.T) {
	long := strings.Repeat("0123456789abcde\\n", 1<<19) // 8 MB
	for name, c := range map[string]struct {
		d     driver.Driver
		told  told
		lines []string
	}{
		"codex": {driver.Codex(), runs(), []string{
			began("T", "V", command("A", "1", "make")),
			over("T", "V", command("A", "1", "make")+`,"status":"completed","exitCode":0,"aggregatedOutput":"`+long+`"`),
		}},
		"claude": {driver.Claude(), ready(), []string{
			`{"type":"assistant","uuid":"u1","message":{"id":"m1","content":[{"type":"tool_use","id":"A","name":"Bash","input":{"command":"make"}}]}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"A","content":"` + long + `"}]},"tool_use_result":{"stdout":"` + long + `","stderr":""}}`,
		}},
		"antigravity": {driver.Antigravity(), agyReady(), []string{
			agyUses(agyRuns("A", "make", "")),
			agyUsed("completed", agyRuns("A", "make", ""), agyExit(0, "Command exited with code 0.\\n\\nCommand output:\\n"+long)),
		}},
		"pi": {driver.Pi(), piReady(), []string{
			piUses("A", "bash", `{"command":"make"}`),
			piUsed("A", `"content":[{"type":"text","text":"`+long+`"}],"structuredContent":{"output":"`+long+`","exit_code":0}`, false),
		}},
	} {
		t.Run(name, func(t *testing.T) {
			var s driver.Session
			c.told.play(t, c.d, driver.Open{Directory: "/w"}, func(now driver.Session) driver.Session { s = now; return now })
			before, _ := json.Marshal(s)
			var last driver.Result
			for _, line := range c.lines {
				last = s.Line([]byte(line))
			}
			if done := steps(last.What); len(done) != 1 || len(done[0].Output) != 8<<20 {
				t.Fatalf("%d steps", len(done))
			}
			if after, _ := json.Marshal(s); len(after) > len(before)+1000 {
				t.Errorf("it keeps %d bytes, before %d", len(after), len(before))
			}
		})
	}
}
