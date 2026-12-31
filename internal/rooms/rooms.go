// Package rooms is about who is in a conversation, and who wakes for what is
// said there. A room is a conversation that is no agent's main one: the user
// is in it with one agent or several, or with a coding agent, and then with one
// agent at most.
//
// A private chat is between an agent and somebody who is not the user, and has rules
// of its own (private.go). So has a group on a messaging platform, where several agents may
// be and any number of people (groups.go).
//
// Whatever changes a room, or is said anywhere, is one transaction that holds
// the installation (dbq.LockInstallation), so that these happen one after
// another. An agent's own doings are in calls.go, the user's in user.go.
package rooms

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
)

var (
	// ErrInvalid means that something has no words, or far too many, or too many
	// files.
	ErrInvalid = errors.New("it lacks what it needs, or is too long")
	// ErrNobody means that there is no such conversation, or nobody awake
	// in it, or none of those it was meant for.
	ErrNobody = errors.New("nobody is there to hear it")
	// ErrFiles means that a file that was to go along is not there: it was cleared
	// away because nobody sent it for a day, or it is part of another message.
	ErrFiles = errors.New("a file is not there to be sent")
)

const (
	// MaxTopic is how long a topic may be, in characters.
	MaxTopic = 80
	// MaxName is how long a name may be.
	MaxName = 60
	// maxText is how long one message of the user's may be.
	maxText = 50_000
	// fromText is how much of the first message a room the user opens is
	// called by.
	fromText = 40
)

// Agents that wake each other go on without a pause for as many messages, and
// then more and more slowly, until the user says something. They may well have
// something to settle; but nobody may be there to read it, and it costs.
//
// Beside a coding agent there is more to say before anything is done: each turn
// of its work takes two messages at least.
const (
	Free       = 6
	FreeCoding = 20
	FirstPause = 30 * time.Second
	LastPause  = time.Hour
)

// pause is how long whoever is named waits, when agents have said as much
// since the user last did, and as many of that are free.
func pause(words, free int) time.Duration {
	wait := LastPause
	if n := words - free - 1; n < 0 {
		wait = 0
	} else if n < 7 { // 30 s doubled seven times is more than an hour
		wait = min(wait, FirstPause<<n)
	}
	return wait
}

// mayMeet says who may be in a room together: the user, with one agent or more,
// all of them awake, or with one coding agent and at most one agent.
func mayMeet(people []Person) bool {
	users, agents, coding := 0, 0, 0
	for _, p := range people {
		switch {
		case p.User:
			users++
		case p.Coding:
			coding++
		default:
			agents++
		}
	}
	return users == 1 && (coding == 0 && agents > 0 || coding == 1 && agents <= 1)
}

// place is a conversation with everybody who is or was in it.
type place struct {
	dbq.Conversation
	main bool
	// private is a private chat, and shut one where the external person may not talk with the
	// agent now. group is a group on a messaging platform.
	private, shut, group bool
	members              []dbq.MembersOfRow
}

// outside says that people from outside are in the conversation. It has rules of its own
// then, and is none of the rooms that the user and the agents open and change.
func (p place) outside() bool { return p.private || p.group }

// enter reads a conversation and holds it as it is, until the transaction
// ends. It returns ErrNobody when there is none.
func enter(ctx context.Context, tx pgx.Tx, id uuid.UUID) (place, error) {
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return place{}, err
	}
	c, err := q.GetConversation(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return place{}, ErrNobody
	}
	if err != nil {
		return place{}, fmt.Errorf("read conversation %s: %w", id, err)
	}
	p := place{Conversation: c.Conversation, main: c.Main, private: c.Outside == events.OutsidePrivate, group: c.Outside == events.OutsideGroup, shut: c.Shut}
	p.members, err = members(ctx, tx, id)
	return p, err
}

func members(ctx context.Context, q dbq.DBTX, in ...uuid.UUID) ([]dbq.MembersOfRow, error) {
	rows, err := dbq.New(q).MembersOf(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("who is in %v: %w", in, err)
	}
	return rows, nil
}

func pick(people []Person, want func(Person) bool) []Person {
	return slices.DeleteFunc(slices.Clone(people), func(p Person) bool { return !want(p) })
}

// open makes a room with somebody in it, where the user speaks to one of them at
// first, by their own id; Nil leaves that to who comes first. It reports false when
// there is a room with that id already.
func open(ctx context.Context, tx pgx.Tx, id uuid.UUID, topic string, from *uuid.UUID, people []Person, to uuid.UUID, now time.Time) (place, bool, error) {
	if n, err := dbq.New(tx).OpenRoom(ctx, dbq.OpenRoomParams{ID: id, Topic: topic, Now: now, OpenedFrom: from}); err != nil || n == 0 {
		return place{}, false, err
	}
	if !mayMeet(people) {
		return place{}, false, ErrNobody
	}
	p := place{Conversation: dbq.Conversation{ID: id, Topic: topic, CreatedAt: now, OpenedFrom: from}}
	for _, one := range people {
		if _, err := p.bring(ctx, tx, one, now); err != nil {
			return place{}, false, err
		}
	}
	if one := p.of(to); one != uuid.Nil {
		return p, true, p.speakTo(ctx, tx, one)
	}
	return p, true, nil
}

// The kinds of members.
const (
	kindUser   = "user"
	kindAgent  = "agent"
	kindCoding = "coding"
	// kindExternal is somebody who is not the user, in a private chat or a group.
	kindExternal = "external"
)

// agents are those present that can hear something, in the order they first
// came.
func (p place) agents() []uuid.UUID {
	var out []uuid.UUID
	for _, m := range p.members {
		if m.Present && m.Awake && m.Kind == kindAgent {
			out = append(out, m.ID)
		}
	}
	return out
}

// coding is the coding agent there, which may not hear anything any more; nil
// when there is none.
func (p place) coding() *dbq.MembersOfRow {
	for i, m := range p.members {
		if m.Present && m.Kind == kindCoding {
			return &p.members[i]
		}
	}
	return nil
}

// noCoding is why no coding agent can come into the room, as the text that says so
// to an agent; empty when one can.
func (p place) noCoding() string {
	people := []Person{{Coding: true}}
	for _, m := range p.members {
		if m.Present {
			people = append(people, Person{User: m.Kind == kindUser, Coding: m.Kind == kindCoding})
		}
	}
	switch {
	case p.ArchivedAt != nil:
		return "room_coding_archived"
	case p.coding() != nil:
		return "room_coding_there"
	case !mayMeet(people):
		return "room_coding_full"
	}
	return ""
}

// away says that somebody hears nothing now: an agent that is dormant or that the
// user has said goodbye to, or a coding agent whose Space is deleted.
func away(m dbq.MembersOfRow) bool { return m.Dormant || !m.Awake }

// others are those present the user can speak to, in the order they first came. People
// from outside are none of them.
func (p place) others() []*dbq.MembersOfRow {
	var out []*dbq.MembersOfRow
	for i, m := range p.members {
		if m.Present && m.Kind != kindUser && m.Kind != kindExternal {
			out = append(out, &p.members[i])
		}
	}
	return out
}

// recipient is whom the user speaks to when they name nobody: the one they chose.
// Where that one is not there or is away, it is whoever came first of those who are
// not; and where all are away, it stays who it was, so that what is said waits for
// them. In a main conversation and in a private chat it is the agent. It is nil only where nobody is.
func (p place) recipient() *dbq.MembersOfRow {
	others := p.others()
	chosen := slices.IndexFunc(others, func(m *dbq.MembersOfRow) bool { return p.RecipientID != nil && m.ID == *p.RecipientID })
	if chosen >= 0 && !away(*others[chosen]) {
		return others[chosen]
	}
	if i := slices.IndexFunc(others, func(m *dbq.MembersOfRow) bool { return !away(*m) }); i >= 0 {
		return others[i]
	}
	if chosen >= 0 {
		return others[chosen]
	}
	if len(others) > 0 {
		return others[0]
	}
	return nil
}

// settle writes down whom the user speaks to, after somebody came, went, or could
// or could not hear anything any more. Whoever took over stays when the other one is
// back: the user has seen the change, and may have said something since.
func (p *place) settle(ctx context.Context, tx pgx.Tx) error {
	one := p.recipient()
	if p.main || p.private || one == nil {
		return nil
	}
	return p.speakTo(ctx, tx, one.ID)
}

func (p *place) speakTo(ctx context.Context, tx pgx.Tx, member uuid.UUID) error {
	if p.RecipientID != nil && *p.RecipientID == member {
		return nil
	}
	if err := dbq.New(tx).SetRecipient(ctx, dbq.SetRecipientParams{ID: p.ID, RecipientID: member}); err != nil {
		return fmt.Errorf("whom the user speaks to in %s: %w", p.ID, err)
	}
	p.RecipientID = &member
	return nil
}

// Settle does so in every room an agent is in. Whoever changes whether that agent
// hears anything calls it afterwards, in the same transaction.
func Settle(ctx context.Context, tx pgx.Tx, agent uuid.UUID) error {
	all, err := dbq.New(tx).AllPlacesOf(ctx, agent)
	if err != nil {
		return fmt.Errorf("where agent %s is: %w", agent, err)
	}
	for _, one := range all {
		p, err := enter(ctx, tx, one.ConversationID)
		if err != nil {
			return err
		}
		if err := p.settle(ctx, tx); err != nil {
			return err
		}
	}
	return nil
}

// of is a person or a coding agent as a member who is present; Nil when they
// are not.
func (p place) of(who uuid.UUID) uuid.UUID {
	for _, m := range p.members {
		if m.Present && m.Who == who {
			return m.ID
		}
	}
	return uuid.Nil
}

func (p place) user() uuid.UUID {
	for _, m := range p.members {
		if m.Kind == kindUser && m.Present {
			return m.ID
		}
	}
	return uuid.Nil
}

// words are something that was said.
type words struct {
	event  int64
	by     uuid.UUID
	byUser bool
	// to are the members it is for, and all says that the user means everybody. whisper
	// says that nobody else is to know of it, in a group.
	to      []uuid.UUID
	all     bool
	whisper bool
	at      time.Time
}

// tell brings what was said to everybody else who is there, in any
// conversation, and says whom it is for: those it names. What the user says to
// nobody in particular is for whoever they speak to there (Say), and what they say
// to everybody is for all, one after another, and each time another one begins. The
// others see it with the next thing that is for them, unless they listen (heed).
//
// An agent wakes for it by its own rules (waking), and the later, the more was said
// without the user, whatever they say. A coding agent has no wakes: it is given what is for it as soon as it can take
// it, together with the rest (internal/codingagent).
func (p place) tell(ctx context.Context, tx pgx.Tx, w words) error {
	there := p.agents()
	if w.whisper {
		there = slices.DeleteFunc(there, func(m uuid.UUID) bool { return !slices.Contains(w.to, m) })
	}
	if p.ArchivedAt != nil && !w.byUser {
		w.all, w.to = false, nil // it wakes nobody any more, and is there to be read
	}
	q := dbq.New(tx)
	// What agents say to each other wakes them by no rule of theirs.
	how := func(uuid.UUID) events.Waking { return events.Waking{How: events.WakeNow} }
	var err error
	if c := p.coding(); w.byUser {
		how, err = p.waking(ctx, tx, events.OnMessage)
	} else if c != nil && c.ID == w.by {
		how, err = p.waking(ctx, tx, events.OnCoding)
	}
	if err != nil {
		return err
	}
	if w.all {
		if there, err = p.turned(ctx, tx, there, w.event); err != nil {
			return err
		}
	}
	if c := p.coding(); c != nil && c.Awake && c.ID != w.by {
		if !w.all && !slices.Contains(w.to, c.ID) {
			err = events.Deliver(ctx, tx, w.event, c.ID)
		} else if err = events.Hold(ctx, tx, w.event, c.ID); err == nil {
			err = q.ClearCodingProblem(ctx, c.Who) // it tries again
		}
		if err == nil && (w.all || slices.Contains(w.to, c.ID)) {
			err = q.EndWaitsForUser(ctx, dbq.EndWaitsForUserParams{ConversationID: p.ID})
		}
		if err != nil {
			return err
		}
	}
	for i, member := range there {
		meant := w.all || slices.Contains(w.to, member)
		switch {
		case member == w.by:
			continue
		case meant:
			err = wake(ctx, tx, w.event, member, how(member), w.at, i)
		default:
			err = events.Deliver(ctx, tx, w.event, member)
		}
		if err != nil {
			return err
		}
	}
	h := happening{on: events.OnMessage, event: w.event, by: w.by, what: func() (*events.Listener, error) { return p.message(ctx, tx, w.event) }}
	if w.whisper {
		h.only = w.to
	}
	_, err = p.heed(ctx, tx, h, w.at)
	return err
}

// turned is whose turn it is, one after another: the order in which they came,
// begun one further with every message that is for everybody.
func (p place) turned(ctx context.Context, tx pgx.Tx, there []uuid.UUID, event int64) ([]uuid.UUID, error) {
	if len(there) < 2 {
		return there, nil
	}
	n, err := dbq.New(tx).CountUnnamed(ctx, dbq.CountUnnamedParams{ConversationID: &p.ID, Before: event})
	if err != nil {
		return nil, fmt.Errorf("whose turn it is: %w", err)
	}
	first := int(n % int64(len(there)))
	return slices.Concat(there[first:], there[:first]), nil
}

// slowness is how long after an event whoever it names wakes. It is counted
// from the events themselves.
func slowness(ctx context.Context, tx pgx.Tx, room uuid.UUID, event int64) (time.Duration, error) {
	n, err := dbq.New(tx).CountAgentsWords(ctx, dbq.CountAgentsWordsParams{ConversationID: room, Upto: event})
	if err != nil {
		return 0, fmt.Errorf("count what agents said: %w", err)
	}
	free := Free
	if n.Coding {
		free = FreeCoding
	}
	return pause(int(n.Count), free), nil
}

// wake brings an event to an agent and wakes it as how says, in its place among several, as
// soon as it may. Whatever wakes an agent goes through here: what bounds that is decided by
// who is behind the event, in this one place, whichever way the agent comes to know of it.
func wake(ctx context.Context, tx pgx.Tx, event int64, member uuid.UUID, how events.Waking, now time.Time, nth int) error {
	earliest := now
	if how.How != events.WakeNever {
		b, err := dbq.New(tx).Behind(ctx, dbq.BehindParams{EventID: event, MemberID: member})
		if err != nil {
			return fmt.Errorf("who is behind event %d: %w", event, err)
		}
		switch {
		case b.CountedFor != uuid.Nil: // it counts once the agent turns to it (TakeWake)
			free, err := WakesOf(ctx, tx, b.CountedFor, now)
			if err != nil {
				return err
			}
			earliest = free.Next
		case b.ByOthers && b.ConversationID != nil: // agents must not wake each other for ever
			wait, err := slowness(ctx, tx, *b.ConversationID, b.ID)
			if err != nil {
				return err
			}
			earliest = now.Add(wait)
		}
	}
	return events.Bring(ctx, tx, event, member, how, now, earliest, nth)
}

// spread records what happened in a conversation and tells the agents there, but
// for some of them. It is no reason to wake.
func (p place) spread(ctx context.Context, tx pgx.Tx, kind string, payload any, by uuid.UUID, now time.Time, but ...uuid.UUID) (int64, error) {
	zone, err := dbq.New(tx).UserZone(ctx)
	if err != nil {
		return 0, err
	}
	id, _, err := events.Record(ctx, tx, events.New{
		RequestID: kind + ":" + uuid.NewString(), Kind: kind, Conversation: p.ID, Author: by, Payload: payload, At: now, TZ: zone,
	})
	if err != nil {
		return 0, err
	}
	for _, member := range p.agents() {
		if member == by || slices.Contains(but, member) {
			continue
		}
		if err := events.Deliver(ctx, tx, id, member); err != nil {
			return 0, err
		}
	}
	return id, nil
}

// Wherever records what became of an agent wherever it is and the user may look,
// for the user and for the other agents there. It wakes nobody, and the agent
// itself is told apart from this: home is the event in its main conversation, and
// self which member of that it is. bySelf says that it did it, and not the user.
func Wherever(ctx context.Context, tx pgx.Tx, agent uuid.UUID, bySelf bool, kind string, payload any, now time.Time) (home int64, self uuid.UUID, err error) {
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return 0, uuid.Nil, err
	}
	all, err := q.PlacesOf(ctx, agent)
	if err != nil {
		return 0, uuid.Nil, fmt.Errorf("where agent %s is: %w", agent, err)
	}
	for _, id := range all {
		p, err := enter(ctx, tx, id)
		if err != nil {
			return 0, uuid.Nil, err
		}
		one, by := p.of(agent), p.user()
		if bySelf {
			by = one
		}
		event, err := p.spread(ctx, tx, kind, payload, by, now, one)
		if err != nil {
			return 0, uuid.Nil, err
		}
		if p.main {
			home, self = event, one
		}
	}
	return home, self, nil
}

// Back tells wherever an agent is that it goes on, or that the user has met it
// again, and wakes it in its main conversation.
func Back(ctx context.Context, tx pgx.Tx, agent uuid.UUID, kind string, payload any, now time.Time) error {
	id, self, err := Wherever(ctx, tx, agent, false, kind, payload, now)
	if err != nil {
		return err
	}
	return events.Wake(ctx, tx, id, self, now)
}

// Goodbye has the user say goodbye to an agent in its main conversation, with some
// words or none, and wakes it there for that. The words are a message like any
// other. Whoever calls this has seen to it that nobody else reaches the agent.
func Goodbye(ctx context.Context, tx pgx.Tx, agent uuid.UUID, text, tz string, now time.Time) error {
	home, err := dbq.New(tx).MainConversation(ctx, agent)
	if err != nil {
		return fmt.Errorf("the main conversation of agent %s: %w", agent, err)
	}
	p, err := enter(ctx, tx, home)
	if err != nil {
		return err
	}
	self, by, said := p.of(agent), p.user(), int64(0)
	record := func(prefix, kind string, payload any) (int64, error) {
		id, _, err := events.Record(ctx, tx, events.New{
			RequestID: prefix + uuid.NewString(), Kind: kind, Conversation: p.ID, Author: by, Payload: payload, At: now, TZ: tz,
		})
		return id, err
	}
	if text != "" {
		if said, err = record(UserRequest, events.KindMessage, events.Message{Text: text}); err != nil {
			return err
		}
		if err := events.Deliver(ctx, tx, said, self); err != nil {
			return err
		}
		if _, err := dbq.New(tx).MarkRead(ctx, dbq.MarkReadParams{EventID: said, ConversationID: &p.ID}); err != nil {
			return err
		}
	}
	id, err := record(events.KindGoodbye+":", events.KindGoodbye, events.Goodbye{Words: said})
	if err != nil {
		return err
	}
	return events.Wake(ctx, tx, id, self, now)
}

// Part has an agent that the user has said goodbye to leave its rooms, and writes
// that down there and in its main conversation. A room where nobody else is becomes
// archived instead; one that was already stays as it is. It adds to ended what the
// rooms are called.
func Part(ctx context.Context, tx pgx.Tx, agent uuid.UUID, ended events.Ended, now time.Time) error {
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return err
	}
	all, err := q.AllPlacesOf(ctx, agent)
	if err != nil {
		return fmt.Errorf("where agent %s is: %w", agent, err)
	}
	for _, one := range all {
		p, err := enter(ctx, tx, one.ConversationID)
		if err != nil {
			return err
		}
		if !one.Others && p.ArchivedAt != nil {
			continue
		}
		if one.Others {
			ended.Left = append(ended.Left, p.Topic)
			err = p.part(ctx, tx, p.of(agent), now)
		} else {
			ended.Archived = append(ended.Archived, p.Topic)
			if _, err = p.quiet(ctx, tx, true, uuid.Nil, now); err == nil {
				err = archive(ctx, tx, p.ID, now)
			}
		}
		if err != nil {
			return err
		}
		if _, err := p.spread(ctx, tx, events.KindParted, events.Parted{Agent: agent}, p.user(), now); err != nil {
			return err
		}
	}
	home, err := q.MainConversation(ctx, agent)
	if err != nil {
		return fmt.Errorf("the main conversation of agent %s: %w", agent, err)
	}
	p, err := enter(ctx, tx, home)
	if err != nil {
		return err
	}
	_, err = p.spread(ctx, tx, events.KindParted, events.Parted{Agent: agent, Ended: ended}, p.user(), now, p.of(agent))
	return err
}

// announce records what became of a room and tells those who are there. It is
// no reason to wake, but for the one that was brought in, if any.
func (p place) announce(ctx context.Context, tx pgx.Tx, kind string, payload any, by, brought uuid.UUID, now time.Time) error {
	id, err := p.spread(ctx, tx, kind, payload, by, now, brought)
	if err != nil || brought == uuid.Nil {
		return err
	}
	if p.ArchivedAt != nil {
		return events.Deliver(ctx, tx, id, brought)
	}
	return wake(ctx, tx, id, brought, events.Waking{How: events.WakeNow}, now, 0)
}

// Ended tells an agent how a command ended that it started as a member: there, or
// in its main conversation when it is not there any more or the room is archived,
// where nobody looks into it. No other agent makes it wait. Quiet, it is no reason to
// wake.
func Ended(ctx context.Context, tx pgx.Tx, member uuid.UUID, c events.Command, quiet bool, at, now time.Time) error {
	on := events.OnCommand
	if quiet {
		on = ""
	}
	return alone(ctx, tx, member, on, now, func(agent uuid.UUID, room string) events.New {
		c.Room = room
		return events.New{RequestID: fmt.Sprintf("command:%s:%s", agent, c.ID), Kind: events.KindCommand, Payload: c, At: at}
	})
}

// Reminded tells an agent of a reminder it set as a member that was due at a
// time, as Ended does of a command.
func Reminded(ctx context.Context, tx pgx.Tx, member uuid.UUID, r events.Reminder, at, now time.Time) error {
	return alone(ctx, tx, member, events.OnReminder, now, func(agent uuid.UUID, room string) events.New {
		r.Room = room
		return events.New{RequestID: fmt.Sprintf("reminder:%s:%d:%d", agent, r.Number, at.UnixMicro()), Kind: events.KindReminder, Payload: r, At: at}
	})
}

// FromProgram tells an agent what a program said that it started as a member, as
// Reminded does of a reminder.
func FromProgram(ctx context.Context, tx pgx.Tx, member uuid.UUID, request string, p events.Program, at, now time.Time) error {
	return alone(ctx, tx, member, events.OnProgram, now, func(_ uuid.UUID, room string) events.New {
		p.Room = room
		return events.New{RequestID: request, Kind: events.KindProgram, Payload: p, At: at}
	})
}

// About tells an agent of its messaging accounts, in its main conversation. It
// is no reason to wake.
func About(ctx context.Context, tx pgx.Tx, agent uuid.UUID, request string, m events.IM, now time.Time) error {
	return note(ctx, tx, agent, events.New{RequestID: request, Kind: events.KindIM, Payload: m, At: now})
}

// Rebuilt tells an agent that a Space it has is another machine now, by that one's
// id, as About does. empty says that its files are gone too.
func Rebuilt(ctx context.Context, tx pgx.Tx, agent uuid.UUID, machine, space string, empty bool, now time.Time) error {
	return note(ctx, tx, agent, events.New{
		RequestID: "rebuilt:" + agent.String() + ":" + machine, Kind: events.KindRebuilt, Payload: events.Rebuilt{Space: space, Empty: empty}, At: now,
	})
}

// Changed tells an agent what the user has changed about it, as About does. change is
// like no other of that agent.
func Changed(ctx context.Context, tx pgx.Tx, agent uuid.UUID, change string, c events.Changed, now time.Time) error {
	return note(ctx, tx, agent, events.New{
		RequestID: "changed:" + agent.String() + ":" + change, Kind: events.KindChanged, Payload: c, At: now,
	})
}

// AvatarChanged tells an agent that the user has changed its avatar or their own, as
// About does. change is like no other.
func AvatarChanged(ctx context.Context, tx pgx.Tx, agent uuid.UUID, change string, a events.Avatar, now time.Time) error {
	return note(ctx, tx, agent, events.New{RequestID: "avatar:" + agent.String() + ":" + change, Kind: events.KindAvatar, Payload: a, At: now})
}

// ToldOfUser tells an agent what the user has changed about themselves, as Changed does.
func ToldOfUser(ctx context.Context, tx pgx.Tx, agent uuid.UUID, change string, p events.Profile, now time.Time) error {
	return note(ctx, tx, agent, events.New{
		RequestID: "profile:" + agent.String() + ":" + change, Kind: events.KindProfile, Payload: p, At: now,
	})
}

// Forwarded tells an agent what the user has done about its port forwards, as About
// does.
func Forwarded(ctx context.Context, tx pgx.Tx, agent uuid.UUID, request string, f events.Forward, now time.Time) error {
	return note(ctx, tx, agent, events.New{RequestID: "forward:" + request, Kind: events.KindForward, Payload: f, At: now})
}

// AtTerminal tells an agent that the user is at the terminal of a Space of its own, as
// About does.
func AtTerminal(ctx context.Context, tx pgx.Tx, agent uuid.UUID, request, space string, now time.Time) error {
	return note(ctx, tx, agent, events.New{RequestID: "terminal:" + request, Kind: events.KindTerminal, Payload: events.Terminal{Space: space}, At: now})
}

func note(ctx context.Context, tx pgx.Tx, agent uuid.UUID, n events.New) error {
	member, err := dbq.New(tx).MainMember(ctx, agent)
	if err != nil {
		return fmt.Errorf("the main conversation of agent %s: %w", agent, err)
	}
	return alone(ctx, tx, member, "", n.At, func(uuid.UUID, string) events.New { return n })
}

// alone tells one agent alone of something that came of what it did as a
// member, which wakes it by its rule for on; without one it is no reason to wake. what
// is given the agent and, when it is told in its main conversation instead, what the
// room is called.
func alone(ctx context.Context, tx pgx.Tx, member uuid.UUID, on string, now time.Time, what func(agent uuid.UUID, room string) events.New) error {
	return aside(ctx, tx, member, now, func(p place, member uuid.UUID) (events.Waking, error) {
		if on == "" {
			return events.Waking{How: events.WakeNever}, nil
		}
		how, err := p.waking(ctx, tx, on)
		if err != nil {
			return events.Waking{}, err
		}
		return how(member), nil
	}, func(agent uuid.UUID, _ place, room string) events.New { return what(agent, room) })
}

// aside does so for alone, and wakes the agent as how says, which is asked once it is known
// where the agent is told.
func aside(ctx context.Context, tx pgx.Tx, member uuid.UUID, now time.Time, how func(p place, member uuid.UUID) (events.Waking, error), what func(agent uuid.UUID, p place, room string) events.New) error {
	q := dbq.New(tx)
	was, err := q.GetAgentOfMember(ctx, member)
	if err != nil {
		return fmt.Errorf("which agent is member %s: %w", member, err)
	}
	p, err := enter(ctx, tx, was.ConversationID)
	if err != nil {
		return err
	}
	var room string
	if p.group && p.of(was.Person.ID) == uuid.Nil {
		// Nothing of a group is told anywhere else, and it does not wake there now.
		how = nil
	} else if p.of(was.Person.ID) == uuid.Nil || p.ArchivedAt != nil {
		room = p.Topic
		if p, err = enter(ctx, tx, was.Agent.MainConversationID); err != nil {
			return err
		}
		member = p.of(was.Person.ID)
	}
	if p.private && how != nil {
		here, err := PrivateHere(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		if here.Access == Blocked {
			how = nil // there is nobody to do it for
		}
	}
	n := what(was.Person.ID, p, room)
	n.Conversation, n.Author = p.ID, member
	if n.TZ, err = q.UserZone(ctx); err != nil {
		return err
	}
	id, fresh, err := events.Record(ctx, tx, n)
	switch {
	case err != nil || !fresh:
		return err
	case how == nil:
		return events.Deliver(ctx, tx, id, member)
	}
	waking, err := how(p, member)
	if err != nil {
		return err
	}
	return wake(ctx, tx, id, member, waking, now, 0)
}

// bring makes somebody a member, or one again.
func (p *place) bring(ctx context.Context, tx pgx.Tx, person Person, now time.Time) (uuid.UUID, error) {
	q, id := dbq.New(tx), uuid.New()
	var err error
	if person.Coding {
		err = q.JoinCoding(ctx, dbq.JoinCodingParams{ID: id, ConversationID: p.ID, CodingAgentID: person.ID, Now: now})
	} else {
		id, err = q.Join(ctx, dbq.JoinParams{ID: id, ConversationID: p.ID, PersonID: person.ID, Now: now})
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("bring %s into %s: %w", person.ID, p.ID, err)
	}
	if p.members, err = members(ctx, tx, p.ID); err != nil {
		return uuid.Nil, err
	}
	return id, p.settle(ctx, tx)
}

// part takes a member out. It wakes there no more, and what it has not seen
// waits for it, should it come back.
func (p *place) part(ctx context.Context, tx pgx.Tx, member uuid.UUID, now time.Time) error {
	q := dbq.New(tx)
	if err := q.Leave(ctx, dbq.LeaveParams{ID: member, Now: now}); err != nil {
		return fmt.Errorf("take %s out of %s: %w", member, p.ID, err)
	}
	if err := q.DropWake(ctx, member); err != nil {
		return err
	}
	who := p.members[slices.IndexFunc(p.members, func(m dbq.MembersOfRow) bool { return m.ID == member })].Who
	if !p.group { // whether an agent may be in one goes back and forth
		if err := q.EndListenersIn(ctx, dbq.EndListenersInParams{ConversationID: p.ID, AgentID: &who}); err != nil {
			return err
		}
	}
	for i := range p.members {
		if p.members[i].ID == member {
			p.members[i].Present = false
		}
	}
	return p.settle(ctx, tx)
}

// Rest ends a member's wake. When something came that it has not seen and has
// to wake for, it wakes again when it is to wake for that. What somebody from outside is
// behind waits until the agent may turn to it.
func Rest(ctx context.Context, tx pgx.Tx, member uuid.UUID, now time.Time) error {
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return err
	}
	reasons, err := q.Reasons(ctx, member)
	if err != nil {
		return fmt.Errorf("what is left for member %s: %w", member, err)
	}
	if len(reasons) == 0 {
		return q.DropWake(ctx, member)
	}
	var due time.Time
	for _, r := range reasons {
		at := r.DueAt
		if r.CountedFor != uuid.Nil {
			free, err := WakesOf(ctx, tx, r.CountedFor, now)
			if err != nil {
				return err
			}
			if !free.Next.IsZero() {
				at = free.Next
			}
		}
		if due.IsZero() || at.Before(due) {
			due = at
		}
	}
	return q.DelayWake(ctx, dbq.DelayWakeParams{MemberID: member, DueAt: due})
}

// Standing is how a member stands in its conversation.
type Standing struct {
	// Out means that it is not there. That the room is archived is no part of it:
	// whatever that ended has no wake any more, and an agent that archived the room it
	// is in goes on. Dormant is apart from that: an agent that is wakes nowhere, or,
	// while it is saying goodbye, not there.
	Out, Dormant bool
	// Halted is the last event that ended whatever it was doing there; 0 when
	// none did. What it thought of before that has no effect any more. Paused
	// says that this was the user pausing it: then what it had begun waits.
	Halted int64
	Paused bool
}

// Stand tells how members stand.
func Stand(ctx context.Context, q dbq.DBTX, members ...uuid.UUID) (map[uuid.UUID]Standing, error) {
	rows, err := dbq.New(q).Standing(ctx, members)
	if err != nil {
		return nil, fmt.Errorf("who is still there: %w", err)
	}
	out := make(map[uuid.UUID]Standing, len(rows))
	for _, r := range rows {
		out[r.ID] = Standing{Out: !r.Present, Dormant: r.Dormant, Halted: r.Halted, Paused: r.Paused}
	}
	return out, nil
}

// Person is somebody who may be in a room.
type Person struct {
	ID   uuid.UUID
	User bool
	// Coding means a coding agent, which is no person: People does not have it.
	Coding bool
	// Name is what an agent calls them. No two have the same. Handle is what else an
	// agent can be called by; it may be empty.
	Name, Handle string
	About        string
	// Dormant means that the user has paused the agent or said goodbye to it, and
	// Parted that it was the second: it hears nothing, and nobody can bring it
	// anywhere. What is said to one that is paused waits for it.
	Dormant, Parted bool
}

// maxShown is how much of a name is shown, and maxAbout how much of what the
// user wrote about an agent.
const (
	maxShown = 60
	maxAbout = 200
)

// CodingNames are what coding agents are called, by their vendor, wherever an
// agent or one of them reads of them. There is never more than one in a room, and
// nobody else is called so, but for one of the same vendor that was there before.
var CodingNames = map[string]string{"codex": "Codex", "claude": "Claude Code", "antigravity": "Antigravity", "pi": "Pi"}

// NoNames are what stands where a name does at the head of a message, and says that somebody
// or something else spoke. So nobody is called so there.
var NoNames = []string{"guest", "program", "command", "Letterati", "you", "everyone"}

// People are the user, whom the one that asks calls by a name of its own, and
// every agent that is awake. An agent that is called like somebody before it, or
// like a coding agent, has a number behind its name, and so has whoever is called like one
// of NoNames; it woke later, so that no
// name changes when another comes. self is the word for the one that asks, which
// is nobody's name.
func People(ctx context.Context, q dbq.DBTX, user, self string) ([]Person, error) {
	rows, err := dbq.New(q).ListPeople(ctx)
	if err != nil {
		return nil, fmt.Errorf("who there is: %w", err)
	}
	taken := slices.Collect(maps.Values(CodingNames))
	taken = append(append(taken, NoNames...), self)
	var out []Person
	for _, r := range rows {
		p := Person{ID: r.ID, User: r.Kind == "user", Name: Plain(r.Name, maxShown), Handle: r.Handle, About: Plain(r.About, maxAbout), Dormant: r.Dormant, Parted: r.Parted}
		if p.User {
			p.Name = Plain(user, maxShown)
		} else if !r.Awake {
			continue
		}
		p.Name = unlike(p.Name, taken)
		taken = append(taken, p.Name)
		out = append(out, p)
	}
	return out, nil
}

// unlike is a name, or with a number behind it when somebody is called so already.
func unlike(name string, taken []string) string {
	if name == "" {
		name = "?"
	}
	one := name
	for n := 2; slices.ContainsFunc(taken, func(t string) bool { return strings.EqualFold(t, one) }); n++ {
		one = fmt.Sprintf("%s (%d)", name, n)
	}
	return one
}

// people are all of People, and the coding agent there.
func (p place) people(ctx context.Context, q dbq.DBTX, user, self string) ([]Person, error) {
	all, err := People(ctx, q, user, self)
	if c := p.coding(); c != nil {
		all = append(all, Person{ID: c.Who, Coding: true, Name: CodingNames[c.Vendor]})
	}
	return all, err
}

// Find returns who is called so; nil when nobody is.
func Find(people []Person, name string) *Person {
	name = strings.TrimPrefix(Plain(name, maxShown+10), "@")
	for i := range people {
		if strings.EqualFold(people[i].Name, name) || people[i].Handle != "" && strings.EqualFold(people[i].Handle, name) {
			return &people[i]
		}
	}
	return nil
}

// Called is what somebody is called.
type Called struct {
	// Name is for a list, with the account behind it where there is one, as in Ada (@ada_bot).
	Name string
	// Guest says that they are from outside, so that they chose the name themselves and nobody
	// vouches for it.
	Guest bool
}

// Names are what everybody is called, by their id as a person or a coding agent
// and as a member of a conversation. self is the word for the one that asks, and address
// what that calls the user besides, if it does: nobody from outside is called so either.
func Names(ctx context.Context, q dbq.DBTX, conversation, one uuid.UUID, user, self, address string) (map[uuid.UUID]Called, error) {
	there, err := members(ctx, q, conversation)
	if err != nil {
		return nil, err
	}
	people, err := place{members: there}.people(ctx, q, user, self)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]Called, 2*len(people))
	var taken []string
	for _, p := range people {
		out[p.ID] = Called{Name: p.Name}
		taken = append(taken, p.Name)
	}
	out[one] = Called{Name: self}
	for _, m := range there {
		if _, known := out[m.Who]; !known && m.Kind == kindCoding {
			out[m.Who] = Called{Name: CodingNames[m.Vendor]} // it was taken out since
		}
		if m.Kind == kindExternal {
			// They call themselves what they want, and may want to pass for the user.
			name := unlike(outsider(m, people, address), append(taken, self))
			out[m.Who] = Called{Name: name, Guest: true}
			taken = append(taken, name)
		}
		out[m.ID] = out[m.Who]
	}
	return out, nil
}

// outsider is what somebody from outside is called, so that they pass for nobody else: not
// for the user or an agent, by a name or by what stands behind one. In a group, where there
// are many and any two may have the same name, the platform's own name for them does.
func outsider(m dbq.MembersOfRow, people []Person, address string) string {
	taken := slices.Collect(maps.Values(CodingNames))
	if address != "" {
		taken = append(taken, Plain(address, maxShown))
	}
	for _, p := range people {
		taken = append(taken, p.Name)
		if p.Handle != "" {
			taken = append(taken, p.Handle)
		}
	}
	name := strings.TrimSpace(strings.ReplaceAll(Plain(m.Called, MaxTopic), "@", ""))
	name = unlike(name, taken)
	if handle := strings.TrimPrefix(Plain(m.Handle, maxHandle), "@"); handle != "" {
		name += " (@" + handle + ")"
	}
	return name
}

// plainly are signs that the core sets around names and topics.
var plainly = strings.NewReplacer("[", "(", "]", ")", "［", "（", "］", "）", "【", "（", "】", "）", "→", "-")

// Plain makes a name, a topic or whatever else somebody wrote fit to stand
// within a line of the core's: on one line, without the signs that line is made
// of, and not longer than most characters.
func Plain(s string, most int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), unicode.IsSpace(r), unicode.In(r, unicode.Zl, unicode.Zp):
			return ' '
		case unicode.Is(unicode.Cf, r) && r != '\u200d': // that one holds emoji together
			return -1
		}
		return r
	}, events.Clean(s))
	s = plainly.Replace(strings.Join(strings.Fields(s), " "))
	if utf8.RuneCountInString(s) > most {
		s = strings.TrimSpace(string([]rune(s)[:most-1])) + "…"
	}
	return s
}

// Breaks makes everything that may read as the end of a line one.
func Breaks(s string) string { return lineBreaks.Replace(s) }

// Quote makes a text fit to stand in a list, or below a line in square brackets: what ends a
// line is a line break, and a line that begins as one in brackets does is set in.
func Quote(s string) string {
	lines := strings.Split(Breaks(s), "\n")
	for i, l := range lines {
		start := strings.TrimLeftFunc(l, func(r rune) bool { return unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) || unicode.IsControl(r) })
		if strings.HasPrefix(start, "[") || strings.HasPrefix(start, "［") || strings.HasPrefix(start, "【") {
			lines[i] = "  " + l
		}
	}
	return strings.Join(lines, "\n")
}

var lineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")
