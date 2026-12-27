package rooms

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
)

// What an agent may wait for at once, how long what it writes to itself may be, in
// characters, and the bounds of the times, in minutes.
const (
	MaxAwaits    = 20
	MaxAwaitText = 1_000
	MaxStill     = 7 * 24 * 60
	MaxAwaited   = 30 * 24 * 60

	// maxLast is how much of what was said last it is told, in characters. The rest
	// it can read in the room.
	maxLast = 2_000

	awaitWaiting   = "waiting"
	awaitOver      = "over"
	awaitCancelled = "cancelled"
)

// Await is something an agent waits for in a room: that nobody else says anything for
// Quiet, or, when that is 0, that the coding agent there stops.
type Await struct {
	Number int32
	Room   Listed
	Quiet  time.Duration
	Every  bool
	Until  time.Time
	Text   string
}

// Awaiting is what an agent wants to do about these, as it wrote it.
type Awaiting struct {
	Action, Room, Condition, Text string
	Quiet, Within                 *int64 // minutes
	Every                         bool
	Number                        int32
}

func awaited(a dbq.Await, topic string) Await {
	out := Await{Number: a.Number, Room: Listed{ID: Short(a.ConversationID), Topic: topic}, Every: a.Every, Text: a.Text, Quiet: still(a)}
	if a.UntilAt != nil {
		out.Until = *a.UntilAt
	}
	return out
}

func still(a dbq.Await) time.Duration {
	if a.QuietSeconds == nil {
		return 0
	}
	return time.Duration(*a.QuietSeconds) * time.Second
}

// Await sets, lists or cancels what the agent waits for. Whoever calls it holds the
// agent's timeline.
func (c Call) Await(ctx context.Context, tx pgx.Tx, w Awaiting) (Result, error) {
	q, res := dbq.New(tx), Result{Refused: true, Number: int64(w.Number)}
	all, err := q.ListAwaits(ctx, c.Agent)
	if err != nil {
		return Result{}, fmt.Errorf("what agent %s waits for: %w", c.Agent, err)
	}
	if res.Zone, err = q.UserZone(ctx); err != nil {
		return Result{}, err
	}
	switch w.Action {
	case "set":
		return c.await(ctx, tx, w, len(all), res)
	case "list":
		res.Say, res.Refused = "awaits_listed", false
		for _, a := range all {
			res.Awaits = append(res.Awaits, awaited(a.Await, a.Topic))
		}
		return res, nil
	case "cancel":
		a, err := q.HoldAwait(ctx, dbq.HoldAwaitParams{AgentID: c.Agent, Number: w.Number})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && a.State != awaitWaiting {
			res.Say = "await_unknown"
			return res, nil
		}
		if err != nil {
			return Result{}, err
		}
		res.Say, res.Refused = "await_cancelled", false
		return res, q.EndAwait(ctx, dbq.EndAwaitParams{AgentID: c.Agent, Number: w.Number, State: awaitCancelled})
	}
	res.Say = "await_what"
	return res, nil
}

func (c Call) await(ctx context.Context, tx pgx.Tx, w Awaiting, others int, res Result) (Result, error) {
	no := func(say string, most int) (Result, error) {
		res.Say, res.Max = say, most
		return res, nil
	}
	set := dbq.AddAwaitParams{AgentID: c.Agent, MemberID: c.Member, ConversationID: c.Conversation, Every: w.Every, Text: events.Clean(w.Text), Now: c.Now}
	if strings.TrimSpace(w.Room) != "" {
		there, found, err := c.room(ctx, tx, w.Room)
		if err != nil {
			return Result{}, err
		}
		if !found {
			return noRoom, nil
		}
		set.ConversationID = there.ID
	}
	p, err := enter(ctx, tx, set.ConversationID)
	if err != nil {
		return Result{}, err
	}
	res.Room = listed(p.Conversation)
	res.Size = utf8.RuneCountInString(set.Text)
	switch {
	case p.main || p.outside():
		return no("await_no_room", 0)
	case p.ArchivedAt != nil:
		return no("await_archived", 0)
	case res.Size == 0:
		return no("await_no_text", 0)
	case res.Size > MaxAwaitText:
		return no("await_text_long", MaxAwaitText)
	case others >= MaxAwaits:
		return no("await_full", MaxAwaits)
	}
	switch w.Condition {
	case "stopped":
		if one := p.coding(); one == nil || !one.Awake {
			return no("await_no_coding", 0)
		}
	case "quiet":
		if w.Quiet == nil || *w.Quiet < 1 || *w.Quiet > MaxStill {
			return no("await_no_quiet", MaxStill)
		}
		secs, due := int32(*w.Quiet*60), c.Now.Add(time.Duration(*w.Quiet)*time.Minute) //nolint:gosec // at most a week
		set.QuietSeconds, set.DueAt = &secs, &due
	default:
		return no("await_no_condition", 0)
	}
	if w.Within != nil {
		if *w.Within < 1 || *w.Within > MaxAwaited {
			return no("await_no_within", MaxAwaited)
		}
		until := c.Now.Add(time.Duration(*w.Within) * time.Minute)
		set.UntilAt = &until
	}
	a, err := dbq.New(tx).AddAwait(ctx, set)
	if err != nil {
		return Result{}, fmt.Errorf("wait for something: %w", err)
	}
	res.Say, res.Refused, res.Awaits = "await_set", false, []Await{awaited(a, p.Topic)}
	return res, nil
}

// AwaitDue is one that comes true or is given up at a time.
type AwaitDue = dbq.AwaitsDueRow

// AwaitsBy returns those of all agents that are due by a time, the first one first.
func AwaitsBy(ctx context.Context, q dbq.DBTX, at time.Time) ([]AwaitDue, error) {
	return dbq.New(q).AwaitsDue(ctx, at)
}

// Awaited tells the agent of one that is due, unless something was said meanwhile, or it
// is over.
func Awaited(ctx context.Context, tx pgx.Tx, d AwaitDue, now time.Time) error {
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return err
	}
	a, err := q.HoldAwait(ctx, dbq.HoldAwaitParams{AgentID: d.AgentID, Number: d.Number})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && a.State != awaitWaiting {
		return nil
	}
	if err != nil {
		return err
	}
	quiet, late := a.DueAt != nil && !a.DueAt.After(now), a.UntilAt != nil && !a.UntilAt.After(now)
	switch {
	case quiet:
		last, err := q.LastHeardIn(ctx, dbq.LastHeardInParams{ConversationID: &a.ConversationID, AgentID: a.AgentID})
		var m events.Message
		if errors.Is(err, pgx.ErrNoRows) {
			return met(ctx, tx, a, events.Await{}, now)
		}
		if err == nil {
			err = events.FromRow(last.Event, last.Author).Decode(&m)
		}
		if err != nil {
			return err
		}
		called, err := Names(ctx, tx, a.ConversationID, a.AgentID, "", "")
		if err != nil {
			return err
		}
		e := events.Await{Last: events.WithoutTags(m.Text, m.Emoji), Event: last.Event.ID}
		if !last.ByUser {
			e.By = called[*last.Author]
		}
		return met(ctx, tx, a, e, now)
	case late:
		return met(ctx, tx, a, events.Await{How: events.AwaitExpired}, now)
	}
	return nil
}

// Asks tells those who wait for the coding agent in a room to stop that it has, for it
// asks the user to approve something: request is the id of that, and last what it is, in
// short. The user waits to be told of it when nobody was.
func Asks(ctx context.Context, tx pgx.Tx, room, request uuid.UUID, last string, w events.Waits, now time.Time) error {
	told, err := halted(ctx, tx, room, uuid.Nil, events.AwaitAsks, last, now)
	if err != nil || told {
		return err
	}
	return waitsForUser(ctx, tx, room, &request, w, now)
}

// halted tells those who wait for the coding agent in a room to stop that it has, and
// whether there was anybody: how is the state of the turn that ended, or
// events.AwaitAsks, and last what it said or asks for. When one agent made it stop itself,
// what that waited for once is over, and it is not told.
func halted(ctx context.Context, tx pgx.Tx, room, by uuid.UUID, how, last string, now time.Time) (told bool, err error) {
	all, err := dbq.New(tx).AwaitsStop(ctx, room)
	if err != nil {
		return false, fmt.Errorf("who waits for the coding agent in %s: %w", room, err)
	}
	for _, a := range all {
		if a.AgentID == by {
			err = dbq.New(tx).MeetAwait(ctx, dbq.MeetAwaitParams{AgentID: a.AgentID, Number: a.Number})
		} else {
			told, err = true, met(ctx, tx, a, events.Await{How: how, Last: last}, now)
		}
		if err != nil {
			return told, err
		}
	}
	return told, nil
}

// begins is as much of what was said last as an agent is told, and whether there is more.
func begins(last string) (string, bool) {
	r := []rune(last)
	return string(r[:min(len(r), maxLast)]), len(r) > maxLast
}

// met tells an agent what became of what it waited for: in the conversation it set that
// in, or in its main one, as with a reminder.
func met(ctx context.Context, tx pgx.Tx, a dbq.Await, e events.Await, now time.Time) error {
	q := dbq.New(tx)
	there, err := q.GetConversation(ctx, a.ConversationID)
	if err != nil {
		return err
	}
	e.Number, e.Text, e.SetAt, e.QuietMS = a.Number, a.Text, a.SetAt, still(a).Milliseconds()
	e.Every, e.Topic, e.ID = a.Every && e.How != events.AwaitExpired, there.Conversation.Topic, Short(a.ConversationID)
	e.Last, e.Cut = begins(e.Last)
	if err := alone(ctx, tx, a.MemberID, events.OnAwait, now, func(agent uuid.UUID, room string) events.New {
		e.Room = room
		return events.New{RequestID: fmt.Sprintf("await:%s:%d:%d", agent, a.Number, a.Met+1), Kind: events.KindAwait, Payload: e, At: now}
	}); err != nil {
		return err
	}
	if e.How == events.AwaitExpired {
		return q.EndAwait(ctx, dbq.EndAwaitParams{AgentID: a.AgentID, Number: a.Number, State: awaitOver})
	}
	return q.MeetAwait(ctx, dbq.MeetAwaitParams{AgentID: a.AgentID, Number: a.Number})
}
