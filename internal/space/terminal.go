package space

import (
	"context"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/rooms"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

// The user's terminals in a Space. What is typed, shown and named there passes through
// here and goes nowhere else: not to the log, an error, the database or an agent.

var (
	// ErrTerminalTaken means that another page uses the terminal, or a newer connection
	// of the same one, or that it is over.
	ErrTerminalTaken = errors.New("this page does not have the terminal any more")
	// ErrTerminalStuck means that what is typed is not read.
	ErrTerminalStuck = errors.New("the program in the terminal does not read what is typed")
	// ErrArchived means that the room is archived.
	ErrArchived = errors.New("the room is archived")
)

// TerminalState is what became of a terminal.
type TerminalState string

const (
	TerminalRunning TerminalState = "running"
	// TerminalExited is that its shell ended by itself.
	TerminalExited TerminalState = "exited"
	// TerminalRestarted is that the machine started anew since.
	TerminalRestarted TerminalState = "restarted"
	// TerminalLost is that its process is gone, and nobody ended it.
	TerminalLost TerminalState = "lost"
	// TerminalStopped is that Letterati stopped the machine.
	TerminalStopped TerminalState = "stopped"
	// TerminalAway is that the machine cannot be asked now.
	TerminalAway TerminalState = "away"
)

var terminalStates = map[spacev1.TerminalState]TerminalState{
	spacev1.TerminalState_TERMINAL_STATE_RUNNING:   TerminalRunning,
	spacev1.TerminalState_TERMINAL_STATE_EXITED:    TerminalExited,
	spacev1.TerminalState_TERMINAL_STATE_RESTARTED: TerminalRestarted,
	spacev1.TerminalState_TERMINAL_STATE_LOST:      TerminalLost,
}

const (
	// terminalWithin bounds one call about a terminal. The daemon gives up before.
	terminalWithin = 30 * time.Second
	// terminalLook is how often somebody who follows one is looked at again: whether
	// they still may.
	terminalLook = 15 * time.Second
	// awayToTell is how long the user was away when an agent is told that they are back.
	awayToTell = 30 * time.Minute
	// maxShown is how much of a terminal is taken in one message, and maxSide how many
	// columns or rows.
	maxShown = 256 << 10
	maxSide  = 1000
)

// Terminal is a terminal of the user's. Directory is where it began and Now where its
// shell is, any bytes, and empty unless the machine could be asked.
type Terminal struct {
	ID        uuid.UUID
	State     TerminalState
	Directory string
	Now       string
	OpenedAt  time.Time
}

// Terminals are those of one place: of a room, or without one of a Space.
type Terminals struct {
	a           Agent
	space, room uuid.UUID
	// task is what there is to be done there, and command what runs for that; empty for a
	// shell.
	task, command string
}

// Terminals are those of a room in a Space, for as long as a may do something there.
func (a Agent) Terminals(space, room uuid.UUID) Terminals {
	return Terminals{a: a, space: space, room: room}
}

// OwnTerminal is the one that a Space has of its own, for the user, who has the machine
// whichever agent has it too. The agent that has it to itself is told.
func (m *Manager) OwnTerminal(space uuid.UUID) Terminals {
	return Terminals{a: Agent{m: m, user: true}, space: space}
}

// TaskTerminal is the one of a Space in which command runs instead of a shell, for the
// user to do task there: whoever asks for it names that. For the rest it is as OwnTerminal.
func (m *Manager) TaskTerminal(space uuid.UUID, task, command string) Terminals {
	t := m.OwnTerminal(space)
	t.task, t.command = task, command
	return t
}

// Task is a terminal that was opened for a task, and not ended yet.
type Task = dbq.ListTaskTerminalsRow

// Tasks lists those in a Space.
func (m *Manager) Tasks(ctx context.Context, space uuid.UUID) ([]Task, error) {
	all, err := dbq.New(m.o.Pool).ListTaskTerminals(ctx, space)
	if err != nil {
		return nil, fmt.Errorf("list the terminals for a task: %w", err)
	}
	return all, nil
}

func (t Terminals) q() *dbq.Queries { return dbq.New(t.a.m.o.Pool) }

// in is the room in the database, or nil.
func (t Terminals) in() *uuid.UUID {
	if t.room == uuid.Nil {
		return nil
	}
	return &t.room
}

// does is task in the database, or nil.
func (t Terminals) does() *string {
	if t.task == "" {
		return nil
	}
	return &t.task
}

// Space is what the Space is called.
func (t Terminals) Space(ctx context.Context) (string, error) {
	row, _, err := t.a.m.load(ctx, t.space)
	return row.Name, err
}

// Stopped says whether the machine is only stopped for want of use: opening a terminal
// starts it.
func (t Terminals) Stopped() bool { return t.a.m.Asleep(t.space) }

// row fails with ErrNotFound for the terminal of another place.
func (t Terminals) row(ctx context.Context, id uuid.UUID) (dbq.Terminal, error) {
	row, err := t.q().GetTerminalOf(ctx, dbq.GetTerminalOfParams{ID: id, ConversationID: t.in(), SpaceID: t.space, Task: t.does()})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, ErrNotFound
	}
	if err != nil {
		return row, fmt.Errorf("look up a terminal: %w", err)
	}
	return row, nil
}

// List returns those that were not ended, the oldest first. It starts no machine.
func (t Terminals) List(ctx context.Context) ([]Terminal, error) {
	if err := t.a.check(ctx, t.space, ""); err != nil {
		return nil, err
	}
	rows, err := t.q().ListTerminalsOf(ctx, dbq.ListTerminalsOfParams{ConversationID: t.in(), SpaceID: t.space, Task: t.does()})
	if err != nil {
		return nil, fmt.Errorf("list the terminals: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, terminalWithin)
	defer cancel()
	known := map[string]*spacev1.Terminal{}
	c, err := t.a.m.connection(t.space)
	away := err != nil
	if !away {
		res, err := c.client.ListTerminals(ctx, connect.NewRequest(&spacev1.ListTerminalsRequest{}))
		if err = c.terminalFailed(err); errors.Is(err, ErrNotConnected) {
			away = true
		} else if err != nil {
			return nil, err
		} else {
			for _, one := range res.Msg.GetTerminals() {
				known[one.GetId()] = one
			}
		}
	}
	out := make([]Terminal, len(rows))
	for i, row := range rows {
		one := known[row.ID.String()]
		out[i] = Terminal{ID: row.ID, State: terminalStates[one.GetState()], Directory: path(one.GetDirectory()), Now: path(one.GetNow()), OpenedAt: row.OpenedAt}
		switch {
		case row.MachineStoppedAt != nil:
			out[i].State = TerminalStopped
		case away, one == nil && t.a.m.o.Clock.Now().Sub(row.OpenedAt) < terminalWithin: // on its way
			out[i].State = TerminalAway
		case out[i].State == "":
			out[i].State = TerminalLost
		}
	}
	return out, nil
}

// errThere is that the Space has its own terminal already.
var errThere = errors.New("the terminal is there")

// Open starts a new one in the first of some directories that is there, or else at home.
// Of a Space's own there is only one: when it is there, that is the one.
func (t Terminals) Open(ctx context.Context, directories []string, columns, rows uint32) (Terminal, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return Terminal{}, err
	}
	now := t.a.m.o.Clock.Now()
	one, err := t.begin(ctx, id, true, directories, columns, rows, func(ctx context.Context, q *dbq.Queries) error {
		if t.room == uuid.Nil {
			n, err := q.InsertOwnTerminal(ctx, dbq.InsertOwnTerminalParams{ID: id, SpaceID: t.space, Task: t.does(), Now: now})
			if err == nil && n == 0 {
				err = errThere
			}
			return err
		}
		n, err := q.InsertRoomTerminal(ctx, dbq.InsertRoomTerminalParams{ID: id, SpaceID: t.space, ConversationID: t.room, Now: now})
		if err == nil && n == 0 {
			err = ErrArchived
		}
		return err
	})
	if !errors.Is(err, errThere) {
		return one, err
	}
	all, err := t.List(ctx)
	if err == nil && len(all) == 0 {
		err = ErrNotFound // ended just now
	}
	if err != nil {
		return Terminal{}, err
	}
	return all[0], nil
}

// Restart begins one again that is over, where it began before, or else in the first of
// some directories that is there.
func (t Terminals) Restart(ctx context.Context, id uuid.UUID, directories []string, columns, rows uint32) error {
	if _, err := t.row(ctx, id); err != nil {
		return err
	}
	_, err := t.begin(ctx, id, false, directories, columns, rows, func(ctx context.Context, q *dbq.Queries) error {
		n, err := q.BeginTerminal(ctx, id)
		if err == nil && n == 0 {
			err = ErrNotFound
		}
		return err
	})
	return err
}

// begin starts a terminal after record has written it down: a core that is killed in
// between knows that there may be one. Of a fresh one that does not start nothing stays.
func (t Terminals) begin(ctx context.Context, id uuid.UUID, fresh bool, directories []string, columns, rows uint32, record func(context.Context, *dbq.Queries) error) (Terminal, error) {
	c, used, err := t.a.connection(ctx, t.space, "")
	if err != nil {
		return Terminal{}, err
	}
	defer used()
	// Whoever takes the Space away ends what is there first.
	if err := t.a.m.Settled(ctx, t.space); err != nil {
		return Terminal{}, err
	}
	err = db.InTx(ctx, t.a.m.o.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if _, err := q.HoldSpace(ctx, t.space); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if err := t.a.mayOwn(ctx, q, t.space); err != nil {
			return err
		}
		return record(ctx, q)
	})
	if err != nil {
		return Terminal{}, fmt.Errorf("write down a terminal: %w", err)
	}
	req := &spacev1.OpenTerminalRequest{Id: id.String(), Columns: columns, Rows: rows, Command: t.command}
	for _, d := range directories {
		if d != "" && len(d) <= maxPath {
			req.Directories = append(req.Directories, []byte(d))
		}
	}
	// A page that is closed does not leave it half done.
	calls, cancel := context.WithTimeout(context.WithoutCancel(ctx), terminalWithin)
	defer cancel()
	res, err := c.client.OpenTerminal(calls, connect.NewRequest(req))
	if err != nil {
		if fresh {
			if gone := t.drop(calls, c, id); gone != nil {
				t.a.m.o.Log.Warn("end a terminal that did not open", "space", t.space, "terminal", id, "err", gone)
			}
		}
		t.a.m.Notify()
		return Terminal{}, c.terminalFailed(err)
	}
	t.a.m.o.Log.Info("terminal opened", "space", t.space, "terminal", id)
	t.a.m.Notify()
	if res.Msg.GetStarted() {
		t.tellAgent(calls)
	}
	one := res.Msg.GetTerminal()
	return Terminal{ID: id, State: TerminalRunning, Directory: path(one.GetDirectory()), Now: path(one.GetNow()), OpenedAt: t.a.m.o.Clock.Now()}, nil
}

// tellAgent tells the agent that has the Space to itself that the user is at its
// terminal. Nobody is told of a room's, nor of what is the user's own machine. They are
// there already, so that a failure is only logged.
func (t Terminals) tellAgent(ctx context.Context) {
	if t.room != uuid.Nil {
		return
	}
	err := db.InTx(ctx, t.a.m.o.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if _, err := q.HoldSpace(ctx, t.space); err != nil {
			return err
		}
		row, err := q.GetSpace(ctx, t.space)
		if err != nil {
			return err
		}
		grants, err := q.ListGrantsOf(ctx, t.space)
		if err != nil {
			return err
		}
		for _, g := range grants {
			if g.Mode != string(Exclusive) {
				continue
			}
			if err := rooms.AtTerminal(ctx, tx, g.AgentID, uuid.NewString(), row.Name, t.a.m.o.Clock.Now()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.a.m.o.Log.Warn("tell an agent of a terminal", "space", t.space, "err", err)
	}
}

// drop ends a terminal and forgets it. While it may still run, its row stays.
func (t Terminals) drop(ctx context.Context, c *connection, id uuid.UUID) error {
	if err := c.endTerminals(ctx, []uuid.UUID{id}); err != nil {
		return err
	}
	if err := t.q().DeleteTerminals(ctx, []uuid.UUID{id}); err != nil {
		return fmt.Errorf("forget a terminal: %w", err)
	}
	return nil
}

func (c *connection) endTerminals(ctx context.Context, ids []uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, terminalWithin)
	defer cancel()
	req := &spacev1.EndTerminalsRequest{}
	for _, id := range ids {
		req.Ids = append(req.Ids, id.String())
	}
	_, err := c.client.EndTerminals(ctx, connect.NewRequest(req))
	return c.terminalFailed(err)
}

// End ends one with all that runs in it: when it returns nil, nothing does.
func (t Terminals) End(ctx context.Context, id uuid.UUID) error {
	if err := t.a.check(ctx, t.space, ""); err != nil {
		return err
	}
	row, err := t.row(ctx, id)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), terminalWithin)
	defer cancel()
	c, err := t.a.m.connection(t.space)
	switch {
	case err == nil:
		err = t.drop(ctx, c, id)
	case row.MachineStoppedAt != nil:
		// It ended with the machine.
		err = t.q().DeleteTerminals(ctx, []uuid.UUID{id})
	}
	if err != nil {
		return err
	}
	t.a.m.o.Log.Info("terminal ended", "space", t.space, "terminal", id)
	t.a.m.Notify()
	return nil
}

// terminalFailed is failed for a call about a terminal.
func (c *connection) terminalFailed(err error) error {
	if connect.IsWireError(err) {
		switch connect.CodeOf(err) {
		case connect.CodeAborted:
			return ErrTerminalTaken
		case connect.CodeResourceExhausted:
			return ErrTerminalStuck
		case connect.CodeUnavailable:
			// Its process does not answer just now, which may pass.
			return ErrNotConnected
		}
	}
	return c.failed(err)
}

// TerminalPage is a page that uses a terminal, through one of its connections.
type TerminalPage struct{ Page, Stream string }

// TerminalFollow is how a page begins to use a terminal.
type TerminalFollow struct {
	TerminalPage
	// Count grows with each connection of the page.
	Count int64
	// Take takes it over from a page that uses it.
	Take bool
	// Offset is where the output that the page has ends.
	Offset int64
	// Entered is that the user came in, and not a page that connects again.
	Entered bool
}

// TerminalEvent is what a page hears that follows a terminal: one of Output, CaughtUp,
// InUse and Over, or none as a sign of life.
type TerminalEvent struct {
	Output          *TerminalOutput
	CaughtUp, InUse bool
	Over            TerminalState
}

// TerminalOutput is some output to show. Reset begins on an empty screen, Columns and
// Rows are the size it was drawn for unless that is the one before, and End is where the
// output ends with it, or 0.
type TerminalOutput struct {
	Data          []byte
	Reset         bool
	Columns, Rows uint32
	End           int64
}

// Follow makes a page the one that uses a terminal, and gives each the events until the
// terminal is over, another page takes it, or ctx ends.
func (t Terminals) Follow(ctx context.Context, id uuid.UUID, f TerminalFollow, each func(TerminalEvent) error) error {
	may := func() (dbq.Terminal, error) {
		if err := t.a.check(ctx, t.space, ""); err != nil {
			return dbq.Terminal{}, err
		}
		return t.row(ctx, id)
	}
	row, err := may()
	if err != nil {
		return err
	}
	if row.MachineStoppedAt != nil {
		return each(TerminalEvent{Over: TerminalStopped})
	}
	c, err := t.a.m.connection(t.space)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := c.client.FollowTerminal(ctx, connect.NewRequest(&spacev1.FollowTerminalRequest{
		Id: id.String(), Page: f.Page, Stream: f.Stream, Count: f.Count, Take: f.Take, Offset: f.Offset,
	}))
	if err != nil {
		return c.terminalFailed(err)
	}
	defer func() { _ = stream.Close() }()
	looked := t.a.m.o.Clock.Now()
	for stream.Receive() {
		if now := t.a.m.o.Clock.Now(); now.Sub(looked) > terminalLook {
			if _, err := may(); err != nil {
				return err
			}
			looked = now
		}
		var e TerminalEvent
		switch v := stream.Msg().GetEvent().(type) {
		case *spacev1.FollowTerminalResponse_Away:
			if f.Entered && !f.Take && v.Away.AsDuration() > awayToTell {
				t.tellAgent(ctx)
			}
		case *spacev1.FollowTerminalResponse_Output:
			o := v.Output
			if len(o.GetData()) > maxShown {
				return &InvalidError{Reason: "the machine sends too much at once"}
			}
			e.Output = &TerminalOutput{
				Data: o.GetData(), Reset: o.GetReset_(), Columns: min(o.GetColumns(), maxSide), Rows: min(o.GetRows(), maxSide), End: max(o.GetEnd(), 0),
			}
		case *spacev1.FollowTerminalResponse_CaughtUp:
			e.CaughtUp = true
		case *spacev1.FollowTerminalResponse_InUse:
			e.InUse = true
		case *spacev1.FollowTerminalResponse_Over:
			if e.Over = terminalStates[v.Over]; e.Over == "" || e.Over == TerminalRunning {
				e.Over = TerminalLost
			}
			t.a.m.Notify()
		}
		if err := each(e); err != nil {
			return err
		}
	}
	if err := stream.Err(); err != nil && ctx.Err() == nil {
		if err = c.terminalFailed(err); errors.Is(err, ErrMissing) {
			// It was written down, and the machine knows nothing of it.
			return each(TerminalEvent{Over: TerminalLost})
		}
		return err
	}
	return ctx.Err()
}

// tell makes a call about a terminal that a page has.
func (t Terminals) tell(ctx context.Context, id uuid.UUID, call func(context.Context, *connection) error) error {
	if err := t.a.check(ctx, t.space, ""); err != nil {
		return err
	}
	if _, err := t.row(ctx, id); err != nil {
		return err
	}
	c, err := t.a.m.connection(t.space)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, terminalWithin)
	defer cancel()
	return c.terminalFailed(call(ctx, c))
}

// Write types. A number that was applied is not applied again.
func (t Terminals) Write(ctx context.Context, id uuid.UUID, p TerminalPage, number int64, data []byte) error {
	return t.tell(ctx, id, func(ctx context.Context, c *connection) error {
		_, err := c.client.WriteTerminal(ctx, connect.NewRequest(&spacev1.WriteTerminalRequest{Id: id.String(), Page: p.Page, Stream: p.Stream, Number: number, Data: data}))
		return err
	})
}

// Resize gives a terminal the size of the page. With redraw the program draws again,
// even in the size that it has.
func (t Terminals) Resize(ctx context.Context, id uuid.UUID, p TerminalPage, columns, rows uint32, redraw bool) error {
	return t.tell(ctx, id, func(ctx context.Context, c *connection) error {
		_, err := c.client.ResizeTerminal(ctx, connect.NewRequest(&spacev1.ResizeTerminalRequest{
			Id: id.String(), Page: p.Page, Stream: p.Stream, Columns: columns, Rows: rows, Redraw: redraw,
		}))
		return err
	})
}

// Present says whether somebody looks at the page.
func (t Terminals) Present(ctx context.Context, id uuid.UUID, p TerminalPage, present bool) error {
	return t.tell(ctx, id, func(ctx context.Context, c *connection) error {
		_, err := c.client.SetTerminalPresence(ctx, connect.NewRequest(&spacev1.SetTerminalPresenceRequest{Id: id.String(), Page: p.Page, Stream: p.Stream, Present: present}))
		return err
	})
}

// terminalsStopped is what follows from a machine that Letterati has stopped.
func (m *Manager) terminalsStopped(ctx context.Context, space uuid.UUID) error {
	n, err := dbq.New(m.o.Pool).MarkTerminalsStopped(ctx, dbq.MarkTerminalsStoppedParams{SpaceID: space, Now: m.o.Clock.Now()})
	if err != nil {
		return fmt.Errorf("the terminals of Space %s: %w", space, err)
	}
	if n > 0 {
		m.Notify()
	}
	return nil
}

// tidyTerminals ends those that nobody can get at any more.
func (m *Manager) tidyTerminals(ctx context.Context, space uuid.UUID, conn *connection) error {
	q := dbq.New(m.o.Pool)
	ids, err := q.ListEndingTerminals(ctx, space)
	if err != nil || len(ids) == 0 {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, terminalWithin)
	defer cancel()
	var failure error
	for _, id := range ids {
		if err := conn.endTerminals(ctx, []uuid.UUID{id}); err != nil {
			failure = errors.Join(failure, err)
		} else if err := q.DeleteTerminals(ctx, []uuid.UUID{id}); err != nil {
			return errors.Join(failure, err)
		}
	}
	m.Notify()
	return failure
}

// TidySoon has what is left to end in a Space ended now, such as the terminals of a room
// that was archived.
func (m *Manager) TidySoon(space uuid.UUID) { m.tidySoon(space) }
