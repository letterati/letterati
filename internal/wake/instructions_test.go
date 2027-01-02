package wake_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/llm"
)

// What an agent can do changes while what it said of that stays in sight. It is told once in
// each conversation, before what is said to it next, and does not wake for it.
func TestChangedInstructionsAreToldOnce(t *testing.T) {
	h := newHouse(t, "Ada")
	home := h.home("Ada").Conversation
	// told are the notes of it that the next request shows, after something was said.
	told := func(text string) []string {
		t.Helper()
		h.tells(home, text)
		h.passed()
		var out []string
		said := false
		for _, m := range latest(h.asked("Ada")).Messages {
			if strings.HasPrefix(m.Text, `<event type="instructions_changed" from="Letterati">`) {
				if said {
					t.Errorf("told after %q: %s", text, m.Text)
				}
				out = append(out, m.Text)
			}
			said = said || strings.Contains(m.Text, text)
		}
		return out
	}
	if got := told("Can you look it up?"); got != nil {
		t.Errorf("with nothing changed it is told %q", got)
	}

	asked := len(h.asked("Ada"))
	h.finds(func(context.Context, llm.Request) (llm.Result, error) { return llm.Result{Text: "It rains."}, nil })
	h.passed()
	if got := len(h.asked("Ada")); got != asked {
		t.Errorf("it woke %d times for that", got-asked)
	}
	for _, text := range []string{"And now?", "And then?"} {
		if got := told(text); len(got) != 1 || !strings.Contains(got[0], "\n{\"new_tools\":[\"web_search\"]}\nYour system prompt and tools have been updated.") {
			t.Errorf("with a tool more it is told %q", got)
		}
	}

	// A room that is opened now shows nothing from before.
	h.open("Look.", "Ada")
	h.passed()
	if now := latest(h.asked("Ada")); !inRoom(now) || slices.ContainsFunc(now.Messages, func(m llm.Message) bool { return strings.Contains(m.Text, "instructions_changed") }) {
		t.Errorf("a new room is told of it: %+v", now.Messages)
	}

	h.world.mu.Lock()
	h.searchers = nil
	h.world.mu.Unlock()
	if got := told("And at last?"); len(got) != 2 || !strings.Contains(got[1], "\n{\"gone_tools\":[\"web_search\"]}\n") {
		t.Errorf("with a tool less it is told %q", got)
	}
}
