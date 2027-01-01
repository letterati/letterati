package prompt

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"unicode/utf8"
)

// What an agent is told stands between the tags of a message or of an event, which
// text/heads.tmpl writes with what is here. Three smaller ones are within these: a quote of
// another message or of a line of code, what was forwarded, and a file.
const (
	tagMessage   = "message"
	tagEvent     = "event"
	tagQuote     = "quote"
	tagForwarded = "forwarded"
	tagFile      = "file"
)

// attributes are those of a tag, as they stand in it.
type attributes string

var attributeEscapes = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "\n", "&#10;", "\r", "&#13;", "\t", "&#9;", "\u0085", "&#133;", "\u2028", "&#8232;", "\u2029", "&#8233;")

// attrs writes names and their values as attributes, in the order they are given. A name that
// ends in ? is left out, without that, where its value is empty. In the place of a name there
// may be attributes that were written before.
func attrs(parts ...any) (attributes, error) {
	var b strings.Builder
	for len(parts) > 0 {
		if all, ok := parts[0].(attributes); ok {
			b.WriteString(string(all))
			parts = parts[1:]
			continue
		}
		name, ok := parts[0].(string)
		if !ok || len(parts) == 1 {
			return "", fmt.Errorf("no name, or no value for it: %v", parts[0])
		}
		of := parts[1]
		parts = parts[2:]
		name, optional := strings.CutSuffix(name, "?")
		if optional && maybe(of) == nil {
			continue
		}
		value := fmt.Sprint(of)
		if v := reflect.ValueOf(of); v.Kind() == reflect.Slice {
			all := make([]string, v.Len())
			for i := range all {
				all[i] = fmt.Sprint(v.Index(i).Interface())
			}
			value = strings.Join(all, ", ")
		}
		fmt.Fprintf(&b, ` %s="%s"`, name, attributeEscapes.Replace(value))
	}
	return attributes(b.String()), nil
}

// open begins an element, and lone is one with nothing in it.
func open(tag string, parts ...any) (string, error) {
	all, err := attrs(parts...)
	return "<" + tag + string(all) + ">", err
}

func lone(tag string, parts ...any) (string, error) {
	all, err := attrs(parts...)
	return "<" + tag + string(all) + "/>", err
}

// ours finds the tags of above in what somebody else wrote, whatever letters, spaces and
// characters that nobody sees they are written with, and however many backslashes stand before
// them. A longer name, such as <messages>, <file-list> or <event.type>, is another one.
var ours = func() *regexp.Regexp {
	const unseen, gap = `\p{Cf}*`, `[\s\pZ\p{Cf}]*`
	var all []string
	for _, tag := range []string{tagMessage, tagEvent, tagQuote, tagForwarded, tagFile} {
		all = append(all, strings.Join(strings.Split(tag, ""), unseen))
	}
	return regexp.MustCompile(`(?i)[<＜﹤]` + gap + `(?:[/／]` + gap + `)?(` + strings.Join(all, "|") + `)` + unseen + `(?:[^\pL\pN_.:\-]|$)`)
}()

// theirs is what somebody other than Letterati wrote, as it stands within a tag. Each of
// our own tags in it has a backslash more before it, and nothing else of it is changed. inline
// is the same where a tag may follow at once, before which no backslash may stand.
func theirs(text string) string {
	return marked(text, func(begins string) string { return `\` + begins })
}

// inline is described at theirs.
func inline(text string) string {
	if text = theirs(text); strings.HasSuffix(text, `\`) {
		text += "\n"
	}
	return text
}

// marked changes the character that each of our tags in a text begins with.
func marked(text string, change func(begins string) string) string {
	var b strings.Builder
	from := 0
	for {
		// The character after a name may be the beginning of the next tag.
		at := ours.FindStringIndex(text[from:])
		if at == nil {
			b.WriteString(text[from:])
			return b.String()
		}
		_, size := utf8.DecodeRuneInString(text[from+at[0]:])
		b.WriteString(text[from : from+at[0]])
		b.WriteString(change(text[from+at[0] : from+at[0]+size]))
		from += at[0] + size
	}
}

// facts is an object of what Letterati tells, on one line. What others are called, or wrote,
// is a value in it, and a tag there is no tag to whoever reads JSON.
func facts(parts ...any) (line, error) {
	l, err := object(parts...)
	return line(marked(string(l), func(begins string) string { return fmt.Sprintf(`\u%04x`, []rune(begins)[0]) })), err
}

// shortenWithin leaves out the middle of what stands within the tags of a message or an event:
// the tags themselves, the facts, the quotes and the files stay, unless these alone are more
// than half of what there is room for. What is told of a turn behind a message stays as well.
func (v Voice) shortenWithin(text string) string {
	if utf8.RuneCountInString(text) <= v.Longest {
		return text
	}
	begins, within, ends, err := parted(text)
	if err != nil {
		return v.shorten(text)
	}
	room := v.Longest - utf8.RuneCountInString(begins+ends)
	if room < v.Longest/2 {
		first, rest, _ := strings.Cut(begins, "\n")
		begins, within = first+"\n", rest+within
		room = max(v.Longest-utf8.RuneCountInString(begins+ends), v.Longest/2)
	}
	return begins + v.middleless(within, room) + ends
}

// parted takes what Request tells of something that was heard apart: what stands before the
// words in it, these, and what stands behind them.
func parted(text string) (begins, within, ends string, err error) {
	first, _, ok := strings.Cut(text, "\n")
	tag := tagMessage
	if strings.HasPrefix(first, "<"+tagEvent) {
		tag = tagEvent
	} else if !strings.HasPrefix(first, "<"+tagMessage) {
		ok = false
	}
	end := strings.Index(text, "\n</"+tag+">")
	if !ok || end < 0 {
		return "", "", "", errors.New("neither a message nor an event")
	}
	at := len(first) + 1
	line := func() string { l, _, _ := strings.Cut(text[min(at, end):end], "\n"); return l }
	skip := func(n int) { at = min(at+n, end+1) }
	if at < end && tag == tagEvent && strings.HasPrefix(text[at:], "{") {
		skip(len(line()) + 1)
	}
words:
	for at < end {
		rest := text[at:end]
		switch {
		case strings.HasPrefix(rest, "<"+tagFile+" "), strings.HasPrefix(rest, "<"+tagQuote):
			size := closes(rest)
			if size < 0 {
				return "", "", "", errors.New("a quote or a file without an end")
			}
			skip(size + 1)
			continue
		case strings.HasPrefix(rest, "<"+tagForwarded):
			if last := strings.LastIndex(text[:end], "\n</"+tagForwarded+">"); last > at {
				skip(len(line()) + 1)
				end = last
				continue
			}
			break words
		default:
			break words
		}
	}
	return text[:at], text[min(at, end):end], text[end:], nil
}

// closes is where a quote or a file that a text begins with is over. One of somebody's own
// within it has a backslash before it.
func closes(text string) int {
	open := strings.Index(text, ">")
	if open > 0 && text[open-1] == '/' {
		return open + 1
	}
	end := "</" + tagQuote + ">"
	if strings.HasPrefix(text, "<"+tagFile) {
		end = "</" + tagFile + ">"
	}
	for from := 0; ; {
		at := strings.Index(text[from:], end)
		if at < 0 {
			return -1
		}
		from += at + len(end)
		if text[from-len(end)-1] != '\\' {
			return from
		}
	}
}

var inFile = regexp.MustCompile(`(?s)\n(<` + tagFile + ` [^<>\n]*")>\n.*?\n</` + tagFile + `>`)

// Outline is what an agent was told without what is in the files, for where a page shows no
// more than how that begins: the words stand below them.
func Outline(told string) string { return inFile.ReplaceAllString(told, "\n$1/>") }

// middleless leaves out the middle of a text, of which there is room for some characters. It
// never takes the backslash from before a tag.
func (v Voice) middleless(text string, room int) string {
	r := []rune(text)
	if len(r) <= room {
		return text
	}
	begin, end := room/2, len(r)-room/2
	for end > begin && r[end-1] == '\\' {
		end--
	}
	return string(r[:begin]) + "\n" + v.write("left_out", words{Text: fmt.Sprint(end - begin)}) + "\n" + string(r[end:])
}
