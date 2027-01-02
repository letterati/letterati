// Package memory is what an agent can still know once the words are out of
// its sight. What stands before it by itself is its memory: the private one, with which
// every context begins but where people from outside speak, the public one, with which
// every context begins (public.go), and one about each person (people.go) and group
// (groups.go), where that is. What it has to open is a note, and the private memory
// points to those. Besides there is the search of what was said before. The agent writes
// all of this itself. The core never sorts or shortens it.
//
// Whoever changes something holds the agent's timeline (timeline.Write), so
// an agent changes one thing after another.
package memory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/notation"
)

// What the private and the public memory are called wherever an agent reads or writes that,
// and what comes before the name of a note there. The name alone would not say that it is a
// note, and a word that was meant for something else would become one.
const (
	ThePrivate = "private"
	ThePublic  = "public"
	noteKind   = "note:"
)

// Which is a memory or a note as a call names it: one of the two, a note by its name, or
// what is about the person or the group of a conversation, by as much of the id of that as
// was given.
type Which struct {
	Private, Public bool
	Note, Room      string
}

// ReadWhich reads what a call names. It is none when it names nothing there can be.
func ReadWhich(s string) (Which, bool) {
	s = strings.TrimSpace(scrub(s))
	switch s {
	case ThePrivate:
		return Which{Private: true}, true
	case ThePublic:
		return Which{Public: true}, true
	}
	if name, is := strings.CutPrefix(s, noteKind); is {
		name = strings.TrimSpace(name)
		return Which{Note: name}, name != ""
	}
	if id, is := notation.ReadRoom(s); is {
		return Which{Room: id}, true
	}
	return Which{}, false
}

// called is the whole name of the private memory, whose name is empty, or of a note.
func called(name string) string {
	if name == "" {
		return ThePrivate
	}
	return noteKind + name
}

// How long the private and the public memory may be, in characters, and one note or what
// is kept about one person or group. The first two are before the agent together, at every
// step.
const (
	MaxPrivate = 8_000
	MaxPublic  = 2_000
	MaxNote    = 5_000
)

const (
	maxName = 60
	// maxPage is how many characters are read at once: any note whole.
	maxPage = 5_400
)

// Result is what became of a call. The words for it are in internal/prompt.
type Result struct {
	// Say names the text that tells the agent, and what follows is what that
	// text may speak of.
	Say string
	// Refused means that nothing was done.
	Refused bool
	// Which is what it was about, as a call names it; empty for the words on who the agent
	// is, which are no memory.
	Which string
	// Size is how many characters it has, or would have had, and Max how
	// many it may have.
	Size, Max int
	// Version is which one was read.
	Version int
	// Times is how often the text to replace is in there.
	Times int
	Page  Page
	// Names are the notes there are, as a call names them.
	Names []string
	Found Found
	// Given is a date that was looked for with the weekday Wrote, though it is on Day.
	Given, Day, Wrote string
}

// Page is a part of a text, in whole lines.
type Page struct {
	Text string
	// First and Last are the lines shown, of Lines.
	First, Last, Lines int
	// Next is the line to read on from; 0 at the end.
	Next int
	// Cut means that the line is longer than a page, and this its beginning.
	Cut bool
}

// Version is the private memory, whose name is empty, or a note after one change.
// Without a text it is gone.
type Version struct {
	Name    string
	Version int
	Text    string
	// Step is the one in which the agent wrote it.
	Step int64
	At   time.Time
}

// Private returns an agent's private memory; empty when there is none.
func Private(ctx context.Context, q dbq.DBTX, agent uuid.UUID) (string, error) {
	m, err := latest(ctx, q, agent, "")
	return m.Text, err
}

// Current returns the private memory, if there ever was one, and then every note, those
// that are gone among them, by name.
func Current(ctx context.Context, q dbq.DBTX, agent uuid.UUID) ([]Version, error) {
	rows, err := dbq.New(q).CurrentMemories(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("read the memory of agent %s: %w", agent, err)
	}
	return versions(rows), nil
}

// Versions returns all there were of the private memory or of a note, the newest
// first.
func Versions(ctx context.Context, q dbq.DBTX, agent uuid.UUID, name string) ([]Version, error) {
	rows, err := dbq.New(q).MemoryVersions(ctx, dbq.MemoryVersionsParams{AgentID: agent, Name: name})
	if err != nil {
		return nil, fmt.Errorf("read the versions of %q: %w", name, err)
	}
	return versions(rows), nil
}

func versions(rows []dbq.Memory) []Version {
	out := make([]Version, len(rows))
	for i, r := range rows {
		out[i] = Version{Name: r.Name, Version: int(r.Version), Text: r.Text, Step: r.Step, At: r.CreatedAt}
	}
	return out
}

// latest is the version that holds; the zero one when there never was any.
func latest(ctx context.Context, q dbq.DBTX, agent uuid.UUID, name string) (dbq.Memory, error) {
	m, err := dbq.New(q).LatestMemory(ctx, dbq.LatestMemoryParams{AgentID: agent, Name: name})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return m, fmt.Errorf("read %q: %w", name, err)
	}
	return m, nil
}

// Change is a call to replace a part of a memory or of a note, or to add to it.
type Change struct {
	Agent uuid.UUID
	// Step is the timeline entry of the call.
	Step int64
	At   time.Time
	// Name is the note's, and empty for the private memory. Of what is about a person or a
	// group it is the id of the conversation with them, and the public memory has none.
	Name string
	// Old is what New takes the place of; empty to add a line at the end.
	Old, New string
}

// Edit makes a change of the private memory or of a note, as the next version.
func Edit(ctx context.Context, tx pgx.Tx, c Change) (Result, error) {
	name, no := named(c.Name)
	if no != nil {
		return *no, nil
	}
	was, err := latest(ctx, tx, c.Agent, name)
	if err != nil {
		return Result{}, err
	}
	res := Result{Which: called(name), Max: MaxNote}
	if name == "" {
		res.Max = MaxPrivate
	}
	text, res := replace(was.Text, scrub(c.Old), scrub(c.New), res)
	if res.Refused {
		return res, nil
	}
	if err := dbq.New(tx).InsertMemory(ctx, dbq.InsertMemoryParams{
		AgentID: c.Agent, Name: name, Version: was.Version + 1, Text: text, Step: c.Step, Now: c.At,
	}); err != nil {
		return Result{}, fmt.Errorf("write %q: %w", name, err)
	}
	return res, nil
}

// EditSelf changes a part of the words on who the agent is, or adds to them, as
// Edit does with a note. It writes nothing: internal/agents keeps them.
func EditSelf(text, old, with string, most int) (string, Result) {
	return replace(text, scrub(old), scrub(with), Result{Max: most})
}

// replace is what becomes of a text, and how to tell.
func replace(text, part, with string, res Result) (string, Result) {
	no := func(say string) (string, Result) {
		res.Say, res.Refused = say, true
		return text, res
	}
	// These are always there, and only have nothing in them.
	stays := res.Which == "" || res.Which == ThePrivate || res.Which == ThePublic
	at, times := find(text, part)
	res.Times = times
	var next string
	switch {
	case part == "" && strings.TrimSpace(with) == "":
		return no("memory_nothing")
	case part == "":
		next = text
		if next != "" && !strings.HasSuffix(next, "\n") {
			next += "\n"
		}
		next += with
	case text == "":
		return no("memory_empty")
	case times == 0:
		return no("memory_not_found")
	case times > 1:
		return no("memory_ambiguous")
	default:
		next = text[:at] + with + text[at+len(part):]
	}
	if strings.TrimSpace(next) == "" {
		next = ""
	}
	if next == text {
		return no("memory_same")
	}
	res.Size = utf8.RuneCountInString(next)
	switch {
	case res.Size > res.Max && res.Size >= utf8.RuneCountInString(text):
		return no("memory_too_long")
	case res.Size > res.Max:
		res.Say = "memory_still_too_long"
	case next == "" && !stays:
		res.Say = "memory_deleted"
	case text == "" && !stays:
		res.Say = "memory_created"
	default:
		res.Say = "memory_saved"
	}
	return next, res
}

// find returns where part is in text first, and how often. Those that overlap
// count too: any of them may be the one that was meant.
func find(text, part string) (at, times int) {
	if part == "" {
		return 0, 0
	}
	for from := 0; ; {
		i := strings.Index(text[from:], part)
		if i < 0 {
			return at, times
		}
		if times++; times == 1 {
			at = i
		}
		from += i + 1
	}
}

// Read shows the private memory or a note from a line on.
func Read(ctx context.Context, q dbq.DBTX, agent uuid.UUID, name string, start int) (Result, error) {
	name, no := named(name)
	if no != nil {
		return *no, nil
	}
	m, err := latest(ctx, q, agent, name)
	if err != nil {
		return Result{}, err
	}
	if m.Text != "" {
		return read(m.Text, int(m.Version), called(name), max(start, 1)), nil
	}
	if name == "" {
		return Result{Say: "memory_blank", Which: ThePrivate}, nil
	}
	all, err := Current(ctx, q, agent)
	if err != nil {
		return Result{}, err
	}
	res := Result{Say: "memory_no_note", Refused: true, Which: called(name)}
	for _, v := range all {
		if v.Name != "" && v.Text != "" {
			res.Names = append(res.Names, called(v.Name))
		}
	}
	return res, nil
}

func read(text string, version int, which string, start int) Result {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	res := Result{Say: "memory_page", Which: which, Version: version, Page: Page{First: start, Lines: len(lines)}}
	if start > len(lines) {
		res.Say, res.Refused = "memory_no_line", true
		return res
	}
	end, used := start-1, 0
	for end < len(lines) {
		n := utf8.RuneCountInString(lines[end]) + 1
		if end >= start && used+n > maxPage {
			break
		}
		used += n
		end++
	}
	p := &res.Page
	p.Text, p.Last = strings.Join(lines[start-1:end], "\n"), end
	if end < len(lines) {
		p.Next = end + 1
	}
	if r := []rune(p.Text); len(r) > maxPage { // then it is one line alone
		p.Text, p.Cut = string(r[:maxPage]), true
	}
	return res
}

// named is a name as notes are kept under.
func named(name string) (string, *Result) {
	name = strings.TrimSpace(scrub(name))
	if strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) }) {
		return "", &Result{Say: "memory_name_lines", Refused: true}
	}
	if n := utf8.RuneCountInString(name); n > maxName {
		return "", &Result{Say: "memory_name_long", Refused: true, Size: n, Max: maxName}
	}
	return name, nil
}

// scrub leaves out what Postgres cannot keep.
func scrub(s string) string { return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "") }
