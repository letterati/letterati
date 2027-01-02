package rooms

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
)

// MaxSaid is how long one message of a coding agent's may be that it says with
// a tool.
const MaxSaid = 20_000

// CodingCall is a coding agent at work in its room: what it does there with one
// call of a tool. It is the counterpart of Call, which is an agent's.
type CodingCall struct {
	// Coding is the coding agent, as coding_agents has it.
	Coding uuid.UUID
	// ID makes what the call does count once, however often it arrives.
	ID  string
	Now time.Time
	// User and Self are the words for the user and for the coding agent itself
	// in what it reads, in its language.
	User, Self string
}

// Say says something in the room while it works. It wakes the agent it names,
// and nobody when it names none; what it says at the end of a turn is told by
// itself (internal/codingagent). A Result that is Refused has no effect.
//
// files are those that go along, which are there and in no message yet.
//
// It holds the installation, so that tx must not hold the coding agent's row
// yet. The texts for what it returns are in internal/prompt, as an agent's
// are: Voice.Room.
func (c CodingCall) Say(ctx context.Context, tx pgx.Tx, text string, to []string, files []uuid.UUID) (Result, error) {
	if c.Now.IsZero() {
		return Result{}, errors.New("a coding agent's call has no time")
	}
	p, row, err := c.enter(ctx, tx)
	if err != nil {
		return Result{}, err
	}
	// The answer to a call can get lost, and it comes again. Whatever has become of
	// the room since, it was said.
	if known, err := c.Known(ctx, tx); err != nil || known {
		return Result{Say: "coding_said"}, err
	}
	if row.CodingAgent.StoppingAt != nil || p.ArchivedAt != nil {
		return Result{Say: "coding_say_stopped", Refused: true}, nil
	}
	if text = events.Clean(text); text == "" && len(files) == 0 {
		return Result{Say: "say_empty", Refused: true}, nil
	}
	if utf8.RuneCountInString(text) > MaxSaid {
		return Result{Say: "say_long", Refused: true}, nil
	}
	people, err := p.people(ctx, tx, c.User, c.Self)
	if err != nil {
		return Result{}, err
	}
	there := pick(people, func(one Person) bool { return one.ID != c.Coding && p.of(one.ID) != uuid.Nil })
	named, bad := p.named(there, to)
	if bad != nil {
		return *bad, nil
	}
	sent, ok, err := events.Take(ctx, tx, files)
	if err == nil && !ok {
		err = ErrFiles
	}
	if err != nil {
		return Result{}, err
	}
	res := Result{Say: "coding_said"}
	res.Dormant, res.Parted = p.dormant(there, named)
	_, _, err = p.said(ctx, tx, row.MemberID, c.request(), events.Message{Text: text, To: named, Files: sent}, c.Now)
	return res, err
}

// request is what names what the call says among all events.
func (c CodingCall) request() string { return fmt.Sprintf("say:%s:%s", c.Coding, c.ID) }

// Known reports whether the call has said something already.
func (c CodingCall) Known(ctx context.Context, tx pgx.Tx) (bool, error) {
	return dbq.New(tx).HasEvent(ctx, c.request())
}

// History reads what happened in the room, the latest first and then
// backwards, as Call.History does for an agent.
func (c CodingCall) History(ctx context.Context, tx pgx.Tx, before int64) (Result, error) {
	p, _, err := c.enter(ctx, tx)
	if err != nil {
		return Result{}, err
	}
	called, err := Names(ctx, tx, p.ID, c.Coding, c.User, c.Self, "")
	if err != nil {
		return Result{}, err
	}
	return history(ctx, tx, p.Conversation, c.Coding, called, before, false)
}

// enter is the coding agent's room, and how it stands there.
func (c CodingCall) enter(ctx context.Context, tx pgx.Tx) (place, dbq.GetCodingAgentRow, error) {
	row, err := dbq.New(tx).GetCodingAgent(ctx, c.Coding)
	if err != nil {
		return place{}, row, fmt.Errorf("the room of coding agent %s: %w", c.Coding, err)
	}
	p, err := enter(ctx, tx, row.ConversationID)
	return p, row, err
}

// TurnRequest is the request id of the end of a turn, before the turn's own.
const TurnRequest = "turn:"

// TurnEnd is the end of a coding agent's turn, or that one could not begin.
type TurnEnd struct {
	Conversation, Member uuid.UUID
	// Request makes it count once.
	Request string
	// Text is the last it said; empty when it had no last word.
	Text string
	Turn events.Turn
	// For are the members whose words went into it, or were to; none when the
	// user has stopped it, for then nobody waits any more.
	For []uuid.UUID
	Now time.Time
}

// turnStopped is the state of a turn that somebody ended, who knows of it
// (internal/codingagent/driver).
const turnStopped = "stopped"

// turnDone is the state of one that came to its end by itself.
const turnDone = "done"

// EndTurn tells the room of the end of a turn. That answers whoever's words went
// into it: an agent among them is named, and wakes, and the user is named beside
// it when they asked too. Without a last word it is told only where an agent is. An
// agent that ended the turn by taking the coding agent out knows of it, and is not
// woken. When only the user asked, and nobody listens for it, they may have to be told
// (TellAway).
func EndTurn(ctx context.Context, tx pgx.Tx, e TurnEnd) error {
	p, err := enter(ctx, tx, e.Conversation)
	if err != nil {
		return err
	}
	var by uuid.UUID
	if c := p.coding(); c == nil || c.ID != e.Member {
		author, err := dbq.New(tx).RemovedBy(ctx, dbq.RemovedByParams{ConversationID: &p.ID, Member: e.Member.String()})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("who took coding agent %s out: %w", e.Member, err)
		}
		if i := slices.IndexFunc(p.members, func(m dbq.MembersOfRow) bool { return author != nil && m.ID == *author }); i >= 0 {
			by = p.members[i].ID
		}
	}
	there := p.agents()
	to := slices.DeleteFunc(slices.Clone(there), func(one uuid.UUID) bool {
		return one == by || !slices.Contains(e.For, one) || p.ArchivedAt != nil
	})
	asked := slices.Contains(e.For, p.user())
	only := asked && len(to) == 0
	if asked && !only {
		to = append(to, p.user())
	}
	event, fresh := int64(0), true
	if e.Text != "" {
		event, fresh, err = p.said(ctx, tx, e.Member, e.Request, events.Message{Text: e.Text, To: to, Turn: &e.Turn}, e.Now)
	} else if len(there) > 0 {
		event, fresh, err = p.record(ctx, tx, e.Request, events.KindTurn, e.Turn, words{by: e.Member, to: to, at: e.Now})
	}
	if err != nil || !fresh {
		return err
	}
	listens, err := p.heed(ctx, tx, happening{on: events.OnCoding, event: event, by: e.Member, made: by, what: func() (*events.Listener, error) {
		what := &events.Listener{On: events.OnCoding, State: e.Turn.State}
		what.Said, what.Cut = begins(cmp.Or(e.Text, e.Turn.Detail))
		return what, nil
	}}, e.Now)
	if err != nil || !only || listens || e.Turn.State == turnStopped || p.ArchivedAt != nil {
		return err
	}
	w := events.Waits{Turn: &e.Turn}
	w.Last, w.Cut = begins(e.Text)
	if i := slices.IndexFunc(p.members, func(m dbq.MembersOfRow) bool { return m.ID == e.Member }); i >= 0 {
		w.By = CodingNames[p.members[i].Vendor]
	}
	return waitsForUser(ctx, tx, p.ID, nil, nil, w, e.Now)
}

// said records what a coding agent said, once, and tells it. It reports false when that was
// done before, as record does.
func (p place) said(ctx context.Context, tx pgx.Tx, by uuid.UUID, request string, m events.Message, now time.Time) (int64, bool, error) {
	return p.record(ctx, tx, request, events.KindMessage, m, words{by: by, to: m.To, at: now})
}

func (p place) record(ctx context.Context, tx pgx.Tx, request, kind string, payload any, w words) (int64, bool, error) {
	zone, err := dbq.New(tx).UserZone(ctx)
	if err != nil {
		return 0, false, err
	}
	var fresh bool
	w.event, fresh, err = events.Record(ctx, tx, events.New{
		RequestID: request, Kind: kind, Conversation: p.ID, Author: w.by, Payload: payload, At: w.at, TZ: zone,
	})
	if err != nil || !fresh {
		return 0, false, err
	}
	return w.event, true, p.tell(ctx, tx, w)
}
