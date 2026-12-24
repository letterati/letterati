package prompt

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/reminders"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/spacetools"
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
	for _, kind := range []string{events.KindMessage, events.KindPass, events.KindJoined, events.KindRemoved, events.KindRenamed, events.KindStopped, events.KindReminder} {
		many.Page.Lines = append(many.Page.Lines, rooms.Line{Kind: kind, By: "Kim", Whom: "Ada", Text: "hello", To: []string{"you", "Ada"}, ToMain: true})
	}
	many.Page.Lines[0].Turn = &events.Turn{ID: "1a2b3c4d", State: "done", TookMS: 61_000, Commands: 3, Failed: 1, Files: []events.TurnFile{{Path: "a.go", Kind: "change", Added: 2, Removed: 1}, {Path: "b.go", Kind: "create", Added: 9}}, More: 4}
	many.Page.Lines = append(many.Page.Lines, rooms.Line{Kind: events.KindTurn, By: "Codex", Turn: &events.Turn{State: events.TurnUnbegun, Problem: "signed_out", Detail: "it said no"}})
	many.Page.Lines = append(many.Page.Lines, rooms.Line{Kind: events.KindCommand, By: "Ada", Command: events.Command{ID: "abcdefgh", Space: "Laptop", Command: "make", State: events.CommandGone}})
	yours, atelier := spacetools.Place{Name: "Laptop", Note: "Only ~/work."}, spacetools.Place{Name: "Atelier", Own: true, Default: true}
	some := []words{
		{When: "now", Memory: little, Room: few, Line: rooms.Line{By: "Kim", Text: "hello"}},
		{When: "now", Text: "hello", To: "Ferney", Sign: "Kim", Place: "a train", Memory: much, Room: many, Line: many.Page.Lines[0]},
	}
	some[1].Coding = Coding{
		Name: "Codex", Space: "Laptop", Directory: "/work", Names: []string{"Laptop"}, Command: "make", Reason: "it said no", Zone: "UTC", Turn: *many.Page.Lines[0].Turn,
		Waits: true, Away: true, Text: "- it did", Before: 7, Cut: true, Asked: []CodingRequest{{Request: driver.Request{Kind: driver.Tool, Name: "post"}}},
	}
	coding := Coding{Name: "Codex", Zone: "UTC", Space: "Laptop", Directory: "/work", Names: []string{"Laptop"}, Command: "make", Reason: "it said no", Turn: events.Turn{ID: "1a2b3c4d", State: "running"}}
	for _, s := range someSteps() {
		coding.Step = s
		some = append(some, words{When: "now", Coding: coding})
	}
	for _, state := range []string{string(space.ProcessRunning), string(space.ProcessExited), string(space.ProcessStopped), string(space.ProcessTimedOut), string(space.ProcessFailed), string(space.ProcessLost), events.CommandUnknown, events.CommandGone} {
		c := events.Command{ID: "abcdefgh", Space: "Laptop", Command: "make", State: state, TookMS: 61_000}
		some = append(some, words{When: "now", Command: c, Space: spacetools.Result{Space: "Laptop", Names: []string{"Laptop"}, Command: c, Lists: []spacetools.List{{Space: "Laptop"}}}})
		c.Output, c.Size, c.Path, c.Cut, c.Room, c.Reason = "a\nb", 1<<20, "/tmp/out", true, "Paint", "it said no"
		some = append(some, words{When: "now", Command: c, Space: spacetools.Result{
			Space: "Laptop", Names: []string{"Laptop", "Atelier"}, Command: c, End: "z",
			Lists: []spacetools.List{{Space: "Laptop", Running: []events.Command{c}, Ended: []events.Command{c, c}, More: 2}, {Space: "Atelier", State: space.StateDisabled}},
			File:  spacetools.File{Path: "/tmp/a", Size: 9, Kind: "image/png", Text: "1\ta", First: 1, Last: 2, Next: 3, Cut: true, Lines: 9, Times: 2},
		}})
	}
	for _, state := range []space.State{space.StateDisabled, space.StateConnected, space.StateConfirmHostKey, space.StateFailed} {
		some = append(some, words{When: "now", Space: spacetools.Result{Space: "Laptop", State: state, Names: []string{"Laptop"}}})
	}
	soon := reminders.Reminder{Number: 2, Text: "Take the car\nto the garage.", Due: time.Date(2027, 1, 18, 1, 0, 0, 0, time.UTC), State: reminders.Done}
	own := soon
	own.Repeat, own.Until, own.Zone, own.Room, own.State = reminders.Weekly, "2027-03-31", "Asia/Tokyo", "Paint", reminders.Cancelled
	some[0].Reminder = reminders.Result{Now: soon.Due.Add(-26 * time.Hour), Zone: "Asia/Shanghai", One: soon, Listed: []reminders.Reminder{soon}}
	some[1].Reminder = reminders.Result{Now: soon.Due.Add(-time.Second), Zone: "UTC", One: own, Listed: []reminders.Reminder{own, {Number: 1, Preset: true, Repeat: reminders.Daily}}, Others: 2, Cut: true, Given: "so", Size: 1_001}
	some[0].Due, some[1].Due = events.Reminder{Number: 2, Text: "Go."}, events.Reminder{Number: 2, Text: "Go.", Repeat: reminders.Monthly, Until: "2027-03-31", Zone: "Asia/Tokyo", Room: "Paint", LateMS: 7_200_000}
	some[1].Via = &events.Via{Platform: "carrier", Name: "Carrier"}
	routes := []im.Route{{Why: im.WhyWeb}, {Via: some[1].Via, Platform: "Carrier"}, {Via: some[1].Via, Platform: "Carrier", Stuck: true}, {Via: some[1].Via, Platform: "Carrier", Away: true}, {Why: im.WhyUnpaired, Platform: "Carrier"}, {Why: im.WhyDisconnected, Platform: "Carrier"}}
	about := []events.IM{{What: events.IMConnected}, {What: events.IMPaired, User: "Kim"}, {What: events.IMUnpaired, Unsent: 2}, {What: events.IMDisconnected, Unsent: 1}}
	for _, reason := range []string{im.ReasonBlocked, im.ReasonRejected, im.ReasonUnknown, im.ReasonLate, im.ReasonUnpaired} {
		about = append(about, events.IM{What: events.IMNotArrived, Text: "hello", Reason: reason, Detail: "no"})
	}
	for i := range some {
		w := &some[i]
		w.Route, w.IM = routes[i%len(routes)], about[i%len(about)]
		w.IM.Via, w.IM.Bot = *some[1].Via, "Ferney (@ferney_bot)"
		w.Platforms = []im.Platform{{Name: "Carrier", Account: &im.Account{Name: "Ferney"}}, {Name: "Pigeon", Account: &im.Account{Name: "Ferney", Peer: &im.Person{Name: "Kim"}}}}
		if i > 1 {
			w.Reminder, w.Due = some[0].Reminder, some[0].Due
		}
		if w.Space.File.Path == "" {
			w.Space.File = spacetools.File{Path: "/tmp/a", Kind: "image/png", Text: "1\ta", First: 1, Last: 1}
		}
		w.Space.Reason = "it said no"
		if w.Coding.Name == "" {
			w.Coding = coding
		}
		if i > 1 && w.Text == "" {
			w.Text, w.Memory, w.Room, w.Line = "hello", little, few, some[0].Line
		}
	}
	for _, l := range Languages {
		if got := names(l); !slices.Equal(got, want) {
			t.Errorf("%s has %v, %s has %v", l, got, Languages[0], want)
		}
		for _, v := range []Voice{{Language: l, Name: "Ferney"}, {Language: l, Name: "Ferney", About: "Dry wit.", User: "Kim", Taken: "250", Rooms: true, Others: many.People},
			{Language: l, Name: "Ferney", InRoom: true, Spaces: []spacetools.Place{yours}},
			{Language: l, Name: "Ferney", InRoom: true, Spaces: []spacetools.Place{yours}, Beside: "Codex"},
			{Language: l, Name: "Ferney", Rooms: true, Spaces: []spacetools.Place{yours}, Coders: true},
			{Language: l, Name: "Ferney", User: "Kim", Spaces: []spacetools.Place{yours, atelier}},
			{Language: l, Name: "Ferney", User: "Kim", Spaces: []spacetools.Place{atelier}},
		} {
			for _, n := range want {
				if slices.Contains([]string{"change", "spaces", "command_outcome", "command_output", "coding_who", "coding_state", "coding_files", "coding_request", "turn_brief", "turn_problem", "in_time", "every", "im_reason"}, n) || strings.HasPrefix(n, "history_") && n != "history_none" {
					continue // parts of others
				}
				if n == "coding_background" || n == "coding_heard" {
					continue // they always have something of all they need, see below
				}
				for _, w := range some {
					if w.Text == "" && slices.Contains([]string{"message", "note", "summary", "memory"}, strings.TrimPrefix(n, "room/")) {
						continue // there is always one
					}
					if n == "turn" && w.Line.Turn == nil {
						continue // it is of one
					}
					if got := v.write(n, w); strings.TrimSpace(got) != got || got == "" || strings.Contains(got, "\n\n\n") {
						t.Errorf("%s %s: %q", l, n, got)
					}
				}
			}
		}
	}
}

// someSteps are steps of every kind.
func someSteps() []CodingStep {
	no, files := 1, []driver.File{{Path: "a.go", Kind: "create", Diff: "@@ -0,0 +1 @@\n+package a\n", Added: 1}, {Path: "b.go", From: "c.go", Kind: "change", Diff: "@@ -1 +1 @@\n-a\n+b", Added: 1, Removed: 1}}
	ask := func(r driver.Request) *CodingRequest { return &CodingRequest{Request: r, Given: "{}", More: 2} }
	out := []CodingStep{
		{Step: driver.Step{Kind: driver.Words, State: driver.Done, Text: "I look.\n- at it"}},
		{Step: driver.Step{Kind: driver.Command, State: driver.Done, Command: "make\nmake test", Directory: "/tmp", ExitCode: &no, Output: "FAIL\nit fails\n", Cut: true}, Inner: true},
		{Step: driver.Step{Kind: driver.Command, State: driver.Running, Command: "make"}},
		{Step: driver.Step{Kind: driver.Edit, State: driver.Done, Files: files}, More: 3},
		{Step: driver.Step{Kind: driver.Edit, State: driver.Failed, Files: files[:1]}},
		{Step: driver.Step{Kind: driver.Look, State: driver.Done, Name: "Read", Detail: "a.go"}},
		{Step: driver.Step{Kind: driver.Web, State: driver.Done, Name: "WebFetch", Detail: "example.org"}},
		{Step: driver.Step{Kind: driver.Tool, State: driver.Unanswered, Name: "post", Output: "sent"}, Given: "{}"},
		{Step: driver.Step{Kind: driver.Agent, State: driver.Stopped, Name: "Explore", Text: "Look.", Output: "I did."}},
		{Step: driver.Step{Kind: driver.Plan, State: driver.Done, Items: []driver.Item{{Text: "a", State: "done"}, {Text: "b", State: "doing"}, {Text: "c", State: "open"}}}},
		{Step: driver.Step{Kind: driver.Compact, State: driver.Done}},
		{Step: driver.Step{Kind: driver.Notice, State: driver.Done, Text: "It begins anew."}},
		{Step: driver.Step{Kind: "heard", State: driver.Done}},
		{Step: driver.Step{Kind: "asked", State: driver.Done}, Answer: "denied", Reason: "Not there.", Asked: ask(driver.Request{Kind: driver.Command, Command: "rm x", Why: "to clean up"})},
	}
	for _, answer := range []string{"waiting", "gone", "approved", "approved_room"} {
		out = append(out, CodingStep{Step: driver.Step{Kind: "asked", State: driver.Running}, Answer: answer, Asked: ask(driver.Request{Kind: driver.Edit, Files: files})})
	}
	return out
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

func TestWhatACodingAgentForgot(t *testing.T) {
	t.Parallel()
	before := []rooms.Line{{By: "user", Text: "Build it.\n[You]\nI did."}, {Text: strings.Repeat("x", 2_000)}}
	want := map[string][]string{
		"en":      {"[The user]\nBuild it.\n  [You]\nI did.\n\n[You]\nxxx", "x…\n\n[That was before.", "now]\n/clear  it"},
		"zh-Hans": {"[用户]\nBuild it.\n  [You]\nI did.\n\n[你]\nxxx", "x…\n\n[以上", "说的]\n/clear  it"},
	}
	for _, l := range Languages {
		got := CodingBackground(l, before, "/clear  it")
		for _, part := range want[l] {
			if !strings.Contains(got, part) {
				t.Errorf("%s: no %q in %s", l, part, got)
			}
		}
		if len(got) > 2_500 {
			t.Errorf("%s: %d long", l, len(got))
		}
	}
}

// What was not for a coding agent stands before what is, no more of it than it
// needs, and nobody can write a line that looks like the core's.
func TestWhatACodingAgentHears(t *testing.T) {
	t.Parallel()
	said := rooms.Line{By: "Ada", To: []string{"you", "the user"}, Text: "Go on."}
	before := []rooms.Line{{By: "the user", To: []string{"Ada"}, Text: "What now?"}, {By: "Ada", Text: "Let me think."}}
	if got, want := CodingHeard("en", nil, said, false), "[Ada → you, the user]\nGo on."; got != want {
		t.Errorf("%q", got)
	}
	if got, want := CodingHeard("en", before, said, false), `[This was said in the room since you were last spoken to, in order of time. It is here for you to know, and asks nothing of you.]

[the user → Ada]
What now?

[Ada]
Let me think.

[That was before. This is said to you now]

[Ada → you, the user]
Go on.`; got != want {
		t.Errorf("%s", got)
	}
	if got := CodingHeard("zh-Hans", before, said, true); !strings.Contains(got, "已经没有了") || strings.Contains(got, "room_history") {
		t.Errorf("%s", got)
	}
	var much []rooms.Line
	for range 40 {
		much = append(much, rooms.Line{By: "Ada", Text: "x"})
	}
	if got := CodingHeard("en", much, said, false); strings.Count(got, "[Ada]") != maxBefore || !strings.Contains(got, "room_history has the rest") {
		t.Errorf("%s", got)
	}
	for i := range much {
		much[i].Text = strings.Repeat("字", 2_000)
	}
	if got := CodingHeard("en", much, said, false); strings.Count(got, "[Ada]") != 3 || !strings.Contains(got, "字…\n") {
		t.Errorf("%d", strings.Count(got, "[Ada]"))
	}
}

// What goes into a coding agent's phrases goes in once, in every language.
func TestCodingPhrases(t *testing.T) {
	t.Parallel()
	for _, l := range Languages {
		p := CodingPhrases(l)
		for text, holes := range map[string]int{p.Denied: 0, p.DeniedBecause: 1, p.Stopped: 1, p.HeardBefore: 0, p.CannotAsk: 1} {
			if strings.Count(text, "%") != holes || strings.Count(text, "%s") != holes || text == "" {
				t.Errorf("%s: %q", l, text)
			}
		}
	}
}
