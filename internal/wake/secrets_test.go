package wake_test

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/secrets"
	"github.com/letterati/letterati/internal/space"
)

func askForFile(path string) llm.ToolCall {
	return call("ask_for_secret_file", map[string]any{"secrets": []map[string]any{{"name": "npm token", "path": path}}, "url": nil, "replace": nil})
}

// The agent goes on, wakes once it is there, and reads where and never what. What it does not
// need any more it takes back.
func TestAnAgentAsksForASecret(t *testing.T) {
	w := newWorkshop(t, "Ada")
	w.Attach()
	w.gives("Ada", space.Authorized)
	m := w.messaging()
	m.connect("Ada", "carrier", &there)
	home := w.home("Ada")
	entered := secrets.New(secrets.Options{Pool: w.pool, Clock: w.clock, Log: slog.New(slog.DiscardHandler), Bell: w.bell, Spaces: w.Manager})
	waiting := func(want int) []secrets.Request {
		t.Helper()
		all, err := secrets.Waiting(t.Context(), w.pool)
		if err != nil || len(all) != want {
			t.Fatalf("waiting %+v %v", all, err)
		}
		return all
	}

	w.Machine.Root("echo old > " + w.Machine.Home + "/there")
	w.mind("Ada", "home: Publish it.", askForFile("Test:~/token"), say("I need the token."))
	w.mind("Ada", `home: <event type="secret_entered"`, say("It is published."))
	w.tells(home.Conversation, "Publish it.")
	w.passed()
	// They are at no page, so they are told where they are.
	m.until("they are told", func() bool { return strings.Contains(sent(m.carrier.Sent("Ada")), "Ada asks you to enter: npm token.") })
	r := waiting(1)[0]
	if got := all(latest(w.asked("Ada"))); !strings.Contains(got, `{"ok":true,"secret":"secret_1","shown_on":["web"],"sending_to":"Carrier","wakes_you":true}`) {
		t.Errorf("she is told %s", got)
	}
	if r, err := entered.Provide(t.Context(), r.ID, [][]byte{[]byte("hush-hush")}, false); err != nil || r.State != secrets.Done {
		t.Fatalf("it is %+v %v", r, err)
	}
	w.passed()
	if got := w.talk(home.Conversation); !strings.HasSuffix(got, "Ada: It is published.") {
		t.Errorf("they said %s", got)
	}
	got := all(latest(w.asked("Ada")))
	if !strings.Contains(got, `{"secret":"secret_1","names":["npm token"],"written_to":["Test:~/token"]}`) || strings.Contains(got, "hush-hush") {
		t.Errorf("she reads %s", got)
	}

	// The user is not asked for what cannot be written there.
	w.mind("Ada", "home: Once more.", askForFile("Test:~/there"))
	w.tells(home.Conversation, "Once more.")
	w.passed()
	waiting(0)
	if got := last(latest(w.asked("Ada"))); !strings.Contains(got, `"error"`) || !strings.Contains(got, "there") {
		t.Errorf("she is told %s", got)
	}

	cancel := func(id string) llm.ToolCall {
		c := call("cancel_wake", map[string]any{"id": id})
		c.ID = id
		return c
	}
	w.mind("Ada", "home: Never mind.", askForFile("Test:~/other"), call("list_wakes", map[string]any{}), cancel("secret_2"), cancel("secret_7"))
	w.tells(home.Conversation, "Never mind.")
	asked := len(w.asked("Ada"))
	w.passed()
	waiting(0)
	if got := all(latest(w.asked("Ada"))); !strings.Contains(got, "- secret_2: “npm token” for Test:~/other") || !strings.Contains(got, `{"ok":true,"cancelled":"secret_2"}`) || !strings.Contains(got, `{"error":"not_found","id":"secret_7"}`) {
		t.Errorf("she reads %s", got)
	}
	if n := w.count("SELECT count(*) FROM secret_requests WHERE state = 'withdrawn'"); n != 1 {
		t.Errorf("%d taken back", n)
	}
	if n := len(w.asked("Ada")) - asked; n > 2 {
		t.Errorf("she woke for what she took back herself: %d", n)
	}
}
