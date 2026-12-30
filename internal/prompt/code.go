package prompt

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/letterati/letterati/internal/script"
)

// The most that a program may do of what costs or fills the agent's sight, which it is told
// of beforehand. All else a program may do is bounded in internal/script.
const (
	MaxCalls    = 100
	MaxSearches = 20
	MaxPictures = 5
)

const (
	// maxReturned is how much an agent is shown of what a program returned, in characters,
	// and maxLogged how much of what it printed.
	maxReturned = 20_000
	maxLogged   = 10_000
	// maxMade is how many calls are listed, and maxCall how much of what each was given and
	// of what it was answered with.
	maxMade = 50
	maxCall = 200
)

// Ran is what came of a program that an agent ran.
type Ran struct {
	script.Result
	// Calls is how many calls it made.
	Calls int
	// Made are those that did something, which is told where the program did not come to its
	// end: they are not taken back. Unsure are those of which nobody knows whether they did.
	Made, Unsure []Made
	// Interrupted says that Letterati was not running any more before the program ended, or
	// that somebody stopped the agent.
	Interrupted bool
	// Pictures are the files that the agent is shown, by their numbers.
	Pictures []int64
	// Functions are those that it could have called.
	Functions []string
	// Strangers says that it had to do with what others wrote for nobody in particular.
	Strangers bool

	// Cut is how long what it returned is, where not all of it is shown.
	Cut int
	// More is how many calls are not in the lists.
	More int
}

// Made is a call that a program made. Answer is what it was answered with.
type Made struct {
	Name         string
	Args, Answer string
}

// Shown is whether there is something of the result below the first line.
func (r Ran) Shown() bool { return r.Returned != nil || r.Printed != "" }

// MaxMemory is how much a program may have.
func (r Ran) MaxMemory() int64 { return script.MaxMemory }

// Ran tells the agent what came of its program.
func (v Voice) Ran(r Ran) string {
	begin := func(s string, most int) (string, bool) {
		if utf8.RuneCountInString(s) <= most {
			return s, false
		}
		return string([]rune(s)[:most]) + "…", true
	}
	if r.Returned != nil {
		text, cut := begin(*r.Returned, maxReturned)
		if cut {
			r.Cut = utf8.RuneCountInString(*r.Returned)
		}
		r.Returned = &text
	}
	r.Printed, _ = begin(r.Printed, maxLogged)
	short := func(all []Made) []Made {
		if left := len(all) - maxMade; left > 0 {
			r.More += left
			all = all[left:] // the last are what it was at
		}
		out := make([]Made, len(all))
		for i, m := range all {
			m.Args, _ = begin(strings.Join(strings.Fields(m.Args), " "), maxCall)
			m.Answer, _ = begin(m.Answer, maxCall)
			out[i] = m
		}
		return out
	}
	r.Made, r.Unsure = short(r.Made), short(r.Unsure)
	name := "code_ran"
	if r.Interrupted {
		name = "code_interrupted"
	} else if r.Problem != nil {
		name = "code_failed"
	}
	return v.write(name, words{Ran: r})
}

// Answered is what a call was answered with, as an object within another.
func (r Ran) Answered() line { return line(r.Problem.Answer) }

// TooMany tells a program that it did something as often as it may. name is that of the text.
func (v Voice) TooMany(name string, most int) string { return v.write(name, words{Most: most}) }

// WithCoding adds how the coding agent in a room stands to what was said there, for a
// program; now is empty where there is none.
func (v Voice) WithCoding(history, now string) string {
	var stands any
	if now != "" {
		stands = json.RawMessage(now)
	}
	all, err := object(line(history), "coding_agent", stands)
	if err != nil {
		return history
	}
	return string(all)
}

// CodingSpaces tells a program how the coding agents stand in the agent's Spaces.
func (v Voice) CodingSpaces(all []CodingSpace) string {
	return v.write("coding_spaces", words{CodingSpaces: all})
}

// Requests are what a coding agent waits to be allowed, in words.
func (w words) Requests() []string {
	out := make([]string, len(w.Coding.Asked))
	for i, r := range w.Coding.Asked {
		out[i] = w.execute("coding_request", r)
	}
	return out
}
