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
// other. The two have one conversation, a private chat, which is always the same one.
// The user is a member of it too: they read it, and what they say there is a whisper
// to the agent, which the other does not see.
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
	// TurnsWithin is the time in which an agent turns to what somebody said no more
	// often than the user lets it, and MaxTurns the most they can.
	TurnsWithin = 24 * time.Hour
	MaxTurns    = 500
	// ReasonShut is why something was not sent to somebody: the user no longer lets
	// them talk with the agent.
	ReasonShut = "shut"

	maxHandle = 100
	// maxDecided is how many people a page is shown on whom the user decided, and
	// maxUndecided how many others: anybody can write, and they must not push out the
	// former.
	maxDecided   = 500
	maxUndecided = 100
	// maxBeside is how many private chats stand in the list beside the rooms.
	maxBeside = 50
)

// Heard is something an other wrote to an agent.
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
	// Request makes it count once, and At is when it was said there.
	Request string
	At      time.Time
}

// OpenTo reports whether somebody may talk with an agent, by what their platform
// knows them by, and in which conversation; Nil when they never wrote.
func OpenTo(ctx context.Context, q dbq.DBTX, agent uuid.UUID, platform, key string) (bool, uuid.UUID, error) {
	c, err := dbq.New(q).PrivateWith(ctx, dbq.PrivateWithParams{AgentID: agent, Platform: platform, Key: key})
	if errors.Is(err, pgx.ErrNoRows) {
		a, err := dbq.New(q).GetAgent(ctx, agent)
		return a.PrivateOpen, uuid.Nil, err
	}
	return isOpen(c.PrivateChat, c.PrivateOpen), c.PrivateChat.ConversationID, err
}

func isOpen(c dbq.PrivateChat, byDefault bool) bool {
	return c.Access == Allowed || c.Access == Undecided && byDefault
}

// Hear writes down what an other said, and brings it to the agent if they may talk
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
	id, err := meetOther(ctx, tx, m, now)
	if err != nil {
		return fmt.Errorf("the private chat of agent %s: %w", m.Agent, err)
	}
	p, err := enter(ctx, tx, id)
	if err != nil {
		return err
	}
	payload := events.Message{Text: m.Text, Via: &m.Via, Named: m.Named, Unshown: m.Unshown}
	sent, ok, err := events.Take(ctx, tx, m.Files)
	if err != nil {
		return err
	}
	if !ok {
		return ErrFiles
	}
	if payload.Files = sent; m.Voice != "" && len(sent) == 1 {
		sent[0].Voice = m.Voice
	}
	n := events.New{RequestID: m.Request, Kind: events.KindMessage, Conversation: p.ID, Author: p.other(), Payload: payload, At: now}
	if now.Sub(m.At) > late {
		n.At = m.At
	}
	if n.TZ, err = q.LastZone(ctx); err != nil {
		return err
	}
	event, _, err := events.Record(ctx, tx, n)
	if err != nil || p.shut {
		return err
	}
	// Put away or stopped, it goes on with that.
	if err := q.Reopen(ctx, p.ID); err != nil {
		return err
	}
	if p.StoppedAt != nil {
		if err := events.Resume(ctx, tx, p.ID, now); err != nil {
			return err
		}
	}
	free, err := TurnsOf(ctx, tx, p.ID, now)
	if err != nil {
		return err
	}
	for _, member := range p.agents() {
		if free.Next.IsZero() {
			err = events.WakeWhenQuiet(ctx, tx, event, member, now, 0)
		} else {
			err = events.Wake(ctx, tx, event, member, now, free.Next)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// meetOther is the private chat of an agent with whoever said something, which is
// made with the first thing they say, and what they are called now.
func meetOther(ctx context.Context, tx pgx.Tx, m Heard, now time.Time) (uuid.UUID, error) {
	q := dbq.New(tx)
	name, handle := Plain(m.Name, MaxTopic), Plain(m.Handle, maxHandle)
	c, err := q.PrivateWith(ctx, dbq.PrivateWithParams{AgentID: m.Agent, Platform: m.Via.Platform, Key: m.Key})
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
	other, err := q.PutOther(ctx, dbq.PutOtherParams{ID: uuid.New(), Platform: m.Via.Platform, Key: m.Key, Now: now})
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
	for _, person := range []uuid.UUID{m.Agent, user, other} {
		if _, err := q.Join(ctx, dbq.JoinParams{ID: uuid.New(), ConversationID: id, PersonID: person, Now: now}); err != nil {
			return uuid.Nil, err
		}
	}
	return id, q.OpenPrivate(ctx, dbq.OpenPrivateParams{
		ConversationID: id, AgentID: m.Agent, PersonID: other, Platform: m.Via.Platform, PlatformName: m.Via.Name, PeerID: m.Peer, Handle: handle, Now: now,
	})
}

// other is who is there besides the agent and the user; Nil when nobody is.
func (p place) other() uuid.UUID {
	for _, m := range p.members {
		if m.Kind == kindOther {
			return m.ID
		}
	}
	return uuid.Nil
}

// Turns is how often an agent turned to what somebody said within TurnsWithin, of
// how often it may, and when it may again: zero when it may now.
type Turns struct {
	Used, Most int
	Next       time.Time
}

// TurnsOf counts them for a private chat.
func TurnsOf(ctx context.Context, q dbq.DBTX, chat uuid.UUID, now time.Time) (Turns, error) {
	r, err := dbq.New(q).PrivateTurns(ctx, dbq.PrivateTurnsParams{ConversationID: chat, After: now.Add(-TurnsWithin)})
	if err != nil {
		return Turns{}, fmt.Errorf("how often the agent turned to %s: %w", chat, err)
	}
	t := Turns{Used: int(r.Used), Most: int(r.Most)}
	if t.Used >= t.Most {
		t.Next = r.LastIn.Add(TurnsWithin)
	}
	return t, nil
}

// TakeTurn has an agent turn to what somebody said, if it may now, and returns how
// it stands after that. Whoever calls this holds the agent's timeline and marks what
// was said as seen in the same transaction, so that it counts once.
func TakeTurn(ctx context.Context, tx pgx.Tx, chat uuid.UUID, now time.Time) (bool, Turns, error) {
	t, err := TurnsOf(ctx, tx, chat, now)
	if err != nil || !t.Next.IsZero() {
		return false, t, err
	}
	q := dbq.New(tx)
	if err := q.ForgetPrivateTurns(ctx, dbq.ForgetPrivateTurnsParams{ConversationID: chat, Before: now.Add(-TurnsWithin)}); err != nil {
		return false, t, err
	}
	if err := q.TakePrivateTurn(ctx, dbq.TakePrivateTurnParams{ConversationID: chat, At: now}); err != nil {
		return false, t, fmt.Errorf("count a turn to %s: %w", chat, err)
	}
	t, err = TurnsOf(ctx, tx, chat, now)
	return true, t, err
}

// NotArrived tells an agent in a private chat that something it said there did not
// get to the other. It is no reason to wake.
func NotArrived(ctx context.Context, tx pgx.Tx, member uuid.UUID, request string, m events.IM, now time.Time) error {
	return alone(ctx, tx, member, false, true, now, func(uuid.UUID, string) events.New {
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

// SayPrivate says something in the private chat the agent is in: to the other, or as
// a whisper to the user. Whether the other may be written to is asked again now, and
// nobody changes that until the transaction ends.
func (c Call) SayPrivate(ctx context.Context, tx pgx.Tx, text string, whisper bool) (Result, error) {
	p, err := enter(ctx, tx, c.Conversation)
	if err != nil {
		return Result{}, err
	}
	if p.shut && !whisper {
		return Result{Say: "private_shut", Refused: true, Name: p.Topic}, nil
	}
	c.whisper = whisper
	w, err := c.say(ctx, tx, p, "say", text, nil, nil)
	return Result{Say: "said", Name: p.Topic, Event: w.event}, err
}

// Outside is whether anybody but the user ever wrote to the agent.
func (c Call) Outside(ctx context.Context, q dbq.DBTX) (bool, error) {
	n, err := dbq.New(q).CountPrivate(ctx, c.Agent)
	if err != nil {
		return false, fmt.Errorf("who writes to agent %s: %w", c.Agent, err)
	}
	return n.Open+n.Shut > 0, nil
}

// private adds the agent's private chats to a list of its rooms: those that are open,
// or those that are not, and how many there are of each.
func (c Call) private(ctx context.Context, q dbq.DBTX, shut bool, res *Result) error {
	n, err := dbq.New(q).CountPrivate(ctx, c.Agent)
	if err != nil {
		return fmt.Errorf("who writes to agent %s: %w", c.Agent, err)
	}
	rows, err := dbq.New(q).ListOpenPrivate(ctx, dbq.ListOpenPrivateParams{AgentID: &c.Agent, Open: !shut, Most: maxListed})
	if err != nil {
		return fmt.Errorf("the private chats of agent %s: %w", c.Agent, err)
	}
	res.Open, res.Shut = int(n.Open), int(n.Shut)
	for _, r := range rows {
		res.Private = append(res.Private, Listed{
			ID: Short(r.PrivateChat.ConversationID), Topic: r.Topic, LastAt: r.LastAt,
			Platform: r.PrivateChat.PlatformName, Handle: r.PrivateChat.Handle, Blocked: r.PrivateChat.Access == Blocked,
			Archived: r.ArchivedAt != nil, Noted: r.Noted,
		})
	}
	return nil
}

// FindPrivate is an agent's private chat by as much of its id as the agent was given,
// or by the name of the other when no two have it. What it returns besides is what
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
	// Name and Handle are those the other chose, and PlatformName is what the
	// platform is called where they write.
	Name, Handle, Platform, PlatformName string
	// Peer is their id there.
	Peer string
	// Access is what the user decided on them, and Open whether they may talk with the
	// agent now.
	Access  string
	Open    bool
	FirstAt time.Time
	LastAt  time.Time
	// Self is the agent there, NextAt when it wakes there next and Unread how much the
	// user has not read, as in Room; what was said while the other might not talk with
	// the agent is not among that. Only Store.Beside tells these.
	Self   Member
	NextAt time.Time
	Unread int
}

func privateChat(c dbq.PrivateChat, name string, byDefault bool) PrivateChat {
	return PrivateChat{
		ID: c.ConversationID, Agent: c.AgentID, Person: c.PersonID, Name: name, Handle: c.Handle, Platform: c.Platform, PlatformName: c.PlatformName, Peer: c.PeerID,
		Access: c.Access, Open: isOpen(c, byDefault), FirstAt: c.FirstHeardAt, LastAt: c.LastHeardAt,
	}
}

// Beside are the private chats of all agents as they stand beside the rooms, or those
// that are archived: first those that are open and then the others, each with those where
// somebody spoke last first, and no more than can be shown.
func (s *Store) Beside(ctx context.Context, archived bool) ([]PrivateChat, error) {
	var out []PrivateChat
	for _, open := range []bool{true, false} {
		rows, err := dbq.New(s.pool).ListOpenPrivate(ctx, dbq.ListOpenPrivateParams{Open: open, Archived: &archived, Most: maxBeside})
		if err != nil {
			return nil, fmt.Errorf("list the private chats: %w", err)
		}
		for _, r := range rows {
			c := privateChat(r.PrivateChat, r.Topic, r.PrivateOpen)
			c.LastAt, c.NextAt, c.Unread = r.LastAt, r.NextAt, int(r.Unread)
			c.Self = Member{ID: r.MemberID, Agent: r.PrivateChat.AgentID, Problem: r.Problem, StandIn: r.StandIn}
			out = append(out, c)
		}
	}
	return out, nil
}

// Private is one private chat; ErrNobody when there is none.
func (s *Store) Private(ctx context.Context, chat uuid.UUID) (PrivateChat, error) {
	return PrivateHere(ctx, s.pool, chat)
}

// Fresh is how many people wrote to each agent since the user last looked at its
// Outsiders, of those on whom nothing is decided.
func (s *Store) Fresh(ctx context.Context) (map[uuid.UUID]int, error) {
	rows, err := dbq.New(s.pool).FreshPrivate(ctx)
	if err != nil {
		return nil, fmt.Errorf("who is new: %w", err)
	}
	out := map[uuid.UUID]int{}
	for _, r := range rows {
		out[r.AgentID] = int(r.Fresh)
	}
	return out, nil
}

// Outsiders are the people who ever wrote to an agent, and what the user decided on
// those on whom nothing else is.
type Outsiders struct {
	// Open is whether they may talk with it, and Turns how often each can wake it
	// within TurnsWithin.
	Open  bool
	Turns int
	// Chats are first those on whom nothing is decided, then those who are allowed and
	// then those who are blocked, each with the latest first, and no more than can be
	// shown. These are how many there are.
	Chats                       []PrivateChat
	Undecided, Allowed, Blocked int
}

// Outsiders returns them.
func (s *Store) Outsiders(ctx context.Context, agent uuid.UUID) (Outsiders, error) {
	q := dbq.New(s.pool)
	a, err := q.GetAgent(ctx, agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return Outsiders{}, ErrNobody
	}
	if err != nil {
		return Outsiders{}, fmt.Errorf("read agent %s: %w", agent, err)
	}
	n, err := q.CountPrivate(ctx, agent)
	if err != nil {
		return Outsiders{}, fmt.Errorf("who writes to agent %s: %w", agent, err)
	}
	out := Outsiders{Open: a.PrivateOpen, Turns: int(a.PrivateLimit), Undecided: int(n.Undecided), Allowed: int(n.Allowed), Blocked: int(n.Blocked)}
	for _, access := range []string{Undecided, Allowed, Blocked} {
		most := maxDecided
		if access == Undecided {
			most = maxUndecided
		}
		rows, err := q.ListPrivate(ctx, dbq.ListPrivateParams{AgentID: agent, Access: access, Most: int32(most)}) //nolint:gosec // one of two
		if err != nil {
			return Outsiders{}, fmt.Errorf("who writes to agent %s: %w", agent, err)
		}
		for _, r := range rows {
			out.Chats = append(out.Chats, privateChat(r.PrivateChat, r.Topic, r.PrivateOpen))
		}
	}
	return out, nil
}

// See says that the user has looked at the Outsiders of an agent.
func (s *Store) See(ctx context.Context, agent uuid.UUID) error {
	n, err := dbq.New(s.pool).SeePrivate(ctx, dbq.SeePrivateParams{AgentID: agent, Now: s.clock.Now()})
	if err != nil {
		return fmt.Errorf("see who writes to agent %s: %w", agent, err)
	}
	if n > 0 {
		s.bell.Ring()
	}
	return nil
}

// SetAccess decides on somebody, from the next message on: what they said before is
// not brought to the agent later. Blocking them ends what the agent is doing there.
func (s *Store) SetAccess(ctx context.Context, chat uuid.UUID, access string) error {
	if !slices.Contains([]string{Undecided, Allowed, Blocked}, access) {
		return ErrInvalid
	}
	was, err := s.Private(ctx, chat)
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
		switch {
		case access == Blocked:
			// It is as when a room is stopped, but that nothing the user says makes it go on.
			if _, err := p.quiet(ctx, tx, now); err != nil {
				return err
			}
			err = p.announce(ctx, tx, events.KindStopped, events.Stopped{Private: true, Blocked: true}, p.user(), uuid.Nil, now)
		case was.Access == Blocked && p.ArchivedAt == nil:
			if err := q.Reopen(ctx, chat); err != nil {
				return err
			}
			err = events.Resume(ctx, tx, chat, now)
		}
		if err != nil {
			return err
		}
		is, err := PrivateHere(ctx, tx, chat)
		if err != nil {
			return err
		}
		return tellAccess(ctx, tx, was.Agent, events.Access{Chat: Short(chat), Name: is.Name, Platform: is.PlatformName, Open: is.Open, Blocked: access == Blocked}, now)
	})
}

// SetRules decides whether those may talk with an agent on whom nothing is decided,
// and how often each person can wake it within TurnsWithin.
func (s *Store) SetRules(ctx context.Context, agent uuid.UUID, open bool, turns int) error {
	if turns < 1 || turns > MaxTurns {
		return ErrInvalid
	}
	return s.decide(ctx, agent, func(tx pgx.Tx, a dbq.Agent, now time.Time) error {
		if err := dbq.New(tx).SetPrivateRules(ctx, dbq.SetPrivateRulesParams{AgentID: agent, Open: open, Turns: int32(turns)}); err != nil { //nolint:gosec // see above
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

// decide does something about who may talk with an agent. Whatever waits goes by that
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
		return q.HurryPrivate(ctx, dbq.HurryPrivateParams{AgentID: agent, Now: now})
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
