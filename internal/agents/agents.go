// Package agents keeps who there is: the user and the agents. An agent is
// made with the first letter to it.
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
	"github.com/letterati/letterati/internal/prompt"
)

var (
	// ErrInvalid means that a letter lacks a name or is far too long.
	ErrInvalid = errors.New("a letter needs a name, and has its limits")
	// ErrExists means that the letter has been read, or is being read.
	ErrExists = errors.New("the agent has its first letter already")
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
}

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
	// About is who the agent is.
	About    string
	Language string
	TZ       string
}

func (f *First) clean() error {
	for _, s := range []*string{&f.To, &f.Sign, &f.Place, &f.Text, &f.About} {
		*s = strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(*s, "\x00", ""), ""))
	}
	for _, s := range []string{f.To, f.Sign, f.Place} {
		if utf8.RuneCountInString(s) > maxName || strings.ContainsAny(s, "\r\n") {
			return ErrInvalid
		}
	}
	if _, err := time.LoadLocation(f.TZ); err != nil {
		f.TZ = ""
	}
	if f.To == "" || utf8.RuneCountInString(f.Text)+utf8.RuneCountInString(f.About) > maxText || !slices.Contains(prompt.Languages, f.Language) {
		return ErrInvalid
	}
	return nil
}

// Write makes an agent and sends it its first letter, which wakes it. A
// letter that no model could be reached for is not read yet: writing again
// replaces it.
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
		user, err := q.PutUser(ctx, dbq.PutUserParams{ID: uuid.New(), Name: f.Sign, Now: now})
		if err != nil {
			return err
		}
		if len(have) == 0 {
			return s.create(ctx, tx, f, user, now)
		}
		if have[0].Awake || have[0].Problem == nil {
			return ErrExists
		}
		return s.rewrite(ctx, tx, f, have[0], now)
	})
	if errors.Is(err, ErrExists) {
		return err
	}
	if err != nil {
		return fmt.Errorf("write a first letter: %w", err)
	}
	s.bell.Ring()
	return nil
}

func (s *Store) create(ctx context.Context, tx pgx.Tx, f First, user uuid.UUID, now time.Time) error {
	q, agent, conversation, author, member := dbq.New(tx), uuid.New(), uuid.New(), uuid.New(), uuid.New()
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

// rewrite replaces a letter nobody has read. What the core did to show it to
// a model is no experience of the agent's, so it goes.
func (s *Store) rewrite(ctx context.Context, tx pgx.Tx, f First, a Agent, now time.Time) error {
	q := dbq.New(tx)
	payload, err := json.Marshal(f.Letter)
	if err != nil {
		return err
	}
	for _, step := range []func() error{
		func() error { return q.ForgetItems(ctx, a.ID) },
		func() error { return q.ForgetTimeline(ctx, a.ID) },
		func() error { return q.ForgetContexts(ctx, a.Member) },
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
	rows, err := dbq.New(db).ListAgents(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the agents: %w", err)
	}
	out := make([]Agent, len(rows))
	for i, r := range rows {
		if out[i], err = fromRow(r.Person, r.Agent, r.MemberID); err != nil {
			return nil, err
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
// while. One that has never been awake is left alone: whoever wrote to it
// has the letter back, and sends it again.
func (s *Store) Fail(ctx context.Context, member uuid.UUID, p Problem, wait time.Duration) error {
	a, err := s.OfMember(ctx, member)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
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
		return fmt.Errorf("write down the problem of agent %s: %w", a.ID, err)
	}
	s.bell.Ring()
	return nil
}
