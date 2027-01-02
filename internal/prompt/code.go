package prompt

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/script"
)

// The most that a program may do of what costs or fills the agent's sight, which it is told
// of beforehand. All else a program may do is bounded in internal/script.
const (
	MaxCalls    = 100
	MaxSearches = 20
	MaxDrawings = 5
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
	// that somebody stopped the agent, and Stopped that the agent ended it itself.
	Interrupted, Stopped bool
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
	if r.Interrupted || r.Stopped {
		name = "code_interrupted"
	} else if r.Problem != nil {
		name = "code_failed"
	}
	return v.write(name, words{Ran: r})
}

// Runs tells the agent of a program that goes on in the background, by its id, with how long
// it has taken so far and what it has printed.
func (v Voice) Runs(id string, took time.Duration, r Ran) string {
	if printed := []rune(r.Printed); len(printed) > maxLogged { // what it is at now is the last
		r.Printed = "…" + string(printed[len(printed)-maxLogged:])
	}
	return v.write("code_running", words{Ran: r, Command: events.Command{ID: id, TookMS: took.Milliseconds()}})
}

// Goes tells the agent the same of any other call.
func (v Voice) Goes(id string, took time.Duration) string {
	return v.write("call_running", words{Command: events.Command{ID: id, TookMS: took.Milliseconds()}})
}

// CutOff tells it that a call came to no end, since the agent ended it itself or something
// else did. name is that of the text.
func (v Voice) CutOff(name string, byItself bool) string {
	return v.write(name, words{Ran: Ran{Interrupted: !byItself, Stopped: byItself}})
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

// Function is one that an agent can call in a program, as it is described to it. Others are
// those that there are, where it asked for one that is not among them.
type Function struct {
	Name, Says string
	Params     []Param
	Others     []string
}

// Param is a parameter of a function, with its type as one writes it in TypeScript. Within are
// those of its own names of which there is something to say, where it is a list of objects.
type Param struct {
	Name, Kind, Says string
	Within           []Param
}

// schema is as much of the JSON schema of a tool's parameters as the tools use.
type schema struct {
	Type        any               `json:"type"`
	Description string            `json:"description"`
	Enum        []any             `json:"enum"`
	Items       *schema           `json:"items"`
	Properties  map[string]schema `json:"properties"`
	Required    []string          `json:"required"`
}

// kind is the type of a value as TypeScript writes it.
func (s schema) kind() string {
	if len(s.Enum) > 0 {
		all := make([]string, len(s.Enum))
		for i, one := range s.Enum {
			text, _ := json.Marshal(one) // it was just read
			all[i] = string(text)
		}
		return strings.Join(all, " | ")
	}
	kinds, several := s.Type.([]any)
	if !several {
		kinds = []any{s.Type}
	}
	all := make([]string, len(kinds))
	for i, one := range kinds {
		switch one {
		case "integer":
			all[i] = "number"
		case "array":
			all[i] = s.Items.kind() + "[]"
		case "object":
			var of []string
			for _, name := range s.Required {
				of = append(of, name+": "+s.Properties[name].kind())
			}
			all[i] = "{ " + strings.Join(of, ", ") + " }"
		default:
			all[i] = fmt.Sprint(one)
		}
	}
	return strings.Join(all, " | ")
}

// params are what an object has, in the order in which it names them. Within a list these
// have its name before theirs, as where one of them is wrong.
func (s schema) params(within string) (out []Param) {
	for _, name := range s.Required {
		of := s.Properties[name]
		if within != "" && of.Description == "" {
			continue
		}
		one := Param{Name: within + name, Kind: of.kind(), Says: of.Description}
		if of.Items != nil {
			one.Within = of.Items.params(name + ".")
		}
		out = append(out, one)
	}
	return out
}

// Function tells an agent all there is to say of a function that its programs can call.
func (v Voice) Function(t llm.Tool) (string, error) {
	var takes schema
	if err := json.Unmarshal(t.Parameters, &takes); err != nil {
		return "", fmt.Errorf("the parameters of %s: %w", t.Name, err)
	}
	return v.write("function_described", words{Function: Function{Name: t.Name, Says: t.Description, Params: takes.params("")}}), nil
}

// NoFunction tells it that there is none of that name, and which there are.
func (v Voice) NoFunction(name string, all []llm.Tool) string {
	of := Function{Name: name}
	for _, t := range all {
		of.Others = append(of.Others, t.Name)
	}
	slices.Sort(of.Others)
	return v.write("function_unknown", words{Function: of})
}

// FunctionGives is what the function gives back, by the example that there is of it.
func (w words) FunctionGives() string {
	name := "gives_" + w.Function.Name
	if w.texts().Lookup(name) == nil {
		name = "gives_others"
	}
	return w.Told(name)
}
