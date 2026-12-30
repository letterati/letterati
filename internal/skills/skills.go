// Package skills keeps the ways of doing things that an agent worked out and wrote
// down for itself. Each is a directory in ~/skills/ of its main Space, in the format
// of Agent Skills, and the agent writes there with the tools it has for any file.
//
// Sync is all that is done with the machine: it puts back what is missing on one
// that is new, looks for what has changed, and keeps that as another version. What
// an agent is shown and what the user sees is always read from the database, so
// that there is one truth, and it is there while the machine is not.
//
// Nothing is asked of a machine within a transaction, and each Skill is written down
// by itself: a core that is killed in between finds the same differences again. The
// machine is the agent's and says what it likes, so what it says is bounded and
// checked here (scan.go). The names and the contents are the agent's own and are never
// logged.
package skills

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/daemon"
)

const (
	// Root is where the Skills are on a machine.
	Root = "~/skills"
	// Manifest is the file of a Skill that says what it is called and when it is of
	// use.
	Manifest = "SKILL.md"

	// MaxName and MaxDescription are the format's limits, in characters.
	MaxName        = daemon.MaxSkillName
	MaxDescription = daemon.MaxSkillDescription
	// MaxBytes and MaxEntries are the limits of one Skill.
	MaxBytes   = daemon.MaxSkillBytes
	MaxEntries = daemon.MaxSkillEntries
	// MaxSkills is how many there can be. An agent has all of their descriptions
	// before it all the time.
	MaxSkills = 100

	// marker is the file that tells the machine the Skills are on from any other. A
	// container that was made anew without its files does not have it.
	marker = "~/" + daemon.Directory + "/skills"
	// Within is how long a look at the machine may take. An agent waits for it.
	Within = 20 * time.Second
	// recordWithin is how long there is to write down that it took too long.
	recordWithin = 5 * time.Second
)

// Why the last look at a machine came to nothing.
const (
	// ProblemAway means that the machine is not connected, which one that is stopped
	// never is. It is no fault of anything.
	ProblemAway = "away"
	// ProblemLate means that it did not answer in time.
	ProblemLate = "late"
	// ProblemStorage means that the storage of files does not work.
	ProblemStorage = "storage"
	// ProblemMachine means that the machine could not do what it was asked.
	ProblemMachine = "machine"
	// ProblemFailed is anything else.
	ProblemFailed = "failed"
)

// Machine is what is asked of an agent's machine. It is space.Agent, Quietly: a look
// for Skills starts no machine, and keeps none from being stopped.
type Machine interface {
	List(ctx context.Context, space uuid.UUID, path string) ([]space.File, bool, error)
	OpenFile(ctx context.Context, space uuid.UUID, path string, offset, limit int64) (space.File, io.ReadCloser, error)
	WriteFile(ctx context.Context, space uuid.UUID, path string, data io.Reader, mode uint32, create bool) (space.File, error)
}

// Options configures a Store.
type Options struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
	Log   *slog.Logger
	// Files keeps what is in the Skills.
	Files *files.Store
	// Machine is the way to the machines of an agent.
	Machine func(agent uuid.UUID) Machine
}

// Store keeps the Skills of all agents.
type Store struct {
	Options

	mu sync.Mutex
	// held has a place for whoever looks after the Skills of an agent: it can be
	// awake in several conversations at once.
	held map[uuid.UUID]chan struct{}
}

// New returns a store.
func New(o Options) *Store { return &Store{Options: o, held: map[uuid.UUID]chan struct{}{}} }

func (s *Store) hold(ctx context.Context, agent uuid.UUID) (release func(), err error) {
	s.mu.Lock()
	place := s.held[agent]
	if place == nil {
		place = make(chan struct{}, 1)
		s.held[agent] = place
	}
	s.mu.Unlock()
	select {
	case place <- struct{}{}:
		return func() { <-place }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// machine says which machine the Skills are on, and how it stands there.
type machine struct {
	// ID is what the marker says there.
	ID string `json:"id,omitempty"`
	// Pending are those still to be put back. Until that is done, nobody can say that
	// the agent has deleted one of them.
	Pending []string `json:"pending,omitempty"`
	PutBack []string `json:"put_back,omitempty"`
	// There are those of whose name there was something already, by the version that
	// was kept, and Blocked those of them that were not the same.
	There   map[string]int32 `json:"there,omitempty"`
	Blocked []string         `json:"blocked,omitempty"`
	// Settled says that a look went through since the Skills came to this machine.
	Settled bool `json:"settled,omitempty"`
}

// state is what is known before a look.
type state struct {
	machine
	refused []Refused
}

func decode(row dbq.SkillSync) (state, error) {
	var st state
	if err := json.Unmarshal(row.Machine, &st.machine); err != nil {
		return st, fmt.Errorf("the machine of the skills of %s: %w", row.AgentID, err)
	}
	if err := json.Unmarshal(row.Refused, &st.refused); err != nil {
		return st, fmt.Errorf("the refused skills of %s: %w", row.AgentID, err)
	}
	return st, nil
}

func read(ctx context.Context, db dbq.DBTX, agent uuid.UUID) (state, error) {
	row, err := dbq.New(db).GetSkillSync(ctx, agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return state{}, nil
	}
	if err != nil {
		return state{}, fmt.Errorf("read how the skills of %s stand: %w", agent, err)
	}
	return decode(row)
}

// version is the last one of a Skill.
type version struct {
	number      int32
	description string
	deleted     bool
	files       map[string]kept
}

// kept is a file of a version.
type kept struct {
	id       uuid.UUID
	mode     int32
	modified int64
	size     int64
	sum      string
}

func (s *Store) latest(ctx context.Context, agent uuid.UUID) (map[string]version, error) {
	q := dbq.New(s.Pool)
	rows, err := q.LatestSkills(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("read the skills of %s: %w", agent, err)
	}
	all, err := q.LatestSkillFiles(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("read the files of the skills of %s: %w", agent, err)
	}
	out := map[string]version{}
	for _, r := range rows {
		out[r.Name] = version{r.Version, r.Description, r.Deleted, map[string]kept{}}
	}
	for _, f := range all {
		if v, ok := out[f.Name]; ok { // the two were read one after the other
			v.files[f.Path] = kept{f.FileID, f.Mode, f.Modified, f.Size, string(f.Sha256)}
		}
	}
	return out, nil
}

// look is one look at a machine.
type look struct {
	*Store
	Machine
	agent, space uuid.UUID
	state
	saved map[string]version
}

// Sync has what is kept and what is in the agent's main Space agree. An error is
// written down for the user too, unless ctx has ended: then somebody has stopped it.
func (s *Store) Sync(ctx context.Context, agent, home uuid.UUID) error {
	within, cancel := context.WithTimeout(ctx, Within)
	defer cancel()
	release, err := s.hold(within, agent)
	if err != nil {
		return err // whoever holds it tells how it went
	}
	defer release()
	l := &look{Store: s, Machine: s.Machine(agent), agent: agent, space: home}
	if err = l.sync(within); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		kind := problem(within, err)
		switch kind {
		case ProblemAway:
		case ProblemFailed:
			s.Log.Error("look after the skills of an agent", "agent", agent, "err", err)
		default: // what the machine said may have a name in it
			s.Log.Warn("the skills of an agent could not be looked after", "agent", agent, "problem", kind)
		}
		// The time for the look may be up.
		writing, done := context.WithTimeout(ctx, recordWithin)
		defer done()
		if e := dbq.New(s.Pool).SkillsFailed(writing, dbq.SkillsFailedParams{AgentID: agent, Problem: kind, Now: s.Clock.Now()}); e != nil {
			err = errors.Join(err, e)
		}
	}
	return err
}

func problem(ctx context.Context, err error) string {
	_, invalid := errors.AsType[*space.InvalidError](err)
	switch {
	case ctx.Err() != nil:
		return ProblemLate
	case errors.Is(err, space.ErrNotConnected), errors.Is(err, space.ErrNotFound):
		return ProblemAway
	case errors.Is(err, files.ErrStorage):
		return ProblemStorage
	case invalid:
		return ProblemMachine
	}
	return ProblemFailed
}

// Away reports whether nothing came of a look because the machine was not there.
func Away(err error) bool {
	return errors.Is(err, space.ErrNotConnected) || errors.Is(err, space.ErrNotFound)
}

func (l *look) sync(ctx context.Context) error {
	here, err := l.mark(ctx)
	if err != nil {
		return err
	}
	if l.state, err = read(ctx, l.Pool, l.agent); err != nil {
		return err
	}
	if l.saved, err = l.latest(ctx, l.agent); err != nil {
		return err
	}
	if l.ID == "" || l.ID != here {
		if err := l.move(ctx); err != nil {
			return err
		}
	}
	refused, err := l.putBack(ctx)
	if err != nil {
		return err
	}
	more, err := l.scan(ctx)
	if err != nil {
		return err
	}
	return l.done(ctx, append(refused, more...))
}

// mark reads which machine this is; empty when the core has never said.
func (l *look) mark(ctx context.Context) (string, error) {
	const most = 100
	_, r, err := l.OpenFile(ctx, l.space, marker, 0, most)
	if errors.Is(err, space.ErrMissing) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(io.LimitReader(r, most))
	return strings.TrimSpace(string(b)), err
}

// move begins on a machine that the Skills were not on, or not since the core last
// looked after them. What is there under the name of one stays as it is.
//
// What is to be done is written down before the machine is told that it is the one: a
// core that is killed before that decides anew, and one that is killed after it knows
// which of the directories are its own unfinished work.
func (l *look) move(ctx context.Context) error {
	there, _, err := l.List(ctx, l.space, Root)
	if err != nil && !errors.Is(err, space.ErrMissing) {
		return err
	}
	present := map[string]bool{}
	for _, f := range there {
		// A file of that name is no Skill, and scan would take one for deleted that was
		// not put back for it.
		if f.Dir || f.Link {
			present[base(f)] = true
		}
	}
	l.machine = machine{ID: uuid.NewString(), There: map[string]int32{}}
	for _, name := range slices.Sorted(maps.Keys(l.saved)) {
		switch v := l.saved[name]; {
		case v.deleted:
		case present[name]:
			l.There[name] = v.number
		default:
			l.Pending = append(l.Pending, name)
		}
	}
	if err := l.remember(ctx); err != nil {
		return err
	}
	_, err = l.WriteFile(ctx, l.space, marker, strings.NewReader(l.ID+"\n"), 0o600, false)
	return err
}

func (l *look) remember(ctx context.Context) error {
	raw, err := json.Marshal(l.machine)
	if err != nil {
		return err
	}
	if err := dbq.New(l.Pool).SetSkillMachine(ctx, dbq.SetSkillMachineParams{AgentID: l.agent, Machine: raw, Now: l.Clock.Now()}); err != nil {
		return fmt.Errorf("write down the machine of the skills: %w", err)
	}
	return nil
}

// putBack writes what is still to be written there. One that cannot be holds up no
// other: it is tried again each time, and is not taken for deleted meanwhile.
func (l *look) putBack(ctx context.Context) ([]Refused, error) {
	var refused []Refused
	for _, name := range slices.Clone(l.Pending) {
		err := l.putOne(ctx, name)
		_, invalid := errors.AsType[*space.InvalidError](err)
		if (invalid || errors.Is(err, files.ErrNone)) && ctx.Err() == nil {
			refused = append(refused, Refused{Name: name, Why: WhyNotPutBack})
			continue
		}
		if err != nil {
			return nil, err
		}
		l.Pending = slices.DeleteFunc(l.Pending, func(n string) bool { return n == name })
		l.PutBack = append(l.PutBack, name)
		if err := l.remember(ctx); err != nil {
			return nil, err
		}
	}
	return refused, nil
}

// putOne writes one Skill, its SKILL.md last, so that an agent that looks there
// meanwhile finds either no Skill or a whole one. A file that is there was written
// before this was broken off.
func (l *look) putOne(ctx context.Context, name string) error {
	v := l.saved[name]
	paths := slices.SortedFunc(maps.Keys(v.files), func(a, b string) int {
		if (a == Manifest) != (b == Manifest) {
			if a == Manifest {
				return 1
			}
			return -1
		}
		return strings.Compare(a, b)
	})
	touched := dbq.TouchSkillFilesParams{AgentID: l.agent, Name: name, Version: v.number}
	for _, path := range paths {
		f := v.files[path]
		made, err := l.putFile(ctx, Root+"/"+name+"/"+path, f)
		if errors.Is(err, space.ErrFileExists) {
			continue
		}
		if err != nil {
			return err
		}
		if made.Size == f.size {
			// So the next look need not read again what was written just now.
			f.modified = modified(made)
			v.files[path] = f
			touched.Paths, touched.Modified = append(touched.Paths, path), append(touched.Modified, f.modified)
		}
	}
	return dbq.New(l.Pool).TouchSkillFiles(ctx, touched)
}

func (l *look) putFile(ctx context.Context, to string, f kept) (space.File, error) {
	body, err := l.Files.Open(ctx, f.id)
	if err != nil {
		return space.File{}, err
	}
	defer func() { _ = body.Close() }()
	return l.WriteFile(ctx, l.space, to, body, uint32(f.mode), true) //nolint:gosec // permission bits
}

// done writes down that a look went through, and what was not taken.
func (l *look) done(ctx context.Context, refused []Refused) error {
	now := l.Clock.Now()
	for i := range refused {
		r := &refused[i]
		r.Since = now
		if j := slices.IndexFunc(l.refused, func(o Refused) bool { return o.Name == r.Name && o.Why == r.Why }); j >= 0 {
			r.Since = l.refused[j].Since
		}
	}
	slices.SortFunc(refused, func(a, b Refused) int { return strings.Compare(a.Name, b.Name) })
	if !l.Settled {
		for _, name := range slices.Sorted(maps.Keys(l.There)) {
			if l.saved[name].number != l.There[name] || slices.ContainsFunc(refused, func(r Refused) bool { return r.Name == name }) {
				l.Blocked = append(l.Blocked, name)
			}
		}
		l.Settled = true
	}
	p := dbq.SkillsDoneParams{AgentID: l.agent, Now: now}
	var err error
	if p.Machine, err = json.Marshal(l.machine); err != nil {
		return err
	}
	if p.Refused, err = json.Marshal(append([]Refused{}, refused...)); err != nil {
		return err
	}
	if err := dbq.New(l.Pool).SkillsDone(ctx, p); err != nil {
		return fmt.Errorf("write down how the skills stand: %w", err)
	}
	return nil
}
