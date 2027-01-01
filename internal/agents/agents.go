// Package agents keeps who there is: the user and the agents. An agent is
// made with the first letter to it, and is gone when nobody could read that
// and it is taken back.
package agents

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

var (
	// ErrInvalid means that a letter lacks a name, that a message has no
	// words, or that either is far too long.
	ErrInvalid = rooms.ErrInvalid
	// ErrExists means that the letter has been read, or is being read.
	ErrExists = errors.New("the agent has its first letter already")
	// ErrTaken means that another agent is called so, by its name or its handle.
	ErrTaken = errors.New("another agent is called so")
	// ErrNobody means that there is no such conversation, or nobody awake
	// in it.
	ErrNobody = rooms.ErrNobody
)

// Agent is one of the agents.
type Agent struct {
	ID uuid.UUID
	// Member is the agent in Conversation: its main one, or that OfMember was
	// asked for.
	Member, Conversation uuid.UUID
	// Room says that Conversation is not its main one. Outside is events.OutsidePrivate or
	// events.OutsideGroup where people speak who are not the user, and empty elsewhere:
	// whatever an agent may not do or read there asks for that, and not for one of them.
	Room        bool
	Outside     string
	Name, About string
	// Handle is what else it can be called by, where the user has set one.
	Handle string
	// Version counts how often the name, About and UserName have changed.
	Version int
	// UserName is what it calls the user; empty when they did not say.
	UserName string
	// User is what the user says of themselves.
	User Profile
	// Language is what its instructions are in, and what is said on its behalf on
	// messaging platforms. It may speak any other.
	Language string
	// Hue is the colour it chose; nil until it does.
	Hue *int
	// Avatar is the file of the picture that stands for it; uuid.Nil while it has none.
	// Only List tells it.
	Avatar uuid.UUID
	// SeesAgentless says that it may read the rooms in which no agent is, and join
	// them. Only the user says so.
	SeesAgentless bool
	// Awake is false until a model first answered as this agent.
	Awake bool
	// DormantSince is since when nothing wakes it, and GoodbyeAt when the user said
	// goodbye to it; each is zero while that is not so. With the first alone it is
	// paused, with the second alone it is saying goodbye, and with both the two
	// have parted.
	DormantSince, GoodbyeAt time.Time
	// Problem is why it cannot go on in Conversation; nil when nothing is in
	// its way there.
	Problem *Problem

	// Unread is how many messages in Conversation the user has not read. Only List
	// tells it.
	Unread int
}

// Calls is what the agent calls the user: their own name where it has none for them, and
// nothing where they gave none either.
func (a Agent) Calls() string { return cmp.Or(a.UserName, a.User.Name) }

// UserCalled is what the agent is told of the user as: their own name, which is the same for
// all agents and known to others. Where they gave none it is what the agent calls them.
func (a Agent) UserCalled() string { return cmp.Or(a.User.Name, a.UserName) }

// Address is what the agent calls the user where that is not what UserCalled says.
func (a Agent) Address() string {
	if a.UserName == a.UserCalled() {
		return ""
	}
	return a.UserName
}

// Self is who the agent is, as far as that can be changed.
func (a Agent) Self() Self { return Self{Name: a.Name, About: a.About, UserName: a.UserName} }

// asleep says that nobody has read its letter, nor is reading it: a wake that
// goes on or is still to come has no problem yet.
func (a Agent) asleep() bool { return !a.Awake && a.Problem != nil }

// Problem is why an agent could not go on.
type Problem struct {
	Kind     llm.ErrorKind `json:"kind"`
	Provider string        `json:"provider,omitempty"`
	// Name is what the user calls the provider, if it is a compatible one: it
	// may be gone by the time this is read.
	Name string `json:"name,omitempty"`
	// Detail is what the provider said.
	Detail string `json:"detail,omitempty"`
	// Told says that the user was told of it where they do not see the page. It
	// is not told again until the agent could go on.
	Told bool `json:"told,omitempty"`
}

// Store reads and makes agents.
type Store struct {
	pool  *pgxpool.Pool
	clock clock.Clock
	bell  *bell.Bell
	// Machines gives an agent what it has to work in with its first letter; nil when
	// there is nobody to.
	Machines *space.Manager
}

// New returns a store. It rings b when something changed.
func New(pool *pgxpool.Pool, c clock.Clock, b *bell.Bell) *Store {
	return &Store{pool: pool, clock: c, bell: b}
}

// First is a first letter, with what goes along with it. Nobody is met without
// a word: its text is never empty.
type First struct {
	events.Letter
	// Agent is whom it is to. The page makes the id, so that the same letter
	// sent twice makes one agent.
	Agent uuid.UUID
	// Model is one of its own to talk with; nil for the default.
	Model *llm.Target
	// About is who the agent is.
	About    string
	Language string
	TZ       string
	// Own is what the agent gets to work in. The letter does not wait for it, and one
	// that is written again changes nothing about it.
	Own space.Own
}

func (f *First) clean() error {
	who := Self{Name: f.To, About: f.About, UserName: f.Sign}
	err := who.clean()
	f.To, f.About, f.Sign = who.Name, who.About, who.UserName
	f.Place, f.Text = events.Clean(f.Place), events.Clean(f.Text)
	f.TZ = events.Zone(f.TZ)
	if err != nil || !isName(f.Place) || f.Text == "" || f.Agent == uuid.Nil || utf8.RuneCountInString(f.Text)+utf8.RuneCountInString(f.About) > MaxAbout || !slices.Contains(prompt.Languages, f.Language) {
		return ErrInvalid
	}
	return nil
}

// Write makes an agent and sends it its first letter, which wakes it. A
// letter that no model could be reached for is not read yet: writing to the
// same agent again replaces it.
func (s *Store) Write(ctx context.Context, f First) error {
	if err := f.clean(); err != nil {
		return err
	}
	now := s.clock.Now()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		have, err := list(ctx, tx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(have, func(a Agent) bool { return a.ID == f.Agent })
		if i >= 0 && !have[i].asleep() {
			return ErrExists
		}
		// A letter that is written again keeps the name it has.
		if (i < 0 || have[i].Name != f.To) && taken(have, f.Agent, f.To) {
			return ErrTaken
		}
		before := ""
		if i >= 0 && len(have) == 1 {
			before = have[i].UserName
		}
		user, err := q.PutUser(ctx, dbq.PutUserParams{ID: uuid.New(), Name: f.Sign, Before: before, Now: now})
		if err != nil {
			return err
		}
		switch {
		case f.Agent == user:
			return ErrInvalid
		case i >= 0:
			err = s.rewrite(ctx, tx, f, have[i], now)
		default:
			err = s.create(ctx, tx, f, user, now)
		}
		if err != nil {
			return err
		}
		switch {
		case s.Machines == nil:
		case i >= 0:
			err = s.Machines.RenameOwn(ctx, tx, f.Agent, f.To)
		default:
			err = s.Machines.GiveOwn(ctx, tx, f.Agent, f.To, f.Own)
		}
		if err != nil {
			return err
		}
		return models.PutFirst(ctx, tx, f.Agent, f.Model)
	})
	if err != nil {
		return fmt.Errorf("write a first letter: %w", err)
	}
	s.changed()
	return nil
}

// Withdraw takes back a letter nobody has read, and with it the agent it was
// to. One that is gone already may be taken back again.
func (s *Store) Withdraw(ctx context.Context, agent uuid.UUID) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		have, err := list(ctx, tx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(have, func(a Agent) bool { return a.ID == agent })
		if i < 0 {
			return nil
		}
		if !have[i].asleep() {
			return ErrExists
		}
		// The Space comes before the agent, as when the user gives one.
		if s.Machines != nil {
			if err := s.Machines.TakeOwn(ctx, tx, agent); err != nil {
				return err
			}
		}
		if err := q.LockAgent(ctx, agent); err != nil {
			return err
		}
		if err := forget(ctx, q, have[i]); err != nil {
			return err
		}
		if err := q.GiveUpSkillFiles(ctx, agent); err != nil {
			return err
		}
		if err := q.GiveUpDriveFiles(ctx, agent); err != nil {
			return err
		}
		return q.DeleteAgent(ctx, agent)
	})
	if err != nil {
		return fmt.Errorf("take back a first letter: %w", err)
	}
	s.changed()
	return nil
}

// changed tells of an agent that has come or gone, and maybe its machine.
func (s *Store) changed() {
	s.bell.Ring()
	if s.Machines != nil {
		s.Machines.Look()
	}
}

// forget takes back what the core did to show a letter to a model. Nobody
// answered, so it is no experience of the agent's.
func forget(ctx context.Context, q *dbq.Queries, a Agent) error {
	if err := q.ForgetItems(ctx, a.ID); err != nil {
		return err
	}
	if err := q.ForgetTimeline(ctx, a.ID); err != nil {
		return err
	}
	return q.ForgetContexts(ctx, a.Member)
}

func (s *Store) create(ctx context.Context, tx pgx.Tx, f First, user uuid.UUID, now time.Time) error {
	q, agent, conversation, author, member := dbq.New(tx), f.Agent, uuid.New(), uuid.New(), uuid.New()
	if err := q.PutPerson(ctx, dbq.PutPersonParams{ID: agent, Name: f.To, Now: now}); err != nil {
		return err
	}
	if err := q.CreateConversation(ctx, dbq.CreateConversationParams{ID: conversation, Now: now}); err != nil {
		return err
	}
	for id, person := range map[uuid.UUID]uuid.UUID{author: user, member: agent} {
		if err := q.CreateMember(ctx, dbq.CreateMemberParams{ID: id, ConversationID: conversation, PersonID: person, Now: now}); err != nil {
			return err
		}
	}
	if err := q.PutAgent(ctx, dbq.PutAgentParams{PersonID: agent, MainConversationID: conversation, About: f.About, UserName: f.Sign, Language: f.Language}); err != nil {
		return err
	}
	id, _, err := events.Record(ctx, tx, events.New{
		RequestID: requestID(agent), Kind: events.KindLetter, Conversation: conversation, Author: author,
		Payload: f.Letter, At: now, TZ: f.TZ,
	})
	if err != nil {
		return err
	}
	if err := events.Wake(ctx, tx, id, member, now); err != nil {
		return err
	}
	return q.PutFirstVersion(ctx, first(f, now))
}

func first(f First, now time.Time) dbq.PutFirstVersionParams {
	return dbq.PutFirstVersionParams{AgentID: f.Agent, Name: f.To, About: f.About, UserName: f.Sign, Now: now}
}

// rewrite replaces a letter nobody has read.
func (s *Store) rewrite(ctx context.Context, tx pgx.Tx, f First, a Agent, now time.Time) error {
	q := dbq.New(tx)
	payload, err := json.Marshal(f.Letter)
	if err != nil {
		return err
	}
	for _, step := range []func() error{
		func() error { return forget(ctx, q, a) },
		func() error { return q.ForgetSeen(ctx, a.Member) },
		func() error { return q.PutPerson(ctx, dbq.PutPersonParams{ID: a.ID, Name: f.To, Now: now}) },
		func() error {
			return q.PutAgent(ctx, dbq.PutAgentParams{PersonID: a.ID, MainConversationID: a.Conversation, About: f.About, UserName: f.Sign, Language: f.Language})
		},
		func() error { return q.PutFirstVersion(ctx, first(f, now)) },
		func() error { _, err := q.ClearProblem(ctx, a.Member); return err },
		func() error {
			return q.RewriteEvent(ctx, dbq.RewriteEventParams{RequestID: requestID(a.ID), Payload: payload, OccurredAt: now, Tz: f.TZ})
		},
		func() error {
			return q.BringWake(ctx, dbq.BringWakeParams{MemberID: a.Member, DueAt: now})
		},
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

func requestID(agent uuid.UUID) string { return "letter:" + agent.String() }

// List returns all agents, the oldest first.
func (s *Store) List(ctx context.Context) ([]Agent, error) { return list(ctx, s.pool) }

func list(ctx context.Context, db dbq.DBTX) ([]Agent, error) {
	rows, err := dbq.New(db).ListAgents(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the agents: %w", err)
	}
	out := make([]Agent, len(rows))
	for i, r := range rows {
		if out[i], err = fromRow(r.Person, r.Agent, r.Version, r.MemberID, r.Problem); err != nil {
			return nil, err
		}
		out[i].Unread, out[i].User = int(r.Unread), Profile{Name: r.UserFullName, TimeZone: r.HomeTimeZone, Bio: r.UserBio}
		if r.AvatarFileID != nil {
			out[i].Avatar = *r.AvatarFileID
		}
	}
	return out, nil
}

// OfMember returns the agent that is a member of a conversation.
func (s *Store) OfMember(ctx context.Context, member uuid.UUID) (Agent, error) {
	r, err := dbq.New(s.pool).GetAgentOfMember(ctx, member)
	if err != nil {
		return Agent{}, fmt.Errorf("read the agent of member %s: %w", member, err)
	}
	a, err := fromRow(r.Person, r.Agent, r.Version, member, r.Problem)
	a.Conversation, a.Room, a.Outside = r.ConversationID, r.ConversationID != a.Conversation, r.Outside
	a.User = Profile{Name: r.UserFullName, TimeZone: r.HomeTimeZone, Bio: r.UserBio}
	return a, err
}

func fromRow(p dbq.Person, r dbq.Agent, version int32, member uuid.UUID, problem []byte) (Agent, error) {
	a := Agent{
		ID: p.ID, Member: member, Conversation: r.MainConversationID, Name: p.Name, About: r.About, Version: int(version),
		UserName: r.UserName, Language: r.Language, Awake: r.AwakeAt != nil,
		SeesAgentless: r.SeesAgentlessRooms,
	}
	if r.Handle != nil {
		a.Handle = *r.Handle
	}
	if r.Hue != nil {
		hue := int(*r.Hue)
		a.Hue = &hue
	}
	if r.DormantSince != nil {
		a.DormantSince = *r.DormantSince
	}
	if r.GoodbyeAt != nil {
		a.GoodbyeAt = *r.GoodbyeAt
	}
	var err error
	a.Problem, err = ReadProblem(problem)
	return a, err
}

// ReadProblem is why somebody cannot go on in a conversation, as it is kept
// with them as a member; nil when nothing is in their way.
func ReadProblem(raw []byte) (*Problem, error) {
	if raw == nil {
		return nil, nil
	}
	var p Problem
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("read a problem: %w", err)
	}
	return &p, nil
}

// Said is something the user says in a conversation.
type Said = rooms.Said

// Say records what the user says and delivers it to the agents there. One
// that failed tries again with it.
func (s *Store) Say(ctx context.Context, m Said) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return rooms.Say(ctx, tx, m, s.clock.Now()) })
	if errors.Is(err, ErrNobody) || errors.Is(err, ErrInvalid) || errors.Is(err, rooms.ErrFiles) || errors.Is(err, rooms.ErrPlaced) {
		return err
	}
	if err != nil {
		return fmt.Errorf("say something: %w", err)
	}
	s.bell.Ring()
	return nil
}

// MarkRead says that the user has read a conversation up to an event of it.
// An earlier one, or one from elsewhere, changes nothing.
func (s *Store) MarkRead(ctx context.Context, conversation uuid.UUID, event int64) error {
	n, err := dbq.New(s.pool).MarkRead(ctx, dbq.MarkReadParams{EventID: event, ConversationID: &conversation})
	if err != nil {
		return fmt.Errorf("mark a conversation read: %w", err)
	}
	if n > 0 {
		s.bell.Ring()
	}
	return nil
}

// TryAgain wakes the agents that wait after a failure now.
func (s *Store) TryAgain(ctx context.Context) error {
	n, err := dbq.New(s.pool).HurryWakes(ctx, s.clock.Now())
	if err != nil {
		return fmt.Errorf("wake the agents that failed: %w", err)
	}
	if n > 0 {
		s.bell.Ring()
	}
	return nil
}

// SetSeesAgentless lets an agent see the rooms in which no agent is, and join them,
// or no longer. It stays in those that it has joined.
func (s *Store) SetSeesAgentless(ctx context.Context, agent uuid.UUID, sees bool) error {
	n, err := dbq.New(s.pool).SetSeesAgentlessRooms(ctx, dbq.SetSeesAgentlessRoomsParams{PersonID: agent, Sees: sees})
	if err != nil {
		return fmt.Errorf("say whether agent %s sees rooms without one: %w", agent, err)
	}
	if n == 0 {
		return ErrNobody
	}
	s.bell.Ring()
	return nil
}

// SetLanguage sets the language of an agent's instructions, from its next wake on:
// one that goes on ends as it began.
func (s *Store) SetLanguage(ctx context.Context, agent uuid.UUID, language string) error {
	if !slices.Contains(prompt.Languages, language) {
		return ErrInvalid
	}
	n, err := dbq.New(s.pool).SetLanguage(ctx, dbq.SetLanguageParams{PersonID: agent, Language: language})
	if err != nil {
		return fmt.Errorf("set the language of agent %s: %w", agent, err)
	}
	if n == 0 {
		return ErrNobody
	}
	s.bell.Ring()
	return nil
}

// Fail writes down why an agent cannot go on in a conversation, and wakes it
// there again after a while. It reports whether it does: one that has never
// been awake is left alone, since whoever wrote to it has the letter back, and
// sends it again; and one may be gone, or the user has stopped it. For one that is dormant
// nothing changes: it tries again when it is back. tell tells the user
// where they do not see the page, and whether it did; nil when there is no such
// place.
func (s *Store) Fail(ctx context.Context, member uuid.UUID, p Problem, wait time.Duration, tell func(pgx.Tx, Agent) (bool, error)) (bool, error) {
	a, err := s.OfMember(ctx, member)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	p.Told = a.Problem != nil && a.Problem.Told
	now, again := s.clock.Now(), a.Awake
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Nobody is stopped or taken out of a room meanwhile.
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		stands, err := rooms.Stand(ctx, tx, member)
		if err != nil {
			return err
		}
		if stands[member].Dormant {
			return nil
		}
		wakes, err := q.HasWake(ctx, member)
		if err != nil {
			return err
		}
		if stands[member].Out || !wakes {
			again = false
			return q.DropWake(ctx, member)
		}
		if again && !p.Told && tell != nil {
			if p.Told, err = tell(tx, a); err != nil {
				return err
			}
		}
		raw, err := json.Marshal(p)
		if err != nil {
			return err
		}
		if err := q.SetProblem(ctx, dbq.SetProblemParams{MemberID: member, Problem: raw}); err != nil {
			return err
		}
		if again {
			return q.DelayWake(ctx, dbq.DelayWakeParams{MemberID: member, DueAt: now.Add(wait)})
		}
		return q.DropWake(ctx, member)
	})
	if err != nil {
		return true, fmt.Errorf("write down the problem of agent %s: %w", a.ID, err)
	}
	s.bell.Ring()
	return again, nil
}
