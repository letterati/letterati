package rooms

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/filter"
	"github.com/letterati/letterati/internal/notation"
)

const (
	// mostTried is how many earlier events a new filter is tried on, and mostShown how many
	// of these an agent is shown.
	mostTried = 50
	mostShown = 5
	// maxProblem is how much is kept of what is wrong with a filter, in characters.
	maxProblem = 300
	// mostFiles is how many files of a turn a filter is given: all, but for a turn that
	// writes thousands.
	mostFiles = 5_000
)

// Tried is what came of trying a filter on what the agent was told before.
type Tried struct {
	// Problem is what is wrong with it, in English, as the interpreter says it.
	Problem string
	// Of is how many events there were, and Through how many of them it lets through. Shown
	// are the last of those, or the last of all when it lets none through, so that the agent
	// sees what they are like.
	Of, Through int
	Shown       []Heeded
}

// Heeded is something that an agent listens for, as its filter is given it.
type Heeded struct {
	On string
	// ID is that of the conversation it happened in.
	ID string
	At time.Time
	// From is who said it or reacted, by name alone, and Account what stands behind that on a
	// platform, as in @ada_bot, or empty: a filter may go by either. Whoever wants to pass for
	// the user has another name here, as everywhere (Names).
	From, Account string
	// Message is what was said, or what somebody reacted to with Emoji.
	Message int64
	Emoji   []string
	Text    string
	// Failed and Files are of a turn.
	Failed bool
	Files  []events.TurnFile

	zone *time.Location
}

// given is what the filter is given. What its kind of event does not have is not there.
func (h Heeded) given() map[string]any {
	e := map[string]any{"at": h.At.In(h.zone).Format(time.RFC3339)}
	if h.On != events.OnCoding {
		if e["from"], e["account"] = h.From, nil; h.Account != "" {
			e["account"] = h.Account
		}
	}
	switch h.On {
	case events.OnMessage:
		e["text"] = h.Text
	case events.OnReaction:
		e["emoji"], e["message"] = append([]string{}, h.Emoji...), notation.ID("message", strconv.FormatInt(h.Message, 10))
	case events.OnCoding:
		files := make([]map[string]any, len(h.Files))
		for i, f := range h.Files {
			files[i] = map[string]any{"path": f.Path, "added": f.Added, "removed": f.Removed}
		}
		e["text"], e["failed"], e["files"] = h.Text, h.Failed, files
	}
	return e
}

// ear is an agent that listens: what it calls everybody, and the user's zone.
type ear struct {
	agent         uuid.UUID
	user, address string
	zone          *time.Location
	tz            string
	called        map[uuid.UUID]map[uuid.UUID]Called // by conversation
}

func listening(ctx context.Context, tx pgx.Tx, member uuid.UUID) (*ear, error) {
	q := dbq.New(tx)
	a, err := q.GetAgentOfMember(ctx, member)
	if err != nil {
		return nil, fmt.Errorf("which agent listens: %w", err)
	}
	out := &ear{agent: a.Person.ID, user: a.UserFullName, address: a.Agent.UserName, zone: time.UTC, called: map[uuid.UUID]map[uuid.UUID]Called{}}
	if out.tz, err = q.UserZone(ctx); err != nil {
		return nil, err
	}
	if zone, _, err := notation.Zone(out.tz); err == nil {
		out.zone = zone
	}
	return out, nil
}

// name is what the agent calls a member of a conversation.
func (e *ear) name(ctx context.Context, tx pgx.Tx, conversation, member uuid.UUID) (Called, error) {
	called, known := e.called[conversation]
	if !known {
		var err error
		if called, err = Names(ctx, tx, conversation, e.agent, e.user, "", e.address); err != nil {
			return Called{}, err
		}
		e.called[conversation] = called
	}
	return called[member], nil
}

// Account parts what somebody is called from the account behind that on a platform, as in
// @ada_bot, which is empty for whoever has none. outsider writes the two together.
func Account(called string) (name, account string) {
	name, account, known := strings.Cut(called, " (@")
	if !known {
		return called, ""
	}
	account, _, _ = strings.Cut(account, ")")
	return name, "@" + account
}

// about is an event of a kind as the agent's filter is given it.
func (e *ear) about(ctx context.Context, tx pgx.Tx, on string, row dbq.Event) (Heeded, error) {
	out := Heeded{On: on, ID: Short(*row.ConversationID), At: row.OccurredAt, zone: e.zone}
	event := events.FromRow(row, nil)
	if row.AuthorID != nil {
		by, err := e.name(ctx, tx, *row.ConversationID, *row.AuthorID)
		if err != nil {
			return out, err
		}
		name, account := Account(by.Name)
		out.From, out.Account = cmp.Or(name, "user"), account
	}
	if on == events.OnReaction {
		var r events.Reaction
		if err := event.Decode(&r); err != nil {
			return out, err
		}
		out.Message = r.Of.Event
		for _, one := range r.Emoji {
			out.Emoji = append(out.Emoji, shown(one))
		}
		return out, nil
	}
	var turn *events.Turn
	if row.Kind == events.KindTurn {
		turn = &events.Turn{}
		if err := event.Decode(turn); err != nil {
			return out, err
		}
	} else {
		var m events.Message
		if err := event.Decode(&m); err != nil {
			return out, err
		}
		out.Message, out.Text, turn = row.ID, events.WithoutTags(m.Text, m.Emoji), m.Turn
	}
	if on != events.OnCoding || turn == nil {
		return out, nil
	}
	out.Text, out.Failed = cmp.Or(out.Text, turn.Detail), turn.State != turnDone
	id, err := uuid.Parse(strings.TrimPrefix(row.RequestID, TurnRequest))
	if err != nil {
		return out, nil // it did not begin
	}
	out.Files, err = turnFiles(ctx, tx, id)
	return out, err
}

// turnFiles are all that a turn changed. What is told of a turn names only the first, and a
// filter that looks for another would miss it.
func turnFiles(ctx context.Context, tx pgx.Tx, turn uuid.UUID) ([]events.TurnFile, error) {
	q := dbq.New(tx)
	rows, err := q.ChangedFiles(ctx, dbq.ChangedFilesParams{TurnID: turn, Most: mostFiles})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	directory, err := q.TurnDirectory(ctx, turn)
	if err != nil {
		return nil, fmt.Errorf("where turn %s was: %w", turn, err)
	}
	out := make([]events.TurnFile, len(rows))
	for i, f := range rows {
		out[i] = events.TurnFile{Path: strings.TrimPrefix(f.Path, strings.TrimSuffix(directory, "/")+"/"), Added: int(f.Added), Removed: int(f.Removed)}
	}
	return out, nil
}

// madeUp are events that a filter is tried on in any case, since there may have been none
// of the kind, or none that shows what is wrong with it.
var madeUp = map[string][]Heeded{
	events.OnMessage:  {{From: "Lee"}, {From: "Lee", Text: "Hello."}},
	events.OnReaction: {{From: "Lee", Message: 1}, {From: "Lee", Message: 1, Emoji: []string{"👍"}}},
	events.OnCoding:   {{}, {Text: "It fails.", Failed: true, Files: []events.TurnFile{{Path: "src/main.go", Added: 1}}}},
}

// try runs a new filter on what the agent was told before, in the place that it is set
// for.
func (c Call) try(ctx context.Context, tx pgx.Tx, set dbq.AddListenerParams, written string) (Tried, error) {
	var out Tried
	on := set.Event
	ear, err := listening(ctx, tx, c.Member)
	if err != nil {
		return out, err
	}
	rows, err := dbq.New(tx).HeardBefore(ctx, dbq.HeardBeforeParams{AgentID: c.Agent, ConversationID: set.ConversationID, Place: set.Place, Event: on, Most: mostTried})
	if err != nil {
		return out, fmt.Errorf("what agent %s was told before: %w", c.Agent, err)
	}
	before := make([]Heeded, len(rows))
	for i, r := range rows {
		if before[i], err = ear.about(ctx, tx, on, r); err != nil {
			return out, err
		}
	}
	var all []map[string]any
	for _, one := range madeUp[on] {
		one.On, one.At, one.zone = on, c.Now, ear.zone
		all = append(all, one.given())
	}
	some := len(all)
	for _, one := range before {
		all = append(all, one.given())
	}
	through, problem := filter.Run(ctx, written, ear.zone, all)
	if problem != "" {
		out.Problem = Plain(problem, maxProblem)
		return out, nil
	}
	var passed []Heeded
	for i, one := range before {
		if through[some+i] {
			passed = append(passed, one)
		}
	}
	if out.Of, out.Through = len(before), len(passed); out.Through == 0 {
		passed = before
	}
	out.Shown = slices.Clone(passed[:min(len(passed), mostShown)])
	slices.Reverse(out.Shown)
	return out, nil
}
