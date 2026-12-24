package space

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/space/daemon"
	"github.com/letterati/letterati/internal/space/daemonbin"
)

// installTimeout covers uploading the daemon over a slow line.
const installTimeout = 5 * time.Minute

// access is an open way into a Space: what a kind of Space has to
// provide. Everything else goes through the daemon.
type access interface {
	// claim makes sure the user's home there is this Space's, taking it when
	// it is nobody's; errTaken when it is another's, of this core or of
	// another one.
	claim(ctx context.Context) error
	// release gives up what claim took; another's stays.
	release(ctx context.Context) error
	// start claims, then makes sure the daemon the core carries runs there:
	// on a home that is another's nothing is touched. It is called again
	// when the daemon stops answering.
	start(ctx context.Context) error
	// dial opens one stream to the daemon.
	dial(ctx context.Context) (net.Conn, error)
	// done is closed when the way in is gone for good.
	done() <-chan struct{}
	close()
}

// daemonSource returns the daemon for a GOARCH.
type daemonSource func(arch string) ([]byte, error)

// runner runs a script with /bin/sh as the user of a Space, and returns what it
// prints. The script must not hold a single quote. It is all that is needed to
// put the daemon there, whatever the way in.
type runner func(ctx context.Context, script string, input []byte) (string, error)

// registration is the file that says which Space a home directory is: the
// Space's id in the core that connected it. Two cores there would keep
// replacing each other's daemon. It keeps out mistakes, not agents, who can
// change it; and it cannot tell two cores apart that run on copies of one
// database.
const registration = daemon.Directory + "/registration"

// errTaken means the home directory is another Space's.
var errTaken = errors.New("the user is registered as another Space")

// errReleased means the registration was given up: the Space was deleted or
// moved, and this connection is about to end.
var errReleased = errors.New("the registration was given up")

// registered is the claim to a home directory that anybody could have
// connected as a Space.
type registered struct {
	id  uuid.UUID
	run runner

	registering sync.Mutex // held while the registration is read or written
	released    bool       // it was given up: claim writes it no more
}

func (a *registered) claim(ctx context.Context) error {
	a.registering.Lock()
	defer a.registering.Unlock()
	if a.released {
		return errReleased
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	// Written whole under another name, then linked in: of two that come at
	// once only one succeeds. Some file systems have no links.
	out, err := a.run(ctx, fmt.Sprintf(`cd && umask 077 && mkdir -p %[1]s && f=%[2]s && { [ -e "$f" ] || { t=%[1]s/.registration.$$; `+
		`echo %[3]s > "$t" && { ln "$t" "$f" 2>/dev/null || [ -e "$f" ] || mv "$t" "$f"; }; r=$?; rm -f "$t"; [ $r -eq 0 ]; }; } && echo && cat "$f"`,
		daemon.Directory, registration, a.id), nil)
	if err != nil {
		return problem(ProblemInstall, fmt.Errorf("~/%s: %w", registration, err))
	}
	if lastLine(out) != a.id.String() {
		return errTaken
	}
	return nil
}

// release gives the registration up, once a claim on its way is done; no
// later one writes it again. The connection still checks it until it ends.
func (a *registered) release(ctx context.Context) error {
	a.registering.Lock()
	defer a.registering.Unlock()
	a.released = true
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	_, err := a.run(ctx, fmt.Sprintf(`cd && f=%s && if [ "$(cat "$f" 2>/dev/null)" = %s ]; then rm -f "$f"; fi`, registration, a.id), nil)
	return err
}

// goarch maps `uname -m`.
var goarch = map[string]string{"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}

// install makes sure the daemon the core carries runs, and returns its
// socket.
func install(ctx context.Context, run runner, load daemonSource) (string, error) {
	out, err := run(ctx, "uname -sm", nil)
	if err != nil {
		return "", problem(ProblemInstall, err)
	}
	system, machine, _ := strings.Cut(lastLine(out), " ")
	arch, ok := goarch[machine]
	if system != "Linux" || !ok {
		return "", problem(ProblemUnsupported, errors.New(lastLine(out)))
	}
	binary, err := load(arch)
	if errors.Is(err, daemonbin.ErrNotEmbedded) {
		return "", problem(ProblemNoDaemon, err)
	}
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(binary)
	version := hex.EncodeToString(sum[:])
	path := daemon.Directory + "/bin/" + daemon.BinaryPrefix + version

	// It is usually there already, and often running.
	if socket, err := startDaemon(ctx, run, path, version); err == nil {
		return socket, nil
	} else if ctx.Err() != nil {
		return "", ctx.Err()
	}
	upload := fmt.Sprintf(`cd && umask 077 && mkdir -p %[1]s/bin && t=%[1]s/bin/.upload.$$ && `+
		`{ cat > "$t" && [ "$(wc -c < "$t")" -eq %[2]d ] && chmod 700 "$t" && mv -f "$t" %[3]s || { rm -f "$t"; exit 1; }; }`,
		daemon.Directory, len(binary), path)
	if _, err := run(ctx, upload, binary); err != nil {
		return "", problem(ProblemInstall, err)
	}
	socket, err := startDaemon(ctx, run, path, version)
	if err != nil {
		return "", problem(ProblemInstall, err)
	}
	return socket, nil
}

func startDaemon(ctx context.Context, run runner, path, version string) (string, error) {
	out, err := run(ctx, "cd && exec "+path+" start", nil)
	if err != nil {
		return "", err
	}
	var st daemon.Started
	if err := json.Unmarshal([]byte(lastLine(out)), &st); err != nil || st.Socket == "" {
		return "", fmt.Errorf("unexpected answer %q", lastLine(out))
	}
	if st.Version != version {
		return "", errors.New("the installed file was changed")
	}
	return st.Socket, nil
}

// lastLine skips what a login script may print before.
func lastLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// tail keeps the end of what a script prints: the other side decides how
// much that is.
type tail struct{ b []byte }

const maxTail = 64 << 10

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 2*maxTail {
		t.b = slices.Clone(t.b[len(t.b)-maxTail:])
	}
	return len(p), nil
}

func (t *tail) String() string { return string(t.b) }
