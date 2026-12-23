// Package prompt holds every word the core says to a model, in each of the
// Web UI's languages, and turns a context into a request. It reads and
// writes nothing: the same context gives the same request.
package prompt

import (
	"embed"
	"fmt"
	"strings"
	"text/template"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/timeline"
)

// Languages are those there are instructions in, named as the Web UI does.
var Languages = []string{"en", "zh-Hans"}

//go:embed text/*.tmpl
var files embed.FS

// limits are the numbers an agent is told of beforehand.
var limits = template.FuncMap{
	"maxList":     func() int { return memory.MaxList },
	"maxDocument": func() int { return memory.MaxDocument },
	"free":        func() int { return rooms.Free },
	"firstPause":  func() int { return int(rooms.FirstPause / time.Second) },
	"lastPause":   func() int { return int(rooms.LastPause / time.Minute) },
	"maxOpen":     func() int { return rooms.MaxOpen },
	"maxTopic":    func() int { return rooms.MaxTopic },
	"join":        strings.Join,
}

var texts = func() map[string]*template.Template {
	out := map[string]*template.Template{}
	for _, l := range Languages {
		out[l] = template.Must(template.New(l).Option("missingkey=error").Funcs(limits).ParseFS(files, "text/"+l+".tmpl"))
	}
	return out
}()

// Voice speaks to one agent, in its language and with its names.
type Voice struct {
	Language string
	// Name and About are the agent's. User is what it calls the user;
	// empty when they did not say.
	Name, About, User string
	// Taken are the hues others use, as a list.
	Taken string

	// InRoom says that this is about a room and not the main conversation.
	// Where a text needs other words there, they are the one with "room/"
	// before its name.
	InRoom bool
	// Others are the other agents that are awake, and Rooms says that there
	// are any, or that the agent is in some room.
	Others []rooms.Person
	Rooms  bool
	// Names are what everybody is called, by their id as a person and as a
	// member of the conversation.
	Names map[uuid.UUID]string
}

// Who is what somebody is called.
func (v Voice) Who(id uuid.UUID) string {
	if name := v.Names[id]; name != "" {
		return name
	}
	return v.Say("user")
}

// words are what the templates may use.
type words struct {
	Voice
	When, Text, To, Sign, Place string
	Memory                      memory.Result
	Room                        rooms.Result
	Line                        rooms.Line
}

// Say returns one of the fixed texts.
func (v Voice) Say(name string) string { return v.write(name, words{}) }

// Memory tells what became of a call about the agent's memory.
func (v Voice) Memory(r memory.Result) string { return v.write(r.Say, words{Memory: r}) }

// Room tells what became of a call about rooms, and of the room itself.
func (v Voice) Room(r rooms.Result) string { return v.write(r.Say, words{Room: r}) }

// Nap tells the agent that it may look back, and how many characters its list
// has.
func (v Voice) Nap(size int) string {
	return v.write("nap", words{Memory: memory.Result{Size: size}})
}

func (v Voice) write(name string, w words) string {
	t := texts[v.Language]
	if t == nil {
		t = texts[Languages[0]]
	}
	if v.InRoom && t.Lookup("room/"+name) != nil {
		name = "room/" + name
	}
	w.Voice = v
	var b strings.Builder
	if err := t.ExecuteTemplate(&b, name, w); err != nil {
		panic(err) // the tests write every text there is
	}
	return b.String()
}

// Now is the note a request ends with when something new was heard.
func (v Voice) Now(at time.Time, tz string) string {
	return v.write("now", words{When: v.Time(at, tz)})
}

var weekdays = [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

// Time writes a time in the zone it happened in.
func (v Voice) Time(at time.Time, tz string) string {
	zone, err := time.LoadLocation(tz)
	if err != nil {
		zone = time.UTC
	}
	at = at.In(zone)
	day := at.Format("Mon")
	if v.Language == "zh-Hans" {
		day = weekdays[at.Weekday()]
	}
	return at.Format("2006-01-02 ") + day + at.Format(" 15:04")
}

// Request puts a context, what it shows and a last note, if any, together.
func (v Voice) Request(c timeline.Context, items []timeline.Entry, note string) (llm.Request, error) {
	req := llm.Request{System: c.System, Tools: c.Tools, CacheKey: "context:" + c.ID.String(), NoteLead: v.Say("note_lead")}
	if c.Room != "" {
		req.System += "\n\n" + c.Room
	}
	if c.Memory != "" {
		req.System += "\n\n" + v.write("memory", words{Text: c.Memory})
	}
	for _, it := range items {
		m, err := v.message(it)
		if err != nil {
			return llm.Request{}, err
		}
		if m.Text != "" || len(m.ToolCalls) > 0 || m.Result != nil {
			req.Messages = append(req.Messages, m)
		}
	}
	req.History = len(req.Messages)
	if note != "" {
		req.Messages = append(req.Messages, llm.Message{Role: llm.RoleDeveloper, Text: note})
	}
	return req, nil
}

func (v Voice) message(it timeline.Entry) (llm.Message, error) {
	switch it.Kind {
	case timeline.KindHeard:
		return v.heard(it.Event)
	case timeline.KindStep:
		var s timeline.Step
		if err := it.Decode(&s); err != nil {
			return llm.Message{}, err
		}
		if strings.TrimSpace(s.Text) == "" {
			s.Text = "" // Anthropic refuses a text of nothing but spaces
		}
		return llm.Message{Role: llm.RoleAssistant, Text: s.Text, Reasoning: s.Reasoning, ToolCalls: s.Calls}, nil
	case timeline.KindResult:
		var r timeline.Result
		if err := it.Decode(&r); err != nil {
			return llm.Message{}, err
		}
		return llm.Message{Role: llm.RoleTool, Result: &llm.ToolResult{CallID: r.CallID, Name: r.Name, Text: r.Text, IsError: r.Error}}, nil
	case timeline.KindNote:
		var n timeline.Note
		if err := it.Decode(&n); err != nil {
			return llm.Message{}, err
		}
		return v.note(n.Text), nil
	case timeline.KindSummary:
		var s timeline.Summary
		if err := it.Decode(&s); err != nil {
			return llm.Message{}, err
		}
		return llm.Message{Role: llm.RoleUser, Text: v.write("summary", words{When: v.Time(it.KnownAt, s.TZ), Text: s.Text})}, nil
	}
	return llm.Message{}, fmt.Errorf("entry %d: a context does not show a %q", it.Seq, it.Kind)
}

// note has the user's role, though it is not theirs: some providers move the
// notes of a developer to the front, and this one has its place.
func (v Voice) note(text string) llm.Message {
	return llm.Message{Role: llm.RoleUser, Text: v.write("note", words{Text: text})}
}

func (v Voice) heard(e *events.Event) (llm.Message, error) {
	if e == nil {
		return llm.Message{}, fmt.Errorf("an event is missing")
	}
	w := words{When: v.Time(e.At, e.TZ)}
	if v.InRoom || e.Kind == events.KindPass {
		line, err := rooms.LineOf(*e, v.Names)
		if err != nil {
			return llm.Message{}, err
		}
		w.Line, w.To = line, rooms.Short(e.Conversation)
		name := "happened"
		if e.Kind == events.KindMessage || e.Kind == events.KindPass {
			name = e.Kind
		}
		return llm.Message{Role: llm.RoleUser, Text: v.write(name, w)}, nil
	}
	switch e.Kind {
	case events.KindLetter:
		var l events.Letter
		if err := e.Decode(&l); err != nil {
			return llm.Message{}, err
		}
		w.To, w.Text, w.Sign, w.Place = l.To, l.Text, l.Sign, l.Place
	case events.KindMessage:
		var m events.Message
		if err := e.Decode(&m); err != nil {
			return llm.Message{}, err
		}
		w.Text = m.Text
	case events.KindNap:
		var n events.Nap
		if err := e.Decode(&n); err != nil {
			return llm.Message{}, err
		}
		return v.note(n.Text), nil
	default:
		return llm.Message{}, fmt.Errorf("event %d: unknown kind %q", e.ID, e.Kind)
	}
	return llm.Message{Role: llm.RoleUser, Text: v.write(e.Kind, w)}, nil
}

// around is for what a provider puts around a message.
const around = 8

// Tokens estimates how long entries are in a request. No provider counts
// before it is asked, and the count only has to tell when it is time for a
// summary. Each entry counts for itself, so two estimates add up.
func (v Voice) Tokens(items []timeline.Entry) int {
	total := 0
	for _, it := range items {
		m, err := v.message(it)
		if err != nil {
			continue // Request says what is wrong with it
		}
		total += around + tokens(m.Text)
		for _, r := range m.Reasoning {
			total += tokens(string(r.Data))
		}
		for _, c := range m.ToolCalls {
			total += around + tokens(c.ID+c.Name+string(c.Args)+c.Raw)
		}
		if r := m.Result; r != nil {
			total += tokens(r.CallID + r.Name + r.Text)
		}
	}
	return total
}

// tokens takes a Chinese character for one token and four letters for
// another.
func tokens(s string) int {
	wide, rest := 0, 0
	for _, r := range s {
		if r >= 0x2E80 && r <= 0xFFEF {
			wide++
		} else {
			rest += utf8.RuneLen(r)
		}
	}
	return wide + (rest+3)/4
}
