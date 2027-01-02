package daemon

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// A terminal of the user's is held by a process of its own, this file, which has
// the PTY and the last output in memory. The daemon only passes on what pages ask
// for (terminal_service.go), so a daemon of another version takes its place without
// the terminal noticing. A terminal may therefore be older than the daemon that it
// speaks with: what is in terminalAsks, terminalAnswer and the files of terminalDir
// can be added to, not changed, and one that does not know an op says so.
//
// What is typed and shown is in no file: the agents' programs run as the same user.

const (
	// silent is how long a page that says nothing counts as there: its
	// network may be gone without a word. Pages speak every 3 seconds.
	silent = 10 * time.Second
	// beat is how often a page is told that the connection is alive.
	beat = time.Second
	// inputPiece is how much the program is given at once, and maxQueued how
	// many of those may wait for one that does not read.
	inputPiece = 1024
	maxQueued  = 1024
	// hangUp is how long programs have between SIGHUP and SIGKILL.
	hangUp = 500 * time.Millisecond
	// letEnd is how long those have, from then on, that run in a session of their own:
	// sudo takes two seconds to end what it started once it is gone itself, and may do
	// that where this user may not.
	letEnd = 3 * time.Second
	// usedEvery is how exactly the disk knows when a terminal was last used.
	usedEvery = 10 * time.Second
	// firstPage is how long a command that is over waits for somebody to see what it said.
	firstPage = 10 * time.Second
)

// terminalDir is one terminal's directory.
type terminalDir string

func (d terminalDir) spec() string   { return filepath.Join(string(d), "spec.json") }
func (d terminalDir) state() string  { return filepath.Join(string(d), "state.json") }
func (d terminalDir) socket() string { return filepath.Join(string(d), "sock") }

// exited is there once its shell has ended.
func (d terminalDir) exited() string { return filepath.Join(string(d), "exited") }

// ended is there once EndTerminals was called: none begins here any more.
func (d terminalDir) ended() string { return filepath.Join(string(d), "ended") }

// used was changed when something was last typed or shown.
func (d terminalDir) used() string { return filepath.Join(string(d), "used") }

// atSocket gives do a name for the socket that is short whatever the home directory
// is: that of a socket may have 107 bytes.
func (d terminalDir) atSocket(do func(name string) error) error {
	at, err := os.Open(string(d))
	if err != nil {
		return err
	}
	defer func() { _ = at.Close() }()
	return do(fmt.Sprintf("/proc/self/fd/%d/%s", at.Fd(), filepath.Base(d.socket())))
}

type terminalSpec struct {
	// Directory is any bytes, which JSON has no text for.
	Directory []byte `json:"directory"`
	Cols      uint16 `json:"cols"`
	Rows      uint16 `json:"rows"`
	// Command runs instead of a shell to type in; empty for one.
	Command string `json:"command,omitempty"`
}

// holder is who holds a terminal.
type holder struct {
	identity
	// Init is when the first process there started: in a container that was
	// started anew, the machine under it is still the same.
	Init string `json:"init"`
	// Shell is the process that runs in it; 0 in one from before that was noted.
	Shell int `json:"shell,omitempty"`
}

// The ops of terminalAsks.
const (
	opFollow   = "follow"
	opInput    = "input"
	opResize   = "resize"
	opPresence = "presence"
	opEnd      = "end"
)

// terminalAsks is one line of JSON on a connection of its own.
type terminalAsks struct {
	Op       string `json:"op"`
	Page     string `json:"page,omitempty"`
	Stream   string `json:"stream,omitempty"`
	Count    int64  `json:"count,omitempty"`
	Take     bool   `json:"take,omitempty"`
	Offset   int64  `json:"offset,omitempty"`
	Sequence int64  `json:"sequence,omitempty"`
	Data     []byte `json:"data,omitempty"`
	Cols     uint16 `json:"cols,omitempty"`
	Rows     uint16 `json:"rows,omitempty"`
	Redraw   bool   `json:"redraw,omitempty"`
	Present  bool   `json:"present,omitempty"`
}

// terminalAnswer is a line of the answer: one, or many to follow.
type terminalAnswer struct {
	// Error is one of the errors below, or any other text.
	Error string `json:"error,omitempty"`

	Attached bool `json:"attached,omitempty"`
	// AwayMS is how long nobody had been there, with Attached.
	AwayMS int64  `json:"away_ms,omitempty"`
	Data   []byte `json:"data,omitempty"`
	Reset  bool   `json:"reset,omitempty"`
	Cols   uint16 `json:"cols,omitempty"`
	Rows   uint16 `json:"rows,omitempty"`
	End    int64  `json:"end,omitempty"`
	Caught bool   `json:"caught,omitempty"`
	InUse  bool   `json:"in_use,omitempty"`
	Over   bool   `json:"over,omitempty"`
	Beat   bool   `json:"beat,omitempty"`
}

var (
	errTerminalTaken   = errors.New("another page uses the terminal")
	errTerminalOver    = errors.New("the terminal is over")
	errTerminalStuck   = errors.New("the program does not read what is typed")
	errTerminalUnknown = errors.New("the terminal is older than this and cannot do it")
	// errTerminalBeyond means that nothing was ended: what runs as another user can
	// only be ended by an administrator.
	errTerminalBeyond = errors.New("a program in the terminal runs as another user, and sudo asks for a password")
)

type terminal struct {
	dir     terminalDir
	pty     *os.File
	session int

	mu      sync.Mutex
	screen  *screen
	changed chan struct{} // closed and replaced when a follower has news
	over    bool
	killed  sync.WaitGroup
	ending  atomic.Bool // somebody wants it to end

	// Who uses it: a page, through one connection.
	page, stream string
	connected    bool
	present      bool
	heard        time.Time
	left         time.Time // since when nobody is there
	counts       map[string]int64
	sequence     int64

	queue  [][]byte
	queued chan struct{}
	paste  pasteState
	noted  time.Time // when the disk was last told that it is used
}

// holdTerminal is the process that holds a terminal, until it ends.
func holdTerminal(dir terminalDir) error {
	var sp terminalSpec
	if ok, err := readJSON(dir.spec(), &sp); err != nil || !ok {
		return fmt.Errorf("read the spec: %w", errors.Join(err, errors.New("missing or broken")))
	}
	// Caught, not ignored: the shell would inherit an ignored signal.
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT)

	args := []string{"-l"}
	if sp.Command != "" {
		args = append(args, "-c", sp.Command)
	}
	cmd := exec.Command(shell(), args...) //nolint:gosec,noctx // a shell is the point; it outlives any context
	cmd.Dir = string(sp.Directory)
	// Its user is elsewhere, as over SSH, and programs go by that: one that logs in
	// does not open a browser there.
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor", "SSH_CONNECTION=127.0.0.1 0 127.0.0.1 22")
	if cmp.Or(os.Getenv("LC_ALL"), os.Getenv("LC_CTYPE"), os.Getenv("LANG")) == "" {
		// Nothing says the page speaks UTF-8, and the shell would show what
		// is typed in Chinese as numbers.
		cmd.Env = append(cmd.Env, "LANG=C.UTF-8")
	}
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: sp.Cols, Rows: sp.Rows})
	if err != nil {
		return err
	}
	t := &terminal{
		dir: dir, pty: f, session: cmd.Process.Pid, screen: newScreen(sp.Cols, sp.Rows), changed: make(chan struct{}), left: time.Now(),
		counts: map[string]int64{}, queued: make(chan struct{}, 1),
	}
	// Never closed: that would remove the socket of a terminal opened since.
	var ln net.Listener
	err = dir.atSocket(func(name string) (err error) {
		ln, err = net.Listen("unix", name) //nolint:noctx // goes with the process
		return err
	})
	if err != nil {
		t.kill()
		return err
	}
	me, err := identify(os.Getpid())
	if err == nil {
		t.useLocked() // nobody else has it yet
		err = errors.Join(os.Chmod(dir.socket(), 0o600), writeJSON(dir.state(), holder{me, initStart(), t.session}))
	}
	if err != nil {
		t.kill()
		return err
	}
	read := make(chan struct{})
	go func() {
		t.output()
		close(read)
	}()
	go t.input()
	go func() {
		for sig := range signals {
			if sig == syscall.SIGTERM {
				t.killed.Go(t.kill)
			}
		}
	}()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go t.serve(c)
		}
	}()
	_ = cmd.Wait()
	t.killed.Wait() // the shell is the first to go
	// Its last words. A job it left in the background may keep the PTY open.
	select {
	case <-read:
	case <-time.After(200 * time.Millisecond):
	}
	if sp.Command != "" {
		t.awaitPage()
	}
	// Said on disk first: who hears it here may ask there at once.
	err = os.WriteFile(dir.exited(), nil, 0o600)
	t.mu.Lock()
	t.over = true
	t.newsLocked()
	t.mu.Unlock()
	time.Sleep(300 * time.Millisecond) // for the pages to hear it
	return err
}

// awaitPage waits for the first page, unless the terminal is to end. A command may be over
// before the page that opened it is connected, and what it said would be lost: why nothing
// could be installed, for example.
func (t *terminal) awaitPage() {
	for begun := time.Now(); time.Since(begun) < firstPage && !t.ending.Load(); time.Sleep(20 * time.Millisecond) {
		t.mu.Lock()
		page := t.page
		t.mu.Unlock()
		if page != "" {
			return
		}
	}
}

// initStart is when the first process on the machine started.
func initStart() string {
	st, _ := readStat(1)
	return st.start
}

// useLocked says on the disk that something was typed or shown.
func (t *terminal) useLocked() {
	now := time.Now()
	if now.Sub(t.noted) < usedEvery {
		return
	}
	t.noted = now
	_ = os.WriteFile(t.dir.used(), nil, 0o600)
	_ = os.Chtimes(t.dir.used(), now, now)
}

func (t *terminal) newsLocked() {
	close(t.changed)
	t.changed = make(chan struct{})
}

func (t *terminal) output() {
	buf := make([]byte, 32<<10)
	for {
		n, err := t.pty.Read(buf)
		if n > 0 {
			t.mu.Lock()
			t.screen.write(buf[:n])
			t.useLocked()
			t.newsLocked()
			t.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

// input gives the program what was typed, apart from everything else: one
// that does not read must not hold up the output, another page, or the end.
func (t *terminal) input() {
	for range t.queued {
		for {
			t.mu.Lock()
			if len(t.queue) == 0 {
				t.mu.Unlock()
				break
			}
			b := t.queue[0]
			t.queue = t.queue[1:]
			t.paste.read(b)
			t.mu.Unlock()
			if _, err := t.pty.Write(b); err != nil {
				return
			}
		}
	}
}

func (t *terminal) typeLocked(b []byte) {
	for len(b) > 0 {
		n := min(len(b), inputPiece)
		t.queue = append(t.queue, b[:n])
		b = b[n:]
	}
	select {
	case t.queued <- struct{}{}:
	default:
	}
}

// Around a bracketed paste.
var pasteBegins, pasteEnds = []byte("\x1b[200~"), []byte("\x1b[201~")

// pasteState says whether the program was given the beginning of a paste and
// not its end.
type pasteState struct {
	tail []byte
	open bool
}

func (p *pasteState) read(b []byte) {
	all := append(p.tail, b...)
	if i, j := bytes.LastIndex(all, pasteBegins), bytes.LastIndex(all, pasteEnds); i != j {
		p.open = i > j
	}
	p.tail = bytes.Clone(all[max(0, len(all)-len(pasteEnds)+1):])
}

// inUseLocked reports whether somebody is there. A page that went silent
// counts from when it was last heard.
func (t *terminal) inUseLocked() bool {
	return t.connected && t.present && time.Since(t.heard) < silent
}

func (t *terminal) awayLocked() time.Duration {
	switch {
	case t.inUseLocked():
		return 0
	case t.connected && t.present:
		return time.Since(t.heard)
	}
	return time.Since(t.left)
}

func (t *terminal) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	in := bufio.NewReader(c)
	line, err := in.ReadBytes('\n')
	if err != nil {
		return
	}
	var q terminalAsks
	enc := json.NewEncoder(c)
	if err := json.Unmarshal(line, &q); err != nil {
		_ = enc.Encode(terminalAnswer{Error: err.Error()})
		return
	}
	if q.Op == opFollow {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			_, _ = io.Copy(io.Discard, in)
			cancel()
		}()
		t.follow(ctx, c, enc, q)
		return
	}
	a := terminalAnswer{}
	if err := t.do(q); err != nil {
		a.Error = err.Error()
	}
	_ = enc.Encode(a)
}

func (t *terminal) do(q terminalAsks) error {
	if q.Op == opEnd {
		// Before anything stops: the user can still end it there.
		if in, _ := members(t.session); len(beyond(in)) > 0 && exec.Command("sudo", "-n", "true").Run() != nil { //nolint:noctx // asks nothing with -n
			return errTerminalBeyond
		}
		t.killed.Go(t.kill)
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if q.Op != opInput && q.Op != opResize && q.Op != opPresence {
		return errTerminalUnknown
	}
	if q.Page != t.page || q.Stream != t.stream {
		return errTerminalTaken
	}
	if t.over {
		return errTerminalOver
	}
	if q.Op == opPresence {
		if t.present && !q.Present {
			t.left = time.Now()
		}
		t.present, t.heard = q.Present, time.Now()
		return nil
	}
	t.heard = time.Now()
	if q.Op == opResize {
		return t.resizeLocked(q.Cols, q.Rows, q.Redraw)
	}
	switch {
	case q.Sequence <= t.sequence:
		return nil // its answer was lost
	case q.Sequence != t.sequence+1:
		return fmt.Errorf("input %d after %d", q.Sequence, t.sequence)
	case len(t.queue) > maxQueued:
		return errTerminalStuck
	}
	t.sequence = q.Sequence
	t.useLocked()
	t.typeLocked(q.Data)
	return nil
}

// Sizes a program can be told.
const (
	minSize = 2
	maxSize = 1000
)

func (t *terminal) resizeLocked(cols, rows uint16, redraw bool) error {
	if cols < minSize || rows < minSize || cols > maxSize || rows > maxSize {
		return fmt.Errorf("size %d×%d", cols, rows)
	}
	same := cols == t.screen.cols && rows == t.screen.rows
	if same && !redraw {
		return nil
	}
	if same {
		// A program draws again when the size is another one.
		if err := t.setSizeLocked(cols-1, rows); err != nil {
			return err
		}
	}
	return t.setSizeLocked(cols, rows)
}

func (t *terminal) setSizeLocked(cols, rows uint16) error {
	if err := pty.Setsize(t.pty, &pty.Winsize{Cols: cols, Rows: rows}); err != nil {
		return err
	}
	t.screen.resize(cols, rows)
	return nil
}

func (t *terminal) follow(ctx context.Context, c net.Conn, enc *json.Encoder, q terminalAsks) {
	send := func(a terminalAnswer) bool {
		_ = c.SetWriteDeadline(time.Now().Add(30 * time.Second))
		return enc.Encode(a) == nil
	}
	t.mu.Lock()
	if q.Count <= t.counts[q.Page] {
		// An older connection of a page that arrived late.
		t.mu.Unlock()
		return
	}
	if q.Page != t.page && t.inUseLocked() && !q.Take {
		t.mu.Unlock()
		send(terminalAnswer{InUse: true})
		return
	}
	if len(t.counts) > 1000 {
		clear(t.counts)
	}
	t.counts[q.Page] = q.Count
	if q.Page != t.page {
		// What the page before typed and the program has not read is gone;
		// a paste it did not finish ends here, or what is typed next would
		// be part of it.
		t.queue = nil
		if t.paste.open {
			t.typeLocked(pasteEnds)
		}
	}
	away := t.awayLocked()
	t.page, t.stream, t.connected, t.present, t.heard, t.sequence = q.Page, q.Stream, true, true, time.Now(), 0
	t.newsLocked()
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.page != q.Page || t.stream != q.Stream {
			return
		}
		if t.present {
			t.left = time.Now()
		}
		t.connected = false
	}()
	if !send(terminalAnswer{Attached: true, AwayMS: away.Milliseconds()}) {
		return
	}
	offset, caught := q.Offset, false
	ticker := time.NewTicker(beat)
	defer ticker.Stop()
	for {
		t.mu.Lock()
		page, mine, over, changed := t.page, t.page == q.Page && t.stream == q.Stream, t.over, t.changed
		var parts []part
		if mine && (!caught || offset != t.screen.end()) {
			parts = t.screen.since(offset)
			offset = t.screen.end()
		}
		t.mu.Unlock()
		if !mine {
			if page != q.Page {
				send(terminalAnswer{InUse: true})
			}
			return
		}
		live := caught && len(parts) > 0 && !parts[0].reset
		for _, p := range parts {
			if live {
				p.cols, p.rows = 0, 0 // drawn at the size the page has
			}
			if !sendPart(send, p) {
				return
			}
		}
		if !caught || (len(parts) > 0 && parts[0].reset) {
			caught = true
			if !send(terminalAnswer{Caught: true}) {
				return
			}
		}
		if over {
			send(terminalAnswer{Over: true})
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case <-ticker.C:
			if !send(terminalAnswer{Beat: true}) {
				return
			}
		}
	}
}

// sendPart cuts a part into messages that show soon on a slow connection.
func sendPart(send func(terminalAnswer) bool, p part) bool {
	const piece = 64 << 10
	for first := true; first || len(p.data) > 0; first = false {
		n := min(len(p.data), piece)
		a := terminalAnswer{Data: p.data[:n]}
		if first {
			a.Reset, a.Cols, a.Rows = p.reset, p.cols, p.rows
		}
		p.data = p.data[n:]
		if p.end > 0 {
			a.End = p.end - int64(len(p.data))
		}
		if !send(a) {
			return false
		}
	}
	return true
}

// kill ends every program of the terminal. It returns when none is left: until then the
// terminal has not ended.
func (t *terminal) kill() {
	t.ending.Store(true)
	begun, of := time.Now(), family{session: t.session}
	in, _ := of.look()
	for _, pid := range in {
		_ = syscall.Kill(pid, syscall.SIGHUP)
	}
	for {
		time.Sleep(20 * time.Millisecond)
		in, beside := of.look()
		if len(in)+len(beside) == 0 {
			return
		}
		since := time.Since(begun)
		if since < hangUp {
			continue
		}
		if since > hangUp+letEnd {
			in = append(in, beside...)
		}
		// Again and again: they may still start others.
		for _, pid := range in {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		if others := beyond(in); len(others) > 0 {
			args := []string{"-n", "kill", "-KILL"}
			for _, pid := range others {
				args = append(args, strconv.Itoa(pid))
			}
			_ = exec.Command("sudo", args...).Run() //nolint:gosec,noctx // numbers only, and it asks nothing with -n
		}
	}
}

// family is what runs in a terminal: its session, since an interactive shell gives each
// job a process group of its own, and what those in it started in other sessions, as sudo
// does, which gives a command another terminal. What has left its parent has left the
// terminal too, as every service does, and is none of it.
type family struct {
	session int
	// known are those seen before, with when each started: their parents end first.
	known map[int]string
}

// look lists those that run in the session, and beside it.
func (f *family) look() (in, beside []int) {
	all := map[int]stat{}
	dirs, _ := filepath.Glob("/proc/[0-9]*")
	for _, dir := range dirs {
		pid, _ := strconv.Atoi(filepath.Base(dir))
		if st, err := readStat(pid); err == nil && !st.zombie {
			all[pid] = st
		}
	}
	now := map[int]string{}
	for pid, st := range all {
		if st.session == f.session || f.known[pid] == st.start {
			now[pid] = st.start
		}
	}
	for more := true; more; {
		more = false
		for pid, st := range all {
			if _, has := now[pid]; has {
				continue
			}
			if _, child := now[st.parent]; child {
				now[pid], more = st.start, true
			}
		}
	}
	f.known = now
	for pid := range now {
		if all[pid].session == f.session {
			in = append(in, pid)
		} else {
			beside = append(beside, pid)
		}
	}
	return in, beside
}

// beyond lists the processes that this user cannot signal: what sudo started.
func beyond(pids []int) []int {
	var out []int
	for _, pid := range pids {
		if errors.Is(syscall.Kill(pid, 0), syscall.EPERM) {
			out = append(out, pid)
		}
	}
	return out
}
