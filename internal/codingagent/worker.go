package codingagent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/live"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

const (
	// idle is how long a process stays with nothing to do. The next word opens
	// its session again.
	idle = 10 * time.Minute
	// answersWithin is how long something written may go without a sign that it
	// arrived, and firstWithin the same for a program that has not taken
	// anything yet: it may ask its vendor this and that before, over a slow line.
	answersWithin = 10 * time.Second
	firstWithin   = time.Minute
	// stopsWithin is how long a turn has to end once the program was told to
	// stop.
	stopsWithin = 15 * time.Second
	// compactsWithin is how long it may make its conversation shorter.
	compactsWithin = 10 * time.Minute
	// endsWithin is how long one of its tasks has to end once that was asked for,
	// before the user may try again.
	endsWithin = 15 * time.Second
	// maxTasks is how many of them are kept.
	maxTasks = 100
	// callWithin is how long a machine has to answer.
	callWithin = 30 * time.Second
	// tries is how many processes in a row may end without having taken what
	// they were told.
	tries = 3
	// errorsKept is how much of the end of what a program printed as errors is
	// read.
	errorsKept = 4 << 10
	// saveEvery and saveBytes bound how long pure streaming deltas may defer
	// persisting read_offset to Postgres.
	saveEvery = time.Second
	saveBytes = 64 << 10
)

// memory is what the Host knows of one beside the columns: coding_agents.state.
type memory struct {
	// Session is the driver's.
	Session json.RawMessage `json:"session,omitempty"`
	// Settings are what the session was told last.
	Settings driver.Settings `json:"settings"`
	// Given are the inputs the session was given that the program has not
	// taken, and Asked the requests that wait, with the driver's name for each.
	Given []string             `json:"given,omitempty"`
	Asked map[uuid.UUID]string `json:"asked,omitempty"`
	// Owed are the answers to requests that may not have been written yet: a
	// program waits for one for as long as it takes, and says nothing when it
	// comes. So they are written until that has worked. One it gets twice, it
	// does not wait for any more; only the reason of a refusal, which Codex is
	// told as something said, it may then read twice in the same turn.
	Owed []byte `json:"owed,omitempty"`
	// Compaction is the one the session was told of, until it is over. Late is since
	// when it has to stop because it takes too long.
	Compaction uuid.UUID `json:"compaction,omitzero"`
	Late       time.Time `json:"late,omitzero"`
	// Ending are the tasks the session was told to end, by the step, and when.
	Ending map[int64]time.Time `json:"ending,omitempty"`
	// Stops is what the user ended that the next process has to say.
	Stops []string `json:"stops,omitempty"`
	// Turn is the one that runs. Begun says that it has what it began with:
	// what is taken after that was said while it worked.
	Turn  string `json:"turn,omitempty"`
	Begun bool   `json:"begun,omitempty"`
	// For are the members whose words went into the turn that runs, or into the
	// last one: when the program begins one by itself, that answers the same.
	For []uuid.UUID `json:"for,omitempty"`
	// With is the agent that the process was told is in the room; Nil for none.
	With uuid.UUID `json:"with,omitzero"`
	// Connectors is what the process was started with.
	Connectors driver.Connectors `json:"connectors,omitempty"`
	// Blank says that the session has not taken anything yet.
	Blank bool `json:"blank,omitempty"`
	// Lively says that this process has done something, and Failed counts the
	// ones in a row that ended without.
	Lively bool `json:"lively,omitempty"`
	Failed int  `json:"failed,omitempty"`
	// Core is the Host.self of the core that started the process.
	Core uuid.UUID `json:"core,omitzero"`
	// Lost says that the session was gone, and that no turn tells of it yet.
	// Useless says it of this very process.
	Lost    bool `json:"lost,omitempty"`
	Useless bool `json:"useless,omitempty"`
}

// worker looks after one coding agent, and is the only one that changes what
// the database has of its process and its session. Whatever it does with the
// session is in the database before anything counts on it; when that fails, the
// worker is thrown away with all it knows.
type worker struct {
	*Host
	id  uuid.UUID
	as  space.Agent
	row dbq.GetCodingAgentRow
	mem memory
	// session is nil while no process is looked after, or when what the
	// database has of it cannot be read.
	session     driver.Session
	loaded      string // the process it belongs to
	out         *reader
	offset      int64
	savedOffset int64
	savedAt     time.Time
	// puts are the files that go to its machine or are there, by their id, and
	// moving those who bring them.
	puts   map[uuid.UUID]*put
	moving sync.WaitGroup
	// came says that the process begins with what one is told that has just come.
	came bool
	// cutOff says that the call that was to start the process got no answer in
	// time, so that its machine may never have heard of it.
	cutOff bool
	// ending says that the process has been told to end, and outdated that it has to,
	// for the next one to begin with what was said.
	ending, outdated bool
	// printing are the commands whose output is being followed.
	printing []*prints
	// listed are the tasks as the database has them, as far as is known.
	listed []task
	// news says that the last change had something that is shown.
	news bool
	// These are when something is over; zero when nothing is waited for.
	stopBy, answerBy, idleAt time.Time
}

func (w *worker) detach() {
	if w.out != nil {
		w.out.close()
		w.out = nil
	}
	for _, p := range w.printing {
		w.unfollow(p)
	}
	w.printing = nil
	w.Live.ClearAuthor(w.id)
}

// errRests says that there is nothing left to do.
var errRests = errors.New("nothing to do")

func (w *worker) run(ctx context.Context) error {
	for {
		ring := w.Bell.Next()
		var err error
		if w.row, err = dbq.New(w.Pool).GetCodingAgent(ctx, w.id); err != nil {
			return fmt.Errorf("read a coding agent: %w", err)
		}
		until, err := w.act(ctx)
		if errors.Is(err, errRests) {
			return nil
		}
		if err != nil {
			return err
		}
		var ready <-chan struct{}
		if w.out != nil {
			ready = w.out.ready
		}
		wait := lookEvery
		if !until.IsZero() {
			wait = min(wait, until.Sub(w.Clock.Now()))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ring:
		case <-ready:
		case <-w.Clock.After(wait):
		}
	}
}

// act does all there is to do now, and says when to look again at the latest;
// zero when there is no such time.
func (w *worker) act(ctx context.Context) (time.Time, error) {
	c := w.row.CodingAgent
	if c.ProcessID == "" {
		return w.begin(ctx)
	}
	if err := w.load(); err != nil {
		// Written by another version of the driver. The next process gets the
		// session from the vendor.
		w.Log.Warn("the state of a coding agent cannot be read", "coding_agent", w.id, "err", err)
		if err := w.surely(ctx); err != nil {
			return time.Time{}, err
		}
		return w.Clock.Now(), w.finish(ctx, change{}, nil)
	}
	if w.row.Shut != "" {
		// What it did until just now is told still, as far as it was read, but for
		// one that was taken out: that says nothing more. Nothing else can be asked of
		// the machine for it any more.
		ch := change{}
		if w.out != nil && w.row.Shut != ProblemRemoved {
			lines, _ := w.out.take()
			w.heed(&ch, lines)
		}
		if err := w.surely(ctx); err != nil {
			return time.Time{}, err
		}
		return w.Clock.Now(), w.finish(ctx, ch, nil)
	}
	return w.attend(ctx)
}

func (w *worker) driver() (driver.Driver, error) {
	d := w.Drivers[w.row.CodingAgent.Vendor]
	if d == nil {
		return nil, fmt.Errorf("there is no driver for %s", w.row.CodingAgent.Vendor)
	}
	return d, nil
}

func (w *worker) load() error {
	c := w.row.CodingAgent
	if w.loaded == c.ProcessID {
		return nil
	}
	w.detach()
	w.mem, w.session, w.loaded, w.offset, w.savedOffset, w.savedAt, w.ending, w.listed = memory{}, nil, "", c.ReadOffset, c.ReadOffset, w.Clock.Now(), false, nil
	w.stopBy, w.answerBy, w.idleAt = time.Time{}, time.Time{}, time.Time{}
	if err := json.Unmarshal(c.State, &w.mem); err != nil {
		return err
	}
	d, err := w.driver()
	if err != nil {
		return err
	}
	if w.session, err = d.Load(w.mem.Session); err != nil {
		w.session = nil
		return err
	}
	w.loaded = c.ProcessID
	return nil
}

func settings(c dbq.CodingAgent) driver.Settings {
	return driver.Settings{Model: c.Model, Effort: c.Effort, Free: c.Permission == permissionOpen}
}

// The values of coding_agents.permission.
const (
	permissionConfig = "config"
	permissionOpen   = "open"
)

func permission(free bool) string {
	if free {
		return permissionOpen
	}
	return permissionConfig
}

// change is what came of something the session was told, not yet written down.
type change struct {
	write []byte
	what  []happened
	live  []driver.Live
	run   []string
}

// happened is a happening with the settings the session had then.
type happened struct {
	driver.Happening
	settings driver.Settings
	// pictures are those of a step that were kept, and unkept is how many were not.
	pictures []events.File
	unkept   int
}

func (c *change) add(r driver.Result, s driver.Settings) {
	c.write = append(c.write, r.Write...)
	c.live = append(c.live, r.Live...)
	c.run = append(c.run, r.Run...)
	for _, h := range r.What {
		c.what = append(c.what, happened{Happening: h, settings: s})
	}
}

func has[T driver.Happening](c change) bool {
	return slices.ContainsFunc(c.what, func(h happened) bool { _, ok := h.Happening.(T); return ok })
}

// errMoved undoes the start of a process that is not wanted any more.
var errMoved = errors.New("not wanted any more")

// compacts says that the user wants the conversation made shorter.
func (w *worker) compacts() bool { return w.row.Compaction != uuid.Nil }

// compact has the session do that, once.
func (w *worker) compact(ch *change) {
	if w.compacts() && w.mem.Compaction != w.row.Compaction {
		w.mem.Compaction, w.mem.Late = w.row.Compaction, time.Time{}
		ch.add(w.session.Compact(), w.mem.Settings)
	}
}

// uncompacted is how a compaction ends that cannot be, or nil while it can.
func (w *worker) uncompacted() *driver.Compacted {
	switch {
	case w.row.CompactionStopping, w.row.Archived, w.row.Shut == ProblemRemoved:
		return &driver.Compacted{State: driver.Stopped}
	case w.row.Shut != "":
		return &driver.Compacted{State: driver.Failed, Problem: away(w.row)}
	case w.row.CodingAgent.SessionID == "":
		return &driver.Compacted{State: driver.Failed, Problem: &driver.Problem{Kind: driver.ProblemNothing}}
	}
	return nil
}

// begin starts a process when there is something to say or to do.
func (w *worker) begin(ctx context.Context) (time.Time, error) {
	c := w.row.CodingAgent
	w.detach()
	w.loaded, w.cutOff = "", false
	unwanted := func(r dbq.GetCodingAgentRow) bool {
		return r.Archived || r.Shut != "" || r.CodingAgent.Problem != nil
	}
	if w.compacts() {
		if over := w.uncompacted(); over != nil {
			return w.Clock.Now(), w.closes(ctx, *over)
		}
	}
	if w.row.Archived || c.Problem != nil {
		return time.Time{}, errRests
	}
	inbox, err := dbq.New(w.Pool).CodingInbox(ctx, w.row.MemberID)
	if err != nil {
		return time.Time{}, fmt.Errorf("read what was said: %w", err)
	}
	if !slices.ContainsFunc(inbox, isFor) && !w.compacts() {
		return time.Time{}, errRests
	}
	if unwanted(w.row) {
		return time.Time{}, w.turnDown(ctx, inbox)
	}
	in := *c.SpaceID
	if !w.Spaces.Connected(in) {
		w.Spaces.Need(in)
		return time.Time{}, nil // it rings when it is
	}
	var known int64
	if len(inbox) > 0 {
		known = inbox[len(inbox)-1].Event.ID
	}
	d, err := w.driver()
	if err != nil {
		return w.Clock.Now(), w.cannot(ctx, driver.Problem{Kind: driver.ProblemOther, Detail: err.Error()}, known, inbox)
	}
	switch at, err := w.stat(ctx, in, c.Directory); {
	case errors.Is(err, space.ErrNotConnected), errors.Is(err, space.ErrExclusive), errors.Is(err, space.ErrNotFound):
		return w.Clock.Now().Add(time.Second), nil // the next look says how it stands
	case errors.Is(err, space.ErrMissing), err == nil && !at.Dir:
		return w.Clock.Now(), w.cannot(ctx, driver.Problem{Kind: driver.ProblemDirectory, Detail: c.Directory}, known, inbox)
	case err != nil:
		return time.Time{}, err
	}

	all := inbox
	if inbox, err = w.brought(ctx, in, inbox); err != nil {
		return time.Time{}, err
	}
	if !slices.ContainsFunc(inbox, isFor) && !w.compacts() {
		return time.Time{}, nil // it rings when the files are there
	}

	begun, err := dbq.New(w.Pool).HasCodingBegun(ctx, &w.id)
	if err != nil {
		return time.Time{}, fmt.Errorf("whether it was told anything before: %w", err)
	}
	// Goes by what the database says that it took, so that one that has taken
	// nothing is always told the same, whatever became of its processes before.
	w.came = !begun
	var was memory
	_ = json.Unmarshal(c.State, &was) // else nothing is known of the ones before
	w.mem = memory{Core: w.self, Settings: settings(c), Failed: was.Failed, Lost: was.Lost, For: was.For, With: w.row.AgentID, Connectors: driver.Connectors(w.row.Connectors), Blank: was.Blank || c.SessionID == "" || w.came}
	with, err := w.beside(ctx)
	if err != nil {
		return time.Time{}, err
	}
	open := driver.Open{
		Session: c.SessionID, Directory: c.Directory, Settings: w.mem.Settings, Connectors: w.mem.Connectors,
		Instructions: prompt.CodingAgent(c.Language, with), Phrases: prompt.CodingPhrases(c.Language), Stops: was.Stops,
	}
	if err := json.Unmarshal(c.Grants, &open.Grants); err != nil {
		return time.Time{}, fmt.Errorf("read the grants: %w", err)
	}
	id := "coding-" + uuid.Must(uuid.NewV7()).String()
	if open.Given, err = w.as.ForCodingAgent(in, w.id.String()); err != nil {
		return w.Clock.Now().Add(time.Second), nil // as above
	}
	tools, err := w.tools(ctx, &open, id)
	if errors.Is(err, space.ErrNotConnected) || errors.Is(err, space.ErrExclusive) || errors.Is(err, space.ErrNotFound) {
		return w.Clock.Now().Add(time.Second), nil // as above
	}
	if err != nil {
		return time.Time{}, err
	}
	var ch change
	session, res := d.Begin(open)
	w.session = session
	ch.add(res, w.mem.Settings)
	var before []events.Event
	if w.mem.Blank && len(inbox) > 0 {
		if before, _, err = events.Before(ctx, w.Pool, w.row.ConversationID, inbox[0].Event.ID, background); err != nil {
			return time.Time{}, err
		}
		before = slices.DeleteFunc(before, func(e events.Event) bool { return e.Kind != events.KindMessage })
	}
	w.compact(&ch)
	if err := w.give(ctx, &ch, inbox, before); err != nil {
		return time.Time{}, err
	}

	_, errorsFile := space.KeptWith(id, "errors")
	w.offset, w.savedOffset, w.savedAt = 0, 0, w.Clock.Now()
	recorded := false
	starting, started := context.WithTimeout(ctx, callWithin)
	defer started()
	_, err = w.as.Start(starting, in, space.Command{
		ID: id, Command: d.Command(open, errorsFile), Directory: c.Directory, InitialInput: ch.write, KeepInput: true, Tools: tools,
		Record: func(ctx context.Context, tx pgx.Tx) error {
			q := dbq.New(tx)
			if err := q.LockCodingAgent(ctx, w.id); err != nil {
				return err
			}
			// The user may have stopped it since it was read. From here on
			// they find the process.
			if now, err := q.GetCodingAgent(ctx, w.id); err != nil {
				return err
			} else if unwanted(now) || now.Compaction != w.row.Compaction {
				return errMoved
			}
			if left, err := q.CodingInbox(ctx, w.row.MemberID); err != nil {
				return err
			} else if !slices.ContainsFunc(left, isFor) && !w.compacts() {
				return errMoved
			}
			recorded = true
			return w.save(ctx, tx, ch, id, nil)
		},
	})
	bad, refused := errors.AsType[*space.InvalidError](err)
	switch {
	case ctx.Err() != nil:
		return time.Time{}, ctx.Err()
	case err == nil:
		w.Bell.Ring()
	case recorded:
		// Whether it runs is found out like after a restart of the core.
		w.cutOff = errors.Is(err, context.DeadlineExceeded)
		w.Log.Warn("start a coding agent", "coding_agent", w.id, "err", err)
	case refused:
		return w.Clock.Now(), w.cannot(ctx, driver.Problem{Kind: driver.ProblemOther, Detail: bad.Reason}, known, all)
	case !errors.Is(err, errMoved) && !errors.Is(err, space.ErrNotConnected) && !errors.Is(err, space.ErrExclusive) && !errors.Is(err, space.ErrNotFound):
		return time.Time{}, fmt.Errorf("start a coding agent: %w", err)
	}
	return w.Clock.Now(), nil
}

func (w *worker) stat(ctx context.Context, in uuid.UUID, path string) (space.File, error) {
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	return w.as.Stat(ctx, in, path)
}

// beside is what the agent is called that is in the room too; empty when none is.
func (w *worker) beside(ctx context.Context) (string, error) {
	if w.row.AgentID == uuid.Nil {
		return "", nil
	}
	user, self := prompt.CodingNames(w.row.CodingAgent.Language)
	called, err := rooms.Names(ctx, w.Pool, w.row.ConversationID, w.id, user, self, "")
	return called[w.row.AgentID].Name, err
}

// authors are those who said what is for it.
func authors(inbox []dbq.CodingInboxRow) []uuid.UUID {
	var out []uuid.UUID
	for _, m := range inbox {
		if by := m.Event.AuthorID; isFor(m) && by != nil && !slices.Contains(out, *by) {
			out = append(out, *by)
		}
	}
	return out
}

// closes writes down that a compaction is over for which no process runs.
func (w *worker) closes(ctx context.Context, h driver.Compacted) error {
	err := db.InTx(ctx, w.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.LockCodingAgent(ctx, w.id); err != nil {
			return err
		}
		if err := w.compacted(ctx, q, h); err != nil {
			return err
		}
		return q.ShowCodingChange(ctx, w.id)
	})
	if err != nil {
		return fmt.Errorf("end a compaction: %w", err)
	}
	w.Bell.Ring()
	return nil
}

// cannot writes down why it cannot even begin, and tells an agent that waits.
func (w *worker) cannot(ctx context.Context, p driver.Problem, known int64, inbox []dbq.CodingInboxRow) error {
	err := db.InTx(ctx, w.Pool, func(tx pgx.Tx) error {
		// Nobody says anything meanwhile.
		if err := dbq.New(tx).LockInstallation(ctx); err != nil {
			return err
		}
		if w.compacts() {
			q := dbq.New(tx)
			if err := q.LockCodingAgent(ctx, w.id); err != nil {
				return err
			}
			if err := w.compacted(ctx, q, driver.Compacted{State: driver.Failed, Problem: &p}); err != nil {
				return err
			}
			if err := q.ShowCodingChange(ctx, w.id); err != nil {
				return err
			}
		}
		if !slices.ContainsFunc(inbox, isFor) {
			return nil // nothing was said that it could not hear
		}
		return w.unbegun(ctx, tx, p, known, authors(inbox))
	})
	if err != nil {
		return fmt.Errorf("write down the problem of a coding agent: %w", err)
	}
	w.Bell.Ring()
	return nil
}

func (w *worker) unbegun(ctx context.Context, tx pgx.Tx, p driver.Problem, known int64, by []uuid.UUID) error {
	n, err := dbq.New(tx).SetCodingProblem(ctx, dbq.SetCodingProblemParams{ID: w.id, Problem: encodeProblem(p), MemberID: w.row.MemberID, Known: known})
	if err != nil || n == 0 {
		return err
	}
	return w.told(ctx, tx, p, by)
}

// told tells the room that a turn could not begin. That goes together with what
// keeps it from being tried again, so that it is told once.
func (w *worker) told(ctx context.Context, tx pgx.Tx, p driver.Problem, by []uuid.UUID) error {
	turn := events.Turn{State: events.TurnUnbegun, Problem: p.Kind}
	turn.Detail, _ = clip(p.Detail, maxDetail)
	return rooms.EndTurn(ctx, tx, rooms.TurnEnd{
		Conversation: w.row.ConversationID, Member: w.row.MemberID, Request: "unbegun:" + uuid.NewString(), Turn: turn, For: by, Now: w.Clock.Now(),
	})
}

// away is why it cannot work in its Space for as long as that lasts, or for good.
func away(r dbq.GetCodingAgentRow) *driver.Problem {
	if r.Shut == "" {
		return nil
	}
	return &driver.Problem{Kind: r.Shut}
}

// turnDown tells an agent that its Space was taken away, or it out of the room, before
// it could begin. What the agent said does not start it any more, should the Space
// come back; what the user said does, and they see how it stands.
func (w *worker) turnDown(ctx context.Context, inbox []dbq.CodingInboxRow) error {
	var by []uuid.UUID
	var ids []int64
	for _, m := range inbox {
		if isFor(m) && m.ByAgent {
			ids = append(ids, m.Event.ID)
			if !slices.Contains(by, *m.Event.AuthorID) {
				by = append(by, *m.Event.AuthorID)
			}
		}
	}
	if len(by) == 0 {
		return errRests
	}
	err := db.InTx(ctx, w.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		if n, err := q.ShelveDeliveries(ctx, dbq.ShelveDeliveriesParams{MemberID: w.row.MemberID, EventIds: ids}); err != nil || n == 0 {
			return err
		}
		return w.told(ctx, tx, *away(w.row), by)
	})
	if err != nil {
		return fmt.Errorf("tell that a coding agent cannot work: %w", err)
	}
	w.Bell.Ring()
	return errRests
}

// give tells the session what was said that it was not told yet.
func (w *worker) give(ctx context.Context, ch *change, inbox []dbq.CodingInboxRow, before []events.Event) error {
	inputs, err := w.inputs(ctx, inbox, before)
	if err != nil {
		return err
	}
	for _, in := range inputs {
		if !slices.Contains(w.mem.Given, in.ID) {
			w.mem.Given = append(w.mem.Given, in.ID)
			ch.add(w.session.Say(in, w.mem.Settings), w.mem.Settings)
		}
	}
	return nil
}

// attend reads what the program printed, tells it what there is to tell, and
// ends it when it is time.
func (w *worker) attend(ctx context.Context) (time.Time, error) {
	in, process := *w.row.CodingAgent.SpaceID, w.loaded
	connected := w.Spaces.Connected(in)
	if w.out == nil && connected {
		w.out = read(ctx, w.as, in, process, w.offset)
	}
	var (
		ch    change
		lines []printed
		end   *ending
	)
	if connected && !w.ending {
		ch.write = slices.Clone(w.mem.Owed) // from before, or it did not work
	}
	if w.out != nil {
		lines, end = w.out.take()
	}
	w.heed(&ch, lines)
	if end != nil {
		w.detach()
		switch {
		case end.err == nil && end.process.State != space.ProcessLost:
			if end.process.State == space.ProcessStopped && !w.ending {
				// Somebody takes the Space. The turn's end is told with the
				// reason, so it waits until the database has that.
				if err := w.Spaces.Settled(ctx, in); err != nil {
					return time.Time{}, err
				}
				row, err := dbq.New(w.Pool).GetCodingAgent(ctx, w.id)
				if err != nil {
					return time.Time{}, fmt.Errorf("read a coding agent: %w", err)
				}
				w.row = row
			}
			return w.Clock.Now(), w.finish(ctx, ch, &end.process)
		case end.err == nil, errors.Is(end.err, space.ErrMissing):
			// Nobody saw it end, or it never began, or the machine has
			// forgotten it.
			if err := w.surely(ctx); err != nil {
				return time.Time{}, err
			}
			return w.Clock.Now(), w.finish(ctx, ch, &end.process)
		case errors.Is(end.err, space.ErrNotConnected), errors.Is(end.err, space.ErrExclusive), errors.Is(end.err, space.ErrNotFound):
			connected = false
		default:
			return time.Time{}, errors.Join(end.err, w.commit(ctx, ch, len(lines) > 0))
		}
	}
	if connected && !w.ending {
		if err := w.steer(ctx, &ch); err != nil {
			return time.Time{}, err
		}
	}
	if err := w.commit(ctx, ch, len(lines) > 0); err != nil {
		return time.Time{}, err
	}
	if !connected {
		w.answerBy, w.stopBy = time.Time{}, time.Time{}
		return time.Time{}, w.rouse(ctx, in)
	}
	if w.ending {
		return time.Time{}, nil
	}
	if len(ch.write) > 0 && !w.mem.Useless {
		writing, wrote := context.WithTimeout(ctx, callWithin)
		err := w.as.WriteInput(writing, in, process, ch.write, false)
		wrote()
		if ctx.Err() != nil {
			return time.Time{}, ctx.Err()
		}
		if err != nil {
			// It may have arrived. The session says so when not.
			w.Log.Warn("write to a coding agent", "coding_agent", w.id, "err", err)
		} else if len(w.mem.Owed) > 0 {
			w.mem.Owed = nil
			if err := w.write(ctx, change{}, process, nil); err != nil {
				return time.Time{}, err
			}
		}
	}
	w.follow(ctx, in)
	w.runs(ctx, in, ch.run)
	over, until := w.due(ctx, in, len(ch.write) > 0, len(ch.write) > 0 || len(lines) > 0)
	if over || w.mem.Useless || w.row.Archived {
		// That is no use of its machine, which is to stop when nobody uses it.
		if _, err := w.halt(ctx, w.as.Quietly()); err != nil {
			w.Log.Warn("end a coding agent's process", "coding_agent", w.id, "err", err)
			return w.Clock.Now().Add(pause), nil
		}
		w.ending = true
		return time.Time{}, nil // the reader hears of it
	}
	return until, nil
}

// runs has some commands run beside the program. Whether they came to anything shows in
// what the program says.
func (w *worker) runs(ctx context.Context, in uuid.UUID, commands []string) {
	for _, one := range commands {
		starting, started := context.WithTimeout(ctx, callWithin)
		_, err := w.as.Start(starting, in, space.Command{Command: one, Timeout: callWithin})
		started()
		if err != nil {
			w.Log.Warn("run a command beside a coding agent", "coding_agent", w.id, "err", err)
		}
	}
}

// task is one of a session's, with its turn and its key as the database has them.
type task struct {
	driver.Task
	turn uuid.UUID
	key  string
}

func (w *worker) tasks() []task {
	all := w.session.Tasks()
	out := make([]task, 0, min(len(all), maxTasks))
	for _, t := range all[:min(len(all), maxTasks)] {
		out = append(out, task{t, w.uid(t.Turn), stepKey(t.Key)})
	}
	return out
}

// length is how long the conversation is: as the process says, or as it was known
// before that.
func (w *worker) length() driver.Context {
	if w.session != nil {
		if now := w.session.Context(); now != nil {
			return *now
		}
	}
	return contextOf(w.row.CodingAgent)
}

func contextOf(c dbq.CodingAgent) driver.Context {
	return driver.Context{Tokens: c.ContextTokens, Window: c.ContextWindow, Limit: c.ContextLimit}
}

// ends tells the session what the user wants ended, each once.
func (w *worker) ends(ctx context.Context, q *dbq.Queries, ch *change) error {
	tasks := w.tasks()
	if len(tasks) == 0 {
		w.mem.Ending = nil
		return nil
	}
	rows, err := q.CodingTasksToEnd(ctx, w.id)
	if err != nil {
		return fmt.Errorf("read what the user wants ended: %w", err)
	}
	now, told := w.Clock.Now(), map[int64]time.Time{}
	for _, r := range rows {
		i := slices.IndexFunc(tasks, func(t task) bool { return t.turn == r.TurnID && t.key == r.Key })
		if i < 0 {
			continue // it has ended by now
		}
		at, ok := w.mem.Ending[r.StepID]
		if !ok {
			at = now
			ch.add(w.session.End(tasks[i].Key), w.mem.Settings)
		} else if now.Sub(at) >= endsWithin {
			ch.add(driver.Result{What: []driver.Happening{driver.Resisted{Turn: tasks[i].Turn, Key: tasks[i].Key}}}, w.mem.Settings)
		}
		told[r.StepID] = at
	}
	w.mem.Ending = told
	return nil
}

// heed has the session make sense of what the program printed.
func (w *worker) heed(ch *change, lines []printed) {
	for _, l := range lines {
		if l.skipped {
			// Of the turn that runs, whichever that is.
			ch.add(driver.Result{What: []driver.Happening{driver.Did{Step: driver.Step{
				Key: fmt.Sprintf("skipped:%d", l.end), Kind: driver.Notice, State: driver.Done, Text: prompt.CodingSkipped(w.row.CodingAgent.Language),
			}}}}, w.mem.Settings)
		} else {
			ch.add(w.session.Line(l.text), w.mem.Settings)
		}
		w.offset = l.end
	}
}

// steer tells the session all that the user did.
func (w *worker) steer(ctx context.Context, ch *change) error {
	q, now := dbq.New(w.Pool), w.Clock.Now()
	w.outdated = false
	stopping := w.row.CodingAgent.StoppingAt != nil
	if !stopping {
		w.stopBy = time.Time{}
	} else if w.stopBy.IsZero() || has[driver.TurnBegan](*ch) || has[driver.Taken](*ch) || has[driver.Compacting](*ch) {
		ch.add(w.session.Stop(), w.mem.Settings)
		if w.stopBy.IsZero() {
			w.stopBy = now.Add(stopsWithin)
		}
	}
	if w.mem.Compaction != uuid.Nil && w.mem.Turn == "" && w.mem.Late.IsZero() && w.late(now) {
		w.mem.Late = now
		ch.add(w.session.Stop(), w.mem.Settings)
	}
	if err := w.ends(ctx, q, ch); err != nil {
		return err
	}
	if len(w.mem.Asked) > 0 {
		ids := make([]uuid.UUID, 0, len(w.mem.Asked))
		for id := range w.mem.Asked {
			ids = append(ids, id)
		}
		settled, err := q.SettledRequests(ctx, ids)
		if err != nil {
			return fmt.Errorf("read what the user decided: %w", err)
		}
		for _, r := range settled {
			request := w.mem.Asked[r.ID]
			delete(w.mem.Asked, r.ID)
			if r.State != requestGone {
				answer := w.session.Answer(request, driver.Decision{How: driver.Verdict(r.State), Reason: r.Reason})
				w.mem.Owed = append(w.mem.Owed, answer.Write...)
				ch.add(answer, w.mem.Settings)
			}
		}
	}
	if s := settings(w.row.CodingAgent); s != w.mem.Settings {
		w.mem.Settings = s
		ch.add(w.session.Settle(s), s)
	}
	if stopping || w.row.Archived {
		return nil // what the user said waits until that is over
	}
	if w.misled() {
		return nil // the next process is told
	}
	w.compact(ch) // it comes before what was said and has not been heard
	inbox, err := q.CodingInbox(ctx, w.row.MemberID)
	if err != nil {
		return fmt.Errorf("read what was said: %w", err)
	}
	// What was read just now may say that some of these are taken.
	for _, h := range ch.what {
		if t, ok := h.Happening.(driver.Taken); ok {
			for _, taken := range w.takenWith(inbox, t.Input, w.mem.Given) {
				inbox = slices.DeleteFunc(inbox, func(m dbq.CodingInboxRow) bool { return m.Event.ID == taken.Event.ID })
			}
		}
	}
	if w.outdated = w.reconnected() && slices.ContainsFunc(inbox, isFor); w.outdated {
		return nil // as above
	}
	if inbox, err = w.brought(ctx, *w.row.CodingAgent.SpaceID, inbox); err != nil {
		return err
	}
	return w.give(ctx, ch, inbox, nil)
}

// misled says that the process was told of somebody else in the room than there
// is now, or of nobody, and rests: then another takes its place.
func (w *worker) misled() bool {
	return w.mem.With != w.row.AgentID && !w.session.Busy() && w.mem.Turn == "" && len(w.mem.Given) == 0 && len(w.mem.Asked) == 0
}

// reconnected says that the user has chosen something else about the connectors than
// the process was started with, and that no turn runs. What it does in the background
// would keep that from ever counting, and ends with it.
func (w *worker) reconnected() bool {
	had := cmp.Or(w.mem.Connectors, driver.ConnectorsConfigured)
	return had != driver.Connectors(w.row.Connectors) && w.mem.Turn == "" && len(w.mem.Given) == 0 && len(w.mem.Asked) == 0 && w.mem.Compaction == uuid.Nil
}

// late says that a compaction takes too long.
func (w *worker) late(now time.Time) bool {
	began := w.row.CompactionBegan
	return began != nil && now.Sub(*began) >= compactsWithin
}

// due says whether the process has to end now, and else when to look again.
func (w *worker) due(ctx context.Context, in uuid.UUID, wrote, active bool) (over bool, until time.Time) {
	now := w.Clock.Now()
	if w.session.Unanswered() {
		patience := answersWithin
		if !w.mem.Lively {
			patience = firstWithin
		}
		if w.answerBy.IsZero() || wrote {
			w.answerBy = now.Add(patience)
		} else if !now.Before(w.answerBy) {
			// Only once all is read that it printed.
			asking, asked := context.WithTimeout(ctx, callWithin)
			p, err := w.as.Quietly().Process(asking, in, w.loaded)
			asked()
			if over = err == nil && p.OutputBytes <= w.offset; !over {
				w.answerBy = w.Clock.Now().Add(patience)
			}
		}
	} else {
		w.answerBy = time.Time{}
	}
	stopping := w.row.CodingAgent.StoppingAt != nil
	if stopping && !w.stopBy.IsZero() && !now.Before(w.stopBy) && (w.mem.Turn != "" || len(w.mem.Given) > 0 || w.mem.Compaction != uuid.Nil) {
		over = true
	}
	var lateBy time.Time
	switch began := w.row.CompactionBegan; {
	case w.mem.Compaction == uuid.Nil:
	case !w.mem.Late.IsZero():
		lateBy = w.mem.Late.Add(stopsWithin)
		over = over || !now.Before(lateBy)
	case began != nil && w.mem.Turn == "":
		lateBy = began.Add(compactsWithin)
	}
	if active || w.idleAt.IsZero() || w.session.Busy() || w.mem.Turn != "" || len(w.mem.Given) > 0 || len(w.mem.Asked) > 0 {
		w.idleAt = now.Add(idle)
	} else if !now.Before(w.idleAt) {
		over = true
	}
	over = over || w.misled() || w.outdated
	until = w.idleAt
	if len(w.mem.Owed) > 0 {
		until = now.Add(pause)
	}
	times := []time.Time{w.answerBy, w.stopBy, lateBy}
	if w.offset > w.savedOffset {
		times = append(times, w.savedAt.Add(saveEvery))
	}
	for _, told := range w.mem.Ending {
		times = append(times, told.Add(endsWithin))
	}
	for _, t := range times {
		if !t.IsZero() && t.Before(until) {
			until = t
		}
	}
	return over, until
}

// rouse has the machine started where it was stopped with the process on it, when
// there is something to say. That process is gone then, and another goes on with the
// session.
func (w *worker) rouse(ctx context.Context, in uuid.UUID) error {
	if w.row.Archived || !w.Spaces.Asleep(in) {
		return nil
	}
	inbox, err := dbq.New(w.Pool).CodingInbox(ctx, w.row.MemberID)
	if err != nil {
		return fmt.Errorf("read what was said: %w", err)
	}
	if slices.ContainsFunc(inbox, isFor) || w.compacts() {
		w.Spaces.Need(in)
	}
	return nil
}

func (w *worker) halt(ctx context.Context, as space.Agent) (space.Process, error) {
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	c := w.row.CodingAgent
	return as.Stop(ctx, *c.SpaceID, c.ProcessID)
}

// surely makes certain that nothing of the process runs, nor ever will.
func (w *worker) surely(ctx context.Context) error {
	c := w.row.CodingAgent
	if c.SpaceID == nil {
		return nil // it ended with the Space
	}
	if w.row.Shut != "" {
		return w.Spaces.Abandon(ctx, *c.SpaceID, c.ProcessID)
	}
	// That is no use of its machine, which would cost money for it: where that is
	// stopped for want of use, nothing runs any more, and what is left of the process
	// is written down as something to end, should the machine be on its way back.
	_, err := w.halt(ctx, w.as.Quietly())
	if errors.Is(err, space.ErrNotConnected) && w.Spaces.Asleep(*c.SpaceID) {
		return w.Spaces.Abandon(ctx, *c.SpaceID, c.ProcessID)
	}
	if err != nil && !errors.Is(err, space.ErrMissing) {
		return fmt.Errorf("end a coding agent's process: %w", err)
	}
	return nil
}

// errors is the end of what the program printed as errors, as far as that can
// be read now.
func (w *worker) errors(ctx context.Context) string {
	c := w.row.CodingAgent
	if c.SpaceID == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	path, _ := space.KeptWith(c.ProcessID, "errors")
	as := w.as.Quietly() // no reason for its machine to go on
	f, err := as.Stat(ctx, *c.SpaceID, path)
	if err != nil {
		return ""
	}
	_, r, err := as.OpenFile(ctx, *c.SpaceID, path, max(0, f.Size-errorsKept), errorsKept)
	if err != nil {
		return ""
	}
	defer func() { _ = r.Close() }()
	b, _ := io.ReadAll(io.LimitReader(r, errorsKept))
	return strings.TrimSpace(space.Clean(strings.ToValidUTF8(string(b), "")))
}

// finish is what follows from the end of the process: whatever ran is over.
// end is nil when nobody can say how it ended.
func (w *worker) finish(ctx context.Context, ch change, end *space.Process) error {
	said := w.errors(ctx)
	if w.session != nil {
		ch.add(w.session.Ended(said), w.mem.Settings)
	}
	f := &finished{problem: driver.Problem{Kind: driver.ProblemOther, Detail: said}}
	// A core that was stopped may not have come to start the process, or to write
	// to it, and neither may one whose line to the machine was cut. That is no
	// fault of the program's. It is not enough that the machine does not know the
	// process: one whose disk is full never will.
	f.chance = w.mem.Core != w.self
	if end != nil {
		f.chance = f.chance || w.cutOff && end.State == ""
		f.taken = end.State == space.ProcessStopped && !w.ending
		// 127 is what a shell says of a command that is not there.
		if f.missing = end.State == space.ProcessExited && end.ExitCode == 127; f.missing {
			f.problem.Kind = driver.ProblemMissing
		}
		if end.Error != "" {
			f.problem.Detail = end.Error
		}
	}
	err := w.write(ctx, ch, "", f)
	w.detach()
	w.loaded, w.session = "", nil
	return err
}

// quiet says that it has been told to stop and nothing goes on any more.
func (w *worker) quiet() bool {
	return w.row.CodingAgent.StoppingAt != nil && !w.stopBy.IsZero() && w.mem.Turn == "" && len(w.mem.Given) == 0 && w.mem.Compaction == uuid.Nil
}

// commit writes down what happened while the process goes on, if anything did.
// Pure streaming deltas update the in-memory live hub immediately and coalesce
// read_offset commits so token streams do not hammer the database.
func (w *worker) commit(ctx context.Context, ch change, read bool) error {
	durable := w.quiet() || len(ch.what) > 0 || len(ch.write) > 0 || len(ch.run) > 0 || !slices.Equal(w.tasks(), w.listed) || w.length() != contextOf(w.row.CodingAgent)
	if !durable {
		if !read && w.offset == w.savedOffset {
			return nil
		}
		if len(ch.live) > 0 && w.offset-w.savedOffset < saveBytes && w.Clock.Now().Sub(w.savedAt) < saveEvery {
			w.applyLive(ch)
			return nil
		}
	}
	return w.write(ctx, ch, w.loaded, nil)
}

func (w *worker) applyLive(ch change) {
	if w.Live == nil {
		return
	}
	for _, l := range ch.live {
		var turn uuid.UUID
		if t := cmp.Or(l.Turn, w.mem.Turn); t != "" {
			turn = w.uid(t)
		}
		var key, parent string
		if l.Key != "" {
			key = stepKey(l.Key)
		}
		if l.Parent != "" {
			parent = stepKey(l.Parent)
		}
		w.Live.Apply(live.Update{
			Conversation: w.row.ConversationID,
			Author:       w.id,
			Turn:         turn,
			Parent:       parent,
			Key:          key,
			Kind:         live.Kind(l.Kind),
			Part:         l.Part,
			Text:         l.Text,
			Replace:      l.Replace,
			Clear:        l.Clear,
			AllParents:   l.AllParents,
		})
	}
	for _, h := range ch.what {
		if te, ok := h.Happening.(driver.TurnEnded); ok {
			w.Live.ClearTurn(w.uid(te.Turn))
		}
	}
}

func (w *worker) write(ctx context.Context, ch change, process string, f *finished) error {
	w.fill(ctx, ch)
	w.keepPictures(ctx, ch)
	err := db.InTx(ctx, w.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Whoever says something in a room holds this first and then the row.
		// So does whoever tells an agent what it waited for.
		if f != nil || has[driver.TurnEnded](ch) || has[driver.TurnBegan](ch) || has[driver.Asked](ch) {
			if err := q.LockInstallation(ctx); err != nil {
				return err
			}
		}
		if err := q.LockCodingAgent(ctx, w.id); err != nil {
			return err
		}
		return w.save(ctx, tx, ch, process, f)
	})
	if err != nil {
		return fmt.Errorf("write down what a coding agent did: %w", err)
	}
	w.savedOffset, w.savedAt = w.offset, w.Clock.Now()
	if f != nil {
		w.Live.ClearAuthor(w.id)
	} else {
		w.applyLive(ch)
	}
	if w.news {
		w.Bell.Ring()
	}
	return nil
}
