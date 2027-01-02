package wake_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/vault"
)

// An agent has itself think harder at once, and with another model from its next wake on. It
// is told once of what the user changes about that, and of an effort that a model refuses:
// then it goes on with the same model as the user has it, and nobody else is bothered.
func TestAnAgentArrangesItsModels(t *testing.T) {
	w, ctx, log := newWorld(t), t.Context(), slog.New(slog.DiscardHandler)
	w.stop()
	offers := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(rw, `{"data":[{"id":"one","context_length":200000,"max_input_tokens":200000},{"id":"two","context_length":200000,"max_input_tokens":200000},{"id":"three","context_length":200000,"max_input_tokens":200000}]}`)
	}))
	t.Cleanup(offers.Close)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	secrets, err := vault.Open(filepath.Join(t.TempDir(), "key"), log)
	must(err)
	w.providers = models.New(w.pool, secrets, w.clock, log)
	for _, id := range []string{llm.ProviderOpenAI, llm.ProviderAnthropic} {
		must(w.providers.Connect(ctx, id, "key", offers.URL))
	}
	gpt := llm.Target{Provider: llm.ProviderOpenAI, Model: "one", Effort: "medium"}
	claude := llm.Target{Provider: llm.ProviderAnthropic, Model: "two"}
	must(w.providers.SetList(ctx, nil, models.Chat, []llm.Target{gpt}))
	with := func(t llm.Target, effort string) llm.Target { t.Effort = effort; return t }
	arrange := func(all ...map[string]any) llm.ToolCall { return call("arrange_models", map[string]any{"models": all}) }
	one := func(model string, effort any) map[string]any { return map[string]any{"model": model, "effort": effort} }
	// hears has the agent wake, do something, and says with whom it thought and what it saw.
	hears := func(text string, script ...reply) ([]llm.Target, []llm.Request) {
		t.Helper()
		w.mu.Lock()
		w.script, w.spoke, w.asked = script, nil, nil
		w.mu.Unlock()
		w.message(text)
		w.until("it rests", func() bool {
			w.clock.Advance(100 * time.Millisecond)
			return w.count(unhandled) == 0
		})
		w.rested()
		w.mu.Lock()
		defer w.mu.Unlock()
		if len(w.script) > 0 {
			t.Errorf("%s: %d answers are left", text, len(w.script))
		}
		return w.spoke, w.asked
	}
	thinks := func(when string, got []llm.Target, want ...llm.Target) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s it thought with %v, not %v", when, got, want)
		}
	}
	shows := func(req llm.Request, about string) (out []string) {
		for _, m := range req.Messages {
			if m.Role == llm.RoleUser && strings.HasPrefix(m.Text, `<event type="`+about+`"`) {
				out = append(out, m.Text)
			}
		}
		return out
	}

	w.mu.Lock()
	w.script = []reply{calls(say("Hello.")), rests}
	w.mu.Unlock()
	w.run()
	w.write(letter("Ferney", "Hello."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()
	ada := w.agent().ID

	must(w.providers.SetList(ctx, nil, models.Chat, []llm.Target{gpt, claude}))
	spoke, asked := hears("Think harder, and with the other.",
		calls(arrange(one("three", nil))), calls(arrange(one("two", "most"))), calls(call("arrange_models", map[string]any{"models": []any{map[string]any{"name": "two"}}})),
		calls(arrange(one("anthropic:two", "high"), one("one", "low"))), rests)
	thinks("at first", spoke, gpt, gpt, gpt, gpt, with(gpt, "low"))
	if got := shows(asked[0], "models_changed"); len(got) > 0 {
		t.Errorf("told of a list that it never looked at: %q", got)
	}
	for i, want := range []string{
		`{"error":"unknown_model","given":"three","allowed":["openai:one","anthropic:two"],"needs":"Kim"}`,
		`{"error":"unknown_effort","model":"anthropic:two","given":"most","allowed":["default","low","medium","high","xhigh","max"]}`,
		`{"error":"invalid_arguments","unknown":["models.name"],"allowed":["models.model","models.effort"]}`,
		`{"ok":true,"in_use":"openai:one","efforts_effective":"next_step","order_effective":"next_wake","models":[{"model":"anthropic:two","effort":"high","efforts":["default",`,
	} {
		if got := last(asked[i+1]); !strings.HasPrefix(got, want) {
			t.Errorf("answered %s, not %s", got, want)
		}
	}
	spoke, asked = hears("And now?", rests)
	thinks("then", spoke, with(claude, "high"))
	if got := shows(asked[0], "models_changed"); len(got) > 0 {
		t.Errorf("told of what it did itself: %q", got)
	}

	// What the user adds stands where they put it, and the agent is told once.
	three := llm.Target{Provider: llm.ProviderOpenAI, Model: "three"}
	must(w.providers.SetList(ctx, nil, models.Chat, []llm.Target{three, gpt, claude}))
	for range 2 {
		spoke, asked = hears("Hm.", rests)
		thinks("with one more", spoke, with(claude, "high"))
		if got := shows(asked[0], "models_changed"); len(got) != 1 || !strings.Contains(got[0], "\n- anthropic:two, effort high\n- openai:three, effort default\n- openai:one, effort low\n") {
			t.Errorf("told of the new one %q", got)
		}
	}

	// It is the agent's effort that is refused, and not the model that is out of order.
	refuses := func(context.Context, llm.Request) (llm.Result, error) {
		return llm.Result{}, &llm.Error{Kind: llm.KindEffort, Provider: claude.Provider}
	}
	spoke, asked = hears("Once more.", refuses, rests)
	thinks("refused", spoke, with(claude, "high"), claude)
	if got := shows(asked[1], "effort_refused"); len(got) != 1 || !strings.Contains(got[0], "anthropic:two does not support the effort high") {
		t.Errorf("told of the effort %q", got)
	}
	if got := w.count("SELECT count(*) FROM events WHERE kind = 'replaced'"); got > 0 {
		t.Error("the user was told that another answers")
	}
	if got := len(shows(asked[1], "models_changed")); got != 1 {
		t.Errorf("told of the models %d times", got)
	}

	// The user puts them as they want, which the agent hears of, and back.
	must(w.providers.Arrange(ctx, ada, []llm.Target{gpt, with(claude, "low"), three}))
	spoke, asked = hears("Better?", rests)
	thinks("as the user wants", spoke, gpt)
	if got := shows(asked[0], "models_changed"); len(got) != 2 || !strings.Contains(got[1], "Kim has changed") || !strings.Contains(got[1], "- anthropic:two, effort low\n") {
		t.Errorf("told of what the user did %q", got)
	}
	must(w.providers.Arrange(ctx, ada, nil))
	for range 2 {
		spoke, asked = hears("And so?", rests)
		thinks("as in the list", spoke, three)
		if got := shows(asked[0], "models_changed"); len(got) != 3 {
			t.Errorf("told %d times of the models", len(got))
		}
	}
}
