package prompt

import (
	"slices"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/rooms"
)

// CodingAgent is what a coding agent is told besides its vendor's own
// instructions. agent is what the agent that is in the room is called; empty when
// it is alone with the user.
func CodingAgent(language, agent string) string {
	v := Voice{Language: language}
	if agent != "" {
		v.Others = []rooms.Person{{Name: agent}}
	}
	return v.Say("coding_agent")
}

const (
	// maxSaid is how much of one message a coding agent is told along with what
	// is for it, maxBefore how many of these, and maxAround about how much of
	// them all together, in characters.
	maxSaid   = 1_500
	maxBefore = 20
	maxAround = 6_000
)

// CodingHeard is something said to a coding agent where it is not alone with the
// user, with what was said in the room before and not to it. lost means that it
// remembers nothing of the room: then that is all that was said there last. The
// same lines always give the same text.
func CodingHeard(language string, before []rooms.Line, said rooms.Line, lost bool) string {
	res := rooms.Result{}
	if lost {
		res.Say = "lost"
	}
	size := 0
	for _, l := range slices.Backward(before) {
		r := []rune(l.Text)
		if len(r) > maxSaid {
			r, res.Page.Cut = append(slices.Clip(r[:maxSaid]), '…'), true
		}
		if size += len(r); len(res.Page.Lines) == maxBefore || size > maxAround {
			res.Page.Cut = true
			break
		}
		l.Text = string(r)
		res.Page.Lines = append(res.Page.Lines, l)
	}
	slices.Reverse(res.Page.Lines)
	return Voice{Language: language}.write("coding_heard", words{Room: res, Line: said})
}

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

// CodingNames are the words for the user and for the coding agent itself in what
// that reads.
func CodingNames(language string) (user, self string) {
	v := Voice{Language: language}
	return v.Say("user"), v.Say("you")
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
