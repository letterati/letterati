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
)

// The kinds of places a rule may be for. Where none is named it is for all of them.
const (
	InMain    = "main"
	InRooms   = "rooms"
	InPrivate = "private"
	InGroups  = "groups"
)

// The bounds of what an agent decides for itself: how long it has to be quiet before
// something wakes it, and before it takes a nap.
const (
	MaxQuiet = 24 * time.Hour
	MinNap   = 5
	MaxNap   = 7 * 24 * 60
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

// waking tells how something that happens in a conversation wakes the agents there:
// each by the rule of its own that says most about it, or as it does by default.
func (p place) waking(ctx context.Context, tx pgx.Tx, on string) (func(member uuid.UUID) events.Waking, error) {
	rows, err := dbq.New(tx).RulesFor(ctx, dbq.RulesForParams{ConversationID: p.ID, Event: on, Place: p.kind()})
	if err != nil {
		return nil, fmt.Errorf("what wakes whom in %s: %w", p.ID, err)
	}
	own := map[uuid.UUID]events.Waking{}
	for _, r := range rows {
		own[r.MemberID] = events.Waking{How: r.Wake, Quiet: time.Duration(r.QuietSeconds) * time.Second}
	}
	usual := events.Defaults[slices.IndexFunc(events.Defaults, func(d events.Default) bool { return d.On == on })].Waking
	return func(member uuid.UUID) events.Waking {
		if w, ok := own[member]; ok {
			return w
		}
		return usual
	}, nil
}

// Rule is what an agent decided on what wakes it. On is empty when it is for
// everything, and Place for everywhere, unless Conversation is one: Topic is what that
// is called, or whom the private chat is with. Group says that it is a group.
type Rule struct {
	On, Place string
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
		one := Rule{On: r.Event, Place: r.Place, Waking: events.Waking{How: r.Wake, Quiet: time.Duration(r.QuietSeconds) * time.Second}, Topic: Plain(r.Topic, MaxTopic), Private: r.Outside == events.OutsidePrivate, Group: r.Outside == events.OutsideGroup}
		if r.ConversationID != nil {
			one.Conversation = *r.ConversationID
		}
		out.Own = append(out.Own, one)
	}
	return out, nil
}

// Ruling is what an agent wants to do about its rules, as it wrote it.
type Ruling struct {
	Action, On, Place, Wake string
	Seconds                 int64
	Minutes                 *int64
}

// Rule lists or changes the agent's own rules. All that is done is answered with those
// it has then.
func (c Call) Rule(ctx context.Context, tx pgx.Tx, r Ruling) (Result, error) {
	q, res := dbq.New(tx), Result{Refused: true}
	on, at := strings.TrimSpace(r.On), dbq.PutWakeRuleParams{AgentID: c.Agent, Wake: r.Wake}
	if at.Event = on; r.Action == "set" || r.Action == "delete" {
		if on != "" && !slices.ContainsFunc(events.Defaults, func(d events.Default) bool { return d.On == on }) {
			res.Say, res.Name = "rule_no_event", on
			return res, nil
		}
		found, err := c.placed(ctx, tx, strings.TrimSpace(r.Place), &at)
		if err != nil {
			return Result{}, err
		}
		if !found {
			res.Say = "rule_no_place"
			return res, nil
		}
	}
	switch r.Action {
	case "list":
		res.Say = "rules_listed"
	case "set":
		switch {
		case !slices.Contains([]string{events.WakeNow, events.WakeQuiet, events.WakeNever}, r.Wake):
			res.Say = "rule_no_wake"
			return res, nil
		case r.Wake == events.WakeQuiet && (r.Seconds < 1 || r.Seconds > int64(MaxQuiet/time.Second)):
			res.Say, res.Max = "rule_no_quiet", int(MaxQuiet/time.Second)
			return res, nil
		case r.Wake == events.WakeQuiet:
			secs := int32(r.Seconds) //nolint:gosec // at most a day
			at.QuietSeconds = &secs
		}
		if err := q.PutWakeRule(ctx, at); err != nil {
			return Result{}, fmt.Errorf("set a rule: %w", err)
		}
		res.Say = "rule_set"
	case "delete":
		n, err := q.DeleteWakeRule(ctx, dbq.DeleteWakeRuleParams{AgentID: c.Agent, Event: at.Event, Place: at.Place, ConversationID: at.ConversationID})
		if err != nil {
			return Result{}, fmt.Errorf("delete a rule: %w", err)
		}
		if res.Say = "rule_deleted"; n == 0 {
			res.Say = "rule_unknown"
			return res, nil
		}
	case "nap":
		if r.Minutes == nil || *r.Minutes != 0 && (*r.Minutes < MinNap || *r.Minutes > MaxNap) {
			res.Say = "nap_no_minutes"
			return res, nil
		}
		var after *int32
		if n := int32(*r.Minutes); n > 0 { //nolint:gosec // at most a week
			after = &n
		}
		if err := q.SetNap(ctx, dbq.SetNapParams{AgentID: c.Agent, Minutes: after}); err != nil {
			return Result{}, fmt.Errorf("set when to take a nap: %w", err)
		}
		res.Say = "nap_set"
	default:
		res.Say = "rule_what"
		return res, nil
	}
	var err error
	res.Refused = false
	res.Rules, err = RulesOf(ctx, tx, c.Agent)
	return res, err
}

// placed finds the place that an agent named.
func (c Call) placed(ctx context.Context, tx pgx.Tx, name string, at *dbq.PutWakeRuleParams) (bool, error) {
	switch name {
	case "", InMain, InRooms, InPrivate, InGroups:
		at.Place = name
		return true, nil
	case "here":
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
