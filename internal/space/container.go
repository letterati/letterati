package space

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/keeper"
	"github.com/letterati/letterati/internal/rooms"
)

// The second kind of Space is a container on the Docker of the machine that
// Letterati runs on. The core cannot make one itself: it asks the keeper
// (internal/keeper), which alone holds Docker, and by the Space's id alone.
//
// The row in the database says what is to be there, and each round of the
// Space's loop (connection.go) sees to it from the beginning. So it does not
// matter where a core or a keeper was killed, or who took a container away. A
// deleted Space leaves a row of its own until its container is gone (takeAway).

var (
	// ErrNoContainers means that this core has no keeper to ask for one.
	ErrNoContainers = errors.New("this core cannot make containers")
	// ErrKind means that there is no such thing for this kind of Space.
	ErrKind = errors.New("not for this kind of Space")
)

const (
	// lookForKeeper is how often a keeper that is away is asked for.
	lookForKeeper = time.Second
	// takeAwayWithin is how long whoever deletes a Space waits for its
	// container to be gone. After that it goes on without them.
	takeAwayWithin = 20 * time.Second
)

// container is what is stored of one, in spaces.config.
type container struct {
	// ID is Docker's id of the one last seen. Another one has nothing any more
	// of what was installed. Empty until it was there for the first time.
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	// Anew says that it is to be made anew, which the user asked for.
	Anew bool `json:"anew,omitempty"`
	// Letter is the agent whose first letter it came with.
	Letter uuid.UUID `json:"letter,omitzero"`
}

// Container is what the user sees of one.
type Container struct {
	// Name is what Docker calls it; empty until it is there.
	Name string
	// PreparingSince is when the core began to prepare it, while it does.
	PreparingSince time.Time
}

// MakesContainers reports whether there is a keeper to make them. It stays so
// once one has answered: a keeper may be away for a moment.
func (m *Manager) MakesContainers() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.kept
}

// CreateContainer adds a Space that is a container of its own and returns its
// id. It is prepared from then on; no agent has it yet.
func (m *Manager) CreateContainer(ctx context.Context, name string) (uuid.UUID, error) {
	if m.o.Keeper == nil {
		return uuid.Nil, ErrNoContainers
	}
	name, err := checkName(name)
	if err != nil {
		return uuid.Nil, err
	}
	id := uuid.New()
	n, err := insertContainer(ctx, dbq.New(m.o.Pool), id, name, container{}, m.o.Clock.Now())
	if err == nil && n == 0 {
		err = ErrNameTaken
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("add a container: %w", err)
	}
	m.o.Log.Info("container added", "space", id)
	m.kick(id)
	return id, nil
}

func insertContainer(ctx context.Context, q *dbq.Queries, id uuid.UUID, name string, c container, now time.Time) (int64, error) {
	raw, err := json.Marshal(config{Container: &c})
	if err != nil {
		return 0, err
	}
	return q.InsertContainer(ctx, dbq.InsertContainerParams{ID: id, Name: name, Config: raw, Now: now})
}

// Rebuild makes a container anew from the newest image. The home stays; all
// else there is gone, and what runs ends. The agents that have it are told.
func (m *Manager) Rebuild(ctx context.Context, id uuid.UUID) error {
	err := m.modify(ctx, id, func(_ *dbq.Space, c *config) error {
		if c.Container == nil {
			return ErrKind
		}
		c.Container.Anew = true
		return nil
	}, nil)
	if err != nil {
		return err
	}
	m.o.Log.Info("container is to be made anew", "space", id)
	m.kick(id)
	return nil
}

// GiveOwn gives an agent a machine of its own as its main Space, along with its
// first letter and in the same transaction: a container, or where the user chose
// so, one of Kibotos Cloud. One that came with that letter before it was written
// anew stays, and is called what the agent now is. Where none can be made it does
// nothing. Look comes after the transaction.
func (m *Manager) GiveOwn(ctx context.Context, tx pgx.Tx, agent uuid.UUID, name string) error {
	q := dbq.New(tx)
	// Without an account, a container is what is chosen.
	first, err := q.GetFirstMachine(ctx)
	if err != nil {
		return fmt.Errorf("read what a new agent's machine is: %w", err)
	}
	if first == kindContainer && m.o.Keeper == nil {
		return nil
	}
	have, err := q.ListMachinesOfLetter(ctx, agent)
	if err != nil {
		return fmt.Errorf("look for the machine of agent %s: %w", agent, err)
	}
	id := uuid.New()
	if len(have) > 0 {
		id = have[0]
	}
	name = strings.Join(strings.Fields(Clean(name)), " ")
	for i := 1; ; i++ {
		called := numbered(name, i)
		var n int64
		switch {
		case len(have) > 0:
			n, err = q.RenameSpaceIfFree(ctx, dbq.RenameSpaceIfFreeParams{ID: id, Name: called})
		case first == kindKibotos:
			n, err = insertWorkspace(ctx, q, id, called, workspace{Size: UsualSize, Letter: agent}, m.o.Clock.Now())
		default:
			n, err = insertContainer(ctx, q, id, called, container{Letter: agent}, m.o.Clock.Now())
		}
		if err != nil {
			return fmt.Errorf("give agent %s a machine: %w", agent, err)
		}
		if n > 0 {
			break
		}
	}
	if len(have) > 0 {
		return nil
	}
	others, err := q.HasExclusiveSpace(ctx, agent)
	if err != nil {
		return err
	}
	return q.PutGrant(ctx, dbq.PutGrantParams{SpaceID: id, AgentID: agent, Mode: string(Exclusive), Main: !others, Now: m.o.Clock.Now()})
}

// numbered is a name with a number behind it from the second on, as long as a
// name may be.
func numbered(name string, n int) string {
	end := ""
	if n > 1 {
		end = fmt.Sprintf(" %d", n)
	}
	r := []rune(name)
	return strings.TrimSpace(string(r[:min(len(r), maxName-len(end))])) + end
}

// TakeOwn takes back what GiveOwn gave, with a letter that nobody has read. A
// machine the user has put to another use since stays theirs.
func (m *Manager) TakeOwn(ctx context.Context, tx pgx.Tx, agent uuid.UUID) error {
	q := dbq.New(tx)
	have, err := q.ListMachinesOfLetter(ctx, agent)
	if err != nil {
		return fmt.Errorf("look for the machine of agent %s: %w", agent, err)
	}
	for _, id := range have {
		if err := m.leave(ctx, q, id); err != nil {
			return err
		}
		if err := q.DeleteSpace(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// leave writes down what a Space that is being deleted leaves: a machine that the
// core had made, which is to be deleted too. The Space must be locked, or nobody
// else know of it.
func (m *Manager) leave(ctx context.Context, q *dbq.Queries, id uuid.UUID) error {
	row, err := lockSpace(ctx, q, id)
	if err != nil {
		return err
	}
	c, err := decode(row)
	if err != nil {
		return err
	}
	now := m.o.Clock.Now()
	switch w := c.Kibotos; {
	case c.Container != nil:
		return q.AddContainerCleanup(ctx, dbq.AddContainerCleanupParams{SpaceID: id, Now: now})
	case w != nil && (w.Request != "" || w.ID != ""):
		return q.AddWorkspaceCleanup(ctx, dbq.AddWorkspaceCleanupParams{SpaceID: id, WorkspaceID: w.ID, AccountID: w.Account, Now: now})
	}
	return nil
}

// Look has the Manager see what has changed in the database.
func (m *Manager) Look() {
	for _, c := range []chan struct{}{m.reload, m.leaving, m.leavingCloud} {
		select {
		case c <- struct{}{}:
		default:
		}
	}
	m.Notify()
}

// keeperProblem says of the keeper's error what kind of problem it is.
func keeperProblem(err error) error {
	why, ok := errors.AsType[*keeper.Error](err)
	if !ok {
		return err
	}
	kind := map[keeper.Kind]ProblemKind{keeper.Away: ProblemKeeper, keeper.Image: ProblemImage, keeper.Room: ProblemRoom, keeper.Stopped: ProblemLost}[why.Kind]
	if kind == "" {
		kind = ProblemDocker
	}
	return problem(kind, errors.New(why.Detail))
}

// openContainer makes sure that a Space's container is there and runs, and is
// made anew when that was asked for.
func (m *Manager) openContainer(ctx context.Context, id uuid.UUID, c container, mc *machine) (access, error) {
	k := m.o.Keeper
	if k == nil {
		return nil, problem(ProblemKeeper, ErrNoContainers)
	}
	now, err := k.State(ctx, id)
	if err != nil {
		return nil, keeperProblem(err)
	}
	if !now.Running || c.Anew {
		// The image alone may take minutes.
		m.setIn(ctx, mc, live{state: StatePreparing, preparing: m.o.Clock.Now()})
		make := k.Start
		if c.Anew {
			make = k.Rebuild
		}
		if now, err = make(ctx, id); err != nil {
			return nil, keeperProblem(err)
		}
		m.setIn(ctx, mc, live{state: StateConnecting})
	}
	if now.ID != c.ID || now.Name != c.Name || c.Anew {
		if err := m.arrived(ctx, id, now); err != nil {
			return nil, err
		}
	}
	return &containerAccess{id: id, keeper: k, daemon: m.o.Daemon, gone: make(chan struct{})}, nil
}

// arrived writes down which container a Space has now. When it had another one
// before, whoever has the Space is told in the same transaction, and so once.
func (m *Manager) arrived(ctx context.Context, id uuid.UUID, now keeper.Machine) error {
	err := db.InTx(ctx, m.o.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Whoever writes a letter holds this first and then the Space.
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		row, err := lockSpace(ctx, q, id)
		if err != nil {
			return err
		}
		c, err := decode(row)
		if err != nil {
			return err
		}
		before := c.Container.ID
		c.Container.ID, c.Container.Name, c.Container.Anew = now.ID, now.Name, false
		raw, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if err := q.UpdateSpace(ctx, dbq.UpdateSpaceParams{ID: id, Name: row.Name, Enabled: row.Enabled, Config: raw}); err != nil {
			return err
		}
		if before == "" || before == now.ID {
			return nil
		}
		grants, err := q.ListGrantsOf(ctx, id)
		if err != nil {
			return err
		}
		for _, g := range grants {
			if err := rooms.Rebuilt(ctx, tx, g.AgentID, now.ID, row.Name, false, m.o.Clock.Now()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("write down the container of Space %s: %w", id, err)
	}
	return err
}

// containerAccess is the way into a container: the keeper runs scripts in it,
// and joins streams to the daemon there.
type containerAccess struct {
	id     uuid.UUID
	keeper *keeper.Client
	daemon daemonSource
	gone   chan struct{}
	once   sync.Once
}

// claim has nothing to do: the home is made for this Space, and nobody else is
// ever led to it.
func (a *containerAccess) claim(context.Context) error   { return nil }
func (a *containerAccess) release(context.Context) error { return nil }

// start does not start a container that has stopped: whether that is a new one
// matters to others, and the next round sees to it.
func (a *containerAccess) start(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	_, err := install(ctx, a.run, a.daemon)
	return err
}

func (a *containerAccess) run(ctx context.Context, script string, input []byte) (string, error) {
	r, err := a.keeper.Run(ctx, a.id, script, input)
	if err != nil {
		return "", keeperProblem(err)
	}
	if r.ExitCode != 0 {
		return "", fmt.Errorf("exit status %d: %s", r.ExitCode, strings.TrimSpace(r.Stderr))
	}
	return r.Stdout, nil
}

func (a *containerAccess) dial(ctx context.Context) (net.Conn, error) {
	return a.keeper.Connect(ctx, a.id)
}

func (a *containerAccess) done() <-chan struct{} { return a.gone }
func (a *containerAccess) close()                { a.once.Do(func() { close(a.gone) }) }

// Follow has the Spaces of an agent, as ListSpacesOf gave them, see at once that it
// is dormant now, or is back, and which of them were taken back from it. While it is
// dormant it runs no command anywhere, and the machines it has to itself that the
// core has made are stopped. That is found out from the grant and the agent in every
// round (IsResting), and is none of the user's own doing: one they have disabled
// stays so.
func (m *Manager) Follow(all []dbq.ListSpacesOfRow) {
	for _, one := range all {
		if conn, err := m.connection(one.Space.ID); err == nil {
			conn.check()
		} else if one.Space.Kind != kindSSH && Mode(one.SpaceGrant.Mode) == Exclusive {
			m.kick(one.Space.ID)
		} else {
			m.look(one.Space.ID)
		}
	}
	m.Notify() // who has them may have changed
}

// stopContainer stops the container of a Space that is disabled or rests. It goes
// on trying: a machine that is off must not go on for want of a keeper.
func (m *Manager) stopContainer(ctx context.Context, id uuid.UUID) {
	if m.o.Keeper == nil {
		return
	}
	for wait := firstRetry; ; wait = min(wait*2, lastRetry) {
		err := m.o.Keeper.Stop(ctx, id)
		if err == nil {
			err = m.terminalsStopped(ctx, id)
		}
		if err == nil || ctx.Err() != nil {
			return
		}
		m.o.Log.Warn("stop the container of a space", "space", id, "err", err)
		_ = clock.Sleep(ctx, m.o.Clock, wait)
	}
}

// awaitKeeper waits until a keeper answers, or ctx ends.
func (m *Manager) awaitKeeper(ctx context.Context) {
	for m.o.Keeper.Ping(ctx) != nil && ctx.Err() == nil {
		_ = clock.Sleep(ctx, m.o.Clock, lookForKeeper)
	}
}

// runKeeper finds out whether there is a keeper, and has it take away what
// deleted Spaces have left, until ctx ends.
func (m *Manager) runKeeper(ctx context.Context) {
	if m.o.Keeper == nil {
		return
	}
	m.awaitKeeper(ctx)
	if ctx.Err() != nil {
		return
	}
	m.mu.Lock()
	m.kept = true
	m.notifyLocked()
	m.mu.Unlock()
	for wait := firstRetry; ctx.Err() == nil; {
		left, err := m.takeAllAway(ctx)
		if err != nil && ctx.Err() == nil {
			m.o.Log.Warn("take away what deleted spaces have left", "left", left, "err", err)
		}
		var again <-chan time.Time
		if err != nil {
			again = m.o.Clock.After(wait)
			wait = min(wait*2, lastRetry)
		} else {
			wait = firstRetry
		}
		select {
		case <-ctx.Done():
		case <-m.leaving:
		case <-again:
		}
	}
}

// takeAllAway tries once for each container that is to go, and says how many
// are left.
func (m *Manager) takeAllAway(ctx context.Context) (left int, err error) {
	ids, err := dbq.New(m.o.Pool).ListContainerCleanups(ctx)
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		if e := m.takeAway(ctx, id); e != nil {
			left++
			err = errors.Join(err, fmt.Errorf("space %s: %w", id, e))
		}
	}
	return left, err
}

// takeAway deletes a container that a deleted Space has left, with its home.
func (m *Manager) takeAway(ctx context.Context, id uuid.UUID) error {
	if m.o.Keeper == nil {
		return ErrNoContainers
	}
	if err := m.o.Keeper.Delete(ctx, id); err != nil {
		return err
	}
	return dbq.New(m.o.Pool).ForgetContainerCleanup(ctx, id)
}
