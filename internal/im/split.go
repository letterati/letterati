package im

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/letterati/letterati/internal/events"
)

// Split cuts Markdown that is longer than a platform takes into several
// messages: between paragraphs, or else between lines, or else between words. A
// block of code that has to be cut is closed, and opened again in the next one.
func Split(text string, l Limits) []string {
	var out []string
	for head := 0; ; {
		if l.Size(text) <= l.Text {
			return append(out, text)
		}
		piece, rest, reopened := cut(text, head, l)
		if strings.TrimSpace(piece) != "" { // no platform takes a message without a word
			out = append(out, piece)
		}
		text, head = rest, reopened
	}
}

// cut takes off the first message. head is how much of text is only there to open
// a block of code again, and is that of the rest when it returns.
func cut(text string, head int, l Limits) (piece, rest string, reopened int) {
	// The longest beginning that fits, also with a block closed behind it.
	room := l.Text
	if longest := longestFence(text); longest != "" {
		room -= l.Size("\n" + longest)
	}
	end := sort.Search(len(text), func(i int) bool { return l.Size(text[:i+1]) > room })
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	// A custom emoji goes into the next one as a whole. Only the first that is there does not
	// fit into any: it is longer than the platform takes.
	if tag := around(text, end); tag > head {
		end = tag
	}

	var paragraph, row, code int // the last places between these; 0 for none
	var open, inCode string      // the line that opened the block of code that goes on
	for at := 0; at < end; {
		n := strings.IndexByte(text[at:], '\n')
		if n < 0 || at+n > end {
			break
		}
		here := text[at : at+n]
		began := false
		if f := fence(here); open == "" && f != "" {
			open, began = here, true
		} else if f != "" && f[0] == fence(open)[0] && len(f) >= len(fence(open)) && strings.TrimSpace(here) == f {
			open = ""
		}
		next := text[at+n+1:]
		switch at += n; {
		case at <= head || strings.TrimSpace(text[:at]) == "":
		case open != "" && !began:
			code, inCode = at, open
		case open != "":
		case strings.TrimSpace(here) == "" || next == "" || next[0] == '\n':
			paragraph = at
		default:
			row = at
		}
		at++
	}
	at := row
	switch {
	case paragraph > 0:
		at = paragraph
	case row == 0 && code > 0:
		at, open = code, inCode
	case row == 0:
		// Not a line is short enough. open is that of the last line.
		at = strings.LastIndexAny(text[:end], " \t")
		for tag := around(text, at); tag >= 0; tag = around(text, at) {
			at = strings.LastIndexAny(text[:tag], " \t")
		}
		if at <= head || strings.TrimSpace(text[head:at]) == "" {
			at = max(whole(text, end), head+1)
			for at < len(text) && !utf8.RuneStart(text[at]) {
				at++
			}
		}
	}
	if paragraph > 0 || row > 0 {
		open = ""
	}
	if open == "" {
		if text[at] == ' ' || text[at] == '\t' {
			at++ // it was between two words; what sets in a line stays
		}
		return strings.TrimRight(text[:at], " \t\n"), strings.TrimLeft(text[at:], "\n"), 0
	}
	if len(open) > 40 { // it is no name of a language
		open = fence(open)
	}
	return text[:at] + "\n" + fence(open), open + "\n" + strings.TrimPrefix(text[at:], "\n"), len(open) + 1
}

// fence is what begins a line that opens or closes a block of code; empty for any
// other line. Nobody means one with very many signs, which would leave no room
// for what is in it.
func fence(line string) string {
	line = strings.TrimSpace(line)
	for _, mark := range []string{"`", "~"} {
		if n := len(line) - len(strings.TrimLeft(line, mark)); n >= 3 && n <= 20 && (mark != "`" || !strings.Contains(line[n:], mark)) {
			return line[:n]
		}
	}
	return ""
}

func longestFence(text string) string {
	longest := ""
	for line := range strings.SplitSeq(text, "\n") {
		if f := fence(line); len(f) > len(longest) {
			longest = f
		}
	}
	return longest
}

// whole moves a place to cut back until it is not within what is read as one
// character, such as a letter with its accent, or several emoji that are joined.
func whole(text string, at int) int {
	for i := at; i > 0 && i < len(text); {
		before, n := utf8.DecodeLastRuneInString(text[:i])
		after, _ := utf8.DecodeRuneInString(text[i:])
		joined := unicode.In(after, unicode.M) || after == joiner || before == joiner || after >= 0x1F3FB && after <= 0x1F3FF || inFlag(text[:i], after)
		if !joined {
			return i
		}
		i -= n
	}
	return at
}

// around is where the custom emoji begins that a place is within, or else -1.
func around(text string, at int) int {
	for _, tag := range events.EmojiAt(text) {
		if tag[0] < at && at < tag[1] {
			return tag[0]
		}
	}
	return -1
}

const joiner = '\u200d'

// inFlag says that a sign is the second of the two that make a flag.
func inFlag(before string, after rune) bool {
	part := func(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }
	n := 0
	for part(after) && before != "" {
		r, size := utf8.DecodeLastRuneInString(before)
		if !part(r) {
			break
		}
		n, before = n+1, before[:len(before)-size]
	}
	return n%2 == 1
}
