package rooms

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
)

// maxSaid is how long one message of a coding agent's may be that it says with
// a tool.
const maxSaid = 20_000

// CodingCall is a coding agent at work in its room: what it does there with one
// call of a tool. It is the counterpart of Call, which is an agent's.
type CodingCall struct {
	// Coding is the coding agent, as coding_agents has it.
	Coding uuid.UUID
	// ID makes what the call does count once, however often it arrives.
	ID  string
	Now time.Time
	// User and Self are the words for the user and for the coding agent itself
	// in what it reads, in its language.
	User, Self string
}

// Say says something in the room while it works. It wakes the agent it names,
// and nobody when it names none; what it says at the end of a turn is told by
// itself (internal/codingagent). A Result that is Refused has no effect.
//
// It holds the installation, so that tx must not hold the coding agent's row
// yet. The texts for what it returns are in internal/prompt, as an agent's
// are: Voice.Room.
func (c CodingCall) Say(ctx context.Context, tx pgx.Tx, text string, to []string) (Result, error) {
	if c.Now.IsZero() {
		return Result{}, errors.New("a coding agent's call has no time")
	}
	p, self, err := c.enter(ctx, tx)
	if err != nil {
		return Result{}, err
	}
	if p.StoppedAt != nil {
		return Result{Say: "coding_say_stopped", Refused: true}, nil
	}
	if text = events.Clean(text); text == "" || utf8.RuneCountInString(text) > maxSaid {
		return Result{Say: "say_empty", Refused: true}, nil
	}
	people, err := p.people(ctx, tx, c.User, c.Self)
	if err != nil {
		return Result{}, err
	}
	named, bad := p.named(pick(people, func(one Person) bool { return one.ID != c.Coding && p.of(one.ID) != uuid.Nil }), to)
	if bad != nil {
		return *bad, nil
	}
	return Result{Say: "coding_said"}, p.said(ctx, tx, self, fmt.Sprintf("say:%s:%s", c.Coding, c.ID), events.Message{Text: text, To: named}, c.Now)
}

// History reads what happened in the room, the latest first and then
// backwards, as Call.History does for an agent.
func (c CodingCall) History(ctx context.Context, tx pgx.Tx, before int64) (Result, error) {
	p, _, err := c.enter(ctx, tx)
	if err != nil {
		return Result{}, err
	}
	called, err := Names(ctx, tx, p.ID, c.Coding, c.User, c.Self)
	if err != nil {
		return Result{}, err
	}
	return history(ctx, tx, p.Conversation, c.Coding, called, before)
}

// enter is the coding agent's room, and which member of it that is.
func (c CodingCall) enter(ctx context.Context, tx pgx.Tx) (place, uuid.UUID, error) {
	row, err := dbq.New(tx).GetCodingAgent(ctx, c.Coding)
	if err != nil {
		return place{}, uuid.Nil, fmt.Errorf("the room of coding agent %s: %w", c.Coding, err)
	}
	p, err := enter(ctx, tx, row.ConversationID)
	return p, row.MemberID, err
}

// said records what a coding agent said, once, and tells it.
func (p place) said(ctx context.Context, tx pgx.Tx, by uuid.UUID, request string, m events.Message, now time.Time) error {
	zone, err := dbq.New(tx).LastZone(ctx)
	if err != nil {
		return err
	}
	id, fresh, err := events.Record(ctx, tx, events.New{
		RequestID: request, Kind: events.KindMessage, Conversation: p.ID, Author: by, Payload: m, At: now, TZ: zone,
	})
	if err != nil || !fresh {
		return err
	}
	return p.tell(ctx, tx, words{event: id, by: by, to: slices.Clone(m.To), at: now})
}
