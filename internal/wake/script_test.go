package wake_test

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/stickers"
	"github.com/letterati/letterati/internal/tests3"
	"github.com/letterati/letterati/internal/timeline"
	"github.com/letterati/letterati/internal/wake"
)

func program(code string) llm.ToolCall { return call("run_js", map[string]any{"code": code}) }

// hasty starts the core anew, where a call has no time of its own once somebody speaks.
func (w *world) hasty() {
	w.stop()
	w.grace = time.Millisecond
	w.run()
}

var processID = regexp.MustCompile(`"process":"(process_[a-z0-9]{8})"`)

// alone waits until no call is in the background and nobody has to wake.
func (h *house) alone() {
	h.t.Helper()
	h.until("no call in the background", func() bool {
		h.clock.Advance(100 * time.Millisecond)
		return h.count("SELECT count(*) FROM background_calls") == 0
	})
	h.passed()
}

// keeps is the line of a program that writes one into her private memory.
func keeps(line string) string {
	return fmt.Sprintf("await edit_memory({ memory: \"private\", old_text: \"\", new_text: \"- %s\" });\n", line)
}

// What the functions give back fits together: what one says can be given to the next one, and
// is what a call of the tool does. What an agent says is not among them.
func TestAnAgentRunsAProgram(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	h.mind("Ada", "room: Paint the wall.", sayTo("Which one?"))
	paint, home := h.open("Paint the wall.", "Ada"), h.home("Ada")
	h.passed()
	library := stickers.Library{Clock: h.clock}
	if _, err := library.Add(t.Context(), h.pool, h.ids["Ada"],
		stickers.New{Name: "cat", File: h.stores("cat.png", tests3.PNG(8, 8)).ID, Is: events.Sticker{Format: events.StickerStatic, Emoji: "😽"}}, 0); err != nil {
		t.Fatal(err)
	}
	h.mind("Ada", "home: Look around.", call("describe_function", map[string]any{"function": "change_sticker"}), call("describe_function", map[string]any{"function": "say"}), program(`
const { rooms } = await list_rooms();
const { room, link } = rooms.find((r) => r.topic === "Paint the wall.");
const { messages, before } = await room_history({ room });
const asked: any = messages.find((m) => m.from === "Kim");
const past = await search_past({ words: "wall", from: asked.at, to: asked.at });
`+keeps("the wall")+`
const { text } = await read_memory({ memory: "private" });
await change_sticker({ name: "cat", new_name: "kitten", favorite: true });
const { stickers } = await find_stickers({});
await view_picture({ id: stickers[0].file });
await archive_room({ room });
console.log([typeof say, typeof react, typeof pass_on, typeof open_room, typeof invite, typeof run_js].join());
return [messages.map((m) => m.from + ": " + m.text), before, past.found, past.messages[0].room === room, text, stickers[0].name, stickers[0].favorite, link];`), say("Done."))
	h.tells(home.Conversation, "Look around.")
	h.passed()
	ada := latest(h.asked("Ada"))
	got := results(ada, "run_js")
	if len(got) != 1 || !strings.HasPrefix(got[0], `{"ok":true,"calls":9,"returned":true,"pictures":["file_`) ||
		!strings.Contains(got[0], `["Kim: Paint the wall.","you: Which one?"],null,1,true,"- the wall","kitten",true,"/rooms/`+paint.String()+`"]`) ||
		!strings.HasSuffix(got[0], "Printed:\nundefined,undefined,undefined,undefined,undefined,undefined") {
		t.Errorf("she is told %s", got)
	}
	told := results(ada, "describe_function")
	if len(told) != 2 || !strings.HasPrefix(told[0], "{\"ok\":true,\"function\":\"change_sticker\"}\nchange_sticker({ name: string, new_name: string | null, note: string | null, favorite: boolean | null }): { ok: true }\n") ||
		strings.Count(told[0], "\n- ") != 4 || !strings.HasPrefix(told[1], `{"error":"function_not_found","function":"say","allowed":["add_event_listener",`) || strings.Contains(told[1], `"react"`) {
		t.Errorf("she is told of functions %s", told)
	}
	if n := len(pictures(t, ada)); n != 1 {
		t.Errorf("she sees %d pictures", n)
	}
	if _, archived := h.room(paint); !archived {
		t.Error("the room is not archived")
	}
	if got := h.talk(home.Conversation); !strings.HasSuffix(got, "|Ada: Done.") {
		t.Errorf("they said %s", got)
	}
	// The pages show its calls with the program, and as no part of a request.
	h.retold(home, h.asked("Ada"))
	n := 0
	for _, k := range h.wakes(timeline.WakeQuery{Agent: home.ID, Most: 1000}).Wakes {
		_, entries, _ := h.entries(home.ID, k.Seq, 0, 1000)
		n += len(slices.DeleteFunc(entries, func(one timeline.Trace) bool { return one.Within != "run_js" }))
	}
	if n != 9 {
		t.Errorf("the page has %d of its calls", n)
	}
}

// What a program did before it failed stays done, and is told. There is an end to what it can
// call.
func TestAProgramFails(t *testing.T) {
	h := newHouse(t, "Ada")
	home := h.home("Ada").Conversation
	for _, one := range []struct{ code, want string }{
		{keeps("one") + "await archive_room({ room: \"room_00000000\" });\n" + keeps("two"),
			`{"error":"call_failed","function":"archive_room","answer":{"error":"room_not_found"},"line":2,"calls":2,"done":1}`},
		{keeps("three") + "while (true) await list_wakes();", `{"error":"call_failed","function":"list_wakes","answer":{"error":"too_many_calls","max":100},"line":2,"calls":100,"done":1}`},
	} {
		h.mind("Ada", "home: "+one.want, program(one.code))
		h.tells(home, one.want)
		h.passed()
		_, got, _ := strings.Cut(all(latest(h.asked("Ada"))), one.want+"\n")
		if !strings.Contains(got, one.want) || strings.Count(got, "\n- edit_memory {") != 1 || !strings.Contains(got, "Done before that, and not taken back:\n- edit_memory {") {
			t.Errorf("%s\nis answered with %s", one.code, got)
		}
	}
	if got := h.count("SELECT count(*) FROM memories"); got != 2 {
		t.Errorf("%d versions of her memory", got)
	}
}

// With the agent's work in a room its program ends, too.
func TestARoomIsStoppedDuringAProgram(t *testing.T) {
	h := newHouse(t, "Ada")
	reached := make(chan struct{})
	h.finds(func(ctx context.Context, _ llm.Request) (llm.Result, error) {
		close(reached) // a second time would panic
		<-ctx.Done()
		return llm.Result{}, ctx.Err()
	})
	h.mind("Ada", "room: Why?", program(`
const wake = () => set_reminder({ time: "2027-01-18 09:00", text: "Look again." });
await wake();
try { await web_search({ question: "Why?" }); } catch {}
await wake();`), sayTo("I know why."))
	h.mind("Ada", "room: Never mind.")
	room := h.open("Why?", "Ada")
	h.until("she searches", func() bool {
		h.clock.Advance(100 * time.Millisecond)
		select {
		case <-reached:
			return true
		default:
			return false
		}
	})
	if err := h.rooms.Stop(t.Context(), room); err != nil {
		t.Fatal(err)
	}
	h.tells(room, "Never mind.")
	h.passed()
	if got := h.talk(room); got != "Kim: Why?|Kim stopped|Kim: Never mind." {
		t.Errorf("they said %s", got)
	}
	if got := results(latest(h.asked("Ada")), "run_js"); len(got) != 1 || !strings.HasPrefix(got[0], `{"error":"interrupted","calls":2,"done":1}`) || !strings.Contains(got[0], "\n- set_reminder {") {
		t.Errorf("she sees %s", got)
	}
	if got := len(h.pending("Ada")); got != 2 { // with the daily one
		t.Errorf("%d reminders", got)
	}
}

// A program goes on while its agent talks and rests, which wakes with what came of it, once.
// Whoever stops the agent's work there ends it, too, as the agent can itself.
func TestAProgramGoesOnInTheBackground(t *testing.T) {
	h := newHouse(t, "Ada")
	at := h.home("Ada")
	home, found := at.Conversation, make(chan struct{})
	h.finds(func(ctx context.Context, _ llm.Request) (llm.Result, error) {
		select {
		case <-found:
			return llm.Result{Text: "Because."}, nil
		case <-ctx.Done():
			return llm.Result{}, ctx.Err()
		}
	})
	code := keeps("before") + "const { text } = await web_search({ question: \"Why?\" });\nconsole.log(text);\n" + keeps("after") + "return \"Found.\";"
	h.hasty()
	begins := func(text string) string {
		h.mind("Ada", "home: "+text, program(code), say("There."))
		h.mind("Ada", "home: So?", say("On it."))
		const searches = "SELECT count(*) FROM timeline WHERE kind = 'called' AND body ? 'open'"
		before := h.count(searches)
		h.tells(home, text)
		h.until("it searches", func() bool { h.clock.Advance(100 * time.Millisecond); return h.count(searches) > before })
		h.tells(home, "So?")
		h.passed()
		ran := results(latest(h.asked("Ada")), "run_js")
		id := processID.FindStringSubmatch(ran[len(ran)-1])
		if id == nil || !strings.HasPrefix(ran[len(ran)-1], `{"state":"running",`) {
			t.Fatalf("she is told %s", ran)
		}
		return id[1]
	}
	told := func() string {
		_, got, _ := strings.Cut(all(latest(h.asked("Ada"))), `<event type="program_ended"`)
		return got
	}

	id := begins("Find out.")
	h.mind("Ada", "home: How far?", program("const { processes: [one] } = await list_processes();\nreturn [one.tool, one.process, await read_output({ process: one.process })];"))
	h.tells(home, "How far?")
	h.passed()
	if got := all(latest(h.asked("Ada"))); !strings.Contains(got, `"run_js","process_`) || !strings.Contains(got, `"calls":2,"wakes_you":true`) {
		t.Errorf("she sees %s", got)
	}
	h.mind("Ada", "home: Found.\n", say("Because."))
	found <- struct{}{}
	h.alone()
	if got := told(); !strings.Contains(got, `{"process":"`+id+`","ok":true,"calls":3,"returned":true,`) || !strings.Contains(got, "}\nFound.\n\nPrinted:\nBecause.\n</event>") {
		t.Errorf("she is told %s", got)
	}
	if got := h.talk(home); !strings.HasSuffix(got, "Kim: Find out.|Kim: So?|Ada: On it.|Kim: How far?|Ada: Because.") {
		t.Errorf("they said %s", got)
	}
	// All that it did is with the wake that ran it.
	h.retold(at, h.asked("Ada"))
	var ran []int
	for _, k := range h.wakes(timeline.WakeQuery{Agent: at.ID, Most: 1000}).Wakes {
		_, entries, _ := h.entries(at.ID, k.Seq, 0, 1000)
		if n := len(slices.DeleteFunc(entries, func(one timeline.Trace) bool { return one.Within != "run_js" })); n > 0 {
			ran = append(ran, n)
		}
	}
	if !slices.Equal(ran, []int{2, 3}) {
		t.Errorf("the wakes have %v of its calls", ran)
	}

	begins("And now?")
	asked := len(h.asked("Ada"))
	if err := h.rooms.Stop(t.Context(), home); err != nil {
		t.Fatal(err)
	}
	h.alone()
	if n := len(h.asked("Ada")); n != asked {
		t.Errorf("she woke %d times for that", n-asked)
	}
	id = begins("Once more.")
	if got := told(); strings.Count(got, `"error":"interrupted","calls":2,"done":1`) != 1 {
		t.Errorf("she is told %s", got)
	}
	h.mind("Ada", "home: Leave it.", program("return await stop_process({ process: \""+id+"\" });"))
	h.tells(home, "Leave it.")
	h.alone()
	ended := results(latest(h.asked("Ada")), "run_js")
	if got := ended[len(ended)-1]; !strings.Contains(got, `{"state":"stopped","calls":2,"done":1,`) || strings.Count(told(), `type="program_ended"`) != 1 {
		t.Errorf("she is told %s, and %s", got, told())
	}
	if got := h.count("SELECT count(*) FROM memories"); got != 4 { // the last two never came to "after"
		t.Errorf("%d versions of her memory", got)
	}
}

// Where people from outside speak an agent has programs in the background as well, and reaches
// none that it runs elsewhere.
func TestAProgramInTheBackgroundOfAGroup(t *testing.T) {
	m, _ := gardeners(t, "Ada")
	m.finds(func(ctx context.Context, _ llm.Request) (llm.Result, error) {
		<-ctx.Done()
		return llm.Result{}, ctx.Err()
	})
	m.hasty()
	m.mind("Ada", "home: Find out.", program("await web_search({ question: \"Why?\" });"))
	m.tells(m.home("Ada").Conversation, "Find out.")
	m.until("she searches", func() bool {
		m.clock.Advance(100 * time.Millisecond)
		return m.runner.Work(m.home("Ada").Member).Doing == wake.Searching
	})
	m.tells(m.home("Ada").Conversation, "So?")
	m.passed()
	ran := results(latest(m.asked("Ada")), "run_js")
	id := processID.FindStringSubmatch(strings.Join(ran, ""))
	if id == nil {
		t.Fatalf("she is told %s", ran)
	}
	m.mind("Ada", "chat: Stop it.", program("try { await stop_process({ process: \""+id[1]+"\" }); } catch (e) { return \"It is \" + e.error; }"), say("There is none."))
	m.talks(mira, "Stop it.", "Ada")
	m.until("she says so", func() bool {
		m.clock.Advance(100 * time.Millisecond)
		return strings.HasSuffix(m.spoken("Ada"), "There is none.")
	})
	m.passed()
	if got := strings.Join(results(latest(m.asked("Ada")), "run_js"), ""); !strings.Contains(got, "It is process_not_found") {
		t.Errorf("her program is told %s", got)
	}
	if n := m.count("SELECT count(*) FROM background_calls"); n != 1 {
		t.Errorf("%d go on", n)
	}
}

// A core may be killed after any of its transactions while a program runs, also in the
// background. Nothing of it is done twice, and what the agent is told of it is so, once.
func TestACoreIsKilledWhileAProgramRuns(t *testing.T) {
	w := newWorkshop(t, "Ada")
	w.Attach()
	w.gives("Ada", space.Exclusive)
	home := w.home("Ada").Conversation
	k := &killer{}
	cfg := w.pool.Config()
	cfg.ConnConfig.Tracer = k
	core, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(core.Close)
	w.core, w.Pool = core, core
	restart := func() {
		w.stop()
		w.Core(0)
		w.Await(space.StateConnected)
		w.run()
	}
	const rounds = 40
	survived, told := 0, map[string]int{}
	w.grace = time.Millisecond
	restart()
	for n := range rounds {
		name := fmt.Sprintf("round-%d-", n)
		// Two commands at the same time, and something before and after them.
		w.mind("Ada", "home: >\n"+name, program(keeps(name+"a")+
			"await Promise.all([1, 2].map(() => run_command({ space: \"Test\", command: \"echo ran >> "+name+"; sleep 0.1; echo went\" })));\n"+keeps(name+"b")))
		var once sync.Once
		killed := make(chan struct{})
		k.kill = func() { once.Do(func() { close(killed) }) }
		before := w.count("SELECT count(*) FROM timeline WHERE kind = 'called'")
		w.tells(home, name)
		k.left.Store(int32(n/2) + 1)
		// Half of them go on in the background, since somebody speaks meanwhile.
		spoke := n%2 == 0
		over := func() bool {
			w.clock.Advance(100 * time.Millisecond)
			if !spoke && w.count("SELECT count(*) FROM timeline WHERE kind = 'called'") > before {
				spoke = true
				w.tells(home, "So?")
			}
			return w.count("SELECT (SELECT count(*) FROM pending_wakes) + (SELECT count(*) FROM background_commands) + (SELECT count(*) FROM background_calls)") == 0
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
		w.until("the end of "+name, over)
		w.passed()

		_, sees, _ := strings.Cut(all(latest(w.asked("Ada"))), ">\n"+name)
		made, unsure, _ := strings.Cut(sees, "Begun, and nobody knows whether they were done:")
		ran := w.Machine.Root("cat " + w.Machine.Home + "/" + name + " 2>/dev/null | wc -l")
		kept := func(line string) bool {
			return w.count("SELECT count(*) FROM (SELECT text FROM memories WHERE name = '' ORDER BY version DESC LIMIT 1) m WHERE text LIKE '%- "+name+line+"%'") == 1
		}
		told["aside"] += strings.Count(sees, `<event type="program_ended"`)
		if n := strings.Count(sees, `,"calls":4,"returned"`) + strings.Count(sees, `"error":"interrupted","calls":`); n != 1 {
			t.Errorf("%s: she is told %d times of its end: %s", name, n, sees)
		}
		if strings.Contains(sees, `"ok":true,"calls":4,`) {
			told["ok"]++
			if !kept("a") || !kept("b") || ran != "2" {
				t.Errorf("%s: it ran %s times, and she is told that all went well: %s", name, ran, sees)
			}
			continue
		}
		told["interrupted"]++
		for _, line := range []string{"a", "b"} {
			if says := strings.Contains(made, `"- `+name+line+`"`); says != kept(line) {
				t.Errorf("%s: line %s is kept: %v, and she sees %s", name, line, kept(line), sees)
			}
		}
		const command = "\n- run_command {"
		done, open := strings.Count(made, command), strings.Count(unsure, command)
		told["done"] += done
		told["unknown"] += open
		if n, _ := strconv.Atoi(ran); n < done || n > done+open {
			t.Errorf("%s: it ran %s times, and she sees %s", name, ran, sees)
		}
	}
	if survived == 0 || told["ok"] < survived || told["done"] == 0 || told["unknown"] == 0 || told["aside"] == 0 {
		t.Errorf("%d of %d cores were not killed, and she was told %v", survived, rounds, told)
	}
}
