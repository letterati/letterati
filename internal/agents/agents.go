// Package agents keeps who there is: the user and the agents. An agent is
// made with the first letter to it, and is gone when nobody could read that
// and it is taken back.
package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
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
)

var (
	// ErrInvalid means that a letter lacks a name, that a message has no
	// words, or that either is far too long.
	ErrInvalid = errors.New("it lacks what it needs, or is too long")
	// ErrExists means that the letter has been read, or is being read.
	ErrExists = errors.New("the agent has its first letter already")
	// ErrNobody means that there is no such conversation, or nobody awake
	// in it.
	ErrNobody = errors.New("nobody is there to hear it")
)

const (
	maxName = 60
	maxText = 50_000
)

// Agent is one of the agents.
type Agent struct {
	ID uuid.UUID
	// Member is the agent in its main conversation, Conversation.
	Member, Conversation uuid.UUID
	Name, About          string
	// UserName is what it calls the user; empty when they did not say.
	UserName string
	Language string
	// Hue is the colour it chose; nil until it does.
	Hue *int
	// Awake is false until a model first answered as this agent.
	Awake bool
	// Problem is why it cannot go on; nil when nothing is in its way.
	Problem *Problem

	// These two only List tells. Model is the one it has of its own to talk
	// with; nil when it has the default. Unread is how many messages in
	// Conversation the user has not read.
	Model  *llm.Target
	Unread int
}

// asleep says that nobody has read its letter, nor is reading it: a wake that
// goes on or is still to come has no problem yet.
func (a Agent) asleep() bool { return !a.Awake && a.Problem != nil }

// Problem is why an agent could not go on.
type Problem struct {
	Kind     llm.ErrorKind `json:"kind"`
	Provider string        `json:"provider,omitempty"`
	// Detail is what the provider said.
	Detail string `json:"detail,omitempty"`
}

// Store reads and makes agents.
type Store struct {
	pool  *pgxpool.Pool
	clock clock.Clock
	bell  *bell.Bell
}

// New returns a store. It rings b when something changed.
func New(pool *pgxpool.Pool, c clock.Clock, b *bell.Bell) *Store { return &Store{pool, c, b} }

// First is a first letter, with what goes along with it.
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
}

func (f *First) clean() error {
	for _, s := range []*string{&f.To, &f.Sign, &f.Place, &f.Text, &f.About} {
		*s = clean(*s)
	}
	for _, s := range []string{f.To, f.Sign, f.Place} {
		if utf8.RuneCountInString(s) > maxName || strings.ContainsAny(s, "\r\n") {
			return ErrInvalid
		}
	}
	f.TZ = known(f.TZ)
	if f.Agent == uuid.Nil || f.To == "" || utf8.RuneCountInString(f.Text)+utf8.RuneCountInString(f.About) > maxText || !slices.Contains(prompt.Languages, f.Language) {
		return ErrInvalid
	}
	return nil
}

// clean leaves out what Postgres cannot keep, and the space around it.
func clean(s string) string {
	return strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), ""))
}

// known is the zone, or nothing when it is none.
func known(tz string) string {
	if _, err := time.LoadLocation(tz); err != nil {
		return ""
	}
	return tz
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
		alone := len(have) == 0 || i >= 0 && len(have) == 1
		user, err := q.PutUser(ctx, dbq.PutUserParams{ID: uuid.New(), Name: f.Sign, Alone: alone, Now: now})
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
		return models.SetOwn(ctx, tx, f.Agent, models.Chat, f.Model)
	})
	if err != nil {
		return fmt.Errorf("write a first letter: %w", err)
	}
	s.bell.Ring()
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
		if err := q.LockAgent(ctx, agent); err != nil {
			return err
		}
		if err := forget(ctx, q, have[i]); err != nil {
			return err
		}
		return q.DeleteAgent(ctx, agent)
	})
	if err != nil {
		return fmt.Errorf("take back a first letter: %w", err)
	}
	s.bell.Ring()
	return nil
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
	return events.Deliver(ctx, tx, id, member, now, true)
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
		func() error {
			return q.RewriteEvent(ctx, dbq.RewriteEventParams{RequestID: requestID(a.ID), Payload: payload, OccurredAt: now, Tz: f.TZ})
		},
		func() error {
			return q.ScheduleWake(ctx, dbq.ScheduleWakeParams{MemberID: a.Member, DueAt: now, Now: now})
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
	rows, err := dbq.New(db).ListAgents(ctx, models.Chat)
	if err != nil {
		return nil, fmt.Errorf("list the agents: %w", err)
	}
	out := make([]Agent, len(rows))
	for i, r := range rows {
		if out[i], err = fromRow(r.Person, r.Agent, r.MemberID); err != nil {
			return nil, err
		}
		out[i].Unread = int(r.Unread)
		if r.OwnProvider != nil && r.OwnModel != nil {
			out[i].Model = &llm.Target{Provider: *r.OwnProvider, Model: *r.OwnModel}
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
	a, err := fromRow(r.Person, r.Agent, member)
	a.Conversation = r.ConversationID
	return a, err
}

func fromRow(p dbq.Person, r dbq.Agent, member uuid.UUID) (Agent, error) {
	a := Agent{
		ID: p.ID, Member: member, Conversation: r.MainConversationID, Name: p.Name, About: r.About,
		UserName: r.UserName, Language: r.Language, Awake: r.AwakeAt != nil,
	}
	if r.Hue != nil {
		hue := int(*r.Hue)
		a.Hue = &hue
	}
	if r.Problem != nil {
		if err := json.Unmarshal(r.Problem, &a.Problem); err != nil {
			return Agent{}, fmt.Errorf("the problem of agent %s: %w", p.ID, err)
		}
	}
	return a, nil
}

// Said is something the user says in a conversation.
type Said struct {
	Conversation uuid.UUID
	// ID is the page's own for it. It counts once, however often it comes.
	ID   uuid.UUID
	Text string
	TZ   string
}

// UserRequest is the request id of what the user said, before the page's own.
const UserRequest = "user:"

// Say records what the user says and delivers it to the agents there. One
// that failed tries again with it.
func (s *Store) Say(ctx context.Context, m Said) error {
	m.Text, m.TZ = clean(m.Text), known(m.TZ)
	if m.Text == "" || utf8.RuneCountInString(m.Text) > maxText {
		return ErrInvalid
	}
	now := s.clock.Now()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		members, err := dbq.New(tx).MembersOf(ctx, m.Conversation)
		if err != nil {
			return err
		}
		var author uuid.UUID
		var to []uuid.UUID
		for _, one := range members {
			switch {
			case one.Kind == "user":
				author = one.ID
			case one.Awake:
				to = append(to, one.ID)
			}
		}
		if author == uuid.Nil || len(to) == 0 {
			return ErrNobody
		}
		id, fresh, err := events.Record(ctx, tx, events.New{
			RequestID: UserRequest + m.ID.String(), Kind: events.KindMessage, Conversation: m.Conversation, Author: author,
			Payload: events.Message{Text: m.Text}, At: now, TZ: m.TZ,
		})
		if err != nil || !fresh {
			return err
		}
		if _, err := dbq.New(tx).MarkRead(ctx, dbq.MarkReadParams{EventID: id, ConversationID: &m.Conversation}); err != nil {
			return err
		}
		for _, member := range to {
			if err := events.Deliver(ctx, tx, id, member, now, false); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, ErrNobody) {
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

// SetLanguage makes the agents' instructions follow the Web UI's language.
func (s *Store) SetLanguage(ctx context.Context, language string) error {
	if !slices.Contains(prompt.Languages, language) {
		return ErrInvalid
	}
	if _, err := dbq.New(s.pool).SetLanguage(ctx, language); err != nil {
		return fmt.Errorf("set the language: %w", err)
	}
	return nil
}

// Fail writes down why an agent cannot go on, and wakes it again after a
// while. It reports whether it does: one that has never been awake is left
// alone, since whoever wrote to it has the letter back, and sends it again;
// and one may be gone.
func (s *Store) Fail(ctx context.Context, member uuid.UUID, p Problem, wait time.Duration) (bool, error) {
	a, err := s.OfMember(ctx, member)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return true, err
	}
	now := s.clock.Now()
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.SetProblem(ctx, dbq.SetProblemParams{PersonID: a.ID, Problem: raw}); err != nil {
			return err
		}
		if a.Awake {
			return q.DelayWake(ctx, dbq.DelayWakeParams{MemberID: member, DueAt: now.Add(wait), Now: now})
		}
		return q.DropWake(ctx, member)
	})
	if err != nil {
		return true, fmt.Errorf("write down the problem of agent %s: %w", a.ID, err)
	}
	s.bell.Ring()
	return a.Awake, nil
}
