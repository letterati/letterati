package wake_test

import (
	"strings"
	"testing"
	"time"
)

// What an agent decides with its tools holds: it takes no nap any more.
func TestAnAgentDecidesWhatWakesIt(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	h.mind("Ada", "home: Do not rest.", call("set_wake_rule", map[string]any{"event": "nap", "place": "main", "wake": "never", "quiet": nil}))
	h.tells(h.home("Ada").Conversation, "Do not rest.")
	h.passed()
	if got := last(h.asked("Ada")[len(h.asked("Ada"))-1]); !strings.Contains(got, `"nap_after":null`) {
		t.Errorf("after her call she reads %q", got)
	}
	const naps = "SELECT count(*) FROM events e JOIN deliveries d ON d.event_id = e.id JOIN members m ON m.id = d.member_id JOIN persons p ON p.id = m.person_id WHERE e.kind = 'nap' AND p.name = '"
	h.clock.Advance(3 * time.Hour)
	h.soon("Bea naps", func() bool { return h.count(naps+"Bea'") == 1 })
	h.passed()
	if n := h.count(naps + "Ada'"); n != 0 {
		t.Errorf("Ada took %d naps", n)
	}
}
