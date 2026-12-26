package space

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/space/daemon"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

// Mode is how an agent has a Space.
type Mode string

const (
	// Exclusive is an agent's own place, private to it; the user is the
	// guest. Nobody else has it.
	Exclusive Mode = "exclusive"
	// Authorized is the user's own machine, which one agent or several may
	// use; the agents are the guests.
	Authorized Mode = "authorized"
)

const maxNote = 1000

// What the user is told when giving a Space or taking it back.
var (
	ErrNote    = errors.New("the note is longer than 1000 characters")
	ErrNoAgent = errors.New("no such agent")
	// ErrNotAlone means that an agent cannot have the Space to itself, since
	// others have it.
	ErrNotAlone = errors.New("others have this Space")
	// ErrExclusive means that nobody else can have the Space, since an agent
	// has it to itself.
	ErrExclusive  = errors.New("an agent has this Space to itself")
	ErrGranted    = errors.New("the agent has this Space already")
	ErrNotGranted = errors.New("the agent does not have this Space")
	// ErrNotExclusive means that the Space cannot be the agent's main one.
	ErrNotExclusive = errors.New("the agent does not have this Space to itself")
	// ErrStillRunning means that a command there did not end, and that
	// everybody still has the Space.
	ErrStillRunning = errors.New("a command in this Space could not be ended")
	// ErrTerminalLeft means the same of a terminal of the user's, or that nobody can
	// tell, since the Space is not connected.
	ErrTerminalLeft = errors.New("a terminal in this Space could not be ended")
)

// Grant is that an agent has a Space.
type Grant struct {
	Agent uuid.UUID
	Mode  Mode
	// Note is what the user said when giving it; may be empty.
	Note string
	// Main is the one of the agent's own Spaces it works in unless it says
	// otherwise.
	Main      bool
	CreatedAt time.Time
}

func grant(row dbq.SpaceGrant) Grant {
	return Grant{Agent: row.AgentID, Mode: Mode(row.Mode), Note: row.Note, Main: row.Main, CreatedAt: row.CreatedAt}
}

// Grant gives a Space to an agent that does not have it. Whether the Space
// is connected does not matter.
func (m *Manager) Grant(ctx context.Context, space, agent uuid.UUID, mode Mode, note string) error {
	return m.putGrant(ctx, space, agent, mode, note, false)
}

// ChangeGrant changes how an agent has a Space, and the note. Its main Space
// is that no more once it does not have it to itself.
func (m *Manager) ChangeGrant(ctx context.Context, space, agent uuid.UUID, mode Mode, note string) error {
	return m.putGrant(ctx, space, agent, mode, note, true)
}

// errTried undoes a transaction: it would have gone through.
var errTried = errors.New("only tried")

// putGrant is the only one that writes grants, but for main and for taking
// them back: here is checked that who has a Space to itself is alone there.
// What the user runs there is ended first then, as Revoke does with an agent's.
// Where the agent had it to itself already, nothing of the user's is there but
// terminals, and the coding agents may be that it brought itself. The terminals
// end whenever it becomes the agent's alone or stops being that: whoever has it
// then is not given what the user is logged in to there.
func (m *Manager) putGrant(ctx context.Context, space, agent uuid.UUID, mode Mode, note string, change bool) error {
	note = strings.TrimSpace(Clean(note))
	if utf8.RuneCountInString(note) > maxNote {
		return ErrNote
	}
	turns := false // the Space becomes the agent's own
	hands := false // or was that until now
	put := func(ctx context.Context, tx pgx.Tx, row dbq.Space) error {
		q := dbq.New(tx)
		// One Space after another, so that only one becomes the main one.
		if err := q.LockAgent(ctx, agent); err != nil {
			return err
		}
		have, err := q.ListGrantsOf(ctx, space)
		if err != nil {
			return err
		}
		if a, err := q.GetAgent(ctx, agent); !change && err == nil && (a.DormantSince != nil || a.GoodbyeAt != nil) {
			return ErrNoAgent // it is offered nowhere, and could not be told
		}
		var before *dbq.SpaceGrant
		if i := slices.IndexFunc(have, func(g dbq.SpaceGrant) bool { return g.AgentID == agent }); i >= 0 {
			before = &have[i]
		}
		switch others := slices.DeleteFunc(slices.Clone(have), func(g dbq.SpaceGrant) bool { return g.AgentID == agent }); {
		case change && before == nil:
			return ErrNotGranted
		case !change && before != nil:
			return ErrGranted
		case len(others) == 0:
		case Mode(others[0].Mode) == Exclusive:
			return ErrExclusive
		case mode == Exclusive:
			return ErrNotAlone
		}
		turns = mode == Exclusive && (before == nil || Mode(before.Mode) != Exclusive)
		hands = turns || mode != Exclusive && before != nil && Mode(before.Mode) == Exclusive
		main := false
		switch {
		case mode != Exclusive:
		case before != nil && Mode(before.Mode) == Exclusive:
			main = before.Main
		default:
			others, err := q.HasExclusiveSpace(ctx, agent)
			if err != nil {
				return err
			}
			main = !others
		}
		if before != nil && Mode(before.Mode) != mode {
			if err := endForwards(ctx, tx, row, agent, m.o.Clock.Now()); err != nil {
				return err
			}
		}
		if turns {
			if err := q.ForgetConnectors(ctx, space); err != nil {
				return err
			}
		}
		return q.PutGrant(ctx, dbq.PutGrantParams{SpaceID: space, AgentID: agent, Mode: string(mode), Note: note, Main: main, Now: m.o.Clock.Now()})
	}
	err := db.InTx(ctx, m.o.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		row, err := lockSpace(ctx, q, space)
		if err != nil {
			return err
		}
		if err := put(ctx, tx, row); err != nil || !hands {
			return err
		}
		// Nothing is ended for a grant that cannot be.
		return errTried
	})
	if errors.Is(err, errTried) {
		list := func(ctx context.Context, q *dbq.Queries) ([]string, error) {
			if !turns {
				return nil, nil
			}
			return q.ListUserProcessesIn(ctx, space)
		}
		err = m.withdraw(ctx, hold{space: space}, allTerminals(space), list, put, func(ctx context.Context, q *dbq.Queries, _ *connection, ended []string) error {
			if !turns {
				return nil
			}
			if err := q.ForgetProcesses(ctx, dbq.ForgetProcessesParams{SpaceID: space, ProcessIds: ended}); err != nil {
				return err
			}
			return q.EndUserProcesses(ctx, space)
		})
	}
	if e, ok := errors.AsType[*pgconn.PgError](err); ok && e.ConstraintName == "space_grants_agent_id_fkey" {
		return ErrNoAgent
	}
	if err != nil {
		return fmt.Errorf("give Space %s: %w", space, err)
	}
	m.o.Log.Info("space given", "space", space, "agent", agent, "mode", mode)
	m.Notify()
	m.tidySoon(space)
	return nil
}

// tidySoon has what is left to end in a Space ended now: it may have connected
// while it was given or taken back. A machine that rested for the sake of the
// agent that had it is looked at anew.
func (m *Manager) tidySoon(space uuid.UUID) {
	if conn, err := m.connection(space); err == nil {
		conn.check()
		return
	}
	m.mu.Lock()
	mc := m.machines[space]
	resting := mc != nil && mc.live.resting
	m.mu.Unlock()
	if resting {
		m.kick(space)
	} else {
		m.look(space) // where the machine is stopped, all has ended
	}
}

// SetMain makes a Space an agent has to itself its main one.
func (m *Manager) SetMain(ctx context.Context, space, agent uuid.UUID) error {
	err := db.InTx(ctx, m.o.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if _, err := lockSpace(ctx, q, space); err != nil {
			return err
		}
		if err := q.LockAgent(ctx, agent); err != nil {
			return err
		}
		g, err := q.GetGrant(ctx, dbq.GetGrantParams{SpaceID: space, AgentID: agent})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotGranted
		}
		if err != nil {
			return err
		}
		if Mode(g.Mode) != Exclusive {
			return ErrNotExclusive
		}
		if err := q.ClearMain(ctx, agent); err != nil {
			return err
		}
		return q.SetMain(ctx, dbq.SetMainParams{SpaceID: space, AgentID: agent})
	})
	if err != nil {
		return fmt.Errorf("make Space %s the main one: %w", space, err)
	}
	m.Notify()
	return nil
}

// Revoke takes a Space back from an agent, after it ended what the agent runs
// there. When that fails, the agent still has the Space (ErrStillRunning),
// though some of its commands may have ended. When the Space is not connected,
// the agent loses it at once, and its commands are ended when it is back. No
// file there is touched. When it was the main one, the agent has none until
// the user picks another. A coding agent that it brought there is not the
// agent's: whoever runs that sees that it cannot go on, and ends it (Abandon).
// Where the agent had the Space to itself, the user's terminals there end first,
// and nothing changes while one may still run (ErrTerminalLeft).
func (m *Manager) Revoke(ctx context.Context, space, agent uuid.UUID) error {
	list := func(ctx context.Context, q *dbq.Queries) ([]string, error) {
		return q.ListProcessesOf(ctx, dbq.ListProcessesOfParams{SpaceID: space, AgentID: agent})
	}
	terminals := func(ctx context.Context, q *dbq.Queries) ([]dbq.Terminal, error) {
		g, err := q.GetGrant(ctx, dbq.GetGrantParams{SpaceID: space, AgentID: agent})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && Mode(g.Mode) != Exclusive {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return q.ListTerminalsIn(ctx, space)
	}
	err := m.withdraw(ctx, hold{space, agent}, terminals, list, func(ctx context.Context, tx pgx.Tx, row dbq.Space) error {
		if err := endForwards(ctx, tx, row, agent, m.o.Clock.Now()); err != nil {
			return err
		}
		n, err := dbq.New(tx).DeleteGrant(ctx, dbq.DeleteGrantParams{SpaceID: space, AgentID: agent})
		if err == nil && n == 0 {
			err = ErrNotGranted
		}
		return err
	}, func(ctx context.Context, q *dbq.Queries, _ *connection, ended []string) error {
		if err := q.ForgetProcesses(ctx, dbq.ForgetProcessesParams{SpaceID: space, ProcessIds: ended}); err != nil {
			return err
		}
		return q.EndProcessesOf(ctx, dbq.EndProcessesOfParams{SpaceID: space, AgentID: agent})
	})
	if err != nil {
		return fmt.Errorf("take back Space %s: %w", space, err)
	}
	m.o.Log.Info("space taken back", "space", space, "agent", agent)
	m.Notify()
	m.tidySoon(space)
	return nil
}

// Delete forgets a Space, after it ended what agents run there, as Revoke
// does. It reports whether the machine is free for another Space: when it is
// not connected, its commands go on and it stays registered, since nobody is
// left to change that. The same goes for the user's terminals, which end first
// when it is connected. A machine that the core had made is deleted with all that is
// in it: not cleaned means then that this is still to come.
func (m *Manager) Delete(ctx context.Context, space uuid.UUID) (cleaned bool, err error) {
	_, c, err := m.load(ctx, space)
	if err != nil {
		return false, fmt.Errorf("delete Space %s: %w", space, err)
	}
	list := func(ctx context.Context, q *dbq.Queries) ([]string, error) { return q.ListProcessesIn(ctx, space) }
	terminals := func(ctx context.Context, q *dbq.Queries) ([]dbq.Terminal, error) {
		if c.made() || !m.Connected(space) {
			return nil, nil
		}
		return q.ListTerminalsIn(ctx, space)
	}
	if c.made() {
		// They end with it.
		list = func(context.Context, *dbq.Queries) ([]string, error) { return nil, nil }
	}
	err = m.withdraw(ctx, hold{space: space}, terminals, list, func(ctx context.Context, tx pgx.Tx, row dbq.Space) error {
		if err := endForwards(ctx, tx, row, uuid.Nil, m.o.Clock.Now()); err != nil {
			return err
		}
		return dbq.New(tx).DeleteGrants(ctx, space)
	}, func(ctx context.Context, q *dbq.Queries, conn *connection, _ []string) error {
		if err := q.KeepSpaceName(ctx, space); err != nil {
			return err
		}
		if err := m.leave(ctx, q, space); err != nil {
			return err
		}
		if err := q.DeleteSpace(ctx, space); err != nil {
			return err
		}
		if !c.made() {
			cleaned = m.release(ctx, space, conn)
		}
		return nil
	})
	// Also when it failed: the registration may be gone, and is taken again.
	if err == nil || cleaned {
		m.kick(space)
	}
	if err != nil {
		return false, fmt.Errorf("delete Space %s: %w", space, err)
	}
	if c.made() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), takeAwayWithin)
		defer cancel()
		// What fails here is tried again by Run.
		if c.Container != nil {
			cleaned = m.takeAway(ctx, space) == nil
		} else {
			cleaned = m.takeWorkspaceOf(ctx, space) == nil
		}
		if !cleaned {
			m.Look()
		}
	}
	m.o.Log.Info("space deleted", "space", space, "cleaned", cleaned)
	return cleaned, nil
}

const (
	// endTimeout covers ending commands. It is longer than it takes to notice
	// that the connection is dead.
	endTimeout = 45 * time.Second
	// endAtOnce is how many are ended at a time.
	endAtOnce = 16
	// endRounds is how often it looks again, after endPause when the
	// connection broke.
	endRounds = 5
	endPause  = time.Second
)

// hold is whose commands do not start for now, while a Space is taken back:
// one agent's, or everybody's when none is named. Only the core that runs
// knows; that no command is missed does not hang on it.
type hold struct{ space, agent uuid.UUID }

// hold waits until nobody else has the same hold.
func (m *Manager) hold(ctx context.Context, h hold) (letGo func(), err error) {
	for {
		if err := m.pass(ctx, h); err != nil {
			return nil, err
		}
		m.mu.Lock()
		if m.holds[h] == nil {
			over := make(chan struct{})
			m.holds[h] = over
			m.mu.Unlock()
			return func() {
				m.mu.Lock()
				defer m.mu.Unlock()
				delete(m.holds, h)
				close(over)
			}, nil
		}
		m.mu.Unlock()
	}
}

// pass waits until none of these holds is there.
func (m *Manager) pass(ctx context.Context, holds ...hold) error {
	for _, h := range holds {
		for {
			m.mu.Lock()
			over := m.holds[h]
			m.mu.Unlock()
			if over == nil {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-over:
			}
		}
	}
	return nil
}

// Settled waits until nobody is taking a Space away. What runs there is ended
// before the database says whose the Space is now.
func (m *Manager) Settled(ctx context.Context, space uuid.UUID) error {
	return m.pass(ctx, hold{space: space})
}

// errMore undoes a transaction: there are more commands to end first.
var errMore = errors.New("more commands began")

// allTerminals are all that the user has in a Space.
func allTerminals(space uuid.UUID) func(context.Context, *dbq.Queries) ([]dbq.Terminal, error) {
	return func(ctx context.Context, q *dbq.Queries) ([]dbq.Terminal, error) {
		return q.ListTerminalsIn(ctx, space)
	}
}

// withdraw ends the user's terminals that terminals names and the commands list names, then changes who has the Space in
// one transaction: take, which removes the grants with what hangs on them, and finish, which is told
// what has ended, and over which connection; nil when there was none. A
// command written down before the grant was gone is on the list, and none is
// written down after (Agent.Start), so none is missed: when some came while
// the others were ending, it goes round again. Meanwhile it holds up new
// ones, which could otherwise come faster than they end.
//
// The terminals come first and are not put off: without a connection nothing changes
// while one may still run, but for those that ended with their machine.
func (m *Manager) withdraw(ctx context.Context, h hold, terminals func(context.Context, *dbq.Queries) ([]dbq.Terminal, error), list func(context.Context, *dbq.Queries) ([]string, error), take func(context.Context, pgx.Tx, dbq.Space) error, finish func(context.Context, *dbq.Queries, *connection, []string) error) error {
	// A page that is closed does not leave it half done.
	ctx = context.WithoutCancel(ctx)
	letGo, err := m.hold(ctx, h)
	if err != nil {
		return err
	}
	defer letGo()
	space, ended, over := h.space, map[string]bool{}, map[uuid.UUID]bool{}
	left := func(q *dbq.Queries) ([]string, error) {
		ids, err := list(ctx, q)
		return slices.DeleteFunc(ids, func(id string) bool { return ended[id] }), err
	}
	// apart tells the terminals that may still run from those that are over.
	apart := func(q *dbq.Queries) (open, closed []uuid.UUID, err error) {
		rows, err := terminals(ctx, q)
		for _, row := range rows {
			if row.MachineStoppedAt == nil && !over[row.ID] {
				open = append(open, row.ID)
			} else {
				closed = append(closed, row.ID)
			}
		}
		return open, closed, err
	}
	failure := ErrStillRunning
	for range endRounds {
		conn, _ := m.connection(space)
		if conn != nil {
			open, _, err := apart(dbq.New(m.o.Pool))
			if err != nil {
				return err
			}
			for len(open) > 0 && err == nil {
				if err = conn.endTerminals(ctx, open[:1]); err == nil {
					over[open[0]], open = true, open[1:]
				}
			}
			if err != nil {
				m.o.Log.Warn("end the terminals in a space", "space", space, "err", err)
				if failure = ErrTerminalLeft; !errors.Is(err, ErrNotConnected) {
					return failure
				}
				if err := clock.Sleep(ctx, m.o.Clock, endPause); err != nil {
					return err
				}
				continue
			}
			failure = ErrStillRunning
			ids, err := left(dbq.New(m.o.Pool))
			if err != nil {
				return err
			}
			done, err := conn.end(ctx, ids)
			for _, id := range done {
				ended[id] = true
			}
			if err != nil {
				m.o.Log.Warn("end the commands in a space", "space", space, "err", err)
				if now, _ := m.connection(space); now == conn && !errors.Is(err, ErrNotConnected) {
					return ErrStillRunning
				}
				// The daemon went away, or all of the connection. Look again
				// which: the daemon is started anew at once.
				if err := clock.Sleep(ctx, m.o.Clock, endPause); err != nil {
					return err
				}
				continue
			}
		}
		more := false
		err := db.InTx(ctx, m.o.Pool, func(tx pgx.Tx) error {
			q := dbq.New(tx)
			row, err := lockSpace(ctx, q, space)
			if err != nil {
				return err
			}
			// Before the grants go that say whether they are to end.
			open, closed, err := apart(q)
			if err != nil {
				return err
			}
			if len(open) > 0 && conn == nil {
				return ErrTerminalLeft
			}
			if more = len(open) > 0; more {
				return errMore
			}
			if err := q.DeleteTerminals(ctx, closed); err != nil {
				return err
			}
			if err := take(ctx, tx, row); err != nil {
				return err
			}
			ids, err := left(q)
			if err != nil {
				return err
			}
			if more = conn != nil && len(ids) > 0; more {
				return errMore
			}
			return finish(ctx, q, conn, slices.Collect(maps.Keys(ended)))
		})
		if !more {
			return err
		}
	}
	return failure
}

// end ends commands, whoever started them, and returns those that have
// ended.
func (c *connection) end(ctx context.Context, ids []string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, endTimeout)
	defer cancel()
	var (
		mu      sync.Mutex
		ended   []string
		failure error
		all     sync.WaitGroup
	)
	turn := make(chan struct{}, endAtOnce)
	for _, id := range ids {
		turn <- struct{}{}
		all.Go(func() {
			defer func() { <-turn }()
			_, err := c.client.StopProcess(ctx, connect.NewRequest(&spacev1.StopProcessRequest{Id: id}))
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ended = append(ended, id)
			} else {
				failure = errors.Join(failure, c.failed(err))
			}
		})
	}
	all.Wait()
	return ended, failure
}

// tidy ends the commands of agents the Space was taken back from while it was not
// connected, those of agents that are gone, and what was abandoned. Those of agents
// that are dormant it stops, and forgets nothing: they can still find out how each
// ended. Terminals of rooms that were archived end likewise.
func (m *Manager) tidy(ctx context.Context, space uuid.UUID, conn *connection) error {
	return errors.Join(m.tidyTerminals(ctx, space, conn), m.tidyCommands(ctx, space, conn))
}

func (m *Manager) tidyCommands(ctx context.Context, space uuid.UUID, conn *connection) error {
	q := dbq.New(m.o.Pool)
	ids, err := q.ListStoppingProcesses(ctx, space)
	if err != nil {
		return err
	}
	if len(ids) > 0 {
		stopped, failure := conn.end(ctx, ids)
		if err := errors.Join(failure, q.MarkStopped(ctx, dbq.MarkStoppedParams{SpaceID: space, ProcessIds: stopped})); err != nil {
			return err
		}
	}
	ids, err = q.ListEndingProcesses(ctx, space)
	if err != nil || len(ids) == 0 {
		return err
	}
	ended, failure := conn.end(ctx, ids)
	if len(ended) == 0 {
		return failure
	}
	if err := q.ForgetProcesses(ctx, dbq.ForgetProcessesParams{SpaceID: space, ProcessIds: ended}); err != nil {
		return errors.Join(failure, err)
	}
	m.o.Log.Info("ended commands of those that lost the space", "space", space, "commands", len(ended))
	m.Notify()
	return failure
}

// forget drops the rows of commands the machine has forgotten: the daemon
// keeps what has ended for a while only.
func (m *Manager) forget(ctx context.Context, space uuid.UUID, conn *connection) error {
	q := dbq.New(m.o.Pool)
	ids, err := q.ListOldProcesses(ctx, dbq.ListOldProcessesParams{SpaceID: space, Before: m.o.Clock.Now().Add(-daemon.KeepEnded)})
	if err != nil {
		return err
	}
	var gone []string
	for _, id := range ids {
		_, err := conn.client.GetProcess(ctx, connect.NewRequest(&spacev1.GetProcessRequest{Id: id}))
		if err = conn.failed(err); errors.Is(err, ErrMissing) {
			gone = append(gone, id)
		} else if err != nil {
			return err
		}
	}
	if len(gone) == 0 {
		return nil
	}
	return q.ForgetProcesses(ctx, dbq.ForgetProcessesParams{SpaceID: space, ProcessIds: gone})
}
