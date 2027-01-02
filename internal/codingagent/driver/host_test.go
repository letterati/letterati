package driver_test

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/codingagent/driver"
)

// phrases are told apart easily.
var phrases = driver.Phrases{
	Denied: "DENIED", DeniedBecause: "DENIED BECAUSE %s", Stopped: "STOPPED %s", HeardBefore: "HEARD BEFORE", CannotAsk: "CANNOT ASK %s", Unasked: "UNASKED",
}

// host runs a program as the core does: it reads what it prints, line by line,
// and puts down the session after each one.
type host struct {
	t       *testing.T
	name    string
	d       driver.Driver
	home    string
	env     []string
	open    driver.Open
	s       driver.Session
	in      io.WriteCloser
	lines   chan []byte
	kill    func()
	what    []driver.Happening // all that happened
	errors  string
	verbose bool
}

const patience = 20 * time.Second

func (h *host) start(o driver.Open) {
	h.t.Helper()
	h.open, h.errors = o, filepath.Join(h.t.TempDir(), "err ors")
	cmd := exec.CommandContext(h.t.Context(), "bash", "-c", h.d.Command(o, "'"+h.errors+"'")) //nolint:gosec // that is what is tested
	cmd.Dir, cmd.Env = o.Directory, h.env
	in, err := cmd.StdinPipe()
	if err != nil {
		h.t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		h.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		h.t.Fatal(err)
	}
	lines := make(chan []byte, 10_000)
	h.in, h.lines, h.kill = in, lines, func() { _ = cmd.Process.Kill() }
	go func() {
		r := bufio.NewReader(out)
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				_ = cmd.Wait()
				close(lines)
				return
			}
			lines <- line[:len(line)-1]
		}
	}()
	h.t.Cleanup(h.kill)
	s, r := h.d.Begin(o)
	h.s = s
	h.do(r)
}

// stands writes down how the program stands on the machine.
func (h *host) stands(how map[string]any) {
	h.t.Helper()
	b, err := json.Marshal(map[string]any{h.name: how})
	if err != nil {
		h.t.Fatal(err)
	}
	dir := filepath.Join(h.home, ".fake-coding")
	// At once, since a program that still runs may be reading it.
	path := filepath.Join(dir, "settings.json")
	if err := errors.Join(os.MkdirAll(dir, 0o700), os.WriteFile(path+".new", b, 0o600), os.Rename(path+".new", path)); err != nil {
		h.t.Fatal(err)
	}
}

// model is what a model of the fake's is called by the vendor's program.
func (h *host) model(name string) string {
	if name == "" || h.name != "pi" {
		return name
	}
	return "fake/" + name
}

// again goes on with the same conversation in another process.
func (h *host) again() {
	h.t.Helper()
	h.kill()
	h.do(h.s.Ended(""))
	h.start(h.open)
}

// do is what the core does with a result, and then the session is as it was
// written down.
func (h *host) do(r driver.Result) {
	h.t.Helper()
	h.what = append(h.what, r.What...)
	for _, one := range r.What {
		if h.verbose {
			b, _ := json.Marshal(one)
			h.t.Logf("%T %s", one, b)
		}
		if g, ok := one.(driver.Granted); ok {
			h.open.Grants = append(h.open.Grants, g.Grant)
		}
		if o, ok := one.(driver.Opened); ok {
			h.open.Session = o.Session
		}
	}
	h.s = again(h.t, h.d, h.s)
	if len(r.Write) > 0 {
		_, _ = h.in.Write(r.Write) // when it has ended, that shows elsewhere
	}
	for _, one := range r.Run {
		go func() { _ = exec.Command("sh", "-c", one).Run() }() //nolint:gosec,noctx // the driver's own, and it ends by itself
	}
}

func again(t *testing.T, d driver.Driver, s driver.Session) driver.Session {
	t.Helper()
	state, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if s, err = d.Load(state); err != nil {
		t.Fatal(err)
	}
	return s
}

func (h *host) say(text string, st driver.Settings) string {
	h.t.Helper()
	id := uuid.NewString()
	h.do(h.s.Say(driver.Input{ID: id, Text: text}, st))
	return id
}

// until reads on until f is content with what happened since from.
func (h *host) until(what string, from int, f func([]driver.Happening) bool) []driver.Happening {
	h.t.Helper()
	end := time.After(patience)
	for !f(h.what[from:]) {
		select {
		case line, ok := <-h.lines:
			if !ok {
				said, _ := os.ReadFile(h.errors)
				h.t.Fatalf("the program ended before %s: %s", what, said)
			}
			if h.verbose {
				h.t.Logf("   < %.300s", line)
			}
			h.do(h.s.Line(line))
		case <-end:
			h.t.Fatalf("no %s; there was:\n%s", what, shown(h.what[from:]))
		}
	}
	return h.what[from:]
}

func shown(what []driver.Happening) string {
	var out strings.Builder
	for _, h := range what {
		b, _ := json.Marshal(h)
		fmt.Fprintf(&out, "%T %s\n", h, b)
	}
	return out.String()
}

func has[T driver.Happening](f func(T) bool) func([]driver.Happening) bool {
	return func(what []driver.Happening) bool {
		for _, h := range what {
			if one, ok := h.(T); ok && f(one) {
				return true
			}
		}
		return false
	}
}

func any1[T driver.Happening](T) bool { return true }

func did(f func(driver.Step) bool) func([]driver.Happening) bool {
	return has(func(d driver.Did) bool { return f(d.Step) })
}

// turn says something and reads until the turn has ended.
func (h *host) turn(text string, st driver.Settings) (driver.TurnEnded, []driver.Happening) {
	h.t.Helper()
	from := len(h.what)
	h.say(text, st)
	return h.end(from)
}

func (h *host) end(from int) (driver.TurnEnded, []driver.Happening) {
	h.t.Helper()
	what := h.until("end of the turn", from, has(any1[driver.TurnEnded]))
	for _, one := range what {
		if e, ok := one.(driver.TurnEnded); ok {
			return e, what
		}
	}
	panic("unreachable")
}
