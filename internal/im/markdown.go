package im

import (
	"regexp"
	"strings"
)

var (
	// special begins a line that Markdown does not take for more of the one
	// before it: a list, a quotation, a heading, a table or a block of code.
	special = regexp.MustCompile("^\\s*([-*+] |[0-9]+[.)] |>|#{1,6} |\\||```|~~~)")
	// under is the line below the head of a table.
	under = regexp.MustCompile(`^[\s|:-]*-[\s|:-]*$`)
)

// Paragraphs is Markdown for a platform where a single line break is no more than
// a space. Whoever writes in a chat means it, so it becomes a new paragraph. A
// picture would be fetched and sent, and somebody named in Lark's way be called:
// both are only words here.
func Paragraphs(text string) string {
	lines := strings.Split(text, "\n")
	var out strings.Builder
	fence, table := "", false
	for i, l := range lines {
		if i > 0 {
			out.WriteByte('\n')
			before := lines[i-1]
			switch {
			case fence != "", l == "", strings.TrimSpace(before) == "", table && strings.Contains(l, "|"):
			case strings.Contains(l, "|") && under.MatchString(l):
			case special.MatchString(before) && (special.MatchString(l) || strings.HasPrefix(l, "  ")):
			default:
				out.WriteByte('\n')
			}
		}
		if mark := strings.TrimSpace(l); fence != "" {
			if strings.HasPrefix(mark, fence) && strings.Trim(mark, fence[:1]) == "" {
				fence = ""
			}
		} else if strings.HasPrefix(mark, "```") || strings.HasPrefix(mark, "~~~") {
			if n := len(mark) - len(strings.TrimLeft(mark, mark[:1])); !strings.Contains(mark[n:], "`") {
				fence = mark[:n]
			}
		} else {
			l = strings.NewReplacer("![", `!\[`, "<at user_id", `\<at user_id`).Replace(l)
		}
		table = strings.Contains(l, "|") && (table || under.MatchString(l))
		out.WriteString(l)
	}
	return out.String()
}
