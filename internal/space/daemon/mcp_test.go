package daemon_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/letterati/letterati/internal/space/daemon"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
	"github.com/letterati/letterati/rpc/letterati/space/v1/spacev1connect"
)

// program is one that has the tools: it talks with `letterati-spaced mcp`.
type program struct {
	t     *testing.T
	in    io.WriteCloser
	lines chan string
}

const toolsWait = 4 * time.Second

// tools begins a process that has tools, and starts the program it would
// start for them.
func (s *space) tools(c spacev1connect.DaemonServiceClient, id string) *program {
	s.t.Helper()
	b, err := json.Marshal(daemon.Tools{
		Credential: "secret", List: json.RawMessage(`[{"name":"say"}]`), Unreached: "UNREACHED", Unknown: "UNKNOWN", TooLong: "TOO LONG", WaitMS: toolsWait.Milliseconds(), FilesWaitMS: 3 * toolsWait.Milliseconds(),
	})
	if err != nil {
		s.t.Fatal(err)
	}
	startProcess(s.t, c, &spacev1.StartProcessRequest{Id: id, Command: "sleep 60", Tools: b})
	return s.program(id)
}

func (s *space) program(id string) *program {
	s.t.Helper()
	command := daemon.ToolsCommand(s.home, id)
	cmd := exec.CommandContext(s.t.Context(), command[0], command[1:]...)
	cmd.Env, cmd.Dir, cmd.Stderr = []string{}, "/", s.t.Output() // a program may keep all of its environment to itself
	in, err := cmd.StdinPipe()
	if err != nil {
		s.t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		s.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	p := &program{t: s.t, in: in, lines: make(chan string, 100)}
	go func() {
		r := bufio.NewReader(out)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				close(p.lines)
				return
			}
			p.lines <- strings.TrimSpace(line)
		}
	}()
	s.t.Cleanup(func() { _ = in.Close(); _ = cmd.Wait() })
	return p
}

func (p *program) put(line string) {
	p.t.Helper()
	if _, err := io.WriteString(p.in, line+"\n"); err != nil {
		p.t.Fatal(err)
	}
}

func (p *program) call(id int, text string) {
	p.t.Helper()
	p.put(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"say","arguments":{"text":%q},"_meta":{"progressToken":1}}}`, id, text))
}

func (p *program) want(line string) {
	p.t.Helper()
	select {
	case got := <-p.lines:
		if got != line {
			p.t.Errorf("it answered %.300s\nnot %.300s", got, line)
		}
	case <-time.After(2 * toolsWait):
		p.t.Fatalf("no answer; wanted %.300s", line)
	}
}

func told(id int, text string, failed bool) string {
	return fmt.Sprintf(`{"id":%d,"jsonrpc":"2.0","result":{"content":[{"text":%q,"type":"text"}],"isError":%t}}`, id, text, failed)
}

// core listens for calls until stop is called.
func core(t *testing.T, c spacev1connect.DaemonServiceClient) (calls <-chan *spacev1.TakeCallsResponse, stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	out := make(chan *spacev1.TakeCallsResponse, 100)
	go func() {
		defer close(out)
		for ctx.Err() == nil {
			stream, err := c.TakeCalls(ctx, connect.NewRequest(&spacev1.TakeCallsRequest{}))
			if err != nil {
				time.Sleep(20 * time.Millisecond)
				continue
			}
			for stream.Receive() {
				out <- stream.Msg()
			}
			_ = stream.Close()
			if connect.CodeOf(stream.Err()) == connect.CodeAborted {
				return
			}
		}
	}()
	return out, cancel
}

func take(t *testing.T, calls <-chan *spacev1.TakeCallsResponse) *spacev1.TakeCallsResponse {
	t.Helper()
	select {
	case one := <-calls:
		if one.GetCredential() != "secret" || one.GetTool() != "say" || one.GetRef() == "" || one.GetId() == "" {
			t.Fatalf("the call is %+v", one)
		}
		return one
	case <-time.After(2 * toolsWait):
		t.Fatal("no call")
		return nil
	}
}

func reply(t *testing.T, c spacev1connect.DaemonServiceClient, one *spacev1.TakeCallsResponse, text string, failed bool) {
	t.Helper()
	if _, err := c.AnswerCall(t.Context(), connect.NewRequest(&spacev1.AnswerCallRequest{Ref: one.GetRef(), Text: text, Failed: failed})); err != nil {
		t.Fatal(err)
	}
}

// A program asks for the tools once, when it starts: nothing but the file is
// needed for the answer.
func TestToolsWithoutADaemon(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	s.tools(c, "a")
	s.kill()
	began := time.Now()
	p := s.program("a")
	p.put(`{"jsonrpc":"2.0","id":"probe","method":"server/discover","params":{}}`)
	p.want(`{"error":{"code":-32601,"message":"no such method"},"id":"probe","jsonrpc":"2.0"}`)
	for asked, given := range map[string]string{"2025-06-18": "2025-06-18", "2025-11-25": "2025-11-25", "2099-01-01": "2025-11-25"} {
		p.put(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"` + asked + `","capabilities":{}}}`)
		p.want(`{"id":0,"jsonrpc":"2.0","result":{"capabilities":{"tools":{}},"protocolVersion":"` + given + `","serverInfo":{"name":"letterati","version":"1"}}}`)
	}
	p.put(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	p.put(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"progressToken":0}}}`)
	p.want(`{"id":1,"jsonrpc":"2.0","result":{"tools":[{"name":"say"}]}}`)
	p.put(`{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	p.want(`{"id":2,"jsonrpc":"2.0","result":{}}`)
	p.put(`{nonsense`)
	p.want(`{"error":{"code":-32700,"message":"not understood"},"id":null,"jsonrpc":"2.0"}`)
	p.put(`{"jsonrpc":"2.0","id":3,"method":7}`)
	p.want(`{"error":{"code":-32602,"message":"not understood"},"id":3,"jsonrpc":"2.0"}`)
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("it took %s", took)
	}
	p.call(4, "hi")
	p.want(told(4, "UNREACHED", true))
	if info, err := os.Stat(s.home + "/.letterati/processes/a/tools.json"); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the file with the credential: %v %v", info, err)
	}
}

func TestCalls(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	p := s.tools(c, "a")
	calls, _ := core(t, c)

	// Two at once, and the second is answered first.
	p.call(1, "one")
	one := take(t, calls)
	if string(one.GetArguments()) != `{"text":"one"}` {
		t.Errorf("arguments %s", one.GetArguments())
	}
	p.call(2, "two")
	two := take(t, calls)
	if one.GetId() == two.GetId() {
		t.Error("two calls have one id")
	}
	reply(t, c, two, "Two.", false)
	p.want(told(2, "Two.", false))
	reply(t, c, one, "No.", true)
	p.want(told(1, "No.", true))
	reply(t, c, one, "Late.", false) // nobody waits for it

	// Long ones, up to a limit.
	long := strings.Repeat("a", 400<<10)
	p.call(3, long)
	reply(t, c, take(t, calls), long+long, false)
	p.want(told(3, long+long, false))
	p.call(4, long+long)
	p.want(told(4, "TOO LONG", true))

	// One the program gave up is answered by nobody, and the core does not
	// hear of it if it has not yet.
	p.call(5, "stopped")
	stopped := take(t, calls)
	p.put(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":5}}`)
	time.Sleep(300 * time.Millisecond)
	reply(t, c, stopped, "Never.", false)
	p.call(6, "six")
	reply(t, c, take(t, calls), "Six.", false)
	p.want(told(6, "Six.", false))
}

// A call that sends files may take longer, but not to find out that nobody hears
// it.
func TestCallsWithFiles(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	p := s.tools(c, "a")
	put := func(id int) {
		p.put(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"say","arguments":{"files":["a.png"]}}}`, id))
	}
	calls, stop := core(t, c)
	put(1)
	one := take(t, calls)
	time.Sleep(toolsWait + time.Second)
	reply(t, c, one, "One.", false)
	p.want(told(1, "One.", false))
	stop()
	for range calls { //nolint:revive // until it has ended
	}
	s.kill()
	began := time.Now()
	put(2)
	p.want(told(2, "UNREACHED", true))
	if took := time.Since(began); took > toolsWait+2*time.Second {
		t.Errorf("it waited %s for nobody", took)
	}
}

func TestCallsWithoutAnAnswer(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	p := s.tools(c, "a")

	// Nobody listens: it was surely not done, and never will be.
	p.call(1, "one")
	p.want(told(1, "UNREACHED", true))
	p.call(2, "stopped")
	time.Sleep(300 * time.Millisecond)
	p.put(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":2}}`)
	time.Sleep(300 * time.Millisecond)

	// The core is away for a moment: it gets what it had not answered again.
	p.call(3, "three")
	calls, stop := core(t, c)
	three := take(t, calls)
	if string(three.GetArguments()) != `{"text":"three"}` {
		t.Errorf("it got %s, which nobody waits for", three.GetArguments())
	}
	stop()
	for range calls { //nolint:revive // until it has ended
	}
	calls, _ = core(t, c)
	if again := take(t, calls); again.GetId() != three.GetId() {
		t.Error("the same call has another id")
	} else {
		reply(t, c, again, "Three.", false)
	}
	p.want(told(3, "Three.", false))

	// It has it and does not answer.
	p.call(4, "four")
	take(t, calls)
	p.want(told(4, "UNKNOWN", true))

	// More than one can hold.
	for i := range 33 {
		p.call(100+i, "many")
	}
	select {
	case got := <-p.lines:
		if !strings.Contains(got, "UNREACHED") {
			t.Errorf("one too many is answered with %s", got)
		}
	case <-time.After(toolsWait / 2):
		t.Error("all of them wait")
	}
}

// The program and its server go on while the daemon is replaced, and so does a
// call that waits.
func TestCallsOverAnUpgrade(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	p := s.tools(c, "a")
	calls, _ := core(t, c)
	p.call(1, "one")
	before := take(t, calls)
	c, _ = s.start(1)
	calls, _ = core(t, c)
	after := take(t, calls)
	if before.GetId() != after.GetId() {
		t.Error("the same call has another id")
	}
	if before.GetRef() == after.GetRef() {
		t.Error("an answer to the first could reach another call")
	}
	reply(t, c, after, "One.", false)
	p.want(told(1, "One.", false))

	// The program may start its server again, with the command it has.
	if _, err := os.Stat(s.home + "/.letterati/bin/" + daemon.BinaryPrefix + "0"); err == nil {
		t.Error("the old one is still there")
	}
	p = s.program("a")
	p.call(2, "two")
	reply(t, c, take(t, calls), "Two.", false)
	p.want(told(2, "Two.", false))
}
