package wake_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/llm"
)

func call(name string, args map[string]any) llm.ToolCall {
	raw, _ := json.Marshal(args)
	return llm.ToolCall{ID: name, Name: name, Args: raw}
}

// note adds a line to the private memory, or to another, or to a note.
func note(memory, text string) llm.ToolCall {
	return call("edit_memory", map[string]any{"memory": memory, "old_text": "", "new_text": text})
}

// jots is note where people from outside speak, and there is one memory alone.
func jots(text string) llm.ToolCall {
	return call("edit_memory", map[string]any{"old_text": "", "new_text": text})
}

// answered waits until the message just sent is dealt with: the runner waits
// a moment for another.
func (w *world) answered(asked int) {
	w.t.Helper()
	w.until("an answer", func() bool {
		w.clock.Advance(time.Second)
		w.mu.Lock()
		defer w.mu.Unlock()
		return len(w.asked) >= asked
	})
	w.rested()
}

// A context goes on with the list it began with, and the next one has the
// list as it is then.
func TestAContextKeepsTheListItBeganWith(t *testing.T) {
	w := newWorld(t,
		calls(note("private", "- Kim can’t have peanuts"), note("note:A trip", "24 December")), rests,
		calls(note("private", "- Kim lives in Oslo"), call("read_memory", map[string]any{"memory": "note:A trip", "start_line": nil}),
			call("search_past", map[string]any{"words": "rain", "from": nil, "to": nil})), rests,
		rests)
	w.write(letter("Ferney", "It rains."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()
	w.message("One more thing.")
	w.answered(4)
	for i, req := range w.asked {
		if req.System != w.asked[0].System || req.CacheKey != w.asked[0].CacheKey || strings.Contains(req.System, "peanuts") || strings.Contains(req.System, "# Your private memory") {
			t.Errorf("request %d begins with %s", i, req.System)
		}
	}
	results := map[string]string{}
	for _, m := range w.asked[3].Messages {
		if m.Result != nil {
			results[m.Result.Name] = m.Result.Text
			if m.Result.IsError {
				t.Errorf("%s: %s", m.Result.Name, m.Result.Text)
			}
		}
	}
	if got := results["edit_memory"]; !strings.Contains(got, `"characters":44,"max":8000`) {
		t.Errorf("edit_memory: %s", got)
	}
	if got := results["read_memory"]; !strings.HasSuffix(got, "}\n24 December") {
		t.Errorf("read_memory: %s", got)
	}
	if got := results["search_past"]; !strings.Contains(got, `"in_sight":1`) {
		t.Errorf("search_past: %s", got)
	}

	// Other instructions begin another context.
	if err := w.agents.SetLanguage(t.Context(), w.agent().ID, "zh-Hans"); err != nil {
		t.Fatal(err)
	}
	w.message("And another.")
	w.answered(5)
	if got := w.asked[4]; !strings.HasSuffix(got.System, "\n\n- Kim can’t have peanuts\n- Kim lives in Oslo") || got.CacheKey == w.asked[0].CacheKey || !strings.Contains(got.Messages[0].Text, "It rains.") {
		t.Errorf("the next context begins with %s", got.System)
	}
}

// Some providers take only tools whose parameters are all required, and
// nothing besides them.
func TestEveryParameterIsRequired(t *testing.T) {
	w := newWorld(t, rests)
	w.write(letter("Ferney", "Hello."))
	w.rested()
	if len(w.asked[0].Tools) != 22 {
		t.Errorf("%d tools", len(w.asked[0].Tools))
	}
	for _, tool := range w.asked[0].Tools {
		var s struct {
			Properties map[string]struct{ Description string }
			Required   []string
			Additional *bool `json:"additionalProperties"`
		}
		if err := json.Unmarshal(tool.Parameters, &s); err != nil || len(s.Required) != len(s.Properties) || s.Additional == nil || *s.Additional || tool.Description == "" {
			t.Errorf("%s: %s %v", tool.Name, tool.Parameters, err)
		}
		for _, name := range s.Required {
			if s.Properties[name].Description == "" {
				t.Errorf("%s says nothing of %s", tool.Name, name)
			}
		}
	}
}
