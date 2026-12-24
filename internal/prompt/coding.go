package prompt

import (
	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/rooms"
)

// CodingAgent is what a coding agent is told besides its vendor's own
// instructions.
func CodingAgent(language string) string { return Voice{Language: language}.Say("coding_agent") }

// maxSaid is how much of one message a coding agent is told again.
const maxSaid = 1_500

// CodingBackground is what the user says to a coding agent that remembers
// nothing of its room, with what was said there before. A line has By only when
// it is the user's.
func CodingBackground(language string, before []rooms.Line, text string) string {
	lines := make([]rooms.Line, len(before))
	for i, l := range before {
		if r := []rune(l.Text); len(r) > maxSaid {
			l.Text = string(r[:maxSaid]) + "…"
		}
		l.Text = rooms.Quote(l.Text)
		lines[i] = l
	}
	return Voice{Language: language}.write("coding_background", words{Text: text, Room: rooms.Result{Page: rooms.Page{Lines: lines}}})
}

// CodingLost and CodingSkipped are what the user reads among a coding agent's
// steps, in the language it is spoken to in.
func CodingLost(language string) string    { return Voice{Language: language}.Say("coding_lost") }
func CodingSkipped(language string) string { return Voice{Language: language}.Say("coding_skipped") }

// CodingPhrases are what a coding agent's driver has to say.
func CodingPhrases(language string) driver.Phrases {
	v := Voice{Language: language}
	return driver.Phrases{
		Denied: v.Say("coding_denied"), DeniedBecause: v.Say("coding_denied_because"), Stopped: v.Say("coding_stopped"),
		HeardBefore: v.Say("coding_heard_before"), CannotAsk: v.Say("coding_cannot_ask"),
	}
}

// CodingCalls are what the program that has a coding agent's tools answers by
// itself, when the core cannot: that the core never had the call, that nobody
// knows what came of it, and that there is too much in it.
func CodingCalls(language string) (unreached, unknown, long string) {
	v := Voice{Language: language}
	return v.Say("coding_call_unreached"), v.Say("coding_call_unknown"), v.Say("coding_call_long")
}
