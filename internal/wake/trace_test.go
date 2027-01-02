package wake_test

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/timeline"
)

// What internal/timeline reads back is held here to what a runner really writes.

func (w *world) wakes(o timeline.WakeQuery) timeline.WakePage {
	w.t.Helper()
	o.Now = w.clock.Now()
	p, err := timeline.Wakes(w.t.Context(), w.pool, o)
	if err != nil {
		w.t.Fatal(err)
	}
	return p
}

func (w *world) entries(agent uuid.UUID, of, after int64, most int) (timeline.ToldWake, []timeline.Trace, int64) {
	w.t.Helper()
	k, all, next, err := timeline.ReadWake(w.t.Context(), w.pool, agent, of, after, most, w.clock.Now())
	if err != nil {
		w.t.Fatal(err)
	}
	return k, all, next
}

// trace is what an agent did in a conversation, the first wake first: what it woke
// for, how that stands, and the kinds of its entries. A call without a result is
// "open", and one that failed "failed".
func (w *world) trace(agent, conversation uuid.UUID) string {
	w.t.Helper()
	var out []string
	for _, k := range slices.Backward(w.wakes(timeline.WakeQuery{Agent: agent, Conversation: conversation, Most: 1000}).Wakes) {
		var in []string
		steps := 0
		_, entries, _ := w.entries(agent, k.Seq, 0, 1000)
		for _, one := range entries {
			kind := one.Kind
			if one.Kind == timeline.KindResult {
				var r timeline.Result
				if err := one.Decode(&r); err != nil {
					w.t.Fatal(err)
				}
				if kind = one.Call.Name; r.Error {
					kind += " failed"
				}
			}
			in = append(in, kind)
			if one.Kind == timeline.KindStep {
				steps++
			}
			for range one.Open {
				in = append(in, "open")
			}
		}
		if steps != k.Steps {
			w.t.Errorf("wake %d has %d steps and tells of %d", k.Seq, steps, k.Steps)
		}
		why := "nothing"
		if k.Why != nil {
			why = k.Why.Kind
		}
		out = append(out, why+" "+k.State+": "+strings.Join(in, ", "))
	}
	return strings.Join(out, "\n")
}

func (w *world) traces(what, agent string, id, conversation uuid.UUID, want ...string) {
	w.t.Helper()
	if got := w.trace(id, conversation); got != strings.Join(want, "\n") {
		w.t.Errorf("%s, %s went through\n%s\nand not\n%s", what, agent, got, strings.Join(want, "\n"))
	}
}

func cutOff(context.Context, llm.Request) (llm.Result, error) {
	return llm.Result{Text: "and so on", Truncated: true, ToolCalls: []llm.ToolCall{say("half")}}, nil
}

const met = "letter over: heard, note, step, said, step"

func TestTheWakesOfATalk(t *testing.T) {
	w := meet(t,
		calls(color("400"), say("Blue.")), rests, // there is no such hue
		cutOff, calls(say("Short.")), rests,
		cutOff, cutOff, cutOff, // it gives up
		calls(say("Here.")), rests)
	for i, text := range []string{"Which colour?", "Tell me all.", "Tell me more.", "Are you there?"} {
		w.message(text)
		w.answered([]int{4, 7, 10, 12}[i])
	}
	a := w.agent()
	w.traces("after a talk", a.Name, a.ID, uuid.Nil, met,
		"message over: heard, step, change_self failed, said, step",
		"message over: heard, step, note, step, said, step",
		"message over: heard, step, note, step, note, step",
		"message over: heard, step, said, step")
}

func TestTheWakeOfANap(t *testing.T) {
	w := meet(t, calls(note("private", "- Kim sleeps badly")), writes("We said hello."), calls(say("Yes.")), rests)
	w.undisturbed()
	w.slept(1)
	w.message("Awake?")
	w.answered(6)
	a := w.agent()
	w.traces("after a nap", a.Name, a.ID, uuid.Nil, met,
		"nap over: heard, step, edit_memory, step, summary",
		"message over: heard, step, said, step")
}

func TestTheWakeOfAModelThatFails(t *testing.T) {
	var during string
	var w *world
	w = meet(t, fails(llm.KindRateLimited), calls(say("Here.")),
		func(context.Context, llm.Request) (llm.Result, error) {
			during = w.trace(w.agent().ID, uuid.Nil)
			return llm.Result{}, nil
		})
	w.message("Are you there?")
	w.until("it fails", func() bool { w.clock.Advance(time.Second); return w.agent().Problem != nil })
	a := w.agent()
	w.traces("while it waits", a.Name, a.ID, uuid.Nil, met, "message waiting: heard")
	w.message("Hello?")
	w.until("it is asked again", func() bool { w.clock.Advance(5 * time.Second); return w.said() == "Hello.|Here." })
	w.rested()
	if during != met+"\nmessage going: heard, heard, step, said" {
		t.Errorf("while it thinks: %s", during)
	}
	w.traces("after it", a.Name, a.ID, uuid.Nil, met, "message over: heard, heard, step, said, step")
}

func TestTheWakeOfALongTalk(t *testing.T) {
	w := newWorld(t)
	w.stop()
	w.long, w.keep = 1200, 300
	w.script = []reply{calls(say("one")), rests, calls(say("two")), rests, writes("Kim likes rain."), calls(say("three")), rests}
	w.run()
	w.write(letter("Ferney", "The letter."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()
	for i, about := range []string{"Rain", "Snow"} {
		w.message(about + strings.Repeat(" and so on and on", 200))
		w.answered([]int{4, 7}[i])
	}
	a := w.agent()
	w.traces("summed up", a.Name, a.ID, uuid.Nil, met,
		"message over: heard, step, said, step",
		"message over: heard, summary, note, step, said, step")
}

// stops lets a moment go by before and after the user stops a room.
func (h *house) stops(room uuid.UUID) {
	h.clock.Advance(time.Second)
	if err := h.rooms.Stop(context.Background(), room); err != nil {
		h.t.Error(err)
	}
	h.clock.Advance(time.Second)
}

// It is stopped before it answered at all, and between two calls. While it rests there
// is nothing to stop, and nothing is written down.
func TestTheWakesOfARoomThatIsStopped(t *testing.T) {
	h := newHouse(t, "Ada")
	thinks, searches := make(chan struct{}), make(chan struct{})
	reached := func(c chan struct{}) func() bool {
		return func() bool {
			h.clock.Advance(100 * time.Millisecond)
			select {
			case <-c:
				return true
			default:
				return false
			}
		}
	}
	h.before = func(ctx context.Context, _ string, req llm.Request) error {
		if inRoom(req) && strings.Contains(last(req), "\nWhich colour?\n") {
			close(thinks)
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	h.finds(func(ctx context.Context, _ llm.Request) (llm.Result, error) {
		close(searches)
		<-ctx.Done()
		return llm.Result{}, ctx.Err()
	})
	h.mind("Ada", "room: Which shape?", sayTo("I look."), search("Why?"), call("pass_on", map[string]any{"room": "main", "text": "Round."}))
	h.mind("Ada", "room: Go on.", sayTo("Gladly."))
	ada := h.ids["Ada"]
	room := h.open("Which colour?", "Ada")
	h.until("she thinks", reached(thinks))
	h.traces("while she thinks", "Ada", ada, room, "message going: heard")
	h.stops(room)
	h.passed()
	h.traces("stopped once", "Ada", ada, room, "message stopped: heard")

	h.tells(room, "Which shape?")
	h.until("she searches", reached(searches))
	h.stops(room)
	h.passed()
	h.traces("stopped twice", "Ada", ada, room, "message stopped: heard", "message stopped: heard, heard, step, open, open, said")

	h.tells(room, "Go on.")
	h.passed()
	h.stops(room) // nothing goes on there
	want := []string{
		"message stopped: heard",
		"message stopped: heard, heard, step, said, web_search failed, pass_on failed",
		"message over: heard, heard, step, said, step",
	}
	h.traces("after it went on", "Ada", ada, room, want...)
	h.mind("Ada", "room: Once more.")
	h.tells(room, "Once more.")
	h.passed()
	h.traces("after a rest", "Ada", ada, room, append(want, "message over: heard, step")...)
}

// A pause ends what goes on at home, and being taken out of a room what goes on
// there.
func TestTheWakesOfOneThatWasAway(t *testing.T) {
	h := newHouse(t, "Ada")
	var held atomic.Pointer[chan struct{}]
	hold := func() func() bool {
		c := make(chan struct{})
		held.Store(&c)
		return func() bool {
			h.clock.Advance(100 * time.Millisecond)
			select {
			case <-c:
				return true
			default:
				return false
			}
		}
	}
	h.before = func(ctx context.Context, _ string, _ llm.Request) error {
		if c := held.Swap(nil); c != nil {
			close(*c)
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	ada, home := h.ids["Ada"], h.home("Ada").Conversation
	thinks := hold()
	room := h.open("Which colour?", "Ada")
	h.until("she thinks", thinks)
	h.clock.Advance(time.Second)
	if err := h.rooms.Remove(t.Context(), room, ada); err != nil {
		t.Fatal(err)
	}
	h.passed()
	h.traces("taken out", "Ada", ada, room, "message stopped: heard")
	h.clock.Advance(time.Second)
	if err := h.rooms.Invite(t.Context(), room, ada); err != nil {
		t.Fatal(err)
	}
	h.passed()
	h.traces("back in the room", "Ada", ada, room, "message stopped: heard", "joined over: heard, step")

	thinks = hold()
	h.tells(home, "And now?")
	h.until("she thinks", thinks)
	h.clock.Advance(time.Second)
	h.pauses("Ada")
	h.passes(time.Hour)
	hello := "letter over: heard, note, step"
	h.traces("away", "Ada", ada, home, hello, "message waiting: heard")
	h.resumes("Ada")
	h.passed()
	h.traces("back", "Ada", ada, home, hello, "message stopped: heard", "resumed over: heard, step")
}

// A goodbye is a wake like any other. What goes on in a room waits for the end of
// it, and is over then, and so is a goodbye that takes too long.
func TestTheWakesOfAGoodbye(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	h.undisturbed()
	var rooms, homes atomic.Int32
	goOn := make(chan struct{})
	h.before = func(ctx context.Context, name string, req llm.Request) error {
		switch {
		case name != "Ada":
			return nil
		case inRoom(req):
			rooms.Add(1)
		case homes.Add(1) == 1:
			select {
			case <-goOn:
				return nil
			case <-ctx.Done():
			}
		case strings.Count(all(req), "is saying goodbye to you") < 2:
			return nil
		}
		<-ctx.Done()
		return ctx.Err()
	}
	ada, home := h.ids["Ada"], h.home("Ada").Conversation
	h.mind("Ada", "home: is saying goodbye to you", say("Farewell."))
	room := h.open("Which colour?", "Ada", "Bea")
	h.until("she thinks there", func() bool { h.clock.Advance(100 * time.Millisecond); return rooms.Load() == 1 })
	h.clock.Advance(time.Second)
	h.goodbye("Ada", "Goodbye.")
	h.until("she thinks at home", func() bool { h.clock.Advance(100 * time.Millisecond); return homes.Load() == 1 })
	hello := "letter over: heard, note, step"
	h.traces("meanwhile", "Ada", ada, home, hello, "goodbye going: note, heard, heard") // the note is that Bea has come
	h.traces("meanwhile", "Ada", ada, room, "message waiting: heard")
	h.clock.Advance(time.Second)
	close(goOn)
	h.parted("Ada")
	first := []string{hello, "goodbye over: note, heard, heard, step, said, step"}
	h.traces("after it", "Ada", ada, home, first...)
	h.traces("after it", "Ada", ada, room, "message stopped: heard")
	h.meets("Ada")
	h.passed()
	first = append(first, "met over: heard, step")
	h.traces("met again", "Ada", ada, home, first...)

	h.clock.Advance(time.Second)
	tried := homes.Load()
	h.goodbye("Ada", "")
	h.until("she thinks", func() bool { h.clock.Advance(100 * time.Millisecond); return homes.Load() > tried })
	h.passes(15 * time.Minute)
	h.parted("Ada")
	h.traces("after another that took too long", "Ada", ada, home, append(first, "goodbye stopped: heard")...)
}

// It is awake at home and in a room at the same time, so the entries of the two
// wakes stand among each other. Another agent sees none of them.
func TestTheWakesInTwoPlaces(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	home := h.home("Ada").Conversation
	// That Bea has come since her letter she is told first, so that both wakes are alike.
	h.tells(home, "Bea is here.")
	h.passed()
	told := "message over: note, heard, step"
	h.clock.Advance(time.Second)
	both := make(chan struct{})
	var there atomic.Int32
	h.before = func(_ context.Context, name string, req llm.Request) error {
		if name == "Ada" && strings.Contains(last(req), "Say it.") {
			if there.Add(1) == 2 {
				close(both)
			}
			select {
			case <-both:
			case <-time.After(10 * time.Second):
				t.Error("she is never in both places at once")
			}
		}
		return nil
	}
	h.mind("Ada", "room: Say it.", sayTo("The same.", "Bea"))
	h.mind("Ada", "home: Say it.", say("The same."))
	room := h.open("Say it.", "Ada", "Bea")
	h.tells(home, "Say it.")
	h.passed()
	ada, bea := h.ids["Ada"], h.ids["Bea"]
	here := "message over: heard, step, said, step"
	hello := "letter over: heard, note, step"
	h.traces("in the room", "Ada", ada, room, here)
	h.traces("at home", "Ada", ada, home, hello, told, here)
	h.traces("everywhere", "Ada", ada, uuid.Nil, hello, told, here, here)
	h.traces("in the room", "Bea", bea, room, "message over: heard, heard, step")
	h.traces("at Ada's", "Bea", bea, home, "")

	// In pages of any size, from either end, each wake comes once and is told of as a whole.
	whole := h.wakes(timeline.WakeQuery{Agent: ada, Most: 1000})
	ids := func(p timeline.WakePage) (out []int64) {
		for _, k := range p.Wakes {
			i := slices.IndexFunc(whole.Wakes, func(o timeline.ToldWake) bool { return o.Seq == k.Seq })
			if i < 0 {
				t.Fatalf("there is a wake %d", k.Seq)
			}
			if o := whole.Wakes[i]; o.Steps != k.Steps || o.State != k.State || o.Why.ID != k.Why.ID || o.Conversation != k.Conversation || o.Messages != k.Messages || !o.End.Equal(k.End) {
				t.Errorf("a wake is %+v and not %+v", k, o)
			}
			out = append(out, k.Seq)
		}
		return out
	}
	all := ids(whole)
	if len(all) != 4 || whole.Before != 0 || whole.After != 0 {
		t.Fatalf("there are %v, and more before %d and after %d", all, whole.Before, whole.After)
	}
	for most := 1; most <= len(all)+1; most++ {
		var down, up []int64
		for before := int64(0); ; {
			p := h.wakes(timeline.WakeQuery{Agent: ada, Most: most, Before: before})
			if down = append(down, ids(p)...); p.Before == 0 {
				break
			}
			before = p.Before
		}
		for after := int64(0); ; {
			p := h.wakes(timeline.WakeQuery{Agent: ada, Most: most, After: &after})
			if up = append(ids(p), up...); p.After == 0 {
				break
			}
			after = p.After
		}
		if !slices.Equal(down, all) || !slices.Equal(up, all) {
			t.Errorf("by %d they are %v and %v and not %v", most, down, up, all)
		}
	}
	// A page may be asked for that has the wake of an entry. It begins with that only when it
	// is not among the latest, and says that there are later ones then.
	for i, k := range all {
		_, entries, _ := h.entries(ada, k, 0, 1000)
		for _, one := range entries {
			p := h.wakes(timeline.WakeQuery{Agent: ada, Most: 1000, Entry: one.Seq})
			if !slices.Equal(ids(p), all) || p.After != 0 || p.Of != k {
				t.Errorf("with entry %d they are %v, and more after %d", one.Seq, ids(p), p.After)
			}
			p = h.wakes(timeline.WakeQuery{Agent: ada, Most: 1, Entry: one.Seq})
			if !slices.Equal(ids(p), all[i:i+1]) || (p.After != 0) != (i > 0) || p.Of != k {
				t.Errorf("from entry %d on they are %v, and more after %d", one.Seq, ids(p), p.After)
			}
		}
		// And so do the entries of a wake come in pages.
		var parts []int64
		for after := int64(0); ; {
			_, some, next := h.entries(ada, k, after, 2)
			for _, one := range some {
				parts = append(parts, one.Seq)
			}
			if after = next; next == 0 {
				break
			}
		}
		if !slices.EqualFunc(parts, entries, func(seq int64, one timeline.Trace) bool { return seq == one.Seq }) {
			t.Errorf("wake %d has %v", k, parts)
		}
	}
	// In two of the three something was said, and nowhere did anything go wrong.
	if p := h.wakes(timeline.WakeQuery{Agent: ada, Most: 1000, Only: timeline.WakesSaid}); !slices.Equal(ids(p), all[:2]) || p.Wakes[0].Said == nil {
		t.Errorf("she said something in %v", ids(p))
	}
	if p := h.wakes(timeline.WakeQuery{Agent: ada, Most: 1000, Only: timeline.WakesTroubled}); len(p.Wakes) != 0 {
		t.Errorf("something went wrong in %v", ids(p))
	}
}
