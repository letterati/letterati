// Package reminders wakes agents at the times they chose. An agent sets
// reminders for itself, in any of its conversations, and is told there when one
// is due. What it does then, and whether it says anything, is its own affair.
//
// Every agent has one from the core as well, which wakes it once a day: it has
// time of its own, though nobody wants anything of it.
//
// The runner (internal/wake) looks for those that are due. Each is told, and
// set for its next time, in one transaction, so that each time comes once,
// whenever the core is killed.
package reminders

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/notation"
	"github.com/letterati/letterati/internal/rooms"
)

const (
	// MaxPending is how many an agent may have before it, and MaxText how long
	// the text of one may be, in characters.
	MaxPending = 50
	MaxText    = 1_000
	// MaxYears is how far ahead one may be. Beyond that it is a slip.
	MaxYears = 10
	// Grace is how long after its time one is not late yet.
	Grace = 2 * time.Minute

	// maxOver is how many of those that are over the user is shown.
	maxOver = 50
	// maxListed is about how many characters a list has for an agent, and lead
	// how many stand before each text.
	maxListed = 6_000
	lead      = 80
)

// The states of a reminder.
const (
	Pending   = "pending"
	Done      = "done"
	Cancelled = "cancelled"
)

// Reminder is one of an agent's.
type Reminder struct {
	Number int32
	// Preset means that it is the one from the core. It has no text here: the
	// words for that are in internal/prompt and in the pages' messages.
	Preset bool
	Text   string
	// Due is when it comes next, or when it was to come last.
	Due time.Time
	// Repeat is empty when it comes only once, and Until, a date with or without a
	// clock, when it goes on.
	Repeat, Until string
	// Zone is the one it stays with; empty when it goes by the user's.
	Zone  string
	State string
	// Set is when it was set, and Ended when it was over.
	Set, Ended time.Time
	member     uuid.UUID
	// Conversation is where it was set, and Room what that is called; empty for
	// the agent's main conversation. With Private it is a private chat, and Room who
	// that is with; with Group it is a group on a messaging platform.
	Conversation   uuid.UUID
	Room           string
	Private, Group bool
}

func from(r dbq.Reminder) Reminder {
	out := Reminder{
		Number: r.Number, Preset: r.Preset, Text: r.Text, Due: r.DueAt, Repeat: r.Repeat, Until: until(r.Until), Zone: r.TimeZone, State: r.State, Set: r.SetAt, member: r.MemberID,
	}
	if r.EndedAt != nil {
		out.Ended = *r.EndedAt
	}
	return out
}

// dayEnds is the last minute of a day: one that comes until a day comes on it, too.
const dayEnds = 23*time.Hour + 59*time.Minute

func until(t *time.Time) string {
	switch {
	case t == nil:
		return ""
	case t.Equal(day(*t).Add(dayEnds)):
		return t.Format(time.DateOnly)
	}
	return notation.Time(*t, time.UTC)
}

// List returns an agent's reminders: those that are pending, the next one
// first, or the last of those that are over, the latest first.
func List(ctx context.Context, q dbq.DBTX, agent uuid.UUID, over bool) ([]Reminder, error) {
	return list(ctx, q, agent, nil, over)
}

// list has only those with a member that the agent set as that one.
func list(ctx context.Context, q dbq.DBTX, agent uuid.UUID, member *uuid.UUID, over bool) ([]Reminder, error) {
	most := MaxPending + 1 // with the one from the core for an agent that had as many
	if over {
		most = maxOver
	}
	rows, err := dbq.New(q).ListReminders(ctx, dbq.ListRemindersParams{AgentID: agent, MemberID: member, Over: over, Most: int32(most)}) //nolint:gosec // one of two
	if err != nil {
		return nil, fmt.Errorf("list the reminders of agent %s: %w", agent, err)
	}
	out := make([]Reminder, len(rows))
	for i, r := range rows {
		out[i] = from(r.Reminder)
		out[i].Conversation = r.ConversationID
		if !r.Main {
			out[i].Room, out[i].Private, out[i].Group = r.Topic, r.Outside == events.OutsidePrivate, r.Outside == events.OutsideGroup
		}
	}
	return out, nil
}

// Result is what became of a call. The words for it are in internal/prompt.
type Result struct {
	// Say names the text that tells the agent, and what follows is what that
	// text may speak of.
	Say string
	// Refused means that nothing was done.
	Refused bool
	// Now is when it was, and Zone where the user is, or the zone the time was given in.
	Now  time.Time
	Zone string
	// One is the reminder the call was about, and Listed are those that are
	// pending.
	One    Reminder
	Listed []Reminder
	// Others is how many are pending besides One, and Cut says that some text is
	// longer than what is shown.
	Others int
	Cut    bool
	// Given is what could not be read, or a date that was given with the weekday Wrote,
	// though it is on Day; and Size how long the text was.
	Given      string
	Day, Wrote string
	Size       int
	// Every is the interval that was asked for.
	Every time.Duration
}

// Call is what an agent does about its reminders, in the conversation it is a
// member of. Whoever makes one holds the agent's timeline.
type Call struct {
	Agent, Member uuid.UUID
	Now           time.Time
	// Zone is the one the user is in, as far as anybody knows.
	Zone string
	// Here says that the call knows of nothing but what the agent set as this member,
	// as it is in a private chat.
	Here bool
}

// New is a reminder to set, as the agent wrote it.
type New struct {
	// Time is a date and a clock, or how long from now. A zone may be written after it.
	Time, Text, Repeat, Until string
}

// Set sets one.
func (c Call) Set(ctx context.Context, tx pgx.Tx, n New) (Result, error) {
	at, in := notation.CutZone(n.Time)
	p := dbq.AddReminderParams{
		AgentID: c.Agent, MemberID: c.Member, Text: events.Clean(n.Text), Repeat: strings.ToLower(strings.TrimSpace(n.Repeat)), TimeZone: in, Now: c.Now,
	}
	res := Result{Refused: true, Now: c.Now, Zone: Place(c.Zone).String()}
	no := func(say, given string) (Result, error) {
		res.Say, res.Given = say, given
		return res, nil
	}
	if p.Text == "" {
		return no("reminder_no_text", "")
	}
	if res.Size = utf8.RuneCountInString(p.Text); res.Size > MaxText {
		return no("reminder_text_long", "")
	}
	var interval bool
	if res.Every, interval = Interval(p.Repeat); interval && res.Every < Shortest {
		return no("reminder_often", "")
	}
	if !interval && !slices.Contains([]string{"", Daily, Weekdays, Weekly, Monthly}, p.Repeat) {
		return no("reminder_no_repeat", p.Repeat)
	}
	if end := strings.TrimSpace(n.Until); end != "" {
		if p.Repeat == "" {
			return no("reminder_until_alone", "")
		}
		last, clock, err := notation.ReadTime(end)
		if wrong, ok := errors.AsType[*notation.WeekdayError](err); ok {
			res.Day, res.Wrote = wrong.Days()
			return no("reminder_weekday", wrong.Date)
		}
		if err != nil {
			return no("reminder_no_until", end)
		}
		if !clock {
			last = last.Add(dayEnds)
		}
		p.Until = &last
	}
	zone := Place(c.Zone)
	if p.TimeZone != "" {
		var fixed bool
		var err error
		if zone, fixed, err = notation.Zone(p.TimeZone); err != nil {
			return no("reminder_no_zone", p.TimeZone)
		}
		if fixed && p.Repeat != "" {
			return no("reminder_zone_fixed", p.TimeZone)
		}
		res.Zone, p.TimeZone = zone.String(), zone.String()
		// It says when this one is, and names no place to stay with.
		if fixed {
			p.TimeZone = ""
		}
	}
	now := c.Now.In(zone)
	due, err := when(at, now)
	if wrong, ok := errors.AsType[*notation.WeekdayError](err); ok {
		res.Day, res.Wrote = wrong.Days()
		return no("reminder_weekday", wrong.Date)
	}
	if err != nil {
		return no("reminder_no_time", at)
	}
	res.One.Due = due
	switch {
	case !due.After(now):
		return no("reminder_past", "")
	case due.After(now.AddDate(MaxYears, 0, 0)):
		return no("reminder_far", "")
	}
	p.FirstAt, p.DueAt = wall(due.In(zone)), due
	if p.Repeat != "" {
		var ok bool
		if p.DueAt, ok = next(dbq.Reminder{Repeat: p.Repeat, FirstAt: p.FirstAt, Until: p.Until, DueAt: due.Truncate(time.Minute)}, now, zone); !ok {
			return no("reminder_never", until(p.Until))
		}
	}
	if interval && res.Every < Often {
		if last := wall(p.DueAt.Add((MostOften - 1) * res.Every).In(zone)); p.Until == nil || p.Until.After(last) {
			p.Until = &last
		}
	}
	pending, err := List(ctx, tx, c.Agent, false)
	if err != nil {
		return Result{}, err
	}
	if res.Others = len(pending); res.Others >= MaxPending {
		return no("reminder_full", "")
	}
	if c.Here {
		res.Others = len(slices.DeleteFunc(pending, func(r Reminder) bool { return r.member != c.Member }))
	}
	number, err := dbq.New(tx).AddReminder(ctx, p)
	if err != nil {
		return Result{}, fmt.Errorf("set a reminder: %w", err)
	}
	res.One = Reminder{Number: number, Text: p.Text, Due: p.DueAt, Repeat: p.Repeat, Until: until(p.Until)}
	if in != "" {
		res.One.Zone = res.Zone
	}
	res.Say, res.Refused, res.Zone = "reminder_set", false, Place(c.Zone).String()
	return res, nil
}

// List tells what is pending.
func (c Call) List(ctx context.Context, tx pgx.Tx) (Result, error) {
	var member *uuid.UUID
	if c.Here {
		member = &c.Member
	}
	all, err := list(ctx, tx, c.Agent, member, false)
	if err != nil {
		return Result{}, err
	}
	if len(all) == 0 {
		return Result{Say: "reminder_none"}, nil
	}
	res := Result{Say: "reminder_listed", Now: c.Now, Zone: Place(c.Zone).String(), Listed: all}
	most := max(maxListed/len(all)-lead, lead)
	for i := range all {
		if text := []rune(all[i].Text); len(all) > 1 && len(text) > most {
			all[i].Text, res.Cut = strings.TrimSpace(string(text[:most]))+"…", true
		}
	}
	return res, nil
}

// Cancel takes one back.
func (c Call) Cancel(ctx context.Context, tx pgx.Tx, number int32) (Result, error) {
	r, err := dbq.New(tx).HoldReminder(ctx, dbq.HoldReminderParams{AgentID: c.Agent, Number: number})
	res := Result{Refused: true, One: Reminder{Number: number}}
	if errors.Is(err, pgx.ErrNoRows) || err == nil && c.Here && r.MemberID != c.Member {
		res.Say = "reminder_unknown"
		return res, nil
	}
	if err != nil {
		return Result{}, fmt.Errorf("read reminder %d: %w", number, err)
	}
	res.One = from(r)
	if r.State != Pending {
		res.Say = "reminder_over"
		return res, nil
	}
	res.Say, res.Refused = "reminder_cancelled", false
	return res, end(ctx, tx, r, Cancelled, c.Now)
}

// CancelAll takes back all that an agent set for itself, and returns what they
// were about. The one from the core stays.
func CancelAll(ctx context.Context, tx pgx.Tx, agent uuid.UUID, now time.Time) ([]string, error) {
	rows, err := dbq.New(tx).CancelReminders(ctx, dbq.CancelRemindersParams{AgentID: agent, Now: now})
	if err != nil {
		return nil, fmt.Errorf("cancel the reminders of agent %s: %w", agent, err)
	}
	slices.SortFunc(rows, func(a, b dbq.Reminder) int { return a.DueAt.Compare(b.DueAt) })
	var out []string
	for _, r := range rows {
		out = append(out, r.Text)
	}
	return out, nil
}

// SkipMissed sets the one from the core for its next time, when some went by while
// nobody was to be woken by it. Nothing is made up for.
func SkipMissed(ctx context.Context, tx pgx.Tx, agent uuid.UUID, now time.Time) error {
	q := dbq.New(tx)
	r, err := q.HoldPreset(ctx, agent)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && r.DueAt.After(now) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the daily reminder of agent %s: %w", agent, err)
	}
	tz, err := q.UserZone(ctx)
	if err != nil {
		return err
	}
	due, _ := follow(r, now, Place(tz)) // it has no end
	return q.MoveReminder(ctx, dbq.MoveReminderParams{AgentID: agent, Number: r.Number, DueAt: due})
}

func end(ctx context.Context, tx pgx.Tx, r dbq.Reminder, state string, now time.Time) error {
	if err := dbq.New(tx).EndReminder(ctx, dbq.EndReminderParams{AgentID: r.AgentID, Number: r.Number, State: state, Now: now}); err != nil {
		return fmt.Errorf("end reminder %d: %w", r.Number, err)
	}
	return nil
}

// Preset gives an agent the reminder every one has, in its main conversation,
// of which member is it: daily at the clock of at, from now on. Whoever calls
// this holds the agent's timeline and knows that it never had it.
func Preset(ctx context.Context, tx pgx.Tx, agent, member uuid.UUID, at, now time.Time) error {
	q := dbq.New(tx)
	tz, err := q.UserZone(ctx)
	if err != nil {
		return err
	}
	zone := Place(tz)
	p := dbq.AddReminderParams{AgentID: agent, MemberID: member, Preset: true, Repeat: Daily, FirstAt: wall(at.In(zone)), Now: now}
	p.DueAt, _ = next(dbq.Reminder{Repeat: p.Repeat, FirstAt: p.FirstAt}, now, zone)
	if _, err := q.AddReminder(ctx, p); err != nil {
		return fmt.Errorf("give agent %s its daily reminder: %w", agent, err)
	}
	return nil
}

// Due is a reminder whose time has come, or comes soon.
type Due = dbq.RemindersDueRow

// By returns those of all agents that are due by a time, the first one first.
func By(ctx context.Context, q dbq.DBTX, at time.Time) ([]Due, error) {
	return dbq.New(q).RemindersDue(ctx, at)
}

// Tell tells the agent of a reminder that is due, and sets that for its next
// time, unless it has moved on meanwhile. preset are the words of the one from
// the core. What was missed comes once, however often it would have come.
func Tell(ctx context.Context, tx pgx.Tx, d Due, preset string, now time.Time) error {
	q := dbq.New(tx)
	// Before the reminder, as everybody who needs both does.
	if err := q.LockInstallation(ctx); err != nil {
		return err
	}
	r, err := q.HoldReminder(ctx, dbq.HoldReminderParams{AgentID: d.AgentID, Number: d.Number})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (r.State != Pending || !r.DueAt.Equal(d.DueAt)) {
		return nil
	}
	if err != nil {
		return err
	}
	tz, err := q.UserZone(ctx)
	if err != nil {
		return err
	}
	zone := Place(tz)
	if r.TimeZone != "" {
		if own, err := time.LoadLocation(r.TimeZone); err == nil {
			zone = own
		}
	}
	told := events.Reminder{Number: r.Number, Preset: r.Preset, Text: r.Text, SetAt: r.SetAt, Repeat: r.Repeat, Until: until(r.Until), Zone: r.TimeZone}
	if r.Preset {
		told.Text = preset
	}
	if late := now.Sub(r.DueAt); late > Grace {
		told.LateMS = late.Milliseconds()
	}
	if r.Repeat != "" {
		told.Next, _ = follow(r, now, zone)
	}
	if err := rooms.Reminded(ctx, tx, r.MemberID, told, r.DueAt, now); err != nil {
		return err
	}
	if told.Next.IsZero() {
		return end(ctx, tx, r, Done, now)
	}
	return q.MoveReminder(ctx, dbq.MoveReminderParams{AgentID: r.AgentID, Number: r.Number, DueAt: told.Next})
}

// Place is a zone by its name; UTC when there is none of that name.
func Place(tz string) *time.Location {
	zone, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC
	}
	return zone
}
