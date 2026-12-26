// Package testssh gives each test its own user on a machine reached over
// SSH, the way testpg gives each its own database.
//
// Tests that need it read root's login from LETTERATI_TEST_SSH_URL and fail when
// it is missing; `go test -short` skips them explicitly.
package testssh

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// EnvURL names the environment variable: ssh://root:<password>@<host>:<port>,
// or ssh://root@<host>:<port>?key=<private key file> for a machine of your
// own. Only a machine kept for tests: they make and delete users there.
const EnvURL = "LETTERATI_TEST_SSH_URL"

// Machine is one test's user on the test machine.
type Machine struct {
	Host string
	Port int
	User string
	Home string

	t    testing.TB
	root *ssh.Client
}

// New makes a user and removes it, with everything it runs, when the test
// ends.
func New(t testing.TB) *Machine {
	t.Helper()
	if testing.Short() {
		t.Skip("needs the SSH test machine; skipped with -short")
	}
	raw := os.Getenv(EnvURL)
	if raw == "" {
		t.Fatalf("%s is not set; run the tests with `mise run test` or with -short", EnvURL)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %s: %v", EnvURL, err)
	}
	password, _ := u.User.Password()
	login := ssh.Password(password)
	if file := u.Query().Get("key"); file != "" {
		b, err := os.ReadFile(file) //nolint:gosec // the developer's own file
		if err != nil {
			t.Fatalf("%s: %v", EnvURL, err)
		}
		signer, err := ssh.ParsePrivateKey(b)
		if err != nil {
			t.Fatalf("%s: %v", EnvURL, err)
		}
		login = ssh.PublicKeys(signer)
	}
	root, err := ssh.Dial("tcp", u.Host, &ssh.ClientConfig{
		User: u.User.Username(), Auth: []ssh.AuthMethod{login},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec // a throwaway container on loopback
	})
	if err != nil {
		t.Fatalf("log in to the SSH test machine: %v", err)
	}
	suffix := make([]byte, 4)
	_, _ = rand.Read(suffix)
	m := &Machine{t: t, root: root, User: "ws" + hex.EncodeToString(suffix)}
	m.Home = "/home/" + m.User
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatalf("parse %s: %v", EnvURL, err)
	}
	m.Host = host
	if m.Port, err = strconv.Atoi(port); err != nil {
		t.Fatalf("parse %s: %v", EnvURL, err)
	}
	m.Root("useradd --create-home --shell /bin/bash " + m.User + " && passwd -d " + m.User +
		" && echo '" + m.User + " ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/" + m.User)
	t.Cleanup(func() {
		m.Root("pkill -KILL -u " + m.User + "; sleep 0.2; userdel --force --remove " + m.User + " 2>/dev/null; rm -f /etc/sudoers.d/" + m.User)
		_ = root.Close()
	})
	return m
}

// Root runs a script as root and returns what it prints.
func (m *Machine) Root(script string) string {
	m.t.Helper()
	s, err := m.root.NewSession()
	if err != nil {
		m.t.Fatalf("on the SSH test machine: %v", err)
	}
	defer func() { _ = s.Close() }()
	out, err := s.CombinedOutput(script)
	if err != nil {
		m.t.Fatalf("on the SSH test machine: %s: %v\n%s", script, err, out)
	}
	return strings.TrimSpace(string(out))
}

// Authorize lets a key log in as the user.
func (m *Machine) Authorize(publicKey string) {
	m.t.Helper()
	m.Root("install -d -m 700 -o " + m.User + " " + m.Home + "/.ssh && echo '" + publicKey + "' >> " + m.Home + "/.ssh/authorized_keys && chown " + m.User + " " + m.Home + "/.ssh/authorized_keys")
}

// Listen takes connections at a port on the machine's own loopback, as a program there
// would.
func (m *Machine) Listen() (net.Listener, int) {
	m.t.Helper()
	ln, err := m.root.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		m.t.Fatalf("listen on the SSH test machine: %v", err)
	}
	m.t.Cleanup(func() { _ = ln.Close() })
	return ln, ln.Addr().(*net.TCPAddr).Port
}
