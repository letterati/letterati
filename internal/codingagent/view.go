package codingagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/db/dbq"
)

// Why one cannot work where it is, as coding_shut in the database says. It is said
// for as long as that lasts, and kept nowhere.
const (
	// ProblemExclusive is that an agent has the Space to itself now.
	ProblemExclusive = "exclusive"
	// ProblemTaken and ProblemLeft are about one in an agent's own Space: that no
	// agent has it to itself any more, and that the one that has is not in the
	// room, or dormant.
	ProblemTaken = "taken"
	ProblemLeft  = "left"
	// ProblemGone is that the Space was deleted, of which pages are told otherwise.
	ProblemGone = "gone"
	// ProblemLate is that it took too long to make its conversation shorter.
	ProblemLate = "late"
	// ProblemRemoved is that it was taken out of the room, for good. Pages are told of
	// it as a former one, and an agent that waited for it is told this.
	ProblemRemoved = "removed"
)

// maxTold is how big a request may be to be told whole wherever it waits. Of a
// bigger one the beginning is told; its step has all of it.
const maxTold = 64 << 10

// turnsAPage is how many turns a page is given at a time.
const turnsAPage = 20

// Agent is a coding agent as the user sees it.
type Agent struct {
	ID     uuid.UUID
	Vendor string
	// Space is Nil once it is deleted; its name is kept.
	Space     uuid.UUID
	SpaceName string
	Directory string
	// Own says that an agent put it into its own Space.
	Own bool
	driver.Settings
	// Turn is the one that runs, if one does.
	Turn *Turn
	// Tasks go on beside that turn, or after it, in the order they began.
	Tasks []Task
	// Context is how long the conversation is for its model; without Tokens nobody
	// knows.
	Context driver.Context
	// Compaction is that the conversation is to be made shorter, or is just being; nil
	// when that is over.
	Compaction *Compaction

	Requests []Request
	// Stopping says that the user has stopped it and that is not over yet.
	Stopping bool
	Problem  *driver.Problem
	Revision int64
	// Away says that its Space is not connected, and not only stopped until it is
	// used.
	Away bool
}

// Task is a subagent that is at work, or a command that nobody waits for.
type Task struct {
	// Shown is its step, in brief. That of a command may be over.
	Shown
	Turn uuid.UUID
	// By is what the subagent is called that began it; empty for the coding agent.
	By string
	// CanEnd says that the user can have it ended, Ending that they want that, and
	// Resisted that it was tried and goes on.
	CanEnd, Ending, Resisted bool
}

// UnderWay is how many subagents are at work, and commands nobody waits for.
func (a *Agent) UnderWay() (subagents, commands int) {
	for _, t := range a.Tasks {
		if t.Kind == driver.Agent {
			subagents++
		} else {
			commands++
		}
	}
	return subagents, commands
}

// Compaction is that the conversation is made shorter because the user wants that.
type Compaction struct {
	// Of is whose it is.
	ID, Of uuid.UUID
	// State is empty while it waits.
	State   driver.State
	Problem *driver.Problem
	// Began is when the program was at it, or nil.
	Began *time.Time
	// After is the last event of the room when it began, or 0 while it waits.
	After int64
	// Before and Now are how long the conversation was and is, in tokens; 0 when nobody
	// knows.
	Before, Now int64
}

// waitingState is the state of a compaction in the database that has not begun.
const waitingState = "waiting"

func readCompaction(k dbq.CodingCompaction) (Compaction, error) {
	out := Compaction{ID: k.ID, Of: k.CodingAgentID, Began: k.BeganAt, Before: k.TokensBefore, Now: k.TokensAfter}
	if k.State != waitingState {
		out.State = driver.State(k.State)
		if k.AfterEventID != nil {
			out.After = *k.AfterEventID
		}
	}
	var err error
	out.Problem, err = readProblem(k.Problem)
	return out, err
}

// Former is one that was taken out of a room.
type Former struct {
	ID       uuid.UUID
	Vendor   string
	Revision int64
}

// Turn is what it does until it rests.
type Turn struct {
	// Of is whose it is.
	ID, Of uuid.UUID
	driver.Settings
	State   driver.State
	Problem *driver.Problem
	Started time.Time
	Ended   *time.Time
	// After is the last event of the room when it ended.
	After                        int64
	Steps, Files, Added, Removed int
	// At is the step it is at, in brief, while it runs.
	At *Shown
	// Agents are the subagents that the coding agent itself sent out, in brief.
	Agents []Shown
}

// Shown is a step in its turn.
type Shown struct {
	Step
	ID, Parent int64
	Started    time.Time
	Ended      *time.Time
	// Brief says that only the beginning of it is there.
	Brief bool
	// Request is there for a step Asked.
	Request *Request
}

// Request is something it asked, and how that stands.
type Request struct {
	driver.Request
	ID     uuid.UUID
	State  string // waiting, gone, or a driver.Verdict
	Reason string
	Asked  time.Time
	// Whole is the step that has all of it, when this is only its beginning.
	Whole int64
}

func readProblem(raw []byte) (*driver.Problem, error) {
	if raw == nil {
		return nil, nil
	}
	var p driver.Problem
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("read a problem: %w", err)
	}
	return &p, nil
}

func readTurn(r dbq.CodingTurnsRow) (Turn, error) {
	t := r.CodingTurn
	out := Turn{
		ID: t.ID, Of: t.CodingAgentID, Settings: driver.Settings{Model: t.Model, Effort: t.Effort, Free: t.Permission == permissionOpen}, State: driver.State(t.State),
		Started: t.StartedAt, Ended: t.EndedAt, Steps: int(r.Steps), Files: int(r.Files), Added: int(r.Added), Removed: int(r.Removed),
	}
	if t.AfterEventID != nil {
		out.After = *t.AfterEventID
	}
	var err error
	out.Problem, err = readProblem(t.Problem)
	return out, err
}

// sentOut puts to some turns the subagents that were sent out in them.
func sentOut(ctx context.Context, q *dbq.Queries, turns map[uuid.UUID]*Turn) error {
	if len(turns) == 0 {
		return nil
	}
	rows, err := q.AgentsSentOut(ctx, slices.Collect(maps.Keys(turns)))
	if err != nil {
		return fmt.Errorf("the subagents of some turns: %w", err)
	}
	for _, r := range rows {
		s := Shown{ID: r.ID, Started: r.StartedAt, Ended: r.EndedAt, Brief: true}
		if err := json.Unmarshal(r.Brief, &s.Step); err != nil {
			return fmt.Errorf("read step %d: %w", r.ID, err)
		}
		s.State = driver.State(r.State)
		turns[r.TurnID].Agents = append(turns[r.TurnID].Agents, s)
	}
	return nil
}

func readRequest(r dbq.CodingRequest, short bool) (Request, error) {
	out := Request{ID: r.ID, State: r.State, Reason: r.Reason, Asked: r.AskedAt}
	if err := json.Unmarshal(r.Body, &out.Request); err != nil {
		return out, fmt.Errorf("read request %s: %w", r.ID, err)
	}
	if short {
		out.Request, out.Reason = briefRequest(out.Request), begins(out.Reason)
	}
	return out, nil
}

// In returns the coding agents of some rooms, by the room. It is asked for
// again whenever anything changes anywhere, so it takes few and small queries,
// and only one when there are none.
func (h *Host) In(ctx context.Context, rooms []uuid.UUID) (map[uuid.UUID]*Agent, error) {
	return h.in(ctx, dbq.New(h.Pool), rooms)
}

func (h *Host) in(ctx context.Context, q *dbq.Queries, rooms []uuid.UUID) (map[uuid.UUID]*Agent, error) {
	if len(rooms) == 0 {
		return nil, nil
	}
	rows, err := q.CodingAgentsIn(ctx, rooms)
	if err != nil {
		return nil, fmt.Errorf("the coding agents of some rooms: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	out, byID, ids := map[uuid.UUID]*Agent{}, map[uuid.UUID]*Agent{}, make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		c := r.CodingAgent
		a := &Agent{ID: c.ID, Vendor: c.Vendor, SpaceName: r.Space, Directory: c.Directory, Settings: settings(c), Own: c.Own, Stopping: c.StoppingAt != nil, Revision: c.Revision, Context: contextOf(c)}
		if c.SpaceID != nil {
			a.Space, a.Away = *c.SpaceID, !h.Spaces.Connected(*c.SpaceID) && !h.Spaces.Asleep(*c.SpaceID)
		}
		if a.Problem, err = readProblem(c.Problem); err != nil {
			return nil, err
		}
		if r.Shut != "" && r.Shut != ProblemGone {
			a.Problem = &driver.Problem{Kind: r.Shut}
		}
		out[r.ConversationID], byID[c.ID] = a, a
		ids = append(ids, c.ID)
	}
	turns, err := q.CodingTurns(ctx, dbq.CodingTurnsParams{Ids: ids, Running: true, Most: int32(len(ids))}) //nolint:gosec // rooms on a page
	if err != nil {
		return nil, fmt.Errorf("the turns that run: %w", err)
	}
	var running []uuid.UUID
	at := map[uuid.UUID]*Turn{}
	for _, r := range turns {
		t, err := readTurn(r)
		if err != nil {
			return nil, err
		}
		byID[r.CodingTurn.CodingAgentID].Turn, at[t.ID] = &t, &t
		running = append(running, t.ID)
	}
	if len(running) > 0 {
		steps, err := q.StepsUnderWay(ctx, running)
		if err != nil {
			return nil, fmt.Errorf("the steps under way: %w", err)
		}
		for _, r := range steps {
			s := Shown{ID: r.ID, Started: r.StartedAt, Ended: r.EndedAt, Brief: true}
			if err := json.Unmarshal(r.Brief, &s.Step); err != nil {
				return nil, fmt.Errorf("read step %d: %w", r.ID, err)
			}
			s.State = driver.State(r.State)
			t := at[r.TurnID]
			if s.Kind == driver.Agent {
				t.Agents = append(t.Agents, s)
			}
			if s.State == driver.Running {
				t.At = &s
			}
		}
	}
	tasks, err := q.CodingTasksOf(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("what goes on: %w", err)
	}
	for _, r := range tasks {
		t := Task{Shown: Shown{ID: r.StepID, Parent: r.ParentID, Started: r.StartedAt, Brief: true}, Turn: r.TurnID, By: r.ByName, CanEnd: r.CanEnd, Ending: r.Ending, Resisted: r.Resisted}
		if err := json.Unmarshal(r.Brief, &t.Step); err != nil {
			return nil, fmt.Errorf("read step %d: %w", r.StepID, err)
		}
		a := byID[r.CodingAgentID]
		a.Tasks = append(a.Tasks, t)
	}
	open, err := q.OpenCompactions(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("the compactions under way: %w", err)
	}
	for _, k := range open {
		one, err := readCompaction(k)
		if err != nil {
			return nil, err
		}
		byID[k.CodingAgentID].Compaction = &one
	}
	asked, err := q.WaitingRequests(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("the requests that wait: %w", err)
	}
	for _, r := range asked {
		// Where nothing else has all of it, it is told whole.
		short := len(r.CodingRequest.Body) > maxTold && r.StepID != 0
		one, err := readRequest(r.CodingRequest, short)
		if err != nil {
			return nil, err
		}
		if short {
			one.Whole = r.StepID
		}
		a := byID[r.CodingRequest.CodingAgentID]
		a.Requests = append(a.Requests, one)
	}
	return out, nil
}

// Former returns those that were taken out of some rooms, by the room, in the order
// they came.
func (h *Host) Former(ctx context.Context, rooms []uuid.UUID) (map[uuid.UUID][]Former, error) {
	rows, err := dbq.New(h.Pool).FormerCodingAgents(ctx, rooms)
	if err != nil {
		return nil, fmt.Errorf("the coding agents that were in some rooms: %w", err)
	}
	out := map[uuid.UUID][]Former{}
	for _, r := range rows {
		out[r.ConversationID] = append(out[r.ConversationID], Former{r.ID, r.Vendor, r.Revision})
	}
	return out, nil
}

// everIn returns the coding agents that are or were in a room.
func (h *Host) everIn(ctx context.Context, q *dbq.Queries, room uuid.UUID) ([]uuid.UUID, error) {
	rows, err := q.CodingAgentsIn(ctx, []uuid.UUID{room})
	if err != nil {
		return nil, fmt.Errorf("the coding agent of room %s: %w", room, err)
	}
	former, err := h.Former(ctx, []uuid.UUID{room})
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	for _, r := range rows {
		ids = append(ids, r.CodingAgent.ID)
	}
	for _, f := range former[room] {
		ids = append(ids, f.ID)
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("the coding agents in room %s: %w", room, ErrNone)
	}
	return ids, nil
}

// asksAPage is how many requests a page is given at a time.
const asksAPage = 20

// Ask is a request in brief, with where it is in the conversation.
type Ask struct {
	Request
	// Turn is Nil, and Step 0, when it was asked outside of any.
	Turn uuid.UUID
	Step int64
	// Answered is when it was decided, or did not wait any more.
	Answered *time.Time
}

// Asks returns what was asked in a room, the latest first: the last ones, or those
// before one of them; and how many there are of all.
func (h *Host) Asks(ctx context.Context, room, before uuid.UUID) ([]Ask, int, error) {
	q := dbq.New(h.Pool)
	ids, err := h.everIn(ctx, q, room)
	if err != nil {
		return nil, 0, err
	}
	p := dbq.AskedRequestsParams{Ids: ids, Most: asksAPage}
	if before != uuid.Nil {
		p.Before = &before
	}
	rows, err := q.AskedRequests(ctx, p)
	if err != nil {
		return nil, 0, fmt.Errorf("what was asked in room %s: %w", room, err)
	}
	out, all := make([]Ask, len(rows)), 0
	for i, r := range rows {
		one, err := readRequest(r.CodingRequest, true)
		if err != nil {
			return nil, 0, err
		}
		out[i], all = Ask{Request: one, Step: r.StepID, Answered: r.CodingRequest.AnsweredAt}, int(r.Asked)
		if r.CodingRequest.TurnID != nil {
			out[i].Turn = *r.CodingRequest.TurnID
		}
	}
	return out, all, nil
}

// Turns are some of those in a room, the oldest first.
type Turns struct {
	Turns []Turn
	// More says that there are more before.
	More bool
	// Compactions are those since the first of these turns, or since ever when there are
	// no more.
	Compactions []Compaction
}

// Turns returns the latest turns in a room before one of them, or the last
// when that is Nil. They are those of all coding agents that are or were there.
func (h *Host) Turns(ctx context.Context, room, before uuid.UUID) (Turns, error) {
	q := dbq.New(h.Pool)
	ids, err := h.everIn(ctx, q, room)
	if err != nil {
		return Turns{}, err
	}
	p := dbq.CodingTurnsParams{Ids: ids, Most: turnsAPage + 1}
	if before != uuid.Nil {
		p.Before = &before
	}
	found, err := q.CodingTurns(ctx, p)
	if err != nil {
		return Turns{}, fmt.Errorf("the turns in room %s: %w", room, err)
	}
	out := Turns{More: len(found) > turnsAPage}
	found = found[:min(len(found), turnsAPage)]
	slices.Reverse(found)
	for _, r := range found {
		t, err := readTurn(r)
		if err != nil {
			return Turns{}, err
		}
		out.Turns = append(out.Turns, t)
	}
	byID := map[uuid.UUID]*Turn{}
	for i := range out.Turns {
		byID[out.Turns[i].ID] = &out.Turns[i]
	}
	if err := sentOut(ctx, q, byID); err != nil {
		return Turns{}, err
	}
	between := dbq.CompactionsBetweenParams{Ids: ids, Before: p.Before}
	if out.More {
		between.Since = &out.Turns[0].ID
	}
	compactions, err := q.CompactionsBetween(ctx, between)
	if err != nil {
		return Turns{}, fmt.Errorf("the compactions in room %s: %w", room, err)
	}
	for _, k := range compactions {
		one, err := readCompaction(k)
		if err != nil {
			return Turns{}, err
		}
		out.Compactions = append(out.Compactions, one)
	}
	return out, nil
}

// Steps returns the steps of a turn in brief, in the order they began: those
// that changed after a revision, with the revision to ask with the next time.
func (h *Host) Steps(ctx context.Context, turn uuid.UUID, after int64) ([]Shown, int64, error) {
	rows, err := dbq.New(h.Pool).CodingSteps(ctx, dbq.CodingStepsParams{TurnID: turn, After: after})
	if err != nil {
		return nil, 0, fmt.Errorf("the steps of turn %s: %w", turn, err)
	}
	out := make([]Shown, len(rows))
	for i, r := range rows {
		out[i] = Shown{ID: r.ID, Parent: r.ParentID, Started: r.StartedAt, Ended: r.EndedAt, Brief: true}
		if err := json.Unmarshal(r.Brief, &out[i].Step); err != nil {
			return nil, 0, fmt.Errorf("read step %d: %w", r.ID, err)
		}
		out[i].State = driver.State(r.State)
		after = max(after, r.Revision)
	}
	return out, after, h.askedIn(ctx, out)
}

// Step returns all of one step.
func (h *Host) Step(ctx context.Context, id int64) (Shown, error) {
	r, err := dbq.New(h.Pool).CodingStep(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Shown{}, ErrNone
	}
	if err != nil {
		return Shown{}, fmt.Errorf("read step %d: %w", id, err)
	}
	out := []Shown{{ID: r.ID, Parent: r.ParentID, Started: r.StartedAt, Ended: r.EndedAt}}
	if err := json.Unmarshal(r.Body, &out[0].Step); err != nil {
		return Shown{}, fmt.Errorf("read step %d: %w", id, err)
	}
	out[0].State = driver.State(r.State)
	return out[0], h.askedIn(ctx, out)
}

// askedIn puts the requests to the steps that have one.
func (h *Host) askedIn(ctx context.Context, steps []Shown) error {
	at := map[uuid.UUID]*Shown{}
	var ids []uuid.UUID
	for i := range steps {
		if id, err := uuid.Parse(steps[i].Step.Request); err == nil {
			at[id] = &steps[i]
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := dbq.New(h.Pool).CodingRequests(ctx, ids)
	if err != nil {
		return fmt.Errorf("read some requests: %w", err)
	}
	for _, r := range rows {
		one, err := readRequest(r, at[r.ID].Brief)
		if err != nil {
			return err
		}
		at[r.ID].Request = &one
	}
	return nil
}
