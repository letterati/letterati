// Package contexts tells the user what an agent's contexts were made of: which there
// were, what a model was sent in each step, and how the provider's cache took that. It
// answers why something was not before an agent, and why it used as much as it did.
//
// No request is kept. What it was made of is, and internal/prompt, which made it, makes
// it again. It only reads, and no agent is told.
package contexts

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

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/timeline"
)

// ErrNone means that the agent has no such context, or no such call in it.
var ErrNone = errors.New("the agent has no such context or step")

// Why a context came to an end.
const (
	EndedLong         = "long"         // it had become too long, and was summed up
	EndedNap          = "nap"          // the agent took one, and summed it up
	EndedInstructions = "instructions" // the system prompt or the tools are others since
	EndedMoved        = "moved"        // its conversation became one with another
)

// Context is one of an agent's.
type Context struct {
	ID uuid.UUID
	// Number counts the agent's from 1, in all its conversations.
	Number       int
	Conversation uuid.UUID
	Began        time.Time
	// Closed is nil while it is in use, and Ended empty.
	Closed *time.Time
	Ended  string
	// Before is the one it follows on, and After the one that follows on it.
	Before, After *Context
	// Calls are what a model was asked for in it, the first one first.
	Calls []Call

	follows *uuid.UUID
}

// Call is one that was made to a model.
type Call struct {
	// Seq is its entry on the timeline, which is a step or a summary: Kind says which.
	Seq     int64
	Kind    string
	At      time.Time
	Context uuid.UUID
	// Shown is how many entries of the context the request had.
	Shown  int
	Target llm.Target
	For    *timeline.Absent
	Usage  llm.Usage
	TookMS int64
	// Ask, Now and Sent are as in timeline.Summary.
	Ask, Now string
	Sent     *timeline.Sent
}

// look runs fn on everything as it is at one moment: an agent may be at work.
func look(ctx context.Context, pool *pgxpool.Pool, fn func(tx pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}

// all reads the contexts of an agent, the first one first, without their calls.
func all(ctx context.Context, q *dbq.Queries, agent uuid.UUID) ([]*Context, error) {
	rows, err := q.ContextsOfAgent(ctx, agent)
	if err != nil {
		return nil, err
	}
	out := make([]*Context, len(rows))
	byID := make(map[uuid.UUID]*Context, len(rows))
	for i, r := range rows {
		out[i] = &Context{ID: r.ID, Number: i + 1, Conversation: r.ConversationID, Began: r.CreatedAt, Closed: r.ClosedAt, follows: r.Follows}
		byID[r.ID] = out[i]
	}
	for _, c := range out {
		if c.follows != nil && byID[*c.follows] != nil {
			c.Before = byID[*c.follows]
			c.Before.After = c
		}
	}
	return out, nil
}

// fill reads the calls of some contexts, and why these and the ones before them ended.
func fill(ctx context.Context, q *dbq.Queries, some []*Context) error {
	var ids, ended []uuid.UUID
	for _, c := range some {
		ids, ended = append(ids, c.ID), append(ended, c.ID)
		if c.Before != nil {
			ended = append(ended, c.Before.ID)
		}
	}
	rows, err := q.ContextCalls(ctx, ids)
	if err != nil {
		return err
	}
	calls := map[uuid.UUID][]Call{}
	for _, r := range rows {
		c, err := callOf(r)
		if err != nil {
			return err
		}
		calls[r.ContextID] = append(calls[r.ContextID], c)
	}
	summed, err := q.ContextSummaries(ctx, ended)
	if err != nil {
		return err
	}
	naps := map[uuid.UUID]bool{}
	for _, s := range summed {
		naps[s.ContextID] = s.Nap
	}
	// Nobody wrote it down, but each way leaves a mark of its own.
	why := func(c *Context) {
		nap, summed := naps[c.ID]
		switch {
		case c.Closed == nil:
		case nap:
			c.Ended = EndedNap
		case summed:
			c.Ended = EndedLong
		case c.After != nil:
			c.Ended = EndedInstructions
		default:
			c.Ended = EndedMoved
		}
	}
	for _, c := range some {
		if c.Calls = calls[c.ID]; c.Before != nil {
			why(c.Before)
		}
		why(c)
	}
	return nil
}

func callOf(r dbq.ContextCallsRow) (Call, error) {
	// A summary has all that a step has of the call.
	var s timeline.Summary
	if err := json.Unmarshal(r.Body, &s); err != nil {
		return Call{}, fmt.Errorf("entry %d, %s: %w", r.Seq, r.Kind, err)
	}
	return Call{
		Seq: r.Seq, Kind: r.Kind, At: r.KnownAt, Context: r.ContextID, Shown: int(r.Shown), Target: llm.Target{Provider: s.Provider, Model: s.Model, Effort: s.Effort},
		For: s.For, Usage: s.Usage, TookMS: s.TookMS, Ask: s.Ask, Now: s.Now, Sent: s.Sent,
	}, nil
}

// Query asks for a part of the list.
type Query struct {
	Agent uuid.UUID
	// Conversation is Nil for all of them.
	Conversation uuid.UUID
	// Before is a number: only those are wanted that are over and have a smaller one. It
	// is 0 for the beginning of the list, which has all that are in use.
	Before int
	Most   int
}

// List returns those that are in use, and then the others, the latest first, and reports
// whether there are more.
func List(ctx context.Context, pool *pgxpool.Pool, o Query) (some []*Context, older bool, err error) {
	err = look(ctx, pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		known, err := all(ctx, q, o.Agent)
		if err != nil {
			return err
		}
		var over []*Context
		for _, c := range slices.Backward(known) {
			switch {
			case o.Conversation != uuid.Nil && c.Conversation != o.Conversation:
			case c.Closed == nil && o.Before == 0:
				some = append(some, c)
			case c.Closed != nil && (o.Before == 0 || c.Number < o.Before):
				over = append(over, c)
			}
		}
		older = len(over) > o.Most
		some = append(some, over[:min(len(over), o.Most)]...)
		return fill(ctx, q, some)
	})
	return some, older, err
}

// One returns a context of an agent.
func One(ctx context.Context, pool *pgxpool.Pool, agent, id uuid.UUID) (c *Context, err error) {
	err = look(ctx, pool, func(tx pgx.Tx) error {
		c, err = one(ctx, dbq.New(tx), agent, id)
		return err
	})
	return c, err
}

func one(ctx context.Context, q *dbq.Queries, agent, id uuid.UUID) (*Context, error) {
	known, err := all(ctx, q, agent)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(known, func(c *Context) bool { return c.ID == id })
	if i < 0 {
		return nil, ErrNone
	}
	return known[i], fill(ctx, q, known[i:i+1])
}

// Place is where a call was made, and how it used the cache.
type Place struct {
	Context uuid.UUID
	// Number is that of the context.
	Number int
	Call   Call
	Use    Use
}

// Places tells it of some entries of an agent's timeline, for those that are calls.
func Places(ctx context.Context, q *dbq.Queries, agent uuid.UUID, seqs []int64) (map[int64]Place, error) {
	out := map[int64]Place{}
	if len(seqs) == 0 {
		return out, nil
	}
	known, err := all(ctx, q, agent)
	if err != nil {
		return nil, err
	}
	numbers := map[uuid.UUID]int{}
	for _, c := range known {
		numbers[c.ID] = c.Number
	}
	rows, err := q.CallsWithBefore(ctx, dbq.CallsWithBeforeParams{AgentID: agent, Seqs: seqs})
	if err != nil {
		return nil, err
	}
	last := map[uuid.UUID]*Call{}
	for _, r := range rows {
		c, err := callOf(dbq.ContextCallsRow(r))
		if err != nil {
			return nil, err
		}
		out[c.Seq] = Place{Context: c.Context, Number: numbers[c.Context], Call: c, Use: Judge(last[c.Context], c)}
		last[c.Context] = &c
	}
	for seq := range out {
		if !slices.Contains(seqs, seq) {
			delete(out, seq) // it is only there for the one behind it
		}
	}
	return out, nil
}

// Whether what is told of a request is what was sent.
const (
	// TellsSame: it was put together again, and is the same to the letter.
	TellsSame = "same"
	// TellsOther: it is not, since Letterati puts something in other words by now.
	TellsOther = "other"
	// TellsUnknown: how it was put was not written down at that time.
	TellsUnknown = "unknown"
)

// Request is one that a model was sent, as far as it can be told again.
type Request struct {
	Context *Context
	// At is which of the calls of the context it is.
	At     int
	Pieces []prompt.Piece
	Tells  string
}

// Rebuild puts the request of a call together again. roomsAt is what the address of a
// room begins with now.
func Rebuild(ctx context.Context, pool *pgxpool.Pool, a agents.Agent, roomsAt string, id uuid.UUID, seq int64) (r Request, err error) {
	err = look(ctx, pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		c, err := one(ctx, q, a.ID, id)
		if err != nil {
			return err
		}
		r = Request{Context: c, At: slices.IndexFunc(c.Calls, func(c Call) bool { return c.Seq == seq })}
		if r.At < 0 {
			return ErrNone
		}
		row, err := q.ContextOfAgent(ctx, dbq.ContextOfAgentParams{ID: id, AgentID: a.ID})
		if err != nil {
			return err
		}
		had := timeline.Context{ID: id, System: row.Context.System, Room: row.Context.Room, Skills: row.Context.Skills, Public: row.Context.PublicMemory, Memory: row.Context.Memory}
		if err := json.Unmarshal(row.Context.Tools, &had.Tools); err != nil {
			return fmt.Errorf("the tools of context %s: %w", id, err)
		}
		call := c.Calls[r.At]
		items, err := timeline.Items(ctx, tx, id)
		if err != nil {
			return err
		}
		items = items[:min(call.Shown, len(items))]
		if call.Ask != "" {
			ask, err := json.Marshal(timeline.Note{Text: call.Ask, About: timeline.AboutSumUp})
			if err != nil {
				return err
			}
			items = append(items, timeline.Entry{Kind: timeline.KindNote, Body: ask})
		}

		v := prompt.Voice{Language: a.Language, Name: a.Name, User: a.UserCalled(), Address: a.Address(), RoomsAt: roomsAt, InRoom: row.ConversationID != a.Conversation}
		switch row.Outside {
		case events.OutsidePrivate:
			v.Private = &rooms.PrivateChat{} // that there is one decides on the words
		case events.OutsideGroup:
			v.Group = &rooms.GroupHere{}
		}
		if call.Sent != nil {
			v = v.As(*call.Sent)
			digest, err := v.Digest(had, items)
			if err != nil {
				return err
			}
			r.Tells = TellsOther
			if digest == call.Sent.Digest {
				r.Tells = TellsSame
			}
		} else {
			r.Tells, v.Before = TellsUnknown, true // that was before anybody wrote down how
			if v.Names, err = rooms.Names(ctx, tx, row.ConversationID, a.ID, v.Say("user"), v.Say("you"), v.Address); err != nil {
				return err
			}
		}
		r.Pieces, err = v.Pieces(call.Target, had, items, call.Now)
		return err
	})
	return r, err
}

// Size is how much of a request a part of it is.
type Size struct {
	Part   string
	Tokens int64
}

// Sizes says how long the parts of a request are, in the order of its pieces. The provider
// counts no more than the whole, so they are estimates, brought to add up to what it
// counted; where it counted nothing, they stay as they are.
func (r Request) Sizes() []Size {
	var parts []Size
	for _, p := range r.Pieces {
		i := slices.IndexFunc(parts, func(s Size) bool { return s.Part == p.Part })
		if i < 0 {
			parts, i = append(parts, Size{Part: p.Part}), len(parts)
		}
		parts[i].Tokens += int64(p.Tokens)
	}
	parts = slices.DeleteFunc(parts, func(s Size) bool { return s.Tokens == 0 })
	slices.SortStableFunc(parts, func(a, b Size) int { return cmp.Compare(slices.Index(order, a.Part), slices.Index(order, b.Part)) })
	return scale(parts, r.Context.Calls[r.At].Usage.Input)
}

var order = []string{
	prompt.PartSystem, prompt.PartTools, prompt.PartRoom, prompt.PartSkills, prompt.PartMemory, prompt.PartHeard, prompt.PartStep, prompt.PartResult, prompt.PartSummary, prompt.PartNote, prompt.PartNow,
}

// scale brings sizes to add up to total, each by its share. What rounding leaves goes to
// those that lost the most by it.
func scale(parts []Size, total int64) []Size {
	var sum int64
	for _, p := range parts {
		sum += p.Tokens
	}
	if total <= 0 || sum == 0 {
		return parts
	}
	left := total
	lost := make([]int, len(parts))
	rest := make([]int64, len(parts))
	for i, p := range parts {
		lost[i], rest[i] = i, p.Tokens*total%sum
		parts[i].Tokens = p.Tokens * total / sum
		left -= parts[i].Tokens
	}
	slices.SortStableFunc(lost, func(a, b int) int { return cmp.Compare(rest[b], rest[a]) })
	for _, i := range lost[:left] {
		parts[i].Tokens++
	}
	return parts
}
