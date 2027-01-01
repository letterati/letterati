package prompt

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"slices"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

// What a request was made of is told here for the user to look at. The words are those of
// Request, which is made of the same pieces.

// The parts of a request, in their order: first those that stay the same as long as a
// context lasts, then its entries, and at last the note at the end.
const (
	PartSystem  = "system"
	PartRoom    = "room"
	PartSkills  = "skills"
	PartMemory  = "memory"
	PartTools   = "tools"
	PartHeard   = timeline.KindHeard
	PartStep    = timeline.KindStep
	PartResult  = timeline.KindResult
	PartNote    = timeline.KindNote
	PartSummary = timeline.KindSummary
	PartNow     = "now"
)

// Piece is a piece of a request.
type Piece struct {
	// Part is what it counts to.
	Part string
	// Seq is the entry it was made of; 0 where it is none.
	Seq  int64
	Text string
	// Short says that the middle of it was left out or some of its arguments, since the
	// model takes too little, and Empty that there was nothing of it to be sent.
	Short, Empty bool
	// Thought says that the model was sent back the reasoning of this step, which is
	// not in Text.
	Thought bool
	// Pictures are those that the model was shown with it.
	Pictures []events.File
	// Calls is how many calls stand at the end of Text, each in a line of its own.
	Calls int
	// Tokens estimates how long it is.
	Tokens int
}

// head is what the system prompt of a request is put together from.
func (v Voice) head(c timeline.Context) []Piece {
	all := []Piece{{Part: PartSystem, Text: c.System}, {Part: PartRoom, Text: c.Room}, {Part: PartSkills, Text: c.Skills}}
	if c.Public != "" {
		all = append(all, Piece{Part: PartMemory, Text: v.write("public_memory", words{Text: c.Public})})
	}
	if c.Memory != "" {
		all = append(all, Piece{Part: PartMemory, Text: v.write("memory", words{Text: c.Memory})})
	}
	return slices.DeleteFunc(all, func(p Piece) bool { return p.Text == "" && p.Part != PartSystem })
}

// Pieces are those of the request that Request makes of the same for a model.
func (v Voice) Pieces(t llm.Target, c timeline.Context, items []timeline.Entry, note string) ([]Piece, error) {
	all := v.head(c)
	for i, p := range all {
		all[i].Tokens = tokens(p.Text)
	}
	if len(c.Tools) > 0 {
		tools := Piece{Part: PartTools}
		for _, one := range c.Tools {
			tools.Tokens += around + tokens(one.Name+one.Description+string(one.Parameters))
		}
		raw, err := json.Marshal(c.Tools)
		if err != nil {
			return nil, err
		}
		tools.Text = string(raw)
		// The rules and the tools are the same in each of an agent's conversations.
		all = slices.Insert(all, 1, tools)
	}
	full := v
	full.Longest = 0
	for _, it := range items {
		m, err := v.message(it)
		if err != nil {
			return nil, err
		}
		p := Piece{Part: it.Kind, Seq: it.Seq, Text: readable(m), Empty: empty(m), Calls: len(m.ToolCalls)}
		if v.Longest > 0 {
			whole, err := full.message(it)
			if err != nil {
				return nil, err
			}
			p.Short = readable(whole) != p.Text
		}
		if !p.Empty {
			m.Reasoning = slices.DeleteFunc(slices.Clone(m.Reasoning), func(r llm.Reasoning) bool { return !t.Takes(r) })
			p.Thought = len(m.Reasoning) > 0
			for _, f := range shown(it) {
				if v.Shows(f) {
					p.Pictures = append(p.Pictures, f)
				}
			}
			p.Tokens = v.weigh(it, m)
		}
		all = append(all, p)
	}
	if note != "" {
		all = append(all, Piece{Part: PartNow, Text: note, Tokens: NoteTokens(note)})
	}
	return all, nil
}

// NoteTokens estimates how long the note is that a request ends with.
func NoteTokens(note string) int {
	if note == "" {
		return 0
	}
	return around + tokens(note)
}

// readable is a message as a text: its words, and each call in a line of its own.
func readable(m llm.Message) string {
	if m.Result != nil {
		return m.Result.Text
	}
	text := m.Text
	for _, c := range m.ToolCalls {
		if text != "" {
			text += "\n"
		}
		text += c.Name
		var args bytes.Buffer
		if json.Compact(&args, c.Args) == nil {
			text += " " + args.String()
		} else if c.Raw != "" {
			text += " " + c.Raw
		}
	}
	return text
}

var ids = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// Put is what As needs for this voice to put a context and these entries the same way
// again. before is how many of them the last request in the context had; 0 for none.
func (v Voice) Put(c timeline.Context, items []timeline.Entry, before int) (timeline.Sent, error) {
	s := timeline.Sent{
		Language: v.Language, Name: v.Name, User: v.User, RoomsAt: v.RoomsAt, Spaces: len(v.Spaces) > 0, Blind: v.Blind, Longest: v.Longest,
		Form:  timeline.FormTags,
		Names: map[uuid.UUID]string{},
	}
	for id := range v.Hidden {
		s.Hidden = append(s.Hidden, id)
	}
	slices.SortFunc(s.Hidden, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	// A group may have hundreds of members, and most of them say nothing.
	named := func(id uuid.UUID) {
		who, ok := v.Names[id]
		if _, known := s.Names[id]; !ok || known {
			return
		}
		s.Names[id] = who.Name
		if who.Guest {
			s.Guests = append(s.Guests, id)
		}
	}
	// Whom Letterati vouches for matters wherever somebody passes for one of them.
	for id, who := range v.Names {
		if !who.Guest {
			named(id)
		}
	}
	for _, it := range items {
		if it.Event == nil {
			continue
		}
		named(it.Event.Author)
		for _, raw := range ids.FindAll(it.Event.Payload, -1) {
			if id, err := uuid.ParseBytes(raw); err == nil {
				named(id)
			}
		}
	}
	var err error
	if s.Digest, err = v.Digest(c, items); err == nil && before > 0 {
		s.Before, err = v.Digest(c, items[:before])
	}
	return s, err
}

// As is the voice as it was when a request was made.
func (v Voice) As(s timeline.Sent) Voice {
	v.Language, v.Name, v.User, v.RoomsAt, v.Blind, v.Longest = s.Language, s.Name, s.User, s.RoomsAt, s.Blind, s.Longest
	v.Before = s.Form < timeline.FormTags
	v.Spaces, v.Hidden, v.Names = nil, map[uuid.UUID]bool{}, make(map[uuid.UUID]rooms.Called, len(s.Names))
	for id, name := range s.Names {
		v.Names[id] = rooms.Called{Name: name, Guest: slices.Contains(s.Guests, id)}
	}
	if s.Spaces {
		v.Spaces = make([]spacetools.Place, 1) // which ones they were, no entry says
	}
	for _, id := range s.Hidden {
		v.Hidden[id] = true
	}
	return v
}

// Digest tells whether two requests are the same, but for the note at the end and the
// tools: these are written down as they were sent. Of a picture it knows which one it is.
func (v Voice) Digest(c timeline.Context, items []timeline.Entry) (string, error) {
	req, err := v.Request(c, items, "")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	to := json.NewEncoder(h)
	if err := to.Encode([]string{req.System, req.PicturesLead}); err != nil {
		return "", err
	}
	for _, m := range req.Messages {
		if err := to.Encode(m); err != nil { // there is nothing in its pictures yet
			return "", err
		}
	}
	return base64.RawStdEncoding.EncodeToString(h.Sum(nil)[:15]), nil
}
