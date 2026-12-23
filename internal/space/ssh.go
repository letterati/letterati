package space

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/letterati/letterati/internal/space/daemon"
	"github.com/letterati/letterati/internal/space/daemonbin"
)

const (
	// handshakeTimeout covers the TCP connection and SSH's handshake.
	handshakeTimeout = 15 * time.Second
	// installTimeout covers uploading the daemon over a slow line.
	installTimeout = 5 * time.Minute
)

// keepalive is how often the other side has to answer. The tests shorten it.
var keepalive = 15 * time.Second

// keyComment ends the authorized_keys line, so the user knows later whose
// key it is.
const keyComment = "letterati-space"

// newKeyPair makes the key the core logs in with: the private key for the
// vault, the public one as an authorized_keys line.
func newKeyPair() (private []byte, public string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", err
	}
	block, err := ssh.MarshalPrivateKey(priv, keyComment)
	if err != nil {
		return nil, "", err
	}
	sp, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, "", err
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp))) + " " + keyComment
	return pem.EncodeToMemory(block), line, nil
}

// hostKeyError means the host's key is not a confirmed one.
type hostKeyError struct {
	// key is the one it answered with, as an authorized_keys line.
	key         string
	fingerprint string
	// changed means another key was confirmed before.
	changed bool
	// host and port are where it answered.
	host string
	port int
}

func (e *hostKeyError) Error() string {
	if e.changed {
		return "the host's key is not the confirmed one"
	}
	return "the host's key is not confirmed yet"
}

// fingerprint of an authorized_keys line, the way ssh-keygen -l prints it.
func fingerprint(line string) string {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(key)
}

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
	// done is closed when the way in is gone.
	done() <-chan struct{}
	close()
}

// daemonSource returns the daemon for a GOARCH.
type daemonSource func(arch string) ([]byte, error)

// sshTarget is where an SSH Space is and how to log in.
type sshTarget struct {
	id         uuid.UUID // the Space's
	host       string
	port       int
	user       string
	hostKey    string // the confirmed one; empty before
	privateKey []byte
	daemon     daemonSource
}

type sshAccess struct {
	id     uuid.UUID
	client *ssh.Client
	daemon daemonSource
	gone   chan struct{}

	mu     sync.Mutex
	socket string

	// registering is held while the registration is read or written.
	registering sync.Mutex
	released    bool // it was given up: claim writes it no more
}

// openSSH logs in and keeps the connection alive.
func openSSH(ctx context.Context, t sshTarget) (access, error) {
	client, err := loginSSH(ctx, t)
	if err != nil {
		return nil, err
	}
	a := &sshAccess{id: t.id, client: client, daemon: t.daemon, gone: make(chan struct{})}
	go func() {
		_ = client.Wait()
		close(a.gone)
	}()
	go a.keepAlive()
	return a, nil
}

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

func (a *sshAccess) claim(ctx context.Context) error {
	a.registering.Lock()
	defer a.registering.Unlock()
	if a.released {
		return errReleased
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	// Written whole under another name, then linked in: of two that come at
	// once only one succeeds. Some file systems have no links.
	out, err := remote(ctx, a.client, fmt.Sprintf(`cd && umask 077 && mkdir -p %[1]s && f=%[2]s && { [ -e "$f" ] || { t=%[1]s/.registration.$$; `+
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
func (a *sshAccess) release(ctx context.Context) error {
	a.registering.Lock()
	defer a.registering.Unlock()
	a.released = true
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	_, err := remote(ctx, a.client, fmt.Sprintf(`cd && f=%s && if [ "$(cat "$f" 2>/dev/null)" = %s ]; then rm -f "$f"; fi`, registration, a.id), nil)
	return err
}

func (a *sshAccess) start(ctx context.Context) error {
	if err := a.claim(ctx); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	socket, err := install(ctx, a.client, a.daemon)
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.socket = socket
	a.mu.Unlock()
	// sshd may refuse to forward; say so now, not as a daemon that does not
	// answer. OpenSSH gives the same reason for both, but install has just
	// seen the daemon answer at this socket.
	conn, err := a.dial(ctx)
	if _, refused := errors.AsType[*ssh.OpenChannelError](err); refused {
		return problem(ProblemForwarding, err)
	}
	if err != nil {
		return problem(ProblemDaemon, err)
	}
	return conn.Close()
}

func (a *sshAccess) dial(ctx context.Context) (net.Conn, error) {
	a.mu.Lock()
	socket := a.socket
	a.mu.Unlock()
	return a.client.DialContext(ctx, "unix", socket)
}

func (a *sshAccess) done() <-chan struct{} { return a.gone }
func (a *sshAccess) close()                { _ = a.client.Close() }

// keepAlive notices a connection that died without a word: a machine that
// lost its power, or a router that forgot the connection.
func (a *sshAccess) keepAlive() {
	tick := time.NewTicker(keepalive) //nolint:forbidigo // a network timeout
	defer tick.Stop()
	for {
		select {
		case <-a.gone:
			return
		case <-tick.C:
		}
		answered := make(chan error, 1)
		go func() {
			_, _, err := a.client.SendRequest("keepalive@openssh.com", true, nil)
			answered <- err
		}()
		select {
		case <-a.gone:
			return
		case err := <-answered:
			if err == nil {
				continue
			}
		case <-time.After(keepalive): //nolint:forbidigo // a network timeout
		}
		a.close()
		return
	}
}

func loginSSH(ctx context.Context, t sshTarget) (*ssh.Client, error) {
	signer, err := ssh.ParsePrivateKey(t.privateKey)
	if err != nil {
		return nil, fmt.Errorf("read the private key: %w", err)
	}
	var confirmed ssh.PublicKey
	if t.hostKey != "" {
		if confirmed, _, _, _, err = ssh.ParseAuthorizedKey([]byte(t.hostKey)); err != nil {
			return nil, fmt.Errorf("read the confirmed host key: %w", err)
		}
	}
	var refused *hostKeyError
	config := &ssh.ClientConfig{
		User: t.user, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyAlgorithms: hostKeyAlgorithms(confirmed),
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if confirmed != nil && bytes.Equal(confirmed.Marshal(), key.Marshal()) {
				return nil
			}
			refused = &hostKeyError{
				key:         strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))),
				fingerprint: ssh.FingerprintSHA256(key), changed: confirmed != nil,
			}
			return refused
		},
	}
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	address := net.JoinHostPort(t.host, strconv.Itoa(t.port))
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, problem(ProblemUnreachable, err)
	}
	// The handshake takes no context: closing the connection ends it.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	c, channels, requests, err := ssh.NewClientConn(conn, address, config)
	if !stop() && err == nil {
		_ = c.Close()
		err = ctx.Err()
	}
	if err != nil {
		_ = conn.Close()
		switch {
		case refused != nil:
			return nil, refused
		case ctx.Err() != nil:
			return nil, problem(ProblemHandshake, fmt.Errorf("no answer in %v", handshakeTimeout))
		case strings.Contains(err.Error(), "unable to authenticate"):
			return nil, problem(ProblemKeyRefused, err)
		}
		return nil, problem(ProblemHandshake, err)
	}
	return ssh.NewClient(c, channels, requests), nil
}

// hostKeyAlgorithms puts the confirmed key's kind first: a host with several
// keys then answers with that one, and one that no longer has it answers
// with another, which counts as changed. Before that, Ed25519 goes first, as
// in OpenSSH: the user sees the fingerprint their own ssh shows.
func hostKeyAlgorithms(confirmed ssh.PublicKey) []string {
	preferred := ssh.KeyAlgoED25519
	if confirmed != nil {
		preferred = confirmed.Type()
	}
	var first, rest []string
	for _, a := range ssh.SupportedAlgorithms().HostKeys {
		switch {
		case strings.Contains(a, "cert"):
			// A certificate has no fingerprint to compare with the machine's.
		case keyTypeOf(a) == preferred:
			first = append(first, a)
		default:
			rest = append(rest, a)
		}
	}
	return append(first, rest...)
}

func keyTypeOf(algorithm string) string {
	if algorithm == ssh.KeyAlgoRSASHA256 || algorithm == ssh.KeyAlgoRSASHA512 {
		return ssh.KeyAlgoRSA
	}
	return algorithm
}

// goarch maps `uname -m`.
var goarch = map[string]string{"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}

// install makes sure the daemon the core carries runs, and returns its
// socket.
func install(ctx context.Context, client *ssh.Client, load daemonSource) (string, error) {
	out, err := remote(ctx, client, "uname -sm", nil)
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
	if socket, err := startDaemon(ctx, client, path, version); err == nil {
		return socket, nil
	} else if ctx.Err() != nil {
		return "", ctx.Err()
	}
	upload := fmt.Sprintf(`cd && umask 077 && mkdir -p %[1]s/bin && t=%[1]s/bin/.upload.$$ && `+
		`{ cat > "$t" && [ "$(wc -c < "$t")" -eq %[2]d ] && chmod 700 "$t" && mv -f "$t" %[3]s || { rm -f "$t"; exit 1; }; }`,
		daemon.Directory, len(binary), path)
	if _, err := remote(ctx, client, upload, binary); err != nil {
		return "", problem(ProblemInstall, err)
	}
	socket, err := startDaemon(ctx, client, path, version)
	if err != nil {
		return "", problem(ProblemInstall, err)
	}
	return socket, nil
}

func startDaemon(ctx context.Context, client *ssh.Client, path, version string) (string, error) {
	out, err := remote(ctx, client, "cd && exec "+path+" start", nil)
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

// remote runs a script with /bin/sh, whatever the user's shell is. The
// script must not hold a single quote.
func remote(ctx context.Context, client *ssh.Client, script string, input []byte) (string, error) {
	session, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer func() { _ = session.Close() }()
	var stdout, stderr tail
	session.Stdout, session.Stderr = &stdout, &stderr
	if input != nil {
		session.Stdin = bytes.NewReader(input)
	}
	// A dead connection would hold Run forever.
	defer context.AfterFunc(ctx, func() { _ = client.Close() })()
	err = session.Run("exec /bin/sh -c '" + script + "'")
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		if said := strings.TrimSpace(stderr.String()); said != "" {
			return "", fmt.Errorf("%w: %s", err, said)
		}
		return "", err
	}
	return stdout.String(), nil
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

// validHost reports whether a host can be dialed as it is written.
func validHost(host string) bool {
	return host != "" && !strings.ContainsAny(host, " \t\r\n/@") && !slices.Contains([]string{"-", "."}, host[:1])
}
