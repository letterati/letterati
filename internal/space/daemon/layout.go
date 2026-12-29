// Package daemon is the program inside a Space. It runs as the user the core
// logs in as, and does what the core asks over a unix socket. The core may be
// away for days: what runs goes on, and the core finds it again by its id.
//
// Seven commands share the binary. start replaces a daemon of another
// version and returns once the new one answers; serve is the daemon itself;
// join connects its input and output to the daemon's socket; supervise watches
// one command; terminal holds one of the user's terminals (terminal.go); mcp
// gives a program that a command started the tools the core has for it; and
// under the name letterati it is what the agents' own programs call
// (command.go). Each command has its own supervisor, which writes what happens
// to files, so commands outlive the daemon: a new daemon finds them by reading
// those files. Those files are therefore what two
// versions share: an old supervisor writes what a new daemon reads, and an
// old daemon is told to stop by a new one, so what the files hold can be
// added to, not changed.
package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Directory is where the daemon keeps everything, under the home directory.
const Directory = ".letterati"

// BinaryPrefix starts the name of an installed daemon; its version follows.
const BinaryPrefix = "spaced-"

// layout names the daemon's files.
type layout struct{ home, root string }

func newLayout() (layout, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return layout{}, err
	}
	return layout{home: home, root: filepath.Join(home, Directory)}, nil
}

func (l layout) bin() string { return filepath.Join(l.root, "bin") }

// program is a link to the installed daemon, for whatever has to find it after
// an upgrade too.
func (l layout) program() string { return filepath.Join(l.bin(), programName) }

// command is a link to it too, under the name by which agents call it.
func (l layout) command() string { return filepath.Join(l.bin(), Command) }

func (l layout) run() string          { return filepath.Join(l.root, "run") }
func (l layout) processes() string    { return filepath.Join(l.root, "processes") }
func (l layout) terminals() string    { return filepath.Join(l.root, "terminals") }
func (l layout) socket() string       { return filepath.Join(l.run(), "daemon.sock") }
func (l layout) log() string          { return filepath.Join(l.run(), "daemon.log") }
func (l layout) startLock() string    { return filepath.Join(l.run(), "start.lock") }
func (l layout) daemonLock() string   { return filepath.Join(l.run(), "daemon.lock") }
func (l layout) daemonRecord() string { return filepath.Join(l.run(), "daemon.json") }

// stickers is where `letterati sticker` puts what it is not told to put elsewhere. The
// agent has the run of it.
func (l layout) stickers() string { return filepath.Join(l.root, "stickers") }

// spaceIDFile holds the Space's id: a UUID in text, nothing else. Made
// once and never replaced, it tells the core this home directory from
// another one, across upgrades of the daemon.
func (l layout) spaceIDFile() string { return filepath.Join(l.root, "space-id") }

func (l layout) make() error {
	for _, dir := range []string{l.root, l.bin(), l.run(), l.processes(), l.given(), l.events(), l.terminals()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// process is one command's directory. The id has passed idPattern, so it
// cannot leave the processes directory.
func (l layout) process(id string) processDir {
	return processDir(filepath.Join(l.processes(), id))
}

type processDir string

func (d processDir) spec() string   { return filepath.Join(string(d), "spec.json") }
func (d processDir) state() string  { return filepath.Join(string(d), "state.json") }
func (d processDir) exit() string   { return filepath.Join(string(d), "exit.json") }
func (d processDir) output() string { return filepath.Join(string(d), "output") }

// script is the command itself, when its first line names a program to run it.
func (d processDir) script() string { return filepath.Join(string(d), "script") }

// first is what the command reads first from its input.
func (d processDir) first() string { return filepath.Join(string(d), "first-input") }
func (d processDir) input() string { return filepath.Join(string(d), "input") }

// tools is what `letterati-spaced mcp` reads (Tools).
func (d processDir) tools() string { return filepath.Join(string(d), "tools.json") }

// stop is there once StopProcess was called: a SIGTERM without it comes from
// the system, and a supervisor that finds it starts nothing.
func (d processDir) stop() string { return filepath.Join(string(d), "stop") }

// Kept is where a command may keep a file of its own beside what the daemon
// keeps of it, under the home directory. The daemon only removes it, with all
// the rest. The name must be none of the above.
func Kept(id, name string) string { return filepath.Join(Directory, "processes", id, name) }

// KeepGiven is how long a file stays that was sent to a coding agent there.
const KeepGiven = 30 * 24 * time.Hour

// given holds these files, a directory for each coding agent and in that one for
// each file.
func (l layout) given() string { return filepath.Join(l.root, "files") }

// Given is where such a file lies, for a home directory there.
func Given(home string, of ...string) string {
	return filepath.Join(append([]string{layout{home: home, root: filepath.Join(home, Directory)}.given()}, of...)...)
}

// spaceID reads the Space's id, making it the first time. Whoever makes
// it first wins: a file that is there is read, never replaced.
func (l layout) spaceID() (string, error) {
	path := l.spaceIDFile()
	for try := 0; ; try++ {
		id, err := readSpaceID(path)
		switch {
		case errors.Is(err, fs.ErrNotExist) && try < 5:
			if err := makeSpaceID(l.root, path); err != nil && !errors.Is(err, fs.ErrExist) {
				return "", err
			}
		case errors.Is(err, errEmptySpaceID) && try < 5:
			// One made without a link may be read before it is written.
			time.Sleep(20 * time.Millisecond)
		default:
			return id, err
		}
	}
}

var errEmptySpaceID = errors.New("the space id is empty")

func readSpaceID(path string) (string, error) {
	b, err := os.ReadFile(path) //nolint:gosec // the daemon's own files
	if err != nil {
		return "", err
	}
	if len(b) == 0 {
		return "", errEmptySpaceID
	}
	id, err := uuid.Parse(strings.TrimSpace(string(b)))
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	return id.String(), nil
}

// makeSpaceID writes a new id whole under another name, then links it in:
// unlike a rename, a link never replaces an id another daemon made
// meanwhile. Some file systems have no links.
func makeSpaceID(dir, path string) error {
	id := []byte(uuid.NewString() + "\n")
	tmp, err := os.CreateTemp(dir, ".space-id-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := errors.Join(writeAll(tmp, id), tmp.Close()); err != nil {
		return err
	}
	err = os.Link(tmp.Name(), path)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // the daemon's own files
	if err != nil {
		return err
	}
	return errors.Join(writeAll(f, id), f.Close())
}

func writeAll(f *os.File, b []byte) error {
	_, err := f.Write(b)
	return errors.Join(err, f.Sync())
}

// writeJSON writes v so that a reader sees the whole file or none.
func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// readJSON reads v; false means the file is not there.
func readJSON(path string, v any) (bool, error) {
	b, err := os.ReadFile(path) //nolint:gosec // the daemon's own files
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	return true, nil
}

// self runs this very binary, even after its file was replaced or removed.
const self = "/proc/self/exe"

// programName is what a process list shows instead.
const programName = "letterati-spaced"

// version is the hash of the running binary.
func version() (string, error) {
	f, err := os.Open(self)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// identity tells a process from a later one with the same pid.
type identity struct {
	PID    int    `json:"pid"`
	Start  string `json:"start"`
	BootID string `json:"boot_id"`
}

func identify(pid int) (identity, error) {
	st, err := readStat(pid)
	if err != nil {
		return identity{}, err
	}
	if st.zombie {
		return identity{}, os.ErrProcessDone
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return identity{}, err
	}
	return identity{PID: pid, Start: st.start, BootID: strings.TrimSpace(string(boot))}, nil
}

// alive reports whether the process is still running; a zombie is not.
func (i identity) alive() bool {
	if i.PID == 0 {
		return false
	}
	now, err := identify(i.PID)
	return err == nil && now == i
}

type stat struct {
	zombie  bool
	parent  int
	session int
	start   string
}

// readStat reads /proc/<pid>/stat. The command name in it may hold spaces
// and parentheses, so fields count from the last ")".
func readStat(pid int) (stat, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return stat{}, err
	}
	s := string(b)
	fields := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
	if len(fields) < 20 {
		return stat{}, fmt.Errorf("unexpected /proc/%d/stat", pid)
	}
	parent, err := strconv.Atoi(fields[1])
	if err != nil {
		return stat{}, err
	}
	session, err := strconv.Atoi(fields[3])
	return stat{zombie: fields[0] == "Z", parent: parent, session: session, start: fields[19]}, err
}

// members lists what runs in a session, as far as it can be seen. zombies
// says that there are some nobody collects, as in a container without an
// init: they run no more.
func members(session int) (pids []int, zombies bool) {
	dirs, _ := filepath.Glob("/proc/[0-9]*")
	for _, dir := range dirs {
		pid, _ := strconv.Atoi(filepath.Base(dir))
		st, err := readStat(pid)
		switch {
		case err != nil || st.session != session:
		case st.zombie:
			zombies = true
		default:
			pids = append(pids, pid)
		}
	}
	return pids, zombies
}
