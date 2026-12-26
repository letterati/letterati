package wake_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/llm"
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
	const note = "Wren has changed this about you:\n- You were called Ada and are called Ferney now.\n- The words on who you are, which stand at the very beginning, were written anew.\n- You call the user Wren now."
	if got := all(ada[i]); strings.Count(got, note) != 1 || strings.Count(got, "Dry wit") != 1 {
		t.Errorf("at home it sees %s", got)
	}
	for i = len(ada) - 1; !inRoom(ada[i]); {
		i--
	}
	if got := ada[i]; !strings.HasPrefix(got.System, "You are Ferney.") || strings.Contains(all(got), "is now called") {
		t.Errorf("in the room it is told %.200s and sees %s", got.System, all(got))
	}
	if got := all(latest(h.asked("Bea"))); strings.Count(got, ": Ada is now called Ferney]") != 1 {
		t.Errorf("Bea sees %s", got)
	}
	if got := latest(h.asked("Cleo")); strings.Contains(all(got), "Ferney") {
		t.Errorf("Cleo sees %s", all(got))
	}

	// Without words on who it is, and without a name for the user.
	h.changes("Ada", agents.Self{Name: "Ferney"})
	h.tells(home, "Once more.")
	h.passed()
	if got := latest(h.asked("Ada")); strings.Contains(got.System, "# Who you are") || !strings.Contains(all(got), "- The words on who you are were taken out.\n- You have no name for the user any more.") {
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
	if got := all(latest(h.asked("Ada"))); !strings.Contains(got, "Kim has changed this about you:\n- Your handle is “ada-1” now.") || strings.Contains(got, "refuses them") {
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
	// While there is one agent, what it calls the user is their name.
	h.changes("Ada", agents.Self{Name: "Ada", UserName: "Wren"})
	h.changes("Ada", agents.Self{Name: "Ada"})
	if n := h.count("SELECT count(*) FROM persons WHERE kind = 'user' AND name = 'Wren'"); n != 1 {
		t.Error("the user has another name")
	}
}
