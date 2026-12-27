// Package command answers `letterati`, the command that agents and their programs
// have in a Space. It finds out who calls, and hands what a subcommand asks for to
// whoever does it (Handle). The command itself is in internal/space/daemon.
//
// Who calls is what the command says: a handle or a name, which the environment of
// every command of an agent's has. That tells the agents on one machine apart and
// does not shut them off from each other: they are the same user there, so that no
// secret could be kept from one of them. What counts is that an agent is only ever
// taken for one that may use this Space, and that the Space is the one the
// connection leads to, whatever is said.
package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/space"
)

// Options configures Commands.
type Options struct {
	Pool   *pgxpool.Pool
	Clock  clock.Clock
	Bell   *bell.Bell
	Spaces *space.Manager
}

// Commands knows who does what.
type Commands struct {
	Options
	handlers map[string]Handler
}

// New returns what answers the commands of these Spaces.
func New(o Options) *Commands {
	c := &Commands{Options: o, handlers: map[string]Handler{}}
	o.Spaces.OnAsked(c.asked)
	o.Spaces.OnEvent(c.take)
	return c
}

// Handler does what a subcommand asks for. The arguments are what the subcommand
// made of its own, and not to be trusted. An error means that nobody knows whether
// it was done; it is logged, and must hold nothing of what was said.
type Handler func(ctx context.Context, by Caller, arguments json.RawMessage) (space.Answer, error)

// Handle says who does what a subcommand asks for. All of them are named before the
// Spaces are connected.
func (c *Commands) Handle(subcommand string, h Handler) { c.handlers[subcommand] = h }

// Caller is the agent that calls, or that a program calls for.
type Caller struct {
	Agent uuid.UUID
	// Space is where it calls from. The agent had it when this was looked up; what
	// must not be done without it looks again, as space.Agent does.
	Space uuid.UUID
	// Conversation is where the program was started, or the main one, and Member the
	// agent there.
	Conversation, Member uuid.UUID
	// started is the agent as a member where the program was started, even when that
	// room is archived.
	started uuid.UUID
	// called is what the Space is called.
	called string
	// Language is the one the agent reads.
	Language string
	// parting says that the user has said goodbye to it, and dormant that it is paused, or
	// that they have parted.
	parting, dormant bool
	// within says that the program was started in Conversation, and that it said so.
	within bool
}

func (c *Commands) asked(ctx context.Context, a space.Asked) (space.Answer, error) {
	by, why, err := who(ctx, c.Pool, a.Space, a.Agent, a.Conversation)
	if err != nil {
		return space.Answer{}, err
	}
	if why != "" {
		return space.Answer{Text: why, Failed: true}, nil
	}
	h := c.handlers[a.Command]
	if h == nil {
		return space.Answer{Text: prompt.Voice{Language: by.Language}.Asked("asked_what", a.Command), Failed: true}, nil
	}
	return h(ctx, by, a.Arguments)
}

// who finds out who calls from a Space, by what the command says of the agent and
// the conversation; either may be empty. Where nobody is to be taken for the caller
// why says so, in words for whoever reads what the command prints. It never tells
// who else has the Space.
func who(ctx context.Context, db dbq.DBTX, in uuid.UUID, agent, conversation string) (by Caller, why string, err error) {
	q := dbq.New(db)
	have, err := q.AgentsIn(ctx, in)
	if err != nil {
		return Caller{}, "", fmt.Errorf("who has Space %s: %w", in, err)
	}
	agent = strings.TrimSpace(agent)
	// Whoever reads it is one of those here, or a program of theirs.
	language := prompt.Languages[0]
	if len(have) > 0 {
		language = have[0].Language
	}
	refuse := func(name string) (Caller, string, error) {
		return Caller{}, prompt.Voice{Language: language}.Asked(name, agent), nil
	}
	if len(have) == 0 {
		return refuse("asked_nobody")
	}
	if agent != "" {
		all := have
		have = named(all, func(a dbq.AgentsInRow) string { return a.Handle }, agent)
		if len(have) == 0 {
			have = named(all, func(a dbq.AgentsInRow) string { return a.Name }, agent)
		}
	}
	switch {
	case len(have) == 0:
		return refuse("asked_stranger")
	case len(have) > 1 && agent == "":
		return refuse("asked_which")
	case len(have) > 1: // named before names had to be unique
		return refuse("asked_namesakes")
	}
	one := have[0]
	by = Caller{Agent: one.ID, Space: in, Conversation: one.MainConversationID, Language: one.Language, called: one.Space, parting: one.Parting, dormant: one.Dormant}
	if conversation != "" {
		id, err := uuid.Parse(conversation)
		if err != nil {
			return refuse("asked_outside")
		}
		there, err := q.PresentIn(ctx, dbq.PresentInParams{ConversationID: id, PersonID: one.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse("asked_outside")
		}
		if err != nil {
			return Caller{}, "", fmt.Errorf("look up a member: %w", err)
		}
		by.started = there.MemberID
		if !there.Archived {
			by.Conversation, by.Member, by.within = id, there.MemberID, true
			return by, "", nil
		}
	}
	if by.Member, err = q.MainMember(ctx, one.ID); err != nil {
		return Caller{}, "", fmt.Errorf("the main conversation of agent %s: %w", one.ID, err)
	}
	if by.started == uuid.Nil {
		by.started = by.Member
	}
	return by, "", nil
}

// named are those that are called so by one of their names, letter case aside.
func named(all []dbq.AgentsInRow, called func(dbq.AgentsInRow) string, so string) []dbq.AgentsInRow {
	return slices.DeleteFunc(slices.Clone(all), func(a dbq.AgentsInRow) bool {
		return !strings.EqualFold(strings.TrimSpace(called(a)), so)
	})
}
