package events_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/events"
)

// What somebody typed is what everybody reads. Only whom a message is for is named in it, and
// a file is only where its words say.
func TestMarksAreKeptAsTagsAndTakenOutAgain(t *testing.T) {
	ada, bea := uuid.New(), uuid.New()
	tag := func(id, words string) string { return `<mention id="` + id + `">` + words + `</mention>` }
	mark := func(start, end int, who uuid.UUID) events.Mark {
		return events.Mark{Start: start, End: end, Member: who}
	}
	in := func(start, end int, path string, line int) events.Mark {
		return events.Mark{Start: start, End: end, File: &events.Place{Path: path, Line: line}}
	}
	for name, c := range map[string]struct {
		text     string
		to       []uuid.UUID
		all      bool
		marks    []events.Mark
		kept     string
		read     string // like text when empty
		standing []events.Mark
	}{
		"names":             {text: "问问 @Ada，@Bea 👋", to: []uuid.UUID{ada, bea}, marks: []events.Mark{mark(8, 12, bea), mark(3, 7, ada)}, kept: "问问 " + tag(ada.String(), "@Ada") + "，" + tag(bea.String(), "@Bea") + " 👋", standing: []events.Mark{mark(3, 7, ada), mark(8, 12, bea)}},
		"everybody":         {text: "@everyone, and @Ada", all: true, marks: []events.Mark{mark(0, 9, uuid.Nil), mark(15, 19, ada)}, kept: tag("all", "@everyone") + ", and @Ada", standing: []events.Mark{mark(0, 9, uuid.Nil)}},
		"for somebody else": {text: "@Ada @all", to: []uuid.UUID{bea}, marks: []events.Mark{mark(0, 4, ada), mark(5, 9, uuid.Nil)}, kept: "@Ada @all"},
		"nowhere":           {text: "@Ada", to: []uuid.UUID{ada}, marks: []events.Mark{mark(-1, 2, ada), mark(3, 9, ada), mark(2, 2, ada)}, kept: "@Ada"},
		"over each other":   {text: "@Ada", to: []uuid.UUID{ada, bea}, marks: []events.Mark{mark(0, 4, ada), mark(2, 4, bea)}, kept: tag(ada.String(), "@Ada"), standing: []events.Mark{mark(0, 4, ada)}},
		"pasted":            {text: `<mention id="7">x</mention>` + tag(bea.String(), "@Bea") + tag("all", "@all"), to: []uuid.UUID{ada}, kept: `<mention id="7">x</mention>` + tag(bea.String(), "@Bea") + tag("all", "@all")},
		"passing for one":   {text: "a" + tag(ada.String(), "@Bea"), to: []uuid.UUID{ada}, kept: "a< " + tag(ada.String(), "@Bea")[1:], read: "a< " + tag(ada.String(), "@Bea")[1:]},
		"files":             {text: "> a b.go:3\n> a b.go:3\n@c", marks: []events.Mark{in(22, 24, "c", 0), in(2, 10, "a b.go", 3), in(13, 21, "a b.go", 3)}, kept: "> <file id=\"1\">a b.go:3</file>\n> <file id=\"1\">a b.go:3</file>\n<file id=\"2\">@c</file>", standing: []events.Mark{in(2, 10, "a b.go", 3), in(13, 21, "a b.go", 3), in(22, 24, "c", 0)}},
		"another file":      {text: "a.go:3 a.go b", marks: []events.Mark{in(0, 6, "a.go", 4), in(7, 11, "a.go", 3), in(12, 13, "", 0)}, kept: "a.go:3 a.go b"},
		"a file passing":    {text: `<file id="1">a</file> a <file id="1">b</file><file id="2">a</file>`, marks: []events.Mark{in(22, 23, "a", 0)}, kept: `< file id="1">a</file> <file id="1">a</file> <file id="1">b</file><file id="2">a</file>`, read: `< file id="1">a</file> a <file id="1">b</file><file id="2">a</file>`, standing: []events.Mark{in(23, 24, "a", 0)}},
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := json.Marshal(events.Message{Text: c.text, To: c.to, All: c.all, Marks: c.marks})
			if err != nil {
				t.Fatal(err)
			}
			var kept struct{ Text string }
			var read events.Message
			if err := json.Unmarshal(raw, &kept); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &read); err != nil {
				t.Fatal(err)
			}
			if kept.Text != c.kept {
				t.Errorf("it is kept as %q, not %q", kept.Text, c.kept)
			}
			if c.read == "" {
				c.read = c.text
			}
			if read.Text != c.read || !reflect.DeepEqual(read.Marks, c.standing) {
				t.Errorf("it is read as %q with %v, not %q with %v", read.Text, read.Marks, c.read, c.standing)
			}
			again, err := json.Marshal(read)
			if err != nil || string(again) != string(raw) {
				t.Errorf("written again it is %s, not %s: %v", again, raw, err)
			}
		})
	}
}
