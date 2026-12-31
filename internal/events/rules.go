package events

import "time"

// What an agent has rules for, by the names it has for them (internal/prompt). Whatever
// else happens wakes it as the core sees fit, or not at all.
const (
	OnMessage = "message" // what the user says to it
	OnOutside = "outside" // what somebody else says in a private chat
	// What is said in a group: to the agent, whose account is named there or replied to,
	// and to all who are there.
	OnGroupMention = "group_mention"
	OnGroupAll     = "group_all"
	OnAgent        = "agent"        // what another agent says to it
	OnCoding       = "coding_agent" // what a coding agent says to it, or that its turn ended
	OnNudge        = "nudge"
	OnReminder     = "reminder"
	OnCommand      = "command"
	OnProgram      = "program"
	OnPass         = "pass_on"
	OnAway         = "away" // that something in a room waits for the user, who is at no page
)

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
	// For is what the rule is for that says so, one of those above, or empty for all of
	// them. The intervals are between the wakes for that.
	For string
}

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

// Default is how something wakes an agent that has no rule of its own for it.
type Default struct {
	On string
	Waking
}

// Defaults are these, in the order in which they are shown.
var Defaults = []Default{
	{OnMessage, Waking{How: WakeQuiet, Quiet: quiet}},
	{OnOutside, Waking{How: WakeQuiet, Quiet: quiet}},
	{OnGroupMention, Waking{How: WakeNow}},
	{OnGroupAll, Waking{How: WakeNow}},
	// They may well have something to settle, but would go on for ever, while nobody may be
	// there to read it.
	{OnAgent, Waking{How: WakeSlow, Gap: time.Second, MaxGap: time.Hour, For: OnAgent}},
	{OnCoding, Waking{How: WakeNow}},
	{OnNudge, Waking{How: WakeNow}},
	{OnReminder, Waking{How: WakeNow}},
	{OnCommand, Waking{How: WakeNow}},
	{OnProgram, Waking{How: WakeNow}},
	{OnPass, Waking{How: WakeNow}},
	{OnAway, Waking{How: WakeNow}},
}
