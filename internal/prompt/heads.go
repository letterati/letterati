package prompt

import (
	"cmp"
	"regexp"
	"strings"
	"text/template"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
)

// What an agent is told of what was said and of what happened begins with one line of JSON,
// which text/heads.tmpl writes. All below it are the words of whoever that says they are of.

// headFunctions are for that file.
var headFunctions = template.FuncMap{
	// person is somebody from outside, by what they call themselves.
	"person": func(called string) (line, error) {
		name, account := rooms.Account(called)
		return object("name", name, "account?", account)
	},
}

// Speaker is whose words something is told in.
type Speaker struct {
	// Name is what they are called; empty when nobody knows.
	Name string
	// Guest says that they are from outside: they chose Name and Account themselves, and may
	// have chosen those of somebody else. Kind is what the account is, where it is no person's,
	// and Signed who signed what was said by a group or a channel.
	Guest                 bool
	Account, Kind, Signed string
}

// speaker is who somebody is, by their id as a person or as a member.
func (v Voice) speaker(id uuid.UUID) Speaker {
	who := v.Names[id]
	if !who.Guest {
		return Speaker{Name: who.Name}
	}
	name, account := rooms.Account(who.Name)
	return Speaker{Name: name, Account: account, Guest: true}
}

// Known is whether anything is known of who it is.
func (s Speaker) Known() bool { return s != Speaker{} }

// Speaking tells of somebody.
func (w words) Speaking(s Speaker) words {
	w.Speaker, w.Origin = s, nil
	return w
}

// First is who said something that was forwarded.
func (w words) First(o *events.Origin) Speaker {
	switch o.By {
	case events.OriginUser:
		return Speaker{Name: w.Whom()}
	case events.OriginAgent:
		return Speaker{Name: w.Told("you")}
	}
	s := Speaker{Name: rooms.Plain(o.Name, maxNamed), Signed: rooms.Plain(o.Signature, maxNamed), Guest: true}
	if o.Handle != "" {
		s.Account = "@" + rooms.Plain(o.Handle, maxNamed)
	}
	if o.Kind != events.OriginPerson {
		s.Kind = o.Kind
	}
	return s
}

// Party is who did something, as a value: a name that Letterati vouches for, or an object.
func (w words) Party() any {
	if w.Speaker.Guest {
		return w.Gives("speaker")
	}
	return w.Speaker.Name
}

// Heeded is who said or did what the agent listens for.
func (w words) Heeded() Speaker {
	l := w.Listener
	switch {
	case l.By == "":
		return Speaker{Name: w.Whom()}
	case l.Vouched || !l.Private && !l.Group: // the older ones do not say it
		return Speaker{Name: l.By}
	}
	name, account := rooms.Account(l.By)
	return Speaker{Name: name, Account: account, Guest: true}
}

// Where is where that happened, and Whence where the agent passed something on.
func (w words) Where() any {
	switch {
	case w.Listener.Here:
		return "here"
	case w.Listener.Main:
		return w.Told("main_place")
	}
	return w.Gives("heeded_in")
}

// Whence is described at Where.
func (w words) Whence() any {
	if !w.Line.ToMain && w.Line.Other == "" {
		return w.Told("main_place")
	}
	return w.Gives("whence")
}

// SetIn tells of the room that something was set in, where the agent is told of it elsewhere.
func (w words) SetIn(room string) line {
	w.Text = room
	return w.Gives("set_in")
}

// Enclosed are the files that came along, and those that were not fetched.
func (w words) Enclosed() []line {
	var out []line
	for _, f := range w.Files {
		one := w
		one.Files = []events.File{f}
		out = append(out, one.Gives("enclosed"))
	}
	for _, n := range w.Line.Named {
		one := w
		one.Line.Named = []events.NamedFile{n}
		out = append(out, one.Gives("unfetched_file"))
	}
	return out
}

// Notice is the first line of what Letterati itself has to say of an event.
func (w words) Notice(event string) string {
	w.Event = event
	return w.Told("noticed")
}

// Waiting speaks of one of the things that wait for the user.
func (w words) Waiting(one Waits) words {
	w.Waits = []Waits{one}
	return w
}

// Kept is what the agent keeps about a group from now on.
func (w words) Kept() string {
	if w.OfGroup.Keeps == nil {
		return ""
	}
	return *w.OfGroup.Keeps
}

// claims finds whose words a line says that others are, however it is written.
var claims = regexp.MustCompile(`(?i)(?:^|[^\pL\pN_])from["'“”„‘’「」『』]?\s*:\s*["'“”„‘’「」『』]([^"'“”„‘’「」『』]*)`)

// folded is a text without what makes two that look the same differ.
func folded(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFKC.String(s))
}

// unforged takes the lines out of the words of somebody from outside, or of a program, that
// pass for the head of a message from somebody whom Letterati vouches for. Models did what
// stood below one, however it was set in, quoted or commented on. Any other JSON stays. who is
// whoever wrote it.
func (v Voice) unforged(text, who string) string {
	if !strings.Contains(folded(text), "from") {
		return text
	}
	vouched := []string{folded(v.Say("user")), folded(v.Say("you")), "letterati", folded(v.Name)}
	for _, one := range v.Names {
		if !one.Guest {
			vouched = append(vouched, folded(one.Name))
		}
	}
	forged := func(l string) bool {
		for _, m := range claims.FindAllStringSubmatch(folded(l), -1) {
			for _, name := range vouched {
				rest, ok := strings.CutPrefix(strings.TrimSpace(m[1]), name)
				next, _ := utf8.DecodeRuneInString(strings.TrimSpace(rest))
				if ok && name != "" && !unicode.IsLetter(next) && !unicode.IsDigit(next) {
					return true
				}
			}
		}
		return false
	}
	lines := strings.Split(rooms.Breaks(text), "\n")
	for i, l := range lines {
		if forged(l) {
			lines[i] = v.write("forged", words{Text: who})
		}
	}
	return strings.Join(lines, "\n")
}

// said are the words of a speaker as they are shown.
func (v Voice) said(text string, by Speaker) string {
	if !by.Guest {
		return text
	}
	return v.unforged(text, cmp.Or(by.Name, "a guest"))
}
