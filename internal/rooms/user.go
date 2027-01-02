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
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
)

// Store does what the user does with rooms, and reads them.
type Store struct {
	pool  *pgxpool.Pool
	clock clock.Clock
	bell  *bell.Bell

	// Title has a room get a title that the user has just opened with a message, by the
	// models of an agent, or with uuid.Nil the default ones. Without it the room goes on
	// being called by how the message begins.
	Title func(ctx context.Context, tx pgx.Tx, room, agent uuid.UUID, now time.Time) error
}

// New returns a store. It rings b when something changed.
func New(pool *pgxpool.Pool, c clock.Clock, b *bell.Bell) *Store {
	return &Store{pool: pool, clock: c, bell: b}
}

// UserRequest is the request id of what the user said, before the page's own.
const UserRequest = "user:"

// NudgeRequest is the same of a nudge.
const NudgeRequest = "nudge:"

// late is how old something said elsewhere has to be for its own time to count.
// Before that it is said now: other clocks are not this one, and some only know
// seconds.
const late = time.Minute

// Said is something the user says in a conversation.
type Said struct {
	Conversation uuid.UUID
	// ID is the page's own for it. It counts once, however often it comes.
	ID   uuid.UUID
	Text string
	// Marks are where the page found files, and the names of some of those it is for, each by
	// their own id as in To, or by Nil for everybody. Of anybody else they do not count.
	Marks []events.Mark
	TZ    string
	// To are the agents and coding agents it is for, by their own ids. With none it
	// is for whoever the user speaks to there, unless All says that it is for
	// everybody.
	To  []uuid.UUID
	All bool
	// Joining are agents that are not in the room and come into it with this, which is
	// for them too, and JoiningCoding a coding agent that does. It is said and they are
	// there, or neither.
	Joining       []uuid.UUID
	JoiningCoding *Coming
	// Files are sent along, and may be all there is to it.
	Files []uuid.UUID
	// ReplyTo is the message that it is a reply to, if it is one. In a room it is then for
	// whoever said that, besides those it names.
	ReplyTo *ReplyTo

	// Via is the messaging platform it was said on; nil for the web. Request then
	// stands for ID, and At is when it was said there, which may be long ago.
	Via     *events.Via
	Request string
	At      time.Time
	// Voice is what became of a voice message (events.File), which is the one file
	// that it has; empty for anything else.
	Voice string
	// Stickers are what some of the files are, by the ids of these, and Emoji the pictures of
	// the custom emoji in the text.
	Stickers map[uuid.UUID]events.Sticker
	Emoji    []events.File
	// Named are the stickers of which nothing more is known.
	Named []events.NamedFile
	// ForwardedFrom is where it was first, when the user has forwarded it.
	ForwardedFrom *events.Origin
}

func (m *Said) clean() error {
	typed := m.Text
	m.Text, m.TZ = events.Clean(m.Text), events.Zone(m.TZ)
	if m.Via == nil {
		m.Text = events.Untagged(m.Text) // a page has no custom emoji to give
	}
	if m.Text != typed {
		m.Marks = nil // they are somewhere else now, and it says the same without them
	}
	if m.Text == "" && len(m.Files)+len(m.Named) == 0 || len(m.Files) > events.MaxFiles || utf8.RuneCountInString(m.Text) > maxText {
		return ErrInvalid
	}
	return nil
}

// take takes the files of a message, and says of each what it is besides: a voice message,
// or a sticker.
func take(ctx context.Context, tx pgx.Tx, ids []uuid.UUID, stickers map[uuid.UUID]events.Sticker, voice string) ([]events.File, error) {
	sent, ok, err := events.Take(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrFiles
	}
	if voice != "" && len(sent) == 1 {
		sent[0].Voice = voice
	}
	for i, f := range sent {
		if s, ok := stickers[f.ID]; ok {
			sent[i].Sticker = &s
		}
	}
	return sent, nil
}

// Say records what the user says, in a main conversation or in a room, and
// delivers it. A room that was put away is back with it, and one that failed
// tries again. In a private chat it is a whisper to the agent, and
// ErrNobody when the external person may not talk with it. In a group it is one to a single
// agent, which it names, and ErrInvalid when that one may not take part there.
func Say(ctx context.Context, tx pgx.Tx, m Said, now time.Time) error {
	if err := m.clean(); err != nil {
		return err
	}
	p, err := enter(ctx, tx, m.Conversation)
	if err != nil {
		return err
	}
	if p.shut {
		return ErrNobody
	}
	request := UserRequest + m.ID.String()
	if m.Via != nil {
		request = m.Request
	}
	if known, err := dbq.New(tx).HasEvent(ctx, request); err != nil || known {
		return err // and its files are part of it
	}
	sent, err := take(ctx, tx, m.Files, m.Stickers, m.Voice)
	if err != nil {
		return err
	}
	if err := p.join(ctx, tx, m.Joining, m.JoiningCoding, now); err != nil {
		return err
	}
	w := words{by: p.user(), byUser: true, at: now}
	w.all = m.All && len(m.To) == 0
	named := m.To
	if !w.all {
		named = slices.Concat(named, m.Joining)
		if m.JoiningCoding != nil {
			named = append(named, m.JoiningCoding.ID)
		}
	}
	if p.main || p.outside() {
		named, w.all = nil, m.All && !p.group // only one hears what the user says there
	}
	for _, one := range named {
		if member := p.of(one); member != uuid.Nil && member != w.by && !slices.Contains(w.to, member) {
			w.to = append(w.to, member)
		}
	}
	reply, err := p.replied(ctx, tx, m.ReplyTo, w.by)
	if err != nil {
		return err
	}
	if p.group {
		// It says itself to whom, so that nothing is told to another one than the page showed.
		if len(m.To) != 1 || m.All || p.of(m.To[0]) == uuid.Nil {
			return ErrInvalid
		}
		w.to, w.whisper = []uuid.UUID{p.of(m.To[0])}, true
		if reply, err = p.unlessOthers(ctx, tx, reply, w.to[0]); err != nil {
			return err
		}
	} else if one := p.answers(reply, w.by); one != uuid.Nil && !w.all && !slices.Contains(w.to, one) {
		w.to = append(w.to, one)
	}
	if len(named) == 0 && len(w.to) == 0 && !w.all {
		if one := p.recipient(); one != nil {
			w.to = []uuid.UUID{one.ID}
		}
	}
	msg := events.Message{Text: m.Text, Emoji: m.Emoji, Files: sent, Named: m.Named, ReplyTo: reply, Via: m.Via, ForwardedFrom: m.ForwardedFrom, Whisper: p.outside()}
	// Whom it is for is a matter only where there are several. In a group others may come,
	// and none of them is ever to find it.
	if len(p.others()) > 1 || len(named) > 0 || p.group {
		msg.To, msg.All = w.to, w.all
	}
	for _, one := range m.Marks {
		if one.File == nil && one.Member != uuid.Nil {
			if one.Member = p.of(one.Member); one.Member == uuid.Nil {
				continue // or it would name everybody
			}
		}
		msg.Marks = append(msg.Marks, one)
	}
	n := events.New{
		RequestID: request, Kind: events.KindMessage, Conversation: p.ID, Author: w.by,
		Payload: msg, At: now, TZ: m.TZ,
	}
	if m.Via != nil {
		// No platform tells where the user is.
		if n.TZ, err = dbq.New(tx).UserZone(ctx); err != nil {
			return err
		}
		if now.Sub(m.At) > late {
			n.At = m.At
		}
	}
	var fresh bool
	w.event, fresh, err = events.Record(ctx, tx, n)
	if err != nil || !fresh {
		return err
	}
	// Whoever it was for may have left since the page was drawn, or may not hear
	// anything any more. The others have not been asked.
	coding, there := p.coding(), p.agents()
	if coding != nil && coding.Awake {
		there = append(there, coding.ID)
	}
	if !w.all {
		there = slices.DeleteFunc(there, func(one uuid.UUID) bool { return !slices.Contains(w.to, one) })
	}
	if w.by == uuid.Nil || len(there) == 0 {
		return ErrNobody
	}
	q := dbq.New(tx)
	if coding != nil {
		// Whoever this is for: the user may have done something about it.
		if err := q.ClearCodingProblem(ctx, coding.Who); err != nil {
			return err
		}
	}
	if err := q.Reopen(ctx, p.ID); err != nil {
		return fmt.Errorf("open room %s again: %w", p.ID, err)
	}
	if _, err := q.MarkRead(ctx, dbq.MarkReadParams{EventID: w.event, ConversationID: &p.ID}); err != nil {
		return err
	}
	return p.tell(ctx, tx, w)
}

// unlessOthers is what the user replies to in a group with a whisper to an agent, but for a
// whisper between them and another one, of which this one is not to know.
func (p place) unlessOthers(ctx context.Context, q dbq.DBTX, r *events.Reply, one uuid.UUID) (*events.Reply, error) {
	if r == nil || !r.Whisper {
		return r, nil
	}
	i := slices.IndexFunc(p.members, func(m dbq.MembersOfRow) bool { return m.ID == one })
	found, err := dbq.New(q).MayFind(ctx, dbq.MayFindParams{EventID: r.Event, AgentID: p.members[i].Who})
	if err != nil {
		return nil, fmt.Errorf("who may see message %d: %w", r.Event, err)
	}
	if !found {
		return nil, nil
	}
	return r, nil
}

// change does something about a room, which a main conversation is not, nor one with
// people from outside.
func (s *Store) change(ctx context.Context, room uuid.UUID, fn func(tx pgx.Tx, p place, now time.Time) error) error {
	return s.within(ctx, room, func(tx pgx.Tx, p place, now time.Time) error {
		if p.outside() || p.main {
			return ErrNobody
		}
		return fn(tx, p, now)
	})
}

// within does something about any conversation.
func (s *Store) within(ctx context.Context, room uuid.UUID, fn func(tx pgx.Tx, p place, now time.Time) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := enter(ctx, tx, room)
		if err != nil {
			return err
		}
		if p.user() == uuid.Nil {
			return ErrNobody
		}
		return fn(tx, p, s.clock.Now())
	})
	if errors.Is(err, ErrNobody) || errors.Is(err, ErrInvalid) || errors.Is(err, ErrPlaced) {
		return err
	}
	if err != nil {
		return fmt.Errorf("change room %s: %w", room, err)
	}
	s.bell.Ring()
	return nil
}

// Opening is a room the user opens. The page makes its id, so that one sent
// twice is one room.
type Opening struct {
	ID uuid.UUID
	// With are the agents. The user speaks to the first of them, or else to the
	// coding agent.
	With []uuid.UUID
	Text string
	TZ   string
	// Files are sent along with the first message.
	Files []uuid.UUID
	// Place is where the room works, if that is said.
	Place Place
}

// Open opens a room with agents that are awake, and says the first message
// there. The room is called by how that begins until it has a title (Store.Title), or by
// its first file, and in any case until somebody gives it a name.
func (s *Store) Open(ctx context.Context, o Opening) error {
	return s.open(ctx, o, func(tx pgx.Tx) ([]Person, error) { return meeting(ctx, tx, o.With) })
}

// OpenCoding opens a room with a coding agent, whose place becomes the room's, and
// with the agent there is in With, if any. None is made when there is such a room
// already.
func (s *Store) OpenCoding(ctx context.Context, o Opening, c Coming) error {
	o.Place = c.Place
	return s.open(ctx, o, func(tx pgx.Tx) ([]Person, error) {
		// There may be no agent yet, and then nobody has made the user.
		if _, err := dbq.New(tx).PutUser(ctx, dbq.PutUserParams{ID: uuid.New(), Now: s.clock.Now()}); err != nil {
			return nil, err
		}
		there, err := meeting(ctx, tx, o.With)
		if err != nil {
			return nil, err
		}
		return append(there, Person{ID: c.ID, Coding: true}), c.Make(tx)
	})
}

// meeting is the user with some agents, none of them dormant.
func meeting(ctx context.Context, tx pgx.Tx, with []uuid.UUID) ([]Person, error) {
	all, err := People(ctx, tx, "", "")
	there := pick(all, func(p Person) bool { return p.User || !p.Dormant && slices.Contains(with, p.ID) })
	asked := map[uuid.UUID]bool{}
	for _, id := range with {
		asked[id] = true
	}
	if err == nil && len(there) != len(asked)+1 { // one of them cannot come, or is nobody
		err = ErrNobody
	}
	return there, err
}

func (s *Store) open(ctx context.Context, o Opening, who func(pgx.Tx) ([]Person, error)) error {
	first := Said{Conversation: o.ID, ID: o.ID, Text: o.Text, TZ: o.TZ, Files: o.Files}
	if err := first.clean(); err != nil || o.ID == uuid.Nil {
		return ErrInvalid
	}
	line, _, _ := strings.Cut(first.Text, "\n")
	topic := Plain(line, fromText)
	if topic == "" {
		topic = Plain(first.Text, fromText)
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := dbq.New(tx).LockInstallation(ctx); err != nil {
			return err
		}
		if _, err := dbq.New(tx).GetConversation(ctx, o.ID); !errors.Is(err, pgx.ErrNoRows) {
			return err // it is open
		}
		there, err := who(tx)
		if err != nil {
			return err
		}
		if topic == "" && len(o.Files) > 0 {
			sent, ok, err := events.Take(ctx, tx, o.Files)
			if err != nil {
				return err
			}
			if !ok {
				return ErrFiles
			}
			topic = Plain(sent[0].Name, fromText)
		}
		var to uuid.UUID
		if len(o.With) > 0 {
			to = o.With[0]
		}
		now := s.clock.Now()
		p, _, err := open(ctx, tx, o.ID, topic, nil, there, to, now)
		if err != nil {
			return err
		}
		if err := p.put(ctx, tx, o.Place); err != nil {
			return err
		}
		if s.Title != nil && strings.TrimSpace(first.Text) != "" {
			if err := s.Title(ctx, tx, o.ID, to, now); err != nil {
				return err
			}
		}
		return Say(ctx, tx, first, now)
	})
	if errors.Is(err, ErrNobody) || errors.Is(err, ErrFiles) {
		return err
	}
	if err != nil {
		return fmt.Errorf("open a room: %w", err)
	}
	s.bell.Ring()
	return nil
}

// Invite brings an agent that can hear into a room, and wakes it there. One
// that is there already stays as it is, and beside a coding agent there is no
// room for a second.
func (s *Store) Invite(ctx context.Context, room, agent uuid.UUID) error {
	return s.change(ctx, room, func(tx pgx.Tx, p place, now time.Time) error {
		if p.of(agent) != uuid.Nil {
			return nil
		}
		all, err := People(ctx, tx, "", "")
		if err != nil {
			return err
		}
		one := pick(all, func(o Person) bool { return o.ID == agent && !o.User && !o.Dormant })
		if len(one) == 0 || p.coding() != nil && slices.ContainsFunc(p.members, func(m dbq.MembersOfRow) bool { return m.Present && m.Kind == kindAgent }) {
			return ErrNobody
		}
		return p.invite(ctx, tx, one[0], p.user(), now)
	})
}

// InviteCoding brings a coding agent into a room. It has nothing to do yet, and
// nobody wakes. One that is there already stays as it is. ErrNobody means that none
// can come: one is there, or two agents are, or the room is archived.
func (s *Store) InviteCoding(ctx context.Context, room uuid.UUID, c Coming) error {
	return s.change(ctx, room, func(tx pgx.Tx, p place, now time.Time) error {
		if p.of(c.ID) != uuid.Nil {
			return nil
		}
		if p.noCoding() != "" {
			return ErrNobody
		}
		return p.inviteCoding(ctx, tx, c, p.user(), now)
	})
}

// inviteCoding brings a coding agent into the room. That wakes nobody: it is given
// what was said before with the first thing that is for it (internal/codingagent).
func (p *place) inviteCoding(ctx context.Context, tx pgx.Tx, c Coming, by uuid.UUID, now time.Time) error {
	if err := p.put(ctx, tx, c.Place); err != nil {
		return err
	}
	if err := c.Make(tx); err != nil {
		return err
	}
	member, err := p.bring(ctx, tx, Person{ID: c.ID, Coding: true}, now)
	if err != nil {
		return err
	}
	return p.announce(ctx, tx, events.KindJoined, events.Member{Member: member}, by, uuid.Nil, now)
}

func (p *place) invite(ctx context.Context, tx pgx.Tx, one Person, by uuid.UUID, now time.Time) error {
	member, err := p.bring(ctx, tx, one, now)
	if err != nil {
		return err
	}
	return p.announce(ctx, tx, events.KindJoined, events.Member{Member: member}, by, member, now)
}

// Remove takes an agent or the coding agent out of a room, for the user. What it is
// doing there ends. The room stays open when nobody but the user is left.
func (s *Store) Remove(ctx context.Context, room, who uuid.UUID) error {
	return s.change(ctx, room, func(tx pgx.Tx, p place, now time.Time) error {
		for _, m := range p.members {
			if m.Who != who || !m.Present {
				continue
			}
			if m.Kind == kindUser {
				return ErrInvalid
			}
			return p.remove(ctx, tx, m, p.user(), now)
		}
		return nil
	})
}

// SpeakTo makes an agent or a coding agent the one the user speaks to in a room, or
// whispers to in a group, from now on when they name nobody. ErrNobody means that it is not there, or away.
func (s *Store) SpeakTo(ctx context.Context, room, who uuid.UUID) error {
	return s.within(ctx, room, func(tx pgx.Tx, p place, _ time.Time) error {
		one := p.here(who)
		if one == nil || p.main || p.private {
			return ErrNobody
		}
		return p.speakTo(ctx, tx, one.ID)
	})
}

// here is an agent or a coding agent that is there and not away; nil when it is
// not.
func (p place) here(who uuid.UUID) *dbq.MembersOfRow {
	others := p.others()
	if i := slices.IndexFunc(others, func(m *dbq.MembersOfRow) bool { return m.Who == who && !away(*m) }); i >= 0 {
		return others[i]
	}
	return nil
}

// Nudge asks an agent or a coding agent in a room to look now at what it has not
// seen, without saying anything. id is the page's own for it, and it counts once.
// Nobody else is told. It is as good as a word of the user's: agents are as quick
// again as at first. But it brings no archived room back, which ErrNobody means as
// well as that the one is not there or is away.
//
// While it has yet to see one, another adds nothing but that it tries again, if
// something was in its way.
func (s *Store) Nudge(ctx context.Context, room, id, who uuid.UUID, tz string) error {
	return s.change(ctx, room, func(tx pgx.Tx, p place, now time.Time) error {
		q, request := dbq.New(tx), NudgeRequest+id.String()
		if known, err := q.HasEvent(ctx, request); err != nil || known {
			return err
		}
		one := p.here(who)
		if one == nil || p.ArchivedAt != nil {
			return ErrNobody
		}
		if one.Kind == kindCoding {
			if err := q.ClearCodingProblem(ctx, one.Who); err != nil {
				return err
			}
		}
		nudged, err := q.IsNudged(ctx, one.ID)
		if err != nil {
			return err
		}
		if nudged && one.Kind == kindAgent {
			return q.BringWake(ctx, dbq.BringWakeParams{MemberID: one.ID, DueAt: now})
		}
		if nudged {
			return nil
		}
		event, _, err := events.Record(ctx, tx, events.New{
			RequestID: request, Kind: events.KindNudge, Conversation: p.ID, Author: p.user(),
			Payload: events.Member{Member: one.ID}, At: now, TZ: events.Zone(tz),
		})
		if err != nil {
			return err
		}
		if one.Kind == kindCoding {
			return events.Hold(ctx, tx, event, one.ID)
		}
		how, err := p.waking(ctx, tx, events.OnNudge, "")
		if err != nil {
			return err
		}
		return wake(ctx, tx, event, one.ID, how(one.ID), now)
	})
}

// Entitle has a room that the user opened called by a title that was made for it, and no
// longer by how it began, unless somebody gave it a name meanwhile. That is nothing that
// happened there: nobody is told of it, and who reads the topic at the beginning of a context
// goes on with the one it had.
func Entitle(ctx context.Context, tx pgx.Tx, room uuid.UUID, title string) error {
	if _, err := enter(ctx, tx, room); err != nil {
		return err
	}
	q := dbq.New(tx)
	if named, err := q.IsRenamed(ctx, room); err != nil || named {
		return err
	}
	return q.SetTopic(ctx, dbq.SetTopicParams{ID: room, Topic: Plain(title, MaxTopic)})
}

// Rename gives a room another topic.
func (s *Store) Rename(ctx context.Context, room uuid.UUID, topic string) error {
	if topic = Plain(topic, maxText); topic == "" || utf8.RuneCountInString(topic) > MaxTopic {
		return ErrInvalid
	}
	return s.change(ctx, room, func(tx pgx.Tx, p place, now time.Time) error {
		if topic == p.Topic {
			return nil
		}
		if err := dbq.New(tx).SetTopic(ctx, dbq.SetTopicParams{ID: p.ID, Topic: topic}); err != nil {
			return err
		}
		return p.announce(ctx, tx, events.KindRenamed, events.Renamed{Topic: topic}, p.user(), uuid.Nil, now)
	})
}

// Stop ends whatever goes on just now in a conversation: a room, a private chat, a group or
// a main one. What the user has said and nobody there has seen yet still wakes whom it
// is for, as do reminders and the ends of commands. All else that they have not seen
// they see with whatever wakes them next. Where nothing goes on, nothing is stopped
// and nobody is told. ErrNobody means that it is a main conversation whose
// agent wakes for nothing else than to say goodbye, or not at all.
func (s *Store) Stop(ctx context.Context, conversation uuid.UUID) error {
	return s.within(ctx, conversation, func(tx pgx.Tx, p place, now time.Time) error {
		if p.main && slices.ContainsFunc(p.others(), func(m *dbq.MembersOfRow) bool { return away(*m) }) {
			return ErrNobody
		}
		if n, err := p.quiet(ctx, tx, false, uuid.Nil, now); err != nil || n == 0 {
			return err
		}
		return p.announce(ctx, tx, events.KindStopped, events.Stopped{Private: p.private, Group: p.group}, p.user(), uuid.Nil, now)
	})
}

// quiet stops everybody in a conversation, and returns 0 when nobody had anything
// under way, nor was to wake for what does not wake them any more. With everything
// that is all there is, and otherwise as Stop says. One agent may go on with what it is at.
func (p place) quiet(ctx context.Context, tx pgx.Tx, everything bool, but uuid.UUID, now time.Time) (int64, error) {
	q := dbq.New(tx)
	if err := q.EndWaitsForUser(ctx, dbq.EndWaitsForUserParams{ConversationID: p.ID, Requests: true}); err != nil {
		return 0, fmt.Errorf("nothing waits for the user in %s: %w", p.ID, err)
	}
	var going int64
	c := p.coding()
	if c != nil {
		// Its host ends what it does (internal/codingagent). What it asked is
		// not asked any more from here on. A process that is about to start is
		// waited for, or is told not to. The host holds the row whenever it takes
		// something that was said, so this comes before that.
		if err := q.LockCodingAgent(ctx, c.Who); err != nil {
			return 0, err
		}
	}
	unseen, err := q.ShelveDeliveriesIn(ctx, dbq.ShelveDeliveriesInParams{ConversationID: p.ID, Everything: everything})
	if err != nil {
		return 0, err
	}
	if c != nil {
		if going, err = q.StopCoding(ctx, dbq.StopCodingParams{ID: c.Who, Now: now}); err != nil {
			return 0, fmt.Errorf("stop coding agent %s: %w", c.Who, err)
		}
		if err := q.WithdrawRequests(ctx, dbq.WithdrawRequestsParams{CodingAgentID: c.Who, Now: now}); err != nil {
			return 0, err
		}
	}
	seen, err := q.HandleSeenIn(ctx, dbq.HandleSeenInParams{ConversationID: p.ID, But: but})
	if err != nil {
		return 0, err
	}
	dropped, err := q.DropWakesOf(ctx, dbq.DropWakesOfParams{ConversationID: p.ID, But: but})
	if err != nil {
		return 0, err
	}
	if err := q.SettleWakesOf(ctx, p.ID); err != nil {
		return 0, err
	}
	// What an agent runs here ends with this, also while it rests (internal/wake).
	programs, err := q.CountProgramsIn(ctx, dbq.CountProgramsInParams{ConversationID: p.ID, But: but})
	if err != nil {
		return 0, err
	}
	return going + unseen + seen + dropped + programs, q.ClearProblemsOf(ctx, p.ID)
}

// Archive stops a room and takes it off the list. It is said that it was
// stopped only when something went on there.
func (s *Store) Archive(ctx context.Context, room uuid.UUID) error {
	return s.change(ctx, room, func(tx pgx.Tx, p place, now time.Time) error { return p.archive(ctx, tx, p.user(), uuid.Nil, now) })
}

// archive is Archive, by one of those there. but goes on with what it is at.
func (p place) archive(ctx context.Context, tx pgx.Tx, by, but uuid.UUID, now time.Time) error {
	if p.ArchivedAt != nil {
		return nil
	}
	n, err := p.quiet(ctx, tx, true, but, now)
	if err != nil {
		return err
	}
	if n > 0 {
		var stopped events.Stopped
		if but != uuid.Nil {
			stopped.But = &but
		}
		if err := p.announce(ctx, tx, events.KindStopped, stopped, by, uuid.Nil, now); err != nil {
			return err
		}
	}
	return archive(ctx, tx, p.ID, now)
}

// Unarchive puts a room back on the list. Nobody is told, and nobody wakes: what came
// while it was archived is no reason to, and is seen when somebody wakes there next.
func (s *Store) Unarchive(ctx context.Context, room uuid.UUID) error {
	return s.change(ctx, room, func(tx pgx.Tx, p place, _ time.Time) error {
		return dbq.New(tx).Reopen(ctx, p.ID)
	})
}

// SetPinned keeps a room at the top of the list, or does so no longer. ErrNobody means
// that it is archived.
func (s *Store) SetPinned(ctx context.Context, room uuid.UUID, pinned bool) error {
	return s.change(ctx, room, func(tx pgx.Tx, p place, _ time.Time) error {
		if p.ArchivedAt != nil {
			return ErrNobody
		}
		return dbq.New(tx).SetPinned(ctx, dbq.SetPinnedParams{ID: p.ID, Pinned: pinned})
	})
}

// Archived says what there is to see to in the rooms that are archived.
func (s *Store) Archived(ctx context.Context) (dbq.ArchivedStandingRow, error) {
	out, err := dbq.New(s.pool).ArchivedStanding(ctx)
	if err != nil {
		return out, fmt.Errorf("what goes on in archived rooms: %w", err)
	}
	return out, nil
}

// archive takes a room off the list, and nobody listens any more for what happens there, nor
// waits for what the user was to enter.
func archive(ctx context.Context, tx pgx.Tx, room uuid.UUID, now time.Time) error {
	if err := dbq.New(tx).EndListenersIn(ctx, dbq.EndListenersInParams{ConversationID: room}); err != nil {
		return err
	}
	if err := withdrawSecrets(ctx, tx, room, nil, now); err != nil {
		return err
	}
	return dbq.New(tx).SetArchived(ctx, dbq.SetArchivedParams{ID: room, Now: now})
}

// Room is a room as the user sees it.
type Room struct {
	ID    uuid.UUID
	Topic string
	// Agents are those present, in the order they first came.
	Agents []Member
	// Recipient is whom the user's words are for that name nobody, an agent or the
	// coding agent.
	Recipient uuid.UUID
	// Unseen is how many messages of others each of them has not seen, where there
	// are any.
	Unseen map[uuid.UUID]int
	Unread int
	LastAt time.Time
	// LastMessage is the event of what was said last, or 0.
	LastMessage int64
	Pinned      bool
	// ArchivedAt is zero for one that is not.
	ArchivedAt time.Time
	// NextAt is when somebody wakes there next, or since when somebody is to:
	// zero when nobody is.
	NextAt time.Time
	// Place is where the room works; empty where nobody has said it.
	Place Place
}

// Member is an agent in a room.
type Member struct {
	ID, Agent uuid.UUID
	// Problem is why it cannot go on there, as internal/agents keeps it; nil
	// when nothing is in its way.
	Problem []byte
}

// List returns the rooms, those opened last first, or those that are archived, the ones
// archived last first.
func (s *Store) List(ctx context.Context, archived bool) ([]Room, error) {
	q := dbq.New(s.pool)
	rows, err := q.ListRooms(ctx, archived)
	if err != nil {
		return nil, fmt.Errorf("list the rooms: %w", err)
	}
	out, ids := make([]Room, len(rows)), make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.Conversation.ID
		out[i] = Room{
			ID: r.Conversation.ID, Topic: r.Conversation.Topic,
			Unread: int(r.Unread), LastAt: r.LastAt, NextAt: r.NextAt,
			LastMessage: r.LastMessage, Pinned: r.Conversation.Pinned,
		}
		if at := r.Conversation.ArchivedAt; at != nil {
			out[i].ArchivedAt = *at
		}
	}
	there, err := members(ctx, s.pool, ids...)
	if err != nil {
		return nil, err
	}
	at, err := placesOf(ctx, s.pool, ids...)
	if err != nil {
		return nil, err
	}
	unseen, err := q.Unseen(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("what nobody has seen yet: %w", err)
	}
	for i := range out {
		p := place{Conversation: rows[i].Conversation}
		out[i].Unseen, out[i].Place = map[uuid.UUID]int{}, at[p.ID]
		for _, u := range unseen {
			if u.ConversationID == p.ID {
				out[i].Unseen[u.Who] = int(u.Count)
			}
		}
		for _, m := range there {
			if m.ConversationID != out[i].ID {
				continue
			}
			p.members = append(p.members, m)
			if m.Present && m.Kind == kindAgent {
				out[i].Agents = append(out[i].Agents, Member{ID: m.ID, Agent: m.Who, Problem: m.Problem})
			}
		}
		if one := p.recipient(); one != nil {
			out[i].Recipient = one.Who
		}
	}
	return out, nil
}
