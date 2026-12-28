package wake_test

import (
	"strings"
	"testing"
	"time"
)

// What an agent decides with its tools holds: it is told of what it waited for, and
// takes no nap any more.
func TestAnAgentDecidesWhatWakesIt(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	room := h.open("Paint the wall.", "Ada", "Bea")
	h.passed()
	h.mind("Ada", "home: Look after it.",
		call("await", map[string]any{"action": "set", "room": "room_" + room.String()[:8], "condition": "quiet", "quiet_minutes": 30, "every": nil, "max_minutes": nil, "text": "Ask how far they are.", "await": nil}),
		call("wake_rules", map[string]any{"action": "nap", "event": nil, "place": nil, "wake": nil, "quiet_seconds": nil, "minutes": 0}))
	h.tells(h.home("Ada").Conversation, "Look after it.")
	h.passed()
	if got := last(h.asked("Ada")[len(h.asked("Ada"))-1]); !strings.Contains(got, "You take no naps.") {
		t.Errorf("after her call she reads %q", got)
	}
	h.clock.Advance(31 * time.Minute)
	h.soon("she is told", func() bool { return h.count("SELECT count(*) FROM events WHERE kind = 'await'") == 1 })
	h.passed()
	ada := h.asked("Ada")
	if got := last(ada[len(ada)-1]); !strings.Contains(got, "await_1, which you set for yourself") || !strings.Contains(got, "nobody else has said anything for 30m.") || !strings.Contains(got, "\nAsk how far they are.\n\n[Said last there, message_") || !strings.HasSuffix(got, ", by Kim:]\nPaint the wall.") {
		t.Errorf("she reads %q", got)
	}
	const naps = "SELECT count(*) FROM events e JOIN deliveries d ON d.event_id = e.id JOIN members m ON m.id = d.member_id JOIN persons p ON p.id = m.person_id WHERE e.kind = 'nap' AND p.name = '"
	h.clock.Advance(3 * time.Hour)
	h.soon("Bea naps", func() bool { return h.count(naps+"Bea'") == 1 })
	h.passed()
	if n := h.count(naps + "Ada'"); n != 0 {
		t.Errorf("Ada took %d naps", n)
	}
}
