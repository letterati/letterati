// Package spacetest gives a test a connected Space: a user on the
// SSH test machine, a container, or a machine of a Kibotos Cloud for tests, and the daemon, built from this source.
package spacetest

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/keeper"
	"github.com/letterati/letterati/internal/notices"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/daemon"
	"github.com/letterati/letterati/internal/space/kibotostest"
	"github.com/letterati/letterati/internal/testdocker"
	"github.com/letterati/letterati/internal/testpg"
	"github.com/letterati/letterati/internal/testssh"
	"github.com/letterati/letterati/internal/vault"
)

// Daemons builds two versions of the daemon: an upgrade.
var Daemons = sync.OnceValues(func() ([2][]byte, error) {
	var out [2][]byte
	dir, err := os.MkdirTemp("", "spaced")
	if err != nil {
		return out, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	for i := range out {
		path := filepath.Join(dir, "spaced")
		cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags", "-s -w -buildid="+strconv.Itoa(i), "-o", path, "github.com/letterati/letterati/cmd/letterati-spaced")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if b, err := cmd.CombinedOutput(); err != nil {
			return out, fmt.Errorf("%w: %s", err, b)
		}
		if out[i], err = os.ReadFile(path); err != nil {
			return out, err
		}
	}
	return out, nil
})

// Wire passes TCP to the test machine, so a test can break the connection.
type Wire struct {
	ln     net.Listener
	target string

	mu    sync.Mutex
	conns []net.Conn
	// silent swallows everything: a cable pulled out.
	silent bool
}

func newWire(t testing.TB, target string) *Wire {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	w := &Wire{ln: ln, target: target}
	t.Cleanup(func() {
		_ = ln.Close()
		w.Cut()
	})
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", target)
			if err != nil {
				_ = in.Close()
				continue
			}
			w.mu.Lock()
			w.conns = append(w.conns, in, out)
			w.mu.Unlock()
			go w.pass(in, out)
			go w.pass(out, in)
		}
	}()
	return w
}

func (w *Wire) pass(from, to net.Conn) {
	buf := make([]byte, 32<<10)
	for {
		n, err := from.Read(buf)
		w.mu.Lock()
		silent := w.silent
		w.mu.Unlock()
		if n > 0 && !silent {
			_, _ = to.Write(buf[:n])
		}
		if err != nil {
			_ = to.Close()
			return
		}
	}
}

// Cut closes every connection.
func (w *Wire) Cut() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, c := range w.conns {
		_ = c.Close()
	}
	w.conns = nil
}

// Silence swallows everything from now on, or stops doing so.
func (w *Wire) Silence(on bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.silent = on
}

// Fixture is a core's Manager with a database of its own and a machine to
// connect to.
type Fixture struct {
	T *testing.T
	// Clock is the cores'; the wall clock but with InCloud.
	Clock clock.Clock
	// Machine and Wire are New's, and Keeper is WithKeeper's.
	Machine *testssh.Machine
	Wire    *Wire
	Keeper  *testdocker.Keeper
	// Cloud is InCloud's, and Key one of an organisation there. Moving is its clock.
	Cloud  *kibotostest.Service
	Key    string
	Moving *clock.Fake
	Pool   *pgxpool.Pool
	Bell   *bell.Bell
	// KeyFile is the vault's, which the next core Core starts opens.
	KeyFile string
	// Log is where the cores log to; the test's output unless it is changed
	// before one starts.
	Log io.Writer
	// ID is the Space Attach or Connect added, Agent the one Connect gave it
	// to.
	ID    uuid.UUID
	Agent uuid.UUID
	*space.Manager
	// StopCore ends the Manager.
	StopCore func()
}

// New starts a Manager that has no Space yet.
func New(t *testing.T) *Fixture {
	t.Helper()
	m := testssh.New(t)
	f := &Fixture{T: t, Clock: clock.Real{}, Machine: m, Wire: newWire(t, net.JoinHostPort(m.Host, strconv.Itoa(m.Port))), Pool: testpg.Pool(t), Bell: &bell.Bell{}, Log: t.Output(), KeyFile: filepath.Join(t.TempDir(), "key")}
	f.Agent = f.NewAgent()
	f.Core(0)
	return f
}

// WithKeeper starts a Manager that can make containers, and has no machine to
// connect to.
func WithKeeper(t *testing.T) *Fixture {
	t.Helper()
	f := &Fixture{T: t, Clock: clock.Real{}, Keeper: testdocker.New(t, testdocker.Name), Pool: testpg.Pool(t), Bell: &bell.Bell{}, Log: t.Output(), KeyFile: filepath.Join(t.TempDir(), "key")}
	f.Agent = f.NewAgent()
	f.Core(0)
	return f
}

// Organisation is that of InCloud's Key.
const Organisation = "ours"

// InCloud starts a Manager that has a Kibotos Cloud and its key. Its clock, and the
// cloud's, runs as the wall clock does, but for Pass.
func InCloud(t *testing.T) *Fixture {
	t.Helper()
	f := &Fixture{T: t, Pool: testpg.Pool(t), Bell: &bell.Bell{}, Log: t.Output(), KeyFile: filepath.Join(t.TempDir(), "key"), Moving: clock.NewFake(time.Now())}
	f.Clock = f.Moving
	life, over := context.WithCancel(context.Background())
	machines := testdocker.New(t, testdocker.Name)
	f.Cloud = kibotostest.New(life, machines.Client, machines.Mine, f.Clock, slog.New(slog.NewTextHandler(t.Output(), nil)))
	server := httptest.NewUnstartedServer(f.Cloud)
	server.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelDebug)
	server.Start()
	f.Cloud.URL, f.Key = server.URL, f.Cloud.AddKey(Organisation)
	t.Cleanup(func() {
		over()
		f.Cloud.Close()
		server.CloseClientConnections()
		server.Close()
	})
	go func() {
		const step = 10 * time.Millisecond
		for life.Err() == nil {
			time.Sleep(step)
			f.Moving.Advance(step)
		}
	}()
	f.Agent = f.NewAgent()
	if _, err := f.Pool.Exec(t.Context(), "INSERT INTO installation (created_at) VALUES (now())"); err != nil {
		t.Fatal(err)
	}
	f.Core(0)
	if err := f.SetAccount(t.Context(), f.Key); err != nil {
		t.Fatal(err)
	}
	return f
}

// Furnish has the machines of the cloud come with the daemon. To put it there takes
// seconds each time under the race detector, nearly all of them to compress it, so
// only the tests about how a machine is made leave that to the core.
func (f *Fixture) Furnish() {
	f.T.Helper()
	bins, err := Daemons()
	if err != nil {
		f.T.Fatal(err)
	}
	f.Cloud.Furnish(fmt.Sprintf("%s/bin/%s%x", daemon.Directory, daemon.BinaryPrefix, sha256.Sum256(bins[0])), bins[0])
}

// Rent makes a Space that is a machine in the cloud, which has the daemon already,
// waits for it and gives it to Agent alone.
func (f *Fixture) Rent(name string) space.Space {
	f.T.Helper()
	f.Furnish()
	id, err := f.CreateWorkspace(f.T.Context(), name, "", space.Size{})
	if err != nil {
		f.T.Fatal(err)
	}
	f.ID = id
	s := f.Await(space.StateConnected)
	f.Give(id, f.Agent, space.Exclusive)
	return s
}

// Pass lets time pass, faster than it does, but not faster than the core puts off
// that machines stop: it is given the time it needs for that.
func (f *Fixture) Pass(d time.Duration) {
	f.T.Helper()
	for d > 0 {
		step := min(d, time.Minute)
		if f.Cloud.Late() {
			// Slowly, for the core waits by this clock, too.
			step = min(d, 100*time.Millisecond)
			time.Sleep(5 * time.Millisecond)
		}
		f.Moving.Advance(step)
		d -= step
	}
}

// Contain makes a Space that is a container. It need not be there yet.
func (f *Fixture) Contain(name string) uuid.UUID {
	f.T.Helper()
	id, err := f.CreateContainer(f.T.Context(), name)
	if err != nil {
		f.T.Fatal(err)
	}
	f.Keeper.Mine(id)
	return id
}

// NewAgent makes an agent that has no Space.
func (f *Fixture) NewAgent() uuid.UUID {
	f.T.Helper()
	id := uuid.New()
	_, err := f.Pool.Exec(f.T.Context(), `WITH p AS (INSERT INTO persons (id, kind, name, created_at) VALUES ($1, 'agent', 'Test', now()) RETURNING id),
			c AS (INSERT INTO conversations (id, created_at) VALUES ($1, now()) RETURNING id),
			m AS (INSERT INTO members (id, conversation_id, person_id, joined_at) SELECT $1, c.id, p.id, now() FROM p, c),
			a AS (INSERT INTO agents (person_id, main_conversation_id, about, user_name, language) SELECT p.id, c.id, '', '', 'en' FROM p, c RETURNING person_id)
		INSERT INTO agent_versions (agent_id, version, name, about, user_name, by_self, created_at) SELECT a.person_id, 1, 'Test', '', '', false, now() FROM a`, id)
	if err != nil {
		f.T.Fatal(err)
	}
	return id
}

// Core starts a core with one of the daemon's builds; an earlier one stops.
func (f *Fixture) Core(build int) {
	f.T.Helper()
	if f.StopCore != nil {
		f.StopCore()
	}
	bins, err := Daemons()
	if err != nil {
		f.T.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(f.Log, nil))
	v, err := vault.Open(f.KeyFile, log)
	if err != nil {
		f.T.Fatal(err)
	}
	var kept *keeper.Client
	if f.Keeper != nil {
		kept = f.Keeper.Client
	}
	cloud := "http://127.0.0.1:1"
	if f.Cloud != nil {
		cloud = f.Cloud.URL
	}
	f.Manager = space.New(space.Options{
		Keeper: kept, Pool: f.Pool, Vault: v, Clock: f.Clock, Kibotos: cloud, Log: log, Bell: f.Bell, Notices: notices.New(f.Pool, f.Clock, log, f.Bell),
		Daemon: func(arch string) ([]byte, error) {
			if arch != runtime.GOARCH {
				return nil, errors.New("another architecture")
			}
			return bins[build], nil
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m := f.Manager
	go func() {
		m.Run(ctx)
		close(done)
	}()
	var once sync.Once
	f.StopCore = func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
	f.T.Cleanup(f.StopCore)
}

// Place is the machine, over the wire.
func (f *Fixture) Place() space.Place {
	a := f.Wire.ln.Addr().(*net.TCPAddr)
	return space.Place{Name: "Test", Host: "127.0.0.1", Port: a.Port, User: f.Machine.User}
}

// Get returns a Space as the user sees it, or space.ErrNotFound.
func (f *Fixture) Get(id uuid.UUID) (space.Space, error) {
	all, err := f.Spaces(f.T.Context())
	if err != nil {
		return space.Space{}, err
	}
	for _, s := range all {
		if s.ID == id {
			return s, nil
		}
	}
	return space.Space{}, space.ErrNotFound
}

// Await waits for the connection to stand like this.
func (f *Fixture) Await(want space.State) space.Space {
	f.T.Helper()
	return f.AwaitSpace(f.ID, want)
}

// AwaitSpace waits for the connection to a Space to stand like this.
func (f *Fixture) AwaitSpace(id uuid.UUID, want space.State) space.Space {
	f.T.Helper()
	var s space.Space
	// Long, for with all tests at once a machine may take a while to be there.
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		var err error
		if s, err = f.Get(id); err != nil {
			f.T.Fatal(err)
		}
		if s.State == want {
			return s
		}
	}
	f.T.Fatalf("state = %s (%v), want %s", s.State, s.Problem, want)
	return s
}

// Connect connects the test machine and gives it to Agent alone.
func (f *Fixture) Connect() space.Space {
	f.T.Helper()
	s := f.Attach()
	f.Give(s.ID, f.Agent, space.Exclusive)
	return s
}

// Give gives a Space to an agent.
func (f *Fixture) Give(id, agent uuid.UUID, mode space.Mode) {
	f.T.Helper()
	if err := f.Grant(f.T.Context(), id, agent, mode, ""); err != nil {
		f.T.Fatal(err)
	}
}

// Attach connects the test machine; nobody has it yet.
func (f *Fixture) Attach() space.Space {
	f.T.Helper()
	f.ID = f.attach(f.Place(), f.Machine)
	return f.Await(space.StateConnected)
}

// AttachAnother connects another machine under a name; nobody has it yet.
func (f *Fixture) AttachAnother(name string) (space.Space, *testssh.Machine) {
	f.T.Helper()
	m := testssh.New(f.T)
	id := f.attach(space.Place{Name: name, Host: m.Host, Port: m.Port, User: m.User}, m)
	return f.AwaitSpace(id, space.StateConnected), m
}

func (f *Fixture) attach(p space.Place, m *testssh.Machine) uuid.UUID {
	f.T.Helper()
	ctx := f.T.Context()
	id, err := f.Create(ctx, p)
	if err != nil {
		f.T.Fatal(err)
	}
	s := f.AwaitSpace(id, space.StateConfirmHostKey)
	m.Authorize(s.PublicKey)
	if err := f.ConfirmHostKey(ctx, id, s.HostKeyFingerprint); err != nil {
		f.T.Fatal(err)
	}
	return id
}
