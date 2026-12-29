package events

import (
	"regexp"
	"strings"
)

// An agent quotes a message by its id, before what it says about it.
var (
	quoteTag  = regexp.MustCompile(`<quote>([^<>]*)</quote>`)
	quoteLike = regexp.MustCompile(`</?quote\b`)
)

// Quoting is a part of what an agent wrote: what it says, below the message that it quotes,
// by the id that it wrote; empty when it quotes none.
type Quoting struct{ Of, Text string }

// Quotes divides a text before each quote in it, since a message has what it quotes above it
// and nowhere else. What stands in code is as it is written. ok is false when something else
// is meant as a quote and is none.
func Quotes(text string) (parts []Quoting, ok bool) {
	code := inCode(text)
	ok = true
	one, from := Quoting{}, 0
	add := func(to int) {
		if one.Text = text[from:to]; one.Of != "" || strings.TrimSpace(one.Text) != "" {
			parts = append(parts, one)
		}
	}
	for _, at := range quoteTag.FindAllStringSubmatchIndex(text, -1) {
		if within(code, at[0]) {
			continue
		}
		add(at[0])
		one, from = Quoting{Of: strings.TrimSpace(text[at[2]:at[3]])}, at[1]
		ok = ok && one.Of != ""
	}
	add(len(text))
	for _, at := range quoteLike.FindAllStringIndex(text, -1) {
		if !within(code, at[0]) && !within(quoteTag.FindAllStringIndex(text, -1), at[0]) {
			ok = false
		}
	}
	return parts, ok
}

// inCode is where in a text there is code, in a block or between backticks: every character
// there is shown as it is written.
func inCode(text string) [][]int {
	var out [][]int
	fence, paragraph, at := "", 0, 0
	for l := range strings.SplitAfterSeq(text, "\n") {
		start, end := at, at+len(l)
		at = end
		mark := strings.TrimSpace(l)
		n := len(mark) - len(strings.TrimLeft(mark, "`"))
		if n == 0 {
			n = len(mark) - len(strings.TrimLeft(mark, "~"))
		}
		switch {
		case fence != "":
			if paragraph = end; strings.HasPrefix(mark, fence) && strings.Trim(mark, fence[:1]) == "" {
				fence = ""
			} else {
				out = append(out, []int{start, end})
			}
		case n >= 3 && !strings.Contains(mark[n:], "`"):
			out = append(out, inTicks(text, paragraph, start)...)
			fence, paragraph = mark[:n], end
		case strings.TrimSuffix(l, "\n") == "": // which no backticks reach across
			out = append(out, inTicks(text, paragraph, start)...)
			paragraph = end
		}
	}
	return append(out, inTicks(text, paragraph, len(text))...)
}

// inTicks is what stands between backticks in a paragraph of a text: between some and as many
// again.
func inTicks(text string, from, to int) [][]int {
	var out [][]int
	runs := ticks.FindAllStringIndex(text[from:to], -1)
	for i := 0; i < len(runs); i++ {
		for j := i + 1; j < len(runs); j++ {
			if runs[i][1]-runs[i][0] == runs[j][1]-runs[j][0] {
				out = append(out, []int{from + runs[i][1], from + runs[j][0]})
				i = j
				break
			}
		}
	}
	return out
}

// within reports whether a place in a text is in one of some parts of it.
func within(parts [][]int, at int) bool {
	for _, p := range parts {
		if p[0] <= at && at < p[1] {
			return true
		}
	}
	return false
}
