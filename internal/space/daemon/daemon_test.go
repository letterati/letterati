package daemon_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/letterati/letterati/internal/space/daemon"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
	"github.com/letterati/letterati/rpc/letterati/space/v1/spacev1connect"
)

// The tests run the real binary in a home directory of its own: what they
// check is what happens between processes.
var binaries [2]string

func TestMain(m *testing.M) { os.Exit(run(m)) }

func run(m *testing.M) int {
	dir, err := os.MkdirTemp("", "spaced")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	// Two builds that differ only in their hash: an upgrade.
	for i := range binaries {
		binaries[i] = filepath.Join(dir, "spaced-"+strconv.Itoa(i))
		cmd := exec.Command("go", "build", "-buildvcs=false", "-ldflags", "-buildid="+strconv.Itoa(i), "-o", binaries[i], "github.com/letterati/letterati/cmd/letterati-spaced")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			panic(fmt.Sprintf("build the daemon: %v\n%s", err, out))
		}
	}
	return m.Run()
}

type space struct {
	t    *testing.T
	home string
	env  []string
}

func newSpace(t *testing.T) *space {
	t.Helper()
	// A short path: a unix socket's is limited to 108 bytes. Its end marks it
	// off from another test's, which pkill would take it for.
	home, err := os.MkdirTemp("", "sp*_")
	if err != nil {
		t.Fatal(err)
	}
	s := &space{t: t, home: home, env: []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "SSH_CONNECTION=10.0.0.1 1 10.0.0.2 22"}}
	t.Cleanup(func() {
		// Everything started here has the home in its environment.
		_ = exec.Command("pkill", "-KILL", "-f", home).Run()
		s.kill()
		_ = os.RemoveAll(home)
	})
	return s
}

// kill ends the daemon the hard way.
func (s *space) kill() {
	b, err := os.ReadFile(filepath.Join(s.home, ".letterati/run/daemon.json"))
	if err != nil {
		return
	}
	var r struct{ PID int }
	if json.Unmarshal(b, &r) == nil && r.PID > 1 {
		_ = syscall.Kill(r.PID, syscall.SIGKILL)
	}
	// SIGKILL lands later: until the daemon is gone its socket still takes
	// connections, and a call then breaks off instead of finding no daemon.
	sock := filepath.Join(s.home, ".letterati/run/daemon.sock")
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		c, err := net.Dial("unix", sock)
		if err != nil {
			return
		}
		_ = c.Close()
	}
	s.t.Fatal("the daemon still answers after SIGKILL")
}

// start installs and starts one of the builds the way the core does.
func (s *space) start(build int) (spacev1connect.DaemonServiceClient, daemon.Started) {
	s.t.Helper()
	bin := filepath.Join(s.home, ".letterati/bin", daemon.BinaryPrefix+strconv.Itoa(build))
	if err := os.MkdirAll(filepath.Dir(bin), 0o700); err != nil {
		s.t.Fatal(err)
	}
	// The core uploads a version that is not there yet.
	if _, err := os.Stat(bin); err != nil {
		if err := exec.Command("cp", binaries[build], bin).Run(); err != nil {
			s.t.Fatal(err)
		}
	}
	cmd := exec.Command(bin, "start")
	cmd.Env = s.env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		s.t.Fatalf("start: %v: %s", err, stderr.String())
	}
	var st daemon.Started
	if err := json.Unmarshal(out, &st); err != nil {
		s.t.Fatalf("start printed %q: %v", out, err)
	}
	protocols := &http.Protocols{}
	protocols.SetUnencryptedHTTP2(true)
	tr := &http.Transport{Protocols: protocols, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", st.Socket)
	}}
	s.t.Cleanup(tr.CloseIdleConnections)
	return spacev1connect.NewDaemonServiceClient(&http.Client{Transport: tr}, "http://space"), st
}

func startProcess(t *testing.T, c spacev1connect.DaemonServiceClient, r *spacev1.StartProcessRequest) *spacev1.Process {
	t.Helper()
	res, err := c.StartProcess(t.Context(), connect.NewRequest(r))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.GetProcess()
}

// follow reads the output to the end of the process.
func follow(t *testing.T, c spacev1connect.DaemonServiceClient, id string, offset int64) (string, *spacev1.Process) {
	t.Helper()
	stream, err := c.FollowOutput(t.Context(), connect.NewRequest(&spacev1.FollowOutputRequest{Id: id, Offset: offset, Follow: true}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	var out strings.Builder
	for stream.Receive() {
		out.Write(stream.Msg().GetData())
		if p := stream.Msg().GetProcess(); p != nil {
			return out.String(), p
		}
	}
	t.Fatalf("the stream ended early: %v", stream.Err())
	return "", nil
}

func wantState(t *testing.T, p *spacev1.Process, want spacev1.ProcessState) {
	t.Helper()
	if p.GetState() != want {
		t.Fatalf("state = %v (%s), want %v", p.GetState(), p.GetError(), want)
	}
}

const (
	running  = spacev1.ProcessState_PROCESS_STATE_RUNNING
	exited   = spacev1.ProcessState_PROCESS_STATE_EXITED
	stopped  = spacev1.ProcessState_PROCESS_STATE_STOPPED
	timedOut = spacev1.ProcessState_PROCESS_STATE_TIMED_OUT
	failed   = spacev1.ProcessState_PROCESS_STATE_FAILED
	lost     = spacev1.ProcessState_PROCESS_STATE_LOST
)

func TestRunCommand(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	startProcess(t, c, &spacev1.StartProcessRequest{
		Id: "a", Command: `echo out; echo err >&2; pwd ; env | grep -c ^SSH_; grep SigIgn /proc/self/status; exit 3`,
	})
	out, p := follow(t, c, "a", 0)
	if want := "out\nerr\n" + s.home + "\n0\nSigIgn:\t0000000000000000\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	wantState(t, p, exited)
	if p.GetExitCode() != 3 || p.GetOutputBytes() != int64(len(out)) {
		t.Errorf("exit code %d, %d bytes", p.GetExitCode(), p.GetOutputBytes())
	}

	// The same id again starts nothing: its first answer may have been lost.
	startProcess(t, c, &spacev1.StartProcessRequest{Id: "a", Command: "echo twice"})
	if again, _ := follow(t, c, "a", 0); again != out {
		t.Errorf("a repeated start changed the output to %q", again)
	}
	if tail, _ := follow(t, c, "a", -2); tail != "0\n" {
		t.Errorf("the last two bytes = %q", tail)
	}

	_, err := c.StartProcess(t.Context(), connect.NewRequest(&spacev1.StartProcessRequest{Id: "../x", Command: "true"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("an id outside the directory: %v", err)
	}
	_, err = c.GetProcess(t.Context(), connect.NewRequest(&spacev1.GetProcessRequest{Id: "none"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("an unknown id: %v", err)
	}
	startProcess(t, c, &spacev1.StartProcessRequest{Id: "nodir", Command: "true", Directory: "missing"})
	_, p = follow(t, c, "nodir", 0)
	wantState(t, p, failed)
	if p.GetError() == "" {
		t.Error("a failed start says nothing")
	}
}

func TestEmptyInputAndLeftBehindPrograms(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	// cat would wait forever on an open input; the sleep holds the output
	// open after the shell is gone.
	startProcess(t, c, &spacev1.StartProcessRequest{Id: "a", Command: "cat; sleep 60 & echo done"})
	begin := time.Now()
	out, p := follow(t, c, "a", 0)
	if out != "done\n" || time.Since(begin) > 10*time.Second {
		t.Errorf("output %q after %v", out, time.Since(begin))
	}
	wantState(t, p, exited)
}

func TestInput(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	startProcess(t, c, &spacev1.StartProcessRequest{Id: "a", Command: "while read -r l; do echo \"got $l\"; done; echo end", Input: true})
	for _, line := range []string{"one\n", "two\n"} {
		if _, err := c.WriteInput(t.Context(), connect.NewRequest(&spacev1.WriteInputRequest{Id: "a", Data: []byte(line)})); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.WriteInput(t.Context(), connect.NewRequest(&spacev1.WriteInputRequest{Id: "a", Data: []byte("three\n"), Close: true})); err != nil {
		t.Fatal(err)
	}
	if out, _ := follow(t, c, "a", 0); out != "got one\ngot two\ngot three\nend\n" {
		t.Errorf("output = %q", out)
	}
	_, err := c.WriteInput(t.Context(), connect.NewRequest(&spacev1.WriteInputRequest{Id: "a", Data: []byte("late")}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("input after the end: %v", err)
	}

	// Nobody reads: the pipe fills, and the call ends with its context.
	startProcess(t, c, &spacev1.StartProcessRequest{Id: "b", Command: "sleep 60", Input: true})
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := c.WriteInput(ctx, connect.NewRequest(&spacev1.WriteInputRequest{Id: "b", Data: make([]byte, 1<<20)})); err == nil {
		t.Error("a megabyte went into a pipe nobody reads")
	}
}

// TestInitialInput covers what a command reads first: the input ends after
// it, unless it is kept open.
func TestInitialInput(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	big := strings.Repeat("0123456789abcde\n", 1<<16) // more than a pipe holds
	startProcess(t, c, &spacev1.StartProcessRequest{Id: "a", Command: "wc -c", InitialInput: []byte(big)})
	if out, _ := follow(t, c, "a", 0); out != "1048576\n" {
		t.Errorf("output = %q", out)
	}
	startProcess(t, c, &spacev1.StartProcessRequest{Id: "b", Command: "sleep 0.3; wc -c", InitialInput: []byte(big), Input: true})
	if _, err := c.WriteInput(t.Context(), connect.NewRequest(&spacev1.WriteInputRequest{Id: "b", Close: true})); err != nil {
		t.Fatal(err)
	}
	if out, _ := follow(t, c, "b", 0); out != "1048576\n" {
		t.Errorf("output with the input kept open = %q", out)
	}
}

func TestWaitProcess(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	wait := func(ctx context.Context, id string) (*spacev1.Process, error) {
		res, err := c.WaitProcess(ctx, connect.NewRequest(&spacev1.WaitProcessRequest{Id: id}))
		if err != nil {
			return nil, err
		}
		return res.Msg.GetProcess(), nil
	}
	if _, err := wait(t.Context(), "none"); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("an unknown id: %v", err)
	}
	startProcess(t, c, &spacev1.StartProcessRequest{Id: "a", Command: "sleep 0.5; exit 3"})
	for range 2 { // while it runs, and afterwards
		p, err := wait(t.Context(), "a")
		if err != nil {
			t.Fatal(err)
		}
		wantState(t, p, exited)
		if p.GetExitCode() != 3 {
			t.Errorf("exit code %d", p.GetExitCode())
		}
	}
	startProcess(t, c, &spacev1.StartProcessRequest{Id: "b", Command: "sleep 60"})
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := wait(ctx, "b"); connect.CodeOf(err) != connect.CodeDeadlineExceeded {
		t.Errorf("a wait given up: %v", err)
	}
	// Its supervisor is killed while somebody waits: nobody saw the end.
	var st struct{ Supervisor struct{ PID int } }
	b, err := os.ReadFile(filepath.Join(s.home, ".letterati/processes/b/state.json"))
	if err != nil || json.Unmarshal(b, &st) != nil {
		t.Fatalf("state: %s %v", b, err)
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = syscall.Kill(st.Supervisor.PID, syscall.SIGKILL)
	}()
	p, err := wait(t.Context(), "b")
	if err != nil {
		t.Fatal(err)
	}
	wantState(t, p, lost)
	_, _ = c.StopProcess(t.Context(), connect.NewRequest(&spacev1.StopProcessRequest{Id: "b"}))
}

func TestStopAndTimeout(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	mark := filepath.Join(s.home, "alive")
	// The inner loop is a child: stopping takes the whole group.
	startProcess(t, c, &spacev1.StartProcessRequest{Id: "a", Command: "sh -c 'while :; do date +%N > " + mark + "; sleep 0.05; done' & wait"})
	waitFor(t, func() bool { _, err := os.Stat(mark); return err == nil })
	res, err := c.StopProcess(t.Context(), connect.NewRequest(&spacev1.StopProcessRequest{Id: "a"}))
	if err != nil {
		t.Fatal(err)
	}
	wantState(t, res.Msg.GetProcess(), stopped)
	time.Sleep(100 * time.Millisecond)
	before, _ := os.ReadFile(mark)
	time.Sleep(300 * time.Millisecond)
	if after, _ := os.ReadFile(mark); !bytes.Equal(before, after) {
		t.Error("the child of a stopped command goes on")
	}

	// One that ignores SIGTERM is killed after the grace.
	startProcess(t, c, &spacev1.StartProcessRequest{Id: "b", Command: "trap '' TERM; echo ready; while :; do sleep 0.1; done"})
	waitFor(t, func() bool { return output(t, c, "b") == "ready\n" })
	if res, err = c.StopProcess(t.Context(), connect.NewRequest(&spacev1.StopProcessRequest{Id: "b"})); err != nil {
		t.Fatal(err)
	}
	wantState(t, res.Msg.GetProcess(), stopped)

	startProcess(t, c, &spacev1.StartProcessRequest{Id: "c", Command: "sleep 60", Timeout: durationpb.New(200 * time.Millisecond)})
	_, p := follow(t, c, "c", 0)
	wantState(t, p, timedOut)
}

func output(t *testing.T, c spacev1connect.DaemonServiceClient, id string) string {
	t.Helper()
	stream, err := c.FollowOutput(t.Context(), connect.NewRequest(&spacev1.FollowOutputRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	var out strings.Builder
	for stream.Receive() {
		out.Write(stream.Msg().GetData())
	}
	return out.String()
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("waited too long")
}

// TestUpgrade replaces the daemon, then kills it, while a command runs: the
// command goes on with its output and input.
func TestUpgrade(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, first := s.start(0)
	space := spaceID(t, c)
	startProcess(t, c, &spacev1.StartProcessRequest{Id: "a", Command: "echo begin; read -r x; echo \"x=$x\"; exit 5", Input: true})
	waitFor(t, func() bool { return output(t, c, "a") == "begin\n" })

	if _, same := s.start(0); same != first {
		t.Fatalf("starting the same version gave %+v, want %+v", same, first)
	}
	if _, err := c.GetStatus(t.Context(), connect.NewRequest(&spacev1.GetStatusRequest{})); err != nil {
		t.Fatalf("starting the same version broke the running daemon: %v", err)
	}

	c, second := s.start(1)
	if second.Version == first.Version {
		t.Fatal("both builds have one version")
	}
	if id := spaceID(t, c); id != space {
		t.Errorf("space id %s after the upgrade, %s before", id, space)
	}
	if left, _ := filepath.Glob(filepath.Join(s.home, ".letterati/bin/"+daemon.BinaryPrefix+"*")); len(left) != 1 {
		t.Errorf("installed daemons after the upgrade: %v", left)
	}
	res, err := c.GetProcess(t.Context(), connect.NewRequest(&spacev1.GetProcessRequest{Id: "a"}))
	if err != nil {
		t.Fatal(err)
	}
	wantState(t, res.Msg.GetProcess(), running)

	s.kill()
	c, _ = s.start(1)
	if id := spaceID(t, c); id != space {
		t.Errorf("space id %s after a restart, %s before", id, space)
	}
	if other, _ := newSpace(t).start(0); spaceID(t, other) == space {
		t.Error("another home directory has the same space id")
	}
	if _, err := c.WriteInput(t.Context(), connect.NewRequest(&spacev1.WriteInputRequest{Id: "a", Data: []byte("7\n")})); err != nil {
		t.Fatal(err)
	}
	out, p := follow(t, c, "a", 0)
	wantState(t, p, exited)
	if out != "begin\nx=7\n" || p.GetExitCode() != 5 {
		t.Errorf("output %q, exit code %d", out, p.GetExitCode())
	}
}

func spaceID(t *testing.T, c spacev1connect.DaemonServiceClient) string {
	t.Helper()
	res, err := c.GetStatus(t.Context(), connect.NewRequest(&spacev1.GetStatusRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.GetSpaceId() == "" {
		t.Fatal("no space id")
	}
	return res.Msg.GetSpaceId()
}

// Whoever started a command may go away at once, and the next one follow its output
// before there is any.
func TestFollowBeforeThereIsOutput(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	dir := filepath.Join(s.home, ".letterati/processes/a")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "."+name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(dir, "."+name), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().Format(time.RFC3339Nano)
	write("spec.json", fmt.Sprintf(`{"id":"a","command":"echo hello","created_at":%q}`, now))
	// What its supervisor does, only later than usual.
	time.AfterFunc(300*time.Millisecond, func() {
		write("output", "hello\n")
		write("exit.json", fmt.Sprintf(`{"reason":"exited","ended_at":%q}`, now))
	})
	out, p := follow(t, c, "a", 0)
	wantState(t, p, exited)
	if out != "hello\n" {
		t.Errorf("it printed %q", out)
	}
}

// TestStopBeforeStart stops a command whose supervisor never came up: pid 0
// must not be signalled, it would be the daemon's own group.
func TestStopBeforeStart(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	dir := filepath.Join(s.home, ".letterati/processes/a")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	spec := fmt.Sprintf(`{"id":"a","command":"true","created_at":%q}`, time.Now().Add(-9*time.Second).Format(time.RFC3339Nano))
	if err := os.WriteFile(filepath.Join(dir, "spec.json"), []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.StopProcess(t.Context(), connect.NewRequest(&spacev1.StopProcessRequest{Id: "a"})); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetStatus(t.Context(), connect.NewRequest(&spacev1.GetStatusRequest{})); err != nil {
		t.Fatalf("the daemon is gone: %v", err)
	}
}

// TestInterruptedProcess sends what a machine going down sends: that is not
// the agent's own stop.
func TestInterruptedProcess(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	startProcess(t, c, &spacev1.StartProcessRequest{Id: "a", Command: "sleep 60"})
	var st struct{ Supervisor struct{ PID int } }
	b, err := os.ReadFile(filepath.Join(s.home, ".letterati/processes/a/state.json"))
	if err != nil || json.Unmarshal(b, &st) != nil {
		t.Fatalf("state: %s %v", b, err)
	}
	_ = syscall.Kill(st.Supervisor.PID, syscall.SIGTERM)
	_, p := follow(t, c, "a", 0)
	wantState(t, p, lost)
	if p.GetError() == "" || p.GetEndedAt() == nil {
		t.Errorf("an interrupted process says too little: %v", p)
	}
}

func TestLostProcess(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	startProcess(t, c, &spacev1.StartProcessRequest{Id: "a", Command: "sleep 60"})
	var st struct {
		Supervisor struct{ PID int }
		Command    struct{ PID int }
	}
	b, err := os.ReadFile(filepath.Join(s.home, ".letterati/processes/a/state.json"))
	if err != nil || json.Unmarshal(b, &st) != nil {
		t.Fatalf("state: %s %v", b, err)
	}
	_ = syscall.Kill(st.Supervisor.PID, syscall.SIGKILL)
	waitFor(t, func() bool {
		res, err := c.GetProcess(t.Context(), connect.NewRequest(&spacev1.GetProcessRequest{Id: "a"}))
		return err == nil && res.Msg.GetProcess().GetState() == lost
	})
	// Its command still runs; stopping ends it all the same.
	if _, err := c.StopProcess(t.Context(), connect.NewRequest(&spacev1.StopProcessRequest{Id: "a"})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return !runs(st.Command.PID) })
}

// runs reports whether a process exists and is no zombie: in a container
// nobody may collect an orphan.
func runs(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	return err == nil && !strings.Contains(string(b), ") Z ")
}

func TestFiles(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	write := func(path string, mode uint32, done bool, parts ...string) error {
		stream := c.WriteFile(t.Context())
		if err := stream.Send(&spacev1.WriteFileRequest{Path: path, Mode: mode}); err != nil {
			t.Fatal(err)
		}
		for _, p := range parts {
			if err := stream.Send(&spacev1.WriteFileRequest{Data: []byte(p)}); err != nil {
				t.Fatal(err)
			}
		}
		if done {
			_ = stream.Send(&spacev1.WriteFileRequest{Done: true})
		}
		_, err := stream.CloseAndReceive()
		return err
	}
	read := func(path string, offset, limit int64) (string, error) {
		stream, err := c.ReadFile(t.Context(), connect.NewRequest(&spacev1.ReadFileRequest{Path: path, Offset: offset, Limit: limit}))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = stream.Close() }()
		var out strings.Builder
		for stream.Receive() {
			out.Write(stream.Msg().GetData())
		}
		return out.String(), stream.Err()
	}

	big := strings.Repeat("naïve\x00", 100_000)
	if err := write("~/new/dir/f", 0o755, true, big[:1000], big[1000:]); err != nil {
		t.Fatal(err)
	}
	if got, err := read("new/dir/f", 0, 0); err != nil || got != big {
		t.Fatalf("read back %d bytes, %v; want %d", len(got), err, len(big))
	}
	if got, _ := read(filepath.Join(s.home, "new/dir/f"), 2, 3); got != "ïv" {
		t.Errorf("a part = %q", got)
	}
	// Through a link, with the mode kept.
	if err := os.Symlink("new/dir/f", filepath.Join(s.home, "link")); err != nil {
		t.Fatal(err)
	}
	if err := write("link", 0, true, "short"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(s.home, "new/dir/f"))
	if err != nil || info.Size() != 5 || info.Mode().Perm() != 0o755 {
		t.Errorf("after writing through a link: %v, %v", info, err)
	}
	// A new file never replaces one that is there.
	create := func(path, data string) error {
		stream := c.WriteFile(t.Context())
		_ = stream.Send(&spacev1.WriteFileRequest{Path: path, Create: true, Data: []byte(data), Done: true})
		_, err := stream.CloseAndReceive()
		return err
	}
	if err := create("new/dir/f", "other"); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("creating a file that is there: %v", err)
	}
	if err := create("new/dir/g", "g"); err != nil {
		t.Error(err)
	}
	if info, err := os.Stat(filepath.Join(s.home, "new/dir/g")); err != nil || info.Mode().Perm() != 0o644 || os.Remove(filepath.Join(s.home, "new/dir/g")) != nil {
		t.Errorf("a new file: %v, %v", info, err)
	}
	// A stream that breaks off leaves the file as it was, and no litter.
	if err := write("link", 0, false, "half"); err == nil {
		t.Error("half a file was accepted")
	}
	if got, _ := read("link", 0, 0); got != "short" {
		t.Errorf("after half a write: %q", got)
	}
	list, err := c.ListDirectory(t.Context(), connect.NewRequest(&spacev1.ListDirectoryRequest{Path: "new/dir"}))
	if err != nil || len(list.Msg.GetFiles()) != 1 || list.Msg.GetFiles()[0].GetPath() != filepath.Join(s.home, "new/dir/f") {
		t.Errorf("listing = %v, %v", list, err)
	}
	if _, err := read("none", 0, 0); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("a missing file: %v", err)
	}
	if err := syscall.Mkfifo(filepath.Join(s.home, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := read("pipe", 0, 0); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("reading a pipe: %v", err)
	}
}

// TestStopComesFirst has the start of a command arrive after its stop, as
// when the core broke off in between: nothing starts.
func TestStopComesFirst(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	stop := func(id string) *spacev1.Process {
		t.Helper()
		res, err := c.StopProcess(t.Context(), connect.NewRequest(&spacev1.StopProcessRequest{Id: id}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetProcess()
	}
	wantState(t, stop("a"), stopped)
	mark := filepath.Join(s.home, "ran")
	wantState(t, startProcess(t, c, &spacev1.StartProcessRequest{Id: "a", Command: "touch " + mark}), stopped)

	// Both at once: whichever comes first, nothing runs afterwards.
	for i := range 30 {
		id, file := "b"+strconv.Itoa(i), mark+strconv.Itoa(i)
		started := make(chan error, 1)
		go func() {
			_, err := c.StartProcess(t.Context(), connect.NewRequest(&spacev1.StartProcessRequest{Id: id, Command: "while :; do echo x >> " + file + "; sleep 0.01; done"}))
			started <- err
		}()
		wantState(t, stop(id), stopped)
		if err := <-started; err != nil {
			t.Fatal(err)
		}
		before, _ := os.ReadFile(file)
		time.Sleep(30 * time.Millisecond)
		if after, _ := os.ReadFile(file); len(after) != len(before) {
			t.Fatalf("%s goes on after it was stopped", id)
		}
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("a command started after it was stopped")
	}
	if left, _ := filepath.Glob(filepath.Join(s.home, ".letterati/processes/.new-*")); len(left) != 0 {
		t.Errorf("litter: %v", left)
	}
}

// TestStopReachesOtherGroups stops what has a process group of its own, as
// timeout makes one, but not what made itself a session.
func TestStopReachesOtherGroups(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	pids := filepath.Join(s.home, "pids")
	startProcess(t, c, &spacev1.StartProcessRequest{Id: "a", Command: "timeout 600 sh -c 'echo $$ >> " + pids + "; sleep 600' & setsid sh -c 'echo $$ > " + pids + "-away; exec sleep 600' & wait"})
	read := func(path string) (pid int) {
		waitFor(t, func() bool {
			b, _ := os.ReadFile(path)
			_, err := fmt.Sscan(string(b), &pid)
			return err == nil
		})
		return pid
	}
	inside, away := read(pids), read(pids+"-away")
	defer func() { _ = syscall.Kill(away, syscall.SIGKILL) }()
	if _, err := c.StopProcess(t.Context(), connect.NewRequest(&spacev1.StopProcessRequest{Id: "a"})); err != nil {
		t.Fatal(err)
	}
	if runs(inside) {
		t.Error("a program in a group of its own goes on")
	}
	if !runs(away) {
		t.Error("a program in a session of its own was ended")
	}
}

func TestListProcesses(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	for _, id := range []string{"a", "b", "c"} {
		startProcess(t, c, &spacev1.StartProcessRequest{Id: id, Command: ": " + strings.Repeat(id, 600)})
	}
	res, err := c.ListProcesses(t.Context(), connect.NewRequest(&spacev1.ListProcessesRequest{Ids: []string{"a", "c", "none", "../a"}}))
	if err != nil {
		t.Fatal(err)
	}
	ps := res.Msg.GetProcesses()
	if len(ps) != 2 || ps[0].GetId() != "c" || ps[1].GetId() != "a" || len([]rune(ps[0].GetCommand())) != 501 {
		t.Errorf("listed %v", ps)
	}
}

func TestALongDirectory(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	c, _ := s.start(0)
	dir := filepath.Join(s.home, "many")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range 5001 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%05d", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	res, err := c.ListDirectory(t.Context(), connect.NewRequest(&spacev1.ListDirectoryRequest{Path: "many"}))
	if err != nil || len(res.Msg.GetFiles()) != 5000 || !res.Msg.GetTruncated() || res.Msg.GetFiles()[4999].GetPath() != filepath.Join(dir, "04999") {
		t.Errorf("listed %d files, truncated: %v, %v", len(res.Msg.GetFiles()), res.Msg.GetTruncated(), err)
	}
}
