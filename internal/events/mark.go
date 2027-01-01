package events

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Mark is a part of the user's own words that stands for something, such as the name of an
// agent after an @. In the database it is a tag around these words, which are as the user typed
// them, and nowhere else: whoever reads a message has the words without any, and where the marks
// are beside that. So nobody has to think of taking them out.
type Mark struct {
	// Start and End are where it is in the text, in characters.
	Start, End int
	// Member is whom it names, one of those the message is for; Nil for everybody.
	Member uuid.UUID
}

// everybody stands for the id of a member in a tag that names all.
const everybody = "all"

var mentionTag = regexp.MustCompile(`<mention id="(` + everybody + `|[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})">([^<>\n]*)</mention>`)

// named is whom a tag names in a message that is for these, or for all. Any other tag is
// nothing but what somebody typed.
func named(id string, to []uuid.UUID, all bool) (uuid.UUID, bool) {
	if id == everybody {
		return uuid.Nil, all
	}
	one, err := uuid.Parse(id)
	return one, err == nil && slices.Contains(to, one)
}

// Words is a text as it is kept of a message that is for these, or for all, without its tags,
// and where they were. What only looks like one stays as it is.
func Words(kept string, to []uuid.UUID, all bool) (string, []Mark) {
	var b strings.Builder
	var marks []Mark
	at, length := 0, 0
	for _, m := range mentionTag.FindAllStringSubmatchIndex(kept, -1) {
		member, ok := named(kept[m[2]:m[3]], to, all)
		if !ok {
			continue
		}
		before, words := kept[at:m[0]], kept[m[4]:m[5]]
		start := length + utf8.RuneCountInString(before)
		length = start + utf8.RuneCountInString(words)
		marks, at = append(marks, Mark{start, length, member}), m[1]
		b.WriteString(before)
		b.WriteString(words)
	}
	if at == 0 {
		return kept, nil
	}
	b.WriteString(kept[at:])
	return b.String(), marks
}

// tagged is the text with a tag around each mark, and the opposite of Words. A mark that is for
// nobody the message is for is left out. What somebody typed that would count as a tag, with the
// very id of somebody the message is for, is broken up as Untagged does.
func (m Message) tagged() string {
	typed := func(part string) string {
		return mentionTag.ReplaceAllStringFunc(part, func(tag string) string {
			if _, ok := named(mentionTag.FindStringSubmatch(tag)[1], m.To, m.All); ok {
				return "< " + tag[1:]
			}
			return tag
		})
	}
	if len(m.Marks) == 0 {
		return typed(m.Text)
	}
	text, at := []rune(m.Text), 0
	var b strings.Builder
	for _, one := range slices.SortedFunc(slices.Values(m.Marks), func(a, b Mark) int { return a.Start - b.Start }) {
		id := everybody
		if one.Member != uuid.Nil {
			id = one.Member.String()
		}
		if _, ok := named(id, m.To, m.All); !ok || one.Start < at || one.End <= one.Start || one.End > len(text) {
			continue
		}
		words := string(text[one.Start:one.End])
		if strings.ContainsAny(words, "<>\n") {
			continue
		}
		b.WriteString(typed(string(text[at:one.Start])))
		fmt.Fprintf(&b, `<mention id="%s">%s</mention>`, id, words)
		at = one.End
	}
	b.WriteString(typed(string(text[at:])))
	return b.String()
}

// unmarked is a message as JSON has it.
type unmarked Message

// MarshalJSON writes the marks into the text.
func (m Message) MarshalJSON() ([]byte, error) {
	m.Text = m.tagged()
	return json.Marshal(unmarked(m))
}

// UnmarshalJSON takes them out again.
func (m *Message) UnmarshalJSON(raw []byte) error {
	if err := json.Unmarshal(raw, (*unmarked)(m)); err != nil {
		return err
	}
	m.Text, m.Marks = Words(m.Text, m.To, m.All)
	return nil
}
