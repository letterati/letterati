package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

// startWait is how long a command may take to show up as started.
const startWait = 10 * time.Second

// KeepEnded is how long an ended command and its output stay.
const KeepEnded = 7 * 24 * time.Hour

// The list keeps to one message: the newest of the ended, and the start of
// each command.
const (
	maxListed        = 200
	maxListedCommand = 500
)

// chunk is how much of a file or an output goes in one message.
const chunk = 32 * 1024

func invalid(format string, args ...any) error {
	return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(format, args...))
}

func (s *service) StartProcess(ctx context.Context, req *connect.Request[spacev1.StartProcessRequest]) (*connect.Response[spacev1.StartProcessResponse], error) {
	m := req.Msg
	switch {
	case !idPattern.MatchString(m.GetId()):
		return nil, invalid("process id %q", m.GetId())
	case strings.TrimSpace(m.GetCommand()) == "":
		return nil, invalid("the command is empty")
	case strings.ContainsRune(m.GetCommand(), 0):
		return nil, invalid("the command has a NUL in it")
	case strings.ContainsRune(m.GetCaller().GetAgent()+m.GetCaller().GetConversation(), 0):
		return nil, invalid("the caller has a NUL in it")
	}
	dir := s.l.process(m.GetId())
	respond := func() (*connect.Response[spacev1.StartProcessResponse], error) {
		p, err := s.describe(m.GetId())
		if err != nil {
			return nil, err
		}
		return connect.NewResponse(&spacev1.StartProcessResponse{Process: p}), nil
	}
	fresh, err := s.take(spec{
		ID: m.GetId(), Command: m.GetCommand(), Directory: s.path(m.GetDirectory()),
		Input: m.GetInput(), Timeout: m.GetTimeout().AsDuration(), Caller: callerOf(m.GetCaller()), CreatedAt: time.Now(),
	}, m.GetInitialInput(), m.GetTools(), nil)
	if err != nil {
		return nil, err
	}
	if !fresh {
		// The same call again: its first answer was lost on the way.
		if err := s.waitStarted(ctx, dir, nil); err != nil {
			return nil, err
		}
		return respond()
	}
	cmd := exec.Command(self, "supervise", string(dir)) //nolint:gosec,noctx // this very binary; it outlives this call and the daemon
	cmd.Args[0] = programName
	cmd.Env, cmd.Dir = s.env, s.l.home
	cmd.Stderr = s.logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = writeJSON(dir.exit(), exit{Reason: reasonFailed, Error: err.Error(), EndedAt: time.Now()})
		return respond()
	}
	gone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(gone)
	}()
	if err := s.waitStarted(ctx, dir, gone); err != nil {
		return nil, err
	}
	return respond()
}

// newProcess starts the name of a process's directory while it is filled.
const newProcess = ".new-"

// take makes an id's directory with all that is known of its command, whole
// or not at all: whoever dies in the middle leaves the id free. It reports
// whether the id was free. ended is set for a command that will never run.
func (s *service) take(sp spec, first, tools []byte, ended *exit) (bool, error) {
	tmp, err := os.MkdirTemp(s.l.processes(), newProcess+"*")
	if err != nil {
		return false, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	dir := processDir(tmp)
	for path, b := range map[string][]byte{dir.first(): first, dir.tools(): tools} {
		if len(b) == 0 {
			continue
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			return false, err
		}
	}
	if err := writeJSON(dir.spec(), sp); err != nil {
		return false, err
	}
	if ended != nil {
		if err := writeJSON(dir.exit(), *ended); err != nil {
			return false, err
		}
	}
	// A directory never replaces one that has something in it.
	err = os.Rename(tmp, string(s.l.process(sp.ID)))
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	return err == nil, err
}

// waitStarted waits until the supervisor has recorded the command's start
// or its failure, or is gone.
func (s *service) waitStarted(ctx context.Context, dir processDir, gone <-chan struct{}) error {
	deadline := time.After(startWait)
	for {
		for _, f := range []string{dir.state(), dir.exit()} {
			if _, err := os.Stat(f); err == nil {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-gone:
			return nil
		case <-deadline:
			return nil
		case <-time.After(2 * time.Millisecond):
		}
	}
}

// describe reads what is known of a command from its files.
func (s *service) describe(id string) (*spacev1.Process, error) {
	if !idPattern.MatchString(id) {
		return nil, invalid("process id %q", id)
	}
	dir := s.l.process(id)
	var sp spec
	if ok, err := readJSON(dir.spec(), &sp); err != nil {
		return nil, err
	} else if !ok {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no process has the id %s", id))
	}
	p := &spacev1.Process{
		Id: id, Command: sp.Command, Directory: sp.Directory, StartedAt: timestamppb.New(sp.CreatedAt), OutputPath: dir.output(),
	}
	var st state
	started, err := readJSON(dir.state(), &st)
	if err != nil {
		return nil, err
	}
	// The order matters: a command that ends between the two looks leaves
	// its exit record before its supervisor goes.
	running := started && st.Supervisor.alive()
	var e exit
	ended, err := readJSON(dir.exit(), &e)
	if err != nil {
		return nil, err
	}
	// And so its output is measured last: of one that has ended, all of it counts.
	if info, err := os.Stat(dir.output()); err == nil {
		p.OutputBytes = info.Size()
	}
	switch {
	case ended:
		p.State, p.Error, p.EndedAt = states[e.Reason], e.Error, timestamppb.New(e.EndedAt)
		p.ExitCode = int32(e.Code) //nolint:gosec // an exit status fits
	case running, !started && time.Since(sp.CreatedAt) < startWait:
		p.State = spacev1.ProcessState_PROCESS_STATE_RUNNING
	default:
		p.State = spacev1.ProcessState_PROCESS_STATE_LOST
	}
	return p, nil
}

var states = map[string]spacev1.ProcessState{
	reasonExited:      spacev1.ProcessState_PROCESS_STATE_EXITED,
	reasonStopped:     spacev1.ProcessState_PROCESS_STATE_STOPPED,
	reasonTimedOut:    spacev1.ProcessState_PROCESS_STATE_TIMED_OUT,
	reasonInterrupted: spacev1.ProcessState_PROCESS_STATE_LOST,
	reasonFailed:      spacev1.ProcessState_PROCESS_STATE_FAILED,
}

func (s *service) GetProcess(_ context.Context, req *connect.Request[spacev1.GetProcessRequest]) (*connect.Response[spacev1.GetProcessResponse], error) {
	p, err := s.describe(req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&spacev1.GetProcessResponse{Process: p}), nil
}

// waitPause is the longest between two looks at a command somebody waits for.
const waitPause = time.Second

func (s *service) WaitProcess(ctx context.Context, req *connect.Request[spacev1.WaitProcessRequest]) (*connect.Response[spacev1.WaitProcessResponse], error) {
	// The command belongs to its supervisor, not to this daemon, so there is
	// nothing to wait on: look at its files, less often the longer it takes.
	pause := 10 * time.Millisecond
	for {
		p, err := s.describe(req.Msg.GetId())
		if err != nil {
			return nil, err
		}
		if p.GetState() != spacev1.ProcessState_PROCESS_STATE_RUNNING {
			return connect.NewResponse(&spacev1.WaitProcessResponse{Process: p}), nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pause):
		}
		pause = min(pause*5/4, waitPause)
	}
}

func (s *service) ListProcesses(_ context.Context, req *connect.Request[spacev1.ListProcessesRequest]) (*connect.Response[spacev1.ListProcessesResponse], error) {
	var all []*spacev1.Process
	for _, id := range req.Msg.GetIds() {
		// One broken record must not hide the others.
		if p, err := s.describe(id); err == nil {
			all = append(all, p)
		}
	}
	slices.SortFunc(all, func(a, b *spacev1.Process) int {
		return b.GetStartedAt().AsTime().Compare(a.GetStartedAt().AsTime())
	})
	res, ended := &spacev1.ListProcessesResponse{}, 0
	for _, p := range all {
		if p.GetState() != spacev1.ProcessState_PROCESS_STATE_RUNNING {
			if ended++; ended > maxListed {
				continue
			}
		}
		// A command can be a whole script; GetProcess has all of it.
		if r := []rune(p.GetCommand()); len(r) > maxListedCommand {
			p.Command = string(r[:maxListedCommand]) + "…"
		}
		res.Processes = append(res.Processes, p)
	}
	return connect.NewResponse(res), nil
}

// prune removes what has been there for long: files that were sent, and commands
// that ended, with their output and what was left of starts that broke off.
func (s *service) prune() {
	s.pruneGiven()
	s.pruneEvents()
	s.pruneTerminals()
	dirs, err := os.ReadDir(s.l.processes())
	if err != nil {
		s.log.Error("list processes", "err", err)
		return
	}
	for _, d := range dirs {
		if strings.HasPrefix(d.Name(), newProcess) {
			if info, err := d.Info(); err == nil && time.Since(info.ModTime()) > time.Hour {
				_ = os.RemoveAll(filepath.Join(s.l.processes(), d.Name()))
			}
			continue
		}
		p, err := s.describe(d.Name())
		if err != nil {
			continue
		}
		at := p.GetStartedAt()
		if p.GetEndedAt() != nil {
			at = p.GetEndedAt()
		}
		if p.GetState() == spacev1.ProcessState_PROCESS_STATE_RUNNING || time.Since(at.AsTime()) < KeepEnded {
			continue
		}
		if err := os.RemoveAll(string(s.l.process(p.GetId()))); err != nil {
			s.log.Error("remove an old process", "id", p.GetId(), "err", err)
		}
	}
}

func (s *service) pruneGiven() {
	dir, err := os.OpenRoot(s.l.given())
	if err != nil {
		s.log.Error("list the files that were sent", "err", err)
		return
	}
	defer func() { _ = dir.Close() }()
	err = fs.WalkDir(dir.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if info, err := d.Info(); err == nil && !d.IsDir() && time.Since(info.ModTime()) > KeepGiven {
			// Its directory goes with it, if that was all.
			for ; path != "." && dir.Remove(path) == nil; path = filepath.Dir(path) {
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.log.Error("remove files that were sent long ago", "err", err)
	}
}

func (s *service) FollowOutput(ctx context.Context, req *connect.Request[spacev1.FollowOutputRequest], stream *connect.ServerStream[spacev1.FollowOutputResponse]) error {
	id := req.Msg.GetId()
	if _, err := s.describe(id); err != nil {
		return err
	}
	offset := req.Msg.GetOffset()
	var f *os.File
	defer func() {
		if f != nil {
			_ = f.Close()
		}
	}()
	buf := make([]byte, chunk)
	wait := 10 * time.Millisecond
	for {
		// Look at the process before reading: what it wrote before it ended
		// is then in this read.
		p, err := s.describe(id)
		if err != nil {
			return err
		}
		if f == nil {
			// Whoever follows may be here before the supervisor has made the file,
			// when the one who started the command went away. One that failed to
			// start may never have it.
			if f, err = openOutput(s.l.process(id), &offset); err != nil {
				return err
			}
		}
		sent := false
		for f != nil {
			n, err := f.ReadAt(buf, offset)
			if n > 0 {
				if err := stream.Send(&spacev1.FollowOutputResponse{Data: buf[:n]}); err != nil {
					return err
				}
				offset += int64(n)
				sent = true
			}
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return err
			}
			if !req.Msg.GetFollow() && offset >= p.GetOutputBytes() {
				break // a busy command could otherwise keep this going
			}
		}
		if !req.Msg.GetFollow() || p.GetState() != spacev1.ProcessState_PROCESS_STATE_RUNNING {
			return stream.Send(&spacev1.FollowOutputResponse{Process: p})
		}
		if sent {
			wait = 10 * time.Millisecond
		} else {
			wait = min(wait*2, 200*time.Millisecond)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// openOutput opens an output where there is one already, else it returns nil. An
// offset that counts from the end becomes one from the beginning.
func openOutput(dir processDir, offset *int64) (*os.File, error) {
	f, err := os.Open(dir.output())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if *offset < 0 {
		size, err := f.Seek(0, io.SeekEnd)
		if err != nil {
			_ = f.Close()
			return nil, err
		}
		*offset = max(0, size+*offset)
	}
	return f, nil
}

func (s *service) WriteInput(ctx context.Context, req *connect.Request[spacev1.WriteInputRequest]) (*connect.Response[spacev1.WriteInputResponse], error) {
	p, err := s.describe(req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	closed := func(why string) error {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New(why))
	}
	if p.GetState() != spacev1.ProcessState_PROCESS_STATE_RUNNING {
		return nil, closed("the process has ended and takes no input")
	}
	dir := s.l.process(p.GetId())
	if data := req.Msg.GetData(); len(data) > 0 {
		f, err := os.OpenFile(dir.input(), os.O_WRONLY|syscall.O_NONBLOCK, 0)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return nil, closed("the process was started without an open input")
		case errors.Is(err, syscall.ENXIO):
			return nil, closed("the process reads no more input")
		case err != nil:
			return nil, err
		}
		defer func() { _ = f.Close() }()
		// A command that does not read blocks the pipe once it is full.
		defer context.AfterFunc(ctx, func() { _ = f.SetWriteDeadline(time.Unix(1, 0)) })()
		if _, err := f.Write(data); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if errors.Is(err, syscall.EPIPE) {
				return nil, closed("the process reads no more input")
			}
			return nil, err
		}
	}
	if req.Msg.GetClose() {
		var st state
		if ok, err := readJSON(dir.state(), &st); err != nil {
			return nil, err
		} else if ok && st.Supervisor.alive() {
			if err := syscall.Kill(st.Supervisor.PID, syscall.SIGUSR1); err != nil && !errors.Is(err, syscall.ESRCH) {
				return nil, err
			}
		}
	}
	return connect.NewResponse(&spacev1.WriteInputResponse{}), nil
}

var errStillRuns = connect.NewError(connect.CodeDeadlineExceeded, errors.New("something of the process still runs"))

func (s *service) StopProcess(ctx context.Context, req *connect.Request[spacev1.StopProcessRequest]) (*connect.Response[spacev1.StopProcessResponse], error) {
	id := req.Msg.GetId()
	p, err := s.describe(id)
	if connect.CodeOf(err) == connect.CodeNotFound {
		// Its start may still be on the way here: from now on it comes too
		// late. If it came first, the id is known now.
		now := time.Now()
		if _, err := s.take(spec{ID: id, CreatedAt: now}, nil, nil, &exit{Reason: reasonStopped, EndedAt: now}); err != nil {
			return nil, err
		}
		p, err = s.describe(id)
	}
	if err != nil {
		return nil, err
	}
	dir := s.l.process(id)
	if p.GetState() == spacev1.ProcessState_PROCESS_STATE_RUNNING {
		// First of all, for a supervisor that comes up only later.
		if err := os.WriteFile(dir.stop(), nil, 0o600); err != nil {
			return nil, err
		}
		if err := s.waitStarted(ctx, dir, nil); err != nil {
			return nil, err
		}
		if p, err = s.describe(id); err != nil {
			return nil, err
		}
	}
	var st state
	if _, err := readJSON(dir.state(), &st); err != nil {
		return nil, err
	}
	if p.GetState() == spacev1.ProcessState_PROCESS_STATE_RUNNING {
		// Without a supervisor there is nobody to signal, and pid 0 would
		// mean this daemon's own group.
		if st.Supervisor.alive() {
			if err := syscall.Kill(st.Supervisor.PID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
				return nil, err
			}
		}
		if p, err = s.waitEnded(ctx, id); err != nil {
			return nil, err
		}
	}
	// The supervisor was killed, but the command may live on.
	if p.GetState() == spacev1.ProcessState_PROCESS_STATE_LOST && st.Command.alive() {
		if !(&running{session: st.Command.PID}).end() {
			return nil, errStillRuns
		}
	}
	return connect.NewResponse(&spacev1.StopProcessResponse{Process: p}), nil
}

// waitEnded waits for a stopped command's end to be recorded.
func (s *service) waitEnded(ctx context.Context, id string) (*spacev1.Process, error) {
	deadline := time.After(grace + killWait + 3*time.Second)
	for {
		p, err := s.describe(id)
		if err != nil || p.GetState() != spacev1.ProcessState_PROCESS_STATE_RUNNING {
			return p, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline:
			return nil, errStillRuns
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// path makes a path absolute: "~/" and relative paths start at the home
// directory.
func (s *service) path(p string) string {
	if p == "" || p == "~" {
		return s.l.home
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		p = rest
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(s.l.home, p)
	}
	return filepath.Clean(p)
}
