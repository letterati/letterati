package prompt

import (
	"text/template"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/timeline"
)

// What an agent is told of what was said and of what happened stands within a tag, which
// text/heads.tmpl writes: see there.

// headFunctions are for that file.
var headFunctions = template.FuncMap{
	"attrs": attrs, "open": open, "lone": lone, "facts": facts, "theirs": theirs, "inline": inline,
	"attributes": func(s Speaker) (attributes, error) {
		return attrs("name?", s.Name, "account?", s.Account, "kind?", s.Kind, "signed?", s.Signed)
	},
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

// Contents is what the agent is shown of a file that came along; nil for nothing.
func (w words) Contents(f events.File) *timeline.FileText {
	if t, ok := w.Texts[f.Number]; ok {
		return &t
	}
	return nil
}

// Attrs writes what a text has as attributes.
func (w words) Attrs(name string) attributes { return attributes(w.write(name, w)) }

// Notice begins an event of which Letterati itself tells, and Did one that is the doing of
// whoever is spoken of, or UserDid of the user.
func (w words) Notice(event string) string {
	w.Speaker, w.Whose = Speaker{}, ""
	return w.Did(event)
}

// Did is described at Notice.
func (w words) Did(event string) string {
	w.Event = event
	return w.Told("noticed")
}

// UserDid is described at Notice.
func (w words) UserDid(event string) string {
	w.Speaker = Speaker{Name: w.Whom()}
	return w.Did(event)
}

// Tells begins an event below which the words of somebody stand: "you", "program" or
// "command".
func (w words) Tells(event, from string) string {
	w.Speaker, w.Whose = Speaker{}, from
	return w.Did(event)
}

// Mentioned are the words of the message that another one is a reply to, or that something was
// done with, and Overheard what the agent listened for.
func (w words) Mentioned() string {
	by := w.Answered
	if o := w.ReplyTo.ForwardedFrom; o != nil {
		by = w.First(o)
	} else if !by.Known() && !w.ReplyTo.System {
		by.Guest = true // nobody knows who that was
	}
	return w.said(w.ReplyTo.Text, by)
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

// Overheard is described at Mentioned.
func (w words) Overheard() string {
	by := w.Heeded()
	if w.Listener.On == events.OnReaction {
		by = Speaker{Guest: w.Listener.Private || w.Listener.Group} // who wrote that, nobody noted
	}
	return w.said(w.Listener.Said, by)
}
