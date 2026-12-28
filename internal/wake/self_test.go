package wake_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/reminders"
)

// becomes is a call of an agent that changes who it is; nil stays.
func becomes(name, user, from, to any) llm.ToolCall {
	return call("change_self", map[string]any{"name": name, "user_name": user, "old_text": from, "new_text": to})
}

func (h *house) changes(name string, to agents.Self) {
	h.t.Helper()
	if err := h.agents.Change(h.t.Context(), h.ids[name], to, nil, h.home(name).Version); err != nil {
		h.t.Fatal(err)
	}
}

// known says that a name is to be another one of somebody who has a mind already.
func (h *house) known(name, before string) {
	h.world.mu.Lock()
	defer h.world.mu.Unlock()
	h.others[name] = h.others[before]
}

// results are what an agent was answered by a tool, in a request.
func results(req llm.Request, tool string) (out []string) {
	for _, m := range req.Messages {
		if m.Result != nil && m.Result.Name == tool {
			out = append(out, m.Result.Text)
		}
	}
	return out
}

// What the user changes counts from the next wake and is told once, at home. The
// others hear of a new name where they are, and nobody wakes for any of it.
func TestTheUserChangesAnAgent(t *testing.T) {
	h := newHouse(t, "Ada", "Bea", "Cleo")
	home, room := h.home("Ada").Conversation, h.open("Paint the wall.", "Ada", "Bea")
	away := h.open("Long ago.", "Ada", "Cleo")
	h.passed()
	if err := h.rooms.Archive(t.Context(), away); err != nil {
		t.Fatal(err)
	}
	asked := func() int { return len(h.asked("Ada")) + len(h.asked("Bea")) + len(h.asked("Cleo")) }
	before := asked()
	h.changes("Ada", agents.Self{Name: " Ferney ", About: "Dry wit.", UserName: "Wren"})
	h.changes("Ada", agents.Self{Name: "Ferney", About: "Dry wit.", UserName: "Wren"}) // the page did not hear of it
	h.passed()
	if n := asked(); n != before {
		t.Errorf("%d calls to a model for it", n-before)
	}
	if h.talk(home) != "Kim named" || h.talk(room) != "Kim: Paint the wall.|Kim named" || h.talk(away) != "Kim: Long ago." {
		t.Errorf("at home %s, in the room %s, in the archived one %s", h.talk(home), h.talk(room), h.talk(away))
	}

	h.known("Ferney", "Ada")
	h.tells(home, "Hello.")
	h.asks(room, "Hello.")
	h.passed()
	ada := h.asked("Ada")
	i := len(ada) - 1
	for inRoom(ada[i]) {
		i--
	}
	if got := ada[i].System; !strings.HasPrefix(got, "You are Ferney.\n\n# Who you are\n\nDry wit.") {
		t.Errorf("at home it is told %.200s", got)
	}
	const note = "Kim has changed this about you:\n- You were called Ada and are called Ferney now.\n- The words on who you are, which stand at the very beginning, were written anew.\n- Kim wants to be called “Wren” by you."
	if got := all(ada[i]); strings.Count(got, note) != 1 || strings.Count(got, "Dry wit") != 1 {
		t.Errorf("at home it sees %s", got)
	}
	for i = len(ada) - 1; !inRoom(ada[i]); {
		i--
	}
	if got := ada[i]; !strings.HasPrefix(got.System, "You are Ferney.") || strings.Contains(all(got), "is now called") {
		t.Errorf("in the room it is told %.200s and sees %s", got.System, all(got))
	}
	if got := all(latest(h.asked("Bea"))); strings.Count(got, ", Ada is now called Ferney]") != 1 {
		t.Errorf("Bea sees %s", got)
	}
	if got := latest(h.asked("Cleo")); strings.Contains(all(got), "Ferney") {
		t.Errorf("Cleo sees %s", all(got))
	}

	// Without words on who it is, and without a name for the user.
	h.changes("Ada", agents.Self{Name: "Ferney"})
	h.tells(home, "Once more.")
	h.passed()
	if got := latest(h.asked("Ada")); strings.Contains(got.System, "# Who you are") || !strings.Contains(all(got), "- The words on who you are were taken out.\n- You have no other name for Kim any more.") {
		t.Errorf("it is told %.200s and sees %s", got.System, all(got))
	}
}

// A wake ends as it began, whatever the user changes meanwhile; and what the
// agent wants to change then does not write over that.
func TestAnAgentIsChangedWhileItThinks(t *testing.T) {
	h := newHouse(t, "Ada")
	home := h.home("Ada").Conversation
	h.mind("Ada", "home: Think.", becomes("Voltaire", nil, nil, nil), say("Hm."))
	h.mu.Lock()
	h.before = func(_ context.Context, _ string, _ llm.Request) error {
		if h.home("Ada").Version == 1 {
			h.known("Ferney", "Ada")
			h.changes("Ada", agents.Self{Name: "Ferney", About: "Dry wit.", UserName: "Kim"})
		}
		return nil
	}
	h.mu.Unlock()
	was := len(h.asked("Ada"))
	h.tells(home, "Think.")
	h.passed()
	for _, req := range h.asked("Ada")[was:] {
		if !strings.HasPrefix(req.System, "You are Ada.") || strings.Contains(all(req), "has changed this about you") {
			t.Errorf("in the same wake it is told %.100s and sees %s", req.System, all(req))
		}
	}
	if got := results(latest(h.asked("Ada")), "change_self"); len(got) != 1 || !strings.HasPrefix(got[0], "Nothing changed: Kim has just changed something about you.") {
		t.Errorf("it is answered %q", got)
	}
	h.tells(home, "And now?")
	h.passed()
	if got := latest(h.asked("Ada")); !strings.HasPrefix(got.System, "You are Ferney.") || strings.Count(all(got), "has changed this about you") != 1 {
		t.Errorf("then it is told %.100s and sees %s", got.System, all(got))
	}
}

func TestAnAgentChangesItself(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	home := h.home("Ada").Conversation
	room := h.open("Who are you?", "Ada", "Bea")
	h.passed()
	if got := toolNames(latest(h.asked("Ada"))); strings.Contains(got, "change_self") {
		t.Errorf("in a room she can %s", got)
	}
	h.mind("Ada", "room: Call yourself Eve.", becomes("Eve", nil, nil, nil))
	h.tells(room, "Call yourself Eve.", "Ada")
	h.passed()
	if a := h.home("Ada"); a.Name != "Ada" || a.Version != 1 {
		t.Fatalf("in a room she became %+v", a)
	}

	h.known("Ferney", "Ada")
	first := becomes("Ferney", "Wren", "About Ada.", "I like rain.")
	next := becomes(nil, nil, nil, "And snow.")
	next.ID = "next"
	h.mind("Ada", "home: Who are you?", first, next, say("Ferney."))
	h.tells(home, "Who are you?")
	h.passed()
	a := h.home("Ada")
	if a.Name != "Ferney" || a.UserName != "Wren" || a.About != "I like rain.\nAnd snow." || a.Version != 3 {
		t.Errorf("she is %+v", a)
	}
	ada := latest(h.asked("Ada"))
	if got := results(ada, "change_self"); len(got) != 2 || !strings.HasPrefix(got[0], "Written down. It counts from your next wake") || !strings.HasPrefix(ada.System, "You are Ada.") {
		t.Errorf("she is told %.100s and answered %q", ada.System, got)
	}
	if got := h.talk(room); !strings.HasSuffix(got, "|Ada named") {
		t.Errorf("in the room %s", got)
	}
	versions, err := h.agents.Versions(t.Context(), a.ID)
	if err != nil || len(versions) != 3 || !versions[0].BySelf || versions[2].BySelf || versions[2].Self != (agents.Self{Name: "Ada", About: "About Ada.", UserName: "Kim"}) {
		t.Errorf("versions %+v %v", versions, err)
	}

	// What cannot be done says why, and is told apart from what the user did.
	h.mind("Ada", "home: Again.", becomes("two\nlines", nil, nil, nil))
	h.tells(home, "Again.")
	h.passed()
	ada = latest(h.asked("Ada"))
	if got := results(ada, "change_self"); !strings.HasPrefix(ada.System, "You are Ferney.") || !strings.HasPrefix(got[len(got)-1], "Nothing changed: a name has to fit on one line") || strings.Contains(all(ada), "has changed this about you") {
		t.Errorf("she is told %.100s and answered %q", ada.System, got)
	}
	for _, each := range []struct {
		call llm.ToolCall
		want string
	}{
		{becomes("Ferney", "Wren", "", ""), "Nothing changed: that is how it is already."},
		{becomes(" bea", nil, nil, "And hail."), "Nothing changed: another agent is called that already."},
		{becomes(nil, nil, "I like fog.", "I like hail."), "Nothing changed: old_text does not occur in the words on who you are. It has to match"},
		{becomes(nil, 7, nil, nil), "Not run: the arguments"},
	} {
		h.mind("Ada", "home: "+each.want+"?", each.call)
		h.tells(home, each.want+"?")
		h.passed()
		got := results(latest(h.asked("Ada")), "change_self")
		if !strings.HasPrefix(got[len(got)-1], each.want) {
			t.Errorf("%s: %q", each.call.Args, got[len(got)-1])
		}
	}
}

// A handle is no part of who an agent is: it hears of it when it next wakes, without a
// wake for it, and nothing else about it is new.
func TestAnAgentHearsOfItsHandle(t *testing.T) {
	h := newHouse(t, "Ada")
	before := len(h.asked("Ada"))
	handle := "ada-1"
	if err := h.agents.Change(t.Context(), h.ids["Ada"], agents.Self{Name: "Ada", About: "About Ada.", UserName: "Kim"}, &handle, 1); err != nil {
		t.Fatal(err)
	}
	h.passed()
	if n := len(h.asked("Ada")); n != before {
		t.Errorf("%d calls to a model for it", n-before)
	}
	h.tells(h.home("Ada").Conversation, "Who are you?")
	h.passed()
	if got := all(latest(h.asked("Ada"))); !strings.Contains(got, "Kim has changed this about you:\n- Your handle is @ada-1 now.") || strings.Contains(got, "refuses them") {
		t.Errorf("she is told %s", got)
	}
}

func TestWhatAnAgentCannotBecome(t *testing.T) {
	h := newHouse(t, "Ada")
	a := h.home("Ada")
	for _, bad := range []agents.Self{{Name: " "}, {Name: "a\nb"}, {Name: strings.Repeat("x", 61)}, {Name: "Ada", UserName: "a\nb"}, {Name: "Ada", About: strings.Repeat("x", 50_001)}} {
		if err := h.agents.Change(t.Context(), a.ID, bad, nil, a.Version); !errors.Is(err, agents.ErrInvalid) {
			t.Errorf("%.20q: %v", bad.Name, err)
		}
	}
	if err := h.agents.Change(t.Context(), a.ID, agents.Self{Name: "Eve"}, nil, a.Version+1); !errors.Is(err, agents.ErrMoved) {
		t.Errorf("from another version: %v", err)
	}
	if err := h.agents.Change(t.Context(), a.Conversation, agents.Self{Name: "Eve"}, nil, 1); !errors.Is(err, agents.ErrNobody) {
		t.Errorf("nobody: %v", err)
	}
	if n := h.count("SELECT count(*) FROM agent_versions"); n != 1 {
		t.Errorf("%d versions", n)
	}
	// What an agent calls the user is between the two: their name is their own.
	h.changes("Ada", agents.Self{Name: "Ada", UserName: "Wren"})
	if n := h.count("SELECT count(*) FROM persons WHERE kind = 'user' AND name = 'Kim'"); n != 1 {
		t.Error("the user has another name")
	}
}

// Going back is a change like any other: it has a version of its own, writes over nothing
// that whoever does it has not seen, and the agent hears what is different by it.
func TestAnAgentIsWhatItWas(t *testing.T) {
	h := newHouse(t, "Ada")
	a := h.home("Ada")
	home := a.Conversation
	h.changes("Ada", agents.Self{Name: "Ada", About: "About Ada. I like rain.", UserName: "Wren"})
	if err := h.agents.Restore(t.Context(), a.ID, 1, 1); !errors.Is(err, agents.ErrMoved) {
		t.Errorf("from another version: %v", err)
	}
	if err := h.agents.Restore(t.Context(), a.ID, 7, 2); !errors.Is(err, agents.ErrNoVersion) {
		t.Errorf("to no version: %v", err)
	}
	if err := h.agents.Restore(t.Context(), a.ID, 1, 2); err != nil {
		t.Fatal(err)
	}
	if now := h.home("Ada"); now.Self() != a.Self() || now.Version != 3 {
		t.Errorf("she is %+v", now)
	}

	back := func(id string, to int) llm.ToolCall {
		c := call("change_self", map[string]any{"name": nil, "user_name": nil, "old_text": nil, "new_text": nil, "restore": to})
		c.ID = id
		return c
	}
	h.mind("Ada", "home: Who were you?", back("look", 0), back("none", 9), back("back", 2), say("Somebody."))
	h.tells(home, "Who were you?")
	h.passed()
	req := latest(h.asked("Ada"))
	if got := all(req); !strings.Contains(got, "Kim has changed this about you, by going back to version 1:\n- The words on who you are changed here:\n  - Taken out: I like rain.\n- Kim wants to be called “Kim” by you. It was “Wren” before.") {
		t.Errorf("she sees %s", got)
	}
	got := results(req, "change_self")
	if len(got) != 3 || !strings.Contains(got[0], "Version 3, ") || !strings.Contains(got[0], "by Kim, going back to version 1: as you are now.") || !strings.Contains(got[0], "\n  - Taken out: I like rain.") ||
		!strings.HasPrefix(got[1], "Nothing changed: there is no such version.") || !strings.HasPrefix(got[2], "You went back to version 2, ") || !strings.Contains(got[2], ", by Kim. The words on who you are begin:\n  About Ada. I like rain.\n") {
		t.Errorf("she is answered %q", got)
	}
	versions, err := h.agents.Versions(t.Context(), a.ID)
	if err != nil || len(versions) != 4 || !versions[0].BySelf || versions[0].Restored != 2 || versions[0].UserName != "Wren" || versions[1].Restored != 1 || versions[1].BySelf {
		t.Errorf("versions %+v %v", versions, err)
	}
}

func TestTheUserChoosesAColour(t *testing.T) {
	h := newHouse(t, "Ada")
	a, before := h.home("Ada"), len(h.asked("Ada"))
	is := func(hue int) bool {
		return h.count("SELECT count(*) FROM agents WHERE COALESCE(hue, -1) = "+strconv.Itoa(hue)) == 1
	}
	blue, much := 250, 360
	if err := h.agents.Recolour(t.Context(), a.ID, &much); !errors.Is(err, agents.ErrInvalid) {
		t.Errorf("no hue: %v", err)
	}
	for range 2 {
		if err := h.agents.Recolour(t.Context(), a.ID, &blue); err != nil {
			t.Fatal(err)
		}
	}
	h.passed()
	if n := len(h.asked("Ada")); n != before || !is(blue) {
		t.Errorf("%d calls to a model for it, or not blue", n-before)
	}
	h.mind("Ada", "home: Without, please.", call("change_self", map[string]any{"hue": -1}), call("change_self", map[string]any{"hue": nil}))
	h.tells(a.Conversation, "Without, please.")
	h.passed()
	if got := all(latest(h.asked("Ada"))); strings.Count(got, "- Your colour is hue 250 now.") != 1 || !strings.Contains(got, "Name: Ada\n") || !strings.Contains(got, "Colour: none\n") || !is(-1) {
		t.Errorf("she has a colour, or sees %s", got)
	}
}

// Until the user says where they live, times go by where they last were, and an agent that
// is not told would take those before and after for the same.
func TestTheUserIsInAnotherZone(t *testing.T) {
	h := newHouse(t, "Ada")
	home := h.home("Ada").Conversation
	says := func(text, zone string) string {
		t.Helper()
		if err := h.agents.Say(t.Context(), agents.Said{Conversation: home, ID: uuid.New(), Text: text, TZ: zone}); err != nil {
			t.Fatal(err)
		}
		h.passed()
		return all(latest(h.asked("Ada")))
	}
	const moved = "Kim is in another time zone now: Asia/Tokyo, and no longer Asia/Shanghai."
	if got := says("Hello.", "Asia/Shanghai"); strings.Contains(got, "another time zone") || !strings.Contains(got, "It is now 2026-12-23 Wed 17:00 (Asia/Shanghai).") {
		t.Errorf("at home she sees %s", got)
	}
	for _, text := range []string{"Landed.", "At the hotel."} {
		if got := says(text, "Asia/Tokyo"); strings.Count(got, moved) != 1 || !strings.Contains(got, "It is now 2026-12-23 Wed 18:00 (Asia/Tokyo).") {
			t.Errorf("after %q she sees %s", text, got)
		}
	}
}

// What the user says of themselves every agent hears once and nobody wakes for. Times go
// by their home from then on, but what is set already comes when it was to come.
func TestTheUserSaysWhoTheyAre(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	asked := func() int { return len(h.asked("Ada")) + len(h.asked("Bea")) }
	due := func() (at time.Time) {
		if err := h.pool.QueryRow(t.Context(), "SELECT due_at FROM reminders WHERE preset AND agent_id = $1", h.ids["Ada"]).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	before, daily := asked(), due()
	name, zone, bio := "Kim Lee", "Europe/Berlin", "Gardener.\nHas a cat [Biscuit]."
	for _, bad := range []string{"", "Local", "Atlantis/Port"} {
		if err := h.agents.ChangeProfile(t.Context(), agents.ProfileChange{TimeZone: &bad}); !errors.Is(err, agents.ErrZone) {
			t.Errorf("zone %q: %v", bad, err)
		}
	}
	long := strings.Repeat("ü", agents.MaxBio+1)
	if err := h.agents.ChangeProfile(t.Context(), agents.ProfileChange{Bio: &long}); !errors.Is(err, agents.ErrInvalid) {
		t.Errorf("a long bio: %v", err)
	}
	for range 2 {
		if err := h.agents.ChangeProfile(t.Context(), agents.ProfileChange{Name: &name, TimeZone: &zone, Bio: &bio}); err != nil {
			t.Fatal(err)
		}
	}
	h.passed()
	if n := h.count("SELECT count(*) FROM events WHERE kind = 'profile'"); n != 2 || asked() != before || !due().Equal(daily) {
		t.Errorf("%d are told, %d calls to a model, due %s and before %s", n, asked()-before, due(), daily)
	}
	h.changes("Bea", agents.Self{Name: "Bea"})
	h.tells(h.home("Bea").Conversation, "Hello again.")
	h.passed()
	bea := latest(h.asked("Bea"))
	if got := all(bea); strings.Count(got, "has changed their profile:\n- Their name is “Kim Lee” now. It was “Kim” before.\n- They live in the time zone Europe/Berlin.") != 1 || !strings.Contains(got, "2026-12-23 Wed 10:") {
		t.Errorf("Bea sees %s", got)
	}
	if !strings.Contains(bea.System, "Kim Lee lives in the time zone Europe/Berlin") || !strings.Contains(bea.System, "The public bio of Kim Lee: “Gardener. Has a cat (Biscuit).”") || !strings.Contains(bea.System, "set up by Kim Lee") {
		t.Errorf("Bea is told %.600s", bea.System)
	}
	clock := func(in string) string { return daily.In(reminders.Place(in)).Format("15:04") }
	h.at(daily.In(reminders.Place("Asia/Shanghai")).Format("2006-01-02 15:04"))
	h.passed()
	if got := due().In(reminders.Place(zone)).Format("15:04"); got != clock("Asia/Shanghai") {
		t.Errorf("then it comes at %s", got)
	}
}
