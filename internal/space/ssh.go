package space

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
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
)

const (
	// handshakeTimeout covers the TCP connection and SSH's handshake.
	handshakeTimeout = 15 * time.Second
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
	registered
	client *ssh.Client
	daemon daemonSource
	gone   chan struct{}

	mu     sync.Mutex
	socket string
}

// openSSH logs in and keeps the connection alive.
func openSSH(ctx context.Context, t sshTarget) (access, error) {
	client, err := loginSSH(ctx, t)
	if err != nil {
		return nil, err
	}
	run := func(ctx context.Context, script string, input []byte) (string, error) {
		return remote(ctx, client, script, input)
	}
	a := &sshAccess{registered: registered{id: t.id, run: run}, client: client, daemon: t.daemon, gone: make(chan struct{})}
	go func() {
		_ = client.Wait()
		close(a.gone)
	}()
	go a.keepAlive()
	return a, nil
}

func (a *sshAccess) start(ctx context.Context) error {
	if err := a.claim(ctx); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	socket, err := install(ctx, a.run, a.daemon)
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

// validHost reports whether a host can be dialed as it is written.
func validHost(host string) bool {
	return host != "" && !strings.ContainsAny(host, " \t\r\n/@") && !slices.Contains([]string{"-", "."}, host[:1])
}
