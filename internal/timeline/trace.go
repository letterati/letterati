package timeline

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
)

// What an agent went through is read back here for the user to look at, by wakes.
// Nobody writes down where one begins or ends: it is read from the entries that
// one member has. A wake is over with a step that called no tool. One that was cut
// off calls none either, but goes on when a note tells the agent so. A wake that
// has no such step is over when the agent hears something after the user stopped
// it: whatever it was doing, it wakes for something new then. A core that was killed
// or a model that failed ends none.

// The states of a wake.
const (
	WakeGoing = "going"
	// WakeWaiting goes on later: a model failed, or the user has paused the agent.
	WakeWaiting = "waiting"
	// WakeStopped was ended by the user, who may also have said goodbye.
	WakeStopped = "stopped"
	WakeOver    = "over"
)

// Wake is what an agent did in one conversation from something that woke it until
// it had nothing more to do.
type Wake struct {
	// Seq is its first entry's, and At when that came.
	Seq          int64
	At           time.Time
	Conversation uuid.UUID
	// Why is what it woke for.
	Why   *events.Event
	Steps int
	State string
	// End is when the last of its entries so far came, Messages how many of them were said,
	// and Troubles how many calls failed and answers were cut off.
	End      time.Time
	Messages int
	Troubles int
	// reason is Why's id, and found whether that is one it had to wake for.
	reason int64
	found  bool
	// said is the event of the last message.
	said int64
}

// Trace is one entry as the user is shown it.
type Trace struct {
	Entry
	Conversation uuid.UUID
	// Wake is the first entry of the wake it belongs to.
	Wake int64
	// Call is what a result answers, or what a program called, and Open the calls of a step
	// that nothing came back of yet.
	Call llm.ToolCall
	Open []llm.ToolCall
	// Within is the id of the call that ran the program which made this one.
	Within string
}

// Page is a part of a timeline, with the wakes it is from, the latest first.
type Page struct {
	Traces []Trace
	Wakes  []Wake
}

// ErrNone means that the agent has no such entry.
var ErrNone = errors.New("the agent has no such entry")

// look runs fn on the timeline as it is at one moment: an agent may be at work.
func look(ctx context.Context, pool *pgxpool.Pool, fn func(q *dbq.Queries) error) error {
	return pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error { return fn(dbq.New(tx)) })
}

// One returns a single entry.
func One(ctx context.Context, pool *pgxpool.Pool, agent uuid.UUID, seq int64) (Trace, error) {
	var out Trace
	err := look(ctx, pool, func(q *dbq.Queries) error {
		found, err := q.TimelineEntries(ctx, dbq.TimelineEntriesParams{AgentID: agent, Seqs: []int64{seq}})
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return ErrNone
		}
		all, _, err := trace(ctx, q, agent, time.Time{}, rowsOf(found))
		if err == nil {
			out = all[0]
		}
		return err
	})
	return out, err
}

type row = dbq.TimelineEntriesRow

// rowsOf makes one type of those that sqlc gives to queries with the same columns.
func rowsOf[R dbq.TimelineAfterRow | dbq.TimelineEntriesRow](rows []R) []row {
	out := make([]row, len(rows))
	for i, r := range rows {
		out[i] = row(r)
	}
	return out
}

// trace says of some entries what they belong to.
func trace(ctx context.Context, q *dbq.Queries, agent uuid.UUID, now time.Time, rows []row) ([]Trace, []Wake, error) {
	at := make([]dbq.TimelineDownRow, len(rows))
	for i, r := range rows {
		at[i] = dbq.TimelineDownRow{Seq: r.Timeline.Seq, MemberID: r.MemberID, ConversationID: r.ConversationID}
	}
	of, err := belong(ctx, q, agent, now, at)
	if err != nil {
		return nil, nil, err
	}

	var wakes []*Wake
	for _, r := range rows {
		if w := of[r.Timeline.Seq].wake; w != nil && !slices.Contains(wakes, w) {
			wakes = append(wakes, w)
		}
	}
	slices.SortFunc(wakes, func(a, b *Wake) int { return cmp.Compare(b.Seq, a.Seq) })

	// What these speak of: the events, and the steps that results answer and programs are from.
	var ids, steps []int64
	for _, w := range wakes {
		ids = append(ids, w.reason)
	}
	for _, r := range rows {
		if r.Timeline.EventID != nil {
			ids = append(ids, *r.Timeline.EventID)
		}
		switch r.Timeline.Kind {
		case KindResult:
			steps = append(steps, of[r.Timeline.Seq].step)
		case KindCalled:
			// The program may be from a wake before: it goes on in the background.
			var one Called
			if err := entryOf(r.Timeline).Decode(&one); err != nil {
				return nil, nil, err
			}
			steps = append(steps, one.Step)
		}
	}
	found, err := q.EventsByID(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	happened := map[int64]*events.Event{}
	for _, r := range found {
		e := events.FromRow(r.Event, r.Author)
		e.ByUser = r.ByUser
		happened[e.ID] = &e
	}
	called, err := q.TimelineEntries(ctx, dbq.TimelineEntriesParams{AgentID: agent, Seqs: steps})
	if err != nil {
		return nil, nil, err
	}
	calls := map[int64][]llm.ToolCall{}
	for _, r := range called {
		var s Step
		if err := entryOf(r.Timeline).Decode(&s); err != nil {
			return nil, nil, err
		}
		calls[r.Timeline.Seq] = s.Calls
	}

	out := make([]Trace, len(rows))
	for i, r := range rows {
		p := of[r.Timeline.Seq]
		t := Trace{Entry: entryOf(r.Timeline), Conversation: r.ConversationID}
		if p.wake != nil {
			t.Wake = p.wake.Seq
		}
		if r.Timeline.EventID != nil {
			t.Event = happened[*r.Timeline.EventID]
		}
		switch r.Timeline.Kind {
		case KindStep:
			var s Step
			if err := t.Decode(&s); err != nil {
				return nil, nil, err
			}
			t.Open = slices.DeleteFunc(s.Calls, func(c llm.ToolCall) bool { return slices.Contains(p.answered, c.ID) })
		case KindResult:
			var res Result
			if err := t.Decode(&res); err != nil {
				return nil, nil, err
			}
			t.Call = llm.ToolCall{ID: res.CallID, Name: res.Name}
			if i := slices.IndexFunc(calls[p.step], func(c llm.ToolCall) bool { return c.ID == res.CallID }); i >= 0 {
				t.Call = calls[p.step][i]
			}
		case KindCalled:
			var one Called
			if err := t.Decode(&one); err != nil {
				return nil, nil, err
			}
			t.Call = llm.ToolCall{Name: one.Name, Args: one.Args}
			if of := calls[one.Step]; one.Place < len(of) {
				t.Within = of[one.Place].ID
				t.Call.ID = fmt.Sprintf("%s:%d", t.Within, one.Number)
			}
		}
		out[i] = t
	}
	told := make([]Wake, len(wakes))
	for i, w := range wakes {
		w.Why = happened[w.reason]
		told[i] = *w
	}
	return out, told, nil
}

func entryOf(r dbq.Timeline) Entry {
	return Entry{Seq: r.Seq, Kind: r.Kind, KnownAt: r.KnownAt, Context: r.ContextID, Body: json.RawMessage(r.Body)}
}

// belong says to which wakes some entries belong, and all around them of the same members.
func belong(ctx context.Context, q *dbq.Queries, agent uuid.UUID, now time.Time, rows []dbq.TimelineDownRow) (map[int64]place, error) {
	type span struct {
		conversation uuid.UUID
		first, last  int64
	}
	spans := map[uuid.UUID]*span{}
	for _, r := range rows {
		s := spans[r.MemberID]
		if s == nil {
			s = &span{r.ConversationID, r.Seq, r.Seq}
			spans[r.MemberID] = s
		}
		s.first, s.last = min(s.first, r.Seq), max(s.last, r.Seq)
	}
	of := map[int64]place{}
	for member, s := range spans {
		in, err := places(ctx, q, agent, now, member, s.first, s.last)
		if err != nil {
			return nil, err
		}
		for seq, p := range in {
			p.wake.Conversation = s.conversation
			of[seq] = p
		}
	}
	return of, nil
}

// places says to which wakes the entries of a member belong, for all from first to
// last at least.
func places(ctx context.Context, q *dbq.Queries, agent uuid.UUID, now time.Time, member uuid.UUID, first, last int64) (map[int64]place, error) {
	span, err := q.TimelineSpan(ctx, dbq.TimelineSpanParams{AgentID: agent, MemberID: member, First: first, Last: last})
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
	of, open := group(marks, halts)
	if open == nil {
		return of, nil
	}
	// Nothing came after it.
	if halt := haltOf(open, halts, time.Time{}); halt != nil && !halt.Paused {
		open.State = WakeStopped
		return of, nil
	}
	waits, err := q.WakeOf(ctx, dbq.WakeOfParams{MemberID: member, Now: now})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		open.State = WakeOver // it was given up
	case err != nil:
		return nil, err
	case waits:
		open.State = WakeWaiting
	default:
		open.State = WakeGoing
	}
	return of, nil
}

// place is where an entry belongs.
type place struct {
	wake *Wake
	// step is the one before the entry in the same wake, or the entry itself, and
	// answered are the calls of it that have a result.
	step     int64
	answered []string
}

// group tells the wakes of a member apart, by marks that begin with the end of one
// or at the beginning of all. What belongs to that end has no place. It returns
// the last wake too when that is not over.
func group(marks []dbq.TimelineMarksRow, halts []dbq.HaltsRow) (map[int64]place, *Wake) {
	of := map[int64]place{}
	var now *Wake
	var step int64
	answered := map[int64][]string{}
	steps := map[int64]int64{}
	for i, k := range marks {
		if ran, known := of[k.RanIn]; known && (ran.wake != now || now.State != "") {
			// Its program goes on in the background, and belongs to the wake that ran it.
			if k.Failed {
				ran.wake.Troubles++
			}
			of[k.Seq], steps[k.Seq] = place{wake: ran.wake, step: k.RanIn}, k.RanIn
			continue
		}
		if now != nil && now.State == "" && k.Kind == KindHeard && haltOf(now, halts, k.KnownAt) != nil {
			now.State = WakeStopped
		}
		if now == nil || now.State != "" {
			switch k.Kind {
			case KindResult, KindSaid, KindSummary, KindCalled: // these only follow
			default:
				now, step = &Wake{Seq: k.Seq, At: k.KnownAt}, 0
			}
		}
		if now == nil {
			continue
		}
		now.End = k.KnownAt
		if k.Failed || k.Cut {
			now.Troubles++
		}
		switch k.Kind {
		case KindSaid:
			if now.Messages++; k.EventID != nil {
				now.said = *k.EventID
			}
		case KindHeard:
			if k.EventID != nil && (now.reason == 0 || k.Wakes && !now.found) {
				now.reason, now.found = *k.EventID, k.Wakes
			}
		case KindResult:
			answered[step] = append(answered[step], k.CallID)
		case KindStep:
			step = k.Seq
			now.Steps++
			again := k.Cut && i+1 < len(marks) && marks[i+1].Seq == k.Seq+1 && marks[i+1].Kind == KindNote
			if !k.GoesOn && !again {
				now.State = WakeOver
			}
		}
		of[k.Seq], steps[k.Seq] = place{wake: now, step: step}, step
	}
	for seq, p := range of {
		p.answered = answered[steps[seq]]
		of[seq] = p
	}
	if now != nil && now.State == "" {
		return of, now
	}
	return of, nil
}

// haltOf is the last time the user ended what goes on in a wake, until a time; nil
// when they did not. Zero is no end.
func haltOf(w *Wake, halts []dbq.HaltsRow, until time.Time) *dbq.HaltsRow {
	for i, h := range slices.Backward(halts) {
		if h.OccurredAt.After(w.At) && (until.IsZero() || !h.OccurredAt.After(until)) {
			return &halts[i]
		}
	}
	return nil
}
