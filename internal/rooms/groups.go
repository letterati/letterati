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
	"github.com/letterati/letterati/internal/memory"
)

// Agents can be brought into a group on a messaging platform, where people talk whom the
// user may know or not. A group is one conversation, however many of the agents are in it,
// and what is said there is written down once, whichever of their accounts it comes to
// first.
//
// Whether an agent takes part is the user's to decide, for each agent and each group.
// Until then it is told nothing of what is said and does not speak. An agent is a member
// of the conversation exactly while it may take part and its account is in the group: so
// whoever asks who is there, who hears something or whom one can speak to asks no more
// than in any room.
//
// The user is a member too. What they say in the group on the platform everybody hears;
// what they say on the web is a whisper to one agent, which nobody else ever comes upon,
// neither the people in the group nor another agent.

// Muted is what the user decides besides on an agent in a group: it is as if nothing was
// decided, but they have looked at it. Blocked has its account leave the group.
const Muted = "muted"

const (
	// reasonGone is why something was not sent to a group: the account is not in it any
	// more. It is one of those that internal/im has.
	reasonGone = "blocked"
	// maxUnheard is how much is kept, in bytes, of what was said in a group while no agent
	// might hear it. Anybody can bring an account into a group, and say any amount there.
	maxUnheard = 512 << 10
)

// Group is a group as a platform tells of it.
type Group struct {
	// ID is the platform's own, and Name what it is called there now, or empty.
	ID, Name string
	// Apart says that each account knows a message there by another id.
	Apart bool
}

// Speaker is who says something in a group: the user, one of the agents, or somebody from
// outside, whom the platform knows by Key and who chose the rest.
type Speaker struct {
	User              bool
	Agent             uuid.UUID
	Key, Name, Handle string
}

// kind is who that is for the rules of an agent.
func (s Speaker) kind() string {
	switch {
	case s.User:
		return events.ByUser
	case s.Agent != uuid.Nil:
		return events.ByAgent
	}
	return events.ByGuest
}

// HeardInGroup is something that was said in a group, as an agent's account was given it.
type HeardInGroup struct {
	Agent, Account uuid.UUID
	Via            events.Via
	Group          Group
	By             Speaker
	// Meant says that it names the agent or is a reply to it, ToAll that it names all who
	// are in the group, and Topic is the group's topic that it was said in.
	Meant, ToAll bool
	Topic        *events.Topic
	// Text is what was said, and Written what of that was written, which Text ends with: of
	// a voice message each account may be given other words.
	Text, Written string
	// These are as in Heard.
	Files         []uuid.UUID
	Named         []events.NamedFile
	Voice         string
	Unshown       bool
	ForwardedFrom *events.Origin
	ReplyTo       *ReplyTo
	Stickers      map[uuid.UUID]events.Sticker
	Emoji         []events.File
	// ID is what the account calls the message. Request is as in Heard, and the same for all
	// accounts unless the group is Apart.
	ID, Request string
	At          time.Time
}

func clip(text string) string {
	if text = events.Clean(text); utf8.RuneCountInString(text) > maxText {
		return string([]rune(text)[:maxText]) // nobody is there to be told that it is too long
	}
	return text
}

// HearInGroup writes down what was said in a group, once, and brings it to every agent
// that takes part there. Of those only the one that is named, or replied to, wakes for it,
// or every one when all are named, unless it has decided otherwise. Each account is given
// the same message by itself, so that whom it names may only be known when it comes for the
// second time.
func HearInGroup(ctx context.Context, tx pgx.Tx, m HeardInGroup, now time.Time) error {
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return err
	}
	if m.Text, m.Written = clip(m.Text), clip(m.Written); m.Text == "" && len(m.Files) == 0 && len(m.Named) == 0 && !m.Unshown {
		return nil
	}
	known, err := knownIn(ctx, q, m)
	if err != nil {
		return err
	}
	var id uuid.UUID
	if known != nil {
		id = *known.ConversationID // the group may have another id by now
	} else if id, err = meetGroup(ctx, tx, m.Via, m.Group, now); err != nil {
		return err
	}
	p, err := enter(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := p.seenThere(ctx, tx, m.Agent, m.At, now); err != nil {
		return err
	}
	var author uuid.UUID
	if known == nil {
		if author, err = p.speaker(ctx, tx, m.Via.Platform, m.By, now); err != nil {
			return err
		}
		if m.Group.Apart {
			e, err := q.SameInGroup(ctx, dbq.SameInGroupParams{ConversationID: p.ID, AuthorID: author, Text: m.Written, SaidAt: m.At, AccountID: m.Account})
			if err == nil {
				known = &e
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("whether somebody was given it already: %w", err)
			}
		}
	}
	if known != nil {
		return p.again(ctx, tx, known.ID, m, now)
	}
	event, err := p.write(ctx, tx, author, m, now)
	if err != nil {
		return err
	}
	if _, err := q.NoteGroupMessage(ctx, dbq.NoteGroupMessageParams{AccountID: m.Account, PlatformID: m.ID, EventID: event, SaidAt: m.At}); err != nil {
		return err
	}
	if m.By.User {
		if _, err := q.MarkRead(ctx, dbq.MarkReadParams{EventID: event, ConversationID: &p.ID}); err != nil {
			return err
		}
	}
	there, self := p.agents(), p.of(m.Agent)
	if len(there) == 0 {
		return q.TrimGroup(ctx, dbq.TrimGroupParams{ConversationID: p.ID, Most: maxUnheard})
	}
	for _, member := range there {
		on := events.OnEveryone
		switch {
		case m.Meant && member == self:
			on = events.OnMessage
		case !m.ToAll:
			if err := events.Deliver(ctx, tx, event, member); err != nil {
				return err
			}
			continue
		}
		if err := p.hears(ctx, tx, event, member, on, m.By.kind(), now); err != nil {
			return err
		}
	}
	_, err = p.heed(ctx, tx, happening{on: events.OnMessage, event: event, by: author, byAgent: m.By.Agent != uuid.Nil, what: func() (*events.Listener, error) { return p.message(ctx, tx, event) }}, now)
	return err
}

// knownIn is the event of what was taken in before, by what the account calls it or, where
// all call it the same, any of them; nil when there is none.
func knownIn(ctx context.Context, q *dbq.Queries, m HeardInGroup) (*dbq.Event, error) {
	e, err := q.EventByRequest(ctx, m.Request)
	if errors.Is(err, pgx.ErrNoRows) {
		e, err = q.GroupMessageOf(ctx, dbq.GroupMessageOfParams{AccountID: m.Account, PlatformID: m.ID})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("whether %s was heard before: %w", m.Request, err)
	}
	return &e, nil
}

// KnownInGroup reports whether something said in a group was written down already, which
// HearInGroup finds as well: so nobody has to fetch what came along with it again.
func KnownInGroup(ctx context.Context, tx dbq.DBTX, m HeardInGroup) (bool, error) {
	q := dbq.New(tx)
	if known, err := knownIn(ctx, q, m); err != nil || known != nil || !m.Group.Apart {
		return known != nil, err
	}
	c, err := q.GroupByChat(ctx, dbq.GroupByChatParams{Platform: m.Via.Platform, ChatID: m.Group.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("the conversation of a group: %w", err)
	}
	there, err := members(ctx, tx, c.ConversationID)
	if err != nil {
		return false, err
	}
	author, err := place{members: there}.whose(ctx, tx, m.Via.Platform, &m.By)
	if err != nil || author == uuid.Nil {
		return false, err
	}
	_, err = q.SameInGroup(ctx, dbq.SameInGroupParams{ConversationID: c.ConversationID, AuthorID: author, Text: clip(m.Written), SaidAt: m.At, AccountID: m.Account})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// again is a message that another account was given already. All that it can bring is that
// it was meant for the agent of this one, which wakes for it now, unless it has read it.
func (p place) again(ctx context.Context, tx pgx.Tx, event int64, m HeardInGroup, now time.Time) error {
	q := dbq.New(tx)
	fresh, err := q.NoteGroupMessage(ctx, dbq.NoteGroupMessageParams{AccountID: m.Account, PlatformID: m.ID, EventID: event, SaidAt: m.At})
	self := p.of(m.Agent)
	if err != nil || fresh == 0 || !m.Meant || self == uuid.Nil {
		return err
	}
	how, err := p.waking(ctx, tx, events.OnMessage, m.By.kind())
	if err != nil || how(self).How == events.WakeNever {
		return err // it stays as it was brought before
	}
	n, err := q.TakeBackDelivery(ctx, dbq.TakeBackDeliveryParams{EventID: event, MemberID: self})
	if err != nil || n == 0 {
		return err
	}
	return p.hears(ctx, tx, event, self, events.OnMessage, m.By.kind(), now)
}

// hears brings something that a speaker said on the platform to an agent there.
func (p place) hears(ctx context.Context, tx pgx.Tx, event int64, member uuid.UUID, on, speaker string, now time.Time) error {
	how, err := p.waking(ctx, tx, on, speaker)
	if err != nil {
		return err
	}
	return wake(ctx, tx, event, member, how(member), now)
}

// write records what was said on the platform.
func (p place) write(ctx context.Context, tx pgx.Tx, author uuid.UUID, m HeardInGroup, now time.Time) (int64, error) {
	reply, err := p.replied(ctx, tx, m.ReplyTo, author)
	if err != nil {
		return 0, err
	}
	payload := events.Message{Text: m.Text, Emoji: m.Emoji, Via: &m.Via, ReplyTo: reply, Named: m.Named, Unshown: m.Unshown, ForwardedFrom: m.ForwardedFrom}
	if payload.Topic, err = p.topicNamed(ctx, tx, m.Topic); err != nil {
		return 0, err
	}
	if payload.Files, err = take(ctx, tx, m.Files, m.Stickers, m.Voice); err != nil {
		return 0, err
	}
	n := events.New{RequestID: m.Request, Kind: events.KindMessage, Conversation: p.ID, Author: author, Payload: payload, At: now}
	if now.Sub(m.At) > late {
		n.At = m.At
	}
	if n.TZ, err = dbq.New(tx).UserZone(ctx); err != nil {
		return 0, err
	}
	event, _, err := events.Record(ctx, tx, n)
	return event, err
}

// topicNamed is a topic with its name, which not every message brings.
func (p place) topicNamed(ctx context.Context, q dbq.DBTX, t *events.Topic) (*events.Topic, error) {
	if t == nil {
		return nil, nil
	}
	out := events.Topic{ID: t.ID, Name: Plain(t.Name, MaxTopic)}
	if out.Name != "" {
		return &out, nil
	}
	name, err := dbq.New(q).TopicInGroup(ctx, dbq.TopicInGroupParams{ConversationID: p.ID, Topic: t.ID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("what a topic in %s is called: %w", p.ID, err)
	}
	out.Name = name
	return &out, nil
}

// speaker is who speaks as a member. Somebody from outside becomes one with the first
// thing they say.
func (p *place) speaker(ctx context.Context, tx pgx.Tx, platform string, s Speaker, now time.Time) (uuid.UUID, error) {
	if s.User {
		return p.user(), nil
	}
	q := dbq.New(tx)
	person, err := q.PutExternal(ctx, dbq.PutExternalParams{ID: uuid.New(), Platform: platform, Account: s.Key, Now: now})
	if err != nil {
		return uuid.Nil, fmt.Errorf("somebody in %s: %w", p.ID, err)
	}
	member, err := q.Join(ctx, dbq.JoinParams{ID: uuid.New(), ConversationID: p.ID, PersonID: person, Now: now})
	if err != nil {
		return uuid.Nil, fmt.Errorf("somebody in %s: %w", p.ID, err)
	}
	name := Plain(s.Name, MaxTopic)
	if known := slices.ContainsFunc(p.members, func(m dbq.MembersOfRow) bool { return m.ID == member }); name == "" && !known {
		name = unnamed(s.Key)
	}
	if err := q.CallMember(ctx, dbq.CallMemberParams{ID: member, Called: name, Handle: Plain(s.Handle, maxHandle)}); err != nil {
		return uuid.Nil, fmt.Errorf("what somebody in %s is called: %w", p.ID, err)
	}
	p.members, err = members(ctx, tx, p.ID)
	return member, err
}

// unnamed is what somebody or something is called whose name the platform does not tell:
// the end of its id there, which is the same in every language.
func unnamed(id string) string {
	end := []rune(id)
	return Plain("#"+string(end[max(len(end)-6, 0):]), MaxTopic)
}

// whose is who said something that is replied to, as a member; Nil when nobody knows.
func (p place) whose(ctx context.Context, q dbq.DBTX, platform string, s *Speaker) (uuid.UUID, error) {
	switch {
	case s == nil:
		return uuid.Nil, nil
	case s.User:
		return p.user(), nil
	case s.Agent != uuid.Nil:
		return p.ever(s.Agent), nil
	}
	person, err := dbq.New(q).PersonOnPlatform(ctx, dbq.PersonOnPlatformParams{Platform: platform, Account: s.Key})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("who said what is replied to: %w", err)
	}
	return p.ever(person), nil
}

// ever is somebody as a member, whether they are there now or were before.
func (p place) ever(who uuid.UUID) uuid.UUID {
	if i := slices.IndexFunc(p.members, func(m dbq.MembersOfRow) bool { return m.Who == who }); i >= 0 {
		return p.members[i].ID
	}
	return uuid.Nil
}

// meetGroup is the conversation of a group, which is made with the first thing that is
// known of it, and what the group is called now.
func meetGroup(ctx context.Context, tx pgx.Tx, via events.Via, g Group, now time.Time) (uuid.UUID, error) {
	q, name := dbq.New(tx), Plain(g.Name, MaxTopic)
	c, err := q.GroupByChat(ctx, dbq.GroupByChatParams{Platform: via.Platform, ChatID: g.ID})
	if err == nil {
		if name != "" {
			if err := q.SetTopic(ctx, dbq.SetTopicParams{ID: c.ConversationID, Topic: name}); err != nil {
				return uuid.Nil, err
			}
		}
		if c.ChatID != g.ID {
			return c.ConversationID, nil // it was said before the group had the id that it has
		}
		return c.ConversationID, q.SetGroupChat(ctx, dbq.SetGroupChatParams{ConversationID: c.ConversationID, PlatformName: via.Name, ChatID: g.ID, WasID: c.WasID, Apart: g.Apart})
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, fmt.Errorf("the conversation of a group: %w", err)
	}
	if name == "" {
		name = unnamed(g.ID)
	}
	user, err := q.PutUser(ctx, dbq.PutUserParams{ID: uuid.New(), Now: now})
	if err != nil {
		return uuid.Nil, err
	}
	id := uuid.New()
	if _, err := q.OpenRoom(ctx, dbq.OpenRoomParams{ID: id, Topic: name, Now: now}); err != nil {
		return uuid.Nil, err
	}
	if _, err := q.Join(ctx, dbq.JoinParams{ID: uuid.New(), ConversationID: id, PersonID: user, Now: now}); err != nil {
		return uuid.Nil, err
	}
	return id, q.AddGroupChat(ctx, dbq.AddGroupChatParams{ConversationID: id, Platform: via.Platform, PlatformName: via.Name, ChatID: g.ID, Apart: g.Apart})
}

// Stood is that an agent's account came into a group, or left it.
type Stood struct {
	Agent uuid.UUID
	Via   events.Via
	Group Group
	In    bool
	// By and Name are who did that, by the platform's id for them, and ByUser says that it
	// was the user.
	By, Name string
	ByUser   bool
	// At is when, by the platform's clock. Without it this is how it stands now, whatever
	// that clock said before.
	At time.Time
}

// StandInGroup writes down whether an agent's account is in a group. It returns the group when
// the user has brought it in and has yet to decide on it there, and the agent is told
// then; Nil otherwise.
func StandInGroup(ctx context.Context, tx pgx.Tx, s Stood, now time.Time) (uuid.UUID, error) {
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return uuid.Nil, err
	}
	c, err := q.GroupByChat(ctx, dbq.GroupByChatParams{Platform: s.Via.Platform, ChatID: s.Group.ID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, fmt.Errorf("the conversation of a group: %w", err)
	}
	if err == nil && c.ChatID != s.Group.ID || err != nil && !s.In {
		return uuid.Nil, nil // it has left what the group was before, or what nobody knows of
	}
	id, err := meetGroup(ctx, tx, s.Via, s.Group, now)
	if err != nil {
		return uuid.Nil, err
	}
	p, err := enter(ctx, tx, id)
	if err != nil {
		return uuid.Nil, err
	}
	was, err := q.GroupAgent(ctx, dbq.GroupAgentParams{ConversationID: id, AgentID: s.Agent})
	known := err == nil
	if s.At.IsZero() {
		if s.At = now; known && was.StoodAt.After(now) {
			s.At = was.StoodAt
		}
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) || known && s.At.Before(was.StoodAt) || !known && !s.In {
		if errors.Is(err, pgx.ErrNoRows) {
			err = nil
		}
		return uuid.Nil, err
	}
	if !s.In {
		if err := q.LeftGroup(ctx, dbq.LeftGroupParams{ConversationID: id, AgentID: s.Agent, At: s.At}); err != nil {
			return uuid.Nil, err
		}
		return uuid.Nil, p.fit(ctx, tx, s.Agent, now)
	}
	if err := q.CameIntoGroup(ctx, dbq.CameIntoGroupParams{ConversationID: id, AgentID: s.Agent, InvitedBy: s.By, InviterName: Plain(s.Name, MaxTopic), Now: now, At: s.At}); err != nil {
		return uuid.Nil, err
	}
	if err := p.fit(ctx, tx, s.Agent, now); err != nil {
		return uuid.Nil, err
	}
	if !s.ByUser || was.Present || was.Access != Undecided {
		return uuid.Nil, nil
	}
	return id, note(ctx, tx, s.Agent, events.New{
		RequestID: fmt.Sprintf("invited:%s:%s:%d", s.Agent, id, s.At.UnixMicro()), Kind: events.KindInvited,
		Payload: events.Invited{Group: id, Name: p.Topic, Platform: s.Via.Name}, At: now,
	})
}

// seenThere notes that an agent's account is in the group, since it was given something
// that was said there at a time. Some came in before anybody here noted that. What was
// said before the account left tells nothing.
func (p *place) seenThere(ctx context.Context, tx pgx.Tx, agent uuid.UUID, at, now time.Time) error {
	q := dbq.New(tx)
	a, err := q.GroupAgent(ctx, dbq.GroupAgentParams{ConversationID: p.ID, AgentID: agent})
	if err == nil && (a.Present || !at.After(a.StoodAt)) {
		return nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err := q.CameIntoGroup(ctx, dbq.CameIntoGroupParams{ConversationID: p.ID, AgentID: agent, Now: now, At: at}); err != nil {
		return err
	}
	return p.fit(ctx, tx, agent, now)
}

// AwayFrom notes that an agent's account on a platform is in no group any more, since the
// agent does not have it now.
func AwayFrom(ctx context.Context, tx pgx.Tx, agent uuid.UUID, platform string, now time.Time) error {
	q := dbq.New(tx)
	in, err := q.GroupsPresent(ctx, dbq.GroupsPresentParams{AgentID: agent, Platform: platform})
	if err != nil {
		return fmt.Errorf("the groups that agent %s is in: %w", agent, err)
	}
	for _, id := range in {
		p, err := enter(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := q.LeftGroup(ctx, dbq.LeftGroupParams{ConversationID: id, AgentID: agent, At: now}); err != nil {
			return err
		}
		if err := p.fit(ctx, tx, agent, now); err != nil {
			return err
		}
	}
	return nil
}

// fit makes an agent a member of a group while it may take part there and its account is
// in it, and takes it out otherwise. This alone does so. What the user whispered to it, and
// what it told itself, waits until it is back.
func (p *place) fit(ctx context.Context, tx pgx.Tx, agent uuid.UUID, now time.Time) error {
	q := dbq.New(tx)
	a, err := q.GroupAgent(ctx, dbq.GroupAgentParams{ConversationID: p.ID, AgentID: agent})
	if err != nil {
		return fmt.Errorf("agent %s in group %s: %w", agent, p.ID, err)
	}
	member, may := p.of(agent), a.Present && a.Access == Allowed
	switch {
	case may && member == uuid.Nil:
		if member, err = p.bring(ctx, tx, Person{ID: agent}, now); err != nil {
			return err
		}
		return q.SettleWake(ctx, member)
	case !may && member != uuid.Nil:
		if err := p.part(ctx, tx, member, now); err != nil {
			return err
		}
		if err := q.MarkHandled(ctx, member); err != nil {
			return err
		}
		reason := ReasonShut
		if !a.Present {
			reason = reasonGone
		}
		return q.ShutGroup(ctx, dbq.ShutGroupParams{AgentID: agent, ConversationID: &p.ID, Reason: reason})
	}
	return nil
}

// MoveGroup is that a group is known by another id from now on. It is the same
// conversation all the same, with all that was decided for it. Something may have come
// from there by the new id before, and made a conversation of its own: that one ends, and
// what is in it is in the first from then on. Told again it changes nothing.
func MoveGroup(ctx context.Context, tx pgx.Tx, via events.Via, was string, is Group, now time.Time) error {
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return err
	}
	old, err := q.GroupByChat(ctx, dbq.GroupByChatParams{Platform: via.Platform, ChatID: was})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && old.ChatID != was || was == is.ID {
		return nil // nobody knew it, or it is known by the new id already
	}
	if err != nil {
		return fmt.Errorf("the conversation of a group: %w", err)
	}
	other, err := q.GroupByChat(ctx, dbq.GroupByChatParams{Platform: via.Platform, ChatID: is.ID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("the conversation of a group: %w", err)
	}
	twice := err == nil && other.ConversationID != old.ConversationID
	if err := q.LapseGroupMessages(ctx, old.ConversationID); err != nil {
		return err
	}
	if twice {
		if err := merge(ctx, tx, old.ConversationID, other.ConversationID, now); err != nil {
			return fmt.Errorf("make group %s one with %s: %w", other.ConversationID, old.ConversationID, err)
		}
	}
	if err := q.SetGroupChat(ctx, dbq.SetGroupChatParams{ConversationID: old.ConversationID, PlatformName: via.Name, ChatID: is.ID, WasID: was, Apart: is.Apart}); err != nil {
		return err
	}
	if _, err := meetGroup(ctx, tx, via, is, now); err != nil { // for its name
		return err
	}
	if err := q.MoveOutgoing(ctx, dbq.MoveOutgoingParams{Was: was, ChatID: is.ID, Platform: via.Platform, Now: now}); err != nil {
		return err
	}
	if !twice {
		return nil
	}
	p, err := enter(ctx, tx, old.ConversationID)
	if err != nil {
		return err
	}
	all, err := q.AgentsInGroups(ctx, []uuid.UUID{p.ID})
	if err != nil {
		return err
	}
	for _, a := range all {
		if err := p.fit(ctx, tx, a.GroupAgent.AgentID, now); err != nil {
			return err
		}
	}
	return nil
}

// merge moves all that is in one group's conversation into another, and ends the first.
func merge(ctx context.Context, tx pgx.Tx, kept, dropped uuid.UUID, now time.Time) error {
	q := dbq.New(tx)
	to, err := members(ctx, tx, kept)
	if err != nil {
		return err
	}
	from, err := members(ctx, tx, dropped)
	if err != nil {
		return err
	}
	var steps []func() error
	for _, m := range from {
		i := slices.IndexFunc(to, func(o dbq.MembersOfRow) bool { return o.Who == m.Who })
		if i < 0 {
			steps = append(steps, func() error { return q.MoveMember(ctx, dbq.MoveMemberParams{Kept: kept, ID: m.ID}) })
			continue
		}
		same := to[i].ID
		steps = append(steps,
			func() error { return q.KeepRead(ctx, dbq.KeepReadParams{Kept: same, MemberID: m.ID}) },
			func() error { return q.MoveEventsOf(ctx, dbq.MoveEventsOfParams{Kept: same, MemberID: m.ID}) },
			func() error {
				return q.RenameMemberIn(ctx, dbq.RenameMemberInParams{MemberID: m.ID, Kept: same, ConversationID: dropped})
			},
			func() error { return q.MoveDeliveries(ctx, dbq.MoveDeliveriesParams{Kept: same, MemberID: m.ID}) },
			func() error { return q.MoveContexts(ctx, dbq.MoveContextsParams{Kept: same, Now: now, MemberID: m.ID}) },
			func() error { return q.MoveReminders(ctx, dbq.MoveRemindersParams{Kept: same, MemberID: m.ID}) },
			func() error { return q.DropWake(ctx, m.ID) },
			func() error { return q.SettleWake(ctx, same) },
			func() error { return q.DropMember(ctx, m.ID) },
		)
	}
	steps = append(steps,
		func() error { return q.MoveEvents(ctx, dbq.MoveEventsParams{Kept: kept, ConversationID: dropped}) },
		func() error {
			return q.MoveInvitations(ctx, dbq.MoveInvitationsParams{Kept: kept, ConversationID: dropped})
		},
		func() error {
			return q.MoveGroupAgents(ctx, dbq.MoveGroupAgentsParams{Kept: kept, ConversationID: dropped})
		},
		func() error {
			return q.MoveGroupWakes(ctx, dbq.MoveGroupWakesParams{Kept: kept, ConversationID: dropped})
		},
		func() error {
			return q.MoveGroupMemories(ctx, dbq.MoveGroupMemoriesParams{Kept: kept, ConversationID: dropped})
		},
		func() error { return q.DropGroupMemories(ctx, dropped) },
		func() error {
			return q.MoveWakeRules(ctx, dbq.MoveWakeRulesParams{Kept: kept, ConversationID: dropped})
		},
		func() error {
			return q.MoveListeners(ctx, dbq.MoveListenersParams{Kept: kept, ConversationID: dropped})
		},
		func() error {
			return q.MoveDriveDirectory(ctx, dbq.MoveDriveDirectoryParams{Kept: Directory(kept), Directory: Directory(dropped)})
		},
		func() error { return q.MoveNotices(ctx, dbq.MoveNoticesParams{Kept: kept, ConversationID: dropped}) },
		func() error { return q.DropGroupAgents(ctx, dropped) },
		func() error { return q.DropGroupChat(ctx, dropped) },
		func() error { return q.DropConversation(ctx, dropped) },
	)
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

// GroupOpen reports whether any agent may take part in a group now, and which conversation
// that is; Nil when nothing is known of the group.
func GroupOpen(ctx context.Context, q dbq.DBTX, platform, chat string) (bool, uuid.UUID, error) {
	c, err := dbq.New(q).GroupByChat(ctx, dbq.GroupByChatParams{Platform: platform, ChatID: chat})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, uuid.Nil, nil
	}
	if err != nil {
		return false, uuid.Nil, fmt.Errorf("the conversation of a group: %w", err)
	}
	there, err := members(ctx, q, c.ConversationID)
	return len(place{members: there}.agents()) > 0, c.ConversationID, err
}

// GroupHere is a group that an agent is in, as it reads of it.
type GroupHere struct {
	ID uuid.UUID
	// Name is what the group is called, and PlatformName what the platform is; Chat is the
	// platform's id for the group.
	Name, Platform, PlatformName, Chat string
	// Apart is as in Group.
	Apart bool
	// Self is what the agent's account is called there.
	Self string
	// Agents are the other agents that take part in it.
	Agents []Person
}

// Group is the group the agent is in.
func (c Call) Group(ctx context.Context, q dbq.DBTX) (GroupHere, error) {
	r, err := dbq.New(q).GroupChat(ctx, c.Conversation)
	if errors.Is(err, pgx.ErrNoRows) {
		return GroupHere{}, ErrNobody
	}
	if err != nil {
		return GroupHere{}, fmt.Errorf("read group %s: %w", c.Conversation, err)
	}
	there, err := members(ctx, q, c.Conversation)
	if err != nil {
		return GroupHere{}, err
	}
	p := place{members: there}
	others, err := c.others(ctx, q, p, true)
	if err != nil {
		return GroupHere{}, err
	}
	self := ""
	accounts, err := dbq.New(q).IMAccountsOf(ctx, c.Agent)
	for _, a := range accounts {
		if a.Platform == r.GroupChat.Platform {
			if self = Plain(a.Name, MaxTopic); a.Handle != "" {
				self = strings.TrimSpace(self + " (@" + Plain(a.Handle, maxHandle) + ")")
			}
		}
	}
	return GroupHere{
		ID: c.Conversation, Name: r.Topic, Platform: r.GroupChat.Platform, PlatformName: r.GroupChat.PlatformName, Chat: r.GroupChat.ChatID, Apart: r.GroupChat.Apart, Self: self,
		Agents: pick(others, func(o Person) bool { return !o.User && !o.Parted }),
	}, err
}

// TopicFor is the topic of the group that something goes to which the agent says now: that
// of the messages it is a reply to, or else of the last one it has heard in this wake. It is
// nil for the main one. What is said at once goes to one topic, so when they are in several
// it returns what to answer.
func (c Call) TopicFor(ctx context.Context, tx pgx.Tx, quoted []*events.Reply) (*events.Topic, *Result, error) {
	q := dbq.New(tx)
	in := func(e dbq.Event, err error) (*events.Topic, error) {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("where in %s something is said: %w", c.Conversation, err)
		}
		var m events.Message
		err = events.FromRow(e, nil).Decode(&m)
		return m.Topic, err
	}
	if len(quoted) == 0 {
		topic, err := in(q.LatestHeard(ctx, c.Member))
		return topic, nil, err
	}
	var first *events.Topic
	for i, r := range quoted {
		topic, err := in(q.MessageIn(ctx, dbq.MessageInParams{ConversationID: c.Conversation, ID: r.Event}))
		if err != nil {
			return nil, nil, err
		}
		if i == 0 {
			first = topic
		} else if (topic == nil) != (first == nil) || topic != nil && topic.ID != first.ID {
			return nil, &Result{Say: "quote_topics", Refused: true}, nil
		}
	}
	return first, nil, nil
}

// Named are the other agents in the group that something is for: those with these names,
// and whoever said what it is a reply to. It returns them as members, or what to answer
// when one is not there.
func (c Call) Named(ctx context.Context, tx pgx.Tx, to []string, quoted []*events.Reply) ([]uuid.UUID, []uuid.UUID, *Result, error) {
	p, err := enter(ctx, tx, c.Conversation)
	if err != nil {
		return nil, nil, nil, err
	}
	there, err := c.others(ctx, tx, p, true)
	if err != nil {
		return nil, nil, nil, err
	}
	there = pick(there, func(o Person) bool { return !o.User && !o.Parted })
	members, bad := p.named(there, to)
	if bad != nil {
		bad.Say = "group_not_here"
		return nil, nil, bad, nil
	}
	members = p.with(members, quoted, c.Member)
	var agents []uuid.UUID
	for _, m := range p.members {
		if slices.Contains(members, m.ID) {
			agents = append(agents, m.Who)
		}
	}
	return members, agents, nil, nil
}

// SayInGroup says something in the group the agent is in, one message after another: to
// everybody there, and to some of the other agents by name, who wake for it, or as a
// whisper to the user, which nobody else hears. Whether the agent may speak there is asked
// again now, and nobody changes that until the transaction ends.
func (c Call) SayInGroup(ctx context.Context, tx pgx.Tx, all []Saying, to []uuid.UUID, topic *events.Topic, whisper bool) (Result, error) {
	p, err := enter(ctx, tx, c.Conversation)
	if err != nil {
		return Result{}, err
	}
	if !p.group || p.of(c.Agent) == uuid.Nil {
		return Result{Say: "group_shut", Refused: true, Name: p.Topic}, nil
	}
	if whisper {
		to, topic = nil, nil
	}
	there, err := c.others(ctx, tx, p, true)
	if err != nil {
		return Result{}, err
	}
	c.whisper, c.topic = whisper, topic
	woken, err := p.woken(ctx, tx, there, to, events.OnMessage)
	if err != nil {
		return Result{}, err
	}
	said, err := c.sayAll(ctx, tx, p, all, events.Message{To: to}, !whisper)
	return Result{Say: "said", Name: p.Topic, Events: said, Woken: woken}, err
}

// How an agent stands in a group that it is told of.
const (
	GroupAllowed   = "allowed"
	GroupMuted     = "muted"
	GroupUndecided = "undecided"
	GroupBlocked   = "blocked" // its account has yet to leave
)

func standing(access string) string {
	if access == Undecided {
		return GroupUndecided
	}
	return access
}

// groups adds the groups that the agent's accounts are in to a list of its rooms: those it
// takes part in, or, with shut, the others. Strange is how many of those somebody else
// than the user has brought it into, on which nothing is decided: it is told of them
// nowhere else.
func (c Call) groups(ctx context.Context, q dbq.DBTX, shut bool, res *Result) error {
	rows, err := dbq.New(q).GroupsIn(ctx, c.Agent)
	if err != nil {
		return fmt.Errorf("the groups of agent %s: %w", c.Agent, err)
	}
	for _, r := range rows {
		open := r.Access == Allowed
		if open {
			res.OpenGroups++
		} else {
			res.ShutGroups++
		}
		if r.Access == Undecided && !r.ByUser {
			res.Strange++
		}
		if open != shut && len(res.Groups) < c.listed() {
			res.Groups = append(res.Groups, Listed{
				ID: Short(r.GroupChat.ConversationID), Topic: r.Topic, LastAt: r.LastAt, Platform: r.GroupChat.PlatformName, Noted: r.Noted,
				Group: true, Standing: standing(r.Access), Here: r.GroupChat.ConversationID == c.Conversation,
			})
		}
	}
	return nil
}

// FindGroup is a group that an agent's account is in, by as much of its id as the agent
// was given, or by its name when no two have it; none is found otherwise.
func FindGroup(ctx context.Context, q dbq.DBTX, agent uuid.UUID, which string) (dbq.FindGroupsRow, bool, error) {
	which = strings.TrimSpace(events.Clean(which))
	rows, err := dbq.New(q).FindGroups(ctx, dbq.FindGroupsParams{AgentID: agent, ID: strings.ToLower(which), Name: Plain(which, MaxTopic)})
	if err != nil {
		return dbq.FindGroupsRow{}, false, fmt.Errorf("a group of agent %s: %w", agent, err)
	}
	if len(rows) == 0 || len(rows) > 1 && !strings.HasPrefix(rows[0].Conversation.ID.String(), strings.ToLower(which)) {
		return dbq.FindGroupsRow{}, false, nil
	}
	return rows[0], true, nil
}

// groupMemoryChanged tells an agent that the user has changed what it keeps about a group.
// It is no reason to wake. One that never took part there reads it with the first wake.
func groupMemoryChanged(ctx context.Context, tx pgx.Tx, agent, conversation uuid.UUID, version int, text string, now time.Time) error {
	r, err := dbq.New(tx).GroupChat(ctx, conversation)
	if err != nil {
		return fmt.Errorf("read group %s: %w", conversation, err)
	}
	p, err := enter(ctx, tx, conversation)
	if err != nil {
		return err
	}
	member := p.ever(agent)
	if member == uuid.Nil {
		return nil
	}
	return alone(ctx, tx, member, "", now, func(uuid.UUID, string) events.New {
		return events.New{
			RequestID: fmt.Sprintf("group:%s:%s:%d", conversation, agent, version), Kind: events.KindGroup, At: now,
			Payload: events.Group{Group: conversation, Name: r.Topic, Platform: r.GroupChat.PlatformName, Keeps: &text},
		}
	})
}

// GroupChat is a group as the user sees it.
type GroupChat struct {
	ID uuid.UUID
	// Name is what the group is called, and PlatformName what the platform is.
	Name, Platform, PlatformName string
	// Agents are all that were ever brought in, in the order they first came.
	Agents []GroupAgent
	// LastAt and Unread are as in PrivateChat: what no agent was told is not among the
	// unread.
	LastAt time.Time
	Unread int
	// Recipient is the agent that the user whispers to when they name none; Nil when none
	// takes part.
	Recipient uuid.UUID
}

// GroupAgent is an agent in a group.
type GroupAgent struct {
	Agent uuid.UUID
	// Access is what the user decided, and Present whether its account is there now.
	Access  string
	Present bool
	// ByUser says that the user brought it in; otherwise Inviter is what whoever did is
	// called there, which is empty when the platform did not tell.
	ByUser           bool
	Inviter          string
	JoinedAt, NextAt time.Time
	// Self is the agent there, as in Room; its ID is Nil when it never took part.
	Self Member
}

// Group is one group; ErrNobody when there is none.
func (s *Store) Group(ctx context.Context, id uuid.UUID) (GroupChat, error) {
	all, err := s.listGroups(ctx, dbq.ListGroupsParams{ConversationID: &id, Most: 1})
	if err == nil && len(all) == 0 {
		return GroupChat{}, ErrNobody
	}
	if err != nil {
		return GroupChat{}, err
	}
	return all[0], nil
}

// Groups are those that an agent was ever brought into, those where something was said
// last first, and how often each can wake it within WakesWithin.
func (s *Store) Groups(ctx context.Context, agent uuid.UUID) ([]GroupChat, int, error) {
	a, err := dbq.New(s.pool).GetAgent(ctx, agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, ErrNobody
	}
	if err != nil {
		return nil, 0, fmt.Errorf("read agent %s: %w", agent, err)
	}
	all, err := s.listGroups(ctx, dbq.ListGroupsParams{AgentID: &agent, Most: maxContacts})
	return all, int(a.GroupLimit), err
}

func (s *Store) listGroups(ctx context.Context, which dbq.ListGroupsParams) ([]GroupChat, error) {
	q := dbq.New(s.pool)
	rows, err := q.ListGroups(ctx, which)
	if err != nil {
		return nil, fmt.Errorf("list the groups: %w", err)
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.GroupChat.ConversationID
	}
	agents, err := q.AgentsInGroups(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("who is in the groups: %w", err)
	}
	there, err := members(ctx, s.pool, ids...)
	if err != nil {
		return nil, err
	}
	out := make([]GroupChat, len(rows))
	for i, r := range rows {
		g := GroupChat{ID: ids[i], Name: r.Topic, Platform: r.GroupChat.Platform, PlatformName: r.GroupChat.PlatformName, LastAt: r.LastAt, Unread: int(r.Unread)}
		for _, a := range agents {
			if a.GroupAgent.ConversationID != g.ID {
				continue
			}
			one := GroupAgent{
				Agent: a.GroupAgent.AgentID, Access: a.GroupAgent.Access, Present: a.GroupAgent.Present, ByUser: a.ByUser, JoinedAt: a.GroupAgent.JoinedAt, NextAt: a.NextAt,
				Self: Member{ID: a.MemberID, Agent: a.GroupAgent.AgentID, Problem: a.Problem},
			}
			if !one.ByUser {
				one.Inviter = a.GroupAgent.InviterName
			}
			g.Agents = append(g.Agents, one)
		}
		p := place{Conversation: dbq.Conversation{ID: g.ID, RecipientID: r.RecipientID}, group: true}
		p.members = slices.DeleteFunc(slices.Clone(there), func(m dbq.MembersOfRow) bool { return m.ConversationID != g.ID })
		if one := p.recipient(); one != nil {
			g.Recipient = one.Who
		}
		out[i] = g
	}
	return out, nil
}

// GroupPerson is somebody from outside who said something in a group. They chose both
// names.
type GroupPerson struct {
	ID           uuid.UUID
	Name, Handle string
}

// PeopleIn are those of a group, in the order in which they first said something.
func (s *Store) PeopleIn(ctx context.Context, group uuid.UUID) ([]GroupPerson, error) {
	rows, err := dbq.New(s.pool).PeopleInGroup(ctx, group)
	if err != nil {
		return nil, fmt.Errorf("who is in group %s: %w", group, err)
	}
	out := make([]GroupPerson, len(rows))
	for i, r := range rows {
		out[i] = GroupPerson{ID: r.PersonID, Name: r.Called, Handle: r.Handle}
	}
	return out, nil
}

// SetGroupAccess decides on an agent in a group, from the next message on: what was said
// before is not brought to it later. What it is doing there ends when it may not take part
// any more. ErrNobody means that it was never in it.
func (s *Store) SetGroupAccess(ctx context.Context, group, agent uuid.UUID, access string) error {
	if !slices.Contains([]string{Undecided, Allowed, Muted, Blocked}, access) {
		return ErrInvalid
	}
	return s.decide(ctx, agent, func(tx pgx.Tx, _ dbq.Agent, now time.Time) error {
		q := dbq.New(tx)
		was, err := q.GroupAgent(ctx, dbq.GroupAgentParams{ConversationID: group, AgentID: agent})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNobody
		}
		if err != nil || was.Access == access {
			return err
		}
		if err := q.SetGroupAccess(ctx, dbq.SetGroupAccessParams{ConversationID: group, AgentID: agent, Access: access}); err != nil {
			return err
		}
		p, err := enter(ctx, tx, group)
		if err != nil {
			return err
		}
		if err := p.fit(ctx, tx, agent, now); err != nil {
			return err
		}
		g, err := q.GroupChat(ctx, group)
		if err != nil {
			return err
		}
		return note(ctx, tx, agent, events.New{RequestID: "group:" + uuid.NewString(), Kind: events.KindGroup, At: now, Payload: events.Group{
			Group: group, Name: g.Topic, Platform: g.GroupChat.PlatformName, Access: access,
		}})
	})
}

// SetGroupRules decides how often each group can wake an agent within WakesWithin.
func (s *Store) SetGroupRules(ctx context.Context, agent uuid.UUID, wakes int) error {
	if wakes < 1 || wakes > MaxWakes {
		return ErrInvalid
	}
	return s.decide(ctx, agent, func(tx pgx.Tx, _ dbq.Agent, _ time.Time) error {
		_, err := dbq.New(tx).SetGroupLimit(ctx, dbq.SetGroupLimitParams{AgentID: agent, Wakes: int32(wakes)}) //nolint:gosec // see above
		return err
	})
}

// GroupMemory are all versions of what an agent keeps about a group, the newest first.
// ErrNobody means that it was never in it.
func (s *Store) GroupMemory(ctx context.Context, group, agent uuid.UUID) ([]memory.Shared, error) {
	if _, err := dbq.New(s.pool).GroupAgent(ctx, dbq.GroupAgentParams{ConversationID: group, AgentID: agent}); errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNobody
	} else if err != nil {
		return nil, fmt.Errorf("agent %s in group %s: %w", agent, group, err)
	}
	return memory.GroupVersions(ctx, s.pool, agent, group)
}

// SetGroupMemory has the user change what an agent keeps about a group, from the version
// they saw. The agent is told what it is then. ErrNobody means that it was never in it, and
// memory.ErrChanged and memory.ErrLong are as there.
func (s *Store) SetGroupMemory(ctx context.Context, group, agent uuid.UUID, text string, seen int) error {
	return s.decide(ctx, agent, func(tx pgx.Tx, _ dbq.Agent, now time.Time) error {
		if _, err := dbq.New(tx).GroupAgent(ctx, dbq.GroupAgentParams{ConversationID: group, AgentID: agent}); errors.Is(err, pgx.ErrNoRows) {
			return ErrNobody
		} else if err != nil {
			return err
		}
		version, err := memory.SetGroup(ctx, tx, agent, group, text, seen, now)
		if err != nil || version == 0 {
			return err
		}
		return groupMemoryChanged(ctx, tx, agent, group, version, text, now)
	})
}
