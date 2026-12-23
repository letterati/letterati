package prompt

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/timeline"
)

func names(language string) []string {
	var out []string
	for _, t := range texts[language].Templates() {
		if !strings.Contains(t.Name(), ".tmpl") && t.Name() != language {
			out = append(out, t.Name())
		}
	}
	slices.Sort(out)
	return out
}

// Every text exists in every language, and can be written with nothing known
// about the user as well as with everything.
func TestEveryTextInEveryLanguage(t *testing.T) {
	t.Parallel()
	want := names(Languages[0])
	little := memory.Result{Page: memory.Page{Text: "a line", First: 1, Last: 1, Lines: 1}, Found: memory.Found{Total: 1, Shown: 1, Zone: "UTC", Entries: []memory.Past{{Kind: timeline.KindHeard, Text: "hello", Hit: true}}}}
	much := memory.Result{Name: "a trip", Names: []string{"a trip", "a diet"}, Size: 3, Max: 2, Times: 2, Page: memory.Page{Text: "a line", First: 2, Last: 2, Lines: 3, Next: 3, Cut: true}, Found: memory.Found{
		Total: 9, Shown: 2, InSight: 1, Zone: "UTC", Gaps: true, Cut: true,
		Entries: []memory.Past{{Kind: timeline.KindSaid, Text: "hello"}, {Kind: timeline.KindSummary, Text: "a day", Gap: true}},
	}}
	few := rooms.Result{Name: "Voltaire", Names: []string{"Voltaire"}, Page: rooms.Page{Zone: "UTC", Lines: []rooms.Line{{Kind: events.KindMessage, By: "Kim", Text: "hello"}}}}
	many := rooms.Result{
		Name: "Voltaire", Names: []string{"Voltaire", "Ada"}, Size: 2, Max: 1, Room: rooms.Listed{ID: "0123abcd", Topic: "Paint", Stopped: true},
		People: []rooms.Person{{Name: "Kim", User: true}, {Name: "Ada", About: "Paints."}, {Name: "Voltaire"}},
		Listed: []rooms.Listed{{ID: "0123abcd", Topic: "Paint", Names: []string{"Kim"}, Archived: true}, {ID: "4567abcd", Topic: "Food", Stopped: true}},
		Page:   rooms.Page{Zone: "UTC", Before: 7, Cut: true},
	}
	for _, kind := range []string{events.KindMessage, events.KindPass, events.KindJoined, events.KindLeft, events.KindRemoved, events.KindRenamed, events.KindStopped} {
		many.Page.Lines = append(many.Page.Lines, rooms.Line{Kind: kind, By: "Kim", Whom: "Ada", Text: "hello", To: []string{"you", "Ada"}, ToMain: true})
	}
	for _, l := range Languages {
		if got := names(l); !slices.Equal(got, want) {
			t.Errorf("%s has %v, %s has %v", l, got, Languages[0], want)
		}
		for _, v := range []Voice{{Language: l, Name: "Ferney"}, {Language: l, Name: "Ferney", About: "Dry wit.", User: "Kim", Taken: "250", Rooms: true, Others: many.People}} {
			for _, n := range want {
				if n == "change" || strings.HasPrefix(n, "history_") && n != "history_none" {
					continue // parts of others
				}
				for _, w := range []words{
					{When: "now", Memory: little, Room: few, Line: rooms.Line{By: "Kim", Text: "hello"}},
					{When: "now", Text: "hello", To: "Ferney", Sign: "Kim", Place: "a train", Memory: much, Room: many, Line: many.Page.Lines[0]},
				} {
					if w.Text == "" && slices.Contains([]string{"message", "note", "summary", "memory"}, strings.TrimPrefix(n, "room/")) {
						continue // there is always one
					}
					if got := v.write(n, w); strings.TrimSpace(got) != got || got == "" || strings.Contains(got, "\n\n\n") {
						t.Errorf("%s %s: %q", l, n, got)
					}
				}
			}
		}
	}
}

func entry(t *testing.T, kind string, body any) timeline.Entry {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return timeline.Entry{Kind: kind, Body: raw}
}

func heard(t *testing.T, kind string, payload any) timeline.Entry {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return timeline.Entry{Kind: timeline.KindHeard, Event: &events.Event{
		Kind: kind, Payload: raw, At: time.Date(2026, 12, 23, 23, 30, 0, 0, time.UTC), TZ: "Asia/Shanghai",
	}}
}

func TestARequestTellsTheContextInOrder(t *testing.T) {
	t.Parallel()
	v := Voice{Language: "zh-Hans", Name: "Ferney", User: "小林"}
	call := llm.ToolCall{ID: "c", Name: "say", Args: json.RawMessage(`{"text":"你好"}`)}
	req, err := v.Request(timeline.Context{System: "s"}, []timeline.Entry{
		heard(t, events.KindLetter, events.Letter{To: "Ferney", Text: "早。", Sign: "小林", Place: "去青岛的火车上"}),
		entry(t, timeline.KindStep, timeline.Step{Text: " \n", Calls: []llm.ToolCall{call}}),
		entry(t, timeline.KindResult, timeline.Result{CallID: "c", Name: "say", Text: "已经说了。"}),
		entry(t, timeline.KindStep, timeline.Step{}), // nothing left to do
		heard(t, events.KindMessage, events.Message{Text: "在吗"}),
	}, "now")
	if err != nil {
		t.Fatal(err)
	}
	var roles []llm.Role
	for _, m := range req.Messages {
		roles = append(roles, m.Role)
	}
	if want := []llm.Role{llm.RoleUser, llm.RoleAssistant, llm.RoleTool, llm.RoleUser, llm.RoleDeveloper}; !slices.Equal(roles, want) {
		t.Fatalf("roles %v", roles)
	}
	if want := "[2026-12-24 周四 07:30，小林在去青岛的火车上写给你的信]\n致Ferney\n\n早。\n\n小林"; req.Messages[0].Text != want {
		t.Errorf("the letter: %q", req.Messages[0].Text)
	}
	if want := "[2026-12-24 周四 07:30，小林]\n在吗"; req.Messages[3].Text != want {
		t.Errorf("the message: %q", req.Messages[3].Text)
	}
	if req.Messages[1].Text != "" || req.History != 4 {
		t.Errorf("text %q, history %d", req.Messages[1].Text, req.History)
	}
	en := Voice{Language: "en", Name: "Ferney"}
	m, err := en.heard(heard(t, events.KindLetter, events.Letter{To: "Ferney"}).Event)
	if want := "[2026-12-24 Thu 07:30, the user woke you without writing a letter]"; err != nil || m.Text != want {
		t.Errorf("no letter: %q %v", m.Text, err)
	}
}
