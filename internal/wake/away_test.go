package wake_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/rooms"
)

// While the user is at no page, their agent is told in its main conversation what a coding
// agent asks them, in full, and once, though the core stops before that. At a page, they
// see it by themselves.
func TestAnAgentIsToldWhatWaitsForTheUser(t *testing.T) {
	w := newForge(t)
	room := uuid.New()
	if err := w.coding.Open(t.Context(), codingagent.Opening{ID: room, Space: w.ID, Vendor: "claude", Agent: w.ids["Ada"], Text: "Look.", TZ: "Asia/Shanghai", Language: "en"}); err != nil {
		t.Fatal(err)
	}
	w.passed()
	var coding uuid.UUID
	if err := w.pool.QueryRow(t.Context(), "SELECT id FROM coding_agents").Scan(&coding); err != nil {
		t.Fatal(err)
	}
	w.ids["Claude Code"] = coding
	waits := func(n int) func() bool {
		return func() bool { return w.count("SELECT count(*) FROM user_waits") == n }
	}
	told := func() int { return w.count("SELECT count(*) FROM events WHERE kind = 'away'") }

	w.tells(room, "say Whole.", "Claude Code")
	w.until("the end of a turn", waits(1))
	w.clock.Advance(time.Minute)
	(&messaging{house: w.house}).present()
	w.clock.Advance(time.Minute)
	// The runner may have looked before the last minute, and only sleep now for as long as
	// was left then: so time has to go on.
	w.until("it is dropped", func() bool { w.clock.Advance(100 * time.Millisecond); return waits(0)() })
	if n := told(); n != 0 {
		t.Errorf("told %d times though the user was there", n)
	}

	w.mind("Ada", "home: rm -rf x", say("It would like to clean up."))
	w.tells(room, "ask rm -rf x\nsay Clean.", "Claude Code")
	w.until("a request", waits(1))
	w.stop()
	w.clock.Advance(rooms.AwayFor)
	w.run()
	w.until("she is told", func() bool { w.clock.Advance(100 * time.Millisecond); return waits(0)() })
	w.passed()
	w.stop()
	w.run()
	w.clock.Advance(time.Hour)
	w.passed()
	if n := told(); n != 1 {
		t.Errorf("told %d times", n)
	}
	if got := w.talk(w.home("Ada").Conversation); !strings.HasSuffix(got, "Ada: It would like to clean up.") {
		t.Errorf("at home %s", got)
	}
	home := slices.DeleteFunc(w.asked("Ada"), inRoom)
	if i := slices.IndexFunc(home, func(r llm.Request) bool { return strings.Contains(last(r), "rm -rf x") }); i < 0 ||
		!strings.Contains(last(home[i]), "Claude Code waits for Kim to approve something.") || !strings.Contains(last(home[i]), "there is no link") {
		t.Errorf("she reads %s", all(latest(home)))
	}
}
