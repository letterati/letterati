package codingagent_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/secrets"
	"github.com/letterati/letterati/internal/space"
)

// used are the steps of the last turn that are calls of tools.
func (d *desk) used() []codingagent.Step {
	d.T.Helper()
	turns := d.turns()
	var out []codingagent.Step
	for _, s := range d.steps(turns[len(turns)-1].ID) {
		if s.Kind != driver.Tool {
			continue
		}
		one, err := d.host.Step(d.T.Context(), s.ID)
		if err != nil {
			d.T.Fatal(err)
		}
		out = append(out, one.Step)
	}
	return out
}

func (d *desk) credential() (coding uuid.UUID, shown string) {
	d.T.Helper()
	if err := d.Pool.QueryRow(context.Background(), "SELECT c.id, c.id || '.' || c.credential FROM coding_agents c JOIN members m ON m.coding_agent_id = c.id WHERE m.conversation_id = $1", d.room).Scan(&coding, &shown); err != nil {
		d.T.Fatal(err)
	}
	return coding, shown
}

func TestTheToolsOfARoom(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, d *desk) {
		d.open("tools\ncall room_say {\"text\":\"Half <way>.\"}\ncall room_history {}\ncall room_say {\"text\":\"Hm?\",\"to\":[\"Nobody\"]}\nsay Done.")
		d.answered("Done.")
		if got := d.talk(); !strings.HasSuffix(got, "|It: Half <way>.|It: Done.") {
			t.Errorf("they said %s", got)
		}
		if len(d.agent().Requests) != 0 || strings.Contains(d.did(), "asked") {
			t.Error("it asked for approval")
		}
		used := d.used()
		if len(used) != 3 || used[0].Name != "room_say" || used[1].Name != "room_history" || used[0].State != driver.Done || used[2].State != driver.Failed {
			t.Fatalf("it used %+v", used)
		}
		if !strings.HasPrefix(used[0].Output, `{"ok":true`) || !strings.Contains(used[1].Output, "you: Half <way>.") || !strings.Contains(used[1].Output, "the user: tools") || !strings.Contains(used[2].Output, "Nobody") {
			t.Errorf("it was told %q, %q, %q", used[0].Output, used[1].Output, used[2].Output)
		}
		turns := d.turns()
		if first := d.steps(turns[len(turns)-1].ID)[0]; first.Text != "room_say, room_history, ask_for_secret_file, ask_for_secret_input" {
			t.Errorf("its tools are %q", first.Text)
		}

		// They are there when the session is gone on with, and what they say is
		// in its language.
		d.rests()
		if _, err := d.Pool.Exec(t.Context(), "UPDATE coding_agents SET language = 'zh-Hans'"); err != nil {
			t.Fatal(err)
		}
		d.say("call room_say {\"text\":\"\"}\nsay Again.")
		d.answered("Again.")
		if used := d.used(); len(used) != 1 || !strings.Contains(used[0].Output, `"error":"empty"`) {
			t.Errorf("it used %+v", used)
		}

		// While the core is away a call waits, and is done once.
		d.say("sleep 1\ncall room_say {\"text\":\"From afar.\"}\nsay Back.")
		d.works2()
		d.StopCore()
		d.stop()
		time.Sleep(2 * time.Second)
		if n := d.count("SELECT count(*) FROM events WHERE payload->>'text' = 'From afar.'"); n != 0 {
			t.Error("it was said without a core")
		}
		d.Core(1) // and a daemon of another version
		d.run()
		d.answered("Back.")
		if used := d.used(); len(used) != 1 || used[0].State != driver.Done {
			t.Errorf("it used %+v", used)
		}
		if n := d.count("SELECT count(*) FROM events WHERE payload->>'text' = 'From afar.'"); n != 1 {
			t.Errorf("it was said %d times", n)
		}

		// The user stops the room while a call waits.
		waits := make(chan struct{})
		d.OnCall(func(ctx context.Context, _ space.Call) (space.Answer, error) {
			close(waits)
			<-ctx.Done()
			return space.Answer{}, ctx.Err()
		})
		d.say("call room_say {\"text\":\"Never.\"}\nsay Never.")
		select {
		case <-waits:
		case <-time.After(20 * time.Second):
			t.Fatal("no call")
		}
		d.works()
		if err := d.rooms.Stop(t.Context(), d.room); err != nil {
			t.Fatal(err)
		}
		d.until("the turn to end", func() bool { return d.agent().Turn == nil })
		if turns := d.turns(); turns[len(turns)-1].State != driver.Stopped {
			t.Errorf("the turn is %+v", turns[len(turns)-1])
		}
	})
}

// works2 waits for a turn that runs, though there is no step yet.
func (d *desk) works2() {
	d.T.Helper()
	d.until("a turn", func() bool { return d.agent().Turn != nil })
}

func TestWhoMayCall(t *testing.T) {
	d := withVendors(t, "claude")
	d.open("sleep 600")
	d.works2()
	_, other := d.credential()
	theirs := d.room
	d.open("sleep 600")
	d.works2()
	coding, own := d.credential()
	id, _, _ := strings.Cut(own, ".")
	_, secret, _ := strings.Cut(other, ".")
	call := func(c space.Call) space.Answer {
		t.Helper()
		if c.ID == "" {
			c.ID = uuid.NewString()
		}
		if c.Arguments == nil {
			c.Arguments = json.RawMessage(`{"text":"Hi."}`)
		}
		if c.Tool == "" {
			c.Tool = "room_say"
		}
		a, err := d.host.Call(t.Context(), c)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	said := func(room uuid.UUID) int {
		return d.count("SELECT count(*) FROM events WHERE conversation_id = $1 AND payload->>'text' = 'Hi.'", room)
	}
	for name, c := range map[string]space.Call{
		"nobody":          {Space: d.ID},
		"no id":           {Space: d.ID, Credential: "x." + secret},
		"a wrong secret":  {Space: d.ID, Credential: id + "." + uuid.NewString()},
		"another's":       {Space: d.ID, Credential: id + "." + secret},
		"somebody gone":   {Space: d.ID, Credential: uuid.NewString() + "." + secret},
		"another Space":   {Space: uuid.New(), Credential: own},
		"no call's id":    {Space: d.ID, Credential: own, ID: "x"},
		"another tool":    {Space: d.ID, Credential: own, Tool: "say"},
		"wrong arguments": {Space: d.ID, Credential: own, Arguments: json.RawMessage(`{"text":["Hi."]}`)},
		"no JSON":         {Space: d.ID, Credential: own, Arguments: json.RawMessage(`{"text"`)},
	} {
		if a := call(c); !a.Failed || a.Text == "" {
			t.Errorf("%s: %+v", name, a)
		}
	}
	if said(d.room)+said(theirs) != 0 {
		t.Error("something was said")
	}

	// The same call twice, and at once.
	same := space.Call{Space: d.ID, Credential: own, ID: uuid.NewString()}
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			if a := call(same); a.Failed {
				t.Errorf("said again: %+v", a)
			}
		})
	}
	all.Wait()
	if said(d.room) != 1 {
		t.Errorf("said %d times", said(d.room))
	}
	// Each in its own room.
	if a := call(space.Call{Space: d.ID, Credential: other}); a.Failed || said(theirs) != 1 || said(d.room) != 1 {
		t.Errorf("the other: %+v", a)
	}

	// It ends with its program, and with the room.
	for _, sql := range []string{"UPDATE coding_agents SET process_id = '' WHERE id = $1", "UPDATE conversations SET archived_at = now() WHERE id = (SELECT conversation_id FROM members WHERE coding_agent_id = $1)"} {
		var process string
		if err := d.Pool.QueryRow(t.Context(), "SELECT process_id FROM coding_agents WHERE id = $1", coding).Scan(&process); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Pool.Exec(t.Context(), sql, coding); err != nil {
			t.Fatal(err)
		}
		if a := call(space.Call{Space: d.ID, Credential: own}); !a.Failed {
			t.Errorf("after %s: %+v", sql, a)
		}
		if _, err := d.Pool.Exec(t.Context(), "UPDATE coding_agents SET process_id = $2 WHERE id = $1", coding, process); err != nil {
			t.Fatal(err)
		}
	}
}

// logs are what the cores log, and the test's output too.
type logs struct {
	io.Writer
	mu  sync.Mutex
	all strings.Builder
}

func (l *logs) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.all.Write(b)
	return l.Writer.Write(b)
}

// Neither the credential nor what is said is in a log or in the list of
// processes, on either side.
func TestNothingOfItIsLogged(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, d *desk) {
		l := &logs{Writer: t.Output()}
		d.Log = l
		d.Core(0)
		d.run()
		d.Await(space.StateConnected)
		d.open("call room_say {\"text\":\"a quiet word\"}\ncall room_say {\"text\":\"\"}\nsay So.\nrun sleep 5")
		d.until("the calls", func() bool { return strings.Contains(d.did(), "So.") })
		_, shown := d.credential()
		_, secret, _ := strings.Cut(shown, ".")
		processes := d.Machine.Root("cat /proc/[0-9]*/cmdline | tr '\\0' ' '")
		if !strings.Contains(processes, "letterati-spaced mcp ") {
			t.Error("the tools' program does not run")
		}
		d.OnCall(func(context.Context, space.Call) (space.Answer, error) { panic("a quiet word") })
		d.say("call room_say {\"text\":\"a quiet word\"}")
		d.until("a panic in the log", func() bool {
			l.mu.Lock()
			defer l.mu.Unlock()
			return strings.Contains(l.all.String(), "panic: string")
		})
		there := d.Machine.Root("cat " + d.Machine.Home + "/.letterati/run/daemon.log " + d.Machine.Home + "/.letterati/processes/coding-*/errors 2>/dev/null || true")
		l.mu.Lock()
		defer l.mu.Unlock()
		for name, text := range map[string]string{"the core's log": l.all.String(), "the logs there": there, "the list of processes": processes} {
			if strings.Contains(text, secret) || strings.Contains(text, "quiet word") {
				t.Errorf("%s has it: %s", name, text)
			}
		}
	})
}

// A coding agent is told once that the user entered what it asked for, and never what it was. A
// call that comes again asks them once, and nobody asks where the room is over.
func TestACodingAgentAsksForASecret(t *testing.T) {
	d := withVendors(t, "claude")
	d.open("call ask_for_secret_file {\"secrets\":[{\"name\":\"Token\",\"path\":\"~/token\"}]}\nsay Asked.")
	d.answered("Asked.")
	if used := d.used(); len(used) != 1 || used[0].State != driver.Done || used[0].Output != `{"ok":true,"secret":"secret_1","card":"below_your_next_message"}` {
		t.Fatalf("it used %+v", used)
	}
	waiting, err := secrets.Waiting(t.Context(), d.Pool)
	if err != nil || len(waiting) != 1 || waiting[0].Secrets[0].Path != "~/token" || !waiting[0].ByCoding {
		t.Fatalf("waiting %+v %v", waiting, err)
	}
	entered := secrets.New(secrets.Options{Pool: d.Pool, Clock: d.clock, Log: slog.New(slog.DiscardHandler), Bell: d.Bell, Spaces: d.Manager})
	if r, err := entered.Provide(t.Context(), waiting[0].ID, [][]byte{[]byte("hush-hush")}, false); err != nil || r.State != secrets.Done {
		t.Fatalf("it is %+v %v", r, err)
	}
	d.until("it hears of it", func() bool { return len(d.turns()) == 2 && d.agent().Turn == nil })
	if n := d.count("SELECT count(*) FROM deliveries d JOIN events e ON e.id = d.event_id WHERE e.kind = 'secret_settled' AND d.state = 'handled'"); n != 1 {
		t.Errorf("told %d times", n)
	}
	if got := d.Machine.Root("cat " + d.Machine.Home + "/token"); got != "hush-hush" {
		t.Errorf("there is %q", got)
	}

	d.say("sleep 600")
	d.works2()
	_, own := d.credential()
	same := space.Call{Space: d.ID, Credential: own, ID: uuid.NewString(), Tool: "ask_for_secret_input", Arguments: json.RawMessage(`{"name":"Passphrase","command":"cat"}`)}
	for range 2 {
		if a, err := d.host.Call(t.Context(), same); err != nil || a.Failed {
			t.Errorf("%+v %v", a, err)
		}
	}
	if n := d.count("SELECT count(*) FROM secret_requests WHERE state = 'open'"); n != 1 {
		t.Errorf("asked %d times", n)
	}
	// What nobody waits for any more is taken back.
	if err := d.rooms.Archive(t.Context(), d.room); err != nil {
		t.Fatal(err)
	}
	if n := d.count("SELECT count(*) FROM secret_requests WHERE state = 'open'"); n != 0 {
		t.Error("it is still asked for")
	}
}
