// Package timeline keeps what an agent went through and what a model was
// shown of it.
//
// The timeline is one append-only list per agent. What happened with others
// is an event (internal/events) and the timeline points at it; the agent's
// own part, its thoughts and tool calls, is kept here. A context is the list
// of entries a stretch of thinking was shown. It only grows, which is what
// the providers' caches need, and with it every request can be told again.
package timeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/skills"
)

// Kinds of entries. Heard and said point at an event, and only the first has a body.
const (
	KindHeard  = "heard"  // an event reached the agent; Heard
	KindSaid   = "said"   // the agent caused one; the call it did so with shows it
	KindStep   = "step"   // Step
	KindResult = "result" // Result
	KindNote   = "note"   // Note
	// KindSummary is a Summary.
	KindSummary = "summary"
	KindCalled  = "called" // Called; no context shows it
)

// Heard is what the agent was told of an event besides what is in that.
type Heard struct {
	// Own are the names by which its library had the stickers and custom emoji in it when it
	// was told, by events.File.Key: what they are called later must not change a context.
	Own map[string]string `json:"own,omitempty"`
	// Texts is what it was shown of the texts that the user sent with it, by the numbers of
	// these files.
	Texts map[int64]FileText `json:"texts,omitempty"`
}

// FileText is what stands before an agent of a file without its having opened that.
type FileText struct {
	Text string `json:"text"`
	// Lines is how many the file has; 0 when it was too long to count them.
	Lines int `json:"lines,omitempty"`
	// Shown is how many characters of it these are, where that is not all.
	Shown int `json:"shown,omitempty"`
}

// Step is what one model call wrote. Its text is thought: nobody is told.
type Step struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// Effort is empty where none was set, and the model's own default held.
	Effort    string          `json:"effort,omitempty"`
	For       *Absent         `json:"for,omitempty"`
	Text      string          `json:"text,omitempty"`
	Reasoning []llm.Reasoning `json:"reasoning,omitempty"`
	Calls     []llm.ToolCall  `json:"calls,omitempty"`
	// Cut means that it hit the length limit. Its calls are void and not
	// kept.
	Cut bool `json:"cut,omitempty"`
	// Silent means that all it did was to call say with nothing to say, which ends a wake
	// as no call at all does.
	Silent bool `json:"silent,omitempty"`
	// Now is the note its request ended with. With the entries before it,
	// that is the whole request.
	Now string `json:"now,omitempty"`
	// Zone is the one that Now is in, and so what times were told in then.
	Zone string `json:"zone,omitempty"`
	// Sent is how the rest of it was put into words; nil in the older ones.
	Sent   *Sent     `json:"sent,omitempty"`
	Usage  llm.Usage `json:"usage"`
	TookMS int64     `json:"took_ms"`
}

// Absent is the model that another one answered for, and why it did not itself.
type Absent struct {
	// Provider and Model are empty when no model was chosen.
	Provider string        `json:"provider,omitempty"`
	Model    string        `json:"model,omitempty"`
	Kind     llm.ErrorKind `json:"kind"`
}

// Result answers a call of the step before it.
type Result struct {
	CallID string `json:"call_id"`
	Name   string `json:"name"`
	Text   string `json:"text"`
	Error  bool   `json:"error,omitempty"`
	// Pictures are those it shows.
	Pictures []events.File `json:"pictures,omitempty"`
}

// Held says that it was to say something and was kept back once, since somebody had spoken
// meanwhile. The agent is told of that as of an error, so that it does not take its words for
// said, but nothing went wrong. The answer tells it by its first words, which the query
// TimelineMarks looks for as well.
func (r Result) Held() bool {
	return r.Error && strings.HasPrefix(r.Text, `{"error":"said_meanwhile"`)
}

// Called is a call that a program of the agent's made, which the call at Place among those of
// Step runs. They are counted from 1. With Open it has only begun: it does something that
// cannot be written down together with its result, and without another of the same number
// nobody knows whether it was done.
type Called struct {
	Step   int64           `json:"step"`
	Place  int             `json:"place"`
	Number int             `json:"number"`
	Name   string          `json:"name"`
	Args   json.RawMessage `json:"args"`
	Open   bool            `json:"open,omitempty"`
	// Text is what it was answered with, as far as it is kept, and Error and Pictures are as in
	// Result.
	Text     string        `json:"text,omitempty"`
	Error    bool          `json:"error,omitempty"`
	Pictures []events.File `json:"pictures,omitempty"`
}

// CallOf is the call that stands at a place of a step.
func CallOf(ctx context.Context, q dbq.DBTX, agent uuid.UUID, step int64, place int) (llm.ToolCall, error) {
	raw, err := dbq.New(q).GetStep(ctx, dbq.GetStepParams{AgentID: agent, Seq: step})
	var s Step
	if err == nil {
		err = json.Unmarshal(raw, &s)
	}
	if err == nil && place >= len(s.Calls) {
		err = errors.New("it has fewer")
	}
	if err != nil {
		return llm.ToolCall{}, fmt.Errorf("call %d of step %d: %w", place, step, err)
	}
	return s.Calls[place], nil
}

// CallsWithin are all of these of one program, as they were written down.
func CallsWithin(ctx context.Context, q dbq.DBTX, agent uuid.UUID, step int64, place int) ([]Called, error) {
	rows, err := dbq.New(q).CallsWithin(ctx, dbq.CallsWithinParams{AgentID: agent, Step: step, Place: int32(place)}) //nolint:gosec // one of a few
	if err != nil {
		return nil, fmt.Errorf("the calls of a program of step %d: %w", step, err)
	}
	out := make([]Called, len(rows))
	for i, raw := range rows {
		if err := json.Unmarshal(raw, &out[i]); err != nil {
			return nil, fmt.Errorf("a call of a program of step %d: %w", step, err)
		}
	}
	return out, nil
}

// Note is something the core tells the agent.
type Note struct {
	Text string `json:"text"`
	// About is what it is about, in a word that stands before it as the name of an event;
	// empty in the older ones.
	About string `json:"about,omitempty"`
	// Once means that it was of use only where it stood: the context after
	// this one leaves it out.
	Once bool `json:"once,omitempty"`
	// Zone is the one that it says times are told in from here on; empty in all others.
	Zone string `json:"zone,omitempty"`
}

// AboutSumUp is what a note is about that asks the agent for a Summary. It is in no timeline,
// and is made anew where a request is told again.
const AboutSumUp = "sum_up"

// Summary is what the agent wrote down of a stretch of thinking before the
// older part of it went out of its sight. It is written once and never summed
// up again, which would wear it down.
type Summary struct {
	Text string `json:"text"`
	// Nap means that it was the last step of a nap, which has what it cost.
	Nap bool `json:"nap,omitempty"`
	// TZ is the zone the user was in.
	TZ       string  `json:"tz,omitempty"`
	Provider string  `json:"provider"`
	Model    string  `json:"model"`
	Effort   string  `json:"effort,omitempty"`
	For      *Absent `json:"for,omitempty"`
	// Ask is what its request had behind the entries: that the agent sum up. That, Now
	// and Sent, which are as in Step, are missing in the older ones and in those of a nap.
	Ask    string    `json:"ask,omitempty"`
	Now    string    `json:"now,omitempty"`
	Sent   *Sent     `json:"sent,omitempty"`
	Usage  llm.Usage `json:"usage"`
	TookMS int64     `json:"took_ms"`
}

// Entry is one entry of a timeline.
type Entry struct {
	Seq     int64
	Kind    string
	KnownAt time.Time
	// Context is the one it came about in.
	Context uuid.UUID
	// Event is what a heard or said entry points at.
	Event *events.Event
	Body  json.RawMessage
}

// Decode reads the body into the type of the entry's kind.
func (e Entry) Decode(v any) error {
	if err := json.Unmarshal(e.Body, v); err != nil {
		return fmt.Errorf("entry %d, %s: %w", e.Seq, e.Kind, err)
	}
	return nil
}

// Context is the fixed part of a context.
type Context struct {
	ID     uuid.UUID
	System string
	// Room tells of the room it is in, as that was when the context began. In a
	// main conversation it tells where else the user can speak there, and is
	// empty when that is nowhere.
	Room string
	// Skills lists the ways of doing things that the agent wrote down, in words, as
	// they were then. Known is what it was told of them, also since.
	Skills string
	Known  skills.Known
	// Public is the agent's public memory as it was when the context began.
	Public string
	// Memory is its private one as it was then, or in a private chat
	// what it kept about the external person.
	Memory string
	Tools  []llm.Tool
}

// Seen is what an agent saw in a context of what can change without it, by the name that a
// call gives it, such as note:Tokyo trip or drive:/plan.md.
type Seen map[string]Sight

// Sight is such a thing as the agent saw it.
type Sight struct {
	// Version is which one it was then.
	Version string `json:"version"`
	// Step is the one that saw it: while that is in the context, so is what it saw. It is 0
	// for what stands at the head of the context.
	Step int64 `json:"step,omitempty"`
}

// Writer writes one agent's timeline within one transaction. It locks the
// agent until the end of it, so the transaction must not wait for a model.
type Writer struct {
	tx            pgx.Tx
	agent, member uuid.UUID
	now           time.Time
}

// Write locks the timeline of the agent that is member.
func Write(ctx context.Context, tx pgx.Tx, agent, member uuid.UUID, now time.Time) (*Writer, error) {
	if err := dbq.New(tx).LockAgent(ctx, agent); err != nil {
		return nil, fmt.Errorf("lock the timeline of %s: %w", agent, err)
	}
	return &Writer{tx: tx, agent: agent, member: member, now: now}, nil
}

// Append adds an entry the context does not show.
func (w *Writer) Append(ctx context.Context, c uuid.UUID, kind string, event int64, body any) (int64, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, fmt.Errorf("encode a %s: %w", kind, err)
	}
	if body == nil {
		raw = []byte("{}")
	}
	p := dbq.AppendTimelineParams{
		// A model may write what Postgres cannot keep. It must not stop the
		// agent at the same place for ever.
		AgentID: w.agent, Kind: kind, KnownAt: w.now, ContextID: c, Body: db.CleanJSON(raw, ""),
	}
	if event != 0 {
		p.EventID = &event
	}
	seq, err := dbq.New(w.tx).AppendTimeline(ctx, p)
	if err != nil {
		return 0, fmt.Errorf("append a %s: %w", kind, err)
	}
	return seq, nil
}

// Record adds an entry and shows it in the context.
func (w *Writer) Record(ctx context.Context, c uuid.UUID, kind string, event int64, body any) (int64, error) {
	seq, err := w.Append(ctx, c, kind, event, body)
	if err != nil {
		return 0, err
	}
	return seq, w.show(ctx, c, []int64{seq})
}

func (w *Writer) show(ctx context.Context, c uuid.UUID, seqs []int64) error {
	if err := dbq.New(w.tx).ShowInContext(ctx, dbq.ShowInContextParams{ContextID: c, AgentID: w.agent, Seqs: seqs}); err != nil {
		return fmt.Errorf("show in context %s: %w", c, err)
	}
	return nil
}

// Begin ends the context in use, if there is one, and opens another that
// shows the entries in seqs. list are the agent's Skills in words, and standing how they
// stand. public is its public memory, and remembered what else it knows by heart there: its
// private memory as it is now, or where people from outside speak what it keeps about that
// person or group, and never the private one.
func (w *Writer) Begin(ctx context.Context, system, room, list, public, remembered string, standing skills.Standing, tools []llm.Tool, seqs []int64) (Context, error) {
	q := dbq.New(w.tx)
	last, found, err := Open(ctx, w.tx, w.member)
	if err != nil {
		return Context{}, err
	}
	next := dbq.CreateContextParams{ID: uuid.New(), MemberID: w.member, System: system, Room: room, Skills: list, PublicMemory: public, Memory: remembered, Now: w.now}
	known, seen := standing.Fresh(), Seen{}
	if found {
		// The list is before the agent anew. Of the rest it hears once, wherever the
		// context ends.
		known.Refused, known.Machine = last.Known.Refused, last.Known.Machine
		next.Follows = &last.ID
		if seen, err = w.Seen(ctx, last.ID); err != nil {
			return Context{}, err
		}
		maps.DeleteFunc(seen, func(_ string, s Sight) bool { return !slices.Contains(seqs, s.Step) })
		if err := q.CloseContext(ctx, dbq.CloseContextParams{MemberID: w.member, Now: w.now}); err != nil {
			return Context{}, fmt.Errorf("close context %s: %w", last.ID, err)
		}
	}
	if next.Tools, err = json.Marshal(tools); err != nil {
		return Context{}, err
	}
	if next.SkillsKnown, err = json.Marshal(known); err != nil {
		return Context{}, err
	}
	if next.Seen, err = json.Marshal(seen); err != nil {
		return Context{}, err
	}
	if err := q.CreateContext(ctx, next); err != nil {
		return Context{}, fmt.Errorf("open a context: %w", err)
	}
	return Context{ID: next.ID, System: system, Room: room, Skills: list, Known: known, Public: public, Memory: remembered, Tools: tools}, w.show(ctx, next.ID, seqs)
}

// Know writes down what the agent was told of its Skills in a context.
func (w *Writer) Know(ctx context.Context, c uuid.UUID, known skills.Known) error {
	raw, err := json.Marshal(known)
	if err != nil {
		return err
	}
	if err := dbq.New(w.tx).SetSkillsKnown(ctx, dbq.SetSkillsKnownParams{ID: c, SkillsKnown: raw}); err != nil {
		return fmt.Errorf("write down what context %s knows of the skills: %w", c, err)
	}
	return nil
}

// Seen is what the agent saw in a context, as Saw wrote it down.
func (w *Writer) Seen(ctx context.Context, c uuid.UUID) (Seen, error) {
	raw, err := dbq.New(w.tx).SeenInContext(ctx, c)
	if err != nil {
		return nil, fmt.Errorf("read what was seen in context %s: %w", c, err)
	}
	seen := Seen{}
	if err := json.Unmarshal(raw, &seen); err != nil {
		return nil, fmt.Errorf("what was seen in context %s: %w", c, err)
	}
	return seen, nil
}

// Saw writes down all that the agent saw in a context.
func (w *Writer) Saw(ctx context.Context, c uuid.UUID, seen Seen) error {
	raw, err := json.Marshal(seen)
	if err != nil {
		return err
	}
	if err := dbq.New(w.tx).SetSeenInContext(ctx, dbq.SetSeenInContextParams{ID: c, Seen: raw}); err != nil {
		return fmt.Errorf("write down what was seen in context %s: %w", c, err)
	}
	return nil
}

// Open returns the context in use; false when there is none.
func Open(ctx context.Context, q dbq.DBTX, member uuid.UUID) (Context, bool, error) {
	r, err := dbq.New(q).OpenContext(ctx, member)
	if errors.Is(err, pgx.ErrNoRows) {
		return Context{}, false, nil
	}
	if err != nil {
		return Context{}, false, fmt.Errorf("read the context in use: %w", err)
	}
	c := Context{ID: r.ID, System: r.System, Room: r.Room, Skills: r.Skills, Public: r.PublicMemory, Memory: r.Memory}
	if err := json.Unmarshal(r.SkillsKnown, &c.Known); err != nil {
		return Context{}, false, fmt.Errorf("what context %s knows of the skills: %w", r.ID, err)
	}
	if err := json.Unmarshal(r.Tools, &c.Tools); err != nil {
		return Context{}, false, fmt.Errorf("the tools of context %s: %w", r.ID, err)
	}
	return c, true, nil
}

// Followed returns the system prompt and the tools of the context that a context came after;
// false when that is the first.
func Followed(ctx context.Context, q dbq.DBTX, c uuid.UUID) (system string, tools []llm.Tool, found bool, err error) {
	r, err := dbq.New(q).FollowedContext(ctx, c)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, fmt.Errorf("read the context before %s: %w", c, err)
	}
	if err := json.Unmarshal(r.Tools, &tools); err != nil {
		return "", nil, false, fmt.Errorf("the tools of the context before %s: %w", c, err)
	}
	return r.System, tools, true, nil
}

// Items returns what a context shows, in order.
func Items(ctx context.Context, q dbq.DBTX, c uuid.UUID) ([]Entry, error) {
	rows, err := dbq.New(q).ContextEntries(ctx, c)
	if err != nil {
		return nil, fmt.Errorf("the entries of context %s: %w", c, err)
	}
	var ids []int64
	for _, r := range rows {
		if r.Timeline.EventID != nil {
			ids = append(ids, *r.Timeline.EventID)
		}
	}
	found, err := dbq.New(q).EventsByID(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("the events of context %s: %w", c, err)
	}
	byID := make(map[int64]*events.Event, len(found))
	for _, r := range found {
		e := events.FromRow(r.Event, r.Author)
		e.ByUser, e.ByExternal = r.ByUser, r.ByExternal
		byID[e.ID] = &e
	}
	out := make([]Entry, len(rows))
	for i, r := range rows {
		out[i] = Entry{Seq: r.Timeline.Seq, Kind: r.Timeline.Kind, KnownAt: r.Timeline.KnownAt, Context: r.Timeline.ContextID, Body: r.Timeline.Body}
		if r.Timeline.EventID != nil {
			out[i].Event = byID[*r.Timeline.EventID]
		}
	}
	return out, nil
}
