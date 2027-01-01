package events

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Mark is a part of the user's own words that stands for something: the name of an agent after
// an @, or a line of a file. In the database it is a tag around these words, which are as the
// user typed them, and nowhere else: whoever reads a message has the words without any, and
// where the marks are beside that. So nobody has to think of taking them out.
type Mark struct {
	// Start and End are where it is in the text, in characters.
	Start, End int
	// File is the file it stands for, if it stands for one.
	File *Place
	// Member is whom it names otherwise, one of those the message is for; Nil for everybody.
	Member uuid.UUID
}

// Place is a file where a coding agent works, or a line of it, as the user saw it.
type Place struct {
	// Path is from the directory of the coding agent if the file is below it, or else absolute.
	Path string `json:"path"`
	// Line is 0 for all of the file.
	Line int `json:"line,omitempty"`
	// Removed says that the line was in the file before it was changed, and that Line counts
	// there.
	Removed bool `json:"removed,omitempty"`
}

// stands reports whether these words can stand for the file, which nobody has to look up then:
// what they say is where it leads.
func (p Place) stands(words string) bool {
	where := p.Path
	if p.Line != 0 {
		where += ":" + strconv.Itoa(p.Line)
	}
	return p.Path != "" && p.Line >= 0 && (words == where || words == "@"+where)
}

// everybody stands for the id of a member in a tag that names all.
const everybody = "all"

// tags are those of a member, by its id, and of a file, by its number in the list of the message.
var tags = regexp.MustCompile(`<mention id="(` + everybody + `|[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})">([^<>\n]*)</mention>|<file id="([1-9][0-9]{0,5})">([^<>\n]*)</file>`)

// marked is the text of a message while it is written or read: whom that is for and the files
// in it say which tags count. Any other is nothing but what somebody typed.
type marked struct {
	to     []uuid.UUID
	all    bool
	places []Place
}

// tag is what a tag that was found stands for, and the words in it.
func (m marked) tag(found []string) (mark Mark, words string, ok bool) {
	if found[3] != "" {
		n, err := strconv.Atoi(found[3])
		if err != nil || n > len(m.places) || !m.places[n-1].stands(found[4]) {
			return Mark{}, "", false
		}
		file := m.places[n-1]
		return Mark{File: &file}, found[4], true
	}
	if found[1] == everybody {
		return Mark{}, found[2], m.all
	}
	id, err := uuid.Parse(found[1])
	return Mark{Member: id}, found[2], err == nil && m.names(id)
}

func (m marked) names(member uuid.UUID) bool {
	if member == uuid.Nil {
		return m.all
	}
	return slices.Contains(m.to, member)
}

// read is a text as it is kept without its tags, and where they were. What only looks like one
// stays as it is.
func (m marked) read(kept string) (string, []Mark) {
	var b strings.Builder
	var marks []Mark
	at, length := 0, 0
	for _, i := range tags.FindAllStringSubmatchIndex(kept, -1) {
		mark, words, ok := m.tag(tags.FindStringSubmatch(kept[i[0]:i[1]]))
		if !ok {
			continue
		}
		before := kept[at:i[0]]
		mark.Start = length + utf8.RuneCountInString(before)
		mark.End = mark.Start + utf8.RuneCountInString(words)
		marks, at, length = append(marks, mark), i[1], mark.End
		b.WriteString(before)
		b.WriteString(words)
	}
	if at == 0 {
		return kept, nil
	}
	b.WriteString(kept[at:])
	return b.String(), marks
}

// written is a text with a tag around each mark, and the opposite of read, and has the files of
// these in places. A mark that is for nobody the message is for is left out, and so is one whose
// words say another file than it does. What somebody typed that would count as a tag, with the
// very id of somebody the message is for, is broken up as Untagged does.
func (m *marked) written(typed string, marks []Mark) string {
	type part struct{ before, tag string }
	var parts []part
	text, at := []rune(typed), 0
	for _, one := range slices.SortedFunc(slices.Values(marks), func(a, b Mark) int { return a.Start - b.Start }) {
		if one.Start < at || one.End <= one.Start || one.End > len(text) {
			continue
		}
		words := string(text[one.Start:one.End])
		if strings.ContainsAny(words, "<>\n") {
			continue
		}
		var tag string
		switch {
		case one.File != nil && one.File.stands(words):
			n := slices.Index(m.places, *one.File)
			if n < 0 {
				n, m.places = len(m.places), append(m.places, *one.File)
			}
			tag = fmt.Sprintf(`<file id="%d">%s</file>`, n+1, words)
		case one.File == nil && m.names(one.Member):
			id := everybody
			if one.Member != uuid.Nil {
				id = one.Member.String()
			}
			tag = fmt.Sprintf(`<mention id="%s">%s</mention>`, id, words)
		default:
			continue
		}
		parts, at = append(parts, part{string(text[at:one.Start]), tag}), one.End
	}
	// Only now it is known which files there are.
	broken := func(typed string) string {
		return tags.ReplaceAllStringFunc(typed, func(tag string) string {
			if _, _, ok := m.tag(tags.FindStringSubmatch(tag)); ok {
				return "< " + tag[1:]
			}
			return tag
		})
	}
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(broken(p.before))
		b.WriteString(p.tag)
	}
	b.WriteString(broken(string(text[at:])))
	return b.String()
}

// unmarked is a message as JSON has it, but for the files that its marks stand for.
type unmarked Message

// MarshalJSON writes the marks into the text, and the files that they stand for beside it.
func (m Message) MarshalJSON() ([]byte, error) {
	text := marked{to: m.To, all: m.All}
	m.Text = text.written(m.Text, m.Marks)
	return json.Marshal(struct {
		unmarked
		Places []Place `json:"places,omitempty"`
	}{unmarked(m), text.places})
}

// UnmarshalJSON takes them out again.
func (m *Message) UnmarshalJSON(raw []byte) error {
	kept := struct {
		*unmarked
		Places []Place `json:"places"`
	}{unmarked: (*unmarked)(m)}
	if err := json.Unmarshal(raw, &kept); err != nil {
		return err
	}
	m.Text, m.Marks = marked{m.To, m.All, kept.Places}.read(m.Text)
	return nil
}
