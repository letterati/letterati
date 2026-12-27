package im_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/letterati/letterati/internal/im"
)

func TestSplit(t *testing.T) {
	const emoji = `<emoji id="5368324170671202286">👍</emoji>`
	runes := func(max int) im.Limits { return im.Limits{Text: max, Size: utf8.RuneCountInString} }
	for name, c := range map[string]struct {
		text string
		l    im.Limits
		want []string
	}{
		"short":                   {"one\n\ntwo", runes(20), []string{"one\n\ntwo"}},
		"between paragraphs":      {"one\ntwo\n\nthree\nfour", runes(16), []string{"one\ntwo", "three\nfour"}},
		"between lines":           {"one two\nthree four\nfive", runes(20), []string{"one two\nthree four", "five"}},
		"between words":           {"one two three four", runes(10), []string{"one two", "three four"}},
		"within a word":           {"abcdefghij", runes(4), []string{"abcd", "efgh", "ij"}},
		"not within an accent":    {"abce\u0301fg", runes(4), []string{"abc", "e\u0301fg"}},
		"not within an emoji":     {"ab👩\u200d🚀cd", runes(4), []string{"ab", "👩\u200d🚀c", "d"}},
		"not within a flag":       {"a🇫🇷🇯🇵", runes(4), []string{"a🇫🇷", "🇯🇵"}},
		"not within a custom one": {"ab " + emoji + " cd", runes(43), []string{"ab", emoji, "cd"}},
		"nor at a blank in it":    {"ab" + emoji + "cdefgh", runes(43), []string{"ab" + emoji, "cdefgh"}},
		"much space":              {"a" + strings.Repeat(" ", 20) + "b", runes(4), []string{"a", "  b"}},
		"in bytes":                {"一二三四", im.Limits{Text: 7, Size: func(s string) int { return len(s) }}, []string{"一二", "三四"}},
		"code stays in one":       {"text\n```go\na\nb\n```", runes(17), []string{"text", "```go\na\nb\n```"}},
		"code is closed":          {"```go\naaaa\nbbbb\ncccc\n```\nend", runes(20), []string{"```go\naaaa\nbbbb\n```", "```go\ncccc\n```\nend"}},
		"a blank line in code":    {"```\naaaa\n\nbbbb\ncccc\n```", runes(17), []string{"```\naaaa\n\n```", "```\nbbbb\ncccc\n```"}},
		"a long line of code":     {"```\naaaaaaaaaa\n```", runes(14), []string{"```\naaaaaa\n```", "```\naaaa\n```"}},
		"a fence longer than it":  {"````\n```\naaaa\nbbbb\n````", runes(18), []string{"````\n```\naaaa\n````", "````\nbbbb\n````"}},
	} {
		got := im.Split(c.text, c.l)
		if strings.Join(got, "¶") != strings.Join(c.want, "¶") {
			t.Errorf("%s: %q, not %q", name, got, c.want)
		}
		for _, part := range got {
			if c.l.Size(part) > c.l.Text {
				t.Errorf("%s: %q is too long", name, part)
			}
		}
	}
}

func FuzzSplit(f *testing.F) {
	f.Add("one\n\n```go\ntwo\n\nthree\n```\n~~~\n", 12)
	f.Fuzz(func(t *testing.T, text string, max int) {
		if !utf8.ValidString(text) || len(text) > 2_000 {
			return
		}
		l := im.Limits{Text: 120 + max&63, Size: utf8.RuneCountInString}
		var all []rune
		for _, part := range im.Split(text, l) {
			if l.Size(part) > l.Text {
				t.Fatalf("%q is too long", part)
			}
			all = append(all, []rune(part)...)
		}
		// Nothing is lost but the space where it is cut.
		kept := strings.Map(func(r rune) rune {
			if strings.ContainsRune("`~ \t\n", r) {
				return -1
			}
			return r
		}, string(all))
		for _, word := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("`~ \t\n", r) }) {
			if !strings.Contains(kept, word) {
				t.Fatalf("%q is lost", word)
			}
		}
	})
}
