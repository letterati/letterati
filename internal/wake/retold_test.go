package wake_test

import (
	"cmp"
	"slices"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/contexts"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/tests3"
)

// retold holds what internal/contexts tells of each request of an agent to what a model
// was asked, and returns the calls, the first one first.
func (w *world) retold(a agents.Agent, asked []llm.Request) []contexts.Call {
	w.t.Helper()
	list, _, err := contexts.List(w.t.Context(), w.pool, contexts.Query{Agent: a.ID, Most: 1000})
	if err != nil {
		w.t.Fatal(err)
	}
	var calls []contexts.Call
	for _, c := range list {
		calls = append(calls, c.Calls...)
	}
	slices.SortFunc(calls, func(a, b contexts.Call) int { return cmp.Compare(a.Seq, b.Seq) })
	if len(calls) != len(asked) {
		w.t.Fatalf("%d calls are told of, and a model was asked %d times", len(calls), len(asked))
	}
	for i, c := range calls {
		r, err := contexts.Rebuild(w.t.Context(), w.pool, a, "/rooms/", c.Context, c.Seq)
		if err != nil {
			w.t.Fatal(err)
		}
		if r.Tells != contexts.TellsSame {
			w.t.Errorf("request %d is told as %q", i, r.Tells)
		}
		var system, told, was []string
		for _, p := range r.Pieces {
			switch {
			case p.Part == prompt.PartTools || p.Empty:
			case p.Seq == 0 && p.Part != prompt.PartNow && p.Part != prompt.PartNote:
				system = append(system, p.Text)
			default:
				told = append(told, p.Text)
			}
		}
		for j, text := range told { // as the requests are kept here
			told[j] = bare(w.t, prompt.NonceIn(strings.Join(system, "\n\n")), text)
		}
		for _, m := range asked[i].Messages {
			text := m.Text
			if m.Result != nil {
				text = m.Result.Text
			}
			was = append(was, text)
		}
		same := func(told, was string) bool { return strings.HasPrefix(told, was) } // the calls come behind the words
		if strings.Join(system, "\n\n") != asked[i].System || !slices.EqualFunc(told, was, same) {
			w.t.Errorf("request %d is told as %.2000q, and was %.2000q", i, told, was)
		}
	}
	return calls
}

// What a model was sent is told the same way later, whatever has become since of the
// names in it and of the contexts.
func TestRequestsAreToldAgain(t *testing.T) {
	w := newWorld(t)
	w.stop()
	w.long, w.keep = 5_000, 300
	w.run()
	h := w.house("Ada", "Bea")
	home := h.home("Ada").Conversation
	h.shows(home, "Look.", h.stores("cat.png", tests3.PNG(60, 40)))
	h.mind("Ada", "room: Which colour?", say("Blue."))
	room := h.open("Which colour?", "Ada", "Bea")
	h.passed()
	name := "Robin"
	if err := h.agents.ChangeProfile(t.Context(), agents.ProfileChange{Name: &name}); err != nil {
		t.Fatal(err)
	}
	h.tells(room, "And now?", "Ada")
	h.passed()
	for range 3 {
		h.shows(home, "It goes on."+strings.Repeat(" And so on and on.", 700))
	}
	calls := h.retold(h.home("Ada"), h.asked("Ada"))
	if !slices.ContainsFunc(calls, func(c contexts.Call) bool { return c.Ask != "" }) {
		t.Error("she was never asked to sum up")
	}
	if _, err := contexts.Rebuild(t.Context(), h.pool, h.home("Bea"), "/rooms/", calls[0].Context, calls[0].Seq); err != contexts.ErrNone { //nolint:errorlint // it is that one
		t.Errorf("of another agent: %v", err)
	}
}
