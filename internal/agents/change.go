package agents

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/rooms"
)

// ErrMoved means that the agent has changed since whoever changes it now last
// saw it. Nothing is written over what they do not know.
var ErrMoved = errors.New("the agent has changed meanwhile")

// ErrNoVersion means that an agent has had no version of that number.
var ErrNoVersion = errors.New("the agent has no such version")

// MaxAbout is how long the words on who an agent is may be, in characters. With
// the first letter, this is for both together.
const MaxAbout = 50_000

// Self is who an agent is, as far as the user and the agent can change it.
type Self struct {
	Name string
	// About may be empty, and so may UserName, what it calls the user.
	About, UserName string
}

func (s *Self) clean() error {
	for _, one := range []*string{&s.Name, &s.About, &s.UserName} {
		*one = events.Clean(*one)
	}
	if s.Name == "" || !isName(s.Name) || !isName(s.UserName) || utf8.RuneCountInString(s.About) > MaxAbout {
		return ErrInvalid
	}
	return nil
}

func isName(s string) bool {
	return utf8.RuneCountInString(s) <= rooms.MaxName && !strings.ContainsAny(s, "\r\n")
}

// Version is who an agent was from some time on.
type Version struct {
	Self
	Version int
	// Restored is the version that this was taken from; 0 when somebody wrote it.
	Restored int
	// BySelf says that the agent wrote it, and not the user.
	BySelf bool
	At     time.Time
}

// Versions returns all an agent has been, the newest first. The last one is what
// its first letter brought.
func (s *Store) Versions(ctx context.Context, agent uuid.UUID) ([]Version, error) {
	return Versions(ctx, s.pool, agent)
}

// Versions is that of a Store within a transaction.
func Versions(ctx context.Context, db dbq.DBTX, agent uuid.UUID) ([]Version, error) {
	rows, err := dbq.New(db).AgentVersions(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("read the versions of agent %s: %w", agent, err)
	}
	out := make([]Version, len(rows))
	for i, r := range rows {
		out[i] = version(r)
	}
	return out, nil
}

func version(r dbq.AgentVersion) Version {
	v := Version{Self: Self{Name: r.Name, About: r.About, UserName: r.UserName}, Version: int(r.Version), BySelf: r.BySelf, At: r.CreatedAt}
	if r.RestoredVersion != nil {
		v.Restored = int(*r.RestoredVersion)
	}
	return v
}

// OneVersion returns one that an agent has been, or ErrNoVersion.
func OneVersion(ctx context.Context, db dbq.DBTX, agent uuid.UUID, number int) (Version, error) {
	r, err := dbq.New(db).AgentVersion(ctx, dbq.AgentVersionParams{AgentID: agent, Version: int32(min(number, math.MaxInt32))}) //nolint:gosec // bounded here
	if errors.Is(err, pgx.ErrNoRows) {
		return Version{}, ErrNoVersion
	}
	if err != nil {
		return Version{}, fmt.Errorf("read version %d of agent %s: %w", number, agent, err)
	}
	return version(r), nil
}

// Change makes an agent what the user wants it to be, who last saw it in some
// version, and gives it a handle, or takes that away when it is empty. Without one it
// keeps what it has. Either all of it is done or nothing.
func (s *Store) Change(ctx context.Context, agent uuid.UUID, to Self, handle *string, version int) error {
	return s.change(ctx, agent, func(tx pgx.Tx) error {
		return Change(ctx, tx, agent, Edit{To: to, Handle: handle, Version: version}, s.clock.Now())
	})
}

// Restore makes an agent again what it was in an earlier version. That is a change like
// any other, by the user who last saw it in some version.
func (s *Store) Restore(ctx context.Context, agent uuid.UUID, earlier, version int) error {
	return s.change(ctx, agent, func(tx pgx.Tx) error {
		was, err := OneVersion(ctx, tx, agent, earlier)
		if err != nil {
			return err
		}
		return Change(ctx, tx, agent, Edit{To: was.Self, Version: version, Restored: earlier}, s.clock.Now())
	})
}

// PublicMemory returns all versions of what an agent keeps for all of its conversations,
// the newest first.
func (s *Store) PublicMemory(ctx context.Context, agent uuid.UUID) ([]memory.Shared, error) {
	return memory.PublicVersions(ctx, s.pool, agent)
}

// SetPublicMemory has the user change that, from the version they saw. The agent is told
// what it is then, but does not wake for it. memory.ErrChanged and memory.ErrLong are as
// there.
func (s *Store) SetPublicMemory(ctx context.Context, agent uuid.UUID, text string, seen int) error {
	text = events.Clean(text)
	return s.change(ctx, agent, func(tx pgx.Tx) error {
		a, err := dbq.New(tx).GetAgent(ctx, agent)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNobody
		}
		if err != nil {
			return err
		}
		if a.AwakeAt == nil {
			return ErrNobody // until it wakes, its letter can be written again
		}
		now := s.clock.Now()
		version, err := memory.SetPublic(ctx, tx, agent, text, seen, now)
		if err != nil || version == 0 {
			return err
		}
		return rooms.Changed(ctx, tx, agent, fmt.Sprintf("public:%d", version), events.Changed{Public: &text}, now)
	})
}

// change is what the user does about one agent.
func (s *Store) change(ctx context.Context, agent uuid.UUID, do func(tx pgx.Tx) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// The agent comes before the installation, as when it does something
		// itself.
		if err := dbq.New(tx).LockAgent(ctx, agent); err != nil {
			return err
		}
		return do(tx)
	})
	for _, known := range []error{ErrInvalid, ErrReserved, ErrTaken, ErrNobody, ErrMoved, ErrNoVersion, memory.ErrChanged, memory.ErrLong} {
		if errors.Is(err, known) {
			return err
		}
	}
	if err != nil {
		return fmt.Errorf("change agent %s: %w", agent, err)
	}
	s.bell.Ring()
	return nil
}

// Edit is a change of who an agent is.
type Edit struct {
	To Self
	// Handle is another one, empty for none; nil keeps the one there is. It is the
	// user's to give, and there are no versions of it.
	Handle *string
	// Version is the one that whoever changes the agent last saw.
	Version int
	// Restored is the version that To was taken from, if it was.
	Restored int
	// BySelf says that the agent wants it, which then knows. What the user did it is
	// told, but does not wake for it.
	BySelf bool
}

// Change makes an agent somebody else within a transaction that holds it: from
// its next wake on, since one that goes on ends as it began. The user sees a new
// name where the agent is, and so do the other agents there.
func Change(ctx context.Context, tx pgx.Tx, agent uuid.UUID, e Edit, now time.Time) error {
	to, handle := e.To, e.Handle
	if err := to.clean(); err != nil {
		return err
	}
	if handle != nil {
		kept, err := asHandle(*handle)
		if err != nil {
			return err
		}
		handle = &kept
	}
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return err
	}
	all, err := list(ctx, tx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(a Agent) bool { return a.ID == agent })
	if i < 0 || !all[i].Awake {
		return ErrNobody // until it wakes, its letter can be written again
	}
	was := all[i]
	if handle != nil && *handle == was.Handle {
		handle = nil
	}
	if to == was.Self() {
		if handle == nil {
			return nil
		}
		told, err := setHandle(ctx, q, all, was, *handle)
		if err != nil {
			return err
		}
		return rooms.Changed(ctx, tx, agent, "handle:"+uuid.NewString(), told, now)
	}
	if was.Version != e.Version {
		return ErrMoved
	}
	if to.Name != was.Name && taken(all, agent, to.Name) {
		return ErrTaken
	}
	told := Compare(was.Self(), to, mostTold)
	if handle != nil {
		given, err := setHandle(ctx, q, all, was, *handle)
		if err != nil {
			return err
		}
		told.Handle, told.OldHandle, told.Stale = given.Handle, given.OldHandle, given.Stale
	}
	next := was.Version + 1
	if err := q.PutPerson(ctx, dbq.PutPersonParams{ID: agent, Name: to.Name, Now: now}); err != nil {
		return err
	}
	if err := q.PutAgent(ctx, dbq.PutAgentParams{
		PersonID: agent, MainConversationID: was.Conversation, About: to.About, UserName: to.UserName, Language: was.Language,
	}); err != nil {
		return err
	}
	if err := q.PutVersion(ctx, dbq.PutVersionParams{
		AgentID: agent, Version: int32(next), Name: to.Name, About: to.About, UserName: to.UserName, BySelf: e.BySelf, RestoredVersion: int32(e.Restored), Now: now, //nolint:gosec // counted in 32 bits
	}); err != nil {
		return err
	}
	told.Version, told.Restored = next, e.Restored
	if to.Name != was.Name {
		if _, _, err := rooms.Wherever(ctx, tx, agent, e.BySelf, events.KindNamed, events.Named{Agent: agent, From: was.Name, To: to.Name}, now); err != nil {
			return err
		}
	}
	if e.BySelf {
		return nil
	}
	if told.To != "" && was.Handle == "" {
		if told.Stale, err = q.HasSpace(ctx, agent); err != nil {
			return err
		}
	}
	return rooms.Changed(ctx, tx, agent, fmt.Sprint(next), told, now)
}

// setHandle gives an agent another handle, or none when it is empty, and returns what
// to tell it.
func setHandle(ctx context.Context, q *dbq.Queries, all []Agent, was Agent, handle string) (events.Changed, error) {
	told := events.Changed{Handle: &handle, OldHandle: was.Handle}
	var set *string
	if handle != "" {
		if taken(all, was.ID, handle) {
			return told, ErrTaken
		}
		set = &handle
	}
	if err := q.SetHandle(ctx, dbq.SetHandleParams{PersonID: was.ID, Handle: set}); err != nil {
		return told, err
	}
	var err error
	// Programs that go by the name can go on with it.
	if was.Handle != "" {
		told.Stale, err = q.HasSpace(ctx, was.ID)
	}
	return told, err
}
