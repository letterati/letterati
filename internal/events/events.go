// Package events records what happens, once each, and delivers it. A message
// is an event like any other.
package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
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
	KindJoined  = "joined"  // Member, by whoever brought them in
	KindRemoved = "removed" // Member, by the user
	KindRenamed = "renamed" // Renamed
	KindStopped = "stopped" // Stopped
	KindPass    = "pass"    // Pass
	KindCommand = "command" // Command, by the agent that started it
	KindTurn    = "turn"    // Turn, by the coding agent
	// KindReminder is a Reminder, by the agent that set it.
	KindReminder = "reminder"
	// KindDaily is a Daily, of the agent. Only the user is told.
	KindDaily = "daily"
	// KindIM is an IM, of the agent. Only that agent is told.
	KindIM = "im"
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
	// To are the members it is for, where it names any. Whom it wakes goes by
	// that, and never by what the text says.
	To []uuid.UUID `json:"to,omitempty"`
	// Turn is what a coding agent did before it said this, at the end of a turn.
	Turn *Turn `json:"turn,omitempty"`
	// Via is where the user wrote it, or where it is sent as well when an agent
	// said it; nil for the web alone.
	Via *Via `json:"via,omitempty"`
}

// Via is a messaging platform. Its name is kept along with what was said, since
// nobody there may know it any more.
type Via struct {
	Platform string `json:"platform"`
	Name     string `json:"name"`
}

// Turn is what a coding agent did until it rested, in brief and as it was when
// it did, so that a request to a model stays the same. It is an event of its own
// where the coding agent had no last word, and an agent is there to be told. The
// words are in internal/prompt; what the machine said is cleaned and cut.
type Turn struct {
	// ID is the beginning of the turn's own; empty when it did not begin.
	ID string `json:"id,omitempty"`
	// State is one of internal/codingagent/driver's, or TurnUnbegun.
	State string `json:"state"`
	// Problem is why it failed, or did not begin: one of the kinds in
	// internal/codingagent and its driver. Detail is what the vendor or the
	// machine said.
	Problem string `json:"problem,omitempty"`
	Detail  string `json:"detail,omitempty"`
	TookMS  int64  `json:"took_ms,omitempty"`
	// Commands is how many it ran, and Failed how many of these failed.
	Commands int `json:"commands,omitempty"`
	Failed   int `json:"failed,omitempty"`
	// Files are the first it changed, and More how many there are besides.
	Files []TurnFile `json:"files,omitempty"`
	More  int        `json:"more,omitempty"`
}

// TurnFile is a file that was changed, by its path from the directory the coding
// agent works in where it is within that.
type TurnFile struct {
	Path string `json:"path"`
	// Kind is create, change or delete.
	Kind    string `json:"kind"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

// TurnUnbegun means that the coding agent could not even begin.
const TurnUnbegun = "unbegun"

// Member is who came into a room or went out of it.
type Member struct {
	Member uuid.UUID `json:"member"`
}

// Renamed is what a room is about from then on.
type Renamed struct {
	Topic string `json:"topic"`
}

// Stopped says that nobody wakes in a room until the user speaks there again.
type Stopped struct{}

// Pass is what an agent tells itself from one of its conversations in another.
// It is an event of the room, whichever way it goes.
type Pass struct {
	Text string `json:"text"`
	// ToMain means that it goes from the room to the main conversation. It is
	// left out when it does not, and the queries ask whether it is there.
	ToMain bool `json:"to_main,omitempty"`
	// Topic is what the room was called then, so that a request stays the same
	// when it is renamed.
	Topic string `json:"topic"`
}

// Command is how a command of an agent's ended in a Space, after the call that
// started it was answered. Only that agent is told. What the machine said is
// cleaned and cut before it gets here; the words are in internal/prompt.
type Command struct {
	ID string `json:"id"`
	// Space is what the Space was called.
	Space string `json:"space"`
	// Command is its beginning.
	Command string `json:"command,omitempty"`
	// State is one of internal/space's, or one of the two below.
	State    string `json:"state"`
	ExitCode int    `json:"exit_code,omitempty"`
	// Reason is why it did not run, or why nobody saw it end, where the
	// machine says.
	Reason string `json:"reason,omitempty"`
	TookMS int64  `json:"took_ms,omitempty"`
	// Output is the end of what it printed, which is all of it unless Cut is
	// set. Size is how much that was, in bytes, and Path the file in the Space
	// that has it.
	Output string `json:"output,omitempty"`
	Size   int64  `json:"size,omitempty"`
	Path   string `json:"path,omitempty"`
	Cut    bool   `json:"cut,omitempty"`
	// Room is what the room was called that the command was started in, when
	// the agent is told elsewhere: it is not there any more.
	Room string `json:"room,omitempty"`
}

const (
	// CommandUnknown means that the machine knows nothing of the command.
	CommandUnknown = "unknown"
	// CommandGone means that the agent does not have the Space any more.
	CommandGone = "gone"
)

// Reminder is something an agent wanted to be woken for, at the time it chose.
// Only that agent is told, and the event happened when it was due.
type Reminder struct {
	// Number is what the agent calls it by.
	Number int32 `json:"number"`
	// Preset means that it is the one every agent has from the core.
	Preset bool      `json:"preset,omitempty"`
	Text   string    `json:"text"`
	SetAt  time.Time `json:"set_at"`
	// Repeat is one of internal/reminders', and Until the last day it may come,
	// as 2027-01-31; both may be empty.
	Repeat string `json:"repeat,omitempty"`
	Until  string `json:"until,omitempty"`
	// Next is when it comes again. One that repeats and has none came for the
	// last time.
	Next time.Time `json:"next,omitzero"`
	// Zone is the one it stays with; empty when it goes by the user's.
	Zone string `json:"zone,omitempty"`
	// LateMS is how long after its time it comes, where the core was away then.
	LateMS int64 `json:"late_ms,omitempty"`
	// Room is what the room was called that it was set in, when the agent is
	// told elsewhere: it is not there any more, or the room is archived.
	Room string `json:"room,omitempty"`
}

// Daily says that an agent wakes by itself once a day from now on.
type Daily struct {
	// First is when it does for the first time.
	First time.Time `json:"first"`
}

// IM tells an agent what became of its account on a messaging platform, or of
// something it said that was sent there.
type IM struct {
	// What is one of the constants below.
	What string `json:"what"`
	Via  Via    `json:"via"`
	// Bot is what the agent's account is called there, and User the user's.
	Bot  string `json:"bot,omitempty"`
	User string `json:"user,omitempty"`
	// Unsent is how much of what the agent said was still to be sent, and now
	// is not.
	Unsent int `json:"unsent,omitempty"`
	// Text is the beginning of what did not arrive, and Reason why: one of those
	// in internal/im. Detail is what the platform said.
	Text   string `json:"text,omitempty"`
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
}

const (
	IMConnected    = "connected"
	IMPaired       = "paired"
	IMUnpaired     = "unpaired"
	IMDisconnected = "disconnected"
	IMNotArrived   = "not_arrived"
)

// Nap tells an agent that nobody has said anything for a while, so that it may
// look back. It belongs to no conversation, and no page is told of it.
type Nap struct {
	// Text is what the agent is told, kept so that a request stays the same
	// when the core words it otherwise one day.
	Text string `json:"text"`
}

// Clean leaves out what Postgres cannot keep, and the space around it.
func Clean(s string) string {
	return strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), ""))
}

// Zone is a zone's name, or nothing when there is no such zone.
func Zone(tz string) string {
	if _, err := time.LoadLocation(tz); err != nil {
		return ""
	}
	return tz
}

// Event is something that happened.
type Event struct {
	ID   int64
	Kind string
	// Conversation is Nil for what happened in none.
	Conversation uuid.UUID
	// Author is the person or the coding agent who did it; Nil when nobody
	// did.
	Author uuid.UUID
	// ByUser is told by After and Before only.
	ByUser  bool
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

// Members are those the payload speaks of.
func (e Event) Members() ([]uuid.UUID, error) {
	switch e.Kind {
	case KindMessage:
		var m Message
		err := e.Decode(&m)
		return m.To, err
	case KindJoined, KindRemoved:
		var m Member
		err := e.Decode(&m)
		return []uuid.UUID{m.Member}, err
	}
	return nil, nil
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

// Deliver puts an event into a member's inbox, where it waits for the next
// reason to wake.
func Deliver(ctx context.Context, tx pgx.Tx, event int64, member uuid.UUID) error {
	return deliver(ctx, tx, event, member, false)
}

func deliver(ctx context.Context, tx pgx.Tx, event int64, member uuid.UUID, wakes bool) error {
	if err := dbq.New(tx).Deliver(ctx, dbq.DeliverParams{EventID: event, MemberID: member, Wakes: wakes}); err != nil {
		return fmt.Errorf("deliver event %d: %w", event, err)
	}
	return nil
}

// Hold puts an event into the inbox of a member that has to wake for it, but
// cannot yet: its room is stopped. Resume wakes it.
func Hold(ctx context.Context, tx pgx.Tx, event int64, member uuid.UUID) error {
	return deliver(ctx, tx, event, member, true)
}

// Resume wakes those in a conversation that Hold kept something for. The user
// has just said something there, and whoever that is for goes first.
func Resume(ctx context.Context, tx pgx.Tx, conversation uuid.UUID, now time.Time) error {
	if err := dbq.New(tx).WakeForHeld(ctx, dbq.WakeForHeldParams{ConversationID: conversation, DueAt: now.Add(maxWait), Now: now}); err != nil {
		return fmt.Errorf("schedule the wakes of a room that goes on: %w", err)
	}
	return nil
}

// Wake delivers an event and wakes the member at a time, or with a wake that
// comes before it.
func Wake(ctx context.Context, tx pgx.Tx, event int64, member uuid.UUID, now, at time.Time) error {
	if err := deliver(ctx, tx, event, member, true); err != nil {
		return err
	}
	if err := dbq.New(tx).BringWake(ctx, dbq.BringWakeParams{MemberID: member, DueAt: at, Now: now}); err != nil {
		return fmt.Errorf("schedule a wake: %w", err)
	}
	return nil
}

// People rarely say all they have to say in one message. An agent wakes
// when they have been quiet for a moment, but does not wait for ever.
const (
	quiet   = 3 * time.Second
	maxWait = 15 * time.Second
	// turn parts the wakes of those who take turns, so that they are due in
	// order.
	turn = time.Millisecond
)

// WakeWhenQuiet delivers what the user said, and wakes the member when nothing
// more has come for a moment. Of several, each has a place in the order.
func WakeWhenQuiet(ctx context.Context, tx pgx.Tx, event int64, member uuid.UUID, now time.Time, place int) error {
	if err := deliver(ctx, tx, event, member, true); err != nil {
		return err
	}
	after := time.Duration(place) * turn
	if err := dbq.New(tx).ScheduleWake(ctx, dbq.ScheduleWakeParams{
		MemberID: member, DueAt: now.Add(quiet + after), Now: now, MaxWaitSecs: (maxWait + after).Seconds(),
	}); err != nil {
		return fmt.Errorf("schedule a wake: %w", err)
	}
	return nil
}

// After lists the first events behind one, of all conversations, in order. Like
// Before it is for the user, who is not told of an agent's commands,
// reminders and messaging accounts.
func After(ctx context.Context, db dbq.DBTX, id int64, most int) ([]Event, error) {
	rows, err := dbq.New(db).EventsAfter(ctx, dbq.EventsAfterParams{After: id, Most: int32(most)}) //nolint:gosec // a page
	if err != nil {
		return nil, fmt.Errorf("events after %d: %w", id, err)
	}
	out := make([]Event, len(rows))
	for i, r := range rows {
		out[i] = FromRow(r.Event, r.Author)
		out[i].ByUser = r.ByUser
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
		e := FromRow(r.Event, r.Author)
		e.ByUser = r.ByUser
		out[len(rows)-1-i] = e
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
