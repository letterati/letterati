package wake_test

import (
	"context"
	"fmt"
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
)

func program(code string) llm.ToolCall { return call("run_js", map[string]any{"code": code}) }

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

// A core may be killed after any of its transactions while a program runs. Nothing of it is
// done twice, and what the agent is told of it is so.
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
	const rounds = 18
	survived, told := 0, map[string]int{}
	restart()
	for n := range rounds {
		name := fmt.Sprintf("round-%d-", n)
		// Two commands at the same time, and something before and after them.
		w.mind("Ada", "home: >\n"+name, program(keeps(name+"a")+
			"await Promise.all([1, 2].map(() => run_command({ space: \"Test\", command: \"echo ran >> "+name+"; sleep 0.1; echo went\" })));\n"+keeps(name+"b")))
		var once sync.Once
		killed := make(chan struct{})
		k.kill = func() { once.Do(func() { close(killed) }) }
		w.tells(home, name)
		k.left.Store(int32(n) + 1)
		over := func() bool {
			w.clock.Advance(100 * time.Millisecond)
			return w.count("SELECT (SELECT count(*) FROM pending_wakes) + (SELECT count(*) FROM background_commands)") == 0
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
		if strings.Contains(sees, `{"ok":true,"calls":4,`) {
			told["ok"]++
			if !kept("a") || !kept("b") || ran != "2" {
				t.Errorf("%s: it ran %s times, and she is told that all went well: %s", name, ran, sees)
			}
			continue
		}
		told["interrupted"]++
		if !strings.Contains(sees, `{"error":"interrupted","calls":`) {
			t.Errorf("%s: she sees %s", name, sees)
		}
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
	if survived == 0 || told["ok"] < survived || told["done"] == 0 || told["unknown"] == 0 {
		t.Errorf("%d of %d cores were not killed, and she was told %v", survived, rounds, told)
	}
}
