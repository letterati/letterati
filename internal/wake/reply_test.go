package wake_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/rooms"
)

// quote is how an agent begins what it says about a message.
func quote(message int64) string { return fmt.Sprintf("<quote>message_%d</quote>", message) }

func (h *house) event(text string) (id int64) {
	h.t.Helper()
	if err := h.pool.QueryRow(h.t.Context(), "SELECT id FROM events WHERE payload->>'text' = $1", text).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func TestAReplyOfAnAgent(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	home := h.home("Ada").Conversation
	h.mind("Ada", "home: Which colour?", say("Blue."))
	h.tells(home, "Which colour?")
	h.passed()
	which, blue := h.event("Which colour?"), h.event("Blue.")
	raw := func(req llm.Request) string { return req.Messages[req.History-1].Result.Text }
	asked := h.asked("Ada")
	if got := raw(asked[len(asked)-1]); !strings.Contains(got, fmt.Sprintf(" It is message_%d.", blue)) {
		t.Errorf("told %q", got)
	}

	// The letter that everything began with is one to reply to as well.
	var letter int64
	if err := h.pool.QueryRow(t.Context(), "SELECT id FROM events WHERE kind = 'letter' AND conversation_id = $1", home).Scan(&letter); err != nil {
		t.Fatal(err)
	}
	h.mind("Ada", "home: Did you get my letter?", say(quote(letter)+"I did."))
	h.tells(home, "Did you get my letter?")
	h.passed()
	if got := h.talk(home); !strings.Contains(got, "I did.") {
		t.Errorf("at home %s", got)
	}

	// The user replies to it, and it to several things at once, each above its own words.
	h.mind("Ada", "home: Why?", call("say", map[string]any{"text": []string{quote(which) + "\nIt is calm.", "And it was there. " + quote(letter), "As you wrote."}}))
	if err := h.agents.Say(t.Context(), agents.Said{Conversation: home, ID: uuid.New(), Text: "Why?", TZ: "Asia/Shanghai", ReplyTo: &rooms.ReplyTo{Event: blue}}); err != nil {
		t.Fatal(err)
	}
	h.passed()
	asked = h.asked("Ada")
	if got, want := asked[len(asked)-2].Messages[asked[len(asked)-2].History-1].Text, fmt.Sprintf("[message_%d, 2026-12-23 Wed 17:00, Kim]\n[In reply to message_%d, by you]\n> Blue.\nWhy?", h.event("Why?"), blue); got != want {
		t.Errorf("she hears %q, not %q", got, want)
	}
	if got, want := raw(asked[len(asked)-1]), fmt.Sprintf("These are message_%d, message_%d, message_%d.", h.event("It is calm."), h.event("And it was there."), h.event("As you wrote.")); !strings.Contains(got, want) {
		t.Errorf("told %q", got)
	}
	var to, second, third *int64
	if err := h.pool.QueryRow(t.Context(), "SELECT (SELECT (payload->'reply_to'->>'event')::bigint FROM events WHERE payload->>'text' = 'It is calm.'), (SELECT (payload->'reply_to'->>'event')::bigint FROM events WHERE payload->>'text' = 'And it was there.'), (SELECT (payload->'reply_to'->>'event')::bigint FROM events WHERE payload->>'text' = 'As you wrote.')").Scan(&to, &second, &third); err != nil || to == nil || *to != which || second != nil || third == nil || *third != letter {
		t.Errorf("a reply to %v, %v and %v, %v", to, second, third, err)
	}

	// One that is not there, no id, and no words below it: nothing is said, and it can put
	// that right.
	h.open("Elsewhere.", "Bea")
	h.passed()
	for i, c := range []struct {
		said string
		want string
	}{
		{quote(which) + "No.\n" + quote(h.event("Elsewhere.")) + "No.", "Nothing was said: there is no message_"},
		{"<quote>the first</quote>No.", "Nothing was said: between <quote> and </quote> goes the id"},
		{"No." + quote(which), "Nothing was said: there are no words of yours"},
	} {
		text := fmt.Sprintf("Try %d.", i)
		h.mind("Ada", "home: "+text, say(c.said))
		h.tells(home, text)
		h.passed()
		if got := last(latest(h.asked("Ada"))); !strings.HasPrefix(got, c.want) {
			t.Errorf("told %q", got)
		}
	}
	if got := h.talk(home); strings.Contains(got, "No.") {
		t.Errorf("at home %s", got)
	}
}

// What it replies to has to be where its words go.
func TestAReplyOnAPlatform(t *testing.T) {
	m := newMessaging(t, "Ada")
	home := m.home("Ada").Conversation
	m.tells(home, "On the web.")
	m.passed()
	m.connect("Ada", "carrier", &there)
	m.mind("Ada", "home: From afar.", say(quote(m.event("On the web."))+"Yes."))
	m.carrier.Write("Ada", im.Incoming{ID: "7", From: there, Text: "From afar.", At: m.clock.Now()})
	m.until("it is heard", func() bool { return strings.Contains(m.talk(home), "From afar.") })
	m.passed()
	if got := last(latest(m.asked("Ada"))); !strings.HasPrefix(got, "Nothing was said: it would go to Carrier, and message_") {
		t.Errorf("told %q", got)
	}
	m.mind("Ada", "home: Well?", say(quote(m.event("From afar."))+"Hello, Kim."))
	m.carrier.Write("Ada", im.Incoming{ID: "8", From: there, Text: "Well?", At: m.clock.Now()})
	m.until("it is sent", func() bool {
		m.clock.Advance(100 * time.Millisecond)
		all := m.carrier.Sent("Ada")
		return len(all) > 0 && all[len(all)-1].Text == "Hello, Kim." && all[len(all)-1].ReplyTo == "7"
	})
}

// Whoever hears a reply aloud has to be able to see what it answers.
func TestAWhisperIsNotRepliedToAloud(t *testing.T) {
	m := visited(t, "Ada")
	m.writes(mira, "Ada", "Hello.")
	m.lets("Ada", mira, rooms.Allowed)
	m.passed()
	chat := m.chat("Ada", mira)
	if err := m.agents.Say(t.Context(), agents.Said{Conversation: chat.ID, ID: uuid.New(), Text: "Be kind.", TZ: "Asia/Shanghai"}); err != nil {
		t.Fatal(err)
	}
	m.passed()
	m.mind("Ada", "chat: And now?", say(quote(m.event("Be kind."))+"I will."))
	m.writes(mira, "Ada", "And now?")
	m.passed()
	if got := last(latest(m.inside("Ada"))); !strings.Contains(got, "is a whisper, which the other does not see") {
		t.Errorf("told %q", got)
	}
	for _, sent := range m.carrier.Sent("Ada") {
		if sent.Text == "I will." {
			t.Error("it was sent")
		}
	}
}
