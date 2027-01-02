package space

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	kibotos "github.com/felinics/kibotos-sdk/sdks/go"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/notices"
	"github.com/letterati/letterati/internal/rooms"
)

// A machine of Kibotos Cloud costs money while it runs. So it runs only while there
// is a reason to (needed), and is stopped otherwise. That is decided in one place
// and in one moment: before it, whoever uses the machine keeps it, and after it they
// find it stopped, which has it started again (use). Its files stay; what runs there
// ends.
//
// It also stops by itself within the hour unless the core goes on putting that off,
// so that none runs on for long without a core.
//
// As with a container, the row in the database says what is to be there, and each
// round sees to it from the beginning. A machine is made only once however often
// that is broken off: what it is asked for with is written down before, it carries
// labels that say whose it is, and these are looked for first. One that was there
// and is not found is not made again: with the key of another organisation it would
// look the same, and its files would seem lost.

const (
	kindKibotos = "kibotos"

	// unusedFor is how long after its last use a machine goes on.
	unusedFor = 30 * time.Minute
	// startWithin is how long whoever uses a machine waits for it to start. It
	// usually takes seconds, but there is no promise.
	startWithin = 90 * time.Second
	// longestRun is how long a machine goes on without a core, and shortestRun the
	// least that is asked for where an organisation allows no more.
	longestRun  = time.Hour
	shortestRun = 5 * time.Minute
	// useNoted is how exactly the database knows when a machine was last used.
	useNoted = time.Minute
	// madeWithin is how long after it was asked for a machine may still come up in
	// the lists.
	madeWithin = 2 * time.Minute
	// runWithin is how long a script may take that is given no input.
	runWithin = time.Minute

	template = "kibotos-coding"

	// The labels of every machine made here.
	labelBy     = "managed-by"
	labelSpace  = "letterati.space"
	labelMaking = "letterati.making"
	madeBy      = "letterati"
)

var (
	// ErrSize means that there is no machine of that size.
	ErrSize = errors.New("there is no machine of this size")
	// ErrNotGone means that the machine is there, or that nobody knows.
	ErrNotGone = errors.New("the machine is not known to be gone")
)

// Size is how big a machine is. What is 0 is as usual.
type Size struct{ CPUs, MemoryMiB, DiskMiB int }

// UsualSize is that of a machine nobody chose one for.
var UsualSize = Size{CPUs: 2, MemoryMiB: 4096, DiskMiB: 20480}

func (s Size) check() (Size, error) {
	if s.CPUs == 0 {
		s.CPUs = UsualSize.CPUs
	}
	if s.MemoryMiB == 0 {
		s.MemoryMiB = UsualSize.MemoryMiB
	}
	if s.DiskMiB == 0 {
		s.DiskMiB = UsualSize.DiskMiB
	}
	// What there really is only Kibotos knows, and says.
	if s.CPUs < 1 || s.CPUs > 256 || s.MemoryMiB < 512 || s.MemoryMiB > 1<<20 || s.DiskMiB < 5120 || s.DiskMiB > 16<<20 {
		return s, ErrSize
	}
	return s, nil
}

// workspace is what is stored of one, in spaces.config.
type workspace struct {
	// ID is Kibotos' id of it; empty until it is known. Zone is the one that was
	// chosen, if any was, and then the one it is in.
	ID   string `json:"id,omitempty"`
	Zone string `json:"zone,omitempty"`
	Size Size   `json:"size"`
	// Always says that it runs also when nobody uses it. The database reads it too
	// (IsSpaceNeeded).
	Always bool `json:"always,omitempty"`
	// Making tells it from another one that was made for the same Space. Request is
	// the key it was asked for with, empty while nothing was asked for, and Account
	// the account it is in.
	Making  uuid.UUID `json:"making"`
	Request string    `json:"request,omitempty"`
	Account uuid.UUID `json:"account,omitzero"`
	// Ready says that it was there once, and Anew that it takes the place of one
	// that is gone, of which the agents are still to be told.
	Ready bool `json:"ready,omitempty"`
	Anew  bool `json:"anew,omitempty"`
	// Letter is the agent whose first letter it came with.
	Letter uuid.UUID `json:"letter,omitzero"`
}

// Workspace is what the user sees of one.
type Workspace struct {
	// ID is what Kibotos calls it; empty until it is there.
	ID   string
	Zone string
	Size
	// Always says that it runs also when nobody uses it.
	Always bool
	// PreparingSince is when the core began to prepare it, while it does.
	PreparingSince time.Time
}

// CreateWorkspace adds a Space that is a machine of Kibotos Cloud and returns its
// id. It is prepared from then on; no agent has it yet. Without a zone it is made in
// the organisation's usual one.
func (m *Manager) CreateWorkspace(ctx context.Context, name, zone string, size Size) (uuid.UUID, error) {
	name, err := checkName(name)
	if err != nil {
		return uuid.Nil, err
	}
	if size, err = size.check(); err != nil {
		return uuid.Nil, err
	}
	id := uuid.New()
	err = db.InTx(ctx, m.o.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Nobody removes the account meanwhile.
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		if _, err := q.GetKibotosAccount(ctx); errors.Is(err, pgx.ErrNoRows) {
			return ErrNoAccount
		} else if err != nil {
			return err
		}
		n, err := insertWorkspace(ctx, q, id, name, workspace{Zone: strings.TrimSpace(Clean(zone)), Size: size}, m.o.Clock.Now())
		if err == nil && n == 0 {
			err = ErrNameTaken
		}
		return err
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("add a machine of Kibotos Cloud: %w", err)
	}
	m.o.Log.Info("kibotos cloud machine added", "space", id)
	m.kick(id)
	return id, nil
}

func insertWorkspace(ctx context.Context, q *dbq.Queries, id uuid.UUID, name string, w workspace, now time.Time) (int64, error) {
	w.Making = uuid.New()
	raw, err := json.Marshal(config{Kibotos: &w})
	if err != nil {
		return 0, err
	}
	return q.InsertKibotosSpace(ctx, dbq.InsertKibotosSpaceParams{ID: id, Name: name, Config: raw, Now: now})
}

// changeWorkspace changes what is stored of a machine, and returns it.
func (m *Manager) changeWorkspace(ctx context.Context, id uuid.UUID, change func(*workspace) error) (workspace, error) {
	var out workspace
	err := m.modify(ctx, id, func(_ *dbq.Space, c *config) error {
		if c.Kibotos == nil {
			return ErrKind
		}
		err := change(c.Kibotos)
		out = *c.Kibotos
		return err
	}, nil)
	return out, err
}

// SetAlways has a machine run also when nobody uses it, or not any more.
func (m *Manager) SetAlways(ctx context.Context, id uuid.UUID, always bool) error {
	_, err := m.changeWorkspace(ctx, id, func(w *workspace) error {
		w.Always = always
		return nil
	})
	if err != nil {
		return err
	}
	m.o.Log.Info("kibotos cloud machine switched", "space", id, "always", always)
	m.Notify()
	m.look(id)
	return nil
}

// Start starts a machine that was stopped since nobody used it. It goes on as if it
// had been used now.
func (m *Manager) Start(ctx context.Context, id uuid.UUID) error {
	_, c, err := m.load(ctx, id)
	if err != nil {
		return err
	}
	if c.Kibotos == nil {
		return ErrKind
	}
	if err := dbq.New(m.o.Pool).UseSpace(ctx, dbq.UseSpaceParams{ID: id, At: m.o.Clock.Now()}); err != nil {
		return fmt.Errorf("start the machine of Space %s: %w", id, err)
	}
	m.Need(id)
	return nil
}

// Replace has a new machine made for a Space whose machine is gone. All that was
// there is lost, and the agents that have it are told.
func (m *Manager) Replace(ctx context.Context, id uuid.UUID) error {
	_, err := m.changeWorkspace(ctx, id, func(w *workspace) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		if mc := m.machines[id]; mc == nil || mc.live.problem == nil || mc.live.problem.Kind != ProblemGone {
			return ErrNotGone
		}
		w.ID, w.Request, w.Account, w.Making = "", "", uuid.Nil, uuid.New()
		w.Ready, w.Anew = false, w.Anew || w.Ready
		return nil
	})
	if err != nil {
		return err
	}
	m.o.Log.Info("kibotos cloud machine is to be made anew", "space", id)
	m.kick(id)
	return nil
}

// lookAtWorkspaces has all that is in Kibotos Cloud looked at anew.
func (m *Manager) lookAtWorkspaces(ctx context.Context) error {
	rows, err := dbq.New(m.o.Pool).ListSpaces(ctx)
	if err != nil {
		return fmt.Errorf("list the Spaces: %w", err)
	}
	for _, row := range rows {
		if row.Kind == kindKibotos {
			m.kick(row.ID)
		}
	}
	m.Look()
	return nil
}

// look has the loop of a Space see what has changed, without breaking off what goes
// on there.
func (m *Manager) look(id uuid.UUID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if mc := m.machines[id]; mc == nil {
		return
	} else if mc.live.conn != nil {
		mc.live.conn.check()
	} else {
		mc.stir()
	}
}

func (mc *machine) stir() {
	select {
	case mc.wake <- struct{}{}:
	default:
	}
}

// use says that somebody does something in a Space until used is called. A machine
// that is stopped for want of that starts.
func (m *Manager) use(id uuid.UUID) (used func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mc := m.machines[id]
	if mc == nil {
		return func() {}
	}
	mc.using++
	mc.usedAt = m.o.Clock.Now()
	if mc.live.asleep {
		mc.live = live{state: StateStarting}
		m.notifyLocked()
	}
	if mc.live.conn == nil {
		mc.stir()
	}
	return sync.OnceFunc(func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		mc.using--
		mc.usedAt = m.o.Clock.Now()
	})
}

// Need has the machine of a Space run for whoever is about to do something there,
// and does not wait for it.
func (m *Manager) Need(id uuid.UUID) { m.use(id)() }

// Asleep says whether a Space is only stopped for want of use, or is starting.
func (m *Manager) Asleep(id uuid.UUID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	mc := m.machines[id]
	return mc != nil && (mc.live.state == StateStopped || mc.live.state == StateStarting)
}

// needed decides whether a machine goes on, or is started where it is still. When it
// is not, nobody gets in to it any more from this moment on.
func (m *Manager) needed(ctx context.Context, id uuid.UUID, mc *machine, still bool) (bool, error) {
	since := m.o.Clock.Now().Add(-unusedFor)
	// Whatever gives a reason here has come of a use, so that one that is missed
	// just now is seen below.
	need, err := dbq.New(m.o.Pool).IsSpaceNeeded(ctx, dbq.IsSpaceNeededParams{ID: id, Since: since, Still: still})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("whether Space %s is in use: %w", id, err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if need || mc.using > 0 || mc.usedAt.After(since) {
		return true, nil
	}
	if ctx.Err() == nil {
		was := mc.live.asleep
		mc.live, mc.failing = live{state: StateStopped, asleep: true}, nil
		if !was {
			m.notifyLocked()
		}
	}
	return false, nil
}

// noteUse writes down when a machine was last used, for the core that comes after
// this one.
func (m *Manager) noteUse(ctx context.Context, id uuid.UUID, mc *machine) error {
	m.mu.Lock()
	if mc.using > 0 {
		mc.usedAt = m.o.Clock.Now()
	}
	at, noted := mc.usedAt, mc.notedAt
	m.mu.Unlock()
	if at.Sub(noted) < useNoted {
		return nil
	}
	if err := dbq.New(m.o.Pool).UseSpace(ctx, dbq.UseSpaceParams{ID: id, At: at}); err != nil {
		return fmt.Errorf("write down that Space %s was used: %w", id, err)
	}
	m.mu.Lock()
	mc.notedAt = at
	m.mu.Unlock()
	return nil
}

// Reach waits for a Space that is started when it is used, for a while, and returns
// how it stands then. Anything but StateConnected means that nothing can be done
// there now. Of every other Space it says only how it stands.
func (a Agent) Reach(ctx context.Context, space uuid.UUID) (State, error) {
	if err := a.check(ctx, space, ""); err != nil {
		return "", err
	}
	if row, _, err := a.m.load(ctx, space); err != nil {
		return "", err
	} else if row.Kind != kindKibotos {
		return a.m.now(row).state, nil
	}
	used := a.m.use(space)
	defer func() { used() }()
	late := a.m.o.Clock.After(startWithin)
	for {
		a.m.mu.Lock()
		mc, changed := a.m.machines[space], a.m.changed
		state, starts := StateConnecting, true
		if mc != nil {
			state = mc.live.state
			starts = mc.starts()
		}
		a.m.mu.Unlock()
		if !starts {
			return state, nil
		}
		if state == StateStopped {
			// The Manager had not seen it yet, right after the core started.
			used()
			used = a.m.use(space)
			continue
		}
		select {
		case <-ctx.Done():
			return state, ctx.Err()
		case <-late:
			return state, nil
		case <-changed:
		}
	}
}

// Started is a Space as Spaces gave it, once Reach is done with it.
func (a Agent) Started(ctx context.Context, s Granted) (Granted, error) {
	if s.State == StateConnected && !s.Stops {
		return s, nil
	}
	state, err := a.Reach(ctx, s.ID)
	if err == nil && (s.State != StatePreparing || state == StateConnected) {
		s.State = state
	}
	return s, err
}

// Ready is Reach, and fails unless something can be done there now. It is for whoever
// gives the machine only so long to answer, and comes before that.
func (a Agent) Ready(ctx context.Context, space uuid.UUID) error {
	state, err := a.Reach(ctx, space)
	switch {
	case err != nil:
		return err
	case state == StateStarting, state == StateStopped:
		return ErrStarting
	case state != StateConnected:
		return ErrNotConnected
	}
	return nil
}

// Wake has the machine of a Space start that is stopped for want of use, and says whether
// it has yet to. It does not wait for that.
func (a Agent) Wake(ctx context.Context, space uuid.UUID) (starting bool, err error) {
	if err := a.check(ctx, space, ""); err != nil || !a.m.Asleep(space) {
		return false, err
	}
	a.m.Need(space)
	return true, nil
}

// roundWorkspace is a round for a machine of Kibotos Cloud. off says that it is not
// to run at all.
func (m *Manager) roundWorkspace(ctx context.Context, id uuid.UUID, mc *machine, c workspace, off bool, stand func(live) error) error {
	for wait := firstRetry; off; wait = min(wait*2, lastRetry) {
		// It goes on trying: a machine that is off must not cost anything for want
		// of an answer.
		_, err := m.bring(ctx, id, mc, c, true)
		if err == nil || ctx.Err() != nil || errors.Is(err, ErrNotFound) {
			<-ctx.Done()
			return nil
		}
		if why, ok := errors.AsType[*Problem](err); ok && why.lasts() {
			wait = lastRetry
		}
		m.o.Log.Warn("stop the machine of a space", "space", id, "err", err)
		if wait == lastRetry && (c.ID != "" || c.Request != "") { // else there never was one
			m.mayCost(ctx, id, notices.Stopping, c.ID, err)
		}
		_ = clock.Sleep(ctx, m.o.Clock, wait)
	}
	a, err := m.bring(ctx, id, mc, c, false)
	if errors.Is(err, ErrNotFound) {
		return stand(live{state: StateDisabled})
	}
	if err != nil {
		return err
	}
	return m.stay(ctx, id, mc, a, stand)
}

// bring has the machine of a Space be as it should: off, stopped until somebody
// uses it, or running. It returns the way in once it runs, and nothing when it is
// off.
func (m *Manager) bring(ctx context.Context, id uuid.UUID, mc *machine, c workspace, off bool) (access, error) {
	m.mu.Lock()
	if ctx.Err() == nil && mc.live.state == StateFailed {
		mc.live = live{state: StateConnecting}
		m.notifyLocked()
	}
	m.mu.Unlock()
	way, err := m.cloud(ctx)
	if err != nil {
		return nil, cloudProblem(err)
	}
	begins := live{state: StateStarting}
	if !c.Ready {
		begins = live{state: StatePreparing, preparing: m.o.Clock.Now()}
	}
	w, c, err := m.workspaceOf(ctx, id, way, c, off, func() { m.setIn(ctx, mc, begins) })
	if err != nil || w == nil {
		return nil, err
	}
	// asked is what follows from an answer. That a machine is not in the state for
	// something is often said of what was done already, when the answer to that got
	// lost: then it goes on from what it is now.
	asked := func(err error) error {
		if !kibotos.IsInvalidState(err) {
			return machineProblem(err)
		}
		was := w.Status
		if e := w.Refresh(ctx); e != nil || w.Status == was {
			return problem(ProblemCloud, err)
		}
		return nil
	}
	for started := false; ; {
		runs := w.Status == kibotos.WorkspaceStatusAvailable
		still := w.Status == kibotos.WorkspaceStatusStopped || w.Status == kibotos.WorkspaceStatusFailed
		if still {
			mc.overdue = ""
			if err := m.allEnded(ctx, id); err != nil {
				return nil, err
			}
			if off {
				return nil, nil
			}
		}
		if started && w.Status == kibotos.WorkspaceStatusFailed {
			return nil, failure(w)
		}
		need := false
		if !off && (runs || still) {
			// One that never was there is wanted as soon as it can be had.
			if need = !c.Ready; !need {
				if need, err = m.needed(ctx, id, mc, still); err != nil {
					return nil, err
				}
			}
			if mc.overdue = ""; runs && !need {
				mc.overdue = w.ID
			}
		}
		switch {
		case w.Status == kibotos.WorkspaceStatusDeleting:
			return nil, gone("it is being deleted")
		case still && need:
			m.setIn(ctx, mc, begins)
			// Until when it runs is the organisation's usual time, which is an hour
			// at the most.
			if err := asked(w.Start(ctx, kibotos.WithoutWait())); err != nil {
				return nil, err
			}
			started = true
		case still:
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-mc.wake:
			}
			if err := w.Refresh(ctx); err != nil {
				return nil, machineProblem(err)
			}
		case runs && need:
			if err := m.arrive(ctx, id, c, w); err != nil {
				return nil, err
			}
			return m.enter(ctx, id, mc, w)
		case runs:
			if err := asked(w.Stop(ctx, kibotos.WithoutWait())); err != nil {
				return nil, err
			}
		default:
			if !c.Ready && !off {
				m.setIn(ctx, mc, begins)
			}
			err := w.Wait(ctx, kibotos.WorkspaceStatusAvailable, kibotos.WorkspaceStatusStopped, kibotos.WorkspaceStatusFailed)
			if err != nil {
				return nil, machineProblem(err)
			}
		}
	}
}

func gone(why string) error { return problem(ProblemGone, errors.New(why)) }

// machineProblem is cloudProblem of what was asked of a machine that was there a
// moment ago.
func machineProblem(err error) error {
	if kibotos.HasCode(err, "workspace_not_found") {
		return gone(err.Error())
	}
	return cloudProblem(err)
}

// failure is why a machine did not start.
func failure(w *kibotos.Workspace) error {
	if w.Failure == nil {
		return problem(ProblemFailed, errors.New("no reason was given"))
	}
	kind := ProblemFailed
	if w.Failure.Code == "capacity_unavailable" || w.Failure.Code == "resource_exhausted" {
		kind = ProblemCapacity
	}
	return problem(kind, fmt.Errorf("%s: %s", w.Failure.Code, w.Failure.Message))
}

// allEnded is what follows from a machine that has stopped: all that was still to be
// ended there has. So none is started for that.
func (m *Manager) allEnded(ctx context.Context, id uuid.UUID) error {
	q := dbq.New(m.o.Pool)
	if err := errors.Join(q.ForgetEndedProcesses(ctx, id), q.MarkAllStopped(ctx, id)); err != nil {
		return fmt.Errorf("forget the commands of Space %s: %w", id, err)
	}
	return m.terminalsStopped(ctx, id)
}

func labels(space, making uuid.UUID) map[string]string {
	return map[string]string{labelBy: madeBy, labelSpace: space.String(), labelMaking: making.String()}
}

// isOf says whether a machine is one that was made here for a Space.
func isOf(w *kibotos.Workspace, space uuid.UUID) bool {
	return w.Labels[labelBy] == madeBy && w.Labels[labelSpace] == space.String()
}

// workspaceOf finds the machine of a Space. When none was made yet, it makes one,
// unless it is off: then there may be none.
func (m *Manager) workspaceOf(ctx context.Context, id uuid.UUID, way *cloud, c workspace, off bool, begins func()) (*kibotos.Workspace, workspace, error) {
	if c.ID != "" {
		w, err := way.Workspaces.Get(ctx, c.ID)
		switch {
		case kibotos.IsNotFound(err) && off:
			return nil, c, nil // it costs nothing
		case kibotos.IsNotFound(err):
			return nil, c, gone(err.Error())
		case err != nil:
			return nil, c, cloudProblem(err)
		case !isOf(w, id):
			return nil, c, gone("there is a machine of this id, but its labels do not say that it is this Space's")
		}
		return w, c, nil
	}
	if off && c.Request == "" {
		return nil, c, nil
	}
	if !off {
		begins()
	}
	// A core before this one, or another beside it, may have been a step further.
	found, err := m.find(ctx, way, labels(id, c.Making))
	if err != nil {
		return nil, c, err
	}
	var w *kibotos.Workspace
	switch {
	case len(found) > 0:
		w = found[0]
	case off:
		return nil, c, nil
	case c.Request != "" && c.Account != way.account:
		return nil, c, gone("it was asked for with the key of another account")
	default:
		if c, err = m.changeWorkspace(ctx, id, func(w *workspace) error {
			if w.Request == "" {
				w.Request, w.Account = uuid.NewString(), way.account
			}
			return nil
		}); err != nil {
			return nil, c, err
		}
		// The same words every time: they go with the key.
		w, err = way.Workspaces.Create(ctx, kibotos.CreateWorkspaceRequest{
			Name: madeBy + "-" + id.String()[:8], Labels: labels(id, c.Making), Template: kibotos.TemplateRef{ID: template}, Zone: c.Zone,
			Resources: kibotos.Resources{Vcpus: c.Size.CPUs, MemoryMib: c.Size.MemoryMiB, DiskMib: c.Size.DiskMiB},
		}, kibotos.WithIdempotencyKey(c.Request), kibotos.WithoutWait())
		if refused(err) {
			asked := c.Request
			if c, err := m.changeWorkspace(ctx, id, func(w *workspace) error {
				if w.ID == "" && w.Request == asked {
					w.Request, w.Account = "", uuid.Nil
				}
				return nil
			}); err != nil {
				return nil, c, err
			}
		}
		if err != nil {
			return nil, c, cloudProblem(err)
		}
	}
	c, err = m.changeWorkspace(ctx, id, func(c *workspace) error {
		c.ID, c.Zone, c.Account = w.ID, w.Zone, way.account
		return nil
	})
	if err != nil {
		return nil, c, err
	}
	m.o.Log.Info("kibotos cloud machine made", "space", id, "workspace", w.ID)
	return w, c, nil
}

// refused says that a machine was not made, for certain. The next try is a request
// of its own then: Kibotos may answer the same one as before.
func refused(err error) bool {
	e, ok := errors.AsType[*kibotos.APIError](err)
	return ok && (e.Status >= 400 && e.Status < 500 && e.Status != 408 || kibotos.HasCode(err, "capacity_unavailable", "zone_unavailable"))
}

// find returns the machines that have certain labels and are not being deleted.
func (m *Manager) find(ctx context.Context, way *cloud, with map[string]string) ([]*kibotos.Workspace, error) {
	var out []*kibotos.Workspace
	for page, err := range way.Workspaces.Pages(ctx, kibotos.ListWorkspacesRequest{Labels: with}) {
		if err != nil {
			return nil, cloudProblem(err)
		}
		if len(page.UnavailableZones) > 0 {
			return nil, problem(ProblemCloud, fmt.Errorf("these zones do not answer: %s", strings.Join(page.UnavailableZones, ", ")))
		}
	each:
		for _, w := range page.Data {
			for k, v := range with {
				if w.Labels[k] != v {
					continue each
				}
			}
			if w.Status != kibotos.WorkspaceStatusDeleting {
				out = append(out, w)
			}
		}
	}
	return out, nil
}

// arrive writes down that a machine is there for the first time. When it takes the
// place of another, whoever has the Space is told in the same transaction, and so
// once.
func (m *Manager) arrive(ctx context.Context, id uuid.UUID, c workspace, w *kibotos.Workspace) error {
	if c.Ready {
		return nil
	}
	now := m.o.Clock.Now()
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
		tell := c.Kibotos.Anew
		c.Kibotos.Ready, c.Kibotos.Anew = true, false
		raw, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if err := q.UpdateSpace(ctx, dbq.UpdateSpaceParams{ID: id, Name: row.Name, Enabled: row.Enabled, Config: raw}); err != nil {
			return err
		}
		if err := q.UseSpace(ctx, dbq.UseSpaceParams{ID: id, At: now}); err != nil || !tell {
			return err
		}
		grants, err := q.ListGrantsOf(ctx, id)
		if err != nil {
			return err
		}
		for _, g := range grants {
			if err := rooms.Rebuilt(ctx, tx, g.AgentID, w.ID, row.Name, true, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("write down the machine of Space %s: %w", id, err)
	}
	return err
}

// enter opens a way into a machine that runs.
func (m *Manager) enter(ctx context.Context, id uuid.UUID, mc *machine, w *kibotos.Workspace) (access, error) {
	m.mu.Lock()
	if ctx.Err() == nil && mc.live.state != StatePreparing && mc.live.state != StateStarting && mc.live.state != StateConnecting {
		mc.live = live{state: StateConnecting}
		m.notifyLocked()
	}
	m.mu.Unlock()
	session, err := w.OpenSession(ctx)
	if err != nil {
		return nil, machineProblem(err)
	}
	a := &workspaceAccess{m: m, id: id, mc: mc, w: w, session: session, longest: longestRun, gone: make(chan struct{})}
	a.putOff(ctx) // it may have been about to stop
	return a, nil
}

// workspaceAccess is the way into a machine of Kibotos Cloud, for one run of it:
// scripts and the streams to the daemon are commands there. Nothing listens.
type workspaceAccess struct {
	m       *Manager
	id      uuid.UUID
	mc      *machine
	w       *kibotos.Workspace
	session *kibotos.Session
	// longest is how long the organisation lets it run, as far as that is known,
	// and putOffAt when its end is to be put off again.
	longest  time.Duration
	putOffAt time.Time
	gone     chan struct{}
	once     sync.Once
}

// goesOn sees to it that the machine goes on while there is a reason to, and says
// whether there is.
func (a *workspaceAccess) goesOn(ctx context.Context) bool {
	if !a.m.o.Clock.Now().Before(a.putOffAt) {
		a.putOff(ctx)
	}
	err := a.m.noteUse(ctx, a.id, a.mc)
	need := true
	if err == nil {
		need, err = a.m.needed(ctx, a.id, a.mc, false)
	}
	if err != nil {
		if ctx.Err() == nil {
			a.m.o.Log.Error("look after the machine of a space", "space", a.id, "err", err)
		}
		return true
	}
	return need
}

// putOff puts off when the machine stops by itself.
func (a *workspaceAccess) putOff(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, askWithin)
	defer cancel()
	// From before it is asked: however long the answer takes, that time counts.
	now := a.m.o.Clock.Now()
	var err error
	for {
		err = a.w.SetTimeout(ctx, kibotos.Timeout{Seconds: int(a.longest / time.Second), Action: kibotos.TimeoutActionStop})
		// An organisation may allow less, and does not say how much.
		if !kibotos.HasCode(err, "invalid_request") || a.longest/2 < shortestRun {
			break
		}
		a.longest /= 2
	}
	if err == nil {
		a.putOffAt = now.Add(a.longest / 3)
		return
	}
	a.putOffAt = now.Add(lastRetry)
	if ctx.Err() == nil {
		a.m.o.Log.Warn("put off when the machine of a space stops", "space", a.id, "err", err)
	}
}

// claim has nothing to do: the machine was made for this Space, and nobody else is
// ever led to it.
func (a *workspaceAccess) claim(context.Context) error   { return nil }
func (a *workspaceAccess) release(context.Context) error { return nil }

func (a *workspaceAccess) start(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	_, err := install(ctx, a.run, a.m.o.Daemon)
	return err
}

func (a *workspaceAccess) run(ctx context.Context, script string, input []byte) (string, error) {
	var out, bad tail
	if input == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, runWithin)
		defer cancel()
	} else {
		// It goes there in small pieces, each of which waits for the one before.
		var small bytes.Buffer
		z := gzip.NewWriter(&small)
		if _, err := z.Write(input); err != nil {
			return "", err
		}
		if err := z.Close(); err != nil {
			return "", err
		}
		input, script = small.Bytes(), "gzip -dc | { "+script+"; }"
	}
	c := a.session.Command("/bin/sh", "-c", script)
	c.Stdout, c.Stderr = &out, &bad
	if input != nil {
		c.Stdin = bytes.NewReader(input)
	}
	err := c.Run(ctx)
	if exit, ok := errors.AsType[*kibotos.ExitError](err); ok {
		return "", fmt.Errorf("%w: %s", exit, strings.TrimSpace(bad.String()))
	}
	if err != nil {
		return "", machineProblem(err)
	}
	return out.String(), nil
}

func (a *workspaceAccess) done() <-chan struct{} { return a.gone }
func (a *workspaceAccess) close()                { a.once.Do(func() { close(a.gone) }) }

// joinDaemon is what connects a stream to the daemon there. The core has put it
// there, and only ever changes what it does by adding to it.
const joinDaemon = `exec "$HOME"/.letterati/bin/letterati-spaced join`

func (a *workspaceAccess) dial(ctx context.Context) (net.Conn, error) {
	p, err := a.session.Command("/bin/sh", "-c", joinDaemon).Spawn(ctx)
	if err != nil {
		return nil, machineProblem(err)
	}
	near, far := net.Pipe()
	// Either end of it, or of the way in, ends all of it.
	life, over := context.WithCancel(context.WithoutCancel(ctx))
	context.AfterFunc(life, func() {
		_ = far.Close()
		end, ended := context.WithTimeout(context.Background(), checkTimeout)
		defer ended()
		_ = p.Kill(end) // it would end by itself, were it told that nobody is left
		p.Detach()
	})
	go func() {
		defer over()
		for piece, err := range p.Output(life) {
			// What is missing cannot be had any more: the stream is broken there.
			if err != nil || piece.Lost > 0 && piece.Stream == kibotos.StreamStdout {
				return
			}
			if piece.Stream != kibotos.StreamStdout {
				continue
			}
			if _, err := far.Write(piece.Data); err != nil {
				return
			}
		}
	}()
	go func() {
		defer over()
		_ = send(far, func(b []byte) error { return p.SendInput(life, b) })
	}()
	go func() {
		defer over()
		select {
		case <-life.Done():
		case <-a.gone:
		}
	}()
	return near, nil
}

// maxUnsent is how much of a stream waits to be sent.
const maxUnsent = 1 << 20

// send passes on what comes from r until either fails. Each piece waits for the one
// before to have arrived, so all that has come meanwhile goes in one.
func send(r io.Reader, piece func([]byte) error) error {
	var (
		mu      sync.Mutex
		changed = sync.NewCond(&mu)
		waits   []byte
		over    error
	)
	end := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		if over == nil {
			over = err
		}
		changed.Broadcast()
	}
	go func() {
		b := make([]byte, 64<<10)
		for {
			n, err := r.Read(b)
			mu.Lock()
			for len(waits) > maxUnsent && over == nil {
				changed.Wait()
			}
			waits = append(waits, b[:n]...)
			stop := over != nil
			changed.Broadcast()
			mu.Unlock()
			if err != nil {
				end(err)
			}
			if err != nil || stop {
				return
			}
		}
	}()
	for {
		mu.Lock()
		for len(waits) == 0 && over == nil {
			changed.Wait()
		}
		now := waits
		waits = nil
		changed.Broadcast()
		if len(now) == 0 {
			defer mu.Unlock()
			return over
		}
		mu.Unlock()
		if err := piece(now); err != nil {
			end(err)
			return err
		}
	}
}

// errLeaving says that a machine is not gone yet.
var errLeaving = errors.New("it is not gone yet")

// takeWorkspace deletes what a deleted Space has left in Kibotos Cloud, and forgets
// it once nothing is there any more.
func (m *Manager) takeWorkspace(ctx context.Context, l dbq.WorkspaceCleanup) error {
	way, err := m.cloud(ctx)
	if err != nil {
		return cloudProblem(err)
	}
	// Also one that it had before, or that nobody wrote down.
	all, err := m.find(ctx, way, map[string]string{labelBy: madeBy, labelSpace: l.SpaceID.String()})
	if err != nil {
		return err
	}
	there := len(all) > 0
	if l.WorkspaceID != "" {
		w, err := way.Workspaces.Get(ctx, l.WorkspaceID)
		if err != nil && !kibotos.IsNotFound(err) {
			return cloudProblem(err)
		}
		there = there || err == nil && isOf(w, l.SpaceID)
	}
	for _, w := range all {
		if err := w.Delete(ctx); err != nil && !kibotos.IsNotFound(err) {
			return cloudProblem(err)
		}
	}
	switch {
	case there:
		return errLeaving
	case l.AccountID != way.account:
		// To this key it looks the same whether it is there or not.
		return errors.New("it is in another account")
	case l.WorkspaceID == "" && m.o.Clock.Now().Before(l.Since.Add(madeWithin)):
		return errLeaving
	}
	return dbq.New(m.o.Pool).ForgetWorkspaceCleanup(ctx, l.SpaceID)
}

// takeWorkspaceOf does so for one Space, if it has left anything.
func (m *Manager) takeWorkspaceOf(ctx context.Context, space uuid.UUID) error {
	rows, err := dbq.New(m.o.Pool).ListWorkspaceCleanups(ctx)
	if err != nil {
		return err
	}
	for _, l := range rows {
		if l.SpaceID == space {
			return m.takeWorkspace(ctx, l)
		}
	}
	return nil
}

// takeWorkspaces tries once for each machine that is to go, and says how many are
// left. late says that it has been tried for a while.
func (m *Manager) takeWorkspaces(ctx context.Context, late bool) (left int, err error) {
	rows, err := dbq.New(m.o.Pool).ListWorkspaceCleanups(ctx)
	if err != nil {
		return 0, err
	}
	for _, l := range rows {
		e := m.takeWorkspace(ctx, l)
		if e != nil {
			left++
		}
		if e != nil && !errors.Is(e, errLeaving) {
			err = errors.Join(err, fmt.Errorf("space %s: %w", l.SpaceID, e))
			if late {
				m.mayCost(ctx, l.SpaceID, notices.Deleting, l.WorkspaceID, e)
			}
		}
	}
	if left < len(rows) {
		m.Notify() // the account may be removed
	}
	return left, err
}

// mayCost writes down for the user that a machine could not be stopped or deleted. What
// is over within a minute is not worth that: it is tried again either way.
func (m *Manager) mayCost(ctx context.Context, space uuid.UUID, what, workspace string, err error) {
	if ctx.Err() != nil {
		return
	}
	d := notices.Of(err)
	if p, ok := errors.AsType[*Problem](err); ok {
		if p.Kind == ProblemGone {
			return // and so it costs nothing
		}
		d.Error = string(p.Kind)
	}
	d.What, d.Workspace = what, workspace
	m.o.Notices.Post(ctx, notices.Notice{Kind: notices.Machine, Space: space, Details: d})
}

// runLeaving has Kibotos Cloud delete what deleted Spaces have left, until ctx ends.
func (m *Manager) runLeaving(ctx context.Context) {
	for wait := firstRetry; ctx.Err() == nil; {
		left, err := m.takeWorkspaces(ctx, wait == lastRetry)
		if err != nil && ctx.Err() == nil {
			m.o.Log.Warn("delete what deleted spaces have left in kibotos cloud", "left", left, "err", err)
		}
		var again <-chan time.Time
		if err != nil || left > 0 {
			again = m.o.Clock.After(wait)
			wait = min(wait*2, lastRetry)
		} else {
			wait = firstRetry
		}
		select {
		case <-ctx.Done():
		case <-m.leavingCloud:
			wait = firstRetry
		case <-again:
		}
	}
}
