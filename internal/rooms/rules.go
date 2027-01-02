package rooms

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/notation"
)

// The kinds of places a rule may be for. Where none is named it is for all of them.
const (
	InMain    = "main"
	InRooms   = "rooms"
	InPrivate = "private"
	InGroups  = "groups"
)

// The bounds of what an agent decides for itself: how long it has to be quiet before
// something wakes it, or since that did last, and before it takes a nap.
const (
	MaxQuiet = 24 * time.Hour
	MinNap   = 5 * time.Minute
	MaxNap   = 7 * 24 * time.Hour

	// usualNap is the one that every agent has from the start.
	usualNap = 2 * time.Hour
)

// OnNap is no event, but what an agent calls its naps by in a rule, and wakeDefault what
// it writes to have no rule of its own any more.
const (
	OnNap       = "nap"
	wakeDefault = "default"
)

func (p place) kind() string {
	switch {
	case p.main:
		return InMain
	case p.private:
		return InPrivate
	case p.group:
		return InGroups
	}
	return InRooms
}

// waking tells how something that happens in a conversation, or that a speaker says there,
// wakes the agents there: each by the rule of its own that says most about it, or as it does
// by default.
func (p place) waking(ctx context.Context, tx pgx.Tx, on, speaker string) (func(member uuid.UUID) events.Waking, error) {
	rows, err := dbq.New(tx).RulesFor(ctx, dbq.RulesForParams{ConversationID: p.ID, Event: on, Speaker: speaker, Place: p.kind()})
	if err != nil {
		return nil, fmt.Errorf("what wakes whom in %s: %w", p.ID, err)
	}
	own := map[uuid.UUID]events.Waking{}
	for _, r := range rows {
		own[r.MemberID] = ruled(r.Wake, events.For(r.Event, r.Speaker), r.QuietSeconds, r.GapSeconds, r.MaxGapSeconds)
	}
	usual := events.Usually(on, speaker)
	return func(member uuid.UUID) events.Waking {
		if w, ok := own[member]; ok {
			return w
		}
		return usual
	}, nil
}

// ruled is how a rule has what it is for wake an agent.
func ruled(how, what string, quiet, gap, maxGap int32) events.Waking {
	secs := func(n int32) time.Duration { return time.Duration(n) * time.Second }
	return events.Waking{How: how, Quiet: secs(quiet), Gap: secs(gap), MaxGap: secs(maxGap), For: what}
}

// Rule is what an agent decided on what wakes it. On is empty when it is for
// everything, Speaker when it does not matter who says it, and Place for everywhere, unless
// Conversation is one: Topic is what that is called, or whom the private chat is with. Group
// says that it is a group.
type Rule struct {
	On, Speaker, Place string
	events.Waking
	Conversation uuid.UUID
	Topic        string
	Private      bool
	Group        bool
}

// ID is what the agent calls the conversation by.
func (r Rule) ID() string {
	if r.Conversation == uuid.Nil {
		return ""
	}
	return Short(r.Conversation)
}

// Rules are all that say what wakes an agent: its own, of which the first counts that
// matches, and after how many minutes it takes a nap; 0 for never.
type Rules struct {
	Own []Rule
	Nap int
}

// Rests is how long it has to be quiet before that.
func (r Rules) Rests() time.Duration { return time.Duration(r.Nap) * time.Minute }

// RulesOf reads them.
func RulesOf(ctx context.Context, q dbq.DBTX, agent uuid.UUID) (Rules, error) {
	a, err := dbq.New(q).GetAgent(ctx, agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return Rules{}, ErrNobody
	}
	if err != nil {
		return Rules{}, fmt.Errorf("read agent %s: %w", agent, err)
	}
	rows, err := dbq.New(q).ListWakeRules(ctx, agent)
	if err != nil {
		return Rules{}, fmt.Errorf("the rules of agent %s: %w", agent, err)
	}
	var out Rules
	if a.NapMinutes != nil {
		out.Nap = int(*a.NapMinutes)
	}
	for _, r := range rows {
		one := Rule{On: r.Event, Speaker: r.Speaker, Place: r.Place, Waking: ruled(r.Wake, events.For(r.Event, r.Speaker), r.QuietSeconds, r.GapSeconds, r.MaxGapSeconds), Topic: Plain(r.Topic, MaxTopic), Private: r.Outside == events.OutsidePrivate, Group: r.Outside == events.OutsideGroup}
		if r.ConversationID != nil {
			one.Conversation = *r.ConversationID
		}
		out.Own = append(out.Own, one)
	}
	return out, nil
}

// Ruling is a rule that an agent wants to have, as it wrote it. The last three are lengths of
// time, and MaxGap may be empty with a Gap.
type Ruling struct {
	On, Speaker, Place, Wake, Quiet, Gap, MaxGap string
}

// Rule sets a rule of the agent's own, or takes one back. It is answered with those that
// it has then.
func (c Call) Rule(ctx context.Context, tx pgx.Tx, r Ruling) (Result, error) {
	q, res := dbq.New(tx), Result{Refused: true}
	no := func(say string) (Result, error) {
		res.Say = say
		return res, nil
	}
	at := dbq.PutWakeRuleParams{AgentID: c.Agent, Event: strings.TrimSpace(r.On), Speaker: strings.TrimSpace(r.Speaker), Wake: r.Wake}
	known := func(is func(d events.Default) bool) bool { return slices.ContainsFunc(events.Defaults, is) }
	if at.Event != "" && at.Event != OnNap && !events.Spoken(at.Event) && !known(func(d events.Default) bool { return d.On == at.Event }) {
		res.Name = at.Event
		return no("rule_no_event")
	}
	if at.Speaker != "" && !known(func(d events.Default) bool { return d.Speaker == at.Speaker }) {
		res.Name = at.Speaker
		return no("rule_no_speaker")
	}
	if at.Event != "" && !events.Spoken(at.Event) {
		at.Speaker = "" // nobody says it, and the answer shows the rule without
	}
	found, err := c.placed(ctx, tx, strings.TrimSpace(r.Place), &at)
	if err != nil {
		return Result{}, err
	}
	if !found {
		return no("rule_no_place")
	}
	quiet, read := notation.ReadLength(r.Quiet)
	switch {
	case at.Event == OnNap:
		if at.ConversationID != nil || at.Place != "" && at.Place != InMain {
			return no("nap_no_place")
		}
		minutes := int32(quiet / time.Minute) //nolint:gosec // at most what ReadLength reads
		set := dbq.SetNapParams{AgentID: c.Agent, Minutes: &minutes}
		switch {
		case r.Wake == events.WakeNever:
			set.Minutes = nil
		case r.Wake == wakeDefault:
			minutes = int32(usualNap / time.Minute)
		case r.Wake != events.WakeQuiet:
			return no("nap_no_wake")
		case !read || quiet < MinNap || quiet > MaxNap:
			return no("nap_no_quiet")
		}
		if err := q.SetNap(ctx, set); err != nil {
			return Result{}, fmt.Errorf("set when to take a nap: %w", err)
		}
		res.Say = "rule_set"
	case r.Wake == wakeDefault:
		n, err := q.DeleteWakeRule(ctx, dbq.DeleteWakeRuleParams{AgentID: c.Agent, Event: at.Event, Speaker: at.Speaker, Place: at.Place, ConversationID: at.ConversationID})
		if err != nil {
			return Result{}, fmt.Errorf("delete a rule: %w", err)
		}
		if n == 0 {
			return no("rule_unknown")
		}
		res.Say = "rule_deleted"
	case !slices.Contains([]string{events.WakeNow, events.WakeQuiet, events.WakeSlow, events.WakeNever}, r.Wake):
		return no("rule_no_wake")
	default:
		secs := func(d time.Duration) *int32 {
			n := int32(d / time.Second) //nolint:gosec // at most a day
			return &n
		}
		switch r.Wake {
		case events.WakeQuiet:
			if !read || quiet < time.Second || quiet > MaxQuiet {
				return no("rule_no_quiet")
			}
			at.QuietSeconds = secs(quiet)
		case events.WakeSlow:
			gap, read := notation.ReadLength(r.Gap)
			if !read || gap < time.Second || gap > MaxQuiet {
				return no("rule_no_gap")
			}
			at.GapSeconds = secs(gap)
			if strings.TrimSpace(r.MaxGap) == "" {
				break
			}
			most, read := notation.ReadLength(r.MaxGap)
			if !read || most < gap || most > MaxQuiet {
				return no("rule_no_max_gap")
			}
			if most > gap { // or it stays as it is
				at.MaxGapSeconds = secs(most)
			}
		}
		if err := q.PutWakeRule(ctx, at); err != nil {
			return Result{}, fmt.Errorf("set a rule: %w", err)
		}
		res.Say = "rule_set"
	}
	res.Refused = false
	res.Rules, err = RulesOf(ctx, tx, c.Agent)
	return res, err
}

// Wakes tells which listeners and which rules the agent has; Apart, only the listeners that it
// set there.
func (c Call) Wakes(ctx context.Context, tx pgx.Tx) (Result, error) {
	var res Result
	var err error
	if res.Listeners, err = c.listeners(ctx, tx); err != nil {
		return Result{}, err
	}
	if c.Apart {
		res.Listeners = slices.DeleteFunc(res.Listeners, func(l Listener) bool { return l.member != c.Member })
		return res, nil
	}
	res.Rules, err = RulesOf(ctx, tx, c.Agent)
	return res, err
}

// placed finds the place that an agent named.
func (c Call) placed(ctx context.Context, tx pgx.Tx, name string, at *dbq.PutWakeRuleParams) (bool, error) {
	switch name {
	case everywhere:
		return true, nil // it names none
	case InMain, InRooms, InPrivate, InGroups:
		at.Place = name
		return true, nil
	case hereName:
		here, err := enter(ctx, tx, c.Conversation)
		if at.Place = InMain; !here.main {
			at.Place, at.ConversationID = "", &c.Conversation
		}
		return err == nil, err
	}
	there, found, err := c.room(ctx, tx, name)
	if err != nil || found {
		at.ConversationID = &there.ID
		return found, err
	}
	group, found, err := FindGroup(ctx, tx, c.Agent, name)
	at.ConversationID = &group.Conversation.ID
	return found, err
}
