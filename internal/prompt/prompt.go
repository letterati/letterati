// Package prompt holds every word the core says to a model, in each of the
// Web UI's languages, and what the command `letterati` prints, in English alone.
// It turns a context into a request. It reads and writes nothing: the same context
// gives the same request.
package prompt

import (
	"cmp"
	"embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/drive"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/forward"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/notation"
	"github.com/letterati/letterati/internal/reminders"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/script"
	"github.com/letterati/letterati/internal/skills"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/stickers"
	"github.com/letterati/letterati/internal/timeline"
)

// Languages are those there are instructions in, named as the Web UI does.
var Languages = []string{"en", "zh-Hans"}

//go:embed text/*.tmpl
var written embed.FS

// functions are what the texts may call. Most are the numbers an agent is told
// of beforehand.
var functions = template.FuncMap{
	"maxPrivate":     func() int { return memory.MaxPrivate },
	"maxPublic":      func() int { return memory.MaxPublic },
	"maxNote":        func() int { return memory.MaxNote },
	"among":          among,
	"often":          func() time.Duration { return reminders.Often },
	"mostOften":      func() int { return reminders.MostOften },
	"shortest":       func() time.Duration { return reminders.Shortest },
	"maxPending":     func() int { return reminders.MaxPending },
	"maxReminder":    func() int { return reminders.MaxText },
	"maxQuiet":       func() string { return notation.Length(rooms.MaxQuiet) },
	"minNap":         func() string { return notation.Length(rooms.MinNap) },
	"maxNap":         func() string { return notation.Length(rooms.MaxNap) },
	"maxYears":       func() int { return reminders.MaxYears },
	"duration":       lengthOf,
	"maxName":        func() int { return rooms.MaxName },
	"maxTopic":       func() int { return rooms.MaxTopic },
	"maxFiles":       func() int { return events.MaxFiles },
	"kind":           kind,
	"defaultWait":    func() int { return int(spacetools.DefaultWait / time.Second) },
	"maxWait":        func() int { return int(spacetools.MaxWait / time.Second) },
	"join":           strings.Join,
	"plain":          func(s string) string { return rooms.Plain(s, len(s)+1) },
	"short":          func(s string) string { return rooms.Plain(s, maxShort) },
	"quote":          rooms.Quote,
	"goodbyeMinutes": func() int { return int(events.GoodbyeWithin / time.Minute) },
	"indent":         indent,
	"size":           size,
	"span":           func(ms int64) string { return notation.Length(time.Duration(ms) * time.Millisecond) },
	"length":         notation.Length,
	"id":             identify,
	"maxDrivePath":   func() int { return drive.MaxPath },
	"maxQuestion":    func() int { return MaxQuestion },
	"maxCalls":       func() int { return MaxCalls },
	"maxSearches":    func() int { return MaxSearches },
	"maxPictures":    func() int { return MaxPictures },
	"maxCodeHits":    func() int { return memory.CodeHits },
	"maxCodeListed":  func() int { return memory.CodeListed },
	"codeWithin":     func() string { return notation.Length(script.Within) },
	"codeComputes":   func() string { return notation.Length(script.Computes) },
	"maxAloud":       func() int { return MaxAloud },
	"maxSaid":        func() int { return rooms.MaxSaid },
	"listened":       func() []string { return events.Listened },
	"maxSkill":       func() int64 { return skills.MaxBytes },
	"maxEntries":     func() int { return skills.MaxEntries },
	"maxSkills":      func() int { return skills.MaxSkills },
	"maxDescription": func() int { return skills.MaxDescription },
	"maxSticker":     func() int { return stickers.MaxName },
	"maxStickerNote": func() int { return stickers.MaxNote },
	"add":            func(a, b int) int { return a + b },
}

// maxShort is how much is shown of a reminder that is only named.
const maxShort = 200

// size writes a number of bytes, the same in every language.
func size(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f, u := float64(n), 0
	for f >= 1024 && u < len(units)-1 {
		f, u = f/1024, u+1
	}
	if u == 0 || f >= 100 {
		return fmt.Sprintf("%.0f %s", f, units[u])
	}
	return fmt.Sprintf("%.1f %s", f, units[u])
}

// kind is what a file is, without how its letters are written.
func kind(mediaType string) string {
	k, _, _ := strings.Cut(mediaType, ";")
	return k
}

// length is how long something lasted, in whole days, hours and minutes, for a text to say
// in words, as only those of a parting do. All others have what notation.Length writes.
type length struct{ Days, Hours, Minutes int }

func lengthOf(d time.Duration) length {
	m := int(d.Round(time.Minute) / time.Minute)
	return length{m / (24 * 60), m / 60 % 24, m % 60}
}

// indent sets in the lines of a text after its first, so that none looks like an
// entry of its own where it stands in a list.
func indent(s string) string {
	return strings.ReplaceAll(strings.TrimRight(rooms.Quote(s), "\n"), "\n", "\n  ")
}

// sources are the files that the texts of each language are in, and those of Command. The
// first four have what is the same in all of them: the rows of lists, what an agent is told of
// what happens, and what calls are answered with.
var sources = func() map[string][]string {
	const forms, heads, results, code = "text/forms.tmpl", "text/heads.tmpl", "text/results.tmpl", "text/code.tmpl"
	out := map[string][]string{Command.Language: {forms, "text/en.tmpl", "text/command.tmpl"}}
	for _, l := range Languages {
		out[l] = []string{forms, heads, results, code, "text/" + l + ".tmpl", "text/private." + l + ".tmpl", "text/group." + l + ".tmpl"}
	}
	return out
}()

var texts = func() map[string]*template.Template {
	out := map[string]*template.Template{}
	for name, from := range sources {
		out[name] = template.Must(template.New(name).Option("missingkey=error").Funcs(functions).Funcs(resultFunctions).Funcs(headFunctions).ParseFS(written, from...))
	}
	return out
}()

// textsBefore are the same with what was said before there were tags, for what was sent then.
var textsBefore = func() map[string]*template.Template {
	out := map[string]*template.Template{}
	for _, l := range Languages {
		out[l] = template.Must(template.Must(texts[l].Clone()).ParseFS(written, "text/before.tmpl"))
	}
	return out
}()

// codeTexts are the same for a program, in which every name is there whatever its value.
var codeTexts = func() map[string]*template.Template {
	out := map[string]*template.Template{}
	for _, l := range Languages {
		out[l] = template.Must(texts[l].Clone()).Funcs(template.FuncMap{"json": whole})
	}
	return out
}()

// Voice speaks to one agent, in its language and with its names.
type Voice struct {
	Language string
	// Name and About are the agent's. User is what the user is called, which is their own
	// name; empty when there is none.
	Name, About, User string
	// Address is what the agent itself calls the user, where that is not User.
	Address string
	// Bio and HomeZone are what the user says of themselves; each is empty until they do.
	// The bio is for everybody to read.
	Bio, HomeZone string
	// Taken are the hues others use, as a list.
	Taken string

	// InCode says that a program of the agent's is spoken to, which takes data and no words:
	// what it is given is in text/code.tmpl, where the names of texts begin with "code/".
	InCode bool
	// InRoom says that this is about a room and not the main conversation.
	// Where a text needs other words there, they are the one with "room/"
	// before its name.
	InRoom bool
	// Private is the private chat this is about; nil for all else. It is a room with
	// words of its own, which have "private/" before their name. Whatever has none
	// there is worded as in a room.
	Private *rooms.PrivateChat
	// Group is the group this is about; nil for all else. It is to that, and to "group/",
	// what Private is to a private chat.
	Group *rooms.GroupHere
	// Outside says that somebody who is not the user ever wrote to the agent, which
	// it is told of in its main conversation, and Grouped that its account is in a group.
	Outside, Grouped bool
	// Public says that it is told of its public memory where it can change or read that:
	// it has met people from outside, or there is something in it already.
	Public bool
	// Others are the other agents that are awake, or, in a room, those of them that it
	// could bring there.
	Others []rooms.Person
	// Spaces are those the agent has.
	Spaces []spacetools.Place
	// Drive says that the tools reach its Drive from here.
	Drive bool
	// Works is where the room works, if that was said. Its Space has a name when the
	// agent has it, too: then its tools begin there.
	Works rooms.Place
	// RoomsAt is what the address of a room begins with, before its id.
	RoomsAt string
	// Search says that the agent can search the web, and Searchers are the models that
	// may do it, the one that does by default first, where it can choose one.
	Search    bool
	Searchers []string
	// Speaks says that the agent has a voice to say something aloud with.
	Speaks bool
	// Draws says that a model was chosen that draws for the agent.
	Draws bool
	// Beside is what the coding agent in this room is called, if one is there, and
	// Coders says that the agent can bring one: into a room of its own, or, when it is
	// in a room, into that. KnowsCoding says that it can, or can read a room with one.
	Beside      string
	Coders      bool
	KnowsCoding bool
	// SeesAgentless says that the user lets it read the rooms in which no agent is, and
	// join them. Otherwise it hears nothing of such rooms.
	SeesAgentless bool
	// MeetsOthers and MeetsCoders are whom it could bring into a room that it opens.
	MeetsOthers bool
	MeetsCoders bool
	// Names are what everybody is called, by their id as a person and as a
	// member of the conversation.
	Names map[uuid.UUID]rooms.Called
	// Own are the names by which the agent's library has the stickers and custom emoji that
	// something is about (stickers.Own).
	Own map[string]string
	// Texts is what the agent is shown of the files of a message, by their numbers.
	Texts map[int64]timeline.FileText

	// MaxFile is how big a file may be that is sent, in bytes.
	MaxFile int64
	// Blind says that the model takes no pictures, and Hidden are those that
	// cannot be had just now, or are too many: the agent is told that it does not
	// see them.
	Blind  bool
	Hidden map[uuid.UUID]bool
	// Before says that this is told as it was before there were tags (text/before.tmpl).
	Before bool
	// Longest is how many characters of an entry the agent is shown, where not
	// all of the context fits into its model; 0 for all.
	Longest int
}

// Home is the Space an agent has to itself that is its main one. Its
// Skills are there, and without one it hears nothing of them.
func (v Voice) Home() (spacetools.Place, bool) {
	i := slices.IndexFunc(v.Spaces, func(p spacetools.Place) bool { return p.Own && p.Default })
	if i < 0 {
		return spacetools.Place{}, false
	}
	return v.Spaces[i], true
}

// Shows reports whether the agent sees a picture.
func (v Voice) Shows(f events.File) bool { return f.Copy != "" && !v.Blind && !v.Hidden[f.ID] }

// pictures are those of some files that the agent sees.
func (v Voice) pictures(files []events.File) []llm.Picture {
	var out []llm.Picture
	for _, f := range files {
		if v.Shows(f) {
			out = append(out, llm.Picture{ID: f.ID.String(), Type: f.Copy, Size: int(f.CopySize), OnWhite: f.Sticker != nil})
		}
	}
	return out
}

// Attached is a file as it is told of, with the name by which the agent's library has it
// when it is a sticker that is there.
type Attached struct {
	events.File
	Own string
}

// Attached tells of a file.
func (v Voice) Attached(f events.File) Attached { return Attached{f, v.Own[f.Key()]} }

// Who is what somebody is called.
func (v Voice) Who(id uuid.UUID) string {
	if name := v.Names[id].Name; name != "" {
		return name
	}
	return v.Say("user")
}

// words are what the templates may use.
type words struct {
	Voice
	When, Text, To, Sign, Place string
	Tag                         string // as somebody other than Letterati wrote it
	Memory                      memory.Result
	Room                        rooms.Result
	Line                        rooms.Line
	RoomLink                    string // to the room that a pass is from
	Space                       spacetools.Result
	Command                     events.Command
	Coding                      Coding
	Reminder                    reminders.Result
	Found                       Found
	Arranged                    Arranged
	Unspoken                    string // why something was not said aloud
	Draw                        Drawing
	Files                       []events.File
	Quote                       *events.Quote
	Sent                        []Sent
	Lines                       []SentLine
	// Due is a reminder that has come, Zone where the user was then, and There
	// when that was in the zone the reminder stays with, if it has one. There is
	// also when the agent was paused or the user had said goodbye to it, and Away is
	// how long ago that was. Met is what came to an end with a goodbye.
	Due         events.Reminder
	Listener    events.Listener // what it listens for has happened
	Await       events.Await    // what it waited for had come, before there were listeners
	Waits       []Waits         // what waits for the user in rooms
	Zone, There string
	Away        time.Duration
	Met         events.Met
	// Via is where the user wrote a message, if not on the web.
	Via *events.Via
	// Origin is where a forwarded message was first.
	Origin *events.Origin
	// ReplyTo is what a message is a reply to, and ReplyBy, or in full Answered, who said that.
	ReplyTo  *events.Reply
	ReplyBy  string
	Answered Speaker
	// Speaker is whose words something is told in, or who did it, and Words are what stands
	// beside all that Letterati tells of it. Event is what happened, and Whose the words
	// are that stand with it, where they are not Letterati's.
	Speaker             Speaker
	Words, Event, Whose string
	// WasDue is when a reminder should have come that is late.
	WasDue string
	// Number is that of a message, and Numbers those of what the agent just said.
	Number  int64
	Numbers []int64
	// IM is what became of the agent's messaging accounts, Platforms are those it
	// has one on, and Route is where something goes that it said.
	IM        events.IM
	Platforms []im.Platform
	Route     im.Route
	// Emoji are some that a platform takes as reactions, and Unreached says that one of the
	// agent's stays on the web, though the message is from a platform.
	Emoji     []string
	Unreached bool
	// Reminds says that a device of the user's may tell them of what they have not read.
	Reminds bool
	// Program is what a program told the agent.
	Program events.Program
	// Rebuilt is the Space that is a new container.
	Rebuilt events.Rebuilt
	// Changed is what the user changed about the agent, Profile what they changed about
	// themselves, and Versions are what the agent has been.
	Changed  events.Changed
	Profile  events.Profile
	Versions []Version
	// Stale says that the agent has another name now, by which its programs do not go.
	Stale bool
	Link  Links
	// Processes are commands that the agent ran.
	Processes Processes
	// Avatar is what the user changed about its avatar or their own, and Avatars what
	// it asked for itself.
	Avatar  events.Avatar
	Avatars Avatars
	// Self is what the agent looks up about itself, and CodingSpaces how the coding
	// agents stand in its Spaces.
	Self         Self
	CodingSpaces []CodingSpace
	// Library is what became of its call of `letterati sticker`.
	Library Library
	// Ran is what came of a program that it ran, or Ended the line that says so where it ended
	// in the background, Programs are the ids of those that go on there, and Function is one
	// that it can call in such.
	Ran      Ran
	Ended    line
	Programs []string
	Function Function
	// Forward is what the user did about the agent's port forwards.
	Forward events.Forward
	// Terminal is the Space at whose terminal the user is.
	Terminal events.Terminal
	// Access is what the user decided on who may talk with it in private. Most is how
	// often somebody can wake it there, and Present says that the user has the private chat open.
	Access  events.Access
	Most    int
	Present bool
	// Invited is the group that the user brought the agent into, and OfGroup what they
	// decided on it there, or changed of what it keeps about that.
	Invited events.Invited
	OfGroup events.Group
	// Misused is what is wrong with the arguments of a call.
	Misused Misused
	// Mistaken is an id that belongs somewhere else.
	Mistaken notation.Mistaken
	// Skills are those the agent has, and News is what has changed of them.
	Skills []skills.Skill
	News   skills.News
	// Changes are those of its memory, and Outdated is what it saw, that were made elsewhere.
	Changes  []memory.Changed
	Outdated []Outdated
	// Stickers is what a call was about that had to do with the agent's library.
	Stickers Stickers
}

// Stickers is what the tool sticker speaks of, and say where something in its library is not
// as the agent thought: stickers and custom emoji, or what was wanted of one.
type Stickers struct {
	// Items are some of those in the library, of which it has Total. Searched says that they
	// were looked for by words; then Found is how many had one, and More how many of those
	// are not among Items.
	Items              []stickers.Item
	Total, Found, More int
	Searched           bool
	// One is what a call is about, and Item the same as the library has it. That has no Name
	// when it is not there.
	One  events.File
	Item stickers.Item
	// Name and ID are what the call named: something in the library, and a custom emoji.
	Name, ID string
	// Wrong is why a file cannot be one of a sticker (stickers.FileError), and Whys are all
	// the reasons for which nothing was said, each a line of JSON.
	Wrong string
	Whys  []string
}

// Version is what an agent was from some time on, for it to look back at.
type Version struct {
	Number int
	When   string
	BySelf bool
	// Restored is the version it was taken from, if it was.
	Restored int
	// Since is what is different by now.
	Since events.Changed
	// Began is how the words on who it is began then, where hardly any of them are left.
	Began string
}

// Same is whether nothing is different by now.
func (v Version) Same() bool {
	return v.Since.To == "" && v.Since.About == "" && v.Since.UserName == nil
}

// By speaks of who made a version.
func (w words) By(v Version) words {
	w.Versions = []Version{v}
	return w
}

// Differs speaks of what is different between two versions.
func (w words) Differs(c events.Changed) words {
	w.Changed = c
	return w
}

// Of speaks of one among the reminders.
func (w words) Of(r reminders.Reminder) words {
	w.Reminder.One = r
	return w
}

// Turned speaks of what a coding agent did in a turn, and Stopped of why it cannot work.
func (w words) Turned(t events.Turn) words {
	w.Line.Turn = &t
	return w
}

// Stopped is described at Turned.
func (w words) Stopped(problem string) words {
	w.Room.Problem = problem
	return w
}

// Opened speaks of where a room was opened.
func (w words) Opened(from rooms.Origin) words {
	w.Room.Room.From = from
	return w
}

// From speaks of where a forwarded message was first.
func (w words) From(o *events.Origin) words {
	w.Origin = o
	return w
}

// Re speaks of what a message is a reply to.
func (w words) Re(r *events.Reply, by string) words {
	w.ReplyTo, w.ReplyBy = r, by
	return w
}

// In is how long it is until the reminder comes, and Late how late it did.
func (w words) In() time.Duration   { return w.Reminder.One.Due.Sub(w.Reminder.Now) }
func (w words) Late() time.Duration { return time.Duration(w.Due.LateMS) * time.Millisecond }

// Still is for how long nobody else had said anything where the agent waited for that.
func (w words) Still() time.Duration { return time.Duration(w.Await.QuietMS) * time.Millisecond }

// among is how agents wake each other as long as no rule of theirs says otherwise.
func among() events.Waking {
	return events.Usually(events.OnMessage, events.ByAgent)
}

// At speaks of how one Space stands.
func (w words) At(name string, state space.State) words {
	w.Space = spacetools.Result{Space: name, State: state}
	return w
}

// Defaults are how what this agent can hear of wakes it, as long as no rule of its own says
// otherwise.
func (w words) Defaults() []events.Default {
	on, by := w.Ruled(), w.Speakers()
	return slices.DeleteFunc(slices.Clone(events.Defaults), func(d events.Default) bool {
		return !slices.Contains(on, d.On) && !slices.Contains(by, d.Speaker)
	})
}

// Ruled are the events that this agent may have a rule for: those it can hear of.
func (v Voice) Ruled() []string {
	out := []string{events.OnMessage}
	if v.MeetsOthers || v.Grouped {
		out = append(out, events.OnEveryone)
	}
	for _, d := range events.Defaults {
		switch d.On {
		case "":
			continue
		case events.OnCoding, events.OnAway:
			if !v.KnowsCoding {
				continue
			}
		case events.OnCommand, events.OnProgram:
			if len(v.Spaces) == 0 {
				continue
			}
		}
		out = append(out, d.On)
	}
	return out
}

// Speakers are those who may say something to it, as a rule names them.
func (v Voice) Speakers() []string {
	out := []string{events.ByUser}
	if v.Outside || v.Grouped {
		out = append(out, events.ByGuest)
	}
	if v.MeetsOthers {
		out = append(out, events.ByAgent)
	}
	return out
}

// Own is whether some of the agent's Spaces are its own, and Guest whether it
// is a guest in some.
func (w words) Own() bool {
	return slices.ContainsFunc(w.Spaces, func(p spacetools.Place) bool { return p.Own })
}

// Home is what the one is called that has the agent's Skills; empty when it has none.
func (w words) Home() string {
	p, _ := w.Voice.Home()
	return p.Name
}

func (w words) Guest() bool {
	return slices.ContainsFunc(w.Spaces, func(p spacetools.Place) bool { return !p.Own })
}

// Say returns one of the fixed texts.
func (v Voice) Say(name string) string { return v.write(name, words{}) }

// Memory tells what became of a call about the agent's memory.
func (v Voice) Memory(r memory.Result) string { return v.write(r.Say, words{Memory: r}) }

// Room tells what became of a call about rooms, and of the room itself.
func (v Voice) Room(r rooms.Result) string {
	if len(v.Own) > 0 {
		r.Page.Lines = slices.Clone(r.Page.Lines)
		for i, l := range r.Page.Lines {
			r.Page.Lines[i] = v.own(l)
		}
	}
	return v.write(r.Say, words{Room: r, Numbers: r.Events})
}

// own writes the custom emoji that the agent has by the names it gave them.
func (v Voice) own(l rooms.Line) rooms.Line {
	l.Text, l.Emoji = events.EmojiByName(l.Text, v.Own), slices.Clone(l.Emoji)
	for i, e := range l.Emoji {
		l.Emoji[i] = events.EmojiByName(e, v.Own)
	}
	return l
}

// Misused is what is wrong with the arguments of a call: they are no object of JSON, or some
// are Unknown to the tool, which has those Allowed, or are not of the types Expected.
type Misused struct {
	NoObject         bool
	Unknown, Allowed []string
	Expected         map[string]json.RawMessage
}

// Misused tells the agent what was wrong with a call, of which nothing was done.
func (v Voice) Misused(m Misused) string { return v.write("misused", words{Misused: m}) }

// WrongID tells the agent that it gave the id of one thing where that of another belongs.
func (v Voice) WrongID(m notation.Mistaken) string { return v.write("wrong_id", words{Mistaken: m}) }

// ZoneChanged tells the agent that the user is in another zone than before, by which times
// are told from here on.
func (v Voice) ZoneChanged(from, to string) string {
	return v.write("zone_changed", words{Zone: place(to).String(), There: place(from).String()})
}

// Unsent tells the agent that nothing was said, since something was wrong with one of the
// files that were to go along, or with getting at any.
func (v Voice) Unsent(r spacetools.Result) string {
	if r.File.Path == "" {
		return v.Space(r)
	}
	return v.write("say_unsent", words{Space: r})
}

// Last adds to an answer that the agent can say or react once more, and that this wake is
// over then.
func (v Voice) Last(answer string) string { return with(answer, v.Say("says_left")) }

// NotThere tells the agent that it cannot reply to a message where what it says would go.
func (v Voice) NotThere(r im.Route, number int64) string {
	return v.write("reply_elsewhere", words{Route: r, Number: number})
}

// Reacted tells the agent what it has on a message now. unreached says that nobody but the
// user sees that, since it cannot get to where the message is.
func (v Voice) Reacted(r rooms.Result, unreached bool) string {
	return v.write(r.Say, words{Room: r, Unreached: unreached})
}

// NoReaction tells the agent why nothing came of a reaction, by the text of that name, to
// the message with that number.
func (v Voice) NoReaction(name string, number int64) string {
	return v.write(name, words{Number: number})
}

// NotTaken tells the agent that the platform a message is on does not take an emoji, and
// some that it does.
func (v Voice) NotTaken(r im.Route, emoji string, others []string) string {
	return v.write("react_not_taken", words{Route: r, Text: emoji, Emoji: others})
}

// CustomNotTaken tells the agent that the platform a message is on takes no custom emoji that
// is not on it already, and some emoji that it does take.
func (v Voice) CustomNotTaken(r im.Route, others []string) string {
	return v.write("react_custom_not_taken", words{Route: r, Emoji: others})
}

// Space tells what became of a call that works in a Space.
func (v Voice) Space(r spacetools.Result) string {
	return v.write(r.Say, words{Space: r, Command: r.Command, Files: r.Files})
}

// Command is the voice of what `letterati` prints in a Space. It speaks English alone, as
// other programs there do. Its own texts are in text/command.tmpl, where a tab is the end of
// a cell of a table; the others are those of English.
var Command = Voice{Language: "command"}

// Asked tells whoever called `letterati` in a Space why nothing was done. said is
// the part of what they said that this is about.
func (v Voice) Asked(name, said string) string { return v.write(name, words{Text: said}) }

// Processes are the commands that an agent ran in a Space: those that run and the last that
// ended, the newest first, and how many more there are.
type Processes struct {
	Running, Ended []events.Command
	More           int
}

// Processes tells whoever called `letterati process list`.
func (v Voice) Processes(p Processes) string { return v.write("process_list", words{Processes: p}) }

// Versions tells the agent what it has been, the newest first, and how many there were
// before those.
func (v Voice) Versions(all []Version, more int) string {
	return v.write("self_versions", words{Versions: all, Most: more})
}

// SelfChanged tells the agent that it is another from its next wake on, and which version it
// has gone back to, if it has. stale says that programs of its may go by its old name.
func (v Voice) SelfChanged(to *Version, stale bool) string {
	w := words{Stale: stale}
	if to != nil {
		w.Versions = []Version{*to}
	}
	return v.write("self_changed", w)
}

// Recoloured tells the agent which hue it has now; nil for none.
func (v Voice) Recoloured(hue *int) string {
	return v.write("color_chosen", words{Self: Self{Hue: hue}})
}

// NameTaken tells the agent that another is called what it wanted to be, and NoVersion that
// it never was what it wanted to go back to.
func (v Voice) NameTaken(name string) string { return v.write("self_taken", words{Text: name}) }

// NoVersion is described at NameTaken.
func (v Voice) NoVersion(number int) string { return v.write("self_no_version", words{Most: number}) }

// Links is what `letterati forward` speaks of: links, or one, or what was wanted and
// could not be had, and why.
type Links struct {
	All                []forward.Forward
	One                forward.Forward
	Name, Path, Reason string
}

// Link tells whoever called `letterati forward` what became of it.
func (v Voice) Link(name string, l Links) string { return v.write(name, words{Link: l}) }

// Avatars is what `letterati self avatar` speaks of: the agent's or the user's, one of
// them or all, or what was wanted and could not be had, and why.
type Avatars struct {
	OfUser bool
	// One is what is there now, or was wanted; its Version is 0 when there is none.
	One  AvatarVersion
	All  []AvatarVersion
	Bots []AvatarBot
	// Path is that of a file in the Space.
	Path, Reason string
}

// AvatarVersion is one that somebody has had. From is the version it brought back, or 0.
type AvatarVersion struct {
	Version, From int
	BySelf        bool
}

// AvatarBot is an account of the agent's on a messaging platform. Has says that it was
// given the newest avatar, and Refused that the platform did not take it, for what it
// said in Detail, if anything. Otherwise that is still to come. Reviewed says that
// somebody else may have to allow it before it is seen. It is the same for a name.
type AvatarBot struct {
	Platform, Detail       string
	Has, Refused, Reviewed bool
}

// Avatar tells whoever called `letterati self avatar` what became of it.
func (v Voice) Avatar(name string, a Avatars) string { return v.write(name, words{Avatars: a}) }

// Self is what `letterati self` tells an agent about itself, besides its name.
type Self struct {
	Handle string
	// Calls is what it calls the user, and Unsaid that this is only their own name,
	// since it did not say otherwise.
	Calls  string
	Unsaid bool
	// Avatar says whether it has one.
	Avatar bool
	Hue    *int
	// Runs is the model it runs on, which has no name before its first step.
	Runs SelfModel
	Bots []SelfBot
}

// SelfModel is a model of Provider, which is an id. Named is what the user calls that one,
// where they gave it a name.
type SelfModel struct{ Model, Provider, Named string }

// SelfBot is what an agent's account on a messaging platform shows. Avatar is nil when the
// agent has none. Reviewed is as in AvatarBot, and is said once for both.
type SelfBot struct {
	Called   string
	Name     AvatarBot
	Avatar   *AvatarBot
	Reviewed bool
}

// SelfNow tells the agent of this voice how it is now.
func (v Voice) SelfNow(s Self) string { return v.write("self_now", words{Self: s}) }

// Self tells whoever called `letterati self` about the agent of this voice.
func (v Voice) Self(s Self) string { return v.write("self_shown", words{Self: s}) }

// Library is what `letterati sticker` speaks of: one that is in the agent's library, or
// was to be, or those that it looked for.
type Library struct {
	// One is what is there, as it is now or was until it was deleted, and Name what was
	// said for it.
	One  stickers.Item
	Name string
	// Was is what it was called before, and Same that nothing had to be changed.
	Was  string
	Same bool
	// Total is how many there are in the library. Found are those that were looked for, of
	// which More are not in the list, by the Words, and with Recent and Favorites as they
	// were asked for. Numbered says that they have the numbers of a sheet.
	Total, More                 int
	Found                       []LibraryItem
	Words                       []string
	Recent, Favorites, Numbered bool
	// Paths are those of the files in the Space: that of a sticker, and of a still picture
	// of it. Number is that of a sticker out of a conversation, which One is only if the
	// library has it too, and File what it is.
	Paths  []string
	Number int64
	File   events.File
	// Path is that of a file that is wanted there, Reason why it cannot be had, and Wrong
	// what is wrong with one as a sticker.
	Path, Reason string
	Wrong        stickers.FileError
}

// LibraryItem is one that was found, by some of the words. Times is how often it was sent,
// if that was asked for, and When and Last are when it last was.
type LibraryItem struct {
	stickers.Item
	By    []string
	Times int64
	When  string
	Last  time.Time
}

// Library tells whoever called `letterati sticker` what became of it.
func (v Voice) Library(name string, l Library) string { return v.write(name, words{Library: l}) }

// File tells of a file, by the text of that name.
func (v Voice) File(name string, f events.File) string {
	return v.write(name, words{Files: []events.File{f}})
}

// Stickers tells of the agent's library, by the text of that name.
func (v Voice) Stickers(name string, s Stickers) string {
	return v.write(name, words{Stickers: s})
}

// NotCarried tells why something in the agent's library cannot be sent where a route leads,
// by one of the reasons that im.Service.Carries gives.
func (v Voice) NotCarried(why string, r im.Route, name string) string {
	return v.write("why_not_"+why, words{Route: r, Stickers: Stickers{Name: name}})
}

// Reminder tells what became of a call about the agent's reminders.
func (v Voice) Reminder(r reminders.Result) string { return v.write(r.Say, words{Reminder: r}) }

// Wakes tells all that is to wake the agent, or is not to: its reminders, what it waits for
// and its rules.
func (v Voice) Wakes(r reminders.Result, others rooms.Result) string {
	return v.write("wakes_listed", words{Reminder: r, Room: others})
}

// Messaging tells where else than on the web the user can talk with the agent, and whether
// a device of theirs may tell them of what they have not read.
func (v Voice) Messaging(on []im.Platform, reminds bool) string {
	return v.write("messaging", words{Platforms: on, Reminds: reminds})
}

// Sent tells the agent where the messages go that it said, by their numbers, and which
// files do not, since the platform does not take them. reminds is as in Messaging.
func (v Voice) Sent(r im.Route, said []int64, files []events.File, reminds bool) string {
	return v.write("said_where", words{Route: r, Numbers: said, Files: files, Reminds: reminds})
}

// Reminds tells the agent that it has said something which a device of the user's may tell
// them of.
func (v Voice) Reminds(said rooms.Result) string {
	return v.write(said.Say, words{Room: said, Numbers: said.Events, Reminds: true})
}

// SentToGroup tells the agent the same of a group, and whom it wakes there.
func (v Voice) SentToGroup(r im.Route, said rooms.Result, files []events.File) string {
	return v.write("said_where", words{Route: r, Numbers: said.Events, Files: files, Room: said})
}

// Whispered tells the agent in a private chat or a group that only the user sees what it said, and
// whether they have that open to do so.
func (v Voice) Whispered(said []int64, present bool) string {
	return v.write("whispered", words{Numbers: said, Present: present})
}

// Watched tells the agent there whether the user has it open.
func (v Voice) Watched(present bool) string {
	return v.write("watched", words{Present: present})
}

// LastWake tells the agent there that what others say does not wake it before next, since
// that has done so as often as it may.
func (v Voice) LastWake(most int, next time.Time, tz string) string {
	return v.write("private_last", words{Most: most, When: v.Time(next, tz)})
}

// Skills lists what the agent has written down for itself, by name; empty without any.
func (v Voice) Skills(all []skills.Skill) string {
	if len(all) == 0 {
		return ""
	}
	return v.write("skills_list", words{Skills: all})
}

// SkillsChanged tells what is new, different or gone in that list, and SkillsTrouble
// what was not taken, and what became of the Skills on another machine.
func (v Voice) SkillsChanged(n skills.News) string {
	return v.write("skills_changed", words{News: n})
}
func (v Voice) SkillsTrouble(n skills.News) string {
	return v.write("skills_trouble", words{News: n})
}

// MemoryChanged tells what was changed elsewhere in the memory that stands before the agent.
func (v Voice) MemoryChanged(all []memory.Changed) string {
	return v.write("memory_changed", words{Changes: all})
}

// Outdated is what the agent saw in a conversation and has changed elsewhere, by the name
// that a call gives it.
type Outdated struct {
	Name string
	Gone bool
}

// Of is the conversation that a memory is about, and empty for all else.
func (o Outdated) Of() string {
	if which, _ := memory.ReadWhich(o.Name); which.Room != "" {
		return o.Name
	}
	return ""
}

// SeenChanged tells the agent what it saw there and is no longer as it was.
func (v Voice) SeenChanged(all []Outdated) string {
	return v.write("seen_changed", words{Outdated: all})
}

// Nap tells the agent that it may look back, and how many characters its list
// has.
func (v Voice) Nap(size int) string {
	return v.write("nap", words{Memory: memory.Result{Size: size}})
}

func (v Voice) write(name string, w words) string {
	t := v.texts()
	if v.InCode && t.Lookup("code/"+name) != nil {
		name = "code/" + name
	} else if v.Private != nil && t.Lookup("private/"+name) != nil {
		name = "private/" + name
	} else if v.Group != nil && t.Lookup("group/"+name) != nil {
		name = "group/" + name
	} else if v.InRoom && t.Lookup("room/"+name) != nil {
		name = "room/" + name
	}
	w.Voice = v
	text := v.execute(name, w)
	if v.Language == Command.Language {
		return aligned(text)
	}
	return text
}

// texts are those of the voice's language.
func (v Voice) texts() *template.Template {
	all := texts
	if v.InCode {
		all = codeTexts
	} else if v.Before {
		all = textsBefore
	}
	if t := all[v.Language]; t != nil {
		return t
	}
	return all[Languages[0]]
}

// execute writes the text of just this name, about whatever that speaks of.
func (v Voice) execute(name string, about any) string {
	var b strings.Builder
	if err := v.texts().ExecuteTemplate(&b, name, about); err != nil {
		panic(err) // the tests write every text there is
	}
	return b.String()
}

// Here writes a text within another with the words it has where that is read. {{template}}
// always takes those of the main conversation.
func (w words) Here(name string) string { return w.write(name, w) }

// Now is the note a request ends with when something new was heard. It alone says in which
// zone times are: that holds for all before it, and would only be repeated there.
func (v Voice) Now(at time.Time, tz string) string {
	return v.write("now", words{When: v.Time(at, tz), Zone: place(tz).String()})
}

// Time writes a time in the zone it happened in, the same in every language, and for a
// program as those read it.
func (v Voice) Time(at time.Time, tz string) string {
	if v.InCode {
		return at.In(place(tz)).Format(time.RFC3339)
	}
	return notation.Time(at, place(tz))
}

// place is a zone as it was kept; UTC when there is none of that name.
func place(tz string) *time.Location {
	zone, _, err := notation.Zone(tz)
	if err != nil {
		return time.UTC
	}
	return zone
}

// Request puts a context, what it shows and a last note, if any, together. What
// is in the pictures is still to be filled in.
func (v Voice) Request(c timeline.Context, items []timeline.Entry, note string) (llm.Request, error) {
	req := llm.Request{Tools: c.Tools, CacheKey: "context:" + c.ID.String(), PicturesLead: v.Say("pictures_lead")}
	for i, p := range v.head(c) {
		if i > 0 {
			req.System += "\n\n"
		}
		req.System += p.Text
	}
	for _, it := range items {
		m, err := v.message(it)
		if err != nil {
			return llm.Request{}, err
		}
		if !empty(m) {
			req.Messages = append(req.Messages, m)
		}
	}
	req.History = len(req.Messages)
	if note != "" {
		req.Messages = append(req.Messages, llm.Message{Role: llm.RoleDeveloper, Text: note})
	}
	return req, nil
}

// empty reports whether a model is not sent a message: it has nothing to read.
func empty(m llm.Message) bool { return m.Text == "" && len(m.ToolCalls) == 0 && m.Result == nil }

// message is an entry as a model is shown it.
func (v Voice) message(it timeline.Entry) (llm.Message, error) {
	m, err := v.whole(it)
	if err != nil || v.Longest == 0 {
		return m, err
	}
	if m.Role == llm.RoleUser && !v.Before {
		m.Text = v.shortenWithin(m.Text)
	} else {
		m.Text = v.shorten(m.Text)
	}
	if m.Result != nil {
		m.Result.Text = v.shorten(m.Result.Text)
	}
	m.ToolCalls = slices.Clone(m.ToolCalls)
	for i, c := range m.ToolCalls {
		if len(c.Args) > v.Longest { // half of them would be no JSON
			m.ToolCalls[i].Args = nil
		}
	}
	if slices.ContainsFunc(m.Reasoning, func(r llm.Reasoning) bool { return len(r.Data) > v.Longest }) {
		m.Reasoning = nil
	}
	return m, nil
}

// shorten leaves out the middle of a text that is too long, but nothing of the first line,
// which says where it comes from, unless that alone is half of what there is room for.
func (v Voice) shorten(text string) string {
	head, rest, below := strings.Cut(text, "\n")
	most := v.Longest
	if n := utf8.RuneCountInString(head) + 1; below && n <= most/2 {
		head, most = head+"\n", most-n
	} else {
		head, rest = "", text
	}
	r := []rune(rest)
	left := len(r) - most
	if left <= 0 {
		return text
	}
	half := most / 2
	return head + string(r[:half]) + "\n" + v.write("left_out", words{Text: strconv.Itoa(left)}) + "\n" + string(r[len(r)-half:])
}

func (v Voice) whole(it timeline.Entry) (llm.Message, error) {
	switch it.Kind {
	case timeline.KindHeard:
		var h timeline.Heard
		if len(it.Body) > 0 {
			if err := it.Decode(&h); err != nil {
				return llm.Message{}, err
			}
		}
		v.Own, v.Texts = h.Own, h.Texts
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
		m := llm.Message{Role: llm.RoleTool, Result: &llm.ToolResult{CallID: r.CallID, Name: r.Name, Text: r.Text, IsError: r.Error}, Pictures: v.pictures(r.Pictures)}
		if len(m.Pictures) < len(r.Pictures) {
			m.Result.Text += "\n" + v.Say("picture_unseen")
		}
		return m, nil
	case timeline.KindNote:
		var n timeline.Note
		if err := it.Decode(&n); err != nil {
			return llm.Message{}, err
		}
		return v.note(words{Text: n.Text, Event: cmp.Or(n.About, "note")}), nil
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
func (v Voice) note(w words) llm.Message {
	return llm.Message{Role: llm.RoleUser, Text: v.write("note", w)}
}

// Heard is what the agent is shown of something that happened.
func (v Voice) Heard(e *events.Event) (string, error) {
	m, err := v.heard(e)
	return m.Text, err
}

func (v Voice) heard(e *events.Event) (llm.Message, error) {
	if e == nil {
		return llm.Message{}, fmt.Errorf("an event is missing")
	}
	w := words{When: v.Time(e.At, e.TZ), Number: e.ID, Zone: e.TZ}
	switch e.Kind {
	case events.KindMessage, events.KindPass, events.KindReaction, events.KindEdited:
		return v.line(e, w)
	case events.KindGoodbye:
		return v.told(e.Kind, w), nil
	case events.KindStopped, events.KindResumed, events.KindMet:
		if !v.InRoom {
			break
		}
		return v.line(e, w)
	}
	into, tells := map[string]any{
		events.KindCommand: &w.Command, events.KindReminder: &w.Due, events.KindListener: &w.Listener, events.KindAwait: &w.Await,
		events.KindAway: &events.Away{}, events.KindProgram: &w.Program, events.KindIM: &w.IM, events.KindRebuilt: &w.Rebuilt,
		events.KindChanged: &w.Changed, events.KindAvatar: &w.Avatar, events.KindProfile: &w.Profile, events.KindForward: &w.Forward,
		events.KindTerminal: &w.Terminal, events.KindAccess: &w.Access, events.KindInvited: &w.Invited, events.KindGroup: &w.OfGroup,
		events.KindStopped: &events.Stopped{}, events.KindResumed: &w.Met, events.KindMet: &w.Met,
		events.KindLetter: &events.Letter{}, events.KindNap: &events.Nap{},
	}[e.Kind]
	if !tells {
		if v.InRoom {
			return v.line(e, w)
		}
		return llm.Message{}, fmt.Errorf("event %d: unknown kind %q", e.ID, e.Kind)
	}
	if err := e.Decode(into); err != nil {
		return llm.Message{}, err
	}
	switch e.Kind {
	case events.KindCommand:
		if c := w.Command.Code; c != nil {
			// As with the answer to a call, which this is, no line of it is taken out: a list of
			// messages has the name of whoever wrote each.
			facts, below, _ := strings.Cut(c.Result, "\n")
			w.Ended, w.Words = line(facts), theirs(below)
			m := v.told("program_ended", w)
			m.Pictures = v.pictures(c.Pictures)
			return m, nil
		}
		w.Command.Output = v.unforged(w.Command.Output, "a command")
		if !v.Before {
			w.Command.Output = theirs(w.Command.Output)
		}
	case events.KindProgram:
		w.Words = v.unforged(w.Program.Text, "a program")
	case events.KindReminder:
		came := e.At.Add(time.Duration(w.Due.LateMS) * time.Millisecond)
		w.When, w.WasDue = v.Time(came, e.TZ), w.When
		if w.Due.Zone != "" {
			w.There = v.Time(came, w.Due.Zone)
		}
		return v.told("reminder_due", w), nil
	case events.KindListener:
		return v.told("listener_due", w), nil
	case events.KindAwait:
		return v.told("await_due", w), nil
	case events.KindAway:
		var err error
		if w.Waits, err = v.waits(e); err != nil {
			return llm.Message{}, err
		}
	case events.KindIM:
		if w.IM.Of != nil {
			w.IM.Emoji = events.EmojiByName(w.IM.Emoji, v.Own)
			return v.told("not_reacted", w), nil
		}
	case events.KindAvatar:
		m := v.told(e.Kind, w)
		m.Pictures = v.pictures(pictured(w.Avatar))
		return m, nil
	case events.KindInvited:
		w.To = rooms.Short(w.Invited.Group)
	case events.KindGroup:
		w.To = rooms.Short(w.OfGroup.Group)
	case events.KindResumed, events.KindMet: // the first says less
		w.There, w.Away = v.Time(w.Met.Since, e.TZ), e.At.Sub(w.Met.Since)
	case events.KindLetter:
		l := into.(*events.Letter)
		w.To, w.Text, w.Sign, w.Place = l.To, l.Text, l.Sign, l.Place
	case events.KindNap:
		w.Text, w.Event = into.(*events.Nap).Text, e.Kind
		return v.note(w), nil
	}
	return v.told(e.Kind, w), nil
}

// told is a message in the words of that name.
func (v Voice) told(name string, w words) llm.Message {
	return llm.Message{Role: llm.RoleUser, Text: v.write(name, w)}
}

// line is what was said or done in a conversation.
func (v Voice) line(e *events.Event, w words) (llm.Message, error) {
	l, err := rooms.LineOf(*e, v.Names)
	if err != nil {
		return llm.Message{}, err
	}
	l = v.own(l)
	w.Line, w.To, w.Files, w.Quote, w.ReplyTo, w.ReplyBy = l, rooms.Short(e.Conversation), l.Files, l.Quote, l.ReplyTo, l.ReplyBy
	if w.Speaker = v.speaker(e.Author); !w.Speaker.Known() && !v.InRoom {
		w.Speaker.Name = v.Say("user") // nobody else speaks there
	}
	if l.ReplyTo != nil {
		w.Answered = v.speaker(l.ReplyTo.By)
	}
	by := w.Speaker
	if w.Origin = l.ForwardedFrom; w.Origin != nil {
		w.Voice = v
		by = w.First(w.Origin)
	}
	w.Words = v.said(l.Text, by)
	switch e.Kind {
	case events.KindPass:
		// Only a room has a page that anybody can be given the link of.
		if from := e.Conversation; l.ToMain && !l.Private && !l.Group {
			w.RoomLink = v.RoomsAt + from.String()
		} else if from, err = uuid.Parse(l.OtherID); err == nil {
			if w.To = rooms.Short(from); !l.OtherPrivate && !l.OtherGroup {
				w.RoomLink = v.RoomsAt + from.String()
			}
		}
		return v.told(e.Kind, w), nil
	case events.KindMessage, events.KindTurn, events.KindNudge, events.KindReaction, events.KindEdited:
		m := v.told(e.Kind, w)
		m.Pictures = v.pictures(w.Files)
		return m, nil
	}
	return v.told("happened", w), nil
}

// Waits is something that waits for the user in a room, as an agent is told of it. Link is
// that of the room; empty when nobody has said where the user's browser finds the Web UI.
type Waits struct {
	events.Waits
	ID, Link string
	// Asks is what they are asked to approve; nil for the end of a turn.
	Asks *CodingRequest
}

func (v Voice) waits(e *events.Event) ([]Waits, error) {
	var a events.Away
	if err := e.Decode(&a); err != nil {
		return nil, err
	}
	out := make([]Waits, len(a.Waits))
	for i, w := range a.Waits {
		out[i] = Waits{Waits: w, ID: rooms.Short(w.Room)}
		if strings.Contains(v.RoomsAt, "://") {
			out[i].Link = v.RoomsAt + w.Room.String()
		}
		if len(w.Request) > 0 {
			if err := json.Unmarshal(w.Request, &out[i].Asks); err != nil {
				return nil, fmt.Errorf("event %d: what is to be approved: %w", e.ID, err)
			}
		}
	}
	return out, nil
}

// Fixed estimates how long the part of a request is that comes before the entries.
func (v Voice) Fixed(c timeline.Context) int {
	total := around + tokens(c.System) + tokens(c.Room) + tokens(c.Skills) + tokens(c.Public) + tokens(c.Memory)
	for _, t := range c.Tools {
		total += around + tokens(t.Name+t.Description+string(t.Parameters))
	}
	return total
}

// MaxAloud is how many characters an agent may say aloud at once.
const MaxAloud = 1_000

// Why words cannot be said aloud: there is a custom emoji in them, a table or a block of
// code, or they are more than MaxAloud, or something further on quotes a message. What else may be in the way internal/voices names.
const (
	UnspokenEmoji  = "emoji"
	UnspokenRich   = "rich"
	UnspokenWords  = "words"
	UnspokenQuotes = "quotes"
)

// Unspoken tells the agent that nothing was said, since it could not be said aloud, and why.
func (v Voice) Unspoken(why string) string { return v.write("unspoken", words{Unspoken: why}) }

// MaxQuestion is how many characters a question to the web may have.
const MaxQuestion = 2_000

// Found is what came of a search on the web: a text with the pages it is from, or
// the problem with which nothing came of it. That is an llm.ErrorKind, "none"
// without a model that searches, "unknown_model" when the agent named one that is not
// there for it, "late" or "empty".
type Found struct {
	Text    string
	Cut     bool
	Sources []llm.Source

	Problem, Model, Detail string
	// Others are the other models that the agent could have search.
	Others []string
	// Minutes is how long there was.
	Minutes int
}

// Found tells what came of a search.
func (v Voice) Found(f Found) string {
	name := "web_search_found"
	if f.Problem != "" {
		name = "web_search_failed"
	}
	return v.write(name, words{Found: f})
}

// Arranged is how the models stand that the agent thinks with, or why a call to put them
// otherwise did nothing.
type Arranged struct {
	// InUse is the one it thinks with now.
	InUse string
	// Models are all of them, in the order in which they are asked.
	Models []ArrangedModel
	// Effort says that the call gave one another effort, and Order that another comes first
	// now.
	Effort, Order bool
	// ByUser says that the user put them so.
	ByUser bool

	// Problem is "unknown_model" or "unknown_effort", Given what was not known, and Allowed
	// what there is in its place. Model is the one that the effort was for, and Has the effort
	// that it has again once it refused one.
	Problem, Given, Model, Has string
	Allowed                    []string
}

// ArrangedModel is one of them, with the effort it has and those it can have.
type ArrangedModel struct {
	Name, Effort string
	Efforts      []string
}

// Arranged tells what came of a call to arrange the models.
func (v Voice) Arranged(a Arranged) string {
	name := "models_arranged"
	if a.Problem != "" {
		name = a.Problem
	}
	return v.write(name, words{Arranged: a})
}

// ModelsChanged tells how the models stand now, and EffortRefused that one did not take the
// effort that the agent gave it.
func (v Voice) ModelsChanged(a Arranged) string {
	return v.write("models_changed", words{Arranged: a})
}
func (v Voice) EffortRefused(a Arranged) string {
	return v.write("effort_refused", words{Arranged: a})
}

// Drawing is what became of a call of `letterati draw`.
type Drawing struct {
	// Path is that of the picture, or of a file that something is wrong with, for the
	// Reason. Type is what kind of picture it is, and MaxReference how big one to go by
	// may be, in bytes.
	Path, Type, Reason string
	MaxReference       int64
	// Model drew it or was to, Others are the other models that the agent could have
	// draw, and Wanted is one it named that is not among them.
	Model, Wanted string
	Others        []string
	// Cost is in dollars, where Priced says that it is known, and Estimated that it is
	// reckoned from public prices.
	Cost              float64
	Priced, Estimated bool
	// Problem is what went wrong with the model, by the names that Found has for it, Detail
	// what its provider says, and Minutes how long there was. Unsure says that it may have
	// cost money all the same.
	Problem, Detail string
	Minutes         int
	Unsure          bool
}

// Drawing tells what became of a picture. What can go wrong with any model is worded as for
// a search.
func (v Voice) Drawing(name string, d Drawing) string {
	return v.write(name, words{Draw: d, Found: Found{Problem: d.Problem, Model: d.Model, Minutes: d.Minutes}})
}

// Question asks a model to search the web. The question is all it is given: the
// instructions are nobody's, and have nothing of the agent or the user.
func (v Voice) Question(question string) llm.Request {
	return llm.Request{
		System: Voice{Language: v.Language}.Say("web_searcher"), Search: true,
		Messages: []llm.Message{{Role: llm.RoleUser, Text: question}},
	}
}

// Title asks for a title of a room that begins with a message, in instructions of some
// language; the title is in that of the message. That stands between tags, since a small
// model otherwise does what it says.
func Title(language, message string) llm.Request {
	return llm.Request{
		System:   Voice{Language: language}.Say("room_titler"),
		Messages: []llm.Message{{Role: llm.RoleUser, Text: "<message>\n" + message + "\n</message>"}},
	}
}

// Trial asks a model to call a tool, in words that are nobody's.
func Trial() llm.Request {
	v := Voice{}
	word, _ := json.Marshal(v.Say("trial_word")) // a string always encodes
	return llm.Request{
		Messages: []llm.Message{{Role: llm.RoleUser, Text: v.Say("trial")}},
		Tools: []llm.Tool{{Name: "ready", Description: v.Say("trial_tool"), Parameters: json.RawMessage(
			`{"type":"object","properties":{"word":{"type":"string","description":` + string(word) + `}},"required":["word"],"additionalProperties":false}`)}},
	}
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
		total += v.weigh(it, m)
	}
	return total
}

// weigh estimates how long an entry is as the message that was made of it.
func (v Voice) weigh(it timeline.Entry, m llm.Message) int {
	total := around + tokens(m.Text)
	for _, r := range m.Reasoning {
		total += tokens(string(r.Data))
	}
	for _, c := range m.ToolCalls {
		total += around + tokens(c.ID+c.Name+string(c.Args)+c.Raw)
	}
	if r := m.Result; r != nil {
		total += tokens(r.CallID + r.Name + r.Text)
	}
	for _, f := range shown(it) {
		if v.Shows(f) {
			total += pictureTokens(f)
		}
	}
	return total
}

// shown are the files of an entry that the agent may see.
func shown(it timeline.Entry) []events.File {
	switch {
	case it.Kind == timeline.KindResult:
		var r timeline.Result
		_ = it.Decode(&r) // message says what is wrong with it
		return r.Pictures
	case it.Kind == timeline.KindHeard && it.Event != nil && it.Event.Kind == events.KindMessage:
		var m events.Message
		_ = it.Event.Decode(&m)
		return m.Files
	case it.Kind == timeline.KindHeard && it.Event != nil && it.Event.Kind == events.KindEdited:
		var m events.Edited
		if _ = it.Event.Decode(&m); m.SameFiles {
			return nil // the agent saw them with the message
		}
		return m.Files
	case it.Kind == timeline.KindHeard && it.Event != nil && it.Event.Kind == events.KindCommand:
		var c events.Command
		if _ = it.Event.Decode(&c); c.Code == nil {
			return nil
		}
		return c.Code.Pictures
	case it.Kind == timeline.KindHeard && it.Event != nil && it.Event.Kind == events.KindAvatar:
		var a events.Avatar
		_ = it.Event.Decode(&a)
		return pictured(a)
	}
	return nil
}

// pictured is the picture of an avatar, if there is one.
func pictured(a events.Avatar) []events.File {
	if a.File == nil {
		return nil
	}
	return []events.File{*a.File}
}

// Pictures counts the pictures the agent sees in some entries, and their bytes.
func (v Voice) Pictures(items []timeline.Entry) (count, bytes int) {
	for _, it := range items {
		for _, f := range shown(it) {
			if v.Shows(f) {
				count, bytes = count+1, bytes+int(f.CopySize)
			}
		}
	}
	return count, bytes
}

// pictureTokens counts squares of 28 pixels, as Anthropic does. The others take
// larger ones, and so fewer.
func pictureTokens(f events.File) int {
	const square = 28
	w, h := int(f.Width), int(f.Height)
	if long := max(w, h); long > files.CopySide {
		w, h = w*files.CopySide/long, h*files.CopySide/long
	}
	return (w/square + 1) * (h/square + 1)
}

// tokens takes a Chinese or Japanese character for nine tenths of a token, a Korean
// syllable for one, and four letters for another. Of a Chinese character in running text
// the tokenizers of Qwen, DeepSeek, GLM, MiniMax, Gemma, Llama and OpenAI make 0.6 to 0.9
// of a token; only Mistral's makes up to 1.1. It goes by the most of them: with too high
// an estimate an agent sums up sooner, but with too low a one a model refuses what it is
// sent.
func tokens(s string) int {
	tenths, rest := 0, 0
	for _, r := range s {
		switch {
		case r >= 0xAC00 && r <= 0xD7A3:
			tenths += 10
		case r >= 0x2E80 && r <= 0xFFEF:
			tenths += 9
		default:
			rest += utf8.RuneLen(r)
		}
	}
	return (tenths+9)/10 + (rest+3)/4
}
