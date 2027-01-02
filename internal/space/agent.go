package space

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/space/daemon"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

var (
	// ErrNotConnected means nothing can be done there right now.
	ErrNotConnected = errors.New("the Space is not connected")
	// ErrStarting is an ErrNotConnected: its machine starts, which takes longer
	// than whoever wanted to do something there was let wait.
	ErrStarting = fmt.Errorf("%w: its machine is still starting", ErrNotConnected)
	// ErrUncertain means that nobody knows whether a command started.
	ErrUncertain = errors.New("the command may have started or not")
	// ErrMissing means that the agent has no such process, or that there is
	// no such file; ErrFileExists that a new file's name is taken. The daemon's
	// come as an InvalidError.
	ErrMissing    = errors.New("not found")
	ErrFileExists = errors.New("the file is there already")
	// ErrOutside means that a file is not in the project it was to be in.
	ErrOutside = errors.New("the file is outside the project")
)

// InvalidError is a mistake in what the caller gave, in words for it.
type InvalidError struct {
	Reason string
	is     error // ErrMissing, ErrFileExists, ErrOutside or nil
}

func (e *InvalidError) Error() string { return e.Reason }

// Is tells the mistakes a caller handles apart.
func (e *InvalidError) Is(target error) bool { return e.is != nil && target == e.is }

// Agent is what one agent can do in the Spaces it has. Every call looks
// whether it has the Space: without a grant the answer is ErrNotFound, just
// as when there is no such Space. A call that waits looks again each time it
// goes on.
type Agent struct {
	m  *Manager
	id uuid.UUID
	// user looks at everything, and own is what no agent runs: the user, or the
	// core in the Space that the agent id has to itself, or a coding agent, or the
	// user where a room works.
	user, own    bool
	coding, room uuid.UUID
	// programs is the one Space of ForPrograms.
	programs uuid.UUID
	// quiet does nothing that counts as a use of the Space.
	quiet bool
}

// Quietly is the same, but what it does is no use of a Space: it does not start a
// machine that is stopped, nor keeps one from being. It is for what the core does of
// its own accord, and for what a page shows.
func (a Agent) Quietly() Agent {
	a.quiet = true
	return a
}

// As returns what an agent can do.
func (m *Manager) As(agent uuid.UUID) Agent { return Agent{m: m, id: agent} }

// AsUser looks at the commands of all agents in every Space, also after a
// Space was taken back. It is for what the user is shown; nothing an agent
// asks for goes through it. It starts nothing.
func (m *Manager) AsUser() Agent { return Agent{m: m, user: true, quiet: true} }

// ForUser is what is done on the user's own behalf, such as what coding agents
// need: they work with the user, and no agent is told of it. It has the
// processes started through it, and every Space that no agent has to itself:
// there the answer is ErrExclusive.
func (m *Manager) ForUser() Agent { return Agent{m: m, own: true} }

// ForCoding is what a coding agent does, and the core for it. It is as ForUser,
// but in the one Space where it works, and only for as long as it may work there:
// one that an agent put into its own Space may there, while that agent is in its
// room. Otherwise there is no such Space (ErrNotFound).
func (m *Manager) ForCoding(id uuid.UUID) Agent { return Agent{m: m, own: true, coding: id} }

// ForRoom is what the user does and sees where a room works, with a coding agent there
// or without: their terminals, and what a page shows, which goes only through what reads
// a Project. It is as ForUser, but in that one Space, and otherwise there is none
// (ErrNotFound). In one that an agent has to itself it is only for as long as a coding
// agent of the room could work there.
func (m *Manager) ForRoom(id uuid.UUID) Agent { return Agent{m: m, own: true, room: id} }

// ForPrograms is what the user sees and does of the coding agents' programs in one Space
// apart from any room: how they stand there, what is left of their quotas, and signing in.
// It is as ForUser, but in that one Space, whoever has it, since the accounts are the
// user's there as well.
func (m *Manager) ForPrograms(space uuid.UUID) Agent { return Agent{m: m, own: true, programs: space} }

// ForOwn is what the core looks for in a Space that an agent has to itself, when
// the agent wants a coding agent there. It is as ForUser, so that the agent does
// not find commands among its own that it never ran, and there is no other Space
// (ErrNotFound).
func (m *Manager) ForOwn(agent uuid.UUID) Agent { return Agent{m: m, id: agent, own: true} }

// Abandon ends a command of ForUser or ForCoding for whoever may do nothing there
// any more. Where the Space is not connected, it ends as soon as it is again.
func (m *Manager) Abandon(ctx context.Context, space uuid.UUID, process string) error {
	if err := dbq.New(m.o.Pool).AbandonProcess(ctx, dbq.AbandonProcessParams{SpaceID: space, ProcessID: process}); err != nil {
		return fmt.Errorf("end a command in Space %s: %w", space, err)
	}
	m.tidySoon(space)
	return nil
}

// Connected says whether anything can be done in a Space right now.
func (m *Manager) Connected(space uuid.UUID) bool {
	_, err := m.connection(space)
	return err == nil
}

// KeptWith is a file that a command may write beside its own output: it stays
// as long as that does, and goes with it. The path is as OpenFile takes it, and
// quoted as a shell does.
func KeptWith(process, name string) (path, quoted string) {
	path = daemon.Kept(process, name)
	return "~/" + path, `"$HOME"/'` + path + `'`
}

// Granted is a Space as the agent that has it sees it: it does not learn who
// else does.
type Granted struct {
	ID   uuid.UUID
	Name string
	Grant
	State State
	// Preparing says that its machine was never there yet.
	Preparing bool
	// Stops says that its machine is stopped when nobody uses it.
	Stops bool
	// Info is set while connected.
	Info *Info
}

// Spaces returns those the agent has, its main one first.
func (a Agent) Spaces(ctx context.Context) ([]Granted, error) {
	rows, err := dbq.New(a.m.o.Pool).ListSpacesOf(ctx, a.id)
	if err != nil {
		return nil, fmt.Errorf("list the Spaces of agent %s: %w", a.id, err)
	}
	out := make([]Granted, len(rows))
	for i, r := range rows {
		l := a.m.now(r.Space)
		c, err := decode(r.Space)
		if err != nil {
			return nil, err
		}
		// Why it takes so long is the user's to see.
		preparing := c.Container != nil && c.Container.ID == "" || c.Kibotos != nil && !c.Kibotos.Ready
		if preparing && l.state != StateDisabled {
			l.state = StatePreparing
		}
		out[i] = Granted{ID: r.Space.ID, Name: r.Space.Name, Grant: grant(r.SpaceGrant), State: l.state, Preparing: preparing, Stops: c.Kibotos != nil && !c.Kibotos.Always, Info: l.info}
	}
	return out, nil
}

// check fails unless the agent has the Space and, when one is named, the
// process. The user has all there are.
func (a Agent) check(ctx context.Context, space uuid.UUID, process string) error {
	if a.user {
		_, _, err := a.m.load(ctx, space)
		return err
	}
	q := dbq.New(a.m.o.Pool)
	if a.own {
		if err := a.mayOwn(ctx, q, space); err != nil || process == "" {
			return err
		}
		owns, err := q.IsUserProcess(ctx, dbq.IsUserProcessParams{SpaceID: space, ProcessID: process})
		if err != nil {
			return fmt.Errorf("look up a process: %w", err)
		}
		if !owns {
			return missing(process)
		}
		return nil
	}
	_, err := q.GetGrant(ctx, dbq.GetGrantParams{SpaceID: space, AgentID: a.id})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("look up a grant: %w", err)
	}
	if process == "" {
		return nil
	}
	owns, err := q.OwnsProcess(ctx, dbq.OwnsProcessParams{SpaceID: space, ProcessID: process, AgentID: a.id})
	if err != nil {
		return fmt.Errorf("look up a process: %w", err)
	}
	if !owns {
		return missing(process)
	}
	return nil
}

// mayOwn fails unless what no agent runs may be done in a Space for the one this
// is for.
func (a Agent) mayOwn(ctx context.Context, q *dbq.Queries, space uuid.UUID) error {
	var may bool
	var shut string
	var err error
	switch {
	case a.user:
		return nil // everywhere
	case a.programs != uuid.Nil:
		_, err = q.GetSpace(ctx, space)
		may = space == a.programs
	case a.room != uuid.Nil:
		shut, err = q.MayWorkForRoom(ctx, dbq.MayWorkForRoomParams{ID: a.room, SpaceID: space})
		may = shut == ""
	case a.coding != uuid.Nil:
		shut, err = q.MayCodeIn(ctx, dbq.MayCodeInParams{ID: a.coding, SpaceID: space})
		may = shut == ""
	case a.id != uuid.Nil:
		may, err = q.HasToItself(ctx, dbq.HasToItselfParams{SpaceID: space, AgentID: a.id})
	default:
		return exclusive(ctx, q, space)
	}
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !may {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("look up who may work in a Space: %w", err)
	}
	return nil
}

// exclusive fails when there is no such Space, or an agent has it to itself.
func exclusive(ctx context.Context, q *dbq.Queries, space uuid.UUID) error {
	taken, err := q.IsExclusive(ctx, space)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNotFound
	case err != nil:
		return fmt.Errorf("look up who has a Space: %w", err)
	case taken:
		return ErrExclusive
	}
	return nil
}

// missing is what the daemon says of an id it does not know: another agent's
// process is no different.
func missing(process string) error {
	return &InvalidError{Reason: "no process has the id " + say(process, 64), is: ErrMissing}
}

// connection returns the open connection to a Space, after check. The Space is in
// use until used is called, which starts its machine where that was stopped, and
// waits for it. What the user only looks at is no use of it.
func (a Agent) connection(ctx context.Context, space uuid.UUID, process string) (c *connection, used func(), err error) {
	if err := a.check(ctx, space, process); err != nil {
		return nil, nil, err
	}
	used = func() {}
	if !a.quiet {
		used = a.m.use(space)
		if a.m.Asleep(space) {
			if err := a.Ready(ctx, space); err != nil {
				used()
				return nil, nil, err
			}
		}
	}
	if c, err = a.m.connection(space); err != nil {
		used()
		return nil, nil, err
	}
	return c, used, nil
}

// await is connection, but waits while one is being made.
func (a Agent) await(ctx context.Context, space uuid.UUID, process string) (*connection, error) {
	for {
		a.m.mu.Lock()
		mc, changed := a.m.machines[space], a.m.changed
		var l live
		if mc != nil {
			l = mc.live
		}
		a.m.mu.Unlock()
		if err := a.check(ctx, space, process); err != nil {
			return nil, err
		}
		if l.conn != nil {
			return l.conn, nil
		}
		// Nobody is trying: waiting would never end. A Space with no loop yet
		// is one Run has not seen.
		if mc != nil && l.state.waits() {
			return nil, ErrNotConnected
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}

// errCutOff is a stream that ended without its last message.
var errCutOff = errors.New("the stream ended early")

// again runs a call that is safe to repeat until it gets through. It gives
// up when nobody is trying to connect any more.
func (a Agent) again(ctx context.Context, space uuid.UUID, process string, call func(*connection) error) error {
	for {
		c, err := a.await(ctx, space, process)
		if err != nil {
			return err
		}
		err = call(c)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil || (!broken(err) && !errors.Is(err, errCutOff)) {
			return c.failed(err)
		}
		c.check()
		if err := clock.Sleep(ctx, a.m.o.Clock, 200*time.Millisecond); err != nil {
			return err
		}
	}
}

// ProcessState is how a command stands.
type ProcessState string

const (
	ProcessRunning  ProcessState = "running"
	ProcessExited   ProcessState = "exited"
	ProcessStopped  ProcessState = "stopped"
	ProcessTimedOut ProcessState = "timed_out"
	// ProcessFailed means it never ran.
	ProcessFailed ProcessState = "failed"
	// ProcessLost means nobody saw it end.
	ProcessLost ProcessState = "lost"
)

var processStates = map[spacev1.ProcessState]ProcessState{
	spacev1.ProcessState_PROCESS_STATE_RUNNING:   ProcessRunning,
	spacev1.ProcessState_PROCESS_STATE_EXITED:    ProcessExited,
	spacev1.ProcessState_PROCESS_STATE_STOPPED:   ProcessStopped,
	spacev1.ProcessState_PROCESS_STATE_TIMED_OUT: ProcessTimedOut,
	spacev1.ProcessState_PROCESS_STATE_FAILED:    ProcessFailed,
	spacev1.ProcessState_PROCESS_STATE_LOST:      ProcessLost,
}

// Process is a command in a Space.
type Process struct {
	ID          string
	Command     string
	State       ProcessState
	ExitCode    int
	Error       string
	StartedAt   time.Time
	EndedAt     time.Time // zero while it runs
	OutputBytes int64
	// OutputPath is the file in the Space with all of the output.
	OutputPath string
}

// Ended reports whether the command is over, one way or another.
func (p Process) Ended() bool { return p.State != ProcessRunning }

func process(p *spacev1.Process) Process {
	out := Process{
		ID: say(p.GetId(), 64), Command: Clean(p.GetCommand()), State: processStates[p.GetState()], ExitCode: int(p.GetExitCode()),
		Error: say(p.GetError(), maxReason), StartedAt: p.GetStartedAt().AsTime(), OutputBytes: max(p.GetOutputBytes(), 0),
		OutputPath: say(p.GetOutputPath(), maxPath),
	}
	if out.State == "" {
		out.State = ProcessLost // nothing the core knows
	}
	if p.GetEndedAt() != nil {
		out.EndedAt = p.GetEndedAt().AsTime()
	}
	return out
}

// Command is what to run.
type Command struct {
	// ID names the process: lowercase letters, digits and dashes, at most
	// 64. The same id again starts nothing, so a core that was killed can
	// ask once more. Empty makes one.
	ID      string
	Command string
	// Directory is empty for the home directory.
	Directory string
	// InitialInput is what it reads first. The input ends there, unless
	// KeepInput keeps it open for WriteInput.
	InitialInput []byte
	KeepInput    bool
	// Caller is for whom it runs, so that `letterati` knows when the command calls
	// that; nil for a command that is no agent's, which does not find it either.
	Caller *Caller
	// Tools are for what the command starts with ToolsCommand; empty for none.
	Tools []byte
	// Timeout ends it; zero means no limit.
	Timeout time.Duration
	// Record writes down what the caller keeps of the command, in the
	// transaction that comes before it can run: when it fails, nothing starts.
	// It may be nil.
	Record func(ctx context.Context, tx pgx.Tx) error
}

// Caller is what a command and all that it starts find in their environment.
type Caller struct {
	// Agent is the agent's handle, or its name where it has none: an id would tell
	// nobody anything who reads it there.
	Agent string
	// Conversation is the one the command was started in.
	Conversation uuid.UUID
}

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// Start starts a command. It runs until it ends, whatever happens to the
// connection. With ErrUncertain, nobody knows whether it runs; Wait and
// Process find out later, and Stop makes sure that it does not.
func (a Agent) Start(ctx context.Context, space uuid.UUID, c Command) (Process, error) {
	if c.ID == "" {
		c.ID = uuid.Must(uuid.NewV7()).String()
	}
	switch {
	case !idPattern.MatchString(c.ID):
		return Process{}, &InvalidError{Reason: "a process id has lowercase letters, digits and dashes, at most 64"}
	case strings.TrimSpace(c.Command) == "":
		return Process{}, &InvalidError{Reason: "the command is empty"}
	case strings.ContainsRune(c.Command, 0):
		return Process{}, &InvalidError{Reason: "the command has a NUL in it"}
	}
	_, used, err := a.connection(ctx, space, "")
	if err != nil {
		return Process{}, err
	}
	defer used()
	if err := a.m.pass(ctx, hold{space, a.id}, hold{space: space}); err != nil {
		return Process{}, err
	}
	if err := a.record(ctx, space, c); err != nil {
		return Process{}, err
	}
	req := &spacev1.StartProcessRequest{Id: c.ID, Command: c.Command, Directory: c.Directory, InitialInput: c.InitialInput, Input: c.KeepInput, Tools: c.Tools}
	if c.Timeout > 0 {
		req.Timeout = durationpb.New(c.Timeout)
	}
	if by := c.Caller; by != nil {
		req.Caller = &spacev1.Caller{Agent: by.Agent, Conversation: by.Conversation.String()}
	}
	var p Process
	// With one id for every try, an answer lost on the way does not start
	// the command twice.
	err = a.again(ctx, space, c.ID, func(c *connection) error {
		res, err := c.client.StartProcess(ctx, connect.NewRequest(req))
		if err == nil {
			p = process(res.Msg.GetProcess())
		}
		return err
	})
	// The Space taken back meanwhile is no uncertainty: whatever started
	// there ends.
	if _, bad := errors.AsType[*InvalidError](err); err != nil && !bad && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrExclusive) {
		err = fmt.Errorf("%w: %w", ErrUncertain, err)
	}
	return p, err
}

// record writes down whose a command is before it can run. It holds the agent
// and the grant meanwhile, or for the user the Space, so that whoever pauses the
// agent, parts from it or takes the Space back finds the command. An agent that is
// dormant starts none: it is answered as if it did not have the Space.
func (a Agent) record(ctx context.Context, space uuid.UUID, c Command) error {
	err := db.InTx(ctx, a.m.o.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if a.own {
			return a.recordOwn(ctx, tx, q, space, c)
		}
		if since, err := q.HoldAgent(ctx, a.id); errors.Is(err, pgx.ErrNoRows) || err == nil && since != nil {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if _, err := q.HoldGrant(ctx, dbq.HoldGrantParams{SpaceID: space, AgentID: a.id}); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if err := q.RecordProcess(ctx, dbq.RecordProcessParams{SpaceID: space, ProcessID: c.ID, AgentID: &a.id, Now: a.m.o.Clock.Now()}); err != nil {
			return err
		}
		owns, err := q.OwnsProcess(ctx, dbq.OwnsProcessParams{SpaceID: space, ProcessID: c.ID, AgentID: a.id})
		if err == nil && !owns {
			err = &InvalidError{Reason: "this process id cannot be used"}
		}
		if err == nil && c.Record != nil {
			err = c.Record(ctx, tx)
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("write down a command: %w", err)
	}
	return nil
}

func (a Agent) recordOwn(ctx context.Context, tx pgx.Tx, q *dbq.Queries, space uuid.UUID, c Command) error {
	if _, err := q.HoldSpace(ctx, space); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err := a.mayOwn(ctx, q, space); err != nil {
		return err
	}
	if err := q.RecordUserProcess(ctx, dbq.RecordUserProcessParams{SpaceID: space, ProcessID: c.ID, Now: a.m.o.Clock.Now()}); err != nil {
		return err
	}
	owns, err := q.IsUserProcess(ctx, dbq.IsUserProcessParams{SpaceID: space, ProcessID: c.ID})
	if err == nil && !owns {
		err = &InvalidError{Reason: "this process id cannot be used"}
	}
	if err == nil && c.Record != nil {
		err = c.Record(ctx, tx)
	}
	return err
}

// Unlisted begins the id of a command that has as its input what no model may see
// (internal/secrets). It may print that, so an agent is not told of it and cannot read its output
// with a tool.
const Unlisted = "secret-"

// Process says how a command stands.
func (a Agent) Process(ctx context.Context, space uuid.UUID, id string) (Process, error) {
	c, used, err := a.connection(ctx, space, id)
	if err != nil {
		return Process{}, err
	}
	defer used()
	res, err := c.client.GetProcess(ctx, connect.NewRequest(&spacev1.GetProcessRequest{Id: id}))
	if err != nil {
		return Process{}, c.failed(err)
	}
	return process(res.Msg.GetProcess()), nil
}

// Processes lists the running and the recently ended commands of the agent, but
// for those that are Unlisted, newest first.
func (a Agent) Processes(ctx context.Context, space uuid.UUID) ([]Process, error) {
	c, used, err := a.connection(ctx, space, "")
	if err != nil {
		return nil, err
	}
	defer used()
	ids, err := dbq.New(a.m.o.Pool).ListProcessesOf(ctx, dbq.ListProcessesOfParams{SpaceID: space, AgentID: a.id})
	if err != nil {
		return nil, fmt.Errorf("list the processes: %w", err)
	}
	res, err := c.client.ListProcesses(ctx, connect.NewRequest(&spacev1.ListProcessesRequest{Ids: ids}))
	if err != nil {
		return nil, c.failed(err)
	}
	var out []Process
	for _, p := range res.Msg.GetProcesses() {
		if slices.Contains(ids, p.GetId()) && !strings.HasPrefix(p.GetId(), Unlisted) {
			out = append(out, process(p))
		}
	}
	return out, nil
}

// Wait returns how a command ended, once it has. It outlasts a broken
// connection, as long as somebody tries to connect again. A command that ended
// because the Space is being taken back is waited for until that is over, and
// then there is no such Space (ErrNotFound).
func (a Agent) Wait(ctx context.Context, space uuid.UUID, id string) (Process, error) {
	var p Process
	if err := a.check(ctx, space, id); err != nil {
		return p, err
	}
	defer a.m.use(space)()
	err := a.again(ctx, space, id, func(c *connection) error {
		res, err := c.client.WaitProcess(ctx, connect.NewRequest(&spacev1.WaitProcessRequest{Id: id}))
		// The daemon is told how long it is waited for, and may find that over a moment before
		// it is here.
		if connect.CodeOf(err) == connect.CodeDeadlineExceeded {
			return errCutOff
		}
		if err != nil {
			return err
		}
		if p = process(res.Msg.GetProcess()); !p.Ended() {
			return errCutOff
		}
		return nil
	})
	if err == nil {
		err = a.m.pass(ctx, hold{space, a.id}, hold{space: space})
	}
	if err == nil {
		err = a.check(ctx, space, "")
	}
	if err != nil {
		return Process{}, err
	}
	return p, nil
}

// WriteInput writes to a command started with KeepInput; end closes its
// input afterwards.
func (a Agent) WriteInput(ctx context.Context, space uuid.UUID, id string, data []byte, end bool) error {
	c, used, err := a.connection(ctx, space, id)
	if err != nil {
		return err
	}
	defer used()
	_, err = c.client.WriteInput(ctx, connect.NewRequest(&spacev1.WriteInputRequest{Id: id, Data: data, Close: end}))
	return c.failed(err)
}

// Follow passes a command's output from offset on to fn until the command
// has ended, and returns how it ended. It goes on where it was after the
// connection breaks. It is no use of the Space: whether a program that is only
// listened to is a reason to have the machine run is for others to know.
func (a Agent) Follow(ctx context.Context, space uuid.UUID, id string, offset int64, fn func([]byte) error) (Process, error) {
	var end Process
	var stopped error // fn's own error: not the connection's
	err := a.again(ctx, space, id, func(c *connection) error {
		stream, err := c.client.FollowOutput(ctx, connect.NewRequest(&spacev1.FollowOutputRequest{Id: id, Offset: offset, Follow: true}))
		if err != nil {
			return err
		}
		defer func() { _ = stream.Close() }()
		for stream.Receive() {
			if data := stream.Msg().GetData(); len(data) > 0 {
				if stopped = fn(data); stopped != nil {
					return nil
				}
				offset += int64(len(data))
			}
			if p := stream.Msg().GetProcess(); p != nil {
				end = process(p)
				return nil
			}
		}
		if err := stream.Err(); err != nil {
			return err
		}
		return errCutOff
	})
	if stopped != nil {
		err = stopped
	}
	return end, err
}

// Output returns at most limit bytes of a command's output from offset on;
// a negative offset counts from the end.
func (a Agent) Output(ctx context.Context, space uuid.UUID, id string, offset int64, limit int) ([]byte, error) {
	c, used, err := a.connection(ctx, space, id)
	if err != nil {
		return nil, err
	}
	defer used()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := c.client.FollowOutput(ctx, connect.NewRequest(&spacev1.FollowOutputRequest{Id: id, Offset: offset}))
	if err != nil {
		return nil, c.failed(err)
	}
	defer func() { _ = stream.Close() }()
	var out []byte
	for len(out) < limit && stream.Receive() {
		out = append(out, stream.Msg().GetData()...)
	}
	if err := stream.Err(); err != nil {
		return nil, c.failed(err)
	}
	return out[:min(len(out), limit)], nil
}

// StopLater has a command stopped once its machine can be reached, however often the core
// is started anew until then. It is written down in the caller's transaction. Where the
// machine is there, Stop is sooner.
func (a Agent) StopLater(ctx context.Context, tx pgx.Tx, space uuid.UUID, id string) error {
	return dbq.New(tx).StopProcess(ctx, dbq.StopProcessParams{SpaceID: space, ProcessID: id})
}

// Stop ends a command and what it started, but for what made a session of its
// own. One that has not started yet never will.
func (a Agent) Stop(ctx context.Context, space uuid.UUID, id string) (Process, error) {
	c, used, err := a.connection(ctx, space, id)
	if err != nil {
		return Process{}, err
	}
	defer used()
	res, err := c.client.StopProcess(ctx, connect.NewRequest(&spacev1.StopProcessRequest{Id: id}))
	if err != nil {
		return Process{}, c.failed(err)
	}
	return process(res.Msg.GetProcess()), nil
}
