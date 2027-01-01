package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/notation"
)

const (
	// maxHits is how many entries that match are shown, and reach how many
	// before and after each.
	maxHits = 10
	reach   = 2
	// maxListed is how many entries of a time range are shown, which have
	// none around them.
	maxListed = 40
	// maxFound is about how many characters a result has, and lead how many
	// of them stand before each entry.
	maxFound = 5_600
	lead     = 40
	// CodeHits and CodeListed are what these two are for a program. It is given more, since
	// that goes into its memory and not before the agent; codeFound is about how many
	// characters.
	CodeHits   = 100
	CodeListed = 400
	codeFound  = 200_000
)

// clips are how much is shown of an entry that was looked for, and of one
// around it: the first with which everything fits.
var clips = []struct{ hit, around int }{{4_000, 300}, {1_200, 300}, {400, 200}}

// codeClips are what clips are for a program: a message is hardly ever longer.
var codeClips = []struct{ hit, around int }{{20_000, 0}}

// Search is a call to look something up.
type Search struct {
	Agent uuid.UUID
	// Context is the one the agent sees now. What it shows needs no finding.
	Context uuid.UUID
	// Words are what to look for, with spaces in between. From and To are
	// days or minutes in Zone. Without words, all that was said then is
	// listed.
	Words, From, To string
	Zone            string
	// Only is the member of whose conversation alone it is; Nil for all there are.
	Only uuid.UUID
	// Here is the conversation the agent is in: only the messages of that one have their
	// numbers with them.
	Here uuid.UUID
	// Code says that a program asks. It is given the hits alone, and those too that the
	// context shows, which it cannot see.
	Code bool
}

// Found is what a search found.
type Found struct {
	// Total is how many entries match, Shown how many of them are in Entries,
	// and InSight how many more match that the context shows already.
	Total, Shown, InSight int
	// Zone is the one the times are in.
	Zone string
	// ByTime means that no words were looked for.
	ByTime bool
	// Gaps and Cut say whether any entry has one, or is, and Rooms whether any
	// is from a room.
	Gaps, Cut, Rooms bool
	Entries          []Past
}

// Past is something that was said, or a summary.
type Past struct {
	// Kind is the timeline's.
	Kind string
	At   time.Time
	Text string
	// Number is that of a message in the conversation the agent is in, by which it can
	// reply to it; 0 for all else.
	Number int64
	// Edited says that this is what somebody changed message Number to at that time.
	Edited bool
	// Files are what came along with it, and Named those that were not fetched.
	Files []events.File
	Named []events.NamedFile
	// ForwardedFrom is where it was first, when it was only passed on.
	ForwardedFrom *events.Origin
	// By is the person who said it; Nil for a summary. ByExternal means that it is who the
	// private chat is with, and Whisper that they do not see it.
	By                  uuid.UUID
	ByExternal, Whisper bool
	// Called is what somebody from outside is called who said it in a group. They chose it.
	Called string
	// Room is what the room is called it was said in, or that a summary is of;
	// empty for the main conversation. With Private it is who a private chat is with, and
	// with Group what a group is called.
	Room           string
	Private, Group bool
	// In is the conversation it was said in; Nil for the main one, and where only one is
	// searched.
	In uuid.UUID
	// Passed means that the agent told itself this, in its main conversation
	// when ToMain is set and in the room when it is not.
	Passed, ToMain bool
	// Hit marks what was looked for, among what is around it.
	Hit bool
	// Gap means that something is left out before it.
	Gap bool

	seq int64
	// nth is its place in the conversation of member.
	member uuid.UUID
	nth    int64
	// near are the hits it is shown for.
	near []int64
}

// Past finds what was said to the agent, what it said, and its summaries.
func (s Search) Past(ctx context.Context, q dbq.DBTX) (Result, error) {
	no := func(say string) (Result, error) { return Result{Say: say, Refused: true}, nil }
	zone, err := time.LoadLocation(s.Zone)
	if err != nil {
		zone = time.UTC
	}
	words := keywords(s.Words)
	from, _, err := moment(s.From, zone)
	_, until, errTo := moment(s.To, zone)
	if err == nil {
		err = errTo
	}
	if wrong, ok := errors.AsType[*notation.WeekdayError](err); ok {
		res := Result{Say: "search_weekday", Refused: true, Given: wrong.Date}
		res.Day, res.Wrote = wrong.Days()
		return res, nil
	}
	switch {
	case err != nil:
		return no("search_time")
	case len(words) == 0 && from == nil && until == nil:
		return no("search_nothing")
	case from != nil && until != nil && !from.Before(*until):
		return no("search_backwards")
	}

	var only *uuid.UUID
	if s.Only != uuid.Nil {
		only = &s.Only
	}
	find := dbq.SearchPastParams{AgentID: s.Agent, MemberID: only, ContextID: s.Context, Patterns: make([]string, len(words)), Since: from, Until: until, Most: maxHits}
	for i, w := range words {
		find.Patterns[i] = "%" + likeEscaper.Replace(w) + "%"
	}
	around := int64(reach)
	if len(words) == 0 {
		find.Most, around = maxListed, 0
	}
	if s.Code {
		if find.Most, around, find.ContextID = CodeHits, 0, uuid.Nil; len(words) == 0 {
			find.Most = CodeListed
		}
	}
	rows, err := dbq.New(q).SearchPast(ctx, find)
	if err != nil {
		return Result{}, fmt.Errorf("search the past: %w", err)
	}
	if len(rows) == 0 {
		return Result{Say: "search_none"}, nil
	}
	f := Found{Total: int(rows[0].Total), InSight: int(rows[0].TotalShown), Zone: zone.String(), ByTime: len(words) == 0}
	var hits []int64
	for _, r := range rows {
		if !r.Shown {
			hits = append(hits, r.Seq)
		}
	}
	if len(hits) == 0 {
		return Result{Say: "search_in_sight", Found: f}, nil
	}
	near, err := dbq.New(q).PastAround(ctx, dbq.PastAroundParams{AgentID: s.Agent, Seqs: hits, Reach: around})
	if err != nil {
		return Result{}, fmt.Errorf("read what was found: %w", err)
	}
	var all []Past
	for _, r := range near { // one that is near several hits comes once for each
		if n := len(all); n > 0 && all[n-1].seq == r.Seq {
			all[n-1].near = append(all[n-1].near, r.Hit)
			continue
		}
		e := Past{
			Kind: r.Kind, At: r.Happened, Text: lineBreaks.Replace(strings.TrimSpace(r.Words)), Passed: r.Passed, ToMain: r.ToMain, ByExternal: r.ByExternal, Whisper: r.Whisper, Called: r.Called, Edited: r.Edited,
			seq: r.Seq, member: r.MemberID, nth: r.Nth, near: []int64{r.Hit},
		}
		var emoji []events.File
		var message *events.Message // has the words without the tags of their marks
		if err := errors.Join(json.Unmarshal(r.Files, &e.Files), json.Unmarshal(r.Emoji, &emoji), json.Unmarshal(r.Message, &message), json.Unmarshal(r.Named, &e.Named), json.Unmarshal(r.ForwardedFrom, &e.ForwardedFrom)); err != nil {
			return Result{}, fmt.Errorf("read what was found: %w", err)
		}
		if message != nil {
			e.Text = lineBreaks.Replace(strings.TrimSpace(message.Text))
		}
		e.Text = events.WithoutTags(e.Text, emoji)
		if r.ConversationID == s.Here {
			e.Number = r.Number
		}
		if r.Author != nil {
			e.By = *r.Author
		}
		if !r.Main && only == nil { // where only one is searched, there is nothing to tell apart
			e.Room, e.Private, e.Group, e.In = r.Topic, r.Outside == events.OutsidePrivate, r.Outside == events.OutsideGroup, r.ConversationID
		}
		f.Rooms = f.Rooms || e.Room != ""
		all = append(all, e)
	}
	if s.Code {
		return Result{Say: "search_found", Found: f.fit(all, hits, words, codeFound, codeClips)}, nil
	}
	f = f.fit(all, hits, words, maxFound, clips)
	for i := range f.Entries { // so that no line of it looks like another entry
		f.Entries[i].Text = strings.ReplaceAll(f.Entries[i].Text, "\n", "\n  ")
	}
	return Result{Say: "search_found", Found: f}, nil
}

// fit shows as many of the hits, the best first, as there is room for in so many characters.
func (f Found) fit(all []Past, hits []int64, words []string, most int, clips []struct{ hit, around int }) Found {
	for n := len(hits); ; n-- {
		for i, c := range clips {
			next, size := f.show(all, hits[:n], words, c.hit, c.around)
			if size <= most || n == 1 && i == len(clips)-1 {
				return next
			}
		}
	}
}

// show returns the entries for these hits, and about how long that is.
func (f Found) show(all []Past, hits []int64, words []string, maxHit, maxAround int) (Found, int) {
	f.Shown, f.Entries = len(hits), nil
	size, last := 0, map[uuid.UUID]int64{} // what is said in several places at once is told in one order
	for _, e := range all {
		if !slices.ContainsFunc(e.near, func(h int64) bool { return slices.Contains(hits, h) }) {
			continue
		}
		most := maxAround
		if slices.Contains(hits, e.seq) {
			most, e.Hit = maxHit, !f.ByTime
		}
		var cut bool
		e.Text, cut = excerpt(e.Text, words, most)
		e.Gap = size > 0 && e.nth > last[e.member]+1
		f.Gaps, f.Cut = f.Gaps || e.Gap, f.Cut || cut
		last[e.member] = e.nth
		size += lead*(1+len(e.Files)+len(e.Named)) + utf8.RuneCountInString(e.Room) + utf8.RuneCountInString(e.Text)
		f.Entries = append(f.Entries, e)
	}
	return f, size
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// keywords are the words to look for, each once, whatever its case.
func keywords(s string) []string {
	var out []string
	for _, w := range strings.Fields(scrub(s)) {
		if !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, w) }) {
			out = append(out, w)
		}
	}
	return out
}

// lineBreaks makes everything that may read as the end of a line one.
var lineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")

// moment is the day or the minute that s names, from its beginning to the
// beginning of the next; nil when s is blank, and an error when it is neither. It is one in
// zone, unless another is written after it, as programs do.
func moment(s string, zone *time.Location) (from, until *time.Time, err error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil, nil
	}
	s, in := notation.CutZone(s)
	t, clock, err := notation.ReadTime(s)
	if err != nil {
		return nil, nil, err
	}
	if in != "" {
		if zone, _, err = notation.Zone(in); err != nil {
			return nil, nil, notation.ErrTime
		}
	}
	at := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, zone)
	next := at.Add(time.Minute)
	if !clock {
		next = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, zone)
	}
	return &at, &next, nil
}

// excerpt is at most n characters of a text, around the first of the words in
// it, and whether that is less than all.
func excerpt(text string, words []string, n int) (string, bool) {
	r := []rune(text)
	if len(r) <= n {
		return text, false
	}
	low, at := lower(r), -1
	for _, w := range words {
		if i := index(low, lower([]rune(w))); i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	from := max(0, min(at-n/3, len(r)-n))
	out := string(r[from : from+n])
	if from > 0 {
		out = "…" + out
	}
	if from+n < len(r) {
		out += "…"
	}
	return out, true
}

func index(in, what []rune) int {
	for i := 0; i+len(what) <= len(in); i++ {
		if slices.Equal(in[i:i+len(what)], what) {
			return i
		}
	}
	return -1
}

// lower keeps every character in its place, which strings.ToLower does not.
func lower(r []rune) []rune {
	out := make([]rune, len(r))
	for i, c := range r {
		out[i] = unicode.ToLower(c)
	}
	return out
}
