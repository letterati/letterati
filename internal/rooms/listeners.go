package rooms

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/filter"
)

// How many listeners an agent has at once, and how long what it writes to itself with one
// may be, in characters.
const (
	MaxListeners    = 20
	MaxListenerText = 1_000
	MaxFilter       = 2_000

	// maxLast is how much of what was said it is told, in characters. The rest it can read
	// where that was said.
	maxLast = 2_000
	// everywhere is what an agent writes for a listener or a rule that is for no one place.
	everywhere = "everywhere"
)

// Listener is what has something wake an agent whenever it happens, whomever that is for. A
// rule of the agent's own (Rule) says only how something wakes it that does so anyway, so
// neither comes before the other.
type Listener struct {
	Number int32
	// On is one of events.Listened.
	On string
	// ID and Topic are those of the conversation it is for, or whom the private chat is
	// with; with Main it is the agent's main one. Without an ID it is for all in a Place,
	// one of those that a rule may be for, or for everywhere.
	ID, Topic, Place     string
	Main, Private, Group bool
	Once                 bool
	// Filter is what says which of these wake it; empty when all do.
	Filter, Text string

	member uuid.UUID // the agent, where it set this
}

// Listening is what an agent wants to listen for, as it wrote it.
type Listening struct {
	On, Place, Filter, Text string
	Once                    bool
}

// listeners are those that the agent has.
func (c Call) listeners(ctx context.Context, tx pgx.Tx) ([]Listener, error) {
	rows, err := dbq.New(tx).ListListeners(ctx, c.Agent)
	if err != nil {
		return nil, fmt.Errorf("the listeners of agent %s: %w", c.Agent, err)
	}
	out := make([]Listener, len(rows))
	for i, r := range rows {
		l := r.Listener
		out[i] = Listener{
			Number: l.Number, On: l.Event, Once: l.Once, Text: l.Text, Topic: Plain(r.Topic, MaxTopic), Place: l.Place,
			Main: r.Main, Private: r.Outside == events.OutsidePrivate, Group: r.Outside == events.OutsideGroup, member: l.MemberID,
		}
		if l.ConversationID != nil {
			out[i].ID = Short(*l.ConversationID)
		}
		if l.Filter != nil {
			out[i].Filter = *l.Filter
		}
	}
	return out, nil
}

// Listen adds a listener. Whoever calls it holds the agent's timeline, here and for
// CancelListener.
func (c Call) Listen(ctx context.Context, tx pgx.Tx, l Listening) (Result, error) {
	res := Result{Refused: true}
	no := func(say string, most int) (Result, error) {
		res.Say, res.Max = say, most
		return res, nil
	}
	set := dbq.AddListenerParams{AgentID: c.Agent, MemberID: c.Member, Event: strings.TrimSpace(l.On), Once: l.Once, Text: events.Clean(l.Text), Now: c.Now}
	if res.Name = set.Event; !slices.Contains(events.Listened, set.Event) {
		return no("listener_no_event", 0)
	}
	place := strings.TrimSpace(l.Place)
	if c.Apart {
		place = hereName
	}
	switch place {
	case everywhere:
	case InRooms, InPrivate, InGroups:
		// Coding agents are in rooms alone.
		if set.Place = place; set.Event == events.OnCoding && place != InRooms {
			return no("listener_never", 0)
		}
	default:
		at, found := c.Conversation, true
		if place == mainName {
			main, err := dbq.New(tx).MainConversation(ctx, c.Agent)
			if err != nil {
				return Result{}, fmt.Errorf("the main conversation of agent %s: %w", c.Agent, err)
			}
			at = main
		} else if place != hereName {
			there, ok, err := c.room(ctx, tx, place)
			if err != nil {
				return Result{}, err
			}
			at, found = there.ID, ok
		}
		if !found {
			return no("listener_no_place", 0)
		}
		p, err := enter(ctx, tx, at)
		if err != nil {
			return Result{}, err
		}
		res.Room = listed(p.Conversation)
		switch {
		case p.ArchivedAt != nil:
			return no("listener_archived", 0)
		case !p.has(set.Event, c.Agent):
			return no("listener_never", 0)
		}
		set.ConversationID = &p.ID
	}
	others, err := c.listeners(ctx, tx)
	if err != nil {
		return Result{}, err
	}
	res.Size = utf8.RuneCountInString(set.Text)
	switch {
	case res.Size == 0:
		return no("listener_no_text", 0)
	case res.Size > MaxListenerText:
		return no("listener_text_long", MaxListenerText)
	case len(others) >= MaxListeners:
		return no("listener_full", MaxListeners)
	}
	if written := events.Clean(l.Filter); written != "" {
		if res.Size = utf8.RuneCountInString(written); res.Size > MaxFilter {
			return no("listener_filter_long", MaxFilter)
		}
		if res.Tried, err = c.try(ctx, tx, set, written); err != nil {
			return Result{}, err
		}
		if res.Tried.Problem != "" {
			return no("listener_filter_wrong", 0)
		}
		set.Filter = &written
	}
	number, err := dbq.New(tx).AddListener(ctx, set)
	if err != nil {
		return Result{}, fmt.Errorf("add a listener: %w", err)
	}
	if others, err = c.listeners(ctx, tx); err != nil {
		return Result{}, err
	}
	if res.Page.Zone, err = dbq.New(tx).UserZone(ctx); err != nil {
		return Result{}, err
	}
	res.Say, res.Refused = "listener_set", false
	res.Listeners = slices.DeleteFunc(others, func(one Listener) bool { return one.Number != number })
	return res, nil
}

// has says whether there can be anything of a kind here that an agent hears. One that got
// the place wrong would never learn of it otherwise.
func (p place) has(on string, agent uuid.UUID) bool {
	one := p.coding()
	return p.of(agent) != uuid.Nil && (on != events.OnCoding || one != nil && one.Awake)
}

// CancelListener takes one away.
func (c Call) CancelListener(ctx context.Context, tx pgx.Tx, number int32) (Result, error) {
	of := dbq.CancelListenerParams{AgentID: c.Agent, Number: number}
	if c.Apart {
		of.MemberID = &c.Member
	}
	n, err := dbq.New(tx).CancelListener(ctx, of)
	if err != nil {
		return Result{}, fmt.Errorf("cancel listener %d: %w", number, err)
	}
	if n == 0 {
		return Result{Say: "listener_unknown", Refused: true, Number: int64(number)}, nil
	}
	return Result{Say: "listener_cancelled", Number: int64(number)}, nil
}

// happening is something that agents may listen for.
type happening struct {
	on string
	// event is what was recorded of it. How soon and how often it may wake those who listen
	// goes by that (wake).
	event int64
	// by is the member who did it, and made the one who brought it about otherwise, if
	// anybody did. No agent listens to itself.
	by, made uuid.UUID
	// byAgent says that this is an agent.
	byAgent bool
	// only are the members who may know of it, or nil when all may.
	only []uuid.UUID
	// what is what they are told of it, once it is known that somebody listens; nil when it
	// is nothing they could listen for after all.
	what func() (*events.Listener, error)
}

// heed tells those who listen for something that it has happened here, each where it set
// that, unless its filter leaves this out, and says whether there was anybody. A listener
// whose filter fails is over, and its agent is told that instead of never hearing again.
func (p place) heed(ctx context.Context, tx pgx.Tx, h happening, now time.Time) (bool, error) {
	if p.ArchivedAt != nil {
		return false, nil
	}
	q := dbq.New(tx)
	rows, err := q.ListenersFor(ctx, dbq.ListenersForParams{Event: h.on, Place: p.kind(), ConversationID: p.ID})
	if err != nil {
		return false, fmt.Errorf("who listens in %s: %w", p.ID, err)
	}
	there := p.agents()
	rows = slices.DeleteFunc(rows, func(l dbq.Listener) bool {
		one := p.of(l.AgentID)
		return !slices.Contains(there, one) || one == h.by || one == h.made || h.only != nil && !slices.Contains(h.only, one)
	})
	if len(rows) == 0 {
		return false, nil
	}
	what, err := h.what()
	if err != nil || what == nil {
		return false, err
	}
	event, err := q.EventByID(ctx, h.event)
	if err != nil {
		return false, fmt.Errorf("read event %d: %w", h.event, err)
	}
	byUser, told := h.by == p.user(), false
	for _, l := range rows {
		ear, err := listening(ctx, tx, p.of(l.AgentID))
		if err != nil {
			return false, err
		}
		what.Failed = ""
		if l.Filter != nil {
			e, err := ear.about(ctx, tx, l.Event, event)
			if err != nil {
				return false, err
			}
			through, problem := filter.Run(ctx, *l.Filter, ear.zone, []map[string]any{e.given()})
			if problem == "" && !through[0] {
				continue
			}
			what.Failed = Plain(problem, maxProblem)
		}
		if what.By, what.Vouched = "", false; !byUser {
			by, err := ear.name(ctx, tx, p.ID, h.by)
			if err != nil {
				return false, err
			}
			what.By, what.Vouched = by.Name, !by.Guest
		}
		if err := p.heard(ctx, tx, l, *what, h, now); err != nil {
			return false, err
		}
		told = true
	}
	return told, nil
}

// heard tells an agent of an event that its listener is for: in the conversation it set that
// in, or in its main one, as with a reminder. What another agent did wakes it at the
// intervals that it has for what others say to it, if it has any.
func (p place) heard(ctx context.Context, tx pgx.Tx, l dbq.Listener, e events.Listener, h happening, now time.Time) error {
	e.Number, e.Text, e.SetAt, e.Once = l.Number, l.Text, l.SetAt, l.Once
	e.ID, e.Topic, e.Main, e.Private, e.Group = Short(p.ID), p.Topic, p.main, p.private, p.group
	how := func(there place, member uuid.UUID) (events.Waking, error) {
		if h.byAgent {
			rule, err := there.waking(ctx, tx, events.OnMessage, events.ByAgent)
			if err != nil {
				return events.Waking{}, err
			}
			if w := rule(member); w.How == events.WakeSlow {
				return w, nil
			}
		}
		return events.WakingHeard(l.Event), nil
	}
	if err := aside(ctx, tx, l.MemberID, now, how, func(agent uuid.UUID, there place, room string) events.New {
		e.Room, e.Here = room, there.ID == p.ID
		if e.Here {
			e.Said, e.Cut, e.Files, e.Sticker = "", false, nil, nil // it stands above, as it came
		}
		return events.New{RequestID: fmt.Sprintf("listener:%s:%d:%d", agent, l.Number, h.event), Kind: events.KindListener, Payload: e, At: now, BecauseOf: h.event}
	}); err != nil {
		return err
	}
	if !l.Once && e.Failed == "" {
		return nil
	}
	return dbq.New(tx).EndListener(ctx, dbq.EndListenerParams{AgentID: l.AgentID, Number: l.Number})
}

// message is what those who listen are told of one; nil when the event is none.
func (p place) message(ctx context.Context, tx pgx.Tx, event int64) (*events.Listener, error) {
	e, _, err := messageIn(ctx, tx, p.ID, event)
	if err != nil || e == nil {
		return nil, err
	}
	of, err := events.ReplyTo(*e, uuid.Nil)
	if err != nil {
		return nil, err
	}
	var m events.Message
	if err := e.Decode(&m); err != nil {
		return nil, err
	}
	out := &events.Listener{On: events.OnMessage, Message: event, Files: of.Files, Sticker: of.Sticker}
	out.Said, out.Cut = begins(events.WithoutTags(m.Text, m.Emoji))
	return out, nil
}

// begins is as much of what was said as an agent is told, and whether there is more.
func begins(said string) (string, bool) {
	r := []rune(said)
	return string(r[:min(len(r), maxLast)]), len(r) > maxLast
}
