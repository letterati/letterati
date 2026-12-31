package rooms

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
)

// Somebody who is not the user can write to an agent on a messaging platform: an
// external person. The two have one conversation, a private chat, which is always the same one.
// The user is a member of it too: they read it, and what they say there is a whisper
// to the agent, which the external person does not see.
//
// Who may talk with an agent is the user's to decide, and nobody else's. What the
// others write is written down all the same, for the agent and the user to look at;
// but it is given to the agent, and wakes it, only from those who may.

// What the user decided on somebody. While that is nothing, it goes by what they
// decided for the agent on everybody.
const (
	Undecided = ""
	Allowed   = "allowed"
	Blocked   = "blocked"
)

const (
	// WakesWithin is the time in which an agent turns to what somebody said no more
	// often than the user lets it, and MaxWakes the most they can.
	WakesWithin = 24 * time.Hour
	MaxWakes    = 500
	// ReasonShut is why something was not sent to somebody: the user no longer lets
	// them talk with the agent.
	ReasonShut = "shut"

	maxHandle = 100
	// maxContacts is how many of an agent's private chats that are open the user is
	// shown, and how many of those that are not.
	maxContacts = 500
)

// Heard is something somebody from outside wrote to an agent.
type Heard struct {
	Agent uuid.UUID
	Via   events.Via
	// Key is what the platform knows them by, whichever agent they write to, and Peer
	// the id the agent's account writes to them by. Name and Handle are chosen by
	// them; Name is empty when the platform does not tell.
	Key, Peer, Name, Handle string

	Text string
	// Files have been fetched, and Named have not. Voice is what became of a voice
	// message, as in Said. Unshown means that it was neither words nor a file.
	Files   []uuid.UUID
	Named   []events.NamedFile
	Voice   string
	Unshown bool
	// Stickers and Emoji are as in Said.
	Stickers map[uuid.UUID]events.Sticker
	Emoji    []events.File
	// ForwardedFrom is where it was first, when they have forwarded it.
	ForwardedFrom *events.Origin
	// ReplyTo is the message that it is a reply to, if it is one.
	ReplyTo *ReplyTo
	// Request makes it count once, and At is when it was said there.
	Request string
	At      time.Time
}

// OpenTo reports whether somebody may talk with an agent, by what their platform
// knows them by, and in which conversation; Nil when they never wrote.
func OpenTo(ctx context.Context, q dbq.DBTX, agent uuid.UUID, platform, key string) (bool, uuid.UUID, error) {
	c, err := dbq.New(q).PrivateWith(ctx, dbq.PrivateWithParams{AgentID: agent, Platform: platform, Account: key})
	if errors.Is(err, pgx.ErrNoRows) {
		a, err := dbq.New(q).GetAgent(ctx, agent)
		return a.PrivateOpen, uuid.Nil, err
	}
	return isOpen(c.PrivateChat, c.PrivateOpen), c.PrivateChat.ConversationID, err
}

func isOpen(c dbq.PrivateChat, byDefault bool) bool {
	return c.Access == Allowed || c.Access == Undecided && byDefault
}

// Hear writes down what somebody from outside said, and brings it to the agent if they may talk
// with it. That wakes it when they have been quiet for a moment, or, when it has
// turned to them as often as the user lets it, once it may again.
func Hear(ctx context.Context, tx pgx.Tx, m Heard, now time.Time) error {
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return err
	}
	m.Text = events.Clean(m.Text)
	if r := []rune(m.Text); len(r) > maxText {
		m.Text = string(r[:maxText]) // nobody is there to be told that it is too long
	}
	if m.Text == "" && len(m.Files) == 0 && len(m.Named) == 0 && !m.Unshown {
		return nil
	}
	if known, err := q.HasEvent(ctx, m.Request); err != nil || known {
		return err
	}
	id, err := meetExternal(ctx, tx, m, now)
	if err != nil {
		return fmt.Errorf("the private chat of agent %s: %w", m.Agent, err)
	}
	p, err := enter(ctx, tx, id)
	if err != nil {
		return err
	}
	reply, err := p.replied(ctx, tx, m.ReplyTo, p.external())
	if err != nil {
		return err
	}
	payload := events.Message{Text: m.Text, Emoji: m.Emoji, Via: &m.Via, ReplyTo: reply, Named: m.Named, Unshown: m.Unshown, ForwardedFrom: m.ForwardedFrom}
	if payload.Files, err = take(ctx, tx, m.Files, m.Stickers, m.Voice); err != nil {
		return err
	}
	n := events.New{RequestID: m.Request, Kind: events.KindMessage, Conversation: p.ID, Author: p.external(), Payload: payload, At: now}
	if now.Sub(m.At) > late {
		n.At = m.At
	}
	if n.TZ, err = q.UserZone(ctx); err != nil {
		return err
	}
	event, fresh, err := events.Record(ctx, tx, n)
	if err != nil || p.shut {
		return err
	}
	how, err := p.waking(ctx, tx, events.OnMessage, events.ByGuest)
	if err != nil {
		return err
	}
	for _, member := range p.agents() {
		if err := wake(ctx, tx, event, member, how(member), now); err != nil {
			return err
		}
	}
	if !fresh {
		return nil
	}
	_, err = p.heed(ctx, tx, happening{on: events.OnMessage, event: event, by: p.external(), what: func() (*events.Listener, error) { return p.message(ctx, tx, event) }}, now)
	return err
}

// meetExternal is the private chat of an agent with whoever said something, which is
// made with the first thing they say, and what they are called now.
func meetExternal(ctx context.Context, tx pgx.Tx, m Heard, now time.Time) (uuid.UUID, error) {
	q := dbq.New(tx)
	name, handle := Plain(m.Name, MaxTopic), Plain(m.Handle, maxHandle)
	c, err := q.PrivateWith(ctx, dbq.PrivateWithParams{AgentID: m.Agent, Platform: m.Via.Platform, Account: m.Key})
	if err == nil {
		id := c.PrivateChat.ConversationID
		// A platform that does not tell the name now may have done so before.
		if name != "" && name != c.Topic {
			if err := q.SetTopic(ctx, dbq.SetTopicParams{ID: id, Topic: name}); err != nil {
				return id, err
			}
		}
		return id, q.HeardPrivate(ctx, dbq.HeardPrivateParams{ConversationID: id, PlatformName: m.Via.Name, PeerID: m.Peer, Handle: handle, Now: now})
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, err
	}
	if name == "" {
		end := []rune(m.Key)
		name = Plain("#"+string(end[max(len(end)-6, 0):]), MaxTopic) // it is the same in every language
	}
	external, err := q.PutExternal(ctx, dbq.PutExternalParams{ID: uuid.New(), Platform: m.Via.Platform, Account: m.Key, Now: now})
	if err != nil {
		return uuid.Nil, err
	}
	user, err := q.PutUser(ctx, dbq.PutUserParams{ID: uuid.New(), Now: now})
	if err != nil {
		return uuid.Nil, err
	}
	id := uuid.New()
	if _, err := q.OpenRoom(ctx, dbq.OpenRoomParams{ID: id, Topic: name, Now: now}); err != nil {
		return uuid.Nil, err
	}
	for _, person := range []uuid.UUID{m.Agent, user, external} {
		if _, err := q.Join(ctx, dbq.JoinParams{ID: uuid.New(), ConversationID: id, PersonID: person, Now: now}); err != nil {
			return uuid.Nil, err
		}
	}
	return id, q.OpenPrivate(ctx, dbq.OpenPrivateParams{
		ConversationID: id, AgentID: m.Agent, PersonID: external, Platform: m.Via.Platform, PlatformName: m.Via.Name, PeerID: m.Peer, Handle: handle, Now: now,
	})
}

// external is who is there besides the agent and the user; Nil when nobody is.
func (p place) external() uuid.UUID {
	for _, m := range p.members {
		if m.Kind == kindExternal {
			return m.ID
		}
	}
	return uuid.Nil
}

// Wakes is how often an agent turned to what somebody said within WakesWithin, of
// how often it may, and when it may again: zero when it may now.
type Wakes struct {
	Used, Most int
	Next       time.Time
}

// WakesOf counts them for an agent in a private chat or in a group, as a member. In a
// group each agent has its own.
func WakesOf(ctx context.Context, q dbq.DBTX, member uuid.UUID, now time.Time) (Wakes, error) {
	a, err := dbq.New(q).GetAgentOfMember(ctx, member)
	if err != nil {
		return Wakes{}, fmt.Errorf("which agent is member %s: %w", member, err)
	}
	return wakesOf(ctx, q, a, now)
}

func wakesOf(ctx context.Context, q dbq.DBTX, a dbq.GetAgentOfMemberRow, now time.Time) (Wakes, error) {
	var t Wakes
	var last time.Time
	after := now.Add(-WakesWithin)
	if a.Outside == events.OutsideGroup {
		r, err := dbq.New(q).GroupWakes(ctx, dbq.GroupWakesParams{ConversationID: a.ConversationID, After: after, AgentID: a.Person.ID})
		if err != nil {
			return t, fmt.Errorf("how often agent %s turned to %s: %w", a.Person.ID, a.ConversationID, err)
		}
		t.Used, t.Most, last = int(r.Used), int(r.Most), r.LastIn
	} else {
		r, err := dbq.New(q).PrivateWakes(ctx, dbq.PrivateWakesParams{ConversationID: a.ConversationID, After: after})
		if err != nil {
			return t, fmt.Errorf("how often the agent turned to %s: %w", a.ConversationID, err)
		}
		t.Used, t.Most, last = int(r.Used), int(r.Most), r.LastIn
	}
	if t.Used >= t.Most {
		t.Next = last.Add(WakesWithin)
	}
	return t, nil
}

// MayWake reports whether an agent may turn to what somebody said now, and how it stands.
func MayWake(ctx context.Context, tx pgx.Tx, member uuid.UUID, now time.Time) (bool, Wakes, error) {
	t, err := WakesOf(ctx, tx, member, now)
	return err == nil && t.Next.IsZero(), t, err
}

// TakeWake has an agent turn to what somebody said, if it may now, and returns how
// it stands after that. Whoever calls this holds the agent's timeline and marks what
// was said as seen in the same transaction, so that it counts once.
func TakeWake(ctx context.Context, tx pgx.Tx, member uuid.UUID, now time.Time) (bool, Wakes, error) {
	q := dbq.New(tx)
	a, err := q.GetAgentOfMember(ctx, member)
	if err != nil {
		return false, Wakes{}, fmt.Errorf("which agent is member %s: %w", member, err)
	}
	t, err := wakesOf(ctx, tx, a, now)
	if err != nil || !t.Next.IsZero() {
		return false, t, err
	}
	before := now.Add(-WakesWithin)
	if a.Outside == events.OutsideGroup {
		if err = q.ForgetGroupWakes(ctx, dbq.ForgetGroupWakesParams{ConversationID: a.ConversationID, AgentID: a.Person.ID, Before: before}); err == nil {
			err = q.TakeGroupWake(ctx, dbq.TakeGroupWakeParams{ConversationID: a.ConversationID, AgentID: a.Person.ID, At: now})
		}
	} else if err = q.ForgetPrivateWakes(ctx, dbq.ForgetPrivateWakesParams{ConversationID: a.ConversationID, Before: before}); err == nil {
		err = q.TakePrivateWake(ctx, dbq.TakePrivateWakeParams{ConversationID: a.ConversationID, At: now})
	}
	if err != nil {
		return false, t, fmt.Errorf("count a wake for %s: %w", member, err)
	}
	t, err = wakesOf(ctx, tx, a, now)
	return true, t, err
}

// NotArrived tells an agent in a private chat or a group that something it said there did
// not get to the platform. It is no reason to wake.
func NotArrived(ctx context.Context, tx pgx.Tx, member uuid.UUID, request string, m events.IM, now time.Time) error {
	return alone(ctx, tx, member, "", now, func(uuid.UUID, string) events.New {
		return events.New{RequestID: request, Kind: events.KindIM, Payload: m, At: now}
	})
}

// PrivateHere is the private chat an agent is in.
func PrivateHere(ctx context.Context, q dbq.DBTX, chat uuid.UUID) (PrivateChat, error) {
	r, err := dbq.New(q).PrivateChat(ctx, chat)
	if errors.Is(err, pgx.ErrNoRows) {
		return PrivateChat{}, ErrNobody
	}
	if err != nil {
		return PrivateChat{}, fmt.Errorf("read private chat %s: %w", chat, err)
	}
	return privateChat(r.PrivateChat, r.Topic, r.PrivateOpen), nil
}

// SayPrivate says something in the private chat the agent is in, one message after
// another: to the external person, or as a whisper to the user. Whether the external
// person may be written to is asked again now, and nobody changes that until the
// transaction ends.
func (c Call) SayPrivate(ctx context.Context, tx pgx.Tx, all []Saying, whisper bool) (Result, error) {
	p, err := enter(ctx, tx, c.Conversation)
	if err != nil {
		return Result{}, err
	}
	if p.shut && !whisper {
		return Result{Say: "private_shut", Refused: true, Name: p.Topic}, nil
	}
	c.whisper = whisper
	said, err := c.sayAll(ctx, tx, p, all, events.Message{}, false) // the agent is alone in hearing what is said there
	return Result{Say: "said", Name: p.Topic, Events: said}, err
}

// Outside is whether anybody but the user ever wrote to the agent in private, and whether
// its account is in a group.
func (c Call) Outside(ctx context.Context, q dbq.DBTX) (private, group bool, err error) {
	n, err := dbq.New(q).CountPrivate(ctx, c.Agent)
	if err != nil {
		return false, false, fmt.Errorf("who writes to agent %s: %w", c.Agent, err)
	}
	in, err := dbq.New(q).GroupsIn(ctx, c.Agent)
	if err != nil {
		return false, false, fmt.Errorf("the groups of agent %s: %w", c.Agent, err)
	}
	return n.Open+n.Shut > 0, len(in) > 0, nil
}

// private adds the agent's private chats to a list of its rooms: those that are open,
// or those that are not, and how many there are of each.
func (c Call) private(ctx context.Context, q dbq.DBTX, shut bool, res *Result) error {
	n, err := dbq.New(q).CountPrivate(ctx, c.Agent)
	if err != nil {
		return fmt.Errorf("who writes to agent %s: %w", c.Agent, err)
	}
	rows, err := dbq.New(q).ListPrivate(ctx, dbq.ListPrivateParams{AgentID: &c.Agent, Open: !shut, Most: int32(c.listed())}) //nolint:gosec // a few hundred
	if err != nil {
		return fmt.Errorf("the private chats of agent %s: %w", c.Agent, err)
	}
	res.Open, res.Shut = int(n.Open), int(n.Shut)
	for _, r := range rows {
		res.Private = append(res.Private, Listed{
			ID: Short(r.PrivateChat.ConversationID), Topic: r.Topic, LastAt: r.LastAt,
			Platform: r.PrivateChat.PlatformName, Handle: r.PrivateChat.Handle, Blocked: r.PrivateChat.Access == Blocked,
			Noted: r.Noted,
		})
	}
	return nil
}

// FindPrivate is an agent's private chat by as much of its id as the agent was given,
// or by the name of the external person when no two have it. What it returns besides is what
// to answer when there is none.
func FindPrivate(ctx context.Context, q dbq.DBTX, agent uuid.UUID, which string) (dbq.FindPrivateRow, *Result, error) {
	which = strings.TrimSpace(events.Clean(which))
	rows, err := dbq.New(q).FindPrivate(ctx, dbq.FindPrivateParams{AgentID: agent, ID: strings.ToLower(which), Name: Plain(which, MaxTopic)})
	if err != nil {
		return dbq.FindPrivateRow{}, nil, fmt.Errorf("a private chat of agent %s: %w", agent, err)
	}
	byID := utf8.RuneCountInString(which) >= shortID
	switch {
	case len(rows) == 0:
		return dbq.FindPrivateRow{}, &Result{Say: "private_none", Refused: true, Name: Plain(which, MaxTopic)}, nil
	case len(rows) > 1 && (!byID || !strings.HasPrefix(rows[0].Conversation.ID.String(), strings.ToLower(which))):
		res := &Result{Say: "private_several", Refused: true, Name: rows[0].Conversation.Topic}
		for _, r := range rows {
			res.Names = append(res.Names, Short(r.Conversation.ID))
		}
		return dbq.FindPrivateRow{}, res, nil
	}
	return rows[0], nil, nil
}

// PrivateChat is what an agent has with somebody who is not the user, as the user
// sees it.
type PrivateChat struct {
	ID, Agent, Person uuid.UUID
	// Name and Handle are those the external person chose, and PlatformName is what the
	// platform is called where they write.
	Name, Handle, Platform, PlatformName string
	// Peer is their id there.
	Peer string
	// Access is what the user decided on them, and Open whether they may talk with the
	// agent now.
	Access string
	Open   bool
	// LastAt is when something was last said, NextAt when the agent wakes there next and
	// Self the agent there, as in Room. Unread is how much the user has not read; what
	// was said while the external person might not talk with the agent is not among that. PrivateHere
	// tells none of these.
	LastAt, NextAt time.Time
	Self           Member
	Unread         int
}

func privateChat(c dbq.PrivateChat, name string, byDefault bool) PrivateChat {
	return PrivateChat{
		ID: c.ConversationID, Agent: c.AgentID, Person: c.PersonID, Name: name, Handle: c.Handle, Platform: c.Platform, PlatformName: c.PlatformName, Peer: c.PeerID,
		Access: c.Access, Open: isOpen(c, byDefault),
	}
}

func contact(r dbq.ListPrivateRow) PrivateChat {
	c := privateChat(r.PrivateChat, r.Topic, r.PrivateOpen)
	c.LastAt, c.NextAt, c.Unread = r.LastAt, r.NextAt, int(r.Unread)
	c.Self = Member{ID: r.MemberID, Agent: r.PrivateChat.AgentID, Problem: r.Problem}
	return c
}

// Contact is one private chat; ErrNobody when there is none.
func (s *Store) Contact(ctx context.Context, chat uuid.UUID) (PrivateChat, error) {
	rows, err := dbq.New(s.pool).ListPrivate(ctx, dbq.ListPrivateParams{ConversationID: &chat, Most: 1})
	if err != nil {
		return PrivateChat{}, fmt.Errorf("read private chat %s: %w", chat, err)
	}
	if len(rows) == 0 {
		return PrivateChat{}, ErrNobody
	}
	return contact(rows[0]), nil
}

// Contacts are the people who ever wrote to an agent, and what the user decided on
// those on whom nothing else is.
type Contacts struct {
	// Open is whether they may talk with it, and Wakes how often each can wake it
	// within WakesWithin.
	Open  bool
	Wakes int
	// Chats are first those that are open and then the others, each with those where
	// something was said last first, and no more than can be shown. These are how many
	// there are.
	Chats            []PrivateChat
	Allowed, Refused int
}

// Contacts returns them.
func (s *Store) Contacts(ctx context.Context, agent uuid.UUID) (Contacts, error) {
	q := dbq.New(s.pool)
	a, err := q.GetAgent(ctx, agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return Contacts{}, ErrNobody
	}
	if err != nil {
		return Contacts{}, fmt.Errorf("read agent %s: %w", agent, err)
	}
	n, err := q.CountPrivate(ctx, agent)
	if err != nil {
		return Contacts{}, fmt.Errorf("who writes to agent %s: %w", agent, err)
	}
	out := Contacts{Open: a.PrivateOpen, Wakes: int(a.PrivateLimit), Allowed: int(n.Open), Refused: int(n.Shut)}
	for _, open := range []bool{true, false} {
		rows, err := q.ListPrivate(ctx, dbq.ListPrivateParams{AgentID: &agent, Open: open, Most: maxContacts})
		if err != nil {
			return Contacts{}, fmt.Errorf("who writes to agent %s: %w", agent, err)
		}
		for _, r := range rows {
			out.Chats = append(out.Chats, contact(r))
		}
	}
	return out, nil
}

// SetAccess decides on somebody, from the next message on: what they said before is
// not brought to the agent later. Blocking them ends what the agent is doing there.
func (s *Store) SetAccess(ctx context.Context, chat uuid.UUID, access string) error {
	if !slices.Contains([]string{Undecided, Allowed, Blocked}, access) {
		return ErrInvalid
	}
	was, err := PrivateHere(ctx, s.pool, chat)
	if err != nil {
		return err
	}
	return s.decide(ctx, was.Agent, func(tx pgx.Tx, _ dbq.Agent, now time.Time) error {
		q := dbq.New(tx)
		p, err := enter(ctx, tx, chat)
		if err != nil {
			return err
		}
		was, err := PrivateHere(ctx, tx, chat)
		if err != nil || was.Access == access {
			return err
		}
		if err := q.SetPrivateAccess(ctx, dbq.SetPrivateAccessParams{ConversationID: chat, Access: access}); err != nil {
			return err
		}
		if access == Blocked {
			if _, err := p.quiet(ctx, tx, true, uuid.Nil, now); err != nil {
				return err
			}
			if err := p.announce(ctx, tx, events.KindStopped, events.Stopped{Private: true, Blocked: true}, p.user(), uuid.Nil, now); err != nil {
				return err
			}
		}
		is, err := PrivateHere(ctx, tx, chat)
		if err != nil {
			return err
		}
		return tellAccess(ctx, tx, was.Agent, events.Access{Chat: Short(chat), Name: is.Name, Platform: is.PlatformName, Open: is.Open, Blocked: access == Blocked}, now)
	})
}

// SetRules decides whether those may talk with an agent on whom nothing is decided,
// and how often each person can wake it within WakesWithin.
func (s *Store) SetRules(ctx context.Context, agent uuid.UUID, open bool, wakes int) error {
	if wakes < 1 || wakes > MaxWakes {
		return ErrInvalid
	}
	return s.decide(ctx, agent, func(tx pgx.Tx, a dbq.Agent, now time.Time) error {
		if err := dbq.New(tx).SetPrivateRules(ctx, dbq.SetPrivateRulesParams{AgentID: agent, Open: open, Wakes: int32(wakes)}); err != nil { //nolint:gosec // see above
			return err
		}
		if a.PrivateOpen == open || a.AwakeAt == nil { // nobody has read its first letter yet
			return nil
		}
		return tellAccess(ctx, tx, agent, events.Access{Open: open}, now)
	})
}

func tellAccess(ctx context.Context, tx pgx.Tx, agent uuid.UUID, to events.Access, now time.Time) error {
	return note(ctx, tx, agent, events.New{RequestID: "access:" + uuid.NewString(), Kind: events.KindAccess, Payload: to, At: now})
}

// decide does something about who may talk with an agent, or where it may. Whatever waits goes by that
// at once: what is not for the agent any more is not brought to it, nor is anything
// sent that waits to be, and a wake that is due at another time now is looked at.
func (s *Store) decide(ctx context.Context, agent uuid.UUID, do func(tx pgx.Tx, a dbq.Agent, now time.Time) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q, now := dbq.New(tx), s.clock.Now()
		// The agent comes before the installation, as when it does something itself.
		if err := q.LockAgent(ctx, agent); err != nil {
			return err
		}
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		a, err := q.GetAgent(ctx, agent)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNobody
		}
		if err != nil {
			return err
		}
		if err := do(tx, a, now); err != nil {
			return err
		}
		if err := q.ShutPrivate(ctx, dbq.ShutPrivateParams{AgentID: agent, Reason: ReasonShut}); err != nil {
			return err
		}
		return q.HurryOutside(ctx, dbq.HurryOutsideParams{AgentID: agent, Now: now})
	})
	if errors.Is(err, ErrNobody) {
		return err
	}
	if err != nil {
		return fmt.Errorf("decide who may talk with agent %s: %w", agent, err)
	}
	s.bell.Ring()
	return nil
}
