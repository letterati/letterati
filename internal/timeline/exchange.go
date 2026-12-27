package timeline

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
)

// Exchange is one exchange with an agent: from what began it to the last of what the agent
// did and said about it, in one or several wakes in a row. Like a wake it is written down
// nowhere, and any of its entries leads to the same one.
//
// A wake goes on with the exchange before it when it comes of that: something that the agent
// had set going ended, somebody it works with answered, or it had to break off. What it heard
// before its first step decides. What the user says while it is at work belongs to what it is
// at, and must not move the beginning of an exchange that somebody has kept by that.
type Exchange struct {
	Agent, Conversation uuid.UUID
	// First is its first entry, which never changes and tells one from another. Last is
	// the last so far.
	First, Last int64
	// At is when its first entry came.
	At time.Time
	// Said are the messages that were said in it, in the order the agent came to know them.
	Said []events.Event

	member uuid.UUID
	marks  int
}

// ExchangeAt returns the exchange that an entry of an agent belongs to.
func ExchangeAt(ctx context.Context, pool *pgxpool.Pool, agent uuid.UUID, seq int64) (Exchange, error) {
	var x Exchange
	err := look(ctx, pool, func(q *dbq.Queries) (err error) {
		x, err = exchange(ctx, q, agent, seq)
		return err
	})
	return x, err
}

// ReadExchange returns all entries of an exchange, the newest first, and its wakes.
func ReadExchange(ctx context.Context, pool *pgxpool.Pool, agent uuid.UUID, seq int64, now time.Time) (Page, error) {
	var p Page
	err := look(ctx, pool, func(q *dbq.Queries) error {
		x, err := exchange(ctx, q, agent, seq)
		if err != nil {
			return err
		}
		found, err := q.TimelineAfter(ctx, dbq.TimelineAfterParams{AgentID: agent, After: x.First - 1, ConversationID: &x.Conversation, Most: int32(x.marks)}) //nolint:gosec // as many as there are of one exchange
		if err != nil {
			return err
		}
		rows := slices.DeleteFunc(rowsOf(found), func(r row) bool { return r.MemberID != x.member || r.Timeline.Seq > x.Last })
		slices.Reverse(rows)
		p.Traces, p.Wakes, err = trace(ctx, q, Query{Agent: agent, Now: now}, rows)
		return err
	})
	return p, err
}

// stretch is a wake, as far as it matters to which exchange it belongs.
type stretch struct {
	wake  *Wake
	marks []dbq.TimelineMarksRow
}

func (s stretch) last() int64 { return s.marks[len(s.marks)-1].Seq }

func exchange(ctx context.Context, q *dbq.Queries, agent uuid.UUID, seq int64) (Exchange, error) {
	found, err := q.TimelineEntries(ctx, dbq.TimelineEntriesParams{AgentID: agent, Seqs: []int64{seq}})
	if err != nil {
		return Exchange{}, err
	}
	if len(found) == 0 {
		return Exchange{}, ErrNone
	}
	x := Exchange{Agent: agent, Conversation: found[0].ConversationID, member: found[0].MemberID}
	known := map[int64]events.Event{}

	// Back to the wake that began it.
	for x.First = seq; ; {
		all, err := stretches(ctx, q, agent, x.member, x.First, known)
		if err != nil {
			return Exchange{}, err
		}
		i := slices.IndexFunc(all, func(s stretch) bool { return s.wake.Seq <= x.First && x.First <= s.last() })
		if i < 0 {
			return Exchange{}, ErrNone // it belongs to no wake
		}
		for i > 0 && all[i].goesOn(known) {
			i--
		}
		from := all[i].wake.Seq
		// The first of those that were read may go on with others before it. When that is
		// where the reading began, there are none.
		done := from == x.First || !all[i].goesOn(known)
		if x.First, x.At = from, all[i].wake.At; done {
			break
		}
	}

	// And on, until one begins another.
	x.Last = x.First - 1
	for more := true; more; {
		all, err := stretches(ctx, q, agent, x.member, x.Last+1, known)
		if err != nil {
			return Exchange{}, err
		}
		more = false
		for _, s := range all {
			if s.last() <= x.Last {
				continue
			}
			if s.wake.Seq > x.First && s.wake.Seq > x.Last && !s.goesOn(known) {
				return x, nil
			}
			for _, k := range s.marks {
				if k.Seq <= x.Last {
					continue
				}
				x.marks++
				if k.EventID == nil {
					continue
				}
				switch e := known[*k.EventID]; e.Kind {
				case events.KindLetter, events.KindMessage, events.KindPass:
					x.Said = append(x.Said, e)
				}
			}
			x.Last, more = s.last(), true
		}
	}
	return x, nil
}

// stretches returns the wakes of a member around an entry, the first one first: the one that
// the entry belongs to, unless there is none, and if any came before that at least one. What
// they heard and said is put into known.
func stretches(ctx context.Context, q *dbq.Queries, agent, member uuid.UUID, seq int64, known map[int64]events.Event) ([]stretch, error) {
	span, err := q.TimelineSpan(ctx, dbq.TimelineSpanParams{AgentID: agent, MemberID: member, First: seq, Last: seq})
	if err != nil {
		return nil, err
	}
	marks, err := q.TimelineMarks(ctx, dbq.TimelineMarksParams{AgentID: agent, MemberID: member, Behind: span.Behind, Through: span.Through})
	if err != nil || len(marks) == 0 {
		return nil, err
	}
	halts, err := q.Halts(ctx, dbq.HaltsParams{MemberID: member, Since: marks[0].KnownAt})
	if err != nil {
		return nil, err
	}
	of, _ := group(marks, halts)
	var out []stretch
	var ids []int64
	for _, k := range marks {
		w := of[k.Seq].wake
		if w == nil {
			continue
		}
		if len(out) == 0 || out[len(out)-1].wake != w {
			out = append(out, stretch{wake: w})
		}
		s := &out[len(out)-1]
		s.marks = append(s.marks, k)
		if k.EventID != nil {
			if _, is := known[*k.EventID]; !is {
				ids = append(ids, *k.EventID)
			}
		}
	}
	found, err := q.EventsByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range found {
		e := events.FromRow(r.Event, r.Author)
		e.ByUser, e.ByExternal = r.ByUser, r.ByExternal
		known[e.ID] = e
	}
	return out, nil
}

// goesOn reports whether a wake belongs to the exchange of the one before it.
func (s stretch) goesOn(known map[int64]events.Event) bool {
	var why events.Event
	found := false
	for _, k := range s.marks {
		if k.Kind == KindStep {
			break
		}
		if k.Kind != KindHeard || k.EventID == nil {
			continue
		}
		e := known[*k.EventID]
		if e.ByUser && (e.Kind == events.KindLetter || e.Kind == events.KindMessage || e.Kind == events.KindNudge) {
			return false
		}
		if why.ID == 0 || k.Wakes && !found {
			why, found = e, k.Wakes
		}
	}
	switch why.Kind {
	case "", events.KindCommand, events.KindAwait, events.KindTurn:
		// Nothing was heard, or what the agent had set going or waited for has come.
		return true
	case events.KindMessage:
		// An agent or a coding agent answered. People from outside begin another, as the user
		// does.
		return !why.ByUser && !why.ByExternal
	}
	return false
}
