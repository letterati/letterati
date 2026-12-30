package live_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/live"
)

func TestHubAppendsJoinsPartsAndClears(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(time.Date(2027, 1, 18, 9, 0, 0, 0, time.UTC))
	h := live.New(clk)
	conv, author, turn := uuid.New(), uuid.New(), uuid.New()

	next := h.Next()
	h.Apply(live.Update{Conversation: conv, Author: author, Turn: turn, Key: "r1", Kind: live.Thought, Part: 0, Text: "**Step 1**\n"})
	select {
	case <-next:
	default:
		t.Fatal("hub did not ring")
	}
	h.Apply(live.Update{Conversation: conv, Author: author, Turn: turn, Key: "r1", Kind: live.Thought, Part: 0, Text: "Checking."})
	h.Apply(live.Update{Conversation: conv, Author: author, Turn: turn, Key: "r1", Kind: live.Thought, Part: 1, Text: "**Step 2**\nDone."})
	h.Apply(live.Update{Conversation: conv, Author: author, Turn: turn, Key: "m1", Kind: live.Reply, Text: "Hello"})
	h.Apply(live.Update{Conversation: conv, Author: author, Turn: turn, Parent: "sub", Key: "sr1", Kind: live.Thought, Text: "Subagent"})

	items, rev := h.Snapshot()
	if rev != 5 || len(items) != 3 {
		t.Fatalf("rev %d, items %+v", rev, items)
	}
	if want := "**Step 1**\nChecking.\n\n**Step 2**\nDone."; items[0].Text != want {
		t.Errorf("thought %q, want %q", items[0].Text, want)
	}
	if items[1].Text != "Hello" || items[1].Kind != live.Reply {
		t.Errorf("reply %+v", items[1])
	}

	// Clearing top-level Thought leaves both top-level Reply and subagent Thought intact.
	h.Apply(live.Update{Conversation: conv, Turn: turn, Kind: live.Thought, Clear: true})
	items, _ = h.Snapshot()
	if len(items) != 2 || items[0].Key != "m1" || items[1].Key != "sr1" {
		t.Fatalf("after top-level thought clear: %+v", items)
	}

	// ClearAuthor removes everything left for that author, including subagents.
	h.ClearAuthor(author)
	items, _ = h.Snapshot()
	if len(items) != 0 {
		t.Fatalf("after author clear: %+v", items)
	}
}

func TestHubBoundsOutputAndText(t *testing.T) {
	t.Parallel()
	h := live.New(clock.NewFake(time.Date(2027, 1, 18, 9, 0, 0, 0, time.UTC)))
	conv, author, turn := uuid.New(), uuid.New(), uuid.New()

	h.Apply(live.Update{Conversation: conv, Author: author, Turn: turn, Key: "c1", Kind: live.Output, Text: strings.Repeat("a", 80<<10) + "TAIL"})
	h.Apply(live.Update{Conversation: conv, Author: author, Turn: turn, Key: "t1", Kind: live.Thought, Text: "HEAD" + strings.Repeat("中", 70<<10) + "END"})

	items, _ := h.Snapshot()
	if len(items) != 2 {
		t.Fatalf("%d items", len(items))
	}
	if !strings.HasSuffix(items[0].Text, "TAIL") || len(items[0].Text) > 64<<10 {
		t.Errorf("output len %d suffix %q", len(items[0].Text), items[0].Text[max(0, len(items[0].Text)-8):])
	}
	if !strings.HasPrefix(items[1].Text, "HEAD") || !strings.HasSuffix(items[1].Text, "END") || len(items[1].Text) > (128<<10)+10 {
		t.Errorf("thought len %d", len(items[1].Text))
	}
}
