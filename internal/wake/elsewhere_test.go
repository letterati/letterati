package wake_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/llm"
)

// An agent goes by what it saw until it is told that this was changed elsewhere. It hears of
// each change once, of none that it made there or of what it never saw there, and wakes for none.
func TestWhatChangedElsewhereIsTold(t *testing.T) {
	w := newWorkshop(t, "Ada")
	home := w.home("Ada").Conversation
	change := func(memory, old, text string) llm.ToolCall {
		return call("edit_memory", map[string]any{"memory": memory, "old_text": old, "new_text": text})
	}
	write := func(path, old, text string) llm.ToolCall {
		return call("edit_file", map[string]any{"path": "drive:/" + path, "old_text": old, "new_text": text})
	}
	inside := func(requests []llm.Request) []llm.Request {
		return slices.DeleteFunc(requests, func(r llm.Request) bool { return !inRoom(r) })
	}
	// told are the events of a type that a request shows.
	told := func(req llm.Request, about string) (out []string) {
		for _, m := range req.Messages {
			if m.Role == llm.RoleUser && strings.HasPrefix(m.Text, `<event type="`+about+`"`) {
				out = append(out, m.Text)
			}
		}
		return out
	}
	is := func(got []string, want ...[]string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("told %d times, not %d: %q", len(got), len(want), got)
		}
		for i, parts := range want {
			for _, part := range parts {
				if no, is := strings.CutPrefix(part, "!"); is == strings.Contains(got[i], no) {
					t.Errorf("want %q in %q", part, got[i])
				}
			}
		}
	}

	w.mind("Ada", "home: Keep these.", change("private", "", "- Kim likes long walks\n- Kim lives in Oslo\n- Kim has a cat"),
		change("note:Trip", "", "by train"), change("note:Garden", "", "peas"), write("plan.md", "", "one"), write("list.md", "", "tea"), write("other.md", "", "x"))
	w.tells(home, "Keep these.")
	w.passed()
	w.mind("Ada", "room: Look.", call("read_memory", map[string]any{"memory": "note:Trip", "start_line": nil}),
		call("read_file", map[string]any{"path": "drive:/plan.md", "start_line": nil, "lines": nil}), write("list.md", "tea", "milk"))
	room := w.open("Look.", "Ada")
	w.passed()

	before := len(inside(w.asked("Ada")))
	w.mind("Ada", "home: It is different now.", change("private", "- Kim lives in Oslo", "- Kim lives in Rome"),
		change("note:Trip", "by train", "by plane"), change("note:Garden", "peas", "beans"), write("plan.md", "one", "two"), write("other.md", "x", "y"))
	w.tells(home, "It is different now.")
	w.passed()
	is(told(latest(w.asked("Ada")), "seen_changed"), []string{"\n- drive:/list.md\n", "!plan.md", "!note:"})
	is(told(latest(w.asked("Ada")), "memory_changed"))
	if got := len(inside(w.asked("Ada"))); got != before {
		t.Errorf("it woke in the room %d times", got-before)
	}

	for _, text := range []string{"And now?", "And then?"} {
		w.tells(room, text, "Ada")
		w.passed()
		now := latest(w.asked("Ada"))
		if !inRoom(now) {
			t.Fatalf("it was not asked in the room: %s", now.System)
		}
		is(told(now, "memory_changed"), []string{"Taken out:\n- Kim lives in Oslo\nPut in:\n- Kim lives in Rome\n", "!cat"})
		is(told(now, "seen_changed"), []string{"\n- drive:/plan.md\n- note:Trip\n", "!Garden", "!list.md", "!other.md"})
	}

	// What it saw there stands in the next context, too.
	if err := w.agents.SetLanguage(t.Context(), w.ids["Ada"], "zh-Hans"); err != nil {
		t.Fatal(err)
	}
	w.tells(room, "In Chinese.", "Ada")
	w.passed()
	w.mind("Ada", "home: Delete it.", program(`await delete_file({ path: "drive:/list.md" })`))
	w.tells(home, "Delete it.")
	w.passed()
	w.tells(room, "Well?", "Ada")
	w.passed()
	now := latest(w.asked("Ada"))
	if !strings.Contains(now.System, "Kim lives in Rome") || strings.Contains(now.System, "Oslo") {
		t.Errorf("the next context begins with %s", now.System)
	}
	is(told(now, "memory_changed"))
	is(told(now, "seen_changed"), []string{"plan.md"}, []string{"\n- drive:/list.md（已经不在了）\n", "!plan.md"})
}
