package daemon

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// keepOutput is how much output a terminal keeps in memory, for each of the
// things it keeps it for.
const keepOutput = 1 << 20

// screen is what a terminal remembers to show a page that comes back: all of
// the last output for one that was away for a moment, and for one that knows
// nothing the output of the ordinary screen, then that of the program that
// has taken the whole screen, if one has. Those two are apart so that what
// was there before such a program is still there after it, however much it
// draws.
type screen struct {
	cols, rows uint16
	all        tape
	main       tape
	// full is nil unless a program has the whole screen.
	full *tape
	now  modes
}

func newScreen(cols, rows uint16) *screen {
	s := &screen{all: tape{max: keepOutput}, main: tape{max: keepOutput}}
	s.resize(cols, rows)
	return s
}

func (s *screen) resize(cols, rows uint16) {
	s.cols, s.rows = cols, rows
	s.all.size(cols, rows)
	s.main.size(cols, rows)
	if s.full != nil {
		s.full.size(cols, rows)
	}
}

// end is the offset of the next output.
func (s *screen) end() int64 { return s.all.end() }

func (s *screen) write(p []byte) {
	s.all.write(p)
	from := 0
	for i, c := range p {
		was := s.now.full()
		s.now.read(c)
		if s.now.full() == was {
			continue
		}
		part := p[from : i+1]
		from = i + 1
		if !was {
			// The sequence that switches may have begun before p: it stays at
			// the end of the ordinary screen, which shows then what it should.
			s.main.write(part)
			s.full = &tape{max: keepOutput, gone: s.now.clone()}
			s.full.size(s.cols, s.rows)
			continue
		}
		s.full = nil
		// The program is gone, what it drew with it. What it left switched
		// on or off stays.
		s.main.write([]byte("\x1b[?1049l"))
		s.main.write(s.now.restore())
	}
	if rest := p[from:]; len(rest) > 0 {
		if s.full != nil {
			s.full.write(rest)
		} else {
			s.main.write(rest)
		}
	}
}

// part is output to show, with the size it was drawn for when that changes.
type part struct {
	data       []byte
	cols, rows uint16
	reset      bool
	// end is where the output ends with it, 0 in the middle of a picture put
	// together from parts.
	end int64
}

// since returns what follows offset. A page whose output is not kept any
// more, or that has none, gets the whole picture.
func (s *screen) since(offset int64) []part {
	if offset > 0 && offset >= s.all.start && offset <= s.all.end() || s.all.start == 0 && offset == 0 {
		out := s.all.parts(offset)
		at := offset
		for i := range out {
			at += int64(len(out[i].data))
			out[i].end = at
		}
		return out
	}
	out := []part{{reset: true, data: s.main.gone.restore(), cols: s.main.marks[0].cols, rows: s.main.marks[0].rows}}
	out = append(out, s.main.parts(s.main.start)...)
	if s.full != nil {
		if s.full.start > 0 {
			out = append(out, part{data: s.full.gone.restore()})
		}
		out = append(out, s.full.parts(s.full.start)...)
	}
	return append(out, part{end: s.end()})
}

// tape keeps the end of some output, the sizes it was drawn for, and what
// the part that fell off left switched on.
type tape struct {
	max   int
	data  []byte
	start int64 // the offset of data[0]
	marks []mark
	gone  modes
}

type mark struct {
	at         int64
	cols, rows uint16
}

func (t *tape) end() int64 { return t.start + int64(len(t.data)) }

func (t *tape) size(cols, rows uint16) {
	if n := len(t.marks); n > 0 && t.marks[n-1].at == t.end() {
		t.marks = t.marks[:n-1]
	}
	t.marks = append(t.marks, mark{t.end(), cols, rows})
}

func (t *tape) write(p []byte) {
	t.data = append(t.data, p...)
	over := len(t.data) - t.max
	if over <= 0 {
		return
	}
	// More than needed, so that not every byte moves all the others.
	over = min(over+t.max/16, len(t.data))
	for _, c := range t.data[:over] {
		t.gone.read(c)
	}
	// Never begin inside a sequence or a character.
	for over < len(t.data) && (!t.gone.idle() || !utf8.RuneStart(t.data[over])) {
		t.gone.read(t.data[over])
		over++
	}
	t.data = bytes.Clone(t.data[over:])
	t.start += int64(over)
	for len(t.marks) > 1 && t.marks[1].at <= t.start {
		t.marks = t.marks[1:]
	}
	if t.marks[0].at < t.start {
		t.marks[0].at = t.start
	}
}

// parts cuts the output from offset on where the size changed.
func (t *tape) parts(offset int64) []part {
	marks := t.marks
	for len(marks) > 1 && marks[1].at <= offset {
		marks = marks[1:]
	}
	var out []part
	for i, m := range marks {
		end := t.end()
		if i+1 < len(marks) {
			end = marks[i+1].at
		}
		out = append(out, part{data: bytes.Clone(t.data[offset-t.start : end-t.start]), cols: m.cols, rows: m.rows})
		offset = end
	}
	return out
}

// modes reads output as a terminal does, and remembers only what stays
// switched on.
type modes struct {
	state   readState
	args    []byte
	private map[string]bool
	sgr     []string
	region  string
	keypad  bool
	charset [2]byte
	slot    byte
	shifted bool
	kitty   []string
	cursor  string
}

type readState byte

const (
	readText readState = iota
	readEscape
	readControl
	readString
	readStringEscape
	readCharset
	readSkip
)

// Bounds on what a program can make a terminal remember.
const (
	maxArgs    = 256
	maxPrivate = 256
	maxStyles  = 64
	maxKitty   = 32
)

func (m *modes) idle() bool { return m.state == readText }

// full reports whether a program has the whole screen.
func (m *modes) full() bool { return m.private["1049"] }

func (m *modes) clone() modes {
	c := *m
	c.args, c.private = nil, maps.Clone(m.private)
	c.sgr, c.kitty = slices.Clone(m.sgr), slices.Clone(m.kitty)
	return c
}

func (m *modes) read(c byte) {
	if c == 0x18 || c == 0x1a {
		m.state = readText
		return
	}
	switch m.state {
	case readText:
		switch c {
		case 0x1b:
			m.state = readEscape
		case 0x0e, 0x0f:
			m.shifted = c == 0x0e
		}
	case readEscape:
		m.state = readText
		switch c {
		case 0x1b:
			m.state = readEscape
		case '[':
			m.state, m.args = readControl, m.args[:0]
		case ']', 'P', '_', '^', 'X':
			m.state = readString
		case '(', ')':
			m.state, m.slot = readCharset, c-'('
		case ' ', '#', '%', '*', '+', '-', '.', '/':
			m.state = readSkip
		case '=', '>':
			m.keypad = c == '='
		case 'c':
			*m = modes{}
		}
	case readControl:
		switch {
		case c >= 0x40 && c <= 0x7e:
			m.state = readText
			m.control(string(m.args), c)
		case c == 0x1b:
			m.state = readEscape
		case len(m.args) < maxArgs:
			m.args = append(m.args, c)
		}
	case readString:
		switch c {
		case 0x07:
			m.state = readText
		case 0x1b:
			m.state = readStringEscape
		}
	case readStringEscape:
		m.state = readString
		if c == '\\' {
			m.state = readText
		}
	case readCharset:
		m.state, m.charset[m.slot] = readText, c
	case readSkip:
		m.state = readText
	}
}

func (m *modes) control(args string, final byte) {
	question := strings.HasPrefix(args, "?")
	switch {
	case final == 'm' && !question && !strings.HasPrefix(args, ">"):
		if args == "" || args == "0" || strings.HasPrefix(args, "0;") {
			m.sgr = nil
		}
		if args != "" && args != "0" {
			m.sgr = append(m.sgr, args)
			m.sgr = m.sgr[max(0, len(m.sgr)-maxStyles):]
		}
	case (final == 'h' || final == 'l') && question:
		if m.private == nil {
			m.private = map[string]bool{}
		}
		for n := range strings.SplitSeq(args[1:], ";") {
			if _, known := m.private[n]; known || len(m.private) < maxPrivate {
				m.private[n] = final == 'h'
			}
		}
	case final == 'r' && !question:
		m.region = args
	case final == 'q' && strings.HasSuffix(args, " "):
		m.cursor = args
	case final == 'u' && strings.HasPrefix(args, ">"):
		m.kitty = append(m.kitty, args[1:])
		m.kitty = m.kitty[max(0, len(m.kitty)-maxKitty):]
	case final == 'u' && strings.HasPrefix(args, "<"):
		m.kitty = m.kitty[:max(0, len(m.kitty)-1)]
	case final == 'p' && args == "!":
		full := m.full()
		*m = modes{}
		if full {
			m.private = map[string]bool{"1049": true}
		}
	}
}

// restore is the output that switches all of it on again.
func (m *modes) restore() []byte {
	var b strings.Builder
	// First: it clears the screen and moves the cursor.
	if m.full() {
		b.WriteString("\x1b[?1049h")
	}
	for _, n := range slices.Sorted(maps.Keys(m.private)) {
		// 1048 is an act, not a state; 2026 holds drawing back until an end
		// that may be gone.
		if n == "1049" || n == "1048" || n == "2026" {
			continue
		}
		b.WriteString("\x1b[?" + n)
		if m.private[n] {
			b.WriteByte('h')
		} else {
			b.WriteByte('l')
		}
	}
	if m.region != "" {
		b.WriteString("\x1b7\x1b[" + m.region + "r\x1b8") // it moves the cursor
	}
	if m.keypad {
		b.WriteString("\x1b=")
	}
	for i, c := range m.charset {
		if c != 0 {
			fmt.Fprintf(&b, "\x1b%c%c", "()"[i], c)
		}
	}
	if m.shifted {
		b.WriteByte(0x0e)
	}
	for _, k := range m.kitty {
		b.WriteString("\x1b[>" + k + "u")
	}
	if m.cursor != "" {
		b.WriteString("\x1b[" + m.cursor + "q")
	}
	b.WriteString("\x1b[0m")
	for _, s := range m.sgr {
		b.WriteString("\x1b[" + s + "m")
	}
	return []byte(b.String())
}
