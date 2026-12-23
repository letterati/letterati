// Package events records what happens, once each, and delivers it. A message
// is an event like any other.
package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
)

// Kinds, with the type of their payload.
const (
	KindLetter  = "letter"  // Letter
	KindMessage = "message" // Message
	KindNap     = "nap"     // Nap
)

// Letter is the first thing an agent ever hears: what the user wrote to
// wake it.
type Letter struct {
	To string `json:"to"`
	// Text may be empty: one can be woken without a word.
	Text  string `json:"text,omitempty"`
	Sign  string `json:"sign,omitempty"`
	Place string `json:"place,omitempty"`
}

// Message is something said in a conversation.
type Message struct {
	Text string `json:"text"`
}

// Nap tells an agent that nobody has said anything for a while, so that it may
// look back. It belongs to no conversation, and no page is told of it.
type Nap struct {
	// Text is what the agent is told, kept so that a request stays the same
	// when the core words it otherwise one day.
	Text string `json:"text"`
}

// Event is something that happened.
type Event struct {
	ID   int64
	Kind string
	// Conversation is Nil for what happened in none.
	Conversation uuid.UUID
	// Author is the person who did it; Nil when nobody did.
	Author  uuid.UUID
	Payload json.RawMessage
	// RequestID is what whoever did it called it.
	RequestID string
	At        time.Time
	// TZ is the zone it happened in; empty when that is unknown.
	TZ string
}

// Decode reads the payload into the type of the event's kind.
func (e Event) Decode(v any) error {
	if err := json.Unmarshal(e.Payload, v); err != nil {
		return fmt.Errorf("event %d: %w", e.ID, err)
	}
	return nil
}

// New is an event to record.
type New struct {
	// RequestID makes it count once.
	RequestID string
	Kind      string
	// Conversation is Nil for what happens in none.
	Conversation uuid.UUID
	// Author is the member who did it; Nil when nobody did.
	Author  uuid.UUID
	Payload any
	At      time.Time
	TZ      string
}

// Record records an event. It reports false when its request id is known:
// then nothing happened.
func Record(ctx context.Context, tx pgx.Tx, n New) (int64, bool, error) {
	payload, err := json.Marshal(n.Payload)
	if err != nil {
		return 0, false, err
	}
	if err := dbq.New(tx).LockInstallation(ctx); err != nil {
		return 0, false, fmt.Errorf("record event %s: %w", n.RequestID, err)
	}
	id, err := dbq.New(tx).InsertEvent(ctx, dbq.InsertEventParams{
		RequestID: n.RequestID, Kind: n.Kind, ConversationID: some(n.Conversation), AuthorID: some(n.Author),
		Payload: payload, OccurredAt: n.At, Tz: n.TZ,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("record event %s: %w", n.RequestID, err)
	}
	return id, true, nil
}

func some(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// People rarely say all they have to say in one message. An agent wakes
// when they have been quiet for a moment, but does not wait for ever.
const (
	quiet   = 3 * time.Second
	maxWait = 15 * time.Second
)

// Deliver puts an event into an agent's inbox and wakes the agent: at once,
// or when nothing more has come for a moment.
func Deliver(ctx context.Context, tx pgx.Tx, event int64, member uuid.UUID, now time.Time, atOnce bool) error {
	q, wait := dbq.New(tx), quiet
	if atOnce {
		wait = 0
	}
	if err := q.Deliver(ctx, dbq.DeliverParams{EventID: event, MemberID: member, Wakes: true}); err != nil {
		return fmt.Errorf("deliver event %d: %w", event, err)
	}
	if err := q.ScheduleWake(ctx, dbq.ScheduleWakeParams{MemberID: member, DueAt: now.Add(wait), Now: now, MaxWaitSecs: maxWait.Seconds()}); err != nil {
		return fmt.Errorf("schedule a wake: %w", err)
	}
	return nil
}

// After lists the first events behind one, of all conversations, in order.
func After(ctx context.Context, db dbq.DBTX, id int64, most int) ([]Event, error) {
	rows, err := dbq.New(db).EventsAfter(ctx, dbq.EventsAfterParams{After: id, Most: int32(most)}) //nolint:gosec // a page
	if err != nil {
		return nil, fmt.Errorf("events after %d: %w", id, err)
	}
	out := make([]Event, len(rows))
	for i, r := range rows {
		out[i] = FromRow(r.Event, r.Author)
	}
	return out, nil
}

// Before lists the last events of a conversation before one of them, in
// order, and whether there are more before those. An id of 0 is the end of the
// conversation.
func Before(ctx context.Context, db dbq.DBTX, conversation uuid.UUID, id int64, most int) ([]Event, bool, error) {
	rows, err := dbq.New(db).EventsBefore(ctx, dbq.EventsBeforeParams{ConversationID: &conversation, Before: id, Most: int32(most) + 1}) //nolint:gosec // a page
	if err != nil {
		return nil, false, fmt.Errorf("events of conversation %s: %w", conversation, err)
	}
	more := len(rows) > most
	rows = rows[:min(len(rows), most)]
	out := make([]Event, len(rows))
	for i, r := range rows {
		out[len(rows)-1-i] = FromRow(r.Event, r.Author)
	}
	return out, more, nil
}

// FromRow is an event as stored, with the person who did it.
func FromRow(r dbq.Event, author *uuid.UUID) Event {
	e := Event{ID: r.ID, Kind: r.Kind, RequestID: r.RequestID, Payload: r.Payload, At: r.OccurredAt, TZ: r.Tz}
	if r.ConversationID != nil {
		e.Conversation = *r.ConversationID
	}
	if author != nil {
		e.Author = *author
	}
	return e
}
