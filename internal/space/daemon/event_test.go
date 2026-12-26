package daemon_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/space/daemon"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
	"github.com/letterati/letterati/rpc/letterati/space/v1/spacev1connect"
)

// followed are the events that a core is sent, which settles none of them by itself.
func followed(t *testing.T, c spacev1connect.DaemonServiceClient) (list <-chan *spacev1.ProgramEvent, stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	stream, err := c.FollowEvents(ctx, connect.NewRequest(&spacev1.FollowEventsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan *spacev1.ProgramEvent, 2*daemon.MaxWaiting)
	go func() {
		defer close(out)
		defer func() { _ = stream.Close() }()
		for stream.Receive() {
			if e := stream.Msg().GetEvent(); e != nil {
				out <- e
			}
		}
	}()
	return out, cancel
}

func nextEvent(t *testing.T, list <-chan *spacev1.ProgramEvent) *spacev1.ProgramEvent {
	t.Helper()
	select {
	case e := <-list:
		if e == nil {
			t.Fatal("the events ended")
		}
		return e
	case <-time.After(20 * time.Second):
		t.Fatal("no event came")
		return nil
	}
}

func settle(t *testing.T, c spacev1connect.DaemonServiceClient, id, refused string) {
	t.Helper()
	if _, err := c.SettleEvent(t.Context(), connect.NewRequest(&spacev1.SettleEventRequest{Id: id, Refused: refused})); err != nil {
		t.Fatal(err)
	}
}

func left(t *testing.T, s *space) []string {
	t.Helper()
	files, err := os.ReadDir(s.home + "/.letterati/events")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		out = append(out, f.Name())
	}
	return out
}

// TestAnEvent: a core that is there takes an event or refuses it, and the command
// says so. What makes no sense never leaves the machine.
func TestAnEvent(t *testing.T) {
	s := newSpace(t)
	c, _ := s.start(0)
	t.Setenv("HOME", s.home)
	t.Setenv("LETTERATI_AGENT", "Ada")
	t.Setenv("LETTERATI_CONVERSATION", "7d1c")
	t.Setenv("LETTERATI_LANGUAGE", "")
	list, stop := followed(t, c)
	defer stop()

	r := letterati("event", "The page", "has changed.")
	e := nextEvent(t, list)
	if e.GetText() != "The page has changed." || e.GetAgent() != "Ada" || e.GetConversation() != "7d1c" || e.GetKept() || time.Since(e.GetOccurredAt().AsTime()).Abs() > time.Minute {
		t.Errorf("the event is %+v", e)
	}
	settle(t, c, e.GetId(), "")
	if got := ended(t, r); got != (ran{}) {
		t.Errorf("an event that was taken: %+v", got)
	}
	settle(t, c, e.GetId(), "") // the core did not hear that it was done

	r = letterati("--agent", "kim", "event", "--", "--watch ended")
	if e = nextEvent(t, list); e.GetText() != "--watch ended" || e.GetAgent() != "kim" || e.GetConversation() != "" {
		t.Errorf("the event for another is %+v", e)
	}
	settle(t, c, e.GetId(), "No such agent.")
	if got := ended(t, r); got != (ran{1, "", "letterati: No such agent.\n"}) {
		t.Errorf("an event that was refused: %+v", got)
	}

	// From a pipe, with a line break at its end and what a database cannot keep.
	var said strings.Builder
	piped := make(chan int, 1)
	go func() {
		piped <- daemon.Run([]string{"event"}, strings.NewReader("Two\x00\nlines \xff.\n"), &said, &said)
	}()
	if e = nextEvent(t, list); e.GetText() != "Two\nlines \uFFFD." {
		t.Errorf("from a pipe: %q", e.GetText())
	}
	settle(t, c, e.GetId(), "")
	if code := <-piped; code != 0 || said.String() != "" {
		t.Errorf("from a pipe: %d %s", code, said.String())
	}

	for want, args := range map[string][]string{
		"there are no words": {"event", " \n"},
		"16 KiB of text":     {"event", strings.Repeat("a", daemon.MaxEvent+1)},
		"not defined: -loud": {"event", "--loud", "hey"},
	} {
		if got := ended(t, letterati(args...)); got.code != 1 || !strings.Contains(got.err, want) {
			t.Errorf("want %q: %+v", want, got)
		}
	}
	if files := left(t, s); len(files) != 0 {
		t.Errorf("still there: %v", files)
	}
}

// TestEventsAreKept: none is lost while no core listens or the daemon is another one,
// each comes until the core has it, and there is an end to how many are kept.
func TestEventsAreKept(t *testing.T) {
	s := newSpace(t)
	s.start(0)
	t.Setenv("HOME", s.home)
	t.Setenv("LETTERATI_AGENT", "Ada")
	t.Setenv("LETTERATI_LANGUAGE", "")
	got := ended(t, letterati("event", "First."))
	if got.code != 0 || !strings.Contains(got.err, "It is kept") {
		t.Errorf("without a core: %+v", got)
	}
	s.kill()
	// Not even the daemon is there.
	if got := ended(t, letterati("event", "Second.")); got.code != 0 || !strings.Contains(got.err, "It is kept") {
		t.Errorf("without a daemon: %+v", got)
	}
	// What no program of ours has written is passed over.
	dir := s.home + "/.letterati/events/"
	put(t, dir+uuid.NewString()+".json", "{broken")
	put(t, dir+"..json", `{"text":"hey"}`)
	if err := os.Symlink("/etc/passwd", dir+uuid.NewString()+".json"); err != nil {
		t.Fatal(err)
	}

	c, _ := s.start(1)
	list, stop := followed(t, c)
	first, second := nextEvent(t, list), nextEvent(t, list)
	if first.GetText() != "First." || second.GetText() != "Second." || !first.GetKept() || !second.GetKept() {
		t.Errorf("kept: %+v, %+v", first, second)
	}
	settle(t, c, first.GetId(), "")
	stop() // before the second was settled
	list, stop = followed(t, c)
	defer stop()
	if again := nextEvent(t, list); again.GetId() != second.GetId() || !again.GetKept() {
		t.Errorf("again: %+v", again)
	}
	settle(t, c, second.GetId(), "")

	// A crowd, as the command would have left it.
	b, _ := json.Marshal(map[string]any{"occurred_at": time.Now(), "text": "hey", "agent": "Ada"})
	for range daemon.MaxWaiting {
		id, err := uuid.NewV7()
		if err != nil {
			t.Fatal(err)
		}
		put(t, dir+id.String()+".json", string(b))
	}
	if got := ended(t, letterati("event", "One more.")); got.code != 1 || !strings.Contains(got.err, fmt.Sprint(daemon.MaxWaiting, " events are waiting")) {
		t.Errorf("one too many: %+v", got)
	}
	seen := map[string]bool{}
	for range daemon.MaxWaiting {
		e := nextEvent(t, list)
		if seen[e.GetId()] || e.GetText() != "hey" {
			t.Fatalf("twice, or another: %+v", e)
		}
		seen[e.GetId()] = true
	}
}
