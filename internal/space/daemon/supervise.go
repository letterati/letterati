package daemon

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// grace is how long a stopped command has between SIGTERM and SIGKILL.
	grace = 5 * time.Second
	// killWait is how long what was killed may take to be gone.
	killWait = 2 * time.Second
)

// spec is what to run.
type spec struct {
	ID        string        `json:"id"`
	Command   string        `json:"command"`
	Directory string        `json:"directory"`
	Input     bool          `json:"input,omitempty"`
	Timeout   time.Duration `json:"timeout,omitempty"`
	// Caller is set for a command of an agent's.
	Caller    *caller   `json:"caller,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// state is written once the command runs and the supervisor takes signals.
type state struct {
	Supervisor identity  `json:"supervisor"`
	Command    identity  `json:"command"`
	StartedAt  time.Time `json:"started_at"`
}

// exit is how the command ended.
type exit struct {
	Reason  string    `json:"reason"`
	Code    int       `json:"code"`
	Error   string    `json:"error,omitempty"`
	EndedAt time.Time `json:"ended_at"`
}

const (
	reasonExited   = "exited"
	reasonStopped  = "stopped"
	reasonTimedOut = "timed_out"
	reasonFailed   = "failed"
	// reasonInterrupted means the system ended it, shutting down for one.
	reasonInterrupted = "interrupted"
)

// supervise runs the command in dir and records how it ends. SIGTERM ends
// it, from StopProcess or from a system that shuts down; SIGUSR1 closes its
// input.
func supervise(dir processDir) error {
	var s spec
	if ok, err := readJSON(dir.spec(), &s); err != nil || !ok {
		return fmt.Errorf("read the spec: %w", errors.Join(err, errors.New("missing or broken")))
	}
	signals := make(chan os.Signal, 8)
	// Caught, not ignored: the command would inherit an ignored signal.
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGUSR1, syscall.SIGHUP, syscall.SIGINT)

	fail := func(err error) error {
		return writeJSON(dir.exit(), exit{Reason: reasonFailed, Error: err.Error(), EndedAt: time.Now()})
	}
	output, err := os.OpenFile(dir.output(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fail(err)
	}
	command, err := byFirstLine(dir, s.Command)
	if err != nil {
		return fail(err)
	}
	script, env := s.Caller.apply(dir, command)
	cmd := exec.Command(shell(), "-lc", script) //nolint:gosec,noctx // running commands is the point; it outlives any context
	cmd.Dir = s.Directory
	cmd.Env = append(os.Environ(), env...)
	// Both streams go straight to the file: the command keeps its output
	// even if this process is killed, and a program it leaves behind does
	// not hold anything open here.
	cmd.Stdout, cmd.Stderr = output, output
	// Its own session, so all that it starts can be stopped and no terminal
	// signal reaches it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	first, err := os.Open(dir.first())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fail(err)
	}
	var feed *os.File
	if s.Input {
		read, write, err := openInput(dir.input())
		if err != nil {
			return fail(err)
		}
		cmd.Stdin, feed = read, write
	} else if first != nil {
		cmd.Stdin = first
	}
	// Stopped before it began, on a machine so busy that this took long.
	if _, err := os.Stat(dir.stop()); err == nil {
		return writeJSON(dir.exit(), exit{Reason: reasonStopped, EndedAt: time.Now()})
	}
	if err := cmd.Start(); err != nil {
		return fail(err)
	}
	// closeFeed ends the input, after what the command reads first.
	closeFeed := func() {}
	if feed != nil {
		fed := make(chan struct{})
		go func() {
			defer close(fed)
			if first != nil {
				_, _ = io.Copy(feed, first)
				_ = first.Close()
			}
		}()
		closeFeed = sync.OnceFunc(func() {
			go func() {
				<-fed
				_ = feed.Close()
			}()
		})
	}
	if f, ok := cmd.Stdin.(*os.File); ok && f != nil {
		_ = f.Close() // the command has its own copy
	}
	_ = output.Close()

	me, err := identify(os.Getpid())
	if err != nil {
		return err
	}
	// The command may have ended already; it is still a zombie then, and
	// its identity only matters while it runs.
	child, _ := identify(cmd.Process.Pid)
	if err := writeJSON(dir.state(), state{Supervisor: me, Command: child, StartedAt: time.Now()}); err != nil {
		return err
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	c := &running{session: cmd.Process.Pid, done: done}
	var timeout, again <-chan time.Time
	if s.Timeout > 0 {
		timeout = time.After(s.Timeout)
	}
	reason := reasonExited
	for {
		select {
		case c.err = <-c.done:
			c.done = nil
			if again == nil {
				return record(dir, cmd, reason, c.err)
			}
			continue
		case <-again:
			if c.gone() {
				return record(dir, cmd, reason, c.err)
			}
			again = time.After(time.Second)
			continue
		case <-timeout:
			reason = reasonTimedOut
		case sig := <-signals:
			if sig == syscall.SIGUSR1 {
				closeFeed()
			}
			if sig != syscall.SIGTERM {
				continue
			}
			if reason != reasonTimedOut {
				reason = reasonInterrupted
				if _, err := os.Stat(dir.stop()); err == nil {
					reason = reasonStopped
				}
			}
		}
		if c.end() {
			return record(dir, cmd, reason, c.err)
		}
		// Something of it goes on that this user cannot end. It counts as
		// running until that is gone, and the next SIGTERM tries again.
		again = time.After(time.Second)
	}
}

// running is a command with everything in its session. A process group would
// not do: programs such as timeout make one of their own.
type running struct {
	session int
	// done tells the command's own end, err; nil once it has.
	done <-chan error
	err  error
}

func (c *running) gone() bool {
	if c.done != nil {
		return false
	}
	pids, zombies := members(c.session)
	if len(pids) == 0 {
		// One that started another and ended while the first look went on
		// hides it: the list of what to look at was made before.
		pids, zombies = members(c.session)
	}
	// A system may hide the processes of other users, but not that there are
	// some.
	return len(pids) == 0 && (zombies || !c.hidden())
}

// hidden reports whether nothing is left but what another user runs.
func (c *running) hidden() bool { return errors.Is(syscall.Kill(-c.session, 0), syscall.EPERM) }

// end stops it all: SIGTERM, then SIGKILL for what is left after the grace.
// It reports whether nothing of it runs any more.
func (c *running) end() bool {
	c.signal(syscall.SIGTERM)
	deadline, killed := time.After(grace), false
	for !c.gone() {
		select {
		case c.err = <-c.done:
			c.done = nil
		case <-deadline:
			if killed {
				return false
			}
			c.signal(syscall.SIGKILL)
			deadline, killed = time.After(killWait), true
		case <-time.After(20 * time.Millisecond):
		}
	}
	return true
}

// signal reaches also what the command started as another user with sudo,
// where sudo asks for no password.
func (c *running) signal(sig syscall.Signal) {
	pids, _ := members(c.session)
	args := []string{"-n", "kill", "-" + strconv.Itoa(int(sig)), "--"}
	none := len(args)
	for _, pid := range pids {
		if errors.Is(syscall.Kill(pid, sig), syscall.EPERM) {
			args = append(args, strconv.Itoa(pid))
		}
	}
	if len(pids) == 0 && c.hidden() {
		args = append(args, "-"+strconv.Itoa(c.session))
	}
	if len(args) > none {
		_ = exec.Command("sudo", args...).Run() //nolint:gosec,noctx // numbers only, and it asks nothing with -n
	}
}

func record(dir processDir, cmd *exec.Cmd, reason string, err error) error {
	e := exit{Reason: reason, EndedAt: time.Now()}
	var status *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &status):
		e.Code = status.ExitCode()
		if ws, ok := status.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			e.Code = 128 + int(ws.Signal())
		}
	default:
		e.Error = err.Error()
	}
	if reason == reasonInterrupted {
		e.Error = "the system ended it: the machine shut down, or cleaned up after a login"
	}
	return writeJSON(dir.exit(), e)
}

// openInput makes the pipe the command reads its input from. Holding the
// write end keeps the input open between writes.
func openInput(path string) (read, write *os.File, err error) {
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		return nil, nil, err
	}
	// Opening a pipe blocks until the other end is there, unless the reader
	// comes first and does not wait.
	r, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	w, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		_ = syscall.Close(r)
		return nil, nil, err
	}
	if err := syscall.SetNonblock(r, false); err != nil {
		_ = syscall.Close(r)
		_ = syscall.Close(w)
		return nil, nil, err
	}
	return os.NewFile(uintptr(r), path), os.NewFile(uintptr(w), path), nil
}

// byFirstLine returns what the shell is given for a command. One whose first
// line is like `#!python3` is a script for that program. It is kept in a file, so
// that its input stays free and its errors name a line. The line is read here and
// not by the system: a program needs no path then and may have several arguments,
// and the shell has read the user's profile, which says where programs are.
func byFirstLine(dir processDir, command string) (string, error) {
	script := strings.TrimLeft(command, " \t\r\n")
	first, _, _ := strings.Cut(script, "\n")
	line, ok := strings.CutPrefix(first, "#!")
	words := strings.Fields(line)
	if !ok || len(words) == 0 {
		return command, nil
	}
	if err := os.WriteFile(dir.script(), []byte(script), 0o700); err != nil { //nolint:gosec // it is run
		return "", err
	}
	run := "exec"
	for _, word := range append(words, dir.script()) {
		run += " " + quote(word)
	}
	return run, nil
}

// shell runs the commands: bash where there is one.
func shell() string {
	const bash = "/bin/bash"
	if _, err := os.Stat(bash); err == nil {
		return bash
	}
	return "/bin/sh"
}
