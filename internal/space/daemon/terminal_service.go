package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

const (
	// terminalAnswers is how long a terminal has to answer, or to end.
	terminalAnswers = 5 * time.Second
	// keepTerminalEnded is how long an id stays taken after EndTerminals: whoever was
	// still about to open it has given up by then.
	keepTerminalEnded = 24 * time.Hour
)

// terminal is one terminal's directory. The id has passed idPattern.
func (l layout) terminal(id string) terminalDir {
	return terminalDir(filepath.Join(l.terminals(), id))
}

func there(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// terminalState says what became of a terminal; nothing for one that never began, or
// that EndTerminals has ended. One whose process hangs still runs.
func terminalState(dir terminalDir) (spacev1.TerminalState, error) {
	const none = spacev1.TerminalState_TERMINAL_STATE_UNSPECIFIED
	if ended, err := there(dir.ended()); err != nil || ended {
		return none, err
	}
	var h holder
	if ok, err := readJSON(dir.state(), &h); err != nil || !ok {
		return none, err
	}
	// The order matters: it says that it is over before it goes.
	runs := h.alive()
	if over, err := there(dir.exited()); err != nil {
		return none, err
	} else if over {
		return spacev1.TerminalState_TERMINAL_STATE_EXITED, nil
	}
	if runs {
		return spacev1.TerminalState_TERMINAL_STATE_RUNNING, nil
	}
	now, err := identify(os.Getpid())
	if err != nil {
		return none, err
	}
	if now.BootID != h.BootID || initStart() != h.Init {
		return spacev1.TerminalState_TERMINAL_STATE_RESTARTED, nil
	}
	return spacev1.TerminalState_TERMINAL_STATE_LOST, nil
}

func (s *service) describeTerminal(id string) (*spacev1.Terminal, error) {
	dir := s.l.terminal(id)
	state, err := terminalState(dir)
	if err != nil || state == spacev1.TerminalState_TERMINAL_STATE_UNSPECIFIED {
		return nil, err
	}
	var sp terminalSpec
	if _, err := readJSON(dir.spec(), &sp); err != nil {
		return nil, err
	}
	t := &spacev1.Terminal{Id: id, State: state, Directory: sp.Directory}
	if state == spacev1.TerminalState_TERMINAL_STATE_RUNNING {
		t.Now = shellIn(dir)
	}
	return t, nil
}

// shellIn is the directory that the shell of a terminal which runs is in; nothing for one
// that was removed, or that cannot be told.
func shellIn(dir terminalDir) []byte {
	var h holder
	if ok, err := readJSON(dir.state(), &h); err != nil || !ok || h.Shell == 0 {
		return nil
	}
	at, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", h.Shell))
	if err != nil {
		return nil
	}
	// Of one that was removed the link says so behind its name.
	if info, err := os.Stat(at); err != nil || !info.IsDir() {
		return nil
	}
	return []byte(at)
}

func (s *service) OpenTerminal(ctx context.Context, req *connect.Request[spacev1.OpenTerminalRequest]) (*connect.Response[spacev1.OpenTerminalResponse], error) {
	m := req.Msg
	if !idPattern.MatchString(m.GetId()) {
		return nil, invalid("terminal id %q", m.GetId())
	}
	dir := s.l.terminal(m.GetId())
	s.opening.Lock()
	defer s.opening.Unlock()
	respond := func(started bool) (*connect.Response[spacev1.OpenTerminalResponse], error) {
		t, err := s.describeTerminal(m.GetId())
		if err != nil {
			return nil, err
		}
		if t == nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the terminal was ended"))
		}
		return connect.NewResponse(&spacev1.OpenTerminalResponse{Terminal: t, Started: started}), nil
	}
	ended, err := there(dir.ended())
	if err != nil {
		return nil, err
	}
	state, err := terminalState(dir)
	if err != nil {
		return nil, err
	}
	if ended || state == spacev1.TerminalState_TERMINAL_STATE_RUNNING {
		return respond(false)
	}
	var before terminalSpec
	if _, err := readJSON(dir.spec(), &before); err != nil {
		return nil, err
	}
	dirs := append([][]byte{before.Directory}, m.GetDirectories()...)
	if err := errors.Join(os.RemoveAll(string(dir)), os.MkdirAll(string(dir), 0o700)); err != nil {
		return nil, err
	}
	sp := terminalSpec{Directory: s.startIn(dirs), Cols: sizeOr(m.GetColumns(), 80), Rows: sizeOr(m.GetRows(), 24), Command: m.GetCommand()}
	if err := writeJSON(dir.spec(), sp); err != nil {
		return nil, err
	}
	cmd := exec.Command(self, "terminal", string(dir)) //nolint:gosec,noctx // this very binary; it outlives this call and the daemon
	cmd.Args[0] = programName
	cmd.Env, cmd.Dir, cmd.Stderr = s.env, s.l.home, s.logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	gone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(gone)
	}()
	deadline := time.After(startWait)
	for {
		if ok, err := there(dir.state()); err != nil {
			return nil, err
		} else if ok {
			return respond(true)
		}
		select {
		case <-gone:
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the terminal could not be started"))
		case <-deadline:
			_ = cmd.Process.Kill()
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the terminal did not start in time"))
		case <-ctx.Done():
			// It starts all the same; the next call finds it.
			return nil, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func sizeOr(n uint32, or uint16) uint16 {
	if n < minSize || n > maxSize {
		return or
	}
	return uint16(n)
}

// startIn is the first of the directories that is one, and home when none is.
func (s *service) startIn(dirs [][]byte) []byte {
	for _, d := range dirs {
		if len(d) == 0 {
			continue
		}
		at := s.path(string(d))
		if info, err := os.Stat(at); err == nil && info.IsDir() {
			return []byte(filepath.Clean(at))
		}
	}
	return []byte(s.l.home)
}

func (s *service) terminalIDs() ([]string, error) {
	entries, err := os.ReadDir(s.l.terminals())
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if idPattern.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

func (s *service) ListTerminals(_ context.Context, _ *connect.Request[spacev1.ListTerminalsRequest]) (*connect.Response[spacev1.ListTerminalsResponse], error) {
	ids, err := s.terminalIDs()
	if err != nil {
		return nil, err
	}
	res := &spacev1.ListTerminalsResponse{}
	for _, id := range ids {
		// One broken record must not hide the others.
		if t, err := s.describeTerminal(id); err == nil && t != nil {
			res.Terminals = append(res.Terminals, t)
		}
	}
	return connect.NewResponse(res), nil
}

// terminalsIdle is how long ago something was last typed or shown in one that runs.
func (s *service) terminalsIdle() *durationpb.Duration {
	ids, err := s.terminalIDs()
	if err != nil {
		return nil
	}
	var last time.Time
	for _, id := range ids {
		dir := s.l.terminal(id)
		if state, err := terminalState(dir); err != nil || state != spacev1.TerminalState_TERMINAL_STATE_RUNNING {
			continue
		}
		if info, err := os.Stat(dir.used()); err == nil && info.ModTime().After(last) {
			last = info.ModTime()
		}
	}
	if last.IsZero() {
		return nil
	}
	return durationpb.New(max(time.Since(last), 0))
}

// pruneTerminals frees the ids of those that were ended long ago.
func (s *service) pruneTerminals() {
	ids, err := s.terminalIDs()
	if err != nil {
		s.log.Error("list the terminals", "err", err)
		return
	}
	for _, id := range ids {
		dir := s.l.terminal(id)
		if info, err := os.Stat(dir.ended()); err == nil && time.Since(info.ModTime()) > keepTerminalEnded {
			if err := os.RemoveAll(string(dir)); err != nil {
				s.log.Error("remove what is left of a terminal", "id", id, "err", err)
			}
		}
	}
}

// askTerminal sends a terminal a request. The caller reads the answer and closes the
// connection.
func askTerminal(dir terminalDir, q terminalAsks) (net.Conn, error) {
	var c net.Conn
	err := dir.atSocket(func(name string) (err error) {
		c, err = net.DialTimeout("unix", name, terminalAnswers) //nolint:noctx // on this machine, and bounded
		return err
	})
	if err != nil {
		return nil, err
	}
	line, err := json.Marshal(q)
	if err == nil {
		_ = c.SetDeadline(time.Now().Add(terminalAnswers))
		_, err = c.Write(append(line, '\n'))
	}
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// tellTerminal sends a request with one answer.
func (s *service) tellTerminal(id string, q terminalAsks) error {
	if !idPattern.MatchString(id) {
		return invalid("terminal id %q", id)
	}
	dir := s.l.terminal(id)
	c, err := askTerminal(dir, q)
	if err != nil {
		if state, err := terminalState(dir); err == nil && state != spacev1.TerminalState_TERMINAL_STATE_RUNNING {
			return connect.NewError(connect.CodeAborted, errTerminalOver)
		}
		return connect.NewError(connect.CodeUnavailable, err)
	}
	defer func() { _ = c.Close() }()
	var a terminalAnswer
	if err := json.NewDecoder(c).Decode(&a); err != nil {
		return connect.NewError(connect.CodeUnavailable, err)
	}
	switch a.Error {
	case "":
		return nil
	case errTerminalTaken.Error(), errTerminalOver.Error():
		return connect.NewError(connect.CodeAborted, errors.New(a.Error))
	case errTerminalStuck.Error():
		return connect.NewError(connect.CodeResourceExhausted, errTerminalStuck)
	}
	return connect.NewError(connect.CodeFailedPrecondition, errors.New(a.Error))
}

func (s *service) WriteTerminal(_ context.Context, req *connect.Request[spacev1.WriteTerminalRequest]) (*connect.Response[spacev1.WriteTerminalResponse], error) {
	m := req.Msg
	if err := s.tellTerminal(m.GetId(), terminalAsks{Op: opInput, Page: m.GetPage(), Stream: m.GetStream(), Sequence: m.GetNumber(), Data: m.GetData()}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&spacev1.WriteTerminalResponse{}), nil
}

func (s *service) ResizeTerminal(_ context.Context, req *connect.Request[spacev1.ResizeTerminalRequest]) (*connect.Response[spacev1.ResizeTerminalResponse], error) {
	m := req.Msg
	if m.GetColumns() > maxSize || m.GetRows() > maxSize {
		return nil, invalid("a terminal of %d by %d", m.GetColumns(), m.GetRows())
	}
	err := s.tellTerminal(m.GetId(), terminalAsks{
		Op: opResize, Page: m.GetPage(), Stream: m.GetStream(), Cols: uint16(m.GetColumns()), Rows: uint16(m.GetRows()), Redraw: m.GetRedraw(), //nolint:gosec // within maxSize
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&spacev1.ResizeTerminalResponse{}), nil
}

func (s *service) SetTerminalPresence(_ context.Context, req *connect.Request[spacev1.SetTerminalPresenceRequest]) (*connect.Response[spacev1.SetTerminalPresenceResponse], error) {
	m := req.Msg
	if err := s.tellTerminal(m.GetId(), terminalAsks{Op: opPresence, Page: m.GetPage(), Stream: m.GetStream(), Present: m.GetPresent()}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&spacev1.SetTerminalPresenceResponse{}), nil
}

func (s *service) FollowTerminal(ctx context.Context, req *connect.Request[spacev1.FollowTerminalRequest], stream *connect.ServerStream[spacev1.FollowTerminalResponse]) error {
	m := req.Msg
	if !idPattern.MatchString(m.GetId()) {
		return invalid("terminal id %q", m.GetId())
	}
	dir := s.l.terminal(m.GetId())
	over := func(state spacev1.TerminalState) error {
		if state == spacev1.TerminalState_TERMINAL_STATE_UNSPECIFIED {
			return connect.NewError(connect.CodeNotFound, fmt.Errorf("no terminal has the id %s", m.GetId()))
		}
		return stream.Send(&spacev1.FollowTerminalResponse{Event: &spacev1.FollowTerminalResponse_Over{Over: state}})
	}
	state, err := terminalState(dir)
	if err != nil {
		return err
	}
	if state != spacev1.TerminalState_TERMINAL_STATE_RUNNING {
		return over(state)
	}
	c, err := askTerminal(dir, terminalAsks{Op: opFollow, Page: m.GetPage(), Stream: m.GetStream(), Count: m.GetCount(), Take: m.GetTake(), Offset: m.GetOffset()})
	if err != nil {
		return connect.NewError(connect.CodeUnavailable, err)
	}
	defer func() { _ = c.Close() }()
	defer context.AfterFunc(ctx, func() { _ = c.Close() })()
	dec := json.NewDecoder(bufio.NewReader(c))
	for {
		var a terminalAnswer
		// It speaks every second.
		_ = c.SetReadDeadline(time.Now().Add(terminalAnswers))
		if err := dec.Decode(&a); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Gone without a word, or hanging.
			if state, err := terminalState(dir); err == nil && state != spacev1.TerminalState_TERMINAL_STATE_RUNNING {
				return over(state)
			}
			return connect.NewError(connect.CodeUnavailable, err)
		}
		res := &spacev1.FollowTerminalResponse{}
		switch {
		case a.Error != "":
			return connect.NewError(connect.CodeFailedPrecondition, errors.New(a.Error))
		case a.Attached:
			res.Event = &spacev1.FollowTerminalResponse_Away{Away: durationpb.New(time.Duration(a.AwayMS) * time.Millisecond)}
		case a.InUse:
			return stream.Send(&spacev1.FollowTerminalResponse{Event: &spacev1.FollowTerminalResponse_InUse{InUse: true}})
		case a.Over:
			return over(spacev1.TerminalState_TERMINAL_STATE_EXITED)
		case a.Caught:
			res.Event = &spacev1.FollowTerminalResponse_CaughtUp{CaughtUp: true}
		case a.Beat:
			res.Event = &spacev1.FollowTerminalResponse_Heartbeat{Heartbeat: true}
		default:
			res.Event = &spacev1.FollowTerminalResponse_Output{Output: &spacev1.TerminalOutput{
				Data: a.Data, Reset_: a.Reset, Columns: uint32(a.Cols), Rows: uint32(a.Rows), End: a.End,
			}}
		}
		if err := stream.Send(res); err != nil {
			return err
		}
	}
}

func (s *service) EndTerminals(ctx context.Context, req *connect.Request[spacev1.EndTerminalsRequest]) (*connect.Response[spacev1.EndTerminalsResponse], error) {
	for _, id := range req.Msg.GetIds() {
		if !idPattern.MatchString(id) {
			return nil, invalid("terminal id %q", id)
		}
	}
	// One that is being opened is ended too.
	s.opening.Lock()
	defer s.opening.Unlock()
	for _, id := range req.Msg.GetIds() {
		if err := endTerminal(ctx, s.l.terminal(id)); err != nil {
			return nil, err
		}
	}
	return connect.NewResponse(&spacev1.EndTerminalsResponse{}), nil
}

func endTerminal(ctx context.Context, dir terminalDir) error {
	state, err := terminalState(dir)
	if err != nil {
		return err
	}
	if state == spacev1.TerminalState_TERMINAL_STATE_RUNNING {
		if c, err := askTerminal(dir, terminalAsks{Op: opEnd}); err == nil {
			var a terminalAnswer
			err = json.NewDecoder(c).Decode(&a)
			_ = c.Close()
			if err == nil && a.Error != "" {
				return connect.NewError(connect.CodeFailedPrecondition, errors.New(a.Error))
			}
		}
		for deadline := time.Now().Add(2 * terminalAnswers); state == spacev1.TerminalState_TERMINAL_STATE_RUNNING; {
			if time.Now().After(deadline) {
				return connect.NewError(connect.CodeFailedPrecondition, errors.New("the terminal did not end"))
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
			if state, err = terminalState(dir); err != nil {
				return err
			}
		}
	}
	if err := os.MkdirAll(string(dir), 0o700); err != nil {
		return err
	}
	// The mark first: at no moment may one begin here again.
	if err := os.WriteFile(dir.ended(), nil, 0o600); err != nil {
		return err
	}
	return errors.Join(remove(dir.socket()), remove(dir.state()), remove(dir.spec()), remove(dir.exited()), remove(dir.used()))
}

func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
