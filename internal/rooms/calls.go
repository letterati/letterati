package rooms

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
)

const (
	// maxListed is how many rooms an agent is shown.
	maxListed = 30
	// latest is how many messages one that joins is shown, and page how many
	// lines of a room's history are read at once.
	latest = 20
	page   = 40
	// maxPage is about how many characters these have, maxLine how many one
	// message has at most where it stands alone, and lead how many stand before
	// each.
	maxPage = 6_000
	maxLine = 20_000
	lead    = 40
	// What a program is given goes into its memory and not before the agent, so that it is
	// more: as many rooms, as many lines of a room, and about as many characters.
	codeListed = 500
	codePage   = 200
	codeSize   = 200_000
	// maxPlace is how much is shown of a directory and of the name of a Space.
	maxPlace = 1_000
	// shortID is how much of a room's id an agent is given: enough to tell its
	// rooms apart, and little to copy.
	shortID = 8
)

// Result is what became of an agent's call. The words for it are in
// internal/prompt.
type Result struct {
	// Say names the text that tells the agent, and what follows is what that
	// text may speak of.
	Say string
	// Refused means that nothing was done.
	Refused bool
	// Name is whom the call was about, and Names are those it could have been.
	Name  string
	Names []string
	// Problem is why a coding agent cannot work, by its kind.
	Problem string
	// Directory is where the room works, for good.
	Directory string
	// Dormant are those a message names who are paused, and see it only once they go
	// on. Parted are those who do not see it: the user has said goodbye to them, as
	// to Name when that is so.
	Dormant []string
	Parted  []string
	// Woken are the agents that a message wakes, of those it names: not the user, nor a
	// coding agent, nor anybody while the room is archived.
	Woken []string
	// Works is the coding agent that a message gives something to do, and that wakes the
	// agent when its turn is over.
	Works string
	// Room is the one that was opened or changed, or something was passed on to, and
	// Link is where the user finds it.
	Room Listed
	Link string
	// Unwoken says that by a rule of the agent's own what it passed on does not wake it.
	Unwoken bool
	// Passed is between which conversations the agent passed something on, and how often
	// it did lately, either way.
	Passed Passed
	// Size is how long a text was, and Max how long it may be.
	Size, Max int
	// Number is that of the message which the call wanted to reply or react to, or of the
	// listener that it named.
	Number int64
	Listed []Listed
	// Private are the agent's private chats: those that are open, or, when these were
	// asked for, those that are not. Open and Shut are how many there are of each.
	Private    []Listed
	Open, Shut int
	// Groups are to the agent's groups what Private is to its private chats, and Strange is
	// how many of ShutGroups others than the user have brought it into, on which nothing is
	// decided.
	Groups                          []Listed
	OpenGroups, ShutGroups, Strange int
	// Agentless are rooms without an agent that it may read and join, and Alone is how
	// many there are.
	Agentless []Listed
	Alone     int
	People    []Person
	Page      Page
	// Rules are what wakes the agent, and Listeners those it has, or the one it has just
	// added.
	Rules     Rules
	Listeners []Listener
	// Tried is what came of trying the filter of one.
	Tried Tried
	// Emoji is what the agent put on message Number; empty when it took that back.
	Emoji string
	// Events are what the call said in the conversation it was made in, one for each
	// message, or the reaction it put there.
	Events []int64
}

// Passed is what goes to and fro between two conversations.
type Passed struct {
	From, To uuid.UUID
	Often    int
}

// The most that an agent passes on between two conversations in lately before that is
// written down: they may keep waking each other. It is never held up.
const (
	MostPasses = 6
	lately     = 10 * time.Minute
)

// Listed is a room among others.
type Listed struct {
	ID, Topic string
	// Link is where the user finds the room; only in a list of rooms.
	Link     string
	Names    []string
	Archived bool
	LastAt   time.Time
	// Coding says that a coding agent is there, and Here that the agent is in it now.
	Coding, Here bool
	// Main says that it is no room, but the agent's main conversation.
	Main bool
	// From is where the agent opened it, as far as it is a conversation of its own.
	From Origin
	// Works is where it works.
	Works Place
	// Of a private chat, Topic is the external person's name. Handle is the one that finds them
	// on Platform, and Blocked says that the agent cannot write to them.
	// Noted says that the agent keeps something about them.
	Platform, Handle string
	Blocked, Noted   bool
	// Group is a group, on Platform, and Standing how the agent stands there: one of the
	// constants in groups.go.
	Group    bool
	Standing string
}

// Origin is the conversation in which a room was opened: the agent's main one, or
// another room by its id and topic. It is empty when neither is so.
type Origin struct {
	Main      bool
	ID, Topic string
	room      uuid.UUID
}

// Page is a part of what happened in a room, in order.
type Page struct {
	Lines []Line
	// Before is what to ask for to read on; 0 at the beginning.
	Before int64
	Zone   string
	// Cut means that some line is shorter than what was said.
	Cut bool
}

// Line is something that happened in a room, with everybody by name.
type Line struct {
	// Kind is the event's.
	Kind string
	// Number is that of a message, by which an agent can reply to it.
	Number int64
	At     time.Time
	By     string
	// To are those a message names.
	To []string
	// All says that the user means everybody with it.
	All bool
	// Whom is who came in, was taken out or was nudged, whom the user has paused, had go on,
	// parted from or met again, or what an agent was called before.
	Whom string
	// Thread is the topic of a group that a message was said in: its name, or its id where
	// that is not known; empty in the main one.
	Thread string
	// Text is what was said, what the room or that agent is called now, or what
	// the agent reminded itself of, or was told by a program, and Space what the Space
	// of that is called.
	Text, Space string
	// Bare is what was said as a program is given it: custom emoji are what they stand for,
	// and brackets stay as they are.
	Bare string
	// ToMain says that the agent told itself this in its main conversation,
	// and Topic what the room was called, or with Private who the private chat is with.
	// With Private, KindStopped was in a private chat, and with Blocked it is that the
	// user blocked the external person.
	// Other is the room at the other end, with OtherID, when that is not the main
	// conversation, and Out says that it went there from here.
	ToMain, Out      bool
	Topic            string
	Other, OtherID   string
	Private, Blocked bool
	// Group is to Private what it is in events.Pass, and OtherPrivate and OtherGroup say
	// the same of Other. With KindStopped it was in a group.
	Group                    bool
	OtherPrivate, OtherGroup bool
	// Whisper, Named, Unshown and ForwardedFrom are as a message has them
	// (events.Message).
	Whisper       bool
	Named         []events.NamedFile
	Unshown       bool
	ForwardedFrom *events.Origin
	// Via is where it was written; nil for the web.
	Via *events.Via
	// Command is how one of the agent's own commands ended, and Settled what became of something
	// that a coding agent asked the user for.
	Command events.Command
	Settled events.SecretSettled
	// Files are what was sent along with a message.
	Files []events.File
	// Pictures are those of the custom emoji in the text or the reaction, which has all of
	// them by their ids, whoever wrote it.
	Pictures []events.File
	// Quote is the line of a file that a message is about.
	Quote *events.Quote
	// ReplyTo is the message it is a reply to, said by ReplyBy, who is empty when that is
	// not known.
	ReplyTo *events.Reply
	ReplyBy string
	// Turn is what a coding agent did before it said this, or that it had no
	// last word; nil for everything else.
	Turn *events.Turn
	// Emoji are what somebody has on message Number from then on, which is ReplyTo by
	// ReplyBy; none when they took all back. With KindEdited, ReplyTo is what that message
	// was, and Text, Files and Named what it is now, without files that it had before.
	Emoji []string
	// Edited says that a message has not always said this.
	Edited bool
}

// long is about how many characters a line has.
func (l Line) long() int {
	n := lead + utf8.RuneCountInString(l.Text) + (len(l.Files)+len(l.Named))*lead
	if l.Turn != nil {
		n += lead + utf8.RuneCountInString(l.Turn.Detail)
		for _, f := range l.Turn.Files {
			n += lead/2 + utf8.RuneCountInString(f.Path)
		}
	}
	return n
}

// Call is an agent at work in a conversation: what it does there with one call
// of a tool, within a transaction that holds its timeline.
type Call struct {
	Agent, Member, Conversation uuid.UUID
	// ID makes what the call does count once.
	ID  string
	Now time.Time
	// User is what the user is called and Self what the agent is called itself in what it
	// reads. Address is what it calls the user besides; empty when that is nothing else.
	User, Self, Address string
	// Coding says that it can bring a coding agent into a room.
	Coding bool
	// Rooms is what the address of a room begins with, before its id.
	Rooms string
	// Via is where what it says is sent as well; nil for the web alone.
	Via *events.Via
	// Code says that a program of the agent's asks. It is given more at once.
	Code bool
	// Apart says that the call knows of no listeners but those that the agent set as this
	// member, and sets none for anywhere else, as it is in a private chat or a group on a
	// messaging platform.
	Apart bool

	whisper bool
	topic   *events.Topic
}

// Saying is one of the messages that an agent says at once: words, files, or both.
type Saying struct {
	Text string
	// Files have been taken (events.Take).
	Files []events.File
	// Aloud says that the words are said in a voice message, whose recording is then the only
	// one of Files.
	Aloud bool
	// Emoji are the pictures of the custom emoji in the text, which stand there by names.
	// Whether the agent has them, and a sticker that is among Files, is asked before.
	Emoji []events.File
	// ReplyTo is the message that it is a reply to (Call.Replied).
	ReplyTo *events.Reply
}

// Quoted are the messages that some are replies to.
func Quoted(all []Saying) []*events.Reply {
	var out []*events.Reply
	for _, one := range all {
		if one.ReplyTo != nil {
			out = append(out, one.ReplyTo)
		}
	}
	return out
}

// say records one message, which counts once for each request.
func (c Call) say(ctx context.Context, tx pgx.Tx, p place, request string, m events.Message) (words, error) {
	w := words{by: c.Member, to: m.To, all: m.All, at: c.Now}
	m.Via, m.Whisper, m.Topic = c.Via, c.whisper, c.topic
	zone, err := dbq.New(tx).UserZone(ctx)
	if err != nil {
		return w, err
	}
	w.event, _, err = events.Record(ctx, tx, events.New{
		RequestID: request, Kind: events.KindMessage, Conversation: p.ID, Author: c.Member, Payload: m, At: c.Now, TZ: zone,
	})
	return w, err
}

// sayAll records several messages said at once, in their order, to those whom whom names, and
// tells whoever is there of each, unless nobody but the user is to hear them. It returns
// their events.
func (c Call) sayAll(ctx context.Context, tx pgx.Tx, p place, all []Saying, whom events.Message, tell bool) ([]int64, error) {
	var out []int64
	for i, one := range all {
		request := "say:" + c.ID
		if i > 0 {
			request += fmt.Sprintf(":%d", i)
		}
		w, err := c.say(ctx, tx, p, request, events.Message{Text: one.Text, To: whom.To, All: whom.All, Files: one.Files, Emoji: one.Emoji, ReplyTo: one.ReplyTo, Continues: i > 0})
		if err == nil && tell {
			err = p.tell(ctx, tx, w)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, w.event)
	}
	return out, nil
}

// everyone is what an agent writes to speak to all who are in a room. Nobody is called that
// (NoNames).
const everyone = "everyone"

// Say says something in the conversation the agent is in, one message after
// another: to those it names, to everyone, or to nobody in particular.
func (c Call) Say(ctx context.Context, tx pgx.Tx, all []Saying, to []string) (Result, error) {
	p, err := enter(ctx, tx, c.Conversation)
	if err != nil {
		return Result{}, err
	}
	res := Result{Say: "said"}
	var whom events.Message
	if !p.main {
		there, err := c.others(ctx, tx, p, true)
		if err != nil {
			return Result{}, err
		}
		on := events.OnMessage
		if whom.All = slices.ContainsFunc(to, func(name string) bool { return strings.EqualFold(strings.TrimSpace(name), everyone) }); whom.All {
			on, to = events.OnEveryone, nil
		}
		named, bad := p.named(there, to)
		if bad != nil {
			return *bad, nil
		}
		if named = p.with(named, Quoted(all), c.Member); whom.All {
			named = nil
			for _, one := range there {
				named = append(named, p.of(one.ID))
			}
		} else {
			whom.To = named
		}
		res.Dormant, res.Parted = p.dormant(there, named)
		if res.Woken, err = p.woken(ctx, tx, there, named, on); err != nil {
			return Result{}, err
		}
		if coding := p.coding(); coding != nil && !slices.Contains(named, coding.ID) {
			res.Name = CodingNames[coding.Vendor]
			if res.Room.From, err = c.opened(ctx, tx, p.Conversation); err != nil {
				return Result{}, err
			}
		} else if coding != nil {
			// Nobody would ever tell the agent that nothing comes of it.
			rows, err := dbq.New(tx).CodingAgentsIn(ctx, []uuid.UUID{p.ID})
			if err != nil {
				return Result{}, fmt.Errorf("how the coding agent in %s stands: %w", p.ID, err)
			}
			if i := slices.IndexFunc(rows, func(r dbq.CodingAgentsInRow) bool { return r.Shut != "" }); i >= 0 {
				return Result{Say: "room_coding_shut", Refused: true, Name: CodingNames[coding.Vendor], Problem: rows[i].Shut}, nil
			}
			how, err := p.waking(ctx, tx, events.OnCoding, "")
			if err != nil {
				return Result{}, err
			}
			if p.ArchivedAt == nil && how(c.Member).How != events.WakeNever {
				res.Works = CodingNames[coding.Vendor]
			}
		}
	}
	res.Events, err = c.sayAll(ctx, tx, p, all, whom, true)
	return res, err
}

// named are the members that names stand for, or what to answer when one of them
// is not there.
func (p place) named(there []Person, to []string) ([]uuid.UUID, *Result) {
	var out []uuid.UUID
	for _, name := range to {
		one := Find(there, name)
		if one == nil {
			return nil, &Result{Say: "room_not_here", Refused: true, Name: Plain(name, maxShown), Names: names(there)}
		}
		if member := p.of(one.ID); !slices.Contains(out, member) {
			out = append(out, member)
		}
	}
	return out, nil
}

// dormant are those among some members, by name, whom the user has paused, and
// those the user is saying goodbye to: once that is done, they are not there.
func (p place) dormant(there []Person, named []uuid.UUID) (paused, parted []string) {
	of := func(parted bool) []string {
		return names(pick(there, func(one Person) bool {
			return one.Dormant && one.Parted == parted && slices.Contains(named, p.of(one.ID))
		}))
	}
	return of(false), of(true)
}

// woken are those among some members, by name, who wake for what an agent says to them, or to
// everyone (tell), be it later.
func (p place) woken(ctx context.Context, tx pgx.Tx, there []Person, named []uuid.UUID, on string) ([]string, error) {
	if p.ArchivedAt != nil {
		return nil, nil
	}
	how, err := p.waking(ctx, tx, on, events.ByAgent)
	return names(pick(there, func(one Person) bool {
		member := p.of(one.ID)
		return !one.User && !one.Coding && !one.Dormant && slices.Contains(named, member) && how(member).How != events.WakeNever
	})), err
}

// cannotCome is what an agent is told that wants to bring one who is dormant.
func cannotCome(one Person) *Result {
	if one.Parted {
		return &Result{Say: "room_parted", Refused: true, Name: one.Name}
	}
	return &Result{Say: "room_paused", Refused: true, Name: one.Name}
}

// Waiting are the agents in the room that have asked the agent something since it last
// spoke there, and that will not hear an answer unless it names them. Between two agents
// whoever names the other asks, and when that one names it back the next time it speaks,
// this is the answer, and nobody waits for one to that.
func (c Call) Waiting(ctx context.Context, tx dbq.DBTX) (Result, error) {
	said, err := dbq.New(tx).AgentsSaid(ctx, &c.Conversation)
	if err != nil {
		return Result{}, fmt.Errorf("who waits for member %s: %w", c.Member, err)
	}
	waits, awaited := map[uuid.UUID]bool{}, map[uuid.UUID]bool{} // for the agent, and by it
	for _, one := range slices.Backward(said) {
		var named []uuid.UUID
		if err := json.Unmarshal(one.Named, &named); err != nil {
			return Result{}, fmt.Errorf("whom member %s named: %w", one.Member, err)
		}
		if one.Member == c.Member {
			for _, m := range named {
				awaited[m] = awaited[m] || !waits[m]
			}
			clear(waits)
			continue
		}
		waits[one.Member] = waits[one.Member] || slices.Contains(named, c.Member) && !awaited[one.Member]
		delete(awaited, one.Member)
	}
	var asked []uuid.UUID
	for _, one := range said {
		if waits[one.Member] {
			asked = append(asked, one.PersonID)
		}
	}
	all, err := People(ctx, tx, c.User, c.Self)
	return Result{Say: "room_waiting", Refused: true, Names: names(pick(all, func(p Person) bool { return slices.Contains(asked, p.ID) }))}, err
}

func names(people []Person) []string {
	out := make([]string, len(people))
	for i, p := range people {
		out[i] = p.Name
	}
	return out
}

// others are all but the agent itself: those who are in a room, or those who
// are not.
func (c Call) others(ctx context.Context, q dbq.DBTX, p place, present bool) ([]Person, error) {
	all, err := p.people(ctx, q, c.User, c.Self)
	return pick(all, func(o Person) bool { return o.ID != c.Agent && (p.of(o.ID) != uuid.Nil) == present }), err
}

// Others are the other agents it could bring: into a room of theirs, or, when it
// is in a room, into that; there it can bring none to a coding agent. Those that
// are dormant are not among them.
func (c Call) Others(ctx context.Context, q dbq.DBTX) ([]Person, error) {
	there, err := members(ctx, q, c.Conversation)
	p := place{members: there}
	if err != nil || p.coding() != nil {
		return nil, err
	}
	all, err := c.others(ctx, q, p, false)
	return pick(all, func(p Person) bool { return !p.User && !p.Dormant }), err
}

// Open opens a room with other agents, whom the first message wakes there, or with
// none: then the agent goes on there itself, from the text on. The agent and the user
// are always in it. The room works in a place if one is given.
func (c Call) Open(ctx context.Context, tx pgx.Tx, topic string, with []string, text string, at Place) (Result, error) {
	res, there, err := c.open(ctx, tx, topic, text, at, func(there, others []Person) ([]Person, *Result, error) {
		could := names(pick(others, func(p Person) bool { return !p.Dormant }))
		if c.Coding {
			could = append(could, slices.Sorted(maps.Values(CodingNames))...)
		}
		for _, name := range with {
			one := Find(slices.Concat(there, others), name)
			if one == nil {
				return nil, &Result{Say: "room_unknown", Name: Plain(name, maxShown), Names: could}, nil
			}
			if one.Dormant {
				return nil, cannotCome(*one), nil
			}
			if !slices.Contains(there, *one) {
				there = append(there, *one)
			}
		}
		return there, nil, nil
	})
	if err == nil && !res.Refused {
		if res.Say, res.Names = "room_opened", names(there[2:]); len(res.Names) == 0 {
			res.Say = "room_opened_alone"
		}
	}
	return res, err
}

// Brings is the vendor of the coding agent that is among some names; empty when
// none is. alone reports whether nobody else is named but the agent itself and
// the user, who are in every room.
func (c Call) Brings(ctx context.Context, q dbq.DBTX, with []string) (vendor string, alone bool, err error) {
	all, err := People(ctx, q, c.User, c.Self)
	alone = true
	for _, name := range with {
		if one := Find(all, name); one != nil && (one.User || one.ID == c.Agent) {
			continue
		}
		found := ""
		for v, called := range CodingNames {
			if Find([]Person{{Name: called}}, name) != nil {
				found = v
			}
		}
		if found == "" || vendor != "" && found != vendor {
			alone = false
		}
		vendor = cmp.Or(vendor, found)
	}
	return vendor, alone, err
}

// OpenCoding opens a room with a coding agent, whom the first message is for, and
// whose place becomes the room's.
func (c Call) OpenCoding(ctx context.Context, tx pgx.Tx, topic, vendor, text string, coding Coming) (Result, error) {
	res, _, err := c.open(ctx, tx, topic, text, coding.Place, func(there, _ []Person) ([]Person, *Result, error) {
		return append(there, Person{ID: coding.ID, Coding: true}), nil, coding.Make(tx)
	})
	if err == nil && !res.Refused {
		res.Say, res.Name = "room_opened_coding", CodingNames[vendor]
	}
	return res, err
}

// open opens a room and says the first message there, which is for everybody the
// agent brings. Without anybody it is what the agent tells itself. who is asked for all who are to be there, last of all that could
// be against it; it is given the agent and the user, and all other agents.
func (c Call) open(ctx context.Context, tx pgx.Tx, topic, text string, at Place, who func(there, others []Person) ([]Person, *Result, error)) (Result, []Person, error) {
	if err := dbq.New(tx).LockInstallation(ctx); err != nil {
		return Result{}, nil, err
	}
	no := func(r Result) (Result, []Person, error) { r.Refused = true; return r, nil, nil }
	if topic = Plain(topic, maxText); topic == "" {
		return no(Result{Say: "room_no_topic"})
	}
	if n := utf8.RuneCountInString(topic); n > MaxTopic {
		return no(Result{Say: "room_topic_long", Size: n, Max: MaxTopic})
	}
	all, err := People(ctx, tx, c.User, c.Self)
	if err != nil {
		return Result{}, nil, err
	}
	always := func(p Person) bool { return p.ID == c.Agent || p.User }
	there, bad, err := who(pick(all, always), pick(all, func(p Person) bool { return !always(p) }))
	if err != nil {
		return Result{}, nil, err
	}
	if bad != nil {
		return no(*bad)
	}
	p, _, err := open(ctx, tx, uuid.New(), topic, &c.Conversation, there, c.Agent, c.Now)
	if err != nil {
		return Result{}, nil, err
	}
	if err := p.put(ctx, tx, at); err != nil {
		return Result{}, nil, err
	}
	// In there it is another member than here, and is shown its own words when
	// it wakes.
	c.Member = p.of(c.Agent)
	brought := slices.DeleteFunc(p.agents(), func(m uuid.UUID) bool { return m == c.Member })
	request := "open:" + c.ID
	if coding := p.coding(); coding != nil {
		brought, request = append(brought, coding.ID), "begin:"+c.ID
	}
	opened := Result{Room: listed(p.Conversation), Link: c.Rooms + p.ID.String()}
	if len(brought) == 0 {
		here, err := enter(ctx, tx, c.Conversation)
		if err != nil {
			return Result{}, nil, err
		}
		_, err = c.pass(ctx, tx, here, p, text)
		return opened, there, err
	}
	w, err := c.say(ctx, tx, p, request, events.Message{Text: text, To: brought})
	if err != nil {
		return Result{}, nil, err
	}
	if err := events.Deliver(ctx, tx, w.event, c.Member); err != nil {
		return Result{}, nil, err
	}
	return opened, there, p.tell(ctx, tx, w)
}

// Short is as much of a room's id as an agent is given.
func Short(id uuid.UUID) string { return id.String()[:shortID] }

func listed(c dbq.Conversation) Listed {
	return Listed{ID: Short(c.ID), Topic: c.Topic, Archived: c.ArchivedAt != nil}
}

// in is a room the agent is in, or a private chat or a group of its. shut says that it
// may not say anything there now.
type in struct {
	dbq.Conversation
	private, group, shut bool
}

// room is one of these, by as much of its id as the agent was given or more.
func (c Call) room(ctx context.Context, tx pgx.Tx, id string) (in, bool, error) {
	rows, err := dbq.New(tx).RoomsOf(ctx, c.Agent)
	if err != nil {
		return in{}, false, fmt.Errorf("the rooms of agent %s: %w", c.Agent, err)
	}
	id = strings.ToLower(strings.TrimSpace(id))
	if len(id) < shortID {
		return in{}, false, nil
	}
	for _, r := range rows {
		if strings.HasPrefix(r.Conversation.ID.String(), id) {
			return in{Conversation: r.Conversation}, true, nil
		}
	}
	found, err := dbq.New(tx).FindPrivate(ctx, dbq.FindPrivateParams{AgentID: c.Agent, ID: id})
	if err != nil {
		return in{}, false, fmt.Errorf("the private chats of agent %s: %w", c.Agent, err)
	}
	if len(found) > 0 {
		return in{Conversation: found[0].Conversation, private: true, shut: !found[0].Open}, true, nil
	}
	groups, err := dbq.New(tx).FindGroups(ctx, dbq.FindGroupsParams{AgentID: c.Agent, ID: id})
	if err != nil {
		return in{}, false, fmt.Errorf("the groups of agent %s: %w", c.Agent, err)
	}
	if len(groups) == 0 {
		return in{}, false, nil
	}
	return in{Conversation: groups[0].Conversation, group: true, shut: groups[0].Access != Allowed}, true, nil
}

var noRoom = Result{Say: "room_none", Refused: true}

// noName refuses a call that does not say which conversation it means: nothing is meant
// without its name, since in another tool, or elsewhere, it would have been another one.
var noName = Result{Say: "room_which", Refused: true}

// onlyRooms refuses to change a private chat or a group. The agent is in it and gave the
// right id, so it does not hear that there is none.
func onlyRooms(group bool) Result {
	return Result{Say: "room_only", Refused: true, Room: Listed{Group: group}}
}

// What an agent calls some of its conversations by, where others are called by their ids: its
// main one, and the one that it is in.
const (
	mainName = "main"
	hereName = "here"
)

// origin is where a room was opened, for an agent: among the rooms it is in, or in its
// main conversation.
func origin(room dbq.Conversation, main uuid.UUID, its []dbq.RoomsOfRow) Origin {
	if room.OpenedFrom == nil {
		return Origin{}
	}
	if *room.OpenedFrom == main {
		return Origin{Main: true}
	}
	i := slices.IndexFunc(its, func(r dbq.RoomsOfRow) bool { return r.Conversation.ID == *room.OpenedFrom })
	if i < 0 {
		return Origin{}
	}
	return Origin{ID: Short(its[i].Conversation.ID), Topic: its[i].Conversation.Topic, room: its[i].Conversation.ID}
}

// opened is where the room was opened that the agent is in.
func (c Call) opened(ctx context.Context, q dbq.DBTX, room dbq.Conversation) (Origin, error) {
	if room.OpenedFrom == nil {
		return Origin{}, nil
	}
	main, err := dbq.New(q).MainConversation(ctx, c.Agent)
	if err != nil {
		return Origin{}, fmt.Errorf("the main conversation of agent %s: %w", c.Agent, err)
	}
	its, err := dbq.New(q).RoomsOf(ctx, c.Agent)
	if err != nil {
		return Origin{}, fmt.Errorf("the rooms of agent %s: %w", c.Agent, err)
	}
	return origin(room, main, its), nil
}

// Pass tells the agent itself something in another of its conversations. From a private chat
// or a group that is always the main one. However much agents have said there, it waits
// for nothing. A room that is archived is open again then.
func (c Call) Pass(ctx context.Context, tx pgx.Tx, room, text string) (Result, error) {
	here, err := enter(ctx, tx, c.Conversation)
	if err != nil {
		return Result{}, err
	}
	switch room = strings.ToLower(strings.TrimSpace(room)); {
	case here.outside():
		room = mainName
	case room == "":
		return noName, nil
	case room == hereName:
		return Result{Say: "pass_here", Refused: true}, nil
	}
	res := Result{Say: "passed_to_main", Room: listed(here.Conversation)}
	var target uuid.UUID
	if room == mainName {
		if target, err = dbq.New(tx).MainConversation(ctx, c.Agent); err != nil {
			return Result{}, fmt.Errorf("the main conversation of agent %s: %w", c.Agent, err)
		}
	} else {
		there, found, err := c.room(ctx, tx, room)
		if err != nil {
			return Result{}, err
		}
		if !found {
			return noRoom, nil
		}
		target, res = there.ID, Result{Say: "passed_to_room", Room: listed(there.Conversation)}
		if there.private {
			// It would only wake there to say something nobody gets to read.
			if there.shut {
				return Result{Say: "private_shut", Refused: true, Name: there.Topic}, nil
			}
			res.Say = "passed_to_private"
		}
		if there.group {
			if there.shut {
				return Result{Say: "group_shut", Refused: true, Name: there.Topic}, nil
			}
			res.Say = "passed_to_group"
		}
		if there.ArchivedAt != nil && target != here.ID {
			if err := dbq.New(tx).Reopen(ctx, target); err != nil {
				return Result{}, fmt.Errorf("open room %s again: %w", target, err)
			}
		}
	}
	if target == here.ID {
		return Result{Say: "pass_here", Refused: true}, nil
	}
	to, err := enter(ctx, tx, target)
	if err != nil {
		return Result{}, err
	}
	if res.Unwoken, err = c.pass(ctx, tx, here, to, text); err != nil {
		return Result{}, err
	}
	main := here.ID
	if !here.main {
		if main, err = dbq.New(tx).MainConversation(ctx, c.Agent); err != nil {
			return Result{}, fmt.Errorf("the main conversation of agent %s: %w", c.Agent, err)
		}
	}
	often, err := dbq.New(tx).CountPasses(ctx, dbq.CountPassesParams{AgentID: c.Agent, Since: c.Now.Add(-lately), One: here.ID.String(), Other: to.ID.String(), Main: main.String()})
	if err != nil {
		return Result{}, fmt.Errorf("how often agent %s passed something on: %w", c.Agent, err)
	}
	res.Passed = Passed{From: here.ID, To: to.ID, Often: int(often)}
	return res, nil
}

// pass wakes the agent in one of its conversations with what it tells itself there, and
// returns whether a rule of its own keeps that from waking it.
func (c Call) pass(ctx context.Context, tx pgx.Tx, here, to place, text string) (bool, error) {
	zone, err := dbq.New(tx).UserZone(ctx)
	if err != nil {
		return false, err
	}
	record := func(request string, in place, what events.Pass) (int64, error) {
		what.Text, what.Topic, what.Private, what.Group = text, in.Topic, in.private, in.group
		event, _, err := events.Record(ctx, tx, events.New{
			RequestID: request + c.ID, Kind: events.KindPass, Conversation: in.ID, Author: in.of(c.Agent), Payload: what, At: c.Now, TZ: zone,
		})
		return event, err
	}
	end := func(p place) *events.Other {
		return &events.Other{ID: p.ID, Topic: p.Topic, Private: p.private, Group: p.group}
	}
	var event int64
	switch {
	case to.main:
		event, err = record("pass:", here, events.Pass{ToMain: true})
	case here.main:
		event, err = record("pass:", to, events.Pass{})
	default:
		if _, err = record("passed:", here, events.Pass{Other: end(to), Out: true}); err == nil {
			event, err = record("pass:", to, events.Pass{Other: end(here)})
		}
	}
	if err != nil {
		return false, err
	}
	how, err := to.waking(ctx, tx, events.OnPass, "")
	if err != nil {
		return false, err
	}
	self := to.of(c.Agent)
	return how(self).How == events.WakeNever, wake(ctx, tx, event, self, how(self), c.Now)
}

// Invite brings another agent into the room the agent is in.
func (c Call) Invite(ctx context.Context, tx pgx.Tx, name string) (Result, error) {
	p, err := enter(ctx, tx, c.Conversation)
	if err != nil {
		return Result{}, err
	}
	if p.coding() != nil {
		return Result{Say: "room_coding_there", Refused: true}, nil
	}
	out, err := c.others(ctx, tx, p, false)
	if err != nil {
		return Result{}, err
	}
	if one := Find(out, name); one != nil && one.Dormant {
		return *cannotCome(*one), nil
	} else if one != nil {
		return Result{Say: "room_invited", Name: one.Name}, p.invite(ctx, tx, *one, c.Member, c.Now)
	}
	in, err := c.others(ctx, tx, p, true)
	if err != nil {
		return Result{}, err
	}
	res := Result{Say: "room_unknown", Refused: true, Name: Plain(name, maxShown), Names: names(pick(out, func(p Person) bool { return !p.Dormant }))}
	if c.Coding && p.noCoding() == "" {
		res.Names = append(res.Names, slices.Sorted(maps.Values(CodingNames))...)
	}
	if one := Find(in, name); one != nil {
		res.Say, res.Name = "room_there", one.Name
	}
	return res, nil
}

// InviteCoding brings a coding agent into the room the agent is in.
func (c Call) InviteCoding(ctx context.Context, tx pgx.Tx, vendor string, coding Coming) (Result, error) {
	p, err := enter(ctx, tx, c.Conversation)
	if err != nil {
		return Result{}, err
	}
	if no := p.noCoding(); no != "" {
		return Result{Say: no, Refused: true}, nil
	}
	err = p.inviteCoding(ctx, tx, coding, c.Member, c.Now)
	if errors.Is(err, ErrPlaced) {
		return Result{Say: "room_placed", Refused: true, Directory: Plain(p.Directory, maxPlace)}, nil
	}
	return Result{Say: "invited_coding", Name: CodingNames[vendor]}, err
}

// NoCoding is why no coding agent can come into the room the agent is in, as a
// Result that is Refused, or nil when one can.
func (c Call) NoCoding(ctx context.Context, q dbq.DBTX) (*Result, error) {
	in, err := dbq.New(q).GetConversation(ctx, c.Conversation)
	if err != nil {
		return nil, fmt.Errorf("read conversation %s: %w", c.Conversation, err)
	}
	there, err := members(ctx, q, c.Conversation)
	if err != nil {
		return nil, err
	}
	if no := (place{Conversation: in.Conversation, members: there}).noCoding(); no != "" {
		return &Result{Say: no, Refused: true}, nil
	}
	return nil, nil
}

// listed is how many rooms, private chats or groups a list has.
func (c Call) listed() int {
	if c.Code {
		return codeListed
	}
	return maxListed
}

// List lists the rooms the agent is in, its private chats and its groups. With shut it lists
// alone those people who wrote to it and may not talk with it, and those groups that it does
// not take part in.
func (c Call) List(ctx context.Context, tx dbq.DBTX, shut bool) (Result, error) {
	var res Result
	if err := c.private(ctx, tx, shut, &res); err != nil {
		return Result{}, err
	}
	if err := c.groups(ctx, tx, shut, &res); err != nil {
		return Result{}, err
	}
	var err error
	if res.Page.Zone, err = dbq.New(tx).UserZone(ctx); err != nil {
		return Result{}, err
	}
	if shut {
		res.Say = "private_refused"
		return res, nil
	}
	rows, err := dbq.New(tx).RoomsOf(ctx, c.Agent)
	if err != nil {
		return Result{}, fmt.Errorf("the rooms of agent %s: %w", c.Agent, err)
	}
	alone, err := dbq.New(tx).AgentlessRooms(ctx, c.Agent)
	if err != nil {
		return Result{}, fmt.Errorf("the rooms without an agent: %w", err)
	}
	if res.Say, res.Size, res.Alone = "rooms_listed", len(rows), len(alone); len(rows)+len(alone)+res.Open+res.Shut+res.OpenGroups+res.ShutGroups == 0 {
		return Result{Say: "rooms_none"}, nil
	}
	people, err := People(ctx, tx, c.User, c.Self)
	if err != nil {
		return Result{}, err
	}
	main, err := dbq.New(tx).MainConversation(ctx, c.Agent)
	if err != nil {
		return Result{}, fmt.Errorf("the main conversation of agent %s: %w", c.Agent, err)
	}
	its := rows
	rows = rows[:min(len(rows), c.listed())]
	alone = alone[:min(len(alone), c.listed())]
	var ids []uuid.UUID
	for _, r := range rows {
		ids = append(ids, r.Conversation.ID)
	}
	for _, r := range alone {
		ids = append(ids, r.Conversation.ID)
	}
	there, err := members(ctx, tx, ids...)
	if err != nil {
		return Result{}, err
	}
	about := func(room dbq.Conversation, last time.Time) (Listed, error) {
		l := listed(room)
		l.Link, l.LastAt = c.Rooms+room.ID.String(), last
		if l.Works, err = c.worksIn(ctx, tx, room.ID); err != nil {
			return Listed{}, err
		}
		for _, m := range there {
			if m.ConversationID != room.ID || !m.Present || m.Who == c.Agent || m.Kind == kindUser {
				continue
			}
			if i := slices.IndexFunc(people, func(p Person) bool { return p.ID == m.Who }); i >= 0 {
				l.Names = append(l.Names, people[i].Name)
			} else if m.Kind == kindCoding {
				l.Coding = true
				l.Names = append(l.Names, CodingNames[m.Vendor])
			}
		}
		return l, nil
	}
	for _, r := range rows {
		l, err := about(r.Conversation, r.LastAt)
		if err != nil {
			return Result{}, err
		}
		l.Here, l.From = r.Conversation.ID == c.Conversation, origin(r.Conversation, main, its)
		res.Listed = append(res.Listed, l)
	}
	for _, r := range alone {
		l, err := about(r.Conversation, r.LastAt)
		if err != nil {
			return Result{}, err
		}
		res.Agentless = append(res.Agentless, l)
	}
	return res, nil
}

// Where is the conversation a call is about: one that the agent is in, whether that is a room,
// its main one, or a private chat or a group of its. From a private chat or a group it reaches
// no other than that. It reports false when there is none.
func (c Call) Where(ctx context.Context, tx pgx.Tx, room string) (dbq.Conversation, bool, error) {
	room = strings.ToLower(strings.TrimSpace(room))
	here, err := dbq.New(tx).GetConversation(ctx, c.Conversation)
	if err != nil || here.Outside != "" || room == hereName || room == mainName && here.Main {
		return here.Conversation, true, err
	}
	if room == mainName {
		main, err := dbq.New(tx).MainConversation(ctx, c.Agent)
		if err != nil {
			return dbq.Conversation{}, false, fmt.Errorf("the main conversation of agent %s: %w", c.Agent, err)
		}
		there, err := dbq.New(tx).GetConversation(ctx, main)
		return there.Conversation, err == nil, err
	}
	r, found, err := c.room(ctx, tx, room)
	return r.Conversation, found, err
}

// Reads is the conversation whose history the agent asks for: one of its own, as Where
// has it, or a room without an agent.
func (c Call) Reads(ctx context.Context, tx pgx.Tx, room string) (dbq.Conversation, bool, error) {
	in, found, err := c.Where(ctx, tx, room)
	if err != nil || found {
		return in, found, err
	}
	return c.agentless(ctx, tx, room)
}

// agentless is the room without an agent that the agent means by an id. When the user
// does not let it see such rooms, there is none, whatever it asks.
func (c Call) agentless(ctx context.Context, tx pgx.Tx, id string) (dbq.Conversation, bool, error) {
	rows, err := dbq.New(tx).AgentlessRooms(ctx, c.Agent)
	if err != nil {
		return dbq.Conversation{}, false, fmt.Errorf("the rooms without an agent: %w", err)
	}
	id = strings.ToLower(strings.TrimSpace(id))
	if len(id) < shortID {
		return dbq.Conversation{}, false, nil
	}
	for _, r := range rows {
		if strings.HasPrefix(r.Conversation.ID.String(), id) {
			return r.Conversation, true, nil
		}
	}
	return dbq.Conversation{}, false, nil
}

// Join has the agent come into a room without one, by itself. That wakes nobody: it
// sees what was said before when it wakes there next. What there is to do there it can
// pass on to itself.
func (c Call) Join(ctx context.Context, tx pgx.Tx, room string) (Result, error) {
	// From here on nobody else can come in before it.
	here, err := enter(ctx, tx, c.Conversation)
	if err != nil {
		return Result{}, err
	}
	if here.outside() {
		return noRoom, nil
	}
	if in, found, err := c.room(ctx, tx, room); err != nil {
		return Result{}, err
	} else if found && (in.private || in.group) {
		return onlyRooms(in.group), nil
	} else if found {
		return Result{Say: "room_joined_already", Refused: true, Room: listed(in.Conversation)}, nil
	}
	in, found, err := c.agentless(ctx, tx, room)
	if err != nil {
		return Result{}, err
	}
	if !found {
		return noRoom, nil
	}
	if in.ArchivedAt != nil {
		return Result{Say: "room_join_archived", Refused: true, Room: listed(in)}, nil
	}
	p, err := enter(ctx, tx, in.ID)
	if err != nil {
		return Result{}, err
	}
	self, err := p.bring(ctx, tx, Person{ID: c.Agent}, c.Now)
	if err != nil {
		return Result{}, err
	}
	came, err := p.spread(ctx, tx, events.KindJoined, events.Member{Member: self}, self, c.Now)
	if err != nil {
		return Result{}, err
	}
	if err := events.Deliver(ctx, tx, came, self); err != nil {
		return Result{}, err
	}
	return Result{Say: "room_joined", Room: listed(in), Link: c.Rooms + in.ID.String()}, nil
}

// History reads what happened in a room, the latest first and then backwards.
func (c Call) History(ctx context.Context, tx pgx.Tx, room string, before int64) (Result, error) {
	if !c.Apart && strings.TrimSpace(room) == "" {
		return noName, nil
	}
	in, found, err := c.Reads(ctx, tx, room)
	if err != nil {
		return Result{}, err
	}
	if !found {
		return noRoom, nil
	}
	called, err := Names(ctx, tx, in.ID, c.Agent, c.User, c.Self, c.Address)
	if err != nil {
		return Result{}, err
	}
	res, err := history(ctx, tx, in, c.Agent, called, before, c.Code)
	if err != nil {
		return Result{}, err
	}
	if in.ID != c.Conversation {
		for i := range res.Page.Lines {
			res.Page.Lines[i].Number = 0 // it can only reply where it is
		}
	}
	main, err := dbq.New(tx).MainConversation(ctx, c.Agent)
	if err != nil {
		return Result{}, fmt.Errorf("the main conversation of agent %s: %w", c.Agent, err)
	}
	if res.Room.Main = main == in.ID; res.Room.Main {
		for i := range res.Page.Lines {
			res.Page.Lines[i].Private = res.Page.Lines[i].Kind == events.KindStopped // it was this agent, and no room
		}
		return res, nil
	}
	p, err := PrivateHere(ctx, tx, in.ID)
	if err == nil {
		res.Room.Platform = p.PlatformName
	}
	if !errors.Is(err, ErrNobody) {
		return res, err
	}
	g, err := dbq.New(tx).GroupChat(ctx, in.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return res, nil
	}
	res.Room.Platform, res.Room.Group = g.GroupChat.PlatformName, true
	return res, err
}

// history is a page of what happened in a room, as one of those there reads it, or, with
// code, as a program of theirs is given it.
func history(ctx context.Context, tx pgx.Tx, in dbq.Conversation, one uuid.UUID, called map[uuid.UUID]Called, before int64, code bool) (Result, error) {
	most, long := page, maxPage
	if code {
		most, long = codePage, codeSize
	}
	lines, ids, err := lines(ctx, tx, in.ID, one, called, max(before, 0), nil, most)
	if err != nil {
		return Result{}, err
	}
	res := Result{Say: "history", Room: listed(in)}
	if len(lines) == 0 {
		res.Say = "history_none"
		return res, nil
	}
	if res.Page.Zone, err = dbq.New(tx).UserZone(ctx); err != nil {
		return Result{}, err
	}
	n := 0
	for size := 0; n < min(len(lines), most); n++ {
		if size += lines[n].long(); n > 0 && size > long {
			break
		}
	}
	if n < len(lines) {
		res.Page.Before = ids[n-1]
	}
	res.Page.show(lines[:n], maxLine)
	if !code {
		res.Page.apart()
		return res, nil
	}
	for i, l := range res.Page.Lines {
		if l.Kind == events.KindMessage {
			res.Page.Lines[i].Text = l.Bare
		}
	}
	return res, nil
}

// Before is what was said last in the agent's room before an event and
// without it, for one that comes in then.
func (c Call) Before(ctx context.Context, tx pgx.Tx, event int64) (Result, error) {
	called, err := Names(ctx, tx, c.Conversation, c.Agent, c.User, c.Self, c.Address)
	if err != nil {
		return Result{}, err
	}
	lines, ids, err := lines(ctx, tx, c.Conversation, c.Agent, called, event, &c.Member, latest)
	if err != nil {
		return Result{}, err
	}
	res := Result{Say: "history_none"}
	if len(lines) == 0 {
		return res, nil
	}
	res.Say = "caught_up"
	if res.Page.Zone, err = dbq.New(tx).UserZone(ctx); err != nil {
		return Result{}, err
	}
	n := min(len(lines), latest)
	if n < len(lines) {
		res.Page.Before = ids[n-1]
	}
	for _, most := range []int{4_000, 1_200, 400, 200} {
		size := 0
		for _, l := range lines[:n] {
			size += lead*(1+len(l.Files)) + min(most, utf8.RuneCountInString(l.Text))
		}
		if size <= maxPage || most == 200 {
			res.Page.show(lines[:n], most)
			res.Page.apart()
			break
		}
	}
	return res, nil
}

// show takes the lines, which have the latest first, with so much of each.
func (p *Page) show(lines []Line, most int) {
	for _, l := range slices.Backward(lines) {
		if r := []rune(l.Text); len(r) > most {
			l.Text, p.Cut = string(r[:most])+"…", true
		}
		p.Lines = append(p.Lines, l)
	}
}

// apart sets in all that is said but its first line, so that no other looks like an entry of
// its own.
func (p *Page) apart() {
	for i := range p.Lines {
		p.Lines[i].Text = strings.ReplaceAll(Quote(p.Lines[i].Text), "\n", "\n  ")
	}
}

// Beside is what the coding agent in the agent's room is called; empty when there
// is none.
func (c Call) Beside(ctx context.Context, q dbq.DBTX) (string, error) {
	there, err := members(ctx, q, c.Conversation)
	if coding := (place{members: there}).coding(); coding != nil {
		return CodingNames[coding.Vendor], err
	}
	return "", err
}

// Here tells of the room the agent is in: what it is about, and who else is
// there. Name is what the agent is called there, when that is not its own
// name: another one is called so.
func (c Call) Here(ctx context.Context, q dbq.DBTX, own string) (Result, error) {
	r, err := dbq.New(q).GetConversation(ctx, c.Conversation)
	if err != nil {
		return Result{}, fmt.Errorf("read room %s: %w", c.Conversation, err)
	}
	p := place{Conversation: r.Conversation}
	if p.members, err = members(ctx, q, p.ID); err != nil {
		return Result{}, err
	}
	all, err := p.people(ctx, q, c.User, c.Self)
	if err != nil {
		return Result{}, err
	}
	res := Result{Say: "room", Room: listed(p.Conversation)}
	if res.Room.From, err = c.opened(ctx, q, p.Conversation); err != nil {
		return Result{}, err
	}
	for _, one := range all {
		switch {
		case one.ID == c.Agent && one.Name != own:
			res.Name = one.Name
		case one.ID != c.Agent && p.of(one.ID) != uuid.Nil:
			res.People = append(res.People, one)
		}
	}
	return res, nil
}

// Works is where the room works that the agent is in; empty where nobody has said it.
// Its Space has a name when the agent has that too. Of any other it learns nothing.
func (c Call) Works(ctx context.Context, q dbq.DBTX) (Place, error) {
	return c.worksIn(ctx, q, c.Conversation)
}

func (c Call) worksIn(ctx context.Context, q dbq.DBTX, room uuid.UUID) (Place, error) {
	at, err := PlaceOf(ctx, q, room)
	if err != nil || at.Space == uuid.Nil {
		return Place{}, err
	}
	has, err := dbq.New(q).ListSpacesOf(ctx, c.Agent)
	if err != nil {
		return Place{}, err
	}
	at.Name, at.Directory = "", Plain(at.Directory, maxPlace)
	if i := slices.IndexFunc(has, func(s dbq.ListSpacesOfRow) bool { return s.Space.ID == at.Space }); i >= 0 {
		at.Name = Plain(has[i].Space.Name, maxPlace)
	}
	return at, nil
}

// lines are one more than most of the last events before one, the latest
// first, and their ids, as one of those there reads them.
func lines(ctx context.Context, tx pgx.Tx, room, one uuid.UUID, called map[uuid.UUID]Called, before int64, missedBy *uuid.UUID, most int) ([]Line, []int64, error) {
	rows, err := dbq.New(tx).History(ctx, dbq.HistoryParams{
		ConversationID: &room, Before: before, AgentID: one, MissedBy: missedBy, Most: int32(most) + 1, //nolint:gosec // a page
	})
	if err != nil {
		return nil, nil, fmt.Errorf("what happened in %s: %w", room, err)
	}
	found := make([]events.Event, len(rows))
	for i, r := range rows {
		found[i] = events.FromRow(r.Event, r.Author)
	}
	edited, err := events.Now(ctx, tx, found)
	if err != nil {
		return nil, nil, err
	}
	lines, ids := make([]Line, len(rows)), make([]int64, len(rows))
	for i, e := range found {
		ids[i] = e.ID
		if lines[i], err = LineOf(e, called); err != nil {
			return nil, nil, err
		}
		lines[i].Edited = edited[e.ID]
	}
	return lines, ids, nil
}

// LineOf tells an event with everybody by the name they are called.
func LineOf(e events.Event, called map[uuid.UUID]Called) (Line, error) {
	l := Line{Kind: e.Kind, At: e.At, By: called[e.Author].Name}
	var err error
	switch e.Kind {
	case events.KindMessage:
		var m events.Message
		err = e.Decode(&m)
		l.Text, l.Files, l.Quote, l.Turn = Breaks(events.EmojiByID(m.Text, m.Emoji)), m.Files, m.Quote, m.Turn
		l.Whisper, l.Named, l.Unshown, l.ForwardedFrom, l.Via = m.Whisper, m.Named, m.Unshown, m.ForwardedFrom, m.Via
		l.Number, l.ReplyTo, l.Pictures, l.Bare = e.ID, m.ReplyTo, m.Emoji, events.WithoutTags(m.Text, m.Emoji)
		if m.ReplyTo != nil {
			l.ReplyBy = called[m.ReplyTo.By].Name
		}
		for _, id := range m.To {
			l.To = append(l.To, called[id].Name)
		}
		l.All = m.All
		if m.Topic != nil {
			l.Thread = cmp.Or(Plain(m.Topic.Name, MaxTopic), Plain(m.Topic.ID, MaxTopic))
		}
	case events.KindLetter: // the first that was said in a main conversation
		var m events.Letter
		err = e.Decode(&m)
		l.Kind, l.Text = events.KindMessage, Breaks(m.Text)
	case events.KindReaction:
		var r events.Reaction
		err = e.Decode(&r)
		l.ReplyTo, l.ReplyBy, l.Number, l.Whisper = &r.Of, called[r.Of.By].Name, r.Of.Event, r.Whisper
		for _, one := range r.Emoji {
			l.Emoji = append(l.Emoji, shown(one))
		}
		l.Pictures = r.Pictures
	case events.KindEdited:
		var m events.Edited
		err = e.Decode(&m)
		l.ReplyTo, l.ReplyBy, l.Number = &m.Of, called[m.Of.By].Name, m.Of.Event
		l.Text, l.Pictures = Breaks(events.EmojiByID(m.Text, m.Emoji)), m.Emoji
		if !m.SameFiles {
			l.Files, l.Named = m.Files, m.Named
		}
	case events.KindPass:
		var p events.Pass
		err = e.Decode(&p)
		l.Text, l.ToMain, l.Topic, l.Private, l.Group, l.Out = Breaks(p.Text), p.ToMain, p.Topic, p.Private, p.Group, p.Out
		if p.Other != nil {
			l.Other, l.OtherID, l.OtherPrivate, l.OtherGroup = p.Other.Topic, p.Other.ID.String(), p.Other.Private, p.Other.Group
		}
	case events.KindJoined, events.KindRemoved, events.KindNudge:
		var m events.Member
		err = e.Decode(&m)
		l.Whom = called[m.Member].Name
	case events.KindRenamed:
		var r events.Renamed
		err = e.Decode(&r)
		l.Text = r.Topic
	case events.KindNamed:
		var n events.Named
		err = e.Decode(&n)
		l.Whom, l.Text = Plain(n.From, maxShown), Plain(n.To, maxShown)
	case events.KindPaused, events.KindResumed, events.KindParted, events.KindMet:
		var p events.Paused // the others say more, of no use here
		err = e.Decode(&p)
		l.Whom = called[p.Agent].Name
	case events.KindCommand:
		err = e.Decode(&l.Command)
	case events.KindReminder:
		var r events.Reminder
		err = e.Decode(&r)
		l.Text = Breaks(r.Text)
	case events.KindAwait:
		var a events.Await
		err = e.Decode(&a)
		l.Text, l.Topic = Breaks(a.Text), a.Topic
	case events.KindListener:
		var h events.Listener
		err = e.Decode(&h)
		l.Text, l.Number = Breaks(h.Text), int64(h.Number)
	case events.KindProgram:
		var p events.Program
		err = e.Decode(&p)
		l.Text, l.Space = Breaks(p.Text), p.Space
	case events.KindTurn:
		err = e.Decode(&l.Turn)
	case events.KindSecretSettled:
		err = e.Decode(&l.Settled)
		l.Text = Breaks(l.Settled.Output)
	case events.KindStopped:
		var s events.Stopped
		err = e.Decode(&s)
		l.Private, l.Blocked, l.Group = s.Private, s.Blocked, s.Group
	default:
		err = errors.New("unknown kind " + e.Kind)
	}
	return l, err
}
