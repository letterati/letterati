package agents

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
)

// ErrMoved means that the agent has changed since whoever changes it now last
// saw it. Nothing is written over what they do not know.
var ErrMoved = errors.New("the agent has changed meanwhile")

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
	// BySelf says that the agent wrote it, and not the user.
	BySelf bool
	At     time.Time
}

// Versions returns all an agent has been, the newest first. The last one is what
// its first letter brought.
func (s *Store) Versions(ctx context.Context, agent uuid.UUID) ([]Version, error) {
	rows, err := dbq.New(s.pool).AgentVersions(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("read the versions of agent %s: %w", agent, err)
	}
	out := make([]Version, len(rows))
	for i, r := range rows {
		out[i] = Version{Self: Self{Name: r.Name, About: r.About, UserName: r.UserName}, Version: int(r.Version), BySelf: r.BySelf, At: r.CreatedAt}
	}
	return out, nil
}

// Change makes an agent what the user wants it to be, who last saw it in some
// version, and gives it a handle, or takes that away when it is empty. Without one it
// keeps what it has. Either all of it is done or nothing.
func (s *Store) Change(ctx context.Context, agent uuid.UUID, to Self, handle *string, version int) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// The agent comes before the installation, as when it does something
		// itself.
		if err := dbq.New(tx).LockAgent(ctx, agent); err != nil {
			return err
		}
		return Change(ctx, tx, agent, to, handle, version, false, s.clock.Now())
	})
	if errors.Is(err, ErrInvalid) || errors.Is(err, ErrReserved) || errors.Is(err, ErrTaken) || errors.Is(err, ErrNobody) || errors.Is(err, ErrMoved) {
		return err
	}
	if err != nil {
		return fmt.Errorf("change agent %s: %w", agent, err)
	}
	s.bell.Ring()
	return nil
}

// Change makes an agent somebody else within a transaction that holds it: from
// its next wake on, since one that goes on ends as it began. The user sees a new
// name where the agent is, and so do the other agents there. bySelf says that
// the agent wants it, which then knows; what the user did it is told, but does not
// wake for it. A handle is the user's to give, and there are no versions of it.
func Change(ctx context.Context, tx pgx.Tx, agent uuid.UUID, to Self, handle *string, version int, bySelf bool, now time.Time) error {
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
	if to == was.self() {
		if handle == nil {
			return nil
		}
		told, err := setHandle(ctx, q, all, was, *handle)
		if err != nil {
			return err
		}
		return rooms.Changed(ctx, tx, agent, "handle:"+uuid.NewString(), told, now)
	}
	if was.Version != version {
		return ErrMoved
	}
	if to.Name != was.Name && taken(all, agent, to.Name) {
		return ErrTaken
	}
	var told events.Changed
	if handle != nil {
		if told, err = setHandle(ctx, q, all, was, *handle); err != nil {
			return err
		}
	}
	next := version + 1
	if err := q.PutPerson(ctx, dbq.PutPersonParams{ID: agent, Name: to.Name, Now: now}); err != nil {
		return err
	}
	if err := q.PutAgent(ctx, dbq.PutAgentParams{
		PersonID: agent, MainConversationID: was.Conversation, About: to.About, UserName: to.UserName, Language: was.Language,
	}); err != nil {
		return err
	}
	if err := q.PutVersion(ctx, dbq.PutVersionParams{
		AgentID: agent, Version: int32(next), Name: to.Name, About: to.About, UserName: to.UserName, BySelf: bySelf, Now: now, //nolint:gosec // counted in 32 bits
	}); err != nil {
		return err
	}
	told.Version = next
	if to.UserName != was.UserName {
		told.UserName = &to.UserName
		if _, err := q.PutUser(ctx, dbq.PutUserParams{ID: uuid.New(), Name: to.UserName, Alone: len(all) == 1, Now: now}); err != nil {
			return err
		}
	}
	switch to.About {
	case was.About:
	case "":
		told.About = events.ChangedNone
	default:
		told.About = events.ChangedAnew
	}
	if to.Name != was.Name {
		told.From, told.To = was.Name, to.Name
		if _, _, err := rooms.Wherever(ctx, tx, agent, bySelf, events.KindNamed, events.Named{Agent: agent, From: was.Name, To: to.Name}, now); err != nil {
			return err
		}
	}
	if bySelf {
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
