// Package wake runs the agents: one wakes when something reached it, is
// shown its context, runs the tools the model calls, and rests when there is
// nothing left to do.
//
// Everything is written down before it counts. A core that starts again
// finds what an agent was doing and goes on, and does nothing twice. There
// is one core on a database, so what is awake is kept in memory.
package wake

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/notices"
	"github.com/letterati/letterati/internal/presence"
	"github.com/letterati/letterati/internal/push"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/skills"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/voices"
)

// Model answers requests; llm.Client is one.
type Model interface {
	Generate(ctx context.Context, t llm.Target, req llm.Request) (llm.Result, error)
}

// Options configures a Runner.
type Options struct {
	Pool   *pgxpool.Pool
	Clock  clock.Clock
	Log    *slog.Logger
	Bell   *bell.Bell
	Agents *agents.Store
	Model  Model
	// Line returns the models an agent talks with, for models.Chat or models.Outside, in
	// the order in which they are asked. It is empty when none is chosen.
	Line func(ctx context.Context, agent uuid.UUID, usage string) ([]llm.Target, error)
	// Outages are which models are in trouble; nil for a memory of its own.
	Outages *models.Outages
	// Models keeps how an agent arranges those models itself; nil where none does.
	Models *models.Service
	// Searchers returns the models that an agent may have search the web, the one that
	// does it by default first, and whether they were chosen for that: otherwise it is
	// just the first of those the agent talks with that can. It is nil when nobody searches.
	Searchers func(ctx context.Context, agent uuid.UUID) (list []llm.Target, chosen bool, err error)
	// Voices say aloud what the agents want said so; nil when nobody can.
	Voices *voices.Service
	// Painters returns those that an agent may have draw, the one that does it by default
	// first, and Draw has one do it. Painters is nil when nobody draws.
	Painters func(ctx context.Context, agent uuid.UUID) ([]llm.Target, error)
	Draw     func(ctx context.Context, t llm.Target, d llm.Drawing) (*llm.Drawn, error)
	// Spaces is what the agents work with in their Spaces; nil when there are
	// none.
	Spaces *spacetools.Tools
	// Skills keeps what the agents write down for themselves in ~/skills/; nil when
	// nobody does.
	Skills *skills.Store
	// Files keeps what is sent along with messages.
	Files *files.Store
	// Sees reports whether a model takes pictures; nil when all do.
	Sees func(ctx context.Context, t llm.Target) bool
	// Coding looks after the coding agents that agents give work to; nil when
	// there are none.
	Coding *codingagent.Host
	// Address is that of the Web UI, as the user's browser finds it, for links to rooms;
	// empty when nobody has said it. Then they work only within the Web UI.
	Address string
	// IM carries what is said in main conversations to messaging platforms; nil
	// when there are none.
	IM *im.Service
	// Push has the user's browsers tell of what agents say in main conversations; nil when
	// nobody does.
	Push *push.Service
	// Presence knows whether the user is at a page; nil when nobody does, and then no agent
	// is told what waits for them.
	Presence *presence.Service
	// Notices are told of what the user has to know of; nil when nobody keeps any.
	Notices *notices.Box
	// MaxContext is how many tokens a context may take before the agent
	// sums it up, and Keep how many of the latest it then still sees in
	// full. Zero means the defaults.
	MaxContext, Keep int
	// Grace is how long an agent waits for what it has called before it may be called away
	// from that. Zero means the default.
	Grace time.Duration
}

// Every model takes llm.SmallestContext, and this leaves room in that for the answer and
// what comes before the next summary. Most take more, but each wake costs as much as the
// conversation is long.
const (
	defaultMaxContext = 100_000
	defaultKeep       = 20_000
)

// Runner wakes the agents.
type Runner struct {
	Options
	mu sync.Mutex
	// awake are the members that are awake now.
	awake map[uuid.UUID]*state
	// failed counts the wakes in a row that failed, for the members that try
	// again.
	failed map[uuid.UUID]int
	// blind are the models that refused a context with pictures and took it
	// without them.
	blind map[blindness]bool
	// calls are those that go on in the background, by their ids, and orphaned says that there
	// may be rows of others (background.go). life is how long all of this goes on.
	calls    map[string]*doing
	orphaned bool
	life     context.Context
	wg       sync.WaitGroup
}

type blindness struct {
	context uuid.UUID
	model   string
}

type state struct {
	workingSince time.Time
	// doing is the call that it waits for, if it waits for one.
	doing *doing
	// mark is the last event that ended the member's work before this wake
	// (rooms.Standing), and halt ends this one when another comes.
	mark int64
	halt context.CancelCauseFunc
}

// RoomsAt is what the address of a room's page begins with.
func (r *Runner) RoomsAt() string { return strings.TrimSuffix(r.Address, "/") + "/rooms/" }

// New returns a runner.
func New(o Options) *Runner {
	o.MaxContext, o.Keep = cmp.Or(o.MaxContext, defaultMaxContext), cmp.Or(o.Keep, defaultKeep)
	o.Grace = cmp.Or(o.Grace, defaultGrace)
	if o.Outages == nil {
		o.Outages = models.NewOutages(o.Clock)
	}
	return &Runner{Options: o, awake: map[uuid.UUID]*state{}, failed: map[uuid.UUID]int{}, blind: map[blindness]bool{}, calls: map[string]*doing{}, orphaned: true, life: context.Background()}
}

// longestSleep is how long the runner sleeps at most, in case a ring got
// lost with the database.
const longestSleep = 30 * time.Second

// Run wakes whoever is due until ctx ends, and then waits for those awake to
// stop.
func (r *Runner) Run(ctx context.Context) {
	defer r.wg.Wait()
	r.life = ctx
	settled := false
	for ctx.Err() == nil {
		ring := r.Bell.Next()
		if !settled {
			err := r.givePresets(ctx)
			if settled = err == nil; !settled && ctx.Err() == nil {
				r.Log.Error("give the agents their daily reminder", "err", err)
			}
		}
		if err := r.orphans(ctx); err != nil && ctx.Err() == nil {
			r.Log.Error("tell of the calls that ended with the last core", "err", err)
		}
		if err := r.haltAwake(ctx); err != nil && ctx.Err() == nil {
			r.Log.Error("look for agents whose work is over", "err", err)
		}
		sleep, err := r.wakeDue(ctx)
		if err != nil && ctx.Err() == nil {
			r.Log.Error("look for agents to wake", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-ring:
		case <-r.Clock.After(sleep):
		}
	}
}

// wakeDue wakes those who are due and returns when to look again.
func (r *Runner) wakeDue(ctx context.Context) (time.Duration, error) {
	// Whoever rests while the wakes are read may still be among them. The
	// letter of one that failed would then be read again, though it is the
	// user's to rewrite or to take back.
	r.mu.Lock()
	awake := maps.Clone(r.awake)
	r.mu.Unlock()
	// Before the wakes, since each of these is a reason for one.
	sleep, napErr := r.callNaps(ctx)
	next, remindErr := r.callReminders(ctx)
	sleep = min(sleep, next)
	next, awayErr := r.callAway(ctx)
	sleep = min(sleep, next)
	next, goodbyeErr := r.callGoodbyes(ctx)
	sleep = min(sleep, next)
	rows, err := dbq.New(r.Pool).ListWakes(ctx)
	now := r.Clock.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	// Each by itself, as people are: whoever is awake in the same conversation holds up
	// nobody, and what they say meanwhile is seen before the next step (look). Whoever
	// rests rings.
	for _, row := range rows {
		if awake[row.MemberID] != nil {
			continue
		}
		if wait := row.DueAt.Sub(now); wait > 0 {
			sleep = min(sleep, wait)
			continue
		}
		awake, halt := context.WithCancelCause(ctx)
		r.awake[row.MemberID] = &state{mark: math.MaxInt64, halt: halt}
		r.wg.Go(func() {
			defer halt(nil)
			r.run(ctx, awake, row)
			r.mu.Lock()
			delete(r.awake, row.MemberID)
			r.mu.Unlock()
			r.Bell.Ring()
		})
	}
	return sleep, errors.Join(napErr, remindErr, awayErr, goodbyeErr, err)
}

// How long after a wake that failed the next one comes: it doubles.
const (
	firstRetry = time.Minute
	lastRetry  = 30 * time.Minute
)

// haltAwake ends the wakes of those whom the user has stopped, who are there no more,
// or whom the user has paused or said goodbye to, and their calls in the background.
// Whatever a model still writes for them, or a program calls, would have no effect.
func (r *Runner) haltAwake(ctx context.Context) error {
	r.mu.Lock()
	members := slices.Collect(maps.Keys(r.awake))
	for _, d := range r.calls {
		members = append(members, d.at.agent.Member)
	}
	r.mu.Unlock()
	if len(members) == 0 {
		return nil
	}
	stands, err := rooms.Stand(ctx, r.Pool, members...)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for member, s := range r.awake {
		if stands[member].Dormant || stands[member].Halted > s.mark {
			s.halt(errHalted)
		}
	}
	for _, d := range r.calls {
		// One that began since these were read has no standing here.
		if s, known := stands[d.at.agent.Member]; known && d.at.over(s) {
			d.halt(errHalted)
		}
	}
	return nil
}

// began says up to where a member's work was over before this wake.
func (r *Runner) began(member uuid.UUID, mark int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.awake[member]; s != nil {
		s.mark = mark
	}
}

// run is one wake and what becomes of it. awake is its own context, within
// that of the core.
func (r *Runner) run(ctx, awake context.Context, row dbq.PendingWake) {
	log := r.Log.With("member", row.MemberID)
	err := r.safely(awake, row.MemberID)
	if ctx.Err() != nil {
		return // the core is stopping; the next one goes on
	}
	halted := err != nil && (errors.Is(err, errHalted) || errors.Is(context.Cause(awake), errHalted))
	if halted {
		err = nil
	}
	parted := false
	if !halted {
		var e error
		if parted, e = r.saidGoodbye(ctx, row.MemberID, err); e != nil {
			log.Error("part from an agent", "err", e) // it is tried again when its time is up
		} else if parted {
			err = nil
		}
	}
	r.mu.Lock()
	if r.failed[row.MemberID]++; err == nil {
		delete(r.failed, row.MemberID)
	}
	failures := r.failed[row.MemberID]
	r.mu.Unlock()
	if parted {
		return // that was the end of the wake too
	}
	if err == nil {
		err = pgx.BeginFunc(ctx, r.Pool, func(tx pgx.Tx) error {
			if halted {
				if err := dbq.New(tx).LockInstallation(ctx); err != nil {
					return err
				}
				stands, err := rooms.Stand(ctx, tx, row.MemberID)
				if err != nil {
					return err
				}
				if s := stands[row.MemberID]; s.Dormant || s.Paused {
					// It goes on when it is back, as after a stop of the core. For one
					// that is saying goodbye the end of that is the end of this.
					return nil
				}
			}
			if err := dbq.New(tx).MarkHandled(ctx, row.MemberID); err != nil {
				return err
			}
			return rooms.Rest(ctx, tx, row.MemberID, r.Clock.Now())
		})
	} else {
		wait := lastRetry
		if failures <= 5 {
			wait = firstRetry << (failures - 1)
		}
		// The user finds it in the log by this.
		id := rand.Text()[:8]
		log.Warn("a wake failed", "error_id", id, "err", err)
		var again bool
		if again, err = r.fail(ctx, row, err, id, wait); !again {
			r.mu.Lock()
			delete(r.failed, row.MemberID)
			r.mu.Unlock()
		}
	}
	if err != nil {
		log.Error("write down how a wake ended", "err", err)
		// The database is away, and this wake is still due in it.
		_ = clock.Sleep(ctx, r.Clock, firstRetry)
	}
}

func (r *Runner) safely(ctx context.Context, member uuid.UUID) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = notices.Recovered(p)
		}
	}()
	return r.wake(ctx, member)
}

// fail writes down why an agent cannot go on. It tries again later, but for
// a first letter: the user has that back, and sends it again. id is what the
// log has the cause by. It reports whether it will.
func (r *Runner) fail(ctx context.Context, row dbq.PendingWake, cause error, id string, wait time.Duration) (bool, error) {
	why := agents.Problem{Kind: llm.KindUnknown}
	n := notices.Notice{Kind: notices.Defect, Details: notices.Of(cause)}
	if e, ok := errors.AsType[*llm.Error](cause); ok {
		why, n.Kind = problem(e), notices.Unanswered
	} else if t, ok := errors.AsType[*toolError](cause); ok {
		n.Details.What, n.Details.Tool = notices.Tool, t.tool
	} else {
		n.Details.What = notices.Wake
	}
	n.Details.ErrorID = id
	again, err := r.Agents.Fail(ctx, row.MemberID, why, wait, func(tx pgx.Tx, a agents.Agent) (told bool, err error) {
		if r.IM == nil || a.Room {
			return false, nil
		}
		n.Sent, err = r.IM.Trouble(ctx, tx, a.ID, a.Member, string(why.Kind))
		return n.Sent.ID != 0, err
	})
	if err == nil {
		r.notify(ctx, row.MemberID, n)
	}
	return again, err
}

// notify writes down for the user that a wake failed, once that is so.
func (r *Runner) notify(ctx context.Context, member uuid.UUID, n notices.Notice) {
	about, err := dbq.New(r.Pool).FailedFor(ctx, member)
	if err != nil {
		r.Log.Error("whose wake failed", "member", member, "err", err)
		return
	}
	if about.OnlyNap {
		return // nobody waits for that
	}
	n.Agent = about.AgentID
	r.Notices.Post(ctx, n)
}

// Work is what an agent does in a conversation just now, as the pages say it.
type Work struct {
	// Since is when it began, and zero when the agent does nothing.
	Since time.Time
	// Space is the one it is at work in, by name; empty when it is in none.
	Space string
	Doing Doing
}

// Doing is what an agent is at beside that.
type Doing int

const (
	// Writing is that it thinks, or is about to say something.
	Writing Doing = iota
	Searching
	Drawing
	// Running is that a program of its own runs.
	Running
	// Busy is any other call that goes on while the agent writes nothing.
	Busy
)

// Work returns what an agent does in a conversation just now. Once it rests, that is what it
// has in the background there, which the user can still stop: of several, what began first. A
// command that goes on in a Space is none of it, since a server may run for days, and the
// user's stopping the agent does not end it either.
func (r *Runner) Work(member uuid.UUID) Work {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.awake[member]; s != nil && !s.workingSince.IsZero() {
		now := Work{Since: s.workingSince}
		if s.doing != nil {
			now.Space, now.Doing = s.doing.space, s.doing.does
		}
		return now
	}
	var first *doing
	for _, d := range r.calls {
		if d.at.agent.Member == member && (first == nil || d.began.Before(first.began)) {
			first = d
		}
	}
	if first == nil {
		return Work{}
	}
	now := Work{Since: first.began, Space: first.space, Doing: first.does}
	if now.Doing == Writing {
		now.Doing = Busy
	}
	return now
}

// waitsFor says which call the agent waits for now; nil is none.
func (r *Runner) waitsFor(member uuid.UUID, d *doing) {
	r.changes(func() {
		if s := r.awake[member]; s != nil {
			s.doing = d
		}
	}, member)
}

// goesTo says that the call that is at work begins to work in a Space, or, without a name, that
// it is done there. turnsTo says what it does beside that, and turnsBack that this is over.
func (w *wake) goesTo(space string) { w.shows(func(d *doing) { d.space = space }) }

func (w *wake) turnsTo(what Doing) { w.shows(func(d *doing) { d.does = what }) }

func (w *wake) turnsBack() { w.shows(func(d *doing) { d.does = d.usual() }) }

func (w *wake) shows(change func(*doing)) {
	if d := w.doing; d != nil {
		w.r.changes(func() { change(d) }, w.agent.Member)
	}
}

// changes makes a change under the runner's mu, and has the pages look again if it changed
// what a member does.
func (r *Runner) changes(change func(), member uuid.UUID) {
	before := r.Work(member)
	r.mu.Lock()
	change()
	r.mu.Unlock()
	if r.Work(member) != before {
		r.Bell.Ring()
	}
}

// working says that the agent has something to do.
func (r *Runner) working(member uuid.UUID) {
	r.mu.Lock()
	s := r.awake[member]
	fresh := s != nil && s.workingSince.IsZero()
	if fresh {
		s.workingSince = r.Clock.Now()
	}
	r.mu.Unlock()
	if fresh {
		r.Bell.Ring()
	}
}
