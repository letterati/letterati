package events

import (
	"slices"
	"strings"
	"time"
)

// What an agent has rules for, by the names it has for them (internal/prompt). Whatever
// else happens wakes it as the core sees fit, or not at all.
const (
	OnMessage  = "message"             // what somebody says to it, wherever that is
	OnEveryone = "message_to_everyone" // what somebody says to all who are there
	// What a coding agent says to it, or that its turn ended. That is often the same, so it is
	// an event and no speaker.
	OnCoding   = "coding_agent"
	OnNudge    = "nudge"
	OnReminder = "reminder"
	OnCommand  = "command"
	OnProgram  = "program"
	OnPass     = "pass_on"
	OnAway     = "away" // that something in a room waits for the user, who is at no page
)

// Who says something. It is the same event whoever does, so that a rule may be for all of
// them or for one.
const (
	ByUser  = "user"
	ByGuest = "guest" // anybody from outside
	ByAgent = "agent" // another agent
)

// Spoken says whether an event is that somebody says something: of the others a rule does
// not ask who is behind them.
func Spoken(on string) bool { return on == OnMessage || on == OnEveryone }

// OnReaction is that somebody put an emoji on a message, or took it back.
const OnReaction = "reaction"

// Listened are what an agent can listen for: what anybody else says, a reaction, and that a
// coding agent ended a turn.
var Listened = []string{OnMessage, OnReaction, OnCoding}

// How something wakes an agent: at once, when nothing more has come for Quiet, at intervals
// of Gap, or not at all; then it sees it with the next thing that does.
const (
	WakeNow   = "now"
	WakeQuiet = "quiet"
	WakeSlow  = "slow"
	WakeNever = "never"
)

// Waking is how something wakes an agent.
type Waking struct {
	How   string
	Quiet time.Duration
	// Gap is how long there is at least between two wakes, so that the first comes at once.
	// With MaxGap it doubles with each, up to that, and begins anew once a person has said
	// something there, or when nothing of the kind has come for long.
	Gap, MaxGap time.Duration
	// For is what the rule is for that says so (For). The intervals are between the wakes for
	// that.
	For string
}

// For is how what a rule is for is written down: the event, who says it, or both. It is empty
// when the rule is for all there is.
func For(on, speaker string) string { return strings.TrimSpace(on + " " + speaker) }

// People rarely say all they have to say in one message. An agent wakes when they have
// been quiet for a moment.
const quiet = 3 * time.Second

// WakingHeard is how an agent wakes for what it listens for, one of Listened.
func WakingHeard(on string) Waking {
	if on == OnCoding {
		return Waking{How: WakeNow}
	}
	return Waking{How: WakeQuiet, Quiet: quiet}
}

// Default is how something wakes an agent that has no rule of its own for it: what a Speaker
// says, to it or to all, or an event that nobody says.
type Default struct {
	On, Speaker string
	Waking
}

// Defaults are these, in the order in which they are shown.
var Defaults = []Default{
	{"", ByUser, Waking{How: WakeQuiet, Quiet: quiet}},
	{"", ByGuest, Waking{How: WakeQuiet, Quiet: quiet}},
	// They may well have something to settle, but would go on for ever, while nobody may be
	// there to read it.
	{"", ByAgent, Waking{How: WakeSlow, Gap: time.Second, MaxGap: time.Hour, For: For("", ByAgent)}},
	{OnCoding, "", Waking{How: WakeNow}},
	{OnNudge, "", Waking{How: WakeNow}},
	{OnReminder, "", Waking{How: WakeNow}},
	{OnCommand, "", Waking{How: WakeNow}},
	{OnProgram, "", Waking{How: WakeNow}},
	{OnPass, "", Waking{How: WakeNow}},
	{OnAway, "", Waking{How: WakeNow}},
}

// Usually is the one of them for an event and, when somebody says that, who does.
func Usually(on, speaker string) Waking {
	return Defaults[slices.IndexFunc(Defaults, func(d Default) bool {
		return d.On == on || Spoken(on) && d.On == "" && d.Speaker == speaker
	})].Waking
}
