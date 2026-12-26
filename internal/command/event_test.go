package command_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/command"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/space"
)

// heard is a program's word that an agent is to read.
type heard struct {
	member uuid.UUID
	events.Program
	wakes bool
}

// heardBy is all that programs told an agent and that it has not read, in order.
func (b *bench) heardBy(a agents.Agent) []heard {
	b.t.Helper()
	rows, err := b.Pool.Query(b.t.Context(), `SELECT d.member_id, e.payload, d.wakes FROM deliveries d JOIN events e ON e.id = d.event_id JOIN members m ON m.id = d.member_id
		WHERE e.kind = 'program' AND m.person_id = $1 AND d.state = 'pending' AND e.author_id = d.member_id ORDER BY e.id`, a.ID)
	if err != nil {
		b.t.Fatal(err)
	}
	defer rows.Close()
	var out []heard
	for rows.Next() {
		var h heard
		var payload []byte
		if err := rows.Scan(&h.member, &payload, &h.wakes); err != nil {
			b.t.Fatal(err)
		}
		if err := json.Unmarshal(payload, &h.Program); err != nil {
			b.t.Fatal(err)
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		b.t.Fatal(err)
	}
	return out
}

// awaits waits until an agent has that many of them.
func (b *bench) awaits(a agents.Agent, n int) []heard {
	b.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if got := b.heardBy(a); len(got) == n || time.Now().After(deadline) {
			if len(got) != n {
				b.t.Fatalf("%s is told %+v, want %d", a.Name, got, n)
			}
			return got
		}
	}
}

func (b *bench) due(member uuid.UUID) (due bool) {
	b.t.Helper()
	if err := b.Pool.QueryRow(b.t.Context(), "SELECT EXISTS (SELECT FROM pending_wakes WHERE member_id = $1 AND due_at <= now() + interval '1 second')", member).Scan(&due); err != nil {
		b.t.Fatal(err)
	}
	return due
}

// loose runs a command on the machine that no agent has started, as cron does.
func (b *bench) loose(line string) string {
	b.t.Helper()
	return strings.TrimSpace(b.Machine.Root("su -s /bin/sh " + b.Machine.User + " -c '" + line + "' </dev/null 2>&1; echo \"exit $?\""))
}

const bin = "~/.letterati/bin/letterati "

// TestAnEventWakesItsAgent: it comes where the program was started, or in the main
// conversation; only an agent that may use the Space is told, and nobody has to guess.
func TestAnEventWakesItsAgent(t *testing.T) {
	b := newBench(t)
	ada, kim := b.somebody("Ada", "ada-1"), b.somebody("Kim", "")
	b.Attach()
	b.Give(b.ID, ada.ID, space.Authorized)
	_, there := b.room(false, ada)

	if c := b.runs(ada, there[0], `sh -c 'letterati event "It rains."'`); c.ExitCode != 0 || c.Output != "" {
		t.Errorf("an event from a room: %+v", c)
	}
	if got := b.awaits(ada, 1)[0]; got != (heard{there[0], events.Program{Text: "It rains.", Space: "Test"}, true}) || !b.due(there[0]) || b.due(ada.Member) {
		t.Errorf("heard in the room: %+v", got)
	}
	if out := b.loose(bin + `event "It is late."`); out != "exit 0" {
		t.Errorf("from cron: %s", out)
	}
	if got := b.awaits(ada, 2)[1]; got.member != ada.Member || got.Text != "It is late." || got.Room != "" || !b.due(ada.Member) {
		t.Errorf("heard in the main conversation: %+v", got)
	}

	// Root's cron leaves a file that the daemon, which is not root, has to read.
	if out := b.Machine.Root("umask 077; HOME=/root " + b.Machine.Home + "/.letterati/bin/letterati --agent ada-1 event 'From root.' 2>&1; echo \"exit $?\""); out != "exit 0" {
		t.Errorf("from root: %s", out)
	}
	if got := b.awaits(ada, 3)[2]; got.member != ada.Member || got.Text != "From root." {
		t.Errorf("heard from root: %+v", got)
	}

	// A program that was started in a room which is archived meanwhile.
	id, late := b.room(false, ada)
	c := b.runs(ada, late[0], `(while ! [ -e ~/go ]; do sleep 0.1; done; letterati event "Done."; touch ~/went) >/dev/null 2>&1 & echo started`)
	if c.Output != "started" {
		t.Fatalf("a program in the background: %+v", c)
	}
	b.exec("UPDATE conversations SET archived_at = now() WHERE id = $1", id)
	b.loose("touch ~/go")
	if got := b.awaits(ada, 4)[3]; got.member != ada.Member || got.Text != "Done." || got.Room != "The harbour" {
		t.Errorf("heard after the room was archived: %+v", got)
	}

	// Another agent joins.
	b.Give(b.ID, kim.ID, space.Authorized)
	for _, r := range []struct{ line, want string }{
		{bin + "event Hey.", "more than one agent"},
		{bin + "--agent Nobody event Hey.", "is no agent that may use this Space"},
	} {
		if out := b.loose(r.line); !strings.Contains(out, r.want) || !strings.HasSuffix(out, "exit 1") || strings.Contains(out, "Kim") {
			t.Errorf("%s: %s", r.line, out)
		}
	}
	if out := b.loose(bin + "--agent kim event Hey."); out != "exit 0" {
		t.Errorf("for Kim: %s", out)
	}
	if got := b.awaits(kim, 1)[0]; got.member != kim.Member || got.Text != "Hey." {
		t.Errorf("Kim heard %+v", got)
	}
	// It has the Space no more.
	if err := b.Revoke(t.Context(), b.ID, kim.ID); err != nil {
		t.Fatal(err)
	}
	if out := b.loose(bin + "--agent kim event Hey."); !strings.Contains(out, "is no agent that may use this Space") {
		t.Errorf("for Kim, who may not: %s", out)
	}
	b.awaits(kim, 1)
	b.awaits(ada, 4)
}

// TestAnEventWaitsForItsAgent: a paused agent is told when it goes on, one that the
// user says goodbye to is not, and what waits has an end.
func TestAnEventWaitsForItsAgent(t *testing.T) {
	b := newBench(t)
	ada := b.somebody("Ada", "")
	b.Attach()
	b.Give(b.ID, ada.ID, space.Authorized)
	if err := b.agents.Pause(t.Context(), ada.ID); err != nil {
		t.Fatal(err)
	}
	if out := b.loose(bin + "event Hey."); out != "exit 0" {
		t.Errorf("for a paused agent: %s", out)
	}
	if got := b.awaits(ada, 1)[0]; !got.wakes || !b.due(ada.Member) { // what is dormant is left out where wakes begin
		t.Errorf("a paused agent is told %+v", got)
	}
	b.exec("INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) SELECT 'crowd:' || n, 'program', $1, $2, '{}', now(), '' FROM generate_series(2, $3::int) n", ada.Conversation, ada.Member, command.MaxUnheard)
	b.exec("INSERT INTO deliveries (event_id, member_id, wakes) SELECT id, $1, true FROM events WHERE request_id LIKE 'crowd:%'", ada.Member)
	if out := b.loose(bin + "event Hey."); !strings.Contains(out, "is waiting to be read already") || !strings.HasSuffix(out, "exit 1") {
		t.Errorf("one too many: %s", out)
	}
	b.exec("UPDATE deliveries SET state = 'handled'")
	if err := errors.Join(b.agents.Resume(t.Context(), ada.ID), b.agents.SayGoodbye(t.Context(), ada.ID, "", "")); err != nil {
		t.Fatal(err)
	}
	if out := b.loose(bin + "event Hey."); !strings.Contains(out, "are parting") || !strings.HasSuffix(out, "exit 1") {
		t.Errorf("while they say goodbye: %s", out)
	}
	if got := b.heardBy(ada); len(got) != 0 {
		t.Errorf("told all the same: %+v", got)
	}
}

// journal is a log that several goroutines write.
type journal struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (j *journal) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.b.Write(p)
}

func (j *journal) String() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.b.String()
}

// TestNoEventIsLost: not while the core is away, not with the line, and not with a new
// daemon; and none comes twice, though nobody can tell the core that it has it.
func TestNoEventIsLost(t *testing.T) {
	b := newBench(t)
	log := &journal{}
	b.Log = log
	ada := b.somebody("Ada", "")
	b.Attach()
	b.Give(b.ID, ada.ID, space.Authorized)

	b.StopCore()
	if out := b.loose(bin + `event "a quiet word 1"`); !strings.Contains(out, "It is kept") || !strings.HasSuffix(out, "exit 0") {
		t.Errorf("while the core is away: %s", out)
	}
	b.Core(1)
	b.answer()
	b.Await(space.StateConnected)
	b.awaits(ada, 1)

	// Programs go on while the line breaks again and again.
	stop := make(chan struct{})
	var cut sync.WaitGroup
	cut.Go(func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(400 * time.Millisecond):
				b.Wire.Cut()
			}
		}
	})
	const more = 20
	out := b.loose(`for i in $(seq 2 21); do ` + bin + `event "a quiet word $i" & sleep 0.1; done; wait`)
	close(stop)
	cut.Wait()
	if strings.Contains(out, "Not ") {
		t.Errorf("while the line breaks: %s", out)
	}
	var said []string
	for _, h := range b.awaits(ada, 1+more) {
		said = append(said, h.Text)
	}
	slices.Sort(said)
	if len(slices.Compact(said)) != 1+more {
		t.Errorf("heard %q", said)
	}

	// One that is taken, but the machine does not know. It lies there again.
	line := `cp ~/.letterati/events/*.json ~/kept/`
	b.loose("mkdir -p ~/kept")
	b.StopCore()
	b.loose(bin + `event "a quiet word again"; ` + line)
	b.Core(1)
	b.answer()
	b.Await(space.StateConnected)
	b.awaits(ada, 2+more)
	b.StopCore()
	b.loose("cp ~/kept/*.json ~/.letterati/events/")
	b.Core(1)
	b.answer()
	b.Await(space.StateConnected)
	for deadline := time.Now().Add(20 * time.Second); b.loose("ls ~/.letterati/events") != "exit 0"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the machine keeps an event that the core has")
		}
	}
	b.awaits(ada, 2+more)
	if strings.Contains(log.String(), "a quiet word") {
		t.Error("the log has what was said")
	}
}
