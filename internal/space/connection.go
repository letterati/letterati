package space

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/notices"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
	"github.com/letterati/letterati/rpc/letterati/space/v1/spacev1connect"
)

const (
	// Doubling from one second stays clear of OpenSSH's PerSourcePenalties,
	// which shut out an address that fails to log in too often.
	firstRetry = time.Second
	lastRetry  = time.Minute
	// steady is how long a connection must last to count as a good one.
	steady       = time.Minute
	checkTimeout = 10 * time.Second
	// tidyRetry comes before ending commands again that did not end.
	tidyRetry   = 5 * time.Minute
	forgetEvery = time.Hour
	// maxMessage caps one message from the daemon.
	maxMessage = 4 << 20
)

// checkEvery is how often the daemon is asked whether it is still there. The
// tests shorten it.
var checkEvery = 15 * time.Second

// ProblemKind is why a Space does not connect.
type ProblemKind string

const (
	// ProblemOther is a failure of the core's own; its log says more.
	ProblemOther       ProblemKind = "other"
	ProblemUnreachable ProblemKind = "unreachable"
	ProblemHandshake   ProblemKind = "handshake"
	// ProblemKeyRefused means that the public key is not in the user's
	// authorized_keys, or that there is no such user.
	ProblemKeyRefused ProblemKind = "key_refused"
	// ProblemUnsupported means that the machine is not Linux on x86_64 or
	// arm64.
	ProblemUnsupported ProblemKind = "unsupported"
	// ProblemInstall means that the daemon could not be put there or started.
	ProblemInstall ProblemKind = "install"
	// ProblemForwarding means that sshd does not forward to unix sockets.
	ProblemForwarding ProblemKind = "forwarding"
	// ProblemDaemon means that the daemon does not answer.
	ProblemDaemon ProblemKind = "daemon"
	// ProblemNoDaemon means that this core carries no daemon.
	ProblemNoDaemon ProblemKind = "no_daemon"
	// ProblemLost means that the connection was there and broke.
	ProblemLost ProblemKind = "lost"
	// ProblemKeeper means that the keeper of the containers does not answer.
	// The rest are what it says: that the image cannot be had, that a disk is
	// full, and that Docker does not do what it is asked to.
	ProblemKeeper ProblemKind = "keeper"
	ProblemImage  ProblemKind = "image"
	ProblemRoom   ProblemKind = "room"
	ProblemDocker ProblemKind = "docker"
	// The rest is about a machine of Kibotos Cloud. ProblemAPIKey means that the key
	// is not accepted, ProblemPermission that it may not do what is needed, and
	// ProblemLimit that the organisation has reached a limit or may not go on.
	ProblemAPIKey     ProblemKind = "api_key"
	ProblemPermission ProblemKind = "permission"
	ProblemLimit      ProblemKind = "limit"
	// ProblemCapacity means that there is no room in the zone, or that it is closed.
	ProblemCapacity ProblemKind = "capacity"
	// ProblemCloud means that Kibotos Cloud does not answer, or not now.
	ProblemCloud ProblemKind = "cloud"
	// ProblemGone means that there is no such machine any more, or that this key
	// does not see it. Nothing is made in its place unless the user wants it.
	ProblemGone ProblemKind = "gone"
	// ProblemFailed means that the machine does not start or that Kibotos Cloud
	// refuses, for another reason.
	ProblemFailed ProblemKind = "failed"
)

// Problem is why a Space did not connect.
type Problem struct {
	Kind ProblemKind
	// Detail is what the system or the machine said.
	Detail string
}

// lasts says that it does not pass quickly by itself.
func (p *Problem) lasts() bool {
	switch p.Kind {
	case ProblemAPIKey, ProblemPermission, ProblemLimit, ProblemCapacity, ProblemGone, ProblemFailed:
		return true
	}
	return false
}

func (p *Problem) Error() string { return string(p.Kind) + ": " + p.Detail }

// problem says what kind of failure an error is, unless it does itself.
func problem(kind ProblemKind, err error) error {
	if p, ok := errors.AsType[*Problem](err); ok {
		return p
	}
	return &Problem{Kind: kind, Detail: say(err.Error(), maxReason)}
}

// connection is an open connection with a daemon that answers.
type connection struct {
	access access
	client spacev1connect.DaemonServiceClient
	// forwards takes requests that are not for the daemon itself. A WebSocket among
	// them needs a stream of its own, and so each has one.
	forwards *http.Transport
	// doubt asks for a check now.
	doubt chan struct{}
}

func connectDaemon(a access) (*connection, func()) {
	protocols := &http.Protocols{}
	protocols.SetUnencryptedHTTP2(true)
	t := &http.Transport{Protocols: protocols, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return a.dial(ctx) }}
	client := spacev1connect.NewDaemonServiceClient(&http.Client{Transport: t}, "http://space", connect.WithReadMaxBytes(maxMessage))
	c := &connection{access: a, client: client, forwards: forwards(a), doubt: make(chan struct{}, 1)}
	return c, func() {
		t.CloseIdleConnections()
		c.forwards.CloseIdleConnections()
	}
}

// check has the connection looked at now, with all that is left to do there.
func (c *connection) check() {
	select {
	case c.doubt <- struct{}{}:
	default:
	}
}

func (c *connection) status(ctx context.Context, now time.Time) (*Info, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	res, err := c.client.GetStatus(ctx, connect.NewRequest(&spacev1.GetStatusRequest{}))
	if err != nil {
		return nil, err
	}
	s := res.Msg
	info := &Info{
		DaemonVersion: say(s.GetVersion(), maxWord), OS: say(s.GetOs(), maxWord), Arch: say(s.GetArch(), maxWord), Hostname: say(s.GetHostname(), maxWord),
		User: say(s.GetUser(), maxWord), Home: say(s.GetHome(), maxPath),
		Administrator: s.GetAdministrator(), DiskFree: s.GetDiskFreeBytes(), DiskTotal: s.GetDiskTotalBytes(),
	}
	if id, err := uuid.Parse(s.GetSpaceId()); err == nil {
		info.SpaceID = id.String()
	}
	if idle := s.GetTerminalsIdle(); idle != nil {
		info.terminalUsed = now.Add(-max(idle.AsDuration(), 0))
	}
	return info, nil
}

// Run keeps a connection to each Space until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { m.runKeeper(ctx) })
	wg.Go(func() { m.runLeaving(ctx) })
	wg.Go(func() { m.runFetching(ctx) })
	for {
		rows, err := dbq.New(m.o.Pool).ListSpaces(ctx)
		if err == nil {
			m.track(ctx, &wg, rows)
		} else if ctx.Err() == nil {
			m.o.Log.Error("list the spaces", "err", err)
		}
		var again <-chan time.Time
		if err != nil {
			again = m.o.Clock.After(firstRetry)
		}
		select {
		case <-ctx.Done():
			return
		case <-m.reload:
		case <-again:
		}
	}
}

// track starts a loop for each stored Space that has none, and ends those
// of the Spaces that are gone.
func (m *Manager) track(ctx context.Context, wg *sync.WaitGroup, rows []dbq.Space) {
	m.mu.Lock()
	defer m.mu.Unlock()
	stored := map[uuid.UUID]bool{}
	for _, row := range rows {
		stored[row.ID] = true
		if m.machines[row.ID] != nil {
			continue
		}
		own, quit := context.WithCancel(ctx)
		mc := &machine{interrupt: func() {}, quit: quit, live: live{state: StateConnecting}, sleeps: row.Kind == kindKibotos, wake: make(chan struct{}, 1)}
		m.machines[row.ID] = mc
		wg.Go(func() { m.keep(own, row.ID, mc) })
	}
	for id, mc := range m.machines {
		if !stored[id] {
			mc.quit()
			delete(m.machines, id)
		}
	}
	m.notifyLocked()
}

// keep keeps the connection to one Space until ctx ends.
func (m *Manager) keep(ctx context.Context, id uuid.UUID, mc *machine) {
	retry := firstRetry
	for ctx.Err() == nil {
		round, cancel := context.WithCancel(ctx)
		m.mu.Lock()
		mc.interrupt = cancel
		m.mu.Unlock()
		// From here on a change ends this round, so the settings read below
		// are never older than the last change.
		begin := m.o.Clock.Now()
		err := m.round(round, id, mc)
		if round.Err() != nil || m.o.Clock.Now().Sub(begin) > steady {
			retry = firstRetry
		}
		if err != nil && round.Err() == nil {
			why, ok := errors.AsType[*Problem](err)
			if !ok {
				why = &Problem{Kind: ProblemOther}
			}
			if why.lasts() {
				retry = lastRetry
			}
			m.o.Log.Warn("space connection", "space", id, "err", err, "retry_in", retry)
			if mc.overdue != "" && retry == lastRetry {
				m.mayCost(ctx, id, notices.Stopping, mc.overdue, err)
			}
			if why.Kind == ProblemKeeper && m.o.Keeper != nil {
				m.setIn(round, mc, live{state: StateFailed, problem: why})
				m.awaitKeeper(round)
			} else {
				m.setIn(round, mc, live{state: StateFailed, problem: why, retryAt: m.o.Clock.Now().Add(retry)})
				_ = clock.Sleep(round, m.o.Clock, retry)
				retry = min(retry*2, lastRetry)
			}
		}
		cancel()
	}
	// Gone: whoever waits for it stops waiting.
	m.mu.Lock()
	mc.live = live{state: StateDisabled}
	m.notifyLocked()
	m.mu.Unlock()
}

// setIn changes the state unless the round is over: kick has set it then.
func (m *Manager) setIn(round context.Context, mc *machine, l live) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if round.Err() == nil {
		mc.live = l
		switch {
		case l.state == StateFailed:
			mc.failing = l.problem
		case l.state == StateConnected || l.state.waits():
			mc.failing = nil
		}
		m.notifyLocked()
	}
}

// setInfo keeps what the daemon says now. The free space changes all the
// time; nobody is told of that alone.
func (m *Manager) setInfo(round context.Context, mc *machine, info *Info) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if round.Err() != nil {
		return
	}
	if info.terminalUsed.After(mc.usedAt) {
		// A terminal is used as long as somebody types there, or a program still says
		// something.
		mc.usedAt = info.terminalUsed
	}
	before, now := *mc.live.info, *info
	mc.live.info = info
	before.DiskFree, now.DiskFree = 0, 0
	before.terminalUsed, now.terminalUsed = time.Time{}, time.Time{}
	if before != now {
		m.notifyLocked()
	}
}

// round connects once and stays as long as it lasts.
func (m *Manager) round(ctx context.Context, id uuid.UUID, mc *machine) error {
	// stand waits for the user to do something: trying again by itself would
	// not help.
	stand := func(l live) error {
		m.setIn(ctx, mc, l)
		<-ctx.Done()
		return nil
	}
	row, c, err := m.load(ctx, id)
	resting := false
	if err == nil {
		resting, err = dbq.New(m.o.Pool).IsResting(ctx, id)
	}
	if errors.Is(err, ErrNotFound) || err == nil && (!row.Enabled || resting) {
		m.setIn(ctx, mc, live{state: StateDisabled, resting: resting})
		if resting {
			// Until now the connection could still be found, and Follow leaves it to
			// that to notice when the agent is back. Nobody listens there any more.
			if still, err := dbq.New(m.o.Pool).IsResting(ctx, id); err != nil || !still {
				return err
			}
		}
		if c.Container != nil {
			m.stopContainer(ctx, id)
		}
		if c.Kibotos != nil {
			return m.roundWorkspace(ctx, id, mc, *c.Kibotos, true, stand)
		}
		<-ctx.Done()
		return nil
	}
	if err != nil {
		return err
	}
	if c.Kibotos != nil {
		return m.roundWorkspace(ctx, id, mc, *c.Kibotos, false, stand)
	}
	m.setIn(ctx, mc, live{state: StateConnecting})
	if c.Container != nil {
		a, err := m.openContainer(ctx, id, *c.Container, mc)
		if errors.Is(err, ErrNotFound) {
			return stand(live{state: StateDisabled})
		}
		if err != nil {
			return err
		}
		return m.stay(ctx, id, mc, a, stand)
	}
	key, err := m.o.Vault.Open(sealName(id), row.PrivateKey)
	if err != nil {
		m.o.Log.Warn("the space's private key does not open; it needs a new one", "space", id)
		return stand(live{state: StateKeyLost})
	}
	a, err := openSSH(ctx, sshTarget{id: id, host: c.Host, port: c.Port, user: c.User, hostKey: c.HostKey, privateKey: key, daemon: m.o.Daemon})
	if pending, ok := errors.AsType[*hostKeyError](err); ok {
		pending.host, pending.port = c.Host, c.Port
		return stand(live{state: StateConfirmHostKey, pending: pending})
	}
	if err != nil {
		return err
	}
	return m.stay(ctx, id, mc, a, stand)
}

// stay has the daemon run where a leads, and stays connected to it as long as
// that lasts.
func (m *Manager) stay(ctx context.Context, id uuid.UUID, mc *machine, a access, stand func(live) error) error {
	defer a.close()
	taken := func() error {
		a.close()
		m.o.Log.Warn("the space is registered elsewhere", "space", id)
		return stand(live{state: StateTaken})
	}
	if err := a.start(ctx); errors.Is(err, errTaken) {
		return taken()
	} else if err != nil {
		return err
	}
	conn, closeIdle := connectDaemon(a)
	defer closeIdle()
	info, err := conn.status(ctx, m.o.Clock.Now())
	if err != nil {
		return problem(ProblemDaemon, err)
	}
	// Before anybody can use it: what an agent that lost the Space left there
	// must not run beside the next one's. Commands that do not end keep nobody
	// out, though.
	var tidyAt, forgetAt time.Time
	tidy := func() {
		now := m.o.Clock.Now()
		if !now.Before(tidyAt) {
			if err := m.tidy(ctx, id, conn); err != nil && ctx.Err() == nil {
				m.o.Log.Warn("end the commands left in a space", "space", id, "err", err)
				tidyAt = now.Add(tidyRetry)
			}
		}
		if !now.Before(forgetAt) {
			if err := m.forget(ctx, id, conn); err != nil && ctx.Err() == nil {
				m.o.Log.Warn("forget the old commands of a space", "space", id, "err", err)
			}
			forgetAt = now.Add(forgetEvery)
		}
	}
	tidy()
	m.o.Log.Info("space connected", "space", id, "daemon", info.DaemonVersion, "arch", info.Arch)
	m.setIn(ctx, mc, live{state: StateConnected, conn: conn, connectedAt: m.o.Clock.Now(), info: info})
	var listening sync.WaitGroup
	defer listening.Wait()
	hearing, deaf := context.WithCancel(ctx)
	defer deaf()
	listening.Go(func() { m.listen(hearing, id, conn) })
	listening.Go(func() { m.collect(hearing, id, conn) })
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-a.done():
			return problem(ProblemLost, errors.New("the connection is closed"))
		case <-conn.doubt:
		case <-m.o.Clock.After(checkEvery):
		}
		info, err := conn.status(ctx, m.o.Clock.Now())
		if err != nil && ctx.Err() == nil {
			// An agent can stop the daemon; the way in is still open, so
			// start it again.
			m.o.Log.Warn("space daemon does not answer", "space", id, "err", err)
			if err := a.start(ctx); errors.Is(err, errTaken) {
				return taken()
			} else if err != nil {
				return err
			}
			if info, err = conn.status(ctx, m.o.Clock.Now()); err != nil {
				return problem(ProblemDaemon, err)
			}
		} else if err := a.claim(ctx); errors.Is(err, errTaken) {
			return taken()
		} else if err != nil && !errors.Is(err, errReleased) && ctx.Err() == nil {
			// The daemon answers: what it does goes on.
			m.o.Log.Warn("check the space's registration", "space", id, "err", err)
		}
		if ctx.Err() == nil {
			m.setInfo(ctx, mc, info)
			tidy()
			// Only now, so that its commands were ended and did not get lost.
			if resting, err := dbq.New(m.o.Pool).IsResting(ctx, id); err == nil && resting {
				return nil // to the next round, which stops it
			}
			if w, ok := a.(*workspaceAccess); ok && !w.goesOn(ctx) {
				return nil // likewise
			}
		}
	}
}

// connection returns a Space's open connection, or ErrNotConnected.
func (m *Manager) connection(id uuid.UUID) (*connection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if mc := m.machines[id]; mc != nil && mc.live.conn != nil {
		return mc.live.conn, nil
	}
	return nil, ErrNotConnected
}

// failed turns a call's error into one for the caller. An error the daemon
// itself answered with keeps its text and one of two meanings; whatever
// else it claims must not pass for the core's own.
func (c *connection) failed(err error) error {
	if err == nil {
		return nil
	}
	if connect.CodeOf(err) == connect.CodeUnimplemented {
		// There is a daemon of another version for as long as it takes to replace it.
		c.check()
		return &InvalidError{Reason: "the program of Letterati on the machine is of another version"}
	}
	if broken(err) {
		c.check()
		return fmt.Errorf("%w: %w", ErrNotConnected, err)
	}
	ce, ok := errors.AsType[*connect.Error](err)
	if !ok || !connect.IsWireError(err) {
		return err
	}
	said := &InvalidError{Reason: say(ce.Message(), maxReason)}
	switch ce.Code() {
	case connect.CodeNotFound:
		said.is = ErrMissing
	case connect.CodeAlreadyExists:
		said.is = ErrFileExists
	case connect.CodeOutOfRange:
		said.is = ErrOutside
	}
	return said
}

// broken reports whether the call failed on the way, not at the daemon.
func broken(err error) bool {
	ce, ok := errors.AsType[*connect.Error](err)
	return ok && !connect.IsWireError(err) && ce.Code() != connect.CodeCanceled && ce.Code() != connect.CodeDeadlineExceeded
}

// Bounds on what the daemon says of itself, in characters.
const (
	maxWord   = 200
	maxReason = 500
	maxPath   = 4096
)

// Clean makes text from a machine fit to be stored and shown: the database
// takes no NUL, and no bytes that are not UTF-8.
func Clean(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "\uFFFD")
}

// say is Clean for something short: of more than n characters, the first are
// kept.
func say(s string, n int) string {
	s = Clean(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
