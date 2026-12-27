// Package space keeps the core's connections to the Spaces: machines on
// which agents run programs. The user connects one and gives it to an agent
// for its own, or lets some use it (Mode).
//
// What an agent does there it does through As, which looks each time whether
// the agent has the Space, and lets it touch only commands of its own. That
// is what the core allows, not a wall: all agents on a machine are the same
// user there, and what one can reach with a command, so can the others.
//
// What the core does there on the user's own behalf goes through ForUser: the
// coding agents' programs (internal/codingagent). A Space that an agent has to
// itself is closed to it, and what it runs there ends before the agent gets
// it.
//
// The kind of a Space, a machine reached over SSH, a container beside the core or a
// machine of Kibotos Cloud, only decides how to get in (access); everything done there goes through
// the daemon the core installs (internal/space/daemon). Nothing the daemon says
// is trusted: an agent can change it. No secret of the core's goes there, but
// for the credentials made for programs there to call the core with (Call).
package space

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/keeper"
	"github.com/letterati/letterati/internal/notices"
	"github.com/letterati/letterati/internal/vault"
)

// ErrNotFound means that there is no such Space, or none the agent has: an
// agent cannot tell the two apart.
var ErrNotFound = errors.New("no such Space")

// What the user is told of what they entered or asked for.
var (
	ErrName      = errors.New("the name is empty, longer than 40 characters or has a line break")
	ErrNameTaken = errors.New("another Space has this name")
	ErrHost      = errors.New("the host is a name or an address, without a scheme, a user or a port")
	ErrPort      = errors.New("the port is between 1 and 65535")
	ErrUser      = errors.New("the user is empty or has a space in it")
	// ErrFingerprint means that the host answers with another key by now.
	ErrFingerprint = errors.New("this is not the key the host answers with")
)

const (
	kindSSH       = "ssh"
	kindContainer = "container" // as InsertContainer has it
	maxName       = 40
)

// Place is what the user fills in: the Space's name and where it is. A machine
// that the core has made has only the name.
type Place struct {
	Name string
	Host string
	Port int
	User string
}

func checkName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || Clean(name) != name || utf8.RuneCountInString(name) > maxName || strings.ContainsAny(name, "\t\r\n") {
		return name, ErrName
	}
	return name, nil
}

func (p Place) check() (Place, error) {
	name, err := checkName(p.Name)
	if err != nil {
		return p, err
	}
	p.Name, p.Host, p.User = name, strings.TrimSpace(p.Host), strings.TrimSpace(p.User)
	switch {
	case !validHost(p.Host):
		return p, ErrHost
	case p.Port < 1 || p.Port > 65535:
		return p, ErrPort
	case p.User == "" || Clean(p.User) != p.User || strings.ContainsAny(p.User, " \t\r\n"):
		return p, ErrUser
	}
	return p, nil
}

// config is the spaces.config column. A container has nothing but Container, and a
// machine of Kibotos Cloud nothing but Kibotos.
type config struct {
	Container *container `json:"container,omitempty"`
	Kibotos   *workspace `json:"kibotos,omitempty"`

	Host string `json:"host,omitempty"`
	Port int    `json:"port,omitempty"`
	User string `json:"user,omitempty"`
	// PublicKey and HostKey are authorized_keys lines. HostKey is empty
	// until the user confirms it.
	PublicKey string `json:"public_key,omitempty"`
	HostKey   string `json:"host_key,omitempty"`
}

// made says whether the core has the machine made, and nobody has to say where it is
// and how to get in.
func (c config) made() bool { return c.Container != nil || c.Kibotos != nil }

// State is how the connection stands.
type State string

const (
	StateDisabled State = "disabled"
	// StatePreparing is a container that is being made or started, whose image may
	// have to be fetched first, or a machine of Kibotos Cloud that is being made.
	StatePreparing State = "preparing"
	// StateStopped is a machine of Kibotos Cloud that starts as soon as somebody
	// uses it, and StateStarting one that does.
	StateStopped    State = "stopped"
	StateStarting   State = "starting"
	StateConnecting State = "connecting"
	// StateConfirmHostKey waits for the user.
	StateConfirmHostKey State = "confirm_host_key"
	// StateTaken waits for the user: the login user there is registered with
	// another core, or as another Space of this one.
	StateTaken State = "taken"
	// StateKeyLost waits for the user: the private key was sealed with
	// another key file. RenewKey makes a new one.
	StateKeyLost   State = "key_lost"
	StateConnected State = "connected"
	// StateFailed waits for the next try.
	StateFailed State = "failed"
)

// waits reports whether nobody tries to connect until the user did
// something.
func (s State) waits() bool {
	return s == StateDisabled || s == StateStopped || s == StateConfirmHostKey || s == StateTaken || s == StateKeyLost
}

// Info is what the daemon says about its machine.
type Info struct {
	DaemonVersion string
	OS            string
	Arch          string
	Hostname      string
	User          string
	Home          string
	Administrator bool
	DiskFree      uint64
	DiskTotal     uint64
	// SpaceID tells one home directory from another, across upgrades of the
	// daemon: the files the core kept there are where it left them only while
	// it stays the same. A canonical UUID, or empty when the daemon gave
	// none: that says nothing, it is not another one.
	SpaceID string
	// terminalUsed is when something was last typed or shown in a terminal there; zero
	// when there is none.
	terminalUsed time.Time
}

// Space is a Space as the user sees it.
type Space struct {
	ID uuid.UUID
	Place
	// Container is set for one, and Workspace for a machine of Kibotos Cloud. Both
	// are nil for a machine reached over SSH.
	Container *Container
	Workspace *Workspace
	Enabled   bool
	PublicKey string
	CreatedAt time.Time

	State State
	// Problem says why the last try failed, RetryAt when the next one is.
	Problem *Problem
	RetryAt time.Time
	// Failing is why the tries failed so far, while another one is under way: such a Space
	// is no better off than between them. It is nil when nothing has failed since the
	// machine was last there, or since the user last changed something.
	Failing *Problem
	// HostKeyFingerprint waits for the user, or is the confirmed one.
	HostKeyFingerprint string
	// HostKeyChanged means another key was confirmed before.
	HostKeyChanged bool
	// Info and ConnectedAt are set while connected.
	Info        *Info
	ConnectedAt time.Time

	Grants []Grant
	// Connectors is by vendor what holds for its coding agents there.
	Connectors map[string]driver.Connectors
	// Ending is how many commands may still run there that have to end,
	// because the Space was taken back from whoever started them.
	Ending int
	// Terminals is how many of the user's may be open there.
	Terminals int
}

// Options configures a Manager.
type Options struct {
	Pool  *pgxpool.Pool
	Vault *vault.Vault
	Clock clock.Clock
	Log   *slog.Logger
	// Bell rings when something about the Spaces changed.
	Bell *bell.Bell
	// Notices are told of machines that may go on costing; nil when nobody keeps any.
	Notices *notices.Box
	// Daemon returns the daemon the core carries, for a GOARCH.
	Daemon func(arch string) ([]byte, error)
	// Keeper makes the Spaces that are containers; nil when there is none.
	Keeper *keeper.Client
	// Kibotos is the address of the API of Kibotos Cloud.
	Kibotos string
}

// Manager keeps a connection to each Space.
type Manager struct {
	o Options
	// reload asks Run to look at which Spaces there are.
	reload chan struct{}
	// leaving asks it to look at what deleted Spaces have left.
	leaving, leavingCloud chan struct{}

	mu       sync.Mutex
	kept     bool // a keeper has answered
	clouds   *cloud
	machines map[uuid.UUID]*machine
	holds    map[hold]chan struct{} // closed when let go
	// changed is closed and replaced at every change.
	changed  chan struct{}
	revision int64
	onCall   func(context.Context, Call) (Answer, error)
	onAsked  func(context.Context, Asked) (Answer, error)
	onEvent  func(context.Context, ProgramEvent) (string, error)
}

// machine is one Space's connection.
type machine struct {
	// interrupt ends the try or the connection under way; the loop then
	// reads the settings again.
	interrupt context.CancelFunc
	// quit ends the loop: the Space is gone.
	quit context.CancelFunc
	live live
	// failing is why the last try failed. It outlasts live, which is another one with
	// every try, and ends once the machine is there or waits for the user.
	failing *Problem

	// The rest is for a machine that is stopped when nobody uses it (sleeps):
	// how many do something there, when the last one did, and until when the
	// database knows of that. wake has the loop see whether it is to start.
	sleeps          bool
	using           int
	usedAt, notedAt time.Time
	wake            chan struct{}
	// overdue is Kibotos' id of it while it was to be stopped and is not known to have.
	// Only its loop reads and writes that.
	overdue string
}

// live is the part of a Space's state that is not stored.
type live struct {
	state       State
	problem     *Problem
	retryAt     time.Time
	pending     *hostKeyError
	info        *Info
	connectedAt time.Time
	preparing   time.Time // since when
	resting     bool      // stopped for as long as its agent is dormant
	asleep      bool      // stopped until somebody uses it
	conn        *connection
	failing     *Problem // machine.failing, where now has told of it
}

// New returns a Manager; Run connects.
func New(o Options) *Manager {
	return &Manager{
		o: o, reload: make(chan struct{}, 1), leaving: make(chan struct{}, 1), leavingCloud: make(chan struct{}, 1), machines: map[uuid.UUID]*machine{}, holds: map[hold]chan struct{}{}, changed: make(chan struct{}),
		// Another number than any from before a restart.
		revision: o.Clock.Now().UnixMilli(),
	}
}

// Revision is another number whenever something about the Spaces changed,
// but for the free space on their disks.
func (m *Manager) Revision() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.revision
}

// Notify tells whoever watches that something about the Spaces changed. The
// Manager does so for all that goes through it.
func (m *Manager) Notify() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notifyLocked()
}

func (m *Manager) notifyLocked() {
	close(m.changed)
	m.changed = make(chan struct{})
	m.revision++
	m.o.Bell.Ring()
}

// kick makes Run look at the stored Spaces, and the loop of id start over
// with the stored settings.
func (m *Manager) kick(id uuid.UUID) {
	select {
	case m.reload <- struct{}{}:
	default:
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if mc := m.machines[id]; mc != nil {
		mc.live, mc.failing = live{state: StateConnecting}, nil
		mc.interrupt()
	}
	m.notifyLocked()
}

// Enter is how the user gets into a machine that nobody logs in to, since the core
// has made it: a command that runs there what follows it, with a terminal. For a
// container that is run on the computer that Letterati runs on, and for a machine of
// Kibotos Cloud (cloud) wherever its program kibo is signed in. It is empty for any
// other, and for one that is not there yet.
func (m *Manager) Enter(ctx context.Context, id uuid.UUID) (command string, cloud bool, err error) {
	_, c, err := m.load(ctx, id)
	switch {
	case err != nil:
		return "", false, err
	case c.Container != nil && c.Container.Name != "":
		return "docker exec -it " + c.Container.Name, false, nil
	case c.Kibotos != nil && c.Kibotos.ID != "":
		return "kibo exec -it " + c.Kibotos.ID + " --", true, nil
	}
	return "", false, nil
}

// Spaces returns all there are, the oldest first.
func (m *Manager) Spaces(ctx context.Context) ([]Space, error) {
	q := dbq.New(m.o.Pool)
	rows, err := q.ListSpaces(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the Spaces: %w", err)
	}
	// How each stands comes before what is counted. Whatever has to end has ended by the
	// time that a Space is connected; the other way round, one that has just become so
	// would be shown with something left.
	out := make([]Space, len(rows))
	for i, row := range rows {
		if out[i], err = m.space(row); err != nil {
			return nil, err
		}
	}
	granted, err := q.ListGrants(ctx)
	if err != nil {
		return nil, fmt.Errorf("list who has the Spaces: %w", err)
	}
	connectors, err := q.ListConnectors(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the connectors in the Spaces: %w", err)
	}
	ending, err := q.CountEndingProcesses(ctx)
	if err != nil {
		return nil, fmt.Errorf("count what has to end: %w", err)
	}
	terminals, err := q.CountOpenTerminals(ctx)
	if err != nil {
		return nil, fmt.Errorf("count the terminals: %w", err)
	}
	for i := range out {
		s := &out[i]
		for _, g := range granted {
			if g.SpaceID == s.ID {
				s.Grants = append(s.Grants, grant(g))
			}
		}
		for _, c := range connectors {
			if c.ID == s.ID {
				s.Connectors = map[string]driver.Connectors{"codex": driver.Connectors(c.Codex), "claude": driver.Connectors(c.Claude)}
			}
		}
		for _, e := range ending {
			if e.SpaceID == s.ID {
				s.Ending = int(e.Ending)
			}
		}
		for _, t := range terminals {
			if t.SpaceID == s.ID {
				s.Terminals = int(t.Open)
			}
		}
	}
	return out, nil
}

func (m *Manager) space(row dbq.Space) (Space, error) {
	c, err := decode(row)
	if err != nil {
		return Space{}, err
	}
	l := m.now(row)
	s := Space{
		ID: row.ID, Place: Place{Name: row.Name, Host: c.Host, Port: c.Port, User: c.User}, Enabled: row.Enabled, PublicKey: c.PublicKey, CreatedAt: row.CreatedAt,
		State: l.state, Problem: l.problem, RetryAt: l.retryAt, HostKeyFingerprint: fingerprint(c.HostKey), Info: l.info, ConnectedAt: l.connectedAt,
	}
	if c.Container != nil {
		s.Container = &Container{Name: c.Container.Name, PreparingSince: l.preparing}
	}
	if w := c.Kibotos; w != nil {
		s.Workspace = &Workspace{ID: w.ID, Zone: w.Zone, Size: w.Size, Always: w.Always, PreparingSince: l.preparing}
	}
	if l.state == StateConnecting || l.state == StatePreparing || l.state == StateStarting {
		s.Failing = l.failing
	}
	if l.pending != nil {
		s.HostKeyFingerprint, s.HostKeyChanged = l.pending.fingerprint, l.pending.changed
	}
	return s, nil
}

// now is how the connection of a stored Space stands.
func (m *Manager) now(row dbq.Space) live {
	if !row.Enabled {
		return live{state: StateDisabled}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if mc := m.machines[row.ID]; mc != nil {
		l := mc.live
		l.failing = mc.failing
		return l
	}
	return live{state: StateConnecting}
}

func decode(row dbq.Space) (config, error) {
	var c config
	if err := json.Unmarshal(row.Config, &c); err != nil {
		return c, fmt.Errorf("the settings of Space %s: %w", row.ID, err)
	}
	return c, nil
}

// load reads one Space's stored settings.
func (m *Manager) load(ctx context.Context, id uuid.UUID) (dbq.Space, config, error) {
	row, err := dbq.New(m.o.Pool).GetSpace(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, config{}, ErrNotFound
	}
	if err != nil {
		return row, config{}, fmt.Errorf("read Space %s: %w", id, err)
	}
	c, err := decode(row)
	return row, c, err
}

// nameTaken turns the clash of two names into the user's mistake.
func nameTaken(err error) error {
	if e, ok := errors.AsType[*pgconn.PgError](err); ok && e.ConstraintName == "spaces_name" {
		return ErrNameTaken
	}
	return err
}

// sealName is what the vault binds a Space's private key to.
func sealName(id uuid.UUID) string { return "space:" + id.String() }

// Create adds a Space with a key pair of its own and returns its id. No
// agent has it yet.
func (m *Manager) Create(ctx context.Context, p Place) (uuid.UUID, error) {
	p, err := p.check()
	if err != nil {
		return uuid.Nil, err
	}
	private, public, err := newKeyPair()
	if err != nil {
		return uuid.Nil, err
	}
	raw, err := json.Marshal(config{Host: p.Host, Port: p.Port, User: p.User, PublicKey: public})
	if err != nil {
		return uuid.Nil, err
	}
	id := uuid.New()
	err = nameTaken(dbq.New(m.o.Pool).InsertSpace(ctx, dbq.InsertSpaceParams{
		ID: id, Name: p.Name, Kind: kindSSH, Config: raw, PrivateKey: m.o.Vault.Seal(sealName(id), private), Now: m.o.Clock.Now(),
	}))
	if err != nil {
		return uuid.Nil, fmt.Errorf("add a Space: %w", err)
	}
	m.o.Log.Info("space added", "space", id)
	m.kick(id)
	return id, nil
}

// modify changes a stored Space. last runs right before the change counts.
func (m *Manager) modify(ctx context.Context, id uuid.UUID, change func(*dbq.Space, *config) error, last func()) error {
	return db.InTx(ctx, m.o.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		row, err := lockSpace(ctx, q, id)
		if err != nil {
			return err
		}
		c, err := decode(row)
		if err != nil {
			return err
		}
		if err := change(&row, &c); err != nil {
			return err
		}
		raw, err := json.Marshal(c)
		if err != nil {
			return err
		}
		err = q.UpdateSpace(ctx, dbq.UpdateSpaceParams{ID: id, Name: row.Name, Enabled: row.Enabled, Config: raw, PrivateKey: row.PrivateKey})
		if err != nil {
			return fmt.Errorf("change Space %s: %w", id, nameTaken(err))
		}
		if last != nil {
			last()
		}
		return nil
	})
}

func lockSpace(ctx context.Context, q *dbq.Queries, id uuid.UUID) (dbq.Space, error) {
	row, err := q.LockSpace(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, ErrNotFound
	}
	return row, err
}

// release gives up the login user a Space is connected to, so that it can be
// connected again as another Space, and reports whether it did. It comes
// before the change in the database counts: a core that is killed in between
// still knows the Space, and takes the user again. The other way round the
// registration would stay for good.
func (m *Manager) release(ctx context.Context, id uuid.UUID, conn *connection) bool {
	if conn == nil {
		return false
	}
	if err := conn.access.release(ctx); err != nil {
		m.o.Log.Warn("give up a space's registration", "space", id, "err", err)
		return false
	}
	return true
}

// Update changes the name and the place. Another host or port is another
// machine: its key has to be confirmed again. The user there before is given
// up when it is connected; what runs there goes on.
func (m *Manager) Update(ctx context.Context, id uuid.UUID, p Place) error {
	ctx = context.WithoutCancel(ctx)
	moved := false
	err := m.modify(ctx, id, func(row *dbq.Space, c *config) (err error) {
		if c.made() {
			row.Name, err = checkName(p.Name)
			return err
		}
		if p, err = p.check(); err != nil {
			return err
		}
		if p.Host != c.Host || p.Port != c.Port {
			c.HostKey = ""
		}
		moved = p.Host != c.Host || p.Port != c.Port || p.User != c.User
		row.Name, c.Host, c.Port, c.User = p.Name, p.Host, p.Port, p.User
		return nil
	}, func() {
		if moved {
			conn, _ := m.connection(id)
			m.release(ctx, id, conn)
		}
	})
	// Also when it failed: the user there may have been given up.
	if moved {
		m.kick(id)
	} else {
		m.Notify()
	}
	return err
}

// SetEnabled connects or disconnects. Programs on a machine go on, but one that the
// core has made is stopped, and may start again when it is enabled.
func (m *Manager) SetEnabled(ctx context.Context, id uuid.UUID, enabled bool) error {
	err := m.modify(ctx, id, func(row *dbq.Space, _ *config) error {
		row.Enabled = enabled
		return nil
	}, nil)
	if err != nil {
		return err
	}
	m.o.Log.Info("space switched", "space", id, "enabled", enabled)
	m.kick(id)
	return nil
}

// RenewKey makes a new key pair and returns the public one. The Space
// connects again once that is on the machine.
func (m *Manager) RenewKey(ctx context.Context, id uuid.UUID) (string, error) {
	private, public, err := newKeyPair()
	if err != nil {
		return "", err
	}
	err = m.modify(ctx, id, func(row *dbq.Space, c *config) error {
		if c.made() {
			return ErrKind
		}
		row.PrivateKey, c.PublicKey = m.o.Vault.Seal(sealName(id), private), public
		return nil
	}, nil)
	if err != nil {
		return "", err
	}
	m.o.Log.Info("space has a new key pair", "space", id)
	m.kick(id)
	return public, nil
}

// ConfirmHostKey accepts the key the host answered with. The fingerprint is
// the one the user saw: if the host has answered with another key since,
// nothing is accepted.
func (m *Manager) ConfirmHostKey(ctx context.Context, id uuid.UUID, fingerprint string) error {
	m.mu.Lock()
	var pending *hostKeyError
	if mc := m.machines[id]; mc != nil {
		pending = mc.live.pending
	}
	m.mu.Unlock()
	err := m.modify(ctx, id, func(_ *dbq.Space, c *config) error {
		if c.made() {
			return ErrKind
		}
		// The place may have changed since the host answered.
		if pending == nil || pending.fingerprint != fingerprint || c.Host != pending.host || c.Port != pending.port {
			return ErrFingerprint
		}
		c.HostKey = pending.key
		return nil
	}, nil)
	if err != nil {
		return err
	}
	m.o.Log.Info("space host key confirmed", "space", id, "fingerprint", fingerprint)
	m.kick(id)
	return nil
}

// Retry tries to connect to a Space now; while connected it does nothing.
func (m *Manager) Retry(ctx context.Context, id uuid.UUID) error {
	if _, _, err := m.load(ctx, id); err != nil {
		return err
	}
	if _, err := m.connection(id); err != nil {
		m.kick(id)
	}
	return nil
}
