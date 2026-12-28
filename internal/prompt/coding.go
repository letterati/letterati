package prompt

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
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

// Sent is a file that was sent to a coding agent, or that was sent before.
type Sent struct {
	events.File
	// Put is what became of it on the coding agent's machine; nil for one that
	// was not brought there.
	*Put
}

// Put is where a file lies on a machine. Without a Path it could not be put
// there, and Reason is what the machine said, if anything.
type Put struct{ Path, Reason string }

// CodingSaid is what the user says to a coding agent alone with it: their very
// words, and below them what they are a reply to, the line of a file that they are
// about and a line for each file that was sent.
func CodingSaid(language string, said rooms.Line, sent []Sent) string {
	return strings.TrimPrefix(said.Text+Voice{Language: language}.write("coding_sent", words{Quote: said.Quote, ReplyTo: said.ReplyTo, ReplyBy: said.ReplyBy, Sent: sent}), "\n\n")
}

// CodingNudge is what a coding agent alone with the user is told when they nudge
// it.
func CodingNudge(language string) string { return Voice{Language: language}.Say("coding_nudge") }

// SentLine is a line of a room with its files, as a coding agent is told of
// them.
type SentLine struct {
	rooms.Line
	Sent []Sent
}

const (
	// maxSaid is how much of one message a coding agent is told along with what
	// is for it, maxBefore how many of these, and maxAround about how much of
	// them all together, in characters.
	maxSaid   = 1_500
	maxBefore = 20
	maxAround = 6_000
)

// Recalls is what a coding agent has in mind of what was said in its room before.
type Recalls string

const (
	// RecallsAll is that it was there, and missed only what was not said to it.
	RecallsAll Recalls = ""
	// RecallsLost is that it was there and has lost all of it, RecallsCame that it
	// has just come. Then it is told what was said there last.
	RecallsLost Recalls = "lost"
	RecallsCame Recalls = "came"
)

// CodingHeard is something said to a coding agent where it is not alone with the
// user, with what was said in the room before: what was not said to it, or all that
// was said last when it does not have that in mind. The same lines always give the
// same text. sent are the files of each line, those of said last.
func CodingHeard(language string, before []rooms.Line, said rooms.Line, sent [][]Sent, recalls Recalls) string {
	res := rooms.Result{Say: string(recalls)}
	size := 0
	for _, l := range slices.Backward(before) {
		r := []rune(l.Text)
		if len(r) > maxSaid {
			r, res.Page.Cut = append(slices.Clip(r[:maxSaid]), '…'), true
		}
		if size += len(r); len(res.Page.Lines) == maxBefore || size > maxAround {
			// Of what is told again there may be more than was looked up.
			if res.Size = len(before) - len(res.Page.Lines); recalls != RecallsAll {
				res.Size, res.Page.Cut = 0, true
			}
			break
		}
		l.Text = string(r)
		res.Page.Lines = append(res.Page.Lines, l)
	}
	slices.Reverse(res.Page.Lines)
	lines := make([]SentLine, len(res.Page.Lines))
	for i, l := range res.Page.Lines {
		lines[i] = SentLine{l, sent[len(before)-len(lines)+i]}
	}
	return Voice{Language: language}.write("coding_heard", words{Room: res, Line: said, Lines: lines, Sent: sent[len(sent)-1]})
}

// CodingBackground is what the user says to a coding agent alone with it that does
// not have in mind what was said in its room before, with that. A line has By only
// when it is the user's.
func CodingBackground(language string, before []rooms.Line, text string, recalls Recalls) string {
	lines := make([]SentLine, len(before))
	for i, l := range before {
		if r := []rune(l.Text); len(r) > maxSaid {
			l.Text = string(r[:maxSaid]) + "…"
		}
		l.Text = rooms.Quote(l.Text)
		lines[i].Line = l
		for _, f := range l.Files {
			if f.Voice == events.VoiceSaid {
				continue // the words are there
			}
			lines[i].Sent = append(lines[i].Sent, Sent{File: f})
		}
	}
	return Voice{Language: language}.write("coding_background", words{Text: text, Lines: lines, Room: rooms.Result{Say: string(recalls)}})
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
		Unasked: v.Say("coding_unasked"), HeardBefore: v.Say("coding_heard_before"), CannotAsk: v.Say("coding_cannot_ask"),
	}
}

// CodingCalls are what the program that has a coding agent's tools answers by
// itself, when the core cannot: that the core never had the call, that nobody
// knows what came of it, and that there is too much in it.
func CodingCalls(language string) (unreached, unknown, long string) {
	v := Voice{Language: language}
	return v.Say("coding_call_unreached"), v.Say("coding_call_unknown"), v.Say("coding_call_long")
}

// Coding is what an agent is told of a coding agent.
type Coding struct {
	// Say names the text, and what follows is what that may speak of.
	Say string
	// Name is what the program is called, Space where it is or was to be, and
	// Names are the Spaces it could be in.
	Name, Space, Directory string
	Names                  []string
	// Command is what the user has to run there, and Reason what the machine
	// said. Outside says that it is run on the computer that has the Space as a
	// container, and Cloud that it is run where the program kibo is signed in.
	Command, Reason string
	Outside, Cloud  bool
	// Own says that the agent has the Space to itself.
	Own bool

	// Turn is one of its turns, and Began when that did, in Zone.
	Turn  events.Turn
	Began time.Time
	Zone  string
	// Step is the one it is at, and Asked are the requests that wait.
	Step  CodingStep
	Asked []CodingRequest
	// Waits says that something was said to it that it has not taken, and Away
	// that its Space is not connected.
	Waits, Away bool
	// Text are steps of the turn, and Before is what to ask for to read on; 0 at
	// its beginning. Cut says that some of it is left out.
	Text   string
	Before int64
	Cut    bool
}

// CodingStep is a step as an agent reads it.
type CodingStep struct {
	driver.Step
	// Inner says that a subagent did it.
	Inner bool
	// Given is what a tool was given, and More how many files are left out.
	Given string
	More  int
	// Asked is what it asked approval for, Answer what became of that, and
	// Reason what the user said to it.
	Asked          *CodingRequest
	Answer, Reason string
}

// CodingRequest is something the user is asked to approve, as an agent reads it.
type CodingRequest struct {
	driver.Request
	Given string
	More  int
}

const (
	// How much an agent is shown of the parts of a step, in characters: of a
	// command, of what somebody wrote, of what a program printed, and of all the
	// changes to files together; and of how many files.
	maxCommand = 1_000
	maxWritten = 3_000
	maxPrinted = 1_500
	maxChanges = 3_000
	maxFiles   = 20
	// maxNamed is how much of a name or a path is shown.
	maxNamed = 300
)

// Coding tells the agent of a coding agent.
func (v Voice) Coding(c Coding) string { return v.write(c.Say, words{Coding: c}) }

// CodingStep is one step of a turn, and whether something of it is left out.
func (v Voice) CodingStep(s CodingStep) (string, bool) {
	s, cut := s.Shown()
	return v.write("coding_step", words{Coding: Coding{Step: s}}), cut
}

// Shown is as much of a step as an agent is shown: the beginning of what was
// written, and the end of what was printed, where it says how it went. It
// reports whether something is left out.
func (s CodingStep) Shown() (CodingStep, bool) {
	var c cutter
	s.Name, s.Detail, s.Directory = c.line(s.Name), c.line(s.Detail), c.line(s.Directory)
	s.Command, s.Text, s.Reason = c.begin(s.Command, maxCommand), c.begin(s.Text, maxWritten), c.begin(s.Reason, maxCommand)
	s.Given, s.Input = c.begin(given(s.Input), maxCommand), nil
	s.Cut = false
	if n := utf8.RuneCountInString(s.Output); n > maxPrinted {
		s.Output, s.Cut, c.cut = "…"+string([]rune(s.Output)[n-maxPrinted:]), true, true
	}
	s.Files, s.More = c.files(s.Files)
	s.Items = slices.Clone(s.Items)
	for i := range s.Items {
		s.Items[i].Text = c.line(s.Items[i].Text)
	}
	if s.Asked != nil {
		r := s.Asked.shown(&c)
		s.Asked = &r
	}
	return s, c.cut
}

func (r CodingRequest) shown(c *cutter) CodingRequest {
	r.Name, r.Command, r.Why = c.line(r.Name), c.begin(r.Command, maxCommand), c.begin(r.Why, maxCommand)
	r.Given, r.Input = c.begin(given(r.Input), maxCommand), nil
	r.Files, r.More = c.files(r.Files)
	return r
}

// Shown is as much of a request as an agent is shown, and whether something of it is left
// out.
func (r CodingRequest) Shown() (CodingRequest, bool) {
	c := cutter{cut: r.Cut}
	r = r.shown(&c)
	return r, c.cut || r.More > 0
}

// given is what a tool is given, as it can be read.
func given(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	return string(raw)
}

// cutter remembers whether it has cut anything.
type cutter struct{ cut bool }

func (c *cutter) begin(s string, most int) string {
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	c.cut = true
	return string([]rune(s)[:most]) + "…"
}

func (c *cutter) line(s string) string {
	c.cut = c.cut || utf8.RuneCountInString(s) > maxNamed
	return rooms.Plain(s, maxNamed)
}

func (c *cutter) files(files []driver.File) ([]driver.File, int) {
	out, left := slices.Clone(files[:min(len(files), maxFiles)]), maxChanges
	for i := range out {
		f := &out[i]
		f.Path, f.From = c.line(f.Path), c.line(f.From)
		if n := utf8.RuneCountInString(f.Diff); left == 0 && n > 0 {
			f.Diff, c.cut = "…", true
		} else {
			f.Diff = c.begin(f.Diff, left)
			left = max(0, left-n)
		}
	}
	return out, len(files) - len(out)
}

// CodingSpace is how the programs of the coding agents stand in one of an agent's Spaces.
type CodingSpace struct {
	Name string
	Own  bool
	// State is how the Space stands when it is not connected. Then Programs are those of
	// which something is known from before.
	State    space.State
	Programs []CodingAccount
}

// CodingAccount is how one of them stands, and what it is paid by. Name is what the
// program is called.
type CodingAccount struct {
	driver.Account
	Name string
	// Windows are those of the quota as they are told.
	Windows []CodingWindow
	// When is when that was asked; empty when it was just now.
	When string
}

// CodingWindow is a time for which there is a quota, of which Used percent are used. Long is
// how long it is, and In how long it is until it begins anew; each is 0 when it is not
// known. Over says that it did so after that was asked.
type CodingWindow struct {
	// Group is what the models are called that count. It is said only once for several
	// windows.
	Group    string
	Used     int
	Long, In time.Duration
	Over     bool
}

// CodingStatus tells whoever called `letterati coding-agent status`.
func (v Voice) CodingStatus(all []CodingSpace) string {
	return v.write("coding_status", words{CodingSpaces: all})
}
