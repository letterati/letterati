package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"connectrpc.com/connect"

	"github.com/letterati/letterati/rpc/letterati/space/mcp/v1/mcpv1connect"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
	"github.com/letterati/letterati/rpc/letterati/space/v1/spacev1connect"
)

// Started is what `start` prints, as JSON: where the daemon listens and
// which one it is.
type Started struct {
	Socket  string `json:"socket"`
	Version string `json:"version"`
}

// Main runs the command line, with the name it was called by, and returns the exit
// status.
func Main(args []string) int {
	if len(args) == 0 {
		return exitNotDone
	}
	if filepath.Base(args[0]) == Command {
		return command(args[1:], os.Stdin, os.Stdout, os.Stderr)
	}
	args = args[1:]
	err := errors.New("usage: letterati-spaced start | serve | join | supervise <directory> | terminal <directory> | mcp <directory>")
	switch {
	case len(args) == 1 && args[0] == "start":
		var st Started
		if st, err = start(); err == nil {
			err = json.NewEncoder(os.Stdout).Encode(st)
		}
	case len(args) == 1 && args[0] == "serve":
		err = serve()
	case len(args) == 1 && args[0] == "join":
		err = join(os.Stdin, os.Stdout)
	case len(args) == 2 && args[0] == "supervise":
		err = supervise(processDir(args[1]))
	case len(args) == 2 && args[0] == "terminal":
		err = holdTerminal(terminalDir(args[1]))
	case len(args) == 2 && args[0] == "mcp":
		err = serveMCP(processDir(args[1]), os.Stdin, os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// lastWords is how long join goes on once nobody says anything any more.
const lastWords = 2 * time.Second

// join connects its input and output to the daemon, for a way in that can only
// run a program there. It ends when the daemon hangs up, and soon after its
// input has: whoever was at the other end may be gone without a word, and it
// must not stay behind.
func join(in io.Reader, out io.Writer) error {
	l, err := newLayout()
	if err != nil {
		return err
	}
	conn, err := net.Dial("unix", l.socket()) //nolint:noctx // on this machine
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	over := make(chan error, 1)
	go func() {
		_, err := io.Copy(out, conn)
		over <- err
	}()
	go func() {
		_, _ = io.Copy(conn, in)
		_ = conn.(*net.UnixConn).CloseWrite()
		time.Sleep(lastWords)
		over <- nil
	}()
	return <-over
}

// daemonRecord says which daemon holds the lock.
type daemonRecord struct {
	PID     int    `json:"pid"`
	Version string `json:"version"`
}

// start makes sure a daemon of this version runs and answers. It replaces
// one of another version, or one that does not answer; the commands that run
// go on, since they belong to their supervisors.
func start() (Started, error) {
	l, err := newLayout()
	if err != nil {
		return Started{}, err
	}
	if err := l.make(); err != nil {
		return Started{}, err
	}
	// Two cores, or one that reconnects fast, take turns.
	turn, err := lock(l.startLock(), 30*time.Second)
	if err != nil {
		return Started{}, fmt.Errorf("another start is under way: %w", err)
	}
	defer func() { _ = turn.Close() }()

	v, err := version()
	if err != nil {
		return Started{}, err
	}
	st := Started{Socket: l.socket(), Version: v}
	if f, err := lock(l.daemonLock(), 0); err == nil {
		_ = f.Close() // nobody runs
	} else {
		var old daemonRecord
		if _, err := readJSON(l.daemonRecord(), &old); err == nil && old.Version == v && answers(l.socket()) == nil {
			return st, linkPrograms(l)
		}
		if err := replace(l, old); err != nil {
			return Started{}, err
		}
	}

	logFile, err := os.OpenFile(l.log(), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return Started{}, err
	}
	defer func() { _ = logFile.Close() }()
	cmd := exec.Command(self, "serve") //nolint:noctx // it outlives this command
	cmd.Args[0] = programName
	cmd.Dir, cmd.Env = l.home, environment(os.Environ())
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return Started{}, err
	}
	gone := make(chan error, 1)
	go func() { gone <- cmd.Wait() }()
	deadline := time.After(15 * time.Second)
	for {
		err := answers(l.socket())
		if err == nil {
			break
		}
		select {
		case werr := <-gone:
			out, _ := os.ReadFile(l.log())
			return Started{}, fmt.Errorf("the daemon stopped: %w: %s", errors.Join(werr, err), strings.TrimSpace(string(out)))
		case <-deadline:
			return Started{}, fmt.Errorf("the daemon does not answer: %w", err)
		case <-time.After(20 * time.Millisecond):
		}
	}
	if err := linkPrograms(l); err != nil {
		return Started{}, err
	}
	removeOthers(l)
	return st, nil
}

// replace ends the daemon that holds the lock.
func replace(l layout, old daemonRecord) error {
	if old.PID <= 1 {
		return errors.New("a daemon runs, but its record is missing")
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		_ = syscall.Kill(old.PID, sig)
		if f, err := lock(l.daemonLock(), 5*time.Second); err == nil {
			return f.Close()
		}
	}
	return fmt.Errorf("the old daemon (pid %d) does not stop", old.PID)
}

// installed is the name of this binary's file, when it is one of those the core
// has put there.
func installed(l layout) (name string, ok bool) {
	me, err := os.Executable()
	if err != nil {
		return "", false
	}
	// The home directory may be behind a link, and me is not.
	bin, err := filepath.EvalSymlinks(l.bin())
	return filepath.Base(me), err == nil && filepath.Dir(me) == bin
}

// linkPrograms has the links lead to this binary, whatever they led to before.
// They are never missing meanwhile.
func linkPrograms(l layout) error {
	me, ok := installed(l)
	if !ok {
		return nil
	}
	for _, link := range []string{l.program(), l.command()} {
		if to, err := os.Readlink(link); err == nil && to == me {
			continue
		}
		tmp := link + ".tmp"
		if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Symlink(me, tmp); err != nil {
			return err
		}
		if err := os.Rename(tmp, link); err != nil {
			return err
		}
	}
	return nil
}

// removeOthers deletes the installed daemons of other versions. A command
// supervised by one goes on: a running program keeps its file.
func removeOthers(l layout) {
	me, ok := installed(l)
	if !ok {
		return
	}
	files, _ := filepath.Glob(filepath.Join(l.bin(), BinaryPrefix+"*"))
	for _, f := range files {
		if filepath.Base(f) != me {
			_ = os.Remove(f)
		}
	}
}

// lock takes a file lock, waiting at most for wait. The lock ends with the
// file, or with the process.
func lock(path string, wait time.Duration) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // the daemon's own files
	if err != nil {
		return nil, err
	}
	for deadline := time.Now().Add(wait); ; time.Sleep(20 * time.Millisecond) {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) || !time.Now().Before(deadline) {
			_ = f.Close()
			return nil, err
		}
	}
}

// answers asks the daemon behind the socket for its status.
func answers(socket string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	t := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer t.CloseIdleConnections()
	_, err := spacev1connect.NewDaemonServiceClient(&http.Client{Transport: t}, "http://space").
		GetStatus(ctx, connect.NewRequest(&spacev1.GetStatusRequest{}))
	return err
}

// environment is what commands start with: the login's, without what says
// where the login came from. That connection is gone when they look. Nor does it
// say which agent runs them, should one have started the daemon itself.
func environment(env []string) []string {
	var out []string
	for _, kv := range env {
		if !strings.HasPrefix(kv, "SSH_") && !strings.HasPrefix(kv, callerVariables) {
			out = append(out, kv)
		}
	}
	return out
}

// service implements DaemonService and CallService.
type service struct {
	l       layout
	env     []string
	version string
	log     *slog.Logger
	logFile *os.File
	calls   *calls
	// opening is held while a terminal is opened or ended.
	opening sync.Mutex

	mu        sync.Mutex
	admin     bool
	adminRead time.Time
}

// answersOut is how long the answers of the calls that ended last have to
// reach who asked, as the daemon stops.
const answersOut = 200 * time.Millisecond

// serve is the daemon.
func serve() error {
	l, err := newLayout()
	if err != nil {
		return err
	}
	if err := l.make(); err != nil {
		return err
	}
	held, err := lock(l.daemonLock(), 0)
	if err != nil {
		return fmt.Errorf("another daemon runs: %w", err)
	}
	defer func() { _ = held.Close() }()
	v, err := version()
	if err != nil {
		return err
	}
	if err := writeJSON(l.daemonRecord(), daemonRecord{PID: os.Getpid(), Version: v}); err != nil {
		return err
	}
	s := &service{l: l, env: environment(os.Environ()), version: v, log: slog.New(slog.NewTextHandler(os.Stderr, nil)), logFile: os.Stderr, calls: newCalls()}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	// The lock is held, so a socket that is there belongs to nobody.
	if err := os.Remove(l.socket()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ln, err := net.Listen("unix", l.socket()) //nolint:noctx // closed by the server
	if err != nil {
		return err
	}
	if err := os.Chmod(l.socket(), 0o600); err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.Handle(spacev1connect.NewDaemonServiceHandler(s, connect.WithReadMaxBytes(4<<20)))
	mux.Handle(mcpv1connect.NewCallServiceHandler(s, connect.WithReadMaxBytes(MaxArguments+4<<10)))
	// HTTP/2 without TLS: the core's connection is already private, and one
	// stream carries every call.
	protocols := &http.Protocols{}
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	srv := &http.Server{Handler: forwarder(mux), Protocols: protocols, ReadHeaderTimeout: 10 * time.Second}

	// Caught, not ignored: every command would inherit an ignored signal.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGHUP)
	go func() {
		for {
			s.prune()
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Hour):
			}
		}
	}()
	stopped := make(chan struct{})
	context.AfterFunc(ctx, func() {
		defer close(stopped)
		// The core's streams never end by themselves.
		out, cancel := context.WithTimeout(context.Background(), answersOut)
		defer cancel()
		_ = srv.Shutdown(out)
		_ = srv.Close()
	})
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-stopped
	return nil
}

func (s *service) GetStatus(ctx context.Context, _ *connect.Request[spacev1.GetStatusRequest]) (*connect.Response[spacev1.GetStatusResponse], error) {
	res := &spacev1.GetStatusResponse{Version: s.version, Os: osName(), Arch: runtime.GOARCH, Home: s.l.home, Administrator: s.administrator(ctx), TerminalsIdle: s.terminalsIdle()}
	res.Hostname, _ = os.Hostname()
	// Without it the daemon still answers: GetStatus is how the core knows
	// it is there.
	if id, err := s.l.spaceID(); err == nil {
		res.SpaceId = id
	} else {
		s.log.Warn("space id", "err", err)
	}
	if u, err := user.Current(); err == nil {
		res.User = u.Username
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(s.l.home, &fs); err == nil {
		size := uint64(fs.Bsize) //nolint:gosec // a block size is positive
		res.DiskFreeBytes, res.DiskTotalBytes = fs.Bavail*size, fs.Blocks*size
	}
	return connect.NewResponse(res), nil
}

// osName is the distribution's own name, such as "Debian GNU/Linux 13
// (trixie)".
func osName() string {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return runtime.GOOS
	}
	for line := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "PRETTY_NAME="); ok {
			return strings.Trim(v, `"'`)
		}
	}
	return runtime.GOOS
}

// administrator asks sudo at most once in ten minutes: on a machine where it
// may not, every question ends up in the system's log.
func (s *service) administrator(ctx context.Context) bool {
	if os.Geteuid() == 0 {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.adminRead) > 10*time.Minute {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		s.admin = exec.CommandContext(ctx, "sudo", "-n", "true").Run() == nil
		s.adminRead = time.Now()
	}
	return s.admin
}
