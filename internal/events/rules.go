package events

import "time"

// What an agent has rules for, by the names it has for them (internal/prompt). Whatever
// else happens wakes it as the core sees fit, or not at all.
const (
	OnMessage = "message" // what the user says to it
	OnOutside = "outside" // what somebody else says in a private chat
	// What is said in a group: to the agent, whose account is named there or replied to,
	// to all who are there, and all the rest.
	OnGroupMention = "group_mention"
	OnGroupAll     = "group_all"
	OnGroup        = "group"
	OnCoding       = "coding_agent" // what a coding agent says to it, or that its turn ended
	OnNudge        = "nudge"
	OnReminder     = "reminder"
	OnCommand      = "command"
	OnProgram      = "program"
	OnPass         = "pass_on"
	OnAwait        = "await"
	OnAway         = "away"     // that something in a room waits for the user, who is at no page
	OnReaction     = "reaction" // that somebody put an emoji on a message, or took it back
)

// How something wakes an agent: at once, when nothing more has come for Quiet, or not
// at all; then it sees it with the next thing that does.
const (
	WakeNow   = "now"
	WakeQuiet = "quiet"
	WakeNever = "never"
)

// Waking is how something wakes an agent.
type Waking struct {
	How   string
	Quiet time.Duration
}

// People rarely say all they have to say in one message. An agent wakes when they have
// been quiet for a moment.
const quiet = 3 * time.Second

// Default is how something wakes an agent that has no rule of its own for it.
type Default struct {
	On string
	Waking
}

// Defaults are these, in the order in which they are shown.
var Defaults = []Default{
	{OnMessage, Waking{WakeQuiet, quiet}},
	{OnOutside, Waking{WakeQuiet, quiet}},
	{OnGroupMention, Waking{How: WakeNow}},
	{OnGroupAll, Waking{How: WakeNow}},
	{OnGroup, Waking{How: WakeNever}},
	{OnCoding, Waking{How: WakeNow}},
	{OnNudge, Waking{How: WakeNow}},
	{OnReminder, Waking{How: WakeNow}},
	{OnCommand, Waking{How: WakeNow}},
	{OnProgram, Waking{How: WakeNow}},
	{OnPass, Waking{How: WakeNow}},
	{OnAwait, Waking{How: WakeNow}},
	{OnAway, Waking{How: WakeNow}},
	{OnReaction, Waking{How: WakeNever}},
}
