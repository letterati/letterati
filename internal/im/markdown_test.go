package im

import "testing"

func TestParagraphs(t *testing.T) {
	for in, want := range map[string]string{
		"one\ntwo\n\nthree":                  "one\n\ntwo\n\nthree",
		"Two things:\n- a\n- b\n  more\nSo.": "Two things:\n\n- a\n- b\n  more\n\nSo.",
		"```go\na\nb\n```\nend":              "```go\na\nb\n```\n\nend",
		"~~~\n```\na\n~~~\nb\nc":             "~~~\n```\na\n~~~\n\nb\n\nc",
		"| a | b |\n|---|---|\n| 1 | 2 |":    "| a | b |\n|---|---|\n| 1 | 2 |",
		"so:\na | b\n--- | ---\n1 | 2\nend":  "so:\n\na | b\n--- | ---\n1 | 2\n\nend",
		"text\n---\nmore":                    "text\n\n---\n\nmore",
		"> a\n> b\nc":                        "> a\n> b\n\nc",
		"# a\nb":                             "# a\n\nb",
		"![x](https://example.org/x.png)":    `!\[x](https://example.org/x.png)`,
		"<at user_id=\"all\"></at>\n```\n<at user_id=\"all\"></at>\n```": "\\<at user_id=\"all\"></at>\n\n```\n<at user_id=\"all\"></at>\n```",
	} {
		if got := Paragraphs(in); got != want {
			t.Errorf("%q becomes %q, not %q", in, got, want)
		}
	}
}
