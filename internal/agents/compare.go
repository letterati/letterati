package agents

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/letterati/letterati/internal/events"
)

// mostTold is how many characters an agent is told at most of what was changed in the
// words on who it is. With more than that they were written anew, and it reads them where
// they stand.
const mostTold = 2_000

// maxCells is how much of two texts is compared: where they differ in more, all of it is
// taken for another text.
const maxCells = 4_000_000

// Piece is a part of a text that may have changed: Gone is only in the text as it was, and
// New only in the text as it is now.
type Piece struct {
	Gone, New bool
	Text      string
}

// Compare tells what became of an agent from one version to another, with no more than so
// many characters of the words on who it is.
func Compare(was, now Self, most int) events.Changed {
	var c events.Changed
	if now.Name != was.Name {
		c.From, c.To = was.Name, now.Name
	}
	if now.UserName != was.UserName {
		c.UserName, c.OldUserName = &now.UserName, was.UserName
	}
	switch {
	case now.About == was.About:
	case now.About == "":
		c.About = events.ChangedNone
	default:
		c.About = events.ChangedAnew
		if parts, size, kept := edits(Pieces(was.About, now.About)); kept && size <= most {
			c.About, c.Edits = events.ChangedPartly, parts
		}
	}
	return c
}

// edits are the changes among some pieces, and how many characters they have. kept says
// that something stayed as it was.
func edits(pieces []Piece) (out []events.Edit, size int, kept bool) {
	within := false
	for _, p := range pieces {
		if !p.Gone && !p.New {
			within, kept = false, true
			continue
		}
		if !within {
			out, within = append(out, events.Edit{}), true
		}
		text := strings.TrimSpace(p.Text)
		size += utf8.RuneCountInString(text)
		if p.Gone {
			out[len(out)-1].Was = text
		} else {
			out[len(out)-1].Now = text
		}
	}
	return out, size, kept
}

// Pieces compares two texts by their sentences: in prose a line is a whole paragraph, and
// would not show where that was changed. What is gone comes before what took its place.
func Pieces(was, now string) []Piece {
	a, b := sentences(was), sentences(now)
	var out []Piece
	put := func(p Piece, parts []string) {
		p.Text = strings.Join(parts, "")
		if last := len(out) - 1; last >= 0 && out[last].Gone == p.Gone && out[last].New == p.New {
			out[last].Text += p.Text
		} else if p.Text != "" {
			out = append(out, p)
		}
	}
	i, j := 0, 0
	for _, pair := range shared(a, b) {
		put(Piece{Gone: true}, a[i:pair[0]])
		put(Piece{New: true}, b[j:pair[1]])
		put(Piece{}, b[pair[1]:pair[1]+1])
		i, j = pair[0]+1, pair[1]+1
	}
	put(Piece{Gone: true}, a[i:])
	put(Piece{New: true}, b[j:])
	return out
}

// alike leaves the space around a sentence aside: one more behind it changes nothing.
func alike(a, b string) bool { return strings.TrimSpace(a) == strings.TrimSpace(b) }

// shared are the places in both texts of the longest sequence that both have.
func shared(a, b []string) (out [][2]int) {
	from := 0
	for from < len(a) && from < len(b) && alike(a[from], b[from]) {
		out = append(out, [2]int{from, from})
		from++
	}
	endA, endB := len(a), len(b)
	for endA > from && endB > from && alike(a[endA-1], b[endB-1]) {
		endA, endB = endA-1, endB-1
	}
	if n, m := endA-from, endB-from; n > 0 && m > 0 && n*m <= maxCells {
		// long[i][j] is how long it is from a[from+i] and b[from+j] on. The shorter side
		// is far below what 16 bits count.
		long := make([][]uint16, n+1)
		for i := range long {
			long[i] = make([]uint16, m+1)
		}
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				if alike(a[from+i], b[from+j]) {
					long[i][j] = long[i+1][j+1] + 1
				} else {
					long[i][j] = max(long[i+1][j], long[i][j+1])
				}
			}
		}
		for i, j := 0, 0; i < n && j < m; {
			switch {
			case alike(a[from+i], b[from+j]):
				out = append(out, [2]int{from + i, from + j})
				i, j = i+1, j+1
			case long[i+1][j] >= long[i][j+1]:
				i++
			default:
				j++
			}
		}
	}
	for ; endA < len(a); endA, endB = endA+1, endB+1 {
		out = append(out, [2]int{endA, endB})
	}
	return out
}

// sentences cuts a text behind each sentence and each line, with the space that follows.
func sentences(s string) (out []string) {
	runes := []rune(s)
	from, ended := 0, false
	for i, r := range runes {
		if ended && !unicode.IsSpace(r) && !strings.ContainsRune("”’」』）", r) {
			out, from, ended = append(out, string(runes[from:i])), i, false
		}
		switch r {
		case '\n', '。', '！', '？', '；':
			ended = true
		case '.', '!', '?', ';':
			ended = i+1 < len(runes) && unicode.IsSpace(runes[i+1])
		}
	}
	if from < len(runes) {
		out = append(out, string(runes[from:]))
	}
	return out
}
