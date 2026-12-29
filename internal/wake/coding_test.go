package wake_test

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/codingagent/codingtest"
	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

// newForge is a workshop with the vendors' programs, in a Space that Ada
// shares with the user.
func newForge(t *testing.T) *workshop {
	t.Helper()
	w := newWorkshop(t, "Ada")
	w.Attach()
	codingtest.Install(t, w.Fixture)
	w.gives("Ada", space.Authorized)
	return w
}

func openWith(topic, text string, in, directory any, with ...string) llm.ToolCall {
	return call("open_room", map[string]any{"topic": topic, "with": append([]string{}, with...), "text": text, "space": in, "directory": directory})
}

func history(args map[string]any) llm.ToolCall { return call("room_history", args) }

// coded waits until nobody is at work any more, neither agents nor coding agents.
func (w *workshop) coded() {
	w.t.Helper()
	w.until("nobody at work", func() bool {
		w.clock.Advance(100 * time.Millisecond)
		return w.count(`SELECT (SELECT count(*) FROM pending_wakes) + (SELECT count(*) FROM coding_turns WHERE state = 'running')
			+ (SELECT count(*) FROM deliveries d JOIN members m ON m.id = d.member_id WHERE d.wakes AND d.state = 'pending')`) == 0
	})
}

func (w *workshop) onlyRoom() uuid.UUID {
	w.t.Helper()
	list, err := w.rooms.List(w.t.Context(), false)
	if err != nil || len(list) != 1 {
		w.t.Fatalf("rooms %+v %v", list, err)
	}
	return list[0].ID
}

var turnID = regexp.MustCompile(`(turn_[0-9a-f]{8}), `)

// From the wish at home to the result there: Ada hands over, wakes when it is
// done, looks at what was done, is not content, hands over again and tells.
func TestAnAgentGivesWorkToACodingAgent(t *testing.T) {
	t.Parallel()
	for vendor, name := range rooms.CodingNames {
		t.Run(vendor, func(t *testing.T) {
			w := newForge(t)
			w.Machine.Root("mkdir " + w.Machine.Home + "/work && chown " + w.Machine.User + " " + w.Machine.Home + "/work")
			w.mind("Ada", "home: Fix the door.", openWith("The door", "say I look.\nrun echo creak; exit 3\nedit a.txt oil\nsay Half done.", nil, "work", strings.ToLower(name)), say("It is at it."))
			w.mind("Ada", "room: Whole.", call("pass_on", map[string]any{"text": "The door is mended."}))
			w.mind("Ada", "home: The door is mended.", say("It opens again."))
			w.before = func(_ context.Context, _ string, req llm.Request) error {
				if found := turnID.FindStringSubmatch(last(req)); inRoom(req) && found != nil && strings.HasSuffix(last(req), "]\nHalf done.") {
					w.mind("Ada", "room: Half done.", history(map[string]any{"before": nil, "turn": found[1]}), sayTo("run cat a.txt >> b.txt\nsay Whole.", name))
				}
				return nil
			}
			home := w.home("Ada").Conversation
			w.tells(home, "Fix the door.")
			w.coded()

			room := w.onlyRoom()
			if got, want := w.talk(room), "Ada: say I look.\nrun echo creak; exit 3\nedit a.txt oil\nsay Half done.|Kim: Half done.|Ada: run cat a.txt >> b.txt\nsay Whole.|Kim: Whole.|Ada pass"; got != want {
				t.Errorf("in the room %s", got)
			}
			if got := w.talk(home); got != "Kim: Fix the door.|Ada: It is at it.|Ada: It opens again." {
				t.Errorf("at home %s", got)
			}
			if got := w.Machine.Root("cat " + w.Machine.Home + "/work/b.txt"); strings.TrimSpace(got) != "oil" {
				t.Errorf("it made %q", got)
			}

			ada := w.asked("Ada")
			i := slices.IndexFunc(ada, inRoom)
			first := ada[i]
			if !strings.HasPrefix(unnumbered(first.Messages[0].Text), "[2026-12-23 Wed 17:00, you → "+name+"]\nsay I look.") {
				t.Errorf("she wakes there with %s", first.Messages[0].Text)
			}
			if got := last(first); !regexp.MustCompile(`^\[2026-12-23 Wed 17:\d\d, ` + name + ` → you\]\n\[turn_[0-9a-f]{8}, done after [\dms.]+\. Commands run: 1, failed: 1\. Files changed: a\.txt \(new, \+1 −0\)\.\]\nHalf done\.$`).MatchString(got) {
				t.Errorf("she wakes for %s", got)
			}
			if tools := toolNames(first); strings.Contains(tools, "invite") || !strings.Contains(first.System, "# Working with "+name) || !strings.Contains(first.System, "It works in "+w.Machine.Home+"/work in the Space “Test”") {
				t.Errorf("there she can %s, and is told %s", tools, first.System)
			}
			read := last(ada[i+1])
			for _, part := range []string{"- it said: I look.\n- command: echo creak; exit 3\n  exit code 3; it printed:\n  creak\n- files:\n  a.txt (new, +1 −0)\n", "+oil"} {
				if !strings.Contains(all(ada[i+1]), part) {
					t.Errorf("she reads %s\nand not %s", read, part)
				}
			}
			if n := w.count("SELECT count(*) FROM coding_turns"); n != 2 {
				t.Errorf("%d turns", n)
			}
			if got := all(latest(w.asked("Ada"))); !strings.Contains(got, "with "+name+", and said your message there, which it begins to work on.") {
				t.Errorf("she was told %s", got)
			}
		})
	}
}

// Whatever keeps a coding agent from working is told in words that lead on, and
// nothing is opened. Nothing is told of a Space she does not have.
func TestACodingAgentCannotBeBrought(t *testing.T) {
	w := newWorkshop(t, "Ada", "Bea")
	n := 0
	tries := func(c llm.ToolCall) string {
		t.Helper()
		n++
		text := fmt.Sprintf("Try %d.", n)
		w.mind("Ada", "home: "+text, c)
		w.tells(w.home("Ada").Conversation, text)
		w.coded()
		return last(latest(slices.DeleteFunc(w.asked("Ada"), inRoom)))
	}
	wants := func(got, want string) {
		t.Helper()
		if !strings.Contains(got, want) {
			t.Errorf("she is told %q, not %q", got, want)
		}
	}
	other, _ := w.AttachAnother("Atelier")
	w.Attach()
	// Without a Space she reads nothing of all this.
	wants(tries(openWith("The door", "Fix it.", nil, nil, "Codex")), "there is no agent called “Codex” whom you could bring. There are: Bea.")
	if req := latest(w.asked("Ada")); strings.Contains(req.System+toolsOf(req), "oding agent") {
		t.Errorf("without a Space she is told %s %s", req.System, toolsOf(req))
	}

	// In her own she can help herself.
	w.Give(other.ID, w.ids["Ada"], space.Exclusive)
	wants(tries(openWith("The door", "Fix it.", nil, nil, "Codex")), "Codex is not installed in the Space “Atelier”. That Space is your own, so you can install it there yourself with this command, and then try again: curl ")
	w.gives("Ada", space.Authorized)
	wants(tries(openWith("The door", "Fix it.", nil, nil, "Codex")), "say in space which one you mean: “Atelier”, “Test”.")
	wants(tries(openWith("The door", "Fix it.", "Test", nil, "Codex")), "Codex is not installed in the Space “Test”. Kim can install it there with this command: curl ")
	codingtest.Install(t, w.Fixture)
	stands := func(text string) {
		w.Machine.Root("mkdir -p " + w.Machine.Home + "/.fake-coding && echo '" + text + "' > " + w.Machine.Home + "/.fake-coding/settings.json && chown -R " + w.Machine.User + " " + w.Machine.Home + "/.fake-coding")
	}
	stands(`{"codex": {"signed_out": true}}`)
	wants(tries(openWith("The door", "Fix it.", "test", nil, "Codex")), "in the Space “Test”, Codex is not signed in. Only Kim can do that, by running this command there. Tell Kim so, and try again once it is done: codex login --device-auth")
	wants(tries(openWith("The door", "Fix it.", "Elsewhere", nil, "Codex")), "you have no Space called “Elsewhere”. You have: “Atelier”, “Test”.")
	wants(tries(openWith("The door", "Fix it.", "Test", "nowhere", "Codex")), "there is no directory nowhere in the Space “Test”")
	wants(tries(openWith("The door", "Fix it.", nil, nil, "Codex", "Bea")), "beside a coding agent there can be no other agent")
	wants(tries(openWith("The door", "Fix it.", nil, nil, "Codex", "Claude Code")), "nor a second coding agent")
	wants(tries(openWith("The door", " ", nil, nil, "Codex")), "text is empty")
	wants(tries(openWith(" ", "Fix it.", "Test", nil, "Claude Code")), "topic is empty")
	wants(tries(openWith("The door", "Fix it.", nil, nil, "Cody")), "There are: Bea, Antigravity, Claude Code, Codex, Pi.")
	w.Wire.Silence(true)
	w.Wire.Cut()
	w.until("the machine to be away", func() bool { return !w.Connected(w.ID) })
	wants(tries(openWith("The door", "Fix it.", "Test", nil, "Claude Code")), "the connection to the Space “Test” is lost")
	w.Wire.Silence(false)
	w.Await(space.StateConnected)
	if n := w.count("SELECT (SELECT count(*) FROM coding_agents) + (SELECT count(*) FROM conversations WHERE topic <> '')"); n != 0 {
		t.Errorf("%d were opened all the same", n)
	}
	// What has been put right since the last look is seen.
	stands(`{}`)
	wants(tries(openWith("The door", "say Done.", "Test", nil, "Codex")), "Opened the room “The door”")
	// Other agents are brought as before.
	wants(tries(openWith("Paint", "Which colour?", nil, nil, "Bea")), "with Bea, and said your message there")
}

// It goes on alone in a room of its own: there its tools begin in the directory of the
// room. Archived, that is quiet until it is taken up again.
func TestAnAgentGoesOnInARoomOfItsOwn(t *testing.T) {
	w := newForge(t)
	w.Machine.Root("mkdir " + w.Machine.Home + "/work && chown " + w.Machine.User + " " + w.Machine.Home + "/work")
	archive := call("change_room", map[string]any{"action": "archive", "room": nil, "space": nil, "directory": nil})
	w.mind("Ada", "home: Fix the door.", openWith("The door", "Look at the hinges.", nil, "work"), say("I go there."))
	w.mind("Ada", "room: Look at the hinges.", command("pwd > here", nil),
		call("read_file", map[string]any{"path": "here", "from": nil, "lines": nil, "space": nil}), archive, sayTo("They creak.", "Kim"))
	home := w.home("Ada").Conversation
	w.tells(home, "Fix the door.")
	w.coded()
	list, err := w.rooms.List(t.Context(), true)
	if err != nil || len(list) != 1 {
		t.Fatalf("archived %+v %v", list, err)
	}
	room := list[0].ID
	if got := w.talk(room); got != "Ada pass|Ada: They creak." {
		t.Errorf("in the room %s", got)
	}
	if got := all(latest(slices.DeleteFunc(w.asked("Ada"), inRoom))); !strings.Contains(got, "/rooms/"+room.String()+")") {
		t.Errorf("she is told %s", got)
	}

	w.mind("Ada", "home: And oil them.", call("pass_on", map[string]any{"room": room.String()[:8], "text": "Oil them."}))
	w.mind("Ada", "room: Oil them.", sayTo("Oiled.", "Kim"))
	w.tells(home, "And oil them.")
	w.coded()
	if got := w.talk(w.onlyRoom()); got != "Ada pass|Ada: They creak.|Ada pass|Ada: Oiled." {
		t.Errorf("then %s", got)
	}
	work := w.Machine.Home + "/work"
	if there := latest(w.asked("Ada")); !strings.Contains(there.System, "It works in "+work+" in the Space “Test”") || !strings.Contains(all(there), "\t"+work) {
		t.Errorf("there she reads %s", all(there))
	}
}

func invites(name string, in any) llm.ToolCall {
	return call("invite", map[string]any{"name": name, "space": in, "directory": nil})
}

// An agent brings one into the room it is in, and works with it at once. In its
// own Space it asks nobody; in one it shares, the user.
func TestAnAgentInvitesACodingAgent(t *testing.T) {
	t.Parallel()
	for _, own := range []bool{true, false} {
		for vendor, name := range rooms.CodingNames {
			t.Run(fmt.Sprintf("%s, own %t", vendor, own), func(t *testing.T) {
				w := newWorkshop(t, "Ada", "Bea")
				w.Attach()
				codingtest.Install(t, w.Fixture)
				w.gives("Ada", map[bool]space.Mode{true: space.Exclusive, false: space.Authorized}[own])
				w.mind("Ada", "room: The door creaks.", invites(name, nil), invites("Codex", nil), invites("Bea", nil), sayTo("ask echo oil > oil\nsay Oiled.", name))
				room := w.open("The door creaks.", "Ada")
				if !own {
					var id uuid.UUID
					w.until("a request", func() bool {
						w.clock.Advance(100 * time.Millisecond)
						return w.pool.QueryRow(context.Background(), "SELECT id FROM coding_requests WHERE state = 'waiting'").Scan(&id) == nil
					})
					if err := w.coding.Answer(t.Context(), id, driver.Approve, ""); err != nil {
						t.Fatal(err)
					}
				}
				w.coded()
				if got, want := w.talk(room), "Kim: The door creaks.|Ada joined|Ada: ask echo oil > oil\nsay Oiled.|Kim: Oiled."; got != want {
					t.Errorf("in the room %s", got)
				}
				if n := w.count("SELECT count(*) FROM coding_requests"); n != map[bool]int{true: 0, false: 1}[own] {
					t.Errorf("it asked %d times", n)
				}
				ada := w.asked("Ada")
				first, told, then := ada[1], all(ada[2]), latest(ada)
				if got := toolsOf(first); !strings.Contains(toolNames(first), "invite") || !strings.Contains(got, "Bring another agent or a coding agent into this room.") || !strings.Contains(got, "Not here now: Bea. Or “Codex”") {
					t.Errorf("she could do %s", got)
				}
				for _, want := range []string{name + " is in the room now, and has nothing to do yet.", "a coding agent is in this room. Beside it no other agent can come"} {
					if !strings.Contains(told, want) {
						t.Errorf("she is told %s\nand not %s", told, want)
					}
				}
				// From the next wake on she knows how to work with it, and remembers.
				if tools := toolNames(then); strings.Contains(tools, "invite") || !strings.Contains(toolsOf(then), "to read what a coding agent did in that turn") || !strings.Contains(then.System, "# Working with "+name) {
					t.Errorf("she can %s, and is told %s", tools, then.System)
				}
				if got := all(then); !strings.Contains(got, "The door creaks.") || !strings.Contains(got, "has nothing to do yet") || !strings.HasSuffix(last(then), "]\nOiled.") {
					t.Errorf("she remembers %s", got)
				}
			})
		}
	}
}

// Whoever asks for one where none can come is told why.
func TestACodingAgentCannotBeInvited(t *testing.T) {
	w := newWorkshop(t, "Ada", "Bea", "Cid")
	w.Attach()
	try := func(room uuid.UUID, text, want string) {
		t.Helper()
		w.mind("Ada", "room: "+text, invites("Codex", nil))
		w.tells(room, text, "Ada")
		w.coded()
		if got := last(latest(w.asked("Ada"))); !strings.Contains(got, want) {
			t.Errorf("she is told %q, not %q", got, want)
		}
	}
	two, one := w.open("Hello, you two.", "Ada", "Bea"), w.open("Hello, Ada.", "Ada")
	w.coded()
	try(two, "Get help.", "a coding agent can only be in a room with one agent, and there are more here")
	try(one, "Get help.", "a coding agent works in a Space of yours, and you have none now")
	w.gives("Ada", space.Exclusive)
	try(one, "And now?", "Codex is not installed in the Space “Test”. That Space is your own")
	if err := w.rooms.Remove(t.Context(), two, w.ids["Bea"]); err != nil {
		t.Fatal(err)
	}
	try(two, "Alone now.", "Codex is not installed in the Space “Test”")
	if n := w.count("SELECT count(*) FROM coding_agents"); n != 0 {
		t.Errorf("%d came", n)
	}
}

func toolsOf(req llm.Request) string {
	var b strings.Builder
	for _, t := range req.Tools {
		b.WriteString(t.Description + string(t.Parameters))
	}
	return b.String()
}

// She sees what it is at and what it waits for, from home too, and reads a long
// turn piece by piece.
func TestAnAgentLooksAtACodingAgent(t *testing.T) {
	w := newForge(t)
	home := w.home("Ada").Conversation
	room := uuid.New()
	open := codingagent.Opening{ID: room, Space: w.ID, Vendor: "claude", Agent: w.ids["Ada"], Text: "Begin.", TZ: "Asia/Shanghai", Language: "en"}
	w.mind("Ada", "room: Begin.", sayTo("run seq 1 2000\nrun seq 3000 4000\nrun seq 5000 6000\nrun seq 7000 8000\nask rm -rf x\nsay Done.", "Claude Code"))
	if err := w.coding.Open(t.Context(), open); err != nil {
		t.Fatal(err)
	}
	waiting := func() []codingagent.Request {
		all, err := w.coding.In(context.Background(), []uuid.UUID{room})
		if err != nil || all[room] == nil {
			t.Fatal(err)
		}
		return all[room].Requests
	}
	w.until("a request", func() bool { w.clock.Advance(100 * time.Millisecond); return len(waiting()) == 1 })
	reads := func(text string, args map[string]any) string {
		t.Helper()
		args["room"] = room.String()[:8]
		w.mind("Ada", "home: "+text, history(args))
		w.tells(home, text)
		w.passed()
		return last(latest(slices.DeleteFunc(w.asked("Ada"), inRoom)))
	}
	got := reads("How is it going?", map[string]any{"before": nil, "turn": nil})
	if !regexp.MustCompile(`\n\nClaude Code is at work now: turn_[0-9a-f]{8}, begun 2026-12-23 Wed 17:\d\d, under way for [\dms.]+\.\nWaits until Kim approves it: to run rm -rf x`).MatchString(got) {
		t.Errorf("she sees %s", got)
	}
	id := regexp.MustCompile(`(turn_[0-9a-f]{8})`).FindStringSubmatch(got)[1]
	if got = reads("Before that?", map[string]any{"before": 1, "turn": nil}); strings.Contains(got, "at work") {
		t.Errorf("an older page has %s", got)
	}

	got = reads("What has it done?", map[string]any{"before": nil, "turn": strings.ToUpper(id)})
	before := regexp.MustCompile(`read on with the same turn and before = (\d+)\.`).FindStringSubmatch(got)
	if before == nil || !strings.Contains(got, "it asked for approval of this: to run rm -rf x") || !strings.Contains(got, "It still waits for the answer") || !strings.Contains(got, "at the end:\n  …") || !strings.Contains(got, "\n  8000\n") || strings.Contains(got, "seq 1 2000") || len(got) > 8000 {
		t.Fatalf("she reads %s", got)
	}
	if got = reads("And before?", map[string]any{"before": json.RawMessage(before[1]), "turn": id}); !strings.Contains(got, "- command: seq 1 2000\n  exit code 0; it printed, at the end:") || strings.Contains(got, "8000") || strings.Contains(got, "read on") {
		t.Errorf("then she reads %s", got)
	}
	if got = reads("Another?", map[string]any{"before": nil, "turn": "00000000"}); !strings.Contains(got, "There is no turn with this id") {
		t.Errorf("for a wrong id %s", got)
	}
	// She waits for it twice, sees both and takes one back.
	wait := func(text string) llm.ToolCall {
		c := call("await", map[string]any{"room": "room_" + room.String()[:8], "text": text, "max_wait": "3d", "every": nil})
		c.ID = text
		return c
	}
	w.mind("Ada", "home: Tell me when it is done.", wait("Tell Kim."), wait("Tell Bea."), call("cancel_wake", map[string]any{"id": "await_2"}), call("list_wakes", map[string]any{}))
	w.tells(home, "Tell me when it is done.")
	w.passed()
	if got = last(latest(slices.DeleteFunc(w.asked("Ada"), inRoom))); !strings.Contains(got, "- await_1: in the room “Begin.” (room_"+room.String()[:8]+"), the coding agent stops; until 2026-12-26 Sat 17:") || strings.Contains(got, "await_2") || !strings.Contains(got, "- reminder_1: ") || !strings.Contains(got, "You have no rules of your own.") {
		t.Errorf("what is to wake her: %s", got)
	}
	if err := w.coding.Answer(t.Context(), waiting()[0].ID, driver.Deny, "Never."); err != nil {
		t.Fatal(err)
	}
	w.coded()
	if got = all(latest(slices.DeleteFunc(w.asked("Ada"), inRoom))); !strings.Contains(got, "await_1, which you set for yourself") || !strings.Contains(got, "\nTell Kim.\n") {
		t.Errorf("she is told of what she waited for: %s", got)
	}
	if got = reads("And now?", map[string]any{"before": nil, "turn": nil}); !strings.HasSuffix(got, "\n\nClaude Code is not at work now.") {
		t.Errorf("at the end %s", got)
	}
	if got = reads("Did it?", map[string]any{"before": nil, "turn": id}); !strings.Contains(got, "It was refused: Never.") {
		t.Errorf("at the end %s", got)
	}
}

// A core may be killed after any of its transactions, with an agent and a coding
// agent at work for each other. The next one goes on: one room, each word said
// and each command run once, and the agent woken once for each turn.
func TestACoreIsKilledWhileTheyWorkTogether(t *testing.T) {
	t.Parallel()
	const kills = 64
	for vendor, name := range rooms.CodingNames {
		t.Run(vendor, func(t *testing.T) {
			w := newForge(t)
			k := &killer{}
			cfg := w.pool.Config()
			cfg.ConnConfig.Tracer = k
			core, err := pgxpool.NewWithConfig(context.Background(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(core.Close)
			plain := w.Pool
			w.core, w.Pool = core, core
			restart := func() {
				w.stop()
				w.Core(0)
				w.Await(space.StateConnected)
				w.run()
			}
			home, survived := w.home("Ada").Conversation, 0
			for n := 1 + len(vendor)%5; n <= kills; n += 5 {
				round := fmt.Sprintf("r%d", n)
				w.mind("Ada", "home: Do "+round+".", openWith(round, "run echo one >> "+round+"\nsay First "+round+".", nil, nil, name))
				w.mind("Ada", "room: ]\nFirst "+round+".", sayTo("run echo two >> "+round+"\nsay Second "+round+".", name))
				w.mind("Ada", "room: ]\nSecond "+round+".", call("pass_on", map[string]any{"text": "Done " + round + "."}))
				w.mind("Ada", "home: Done "+round+".", say("It is "+round+"."))
				killed := make(chan struct{})
				k.kill = sync.OnceFunc(func() { close(killed) })
				k.left.Store(int32(n)) //nolint:gosec // few
				w.tells(home, "Do "+round+".")
				over := func() bool {
					w.clock.Advance(100 * time.Millisecond)
					return strings.HasSuffix(w.talk(home), "Ada: It is "+round+".") && w.count("SELECT count(*) FROM pending_wakes") == 0
				}
				w.until("the end, or a kill", func() bool {
					select {
					case <-killed:
						return true
					default:
						return over()
					}
				})
				select {
				case <-killed:
				default:
					survived++
				}
				k.left.Store(0)
				restart()
				w.until("the end of "+round, over)

				var room uuid.UUID
				if err := plain.QueryRow(t.Context(), "SELECT id FROM conversations WHERE topic = $1", round).Scan(&room); err != nil {
					t.Fatal(err)
				}
				if n := w.count("SELECT count(*) FROM conversations WHERE topic = '" + round + "'"); n != 1 {
					t.Errorf("%s: %d rooms", round, n)
				}
				want := fmt.Sprintf("Ada: run echo one >> %[1]s\nsay First %[1]s.|Kim: First %[1]s.|Ada: run echo two >> %[1]s\nsay Second %[1]s.|Kim: Second %[1]s.|Ada pass", round)
				if got := w.talk(room); got != want {
					t.Errorf("%s: they said %s", round, got)
				}
				if got := strings.Join(strings.Fields(w.Machine.Root("cat "+w.Machine.Home+"/"+round)), " "); got != "one two" {
					t.Errorf("%s: it ran %s", round, got)
				}
				if n := w.count(fmt.Sprintf(`SELECT count(*) FROM deliveries d JOIN members m ON m.id = d.member_id JOIN agents a ON a.person_id = m.person_id
					WHERE m.conversation_id = '%s' AND d.wakes AND d.state = 'handled'`, room)); n != 2 {
					t.Errorf("%s: she had %d reasons to wake there", round, n)
				}
				if n := w.count(fmt.Sprintf(`SELECT count(*) FROM coding_turns t JOIN members m ON m.coding_agent_id = t.coding_agent_id WHERE m.conversation_id = '%s' AND t.state = 'done'`, room)); n != 2 {
					t.Errorf("%s: %d turns", round, n)
				}
			}
			if survived == 0 {
				t.Errorf("there are more than %d transactions", kills)
			}
		})
	}
}
