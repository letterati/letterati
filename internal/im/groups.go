package im

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
)

// The groups that agents' accounts were brought into. What is said there is written down
// once, whichever account it comes to first (internal/rooms), and whoever writes there is
// told nothing by the core: only what the agents say goes there.

// groupKey is how the keys begin of what an account is given from a group: the same for
// all accounts where the ids are.
func groupKey(r dbq.ImAccount, chat string, apart bool) string {
	if apart {
		return "im:" + r.Platform + ":group:" + chat + ":" + r.Account + ":"
	}
	return "im:" + r.Platform + ":group:" + chat + ":"
}

// speaker is who speaks in a group. The user is known by their id alone: whoever speaks
// in the name of the group or of a channel has another one, and so it is not known that
// it is them.
func (s *Service) speaker(ctx context.Context, q *dbq.Queries, r dbq.ImAccount, p Person) (rooms.Speaker, error) {
	if p.Bot {
		ours, err := accountOf(ctx, q, r.Platform, p)
		if err != nil {
			return rooms.Speaker{}, err
		}
		if ours != nil {
			return rooms.Speaker{Agent: ours.AgentID}, nil
		}
	} else if r.PeerID != nil && *r.PeerID == p.ID {
		return rooms.Speaker{User: true}, nil
	}
	return rooms.Speaker{Key: keyOfPerson(p), Name: p.Name, Handle: p.Handle}, nil
}

// accountOf is the account of an agent's that somebody on a platform is; nil when it is
// none.
func accountOf(ctx context.Context, q *dbq.Queries, platform string, p Person) (*dbq.ImAccount, error) {
	for _, id := range []string{p.ID, p.Key} {
		if id == "" {
			continue
		}
		r, err := q.OurIMAccount(ctx, dbq.OurIMAccountParams{Platform: platform, Account: id})
		if err == nil {
			return &r, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("whose account this is: %w", err)
		}
	}
	return nil, nil
}

// inGroup is a message from a group, as internal/rooms takes it.
func (s *Service) inGroup(ctx context.Context, q *dbq.Queries, r dbq.ImAccount, m taken, by rooms.Speaker) (rooms.HeardInGroup, error) {
	out := rooms.HeardInGroup{
		Agent: r.AgentID, Account: r.ID, Via: s.via(r), Group: rooms.Group{ID: m.In.ID, Name: m.In.Name, Apart: m.In.Apart}, By: by, Meant: m.Meant, ToAll: m.ToAll,
		Text: m.Text, Written: m.Text, Files: m.files, Named: m.named, Stickers: m.stickers, Emoji: m.emoji, Voice: m.voice, Unshown: m.Other, ForwardedFrom: originOf(r, m.Forwarded),
		ID: m.ID, Request: groupKey(r, m.In.ID, m.In.Apart) + m.ID, At: m.At,
	}
	if m.voice != "" {
		out.Written = m.written
	}
	if m.Topic != nil {
		out.Topic = &events.Topic{ID: m.Topic.ID, Name: m.Topic.Name}
	}
	if to := m.ReplyTo; to != nil {
		out.ReplyTo = &rooms.ReplyTo{Text: to.Text, Own: to.Own, ForwardedFrom: originOf(r, to.Forwarded), Platform: r.Platform}
		if to.From != nil {
			who, err := s.speaker(ctx, q, r, *to.From)
			if err != nil {
				return out, err
			}
			out.ReplyTo.From = &who
		}
		event, err := q.FromGroupPlatform(ctx, dbq.FromGroupPlatformParams{
			Key: groupKey(r, m.In.ID, m.In.Apart), ID: to.ID, AccountID: r.ID, Apart: m.In.Apart, Platform: r.Platform, ChatID: m.In.ID,
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return out, fmt.Errorf("what message is replied to: %w", err)
		}
		if out.ReplyTo.Event = event; to.Part != "" {
			out.ReplyTo.Text, out.ReplyTo.Part = to.Part, true
		}
	}
	return out, nil
}

// fetchInGroup is fetch for what is said in a group. Its files are fetched once, when any
// agent takes part there: of those that nobody is given nothing but the names is taken in.
// Nobody is told when one does not get here, and the user's own are no exception, for the
// others would read that.
func (s *Service) fetchInGroup(ctx context.Context, log *slog.Logger, q *dbq.Queries, from source, m taken) (taken, bool, error) {
	r := from.r
	a, err := q.AgentOnIM(ctx, r.AgentID)
	if err != nil || a.GoodbyeAt != nil {
		return m, false, err
	}
	open, group, err := rooms.GroupOpen(ctx, s.Pool, r.Platform, m.In.ID)
	if err != nil {
		return m, false, err
	}
	if open {
		by, err := s.speaker(ctx, q, r, m.From)
		if err != nil {
			return m, false, err
		}
		said, err := s.inGroup(ctx, q, r, m, by)
		if err != nil {
			return m, false, err
		}
		known, err := rooms.KnownInGroup(ctx, s.Pool, said)
		if err != nil {
			return m, false, err
		}
		open = !known && by.Agent == uuid.Nil
	}
	return s.fetchFor(ctx, log, from, m, open, group)
}

// hearInGroup is hear for what comes from a group.
func (s *Service) hearInGroup(ctx context.Context, tx pgx.Tx, q *dbq.Queries, r dbq.ImAccount, m taken) error {
	via, now := s.via(r), s.Clock.Now()
	if m.In.Was != "" {
		if err := rooms.MoveGroup(ctx, tx, via, m.In.Was, rooms.Group{ID: m.In.ID, Name: m.In.Name, Apart: m.In.Apart}, now); err != nil {
			return err
		}
	}
	a, err := q.AgentOnIM(ctx, r.AgentID)
	if err != nil {
		return err
	}
	if m.Stands != nil {
		// Also while nobody is paired: when the user is, it is known that it was them.
		brought, err := rooms.StandInGroup(ctx, tx, rooms.Stood{
			Agent: r.AgentID, Via: via, Group: rooms.Group{ID: m.In.ID, Name: m.In.Name, Apart: m.In.Apart}, In: *m.Stands,
			By: m.From.ID, Name: m.From.Name, ByUser: r.PeerID != nil && *r.PeerID == m.From.ID && a.GoodbyeAt == nil, At: m.At,
		}, now)
		if err != nil || brought == uuid.Nil {
			return err
		}
		g, err := q.GroupChat(ctx, brought)
		if err != nil {
			return err
		}
		_, err = s.sayOf(ctx, q, r, fmt.Sprintf("im:invited:%s:%s:%d", r.ID, brought, m.At.UnixMicro()), nil, sayInvited, g.Topic)
		return err
	}
	if m.ID == "" || r.PeerID == nil || a.GoodbyeAt != nil {
		return nil
	}
	by, err := s.speaker(ctx, q, r, m.From)
	if err != nil {
		return err
	}
	if by.Agent != uuid.Nil {
		return s.ownInGroup(ctx, q, r, m)
	}
	if by.User {
		// They are there, and not at the web. It is not where they talk with the agent,
		// though, which writes to them where they last did.
		at := now
		if m.At.Before(now) {
			at = m.At
		}
		s.Presence.Elsewhere(at)
	}
	said, err := s.inGroup(ctx, q, r, m, by)
	if err != nil {
		return err
	}
	return rooms.HearInGroup(ctx, tx, said, now)
}

// ownInGroup is something that an agent said, as another one's account is given it. It was
// written down when it was said. Where each account has other ids, this is how the other
// one learns by which it can reply to it.
func (s *Service) ownInGroup(ctx context.Context, q *dbq.Queries, r dbq.ImAccount, m taken) error {
	by, err := accountOf(ctx, q, r.Platform, m.From)
	if err != nil || by == nil || by.ID == r.ID || !m.In.Apart {
		return err
	}
	event, err := q.SaidByAccount(ctx, dbq.SaidByAccountParams{By: by.ID, ChatID: m.In.ID, Text: m.Text, AccountID: r.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("what another agent said: %w", err)
	}
	_, err = q.NoteGroupMessage(ctx, dbq.NoteGroupMessageParams{AccountID: r.ID, PlatformID: m.ID, EventID: event, SaidAt: m.At})
	return err
}

// RouteGroup is where something goes that an agent says in a group, in the transaction
// that says it. named are the other agents that it is for: there it begins with their
// names, which is how people see whom it is for.
func (s *Service) RouteGroup(ctx context.Context, tx pgx.Tx, agent uuid.UUID, g rooms.GroupHere, topic *events.Topic, named []uuid.UUID) (Route, error) {
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return Route{}, err
	}
	r, err := s.find(ctx, q, agent, g.Platform)
	if errors.Is(err, ErrNone) {
		return Route{Why: WhyDisconnected, Platform: g.PlatformName}, nil
	}
	if err != nil {
		return Route{}, err
	}
	via := s.via(r)
	if r.PeerID == nil {
		return Route{Why: WhyUnpaired, Platform: via.Name}, nil
	}
	to := Route{Via: &via, Platform: via.Name, Stuck: r.Problem != "", account: r.ID, agent: agent, peer: &g.Chat, group: true}
	if topic != nil {
		to.topic = topic.ID
	}
	for _, other := range named {
		o, err := s.find(ctx, q, other, g.Platform)
		if errors.Is(err, ErrNone) {
			continue
		}
		if err != nil {
			return Route{}, err
		}
		if name := cmp.Or(o.Handle, rooms.Plain(o.Name, maxName)); name != "" {
			to.named = append(to.named, "@"+name)
		}
	}
	return to, nil
}

// calling is what is sent of the first words to the agents they are for: it names those
// whom the words do not.
func (r Route) calling(text string) string {
	low := strings.ToLower(text)
	missing := slices.DeleteFunc(slices.Clone(r.named), func(name string) bool { return strings.Contains(low, strings.ToLower(name)) })
	if text == "" || len(missing) == 0 {
		return text
	}
	return strings.Join(missing, " ") + " " + text
}

// onGroupPlatform is onPlatform in a group, by the id that the platform has for it now.
func onGroupPlatform(ctx context.Context, q *dbq.Queries, r dbq.ImAccount, chat string, event int64) (id string, there bool, err error) {
	g, err := q.GroupByChat(ctx, dbq.GroupByChatParams{Platform: r.Platform, ChatID: chat})
	if err == nil {
		id, err = q.OnGroupPlatform(ctx, dbq.OnGroupPlatformParams{
			Key: groupKey(r, g.ChatID, g.Apart), EventID: event, AccountID: r.ID, Apart: g.Apart, Platform: r.Platform, ChatID: g.ChatID,
		})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("where message %d is: %w", event, err)
	}
	return id, true, nil
}

// again is when something is to be tried again that did not work.
type again struct {
	wait time.Duration
	due  time.Time
}

func (a *again) after(now time.Time, least time.Duration) {
	a.wait = min(max(2*a.wait, firstWait), lastWait)
	a.due = now.Add(max(a.wait, least))
}

// attend does what an account has to do about the groups it is in, besides speaking there:
// it leaves those that the user has shut its agent out of, again whenever it is brought
// back, and asks whether it is given all that is said in the others. What is to be left
// is in the database until the account is not there any more.
func (s *Service) attend(ctx context.Context, log *slog.Logger, adapter Adapter, r dbq.ImAccount, c Connection) {
	leaving, hearing, asked := map[uuid.UUID]*again{}, again{}, false
	for ctx.Err() == nil {
		ring, q, sleep := s.Bell.Next(), dbq.New(s.Pool), longestSleep
		rows, err := q.GroupsToLeave(ctx, dbq.GroupsToLeaveParams{AgentID: r.AgentID, Platform: r.Platform})
		if err != nil && ctx.Err() == nil {
			log.Error("look for groups that an account is to leave", "err", err)
		}
		for _, g := range rows {
			now := s.Clock.Now()
			try := leaving[g.ConversationID]
			if try == nil {
				try = &again{}
				leaving[g.ConversationID] = try
			}
			if !try.due.After(now) {
				done, after, err := s.leave(ctx, adapter, r, c, g.ChatID)
				if ctx.Err() != nil {
					return
				}
				if done && err == nil {
					delete(leaving, g.ConversationID)
					continue
				}
				log.Warn("a messaging account has yet to leave a group", "group", g.ConversationID, "err", err)
				try.after(now, after)
			}
			sleep = min(sleep, max(try.due.Sub(now), 0))
		}
		if !asked && !hearing.due.After(s.Clock.Now()) {
			in, err := q.GroupsPresent(ctx, dbq.GroupsPresentParams{AgentID: r.AgentID, Platform: r.Platform})
			if err == nil && len(in) > 0 {
				err = s.hears(ctx, adapter, r, c)
				asked = err == nil
			}
			if err != nil && ctx.Err() == nil {
				log.Warn("a messaging account cannot tell what it hears in groups", "err", err)
				hearing.after(s.Clock.Now(), 0)
			}
		}
		if !asked && hearing.wait > 0 {
			sleep = min(sleep, max(hearing.due.Sub(s.Clock.Now()), 0))
		}
		select {
		case <-ctx.Done():
		case <-ring:
		case <-s.Clock.After(sleep):
		}
	}
}

// leave has an account leave a group, and writes down that it is not there. A group that
// has another id by now is to be left by that.
func (s *Service) leave(ctx context.Context, adapter Adapter, r dbq.ImAccount, c Connection, chat string) (done bool, after time.Duration, err error) {
	asked, stop := context.WithTimeout(ctx, maxAsked)
	a := adapter.Leave(asked, c, chat)
	stop()
	switch {
	case a.Outcome == Sent:
		return true, 0, s.write(ctx, func(tx pgx.Tx, _ *dbq.Queries) error {
			_, err := rooms.StandInGroup(ctx, tx, rooms.Stood{Agent: r.AgentID, Via: s.via(r), Group: rooms.Group{ID: chat}}, s.Clock.Now())
			return err
		})
	case a.Outcome == NotNow && a.Moved != "" && a.Moved != chat:
		// Whatever has changed rings, and it is asked again by the new id then.
		return true, 0, s.write(ctx, func(tx pgx.Tx, _ *dbq.Queries) error {
			return rooms.MoveGroup(ctx, tx, s.via(r), chat, rooms.Group{ID: a.Moved}, s.Clock.Now())
		})
	}
	return false, a.After, nil
}

// maxAsked is how long a platform has to answer what is only asked about a group.
const maxAsked = time.Minute

// hears asks whether an account is given all that is said in groups, and writes that down.
func (s *Service) hears(ctx context.Context, adapter Adapter, r dbq.ImAccount, c Connection) error {
	asked, stop := context.WithTimeout(ctx, maxAsked)
	all, err := adapter.HearsGroups(asked, c)
	stop()
	if err != nil {
		return err
	}
	n, err := dbq.New(s.Pool).SetHearsGroups(ctx, dbq.SetHearsGroupsParams{ID: r.ID, Credential: r.Credential, Hears: all})
	if n > 0 {
		s.Changed()
	}
	return err
}

// CheckHearing asks all platforms on which an agent has an account whether that is given
// all that is said in groups.
func (s *Service) CheckHearing(ctx context.Context, agent uuid.UUID) error {
	rows, err := s.accounts(ctx, dbq.New(s.Pool), agent)
	if err != nil {
		return err
	}
	for _, r := range rows {
		adapter := s.Adapters[r.Platform]
		if adapter == nil {
			continue
		}
		c := Connection{Account: r.Account, Cursor: r.Cursor}
		if c.Credential, err = s.Vault.Open(sealedAs(r.Platform, r.Account), r.Credential); err != nil {
			return fmt.Errorf("the credential of %s: %w", r.Platform, err)
		}
		if err := s.hears(ctx, adapter, r, c); err != nil {
			return err
		}
	}
	return nil
}

// Deafness is a platform that does not give an agent's account all that is said in groups.
// Account is what the platform knows that by.
type Deafness struct{ Platform, Name, Account string }

// Deaf are the platforms that do not give an agent's account all that is said in groups;
// those of which that is not known yet are not among them.
func (s *Service) Deaf(ctx context.Context, agent uuid.UUID) ([]Deafness, error) {
	rows, err := s.accounts(ctx, dbq.New(s.Pool), agent)
	if err != nil {
		return nil, err
	}
	var out []Deafness
	for _, r := range rows {
		if r.HearsGroups != nil && !*r.HearsGroups {
			out = append(out, Deafness{Platform: r.Platform, Name: s.via(r).Name, Account: r.Account})
		}
	}
	return out, nil
}
