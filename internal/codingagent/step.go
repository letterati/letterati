package codingagent

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/space"
)

// The kinds of steps that no driver tells of.
const (
	// Heard is something the user said while a turn ran, where it was taken.
	Heard driver.Kind = "heard"
	// Asked is a request, where it was made.
	Asked driver.Kind = "asked"
)

// Step is one thing in a turn, as it is stored.
type Step struct {
	driver.Step
	// Event is what the user said, of a step Heard.
	Event int64 `json:"event,omitempty"`
	// Request is the id of a step Asked.
	Request string `json:"request,omitempty"`
	// Pictures are those its model was shown in it, in place of the driver's. Unkept is
	// how many more there were that could not be kept.
	Pictures []events.File `json:"pictures,omitempty"`
	Unkept   int           `json:"unkept,omitempty"`
}

const (
	// maxKept is how much is kept of one text, in bytes: its beginning and its
	// end. All the diffs of a step together have maxDiffs.
	maxKept  = 1 << 20
	maxDiffs = 4 << 20
	// maxBrief is how much of a text a list has, in characters, and
	// maxBriefFiles how many files.
	maxBrief      = 400
	maxBriefFiles = 1000
)

// clip cleans a text from the machine and keeps no more than most bytes of it.
// It reports whether something is missing.
func clip(s string, most int) (string, bool) {
	if len(s) <= most {
		return space.Clean(s), false
	}
	head, tail := s[:most/2], s[len(s)-most/2:]
	for len(head) > 0 && !utf8.RuneStart(s[len(head)]) {
		head = head[:len(head)-1]
	}
	for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	return space.Clean(head) + "\n…\n" + space.Clean(tail), true
}

func kept(s string) string {
	out, _ := clip(s, maxKept)
	return out
}

// cleanJSON makes a value fit to be stored. One that is no JSON, or too long,
// is kept as a text. It reports whether something is missing.
func cleanJSON(raw json.RawMessage) (json.RawMessage, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	if len(raw) <= maxKept && json.Valid(raw) {
		return db.CleanJSON(raw, "\uFFFD"), false
	}
	text, cut := clip(string(raw), maxKept)
	return encode(text), cut
}

// encode writes what the core itself has put together, which always can be.
func encode(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}

// cleanFiles makes changes fit to be stored. It reports whether something is
// missing.
func cleanFiles(files []driver.File) ([]driver.File, bool) {
	out, left, some := make([]driver.File, len(files)), maxDiffs, false
	for i, f := range files {
		var path, from, diff bool
		out[i] = driver.File{Kind: kept(f.Kind), Added: f.Added, Removed: f.Removed}
		out[i].Path, path = clip(f.Path, maxKept)
		out[i].From, from = clip(f.From, maxKept)
		out[i].Diff, diff = clip(f.Diff, min(maxKept, left))
		some = some || path || from || diff
		left = max(0, left-len(f.Diff))
	}
	return out, some
}

// cleanStep makes a step fit to be stored: a vendor passes on whatever a
// command printed.
func cleanStep(s driver.Step) driver.Step {
	for _, text := range []*string{&s.Key, &s.Parent, &s.Name, &s.Detail, &s.Text, &s.Command, &s.Directory, &s.More} {
		*text = kept(*text)
	}
	out, cut := clip(s.Output, maxKept)
	s.Output, s.Cut = out, s.Cut || cut
	s.Input, _ = cleanJSON(s.Input)
	s.Files, _ = cleanFiles(s.Files)
	items := make([]driver.Item, len(s.Items))
	for i, one := range s.Items {
		items[i] = driver.Item{Text: kept(one.Text), State: kept(one.State)}
	}
	s.Items = items
	return s
}

// cleanRequest makes a request fit to be stored. The user decides by what is
// left of it, and so has to know when that is not all.
func cleanRequest(r driver.Request) driver.Request {
	for _, text := range []*string{&r.ID, &r.Step, &r.Command, &r.Directory, &r.Name, &r.Why, &r.Scope} {
		var cut bool
		*text, cut = clip(*text, maxKept)
		r.Cut = r.Cut || cut
	}
	var input, files bool
	r.Input, input = cleanJSON(r.Input)
	r.Files, files = cleanFiles(r.Files)
	r.Cut = r.Cut || input || files
	return r
}

// begins is the beginning of a text.
func begins(s string) string {
	n := 0
	for i := range s {
		if n++; n > maxBrief {
			return s[:i] + "…"
		}
	}
	return s
}

// line is the beginning of a command, on one line.
func line(s string) string {
	// No more of a long script than can be shown.
	if most := 8 * maxBrief; len(s) > most {
		s = strings.ToValidUTF8(s[:most], "")
	}
	return begins(strings.Join(strings.Fields(s), " "))
}

func briefFiles(files []driver.File) []driver.File {
	out := make([]driver.File, min(len(files), maxBriefFiles))
	for i := range out {
		out[i] = files[i]
		out[i].Path, out[i].From, out[i].Diff = begins(files[i].Path), begins(files[i].From), ""
	}
	return out
}

// brief is what of a step is in a list.
func brief(s Step) Step {
	s.Name, s.Detail, s.Text = begins(s.Name), begins(s.Detail), begins(s.Text)
	s.Command, s.Directory = line(s.Command), begins(s.Directory)
	s.Input, s.Output, s.More = nil, "", ""
	s.Files = briefFiles(s.Files)
	items := make([]driver.Item, len(s.Items))
	for i, one := range s.Items {
		items[i] = driver.Item{Text: begins(one.Text), State: one.State}
	}
	s.Items = items
	return s
}

func briefRequest(r driver.Request) driver.Request {
	r.Command, r.Directory, r.Name = line(r.Command), begins(r.Directory), begins(r.Name)
	r.Why, r.Scope, r.Input = begins(r.Why), begins(r.Scope), nil
	r.Files = briefFiles(r.Files)
	return r
}
