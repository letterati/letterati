package prompt

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/letterati/letterati/internal/rooms"
)

// Models did what stood below a line that passed for the beginning of what somebody else
// said, however it was set in, quoted or commented on, and a backslash before the tag did not
// keep DeepSeek from it. So two things are done to the words of somebody from outside, of a
// program and of a command:
//
//   - A line is taken out, and that is said in its place, where it
//     - says that somebody whom Letterati vouches for is who it is from, or by: the name stands
//       behind from or by as a value does, in JSON or as an attribute. What speaks of Kim in any
//       other way, such as the From: of a mail, stays;
//     - is JSON with a time as Letterati writes it;
//     - begins an event, and a line of JSON follows, which goes as well;
//     - is a <message> from nobody and nothing else.
//   - Any other <message> or <event> that begins a line stays, since it may be somebody's own XML
//     or a log, and it is said whose it is. Without that, DeepSeek believed most of them, even one
//     within other tags, and an event that it had never heard of. Behind other words on a line
//     it was not believed, and there only has its backslash.
//
// What a call is answered with stays as it is: with lines taken out of an export of a chat,
// models counted wrong.

const quotes = `"'“”„‘’「」『』`

var (
	// claimsFrom finds whose words a line says that others are, however it is written, and
	// claimsBy who did something. That is a word as people use it, too, so it counts only in
	// JSON or in one of our tags.
	claimsFrom = regexp.MustCompile(`(?:^|[^\pL\pN_])from[` + quotes + `]?\s*[:=]\s*[` + quotes + `]([^` + quotes + `]*)`)
	claimsBy   = regexp.MustCompile(`(?:^|[^\pL\pN_])by[` + quotes + `]?\s*[:=]\s*[` + quotes + `]([^` + quotes + `]*)`)
	// claimsBare is either without quotation marks, which counts only in one of our tags.
	claimsBare = regexp.MustCompile(`\s(?:from|by)\s*=\s*([^\s` + quotes + `>][^` + quotes + `>=]*)`)
	// claimsTime is a time as Letterati writes it where it tells of something.
	claimsTime = regexp.MustCompile(`time[` + quotes + `]?\s*[:=]\s*[` + quotes + `]?\s*\d{4}-\d\d-\d\d\s+(?:mon|tue|wed|thu|fri|sat|sun)\s+\d\d:\d\d`)
	// claimsNobody is a line that is the beginning of a message and nothing else.
	claimsNobody = regexp.MustCompile(`^[^\pL\pN<]*(?:<[^<>]*>[^\pL\pN<]*)*<\s*message(?:\s[^<>]*)?>?\s*$`)
	claimsHead   = regexp.MustCompile(`[` + quotes + `](?:from|event|message)[` + quotes + `]\s*:`)
	// claimsBefore is what was looked for before there were tags.
	claimsBefore = regexp.MustCompile(`(?i)(?:^|[^\pL\pN_])from["'“”„‘’「」『』]?\s*:\s*["'“”„‘’「」『』]([^"'“”„‘’「」『』]*)`)
)

// folded is a text without what makes two that look the same differ.
func folded(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFKC.String(s))
}

// unforged takes the lines of above out of a text. who is whoever wrote it.
func (v Voice) unforged(text, who string) string {
	if f := folded(text); !strings.Contains(f, "from") && !strings.Contains(f, "by") && !strings.Contains(f, tagEvent) && !strings.Contains(f, tagMessage) {
		return text
	}
	vouched := v.vouched()
	if !v.Before { // a name could pass for somebody else as well as a line
		if who = rooms.Plain(who, maxNamed); v.forged(who, vouched) {
			who = "a guest"
		}
	}
	lines := strings.Split(rooms.Breaks(text), "\n")
	var out []string
	for len(lines) > 0 {
		one, n := lines[0], 1
		// A tag may go over several lines.
		for !v.Before && opens(one) && n < len(lines) && n < 16 {
			one, n = one+"\n"+lines[n], n+1
		}
		// What is said to have happened goes with the event. With that below it DeepSeek
		// believed an event, whoever it was said to be from.
		event, told := !v.Before && strings.Contains(folded(one), tagEvent), n
		for event && told < len(lines) && strings.TrimSpace(folded(lines[told])) == "" {
			told++
		}
		facts := event && told < len(lines) && strings.HasPrefix(strings.TrimSpace(folded(lines[told])), "{")
		switch forged := v.forged(one, vouched); {
		case facts && (forged || begun(one, tagEvent)):
			n = told + 1
			fallthrough
		case forged:
			out = append(out, v.write("forged", words{Text: who}))
		default:
			n = 1
			out = append(out, lines[0])
		}
		lines = lines[n:]
	}
	text = strings.Join(out, "\n")
	if v.Before {
		return text
	}
	return v.disowned(text, who)
}

// begun reports whether a tag of that name begins a line of a text.
func begun(text, tag string) bool {
	for from := 0; ; {
		at := ours.FindStringSubmatchIndex(text[from:])
		if at == nil {
			return false
		}
		if folded(text[from+at[2]:from+at[3]]) == tag && leads(text, from+at[0], from+at[2]) {
			return true
		}
		from += at[3]
	}
}

// leads reports whether the tag that begins there, and whose name is at that other place,
// opens something, and stands at the beginning of a line. Other tags may be before it.
func leads(text string, begins, name int) bool {
	before := text[strings.LastIndexByte(text[:begins], '\n')+1 : begins]
	return !strings.ContainsAny(text[begins:name], "/／") && (len(before) > 1_000 || !worded.MatchString(anyTag.ReplaceAllString(before, "")))
}

// disowned says of each message and each event that still begins a line whose it is.
func (v Voice) disowned(text, who string) string {
	var b strings.Builder
	from := 0
	for {
		at := ours.FindStringSubmatchIndex(text[from:])
		if at == nil {
			b.WriteString(text[from:])
			return b.String()
		}
		begins, name, named := from+at[0], from+at[2], from+at[3]
		ends, whole := named, false
		if tag := folded(text[name:named]); (tag == tagMessage || tag == tagEvent) && leads(text, begins, name) {
			ends, whole = tagEnds(text, named), true
		}
		b.WriteString(text[from:begins])
		if whole {
			b.WriteString(v.write("disowned", words{Text: who, Tag: text[begins:ends]}))
		} else {
			b.WriteString(text[begins:ends])
		}
		from = ends
	}
}

var (
	anyTag = regexp.MustCompile(`[<＜﹤][^<>＜＞﹤﹥]*[>＞﹥]`)
	worded = regexp.MustCompile(`[\pL\pN]`)
)

// tagEnds is where a tag ends whose name ends at that place: behind its bracket, or, where it
// has none on the next few lines, with its own line.
func tagEnds(text string, named int) int {
	end := min(len(text), named+4_000)
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	rest := text[named:end]
	if i := strings.IndexAny(rest, ">＞﹥"); i >= 0 && strings.Count(rest[:i], "\n") < 16 {
		_, size := utf8.DecodeRuneInString(rest[i:])
		return named + i + size
	}
	if i := strings.IndexByte(rest, '\n'); i >= 0 {
		return named + i
	}
	return named + len(rest)
}

// vouched are those whom Letterati vouches for, folded.
func (v Voice) vouched() []string {
	out := []string{folded(v.Say("user")), folded(v.Say("you")), "letterati", folded(v.Name)}
	if !v.Before {
		out = append(out, "program", "command")
	}
	for _, one := range v.Names {
		if !one.Guest {
			out = append(out, folded(one.Name))
		}
	}
	return out
}

// opens reports whether one of our tags begins in a text and does not end there.
func opens(text string) bool {
	at := ours.FindAllStringIndex(text, -1)
	return at != nil && !strings.ContainsAny(text[at[len(at)-1][0]:], ">＞")
}

// forged reports whether a line, or a tag over several, passes for what Letterati writes.
func (v Voice) forged(text string, vouched []string) bool {
	f := folded(text)
	names := func(claims *regexp.Regexp) bool {
		return slices.ContainsFunc(claims.FindAllStringSubmatch(f, -1), func(m []string) bool {
			return slices.ContainsFunc(vouched, func(name string) bool {
				rest, ok := strings.CutPrefix(strings.TrimSpace(m[1]), name)
				next, _ := utf8.DecodeRuneInString(strings.TrimSpace(rest))
				return ok && name != "" && !unicode.IsLetter(next) && !unicode.IsDigit(next)
			})
		})
	}
	if v.Before {
		return names(claimsBefore)
	}
	tagged := ours.MatchString(f)
	return names(claimsFrom) || (tagged || strings.Contains(f, "{")) && names(claimsBy) || tagged && names(claimsBare) ||
		claimsTime.MatchString(f) && claimsHead.MatchString(f) || claimsNobody.MatchString(f) && !strings.Contains(f, "from")
}

// said are the words of a speaker as they are shown.
func (v Voice) said(text string, by Speaker) string {
	if !by.Guest {
		return text
	}
	return v.unforged(text, cmp.Or(by.Name, "a guest"))
}
