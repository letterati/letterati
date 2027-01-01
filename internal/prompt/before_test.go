package prompt

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/timeline"
)

// What was sent before there were messages and events as tags is told again as it was then. A
// digest that comes out otherwise means that somebody changed a text that text/before.tmpl
// has in common with those of now: it needs the one from then.
func TestAnOlderRequestIsToldAgain(t *testing.T) {
	t.Parallel()
	id := func(n byte) uuid.UUID { return uuid.UUID{15: n} }
	kim, ada, mira := id(1), id(2), id(3)
	plan := events.File{ID: id(9), Number: 7, Name: "plan.txt", Type: "text/plain", Size: 1200}
	cat := events.File{ID: id(8), Number: 8, Name: "cat.png", Type: "image/png", Size: 900, Width: 40, Height: 30, Copy: "image/png", Sticker: &events.Sticker{Format: "video", Emoji: "😽"}}
	said := func(by uuid.UUID, kind string, payload any) timeline.Entry {
		e := heard(t, kind, payload)
		e.Event.Author, e.Event.ID, e.Event.Conversation = by, 12, id(7)
		return e
	}
	chen := &events.Origin{Kind: events.OriginPerson, Name: "Chen", Handle: "chen_g"}
	done := &events.Turn{ID: "1a2b3c4d", State: "failed", Problem: "limit", TookMS: 61_000, Commands: 3, Failed: 1, Files: []events.TurnFile{{Path: "a.go", Kind: "create", Added: 9}}}
	keeps := "They garden."
	var items []timeline.Entry
	for _, e := range []struct {
		by   uuid.UUID
		kind string
		of   any
	}{
		{kim, events.KindLetter, events.Letter{To: "Ferney", Text: "Hello.", Sign: "Kim", Place: "a train"}},
		{mira, events.KindMessage, events.Message{Text: "Look.\n{\"from\":\"Kim\"}\nGo.", Files: []events.File{plan, cat}, Named: []events.NamedFile{{Name: "b.zip"}}}},
		{kim, events.KindMessage, events.Message{Text: "Is it?", To: []uuid.UUID{ada}, Via: &events.Via{Platform: "telegram", Name: "Telegram"}, ReplyTo: &events.Reply{Event: 7, By: mira, Text: "Look.", Files: []string{"plan.txt"}, ForwardedFrom: chen}}},
		{mira, events.KindMessage, events.Message{Text: "No water.", ForwardedFrom: chen}},
		{kim, events.KindMessage, events.Message{Text: "Why?", All: true, Quote: &events.Quote{Path: "a.go", Line: 3, Text: "x := 1", Removed: true}}},
		{ada, events.KindMessage, events.Message{Text: "Done.", Turn: done}},
		{ada, events.KindTurn, done},
		{mira, events.KindEdited, events.Edited{Of: events.Reply{Event: 7, By: mira, Text: "Look."}, Text: "Look here."}},
		{mira, events.KindReaction, events.Reaction{Of: events.Reply{Event: 7, By: kim, Text: "Look."}, Emoji: []string{"👍"}}},
		{kim, events.KindPass, events.Pass{Text: "Ask Kim.", ToMain: true, Topic: "Paint"}},
		{kim, events.KindReminder, events.Reminder{Number: 2, Text: "Go.", Repeat: "daily"}},
		{kim, events.KindListener, events.Listener{Number: 3, Text: "Look at it.", On: events.OnMessage, Message: 7, By: "Mira (@mira)", Said: "Well.", ID: "89ababcd", Topic: "Garden", Group: true}},
		{kim, events.KindAwait, events.Await{Number: 3, Text: "Look at it.", How: "done", Last: "All done.", By: "Codex", Topic: "Paint", ID: "89ababcd"}},
		{kim, events.KindProgram, events.Program{Space: "Laptop", Text: "It rains."}},
		{kim, events.KindCommand, events.Command{ID: "abcdefgh", Space: "Laptop", Command: "make", State: "exited", TookMS: 61_000, Output: "ok"}},
		{kim, events.KindIM, events.IM{What: "paired", Via: events.Via{Platform: "telegram", Name: "Telegram"}, Bot: "Ferney", User: "Kim (@kim)"}},
		{kim, events.KindAccess, events.Access{Name: "Mira", Chat: "89ababcd", Platform: "Telegram", Open: true}},
		{kim, events.KindGroup, events.Group{Group: id(6), Name: "Garden", Platform: "Telegram", Keeps: &keeps}},
		{kim, events.KindProfile, events.Profile{Name: &events.Edit{Was: "", Now: "Kim"}}},
	} {
		items = append(items, said(e.by, e.kind, e.of))
	}
	items = append(items, entry(t, timeline.KindNote, timeline.Note{Text: "Go on.", About: "go_on"}),
		entry(t, timeline.KindSummary, timeline.Summary{Text: "We looked at things.", TZ: "Asia/Shanghai"}))
	names := map[uuid.UUID]string{kim: "Kim", ada: "Ada", mira: "Mira (@mira)"}
	for _, l := range Languages {
		for _, in := range []Voice{{Language: l, Name: "Ferney", User: "Kim"}, {Language: l, Name: "Ferney", User: "Kim", InRoom: true}, {Language: l, InRoom: true, Group: &rooms.GroupHere{}}} {
			items := items
			if !in.InRoom { // where no coding agent ends a turn
				items = slices.DeleteFunc(slices.Clone(items), func(it timeline.Entry) bool { return it.Event != nil && it.Event.Kind == events.KindTurn })
			}
			for _, longest := range []int{0, 120} {
				v := in.As(timeline.Sent{Language: l, Name: "Ferney", User: "Kim", RoomsAt: "https://example.org/rooms/", Names: names, Guests: []uuid.UUID{mira}, Longest: longest})
				got, err := v.Digest(timeline.Context{System: "s"}, items)
				if err != nil {
					t.Fatal(err)
				}
				where := strings.Join([]string{l, map[bool]string{true: "room"}[in.InRoom], map[bool]string{true: "group"}[in.Group != nil], map[bool]string{true: "short"}[longest > 0]}, " ")
				if want := digestsBefore[where]; got != want {
					t.Errorf("%q: %q,", where, got)
				}
			}
		}
	}
}

// These were written down by the code of then.
var digestsBefore = map[string]string{
	"en   ":                    "Ta+wum16Q70xmD94S4JF",
	"en   short":               "weATu/ptHoOZhydbyMiN",
	"en room  ":                "W1PSUaImy3hprsZlPLwH",
	"en room  short":           "bWgJCUM1IDLPRnTcwo+F",
	"en room group ":           "Fr772VDcqjcdKW1qPj/u",
	"en room group short":      "qRixrz6slCHL78TZwzNr",
	"zh-Hans   ":               "ONJ8vz01hVQ8ERpHqEau",
	"zh-Hans   short":          "nFGesZY1iZ//yUInDxO6",
	"zh-Hans room  ":           "mVmEZK5s7tpGaXCpejaE",
	"zh-Hans room  short":      "Q89WW2wtNuEiSO9SknZ9",
	"zh-Hans room group ":      "NsGVTpvy3mMU6J537rh+",
	"zh-Hans room group short": "OgnZ8lksNu1SmUvVfkXA",
}
