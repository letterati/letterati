package timeline

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
)

// Which wakes a list has.
const (
	WakesAll = ""
	// WakesSaid are those in which the agent said something.
	WakesSaid = "said"
	// WakesTroubled are those in which a call failed or an answer was cut off.
	WakesTroubled = "troubled"
)

// WakeQuery asks for a page of an agent's wakes. Of Before, After, At and Entry only one
// counts; without any, the page has the latest.
type WakeQuery struct {
	Agent uuid.UUID
	// Conversation is Nil for all of them.
	Conversation uuid.UUID
	Only         string
	// Before and After are where another page said to go on from.
	Before int64
	After  *int64
	// At has the page begin with the last wake that had begun by then. Entry has the latest
	// if the wake that this entry belongs to is among them, and otherwise begins with that.
	At    time.Time
	Entry int64
	Most  int
	Now   time.Time
}

// WakePage has some wakes, the latest first.
type WakePage struct {
	Wakes []ToldWake
	// Before and After are where to go on from on either side, and 0 where nothing more is.
	Before, After int64
	// Of is the wake that the entry belongs to which was asked for, by its first entry.
	Of int64
}

// ToldWake is a wake with the last message that was said in it, if there was any.
type ToldWake struct {
	Wake
	Said *events.Event
}

const (
	// stride is how many entries are looked at together for wakes that begin among them.
	stride = 1_000
	// strides bounds how far one answer goes to look for wakes of which there are few.
	strides = 20
)

// Wakes returns a page of them.
func Wakes(ctx context.Context, pool *pgxpool.Pool, o WakeQuery) (WakePage, error) {
	var p WakePage
	err := look(ctx, pool, func(q *dbq.Queries) error {
		if o.After != nil {
			found, next, err := o.up(ctx, q, *o.After, o.Most)
			if err != nil {
				return err
			}
			slices.Reverse(found)
			p.After = next
			// What it goes on from was there.
			p.Before = *o.After + 1
			p.Wakes, err = tell(ctx, q, found)
			return err
		}
		before := int64(math.MaxInt64)
		switch {
		case o.Before > 0:
			before = o.Before
		case o.Entry > 0:
			w, _, err := wakeOf(ctx, q, o.Agent, o.Entry, o.Now)
			if err != nil {
				return err
			}
			p.Of = w.Seq
			found, next, err := o.down(ctx, q, before, o.Most)
			if err != nil {
				return err
			}
			if slices.ContainsFunc(found, func(k *Wake) bool { return k.Seq == w.Seq }) {
				p.Before = next
				p.Wakes, err = tell(ctx, q, found)
				return err
			}
			before = w.Seq + 1
		case !o.At.IsZero():
			last, err := q.TimelineAt(ctx, dbq.TimelineAtParams{AgentID: o.Agent, At: o.At})
			if err != nil {
				return err
			}
			before = last + 1
		}
		found, next, err := o.down(ctx, q, before, o.Most)
		if err != nil {
			return err
		}
		p.Before = next
		if before < math.MaxInt64 {
			later, on, err := o.up(ctx, q, before-1, 1)
			if err != nil {
				return err
			}
			if len(later) > 0 || on > 0 {
				p.After = before - 1
			}
		}
		p.Wakes, err = tell(ctx, q, found)
		return err
	})
	if err != nil {
		return WakePage{}, fmt.Errorf("the wakes of %s: %w", o.Agent, err)
	}
	return p, nil
}

func (o WakeQuery) in() *uuid.UUID {
	if o.Conversation == uuid.Nil {
		return nil
	}
	return &o.Conversation
}

func (o WakeQuery) down(ctx context.Context, q *dbq.Queries, before int64, most int) ([]*Wake, int64, error) {
	return o.scan(ctx, q, before, most, func(from int64) ([]dbq.TimelineDownRow, error) {
		return q.TimelineDown(ctx, dbq.TimelineDownParams{AgentID: o.Agent, Before: from, ConversationID: o.in(), Most: stride})
	})
}

func (o WakeQuery) up(ctx context.Context, q *dbq.Queries, after int64, most int) ([]*Wake, int64, error) {
	return o.scan(ctx, q, after, most, func(from int64) ([]dbq.TimelineDownRow, error) {
		rows, err := q.TimelineUp(ctx, dbq.TimelineUpParams{AgentID: o.Agent, After: from, ConversationID: o.in(), Most: stride})
		out := make([]dbq.TimelineDownRow, len(rows))
		for i, r := range rows {
			out[i] = dbq.TimelineDownRow(r)
		}
		return out, err
	})
}

// scan goes through the entries from one on, in the order that read has them, and returns the
// wakes that begin with one of them and where to go on from; 0 when that was all. Where a
// wake begins is written down nowhere, but every one begins with an entry of its own, so
// that none is left out and none comes twice.
func (o WakeQuery) scan(ctx context.Context, q *dbq.Queries, from int64, most int, read func(from int64) ([]dbq.TimelineDownRow, error)) ([]*Wake, int64, error) {
	var out []*Wake
	for range strides {
		rows, err := read(from)
		if err != nil {
			return nil, 0, err
		}
		of, err := belong(ctx, q, o.Agent, o.Now, rows)
		if err != nil {
			return nil, 0, err
		}
		for _, r := range rows {
			w := of[r.Seq].wake
			if w == nil || w.Seq != r.Seq || o.Only == WakesSaid && w.Messages == 0 || o.Only == WakesTroubled && w.Troubles == 0 {
				continue
			}
			if len(out) == most {
				return out, out[most-1].Seq, nil
			}
			out = append(out, w)
		}
		if len(rows) < stride {
			return out, 0, nil
		}
		from = rows[len(rows)-1].Seq
	}
	return out, from, nil
}

// tell adds what is told of wakes: what each was for, and the last that was said.
func tell(ctx context.Context, q *dbq.Queries, wakes []*Wake) ([]ToldWake, error) {
	var ids []int64
	for _, w := range wakes {
		ids = append(ids, w.reason, w.said)
	}
	found, err := q.EventsByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	happened := map[int64]*events.Event{}
	for _, r := range found {
		e := events.FromRow(r.Event, r.Author)
		e.ByUser = r.ByUser
		happened[e.ID] = &e
	}
	out := make([]ToldWake, len(wakes))
	for i, w := range wakes {
		w.Why = happened[w.reason]
		out[i] = ToldWake{Wake: *w, Said: happened[w.said]}
	}
	return out, nil
}

// wakeOf returns the wake that an entry belongs to, and the entries of that in their order.
func wakeOf(ctx context.Context, q *dbq.Queries, agent uuid.UUID, seq int64, now time.Time) (*Wake, []int64, error) {
	found, err := q.TimelineEntries(ctx, dbq.TimelineEntriesParams{AgentID: agent, Seqs: []int64{seq}})
	if err != nil {
		return nil, nil, err
	}
	if len(found) == 0 {
		return nil, nil, ErrNone
	}
	of, err := places(ctx, q, agent, now, found[0].MemberID, seq, seq)
	if err != nil {
		return nil, nil, err
	}
	w := of[seq].wake
	if w == nil {
		return nil, nil, ErrNone
	}
	w.Conversation = found[0].ConversationID
	var own []int64
	for one, p := range of {
		if p.wake == w {
			own = append(own, one)
		}
	}
	slices.Sort(own)
	return w, own, nil
}

// ReadWake returns the wake that an entry belongs to, with those of its entries that come
// after another, the oldest first, and the one to go on after; 0 when these were the last.
func ReadWake(ctx context.Context, pool *pgxpool.Pool, agent uuid.UUID, seq, after int64, most int, now time.Time) (w ToldWake, traces []Trace, next int64, err error) {
	err = look(ctx, pool, func(q *dbq.Queries) error {
		one, own, err := wakeOf(ctx, q, agent, seq, now)
		if err != nil {
			return err
		}
		told, err := tell(ctx, q, []*Wake{one})
		if err != nil {
			return err
		}
		w = told[0]
		i, there := slices.BinarySearch(own, after)
		if there {
			i++
		}
		if own = own[i:]; len(own) > most {
			own = own[:most]
			next = own[most-1]
		}
		found, err := q.TimelineEntries(ctx, dbq.TimelineEntriesParams{AgentID: agent, Seqs: own})
		if err != nil {
			return err
		}
		rows := rowsOf(found)
		if rows, err = shown(rows); err != nil {
			return err
		}
		traces, _, err = trace(ctx, q, agent, now, rows)
		return err
	})
	return w, traces, next, err
}

// shown leaves out what TimelineAfter does.
func shown(rows []row) ([]row, error) {
	var out []row
	for _, r := range rows {
		var b struct {
			Name  string `json:"name"`
			Error bool   `json:"error"`
			Open  bool   `json:"open"`
		}
		if err := json.Unmarshal(r.Timeline.Body, &b); err != nil {
			return nil, fmt.Errorf("entry %d: %w", r.Timeline.Seq, err)
		}
		if r.Timeline.Kind == KindResult && b.Name == "say" && !b.Error || r.Timeline.Kind == KindCalled && b.Open {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}
