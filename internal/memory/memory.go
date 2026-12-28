// Package memory is what an agent can still know once the words are out of
// its sight: a list that every context begins with, documents the list points
// to, notes on each person it has a private chat with (notes.go), and the search
// of what was said before. The agent keeps the list, the documents and the notes
// itself. The core never sorts or shortens them.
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
)

// How long the list and one document may be, in characters.
const (
	MaxList     = 10_000
	MaxDocument = 5_000
)

const (
	maxName = 60
	// maxPage is how many characters are read at once: any document whole.
	maxPage = 5_400
)

// Result is what became of a call. The words for it are in internal/prompt.
type Result struct {
	// Say names the text that tells the agent, and what follows is what that
	// text may speak of.
	Say string
	// Refused means that nothing was done.
	Refused bool
	// Name is the document's; empty for the list. Self says that it was neither
	// of these, but the words on who the agent is.
	Name string
	Self bool
	// About is who the notes are about that it was, and is empty for everything else.
	About string
	// Size is how many characters it has, or would have had, and Max how
	// many it may have.
	Size, Max int
	// Times is how often the text to replace is in there.
	Times int
	Page  Page
	// Names are the documents there are.
	Names []string
	Found Found
	// Given is a date that was looked for with another weekday than Day, on which it is.
	Given, Day string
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

// Version is the list, whose name is empty, or a document after one change.
// Without a text it is gone.
type Version struct {
	Name    string
	Version int
	Text    string
	At      time.Time
}

// List returns an agent's list; empty when there is none.
func List(ctx context.Context, q dbq.DBTX, agent uuid.UUID) (string, error) {
	m, err := latest(ctx, q, agent, "")
	return m.Text, err
}

// Current returns the list, if there ever was one, and then every document,
// those that are gone among them, by name.
func Current(ctx context.Context, q dbq.DBTX, agent uuid.UUID) ([]Version, error) {
	rows, err := dbq.New(q).CurrentMemories(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("read the memory of agent %s: %w", agent, err)
	}
	return versions(rows), nil
}

// Versions returns all there were of the list or of a document, the newest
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
		out[i] = Version{Name: r.Name, Version: int(r.Version), Text: r.Text, At: r.CreatedAt}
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

// Change is a call to replace a part of the list or of a document, or to add
// to it.
type Change struct {
	Agent uuid.UUID
	// Step is the timeline entry of the call.
	Step int64
	At   time.Time
	Name string
	// Old is what New takes the place of; empty to add a line at the end.
	Old, New string
}

// Edit makes a change, as the next version.
func Edit(ctx context.Context, tx pgx.Tx, c Change) (Result, error) {
	name, no := named(c.Name)
	if no != nil {
		return *no, nil
	}
	was, err := latest(ctx, tx, c.Agent, name)
	if err != nil {
		return Result{}, err
	}
	res := Result{Name: name, Max: MaxDocument}
	if name == "" {
		res.Max = MaxList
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
// Edit does with a document. It writes nothing: internal/agents keeps them.
func EditSelf(text, old, with string, most int) (string, Result) {
	return replace(text, scrub(old), scrub(with), Result{Self: true, Max: most})
}

// replace is what becomes of a text, and how to tell.
func replace(text, part, with string, res Result) (string, Result) {
	no := func(say string) (string, Result) {
		res.Say, res.Refused = say, true
		return text, res
	}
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
	case next == "" && (res.Name != "" || res.About != ""):
		res.Say = "memory_deleted"
	case text == "" && (res.Name != "" || res.About != ""):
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

// Read shows the list or a document from a line on.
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
		return read(m.Text, name, max(start, 1)), nil
	}
	if name == "" {
		return Result{Say: "memory_list_empty"}, nil
	}
	all, err := Current(ctx, q, agent)
	if err != nil {
		return Result{}, err
	}
	res := Result{Say: "memory_no_document", Refused: true, Name: name}
	for _, v := range all {
		if v.Name != "" && v.Text != "" {
			res.Names = append(res.Names, v.Name)
		}
	}
	return res, nil
}

func read(text, name string, start int) Result {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	res := Result{Say: "memory_page", Name: name, Page: Page{First: start, Lines: len(lines)}}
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

// named is a name as documents are kept under.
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
