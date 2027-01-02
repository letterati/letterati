package wake_test

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/timeline"
)

// house has several agents, each with a mind of its own.
type house struct {
	*world
	rooms *rooms.Store
	ids   map[string]uuid.UUID

	mu sync.Mutex
	// minds are what each does about what it hears last, by a part of that
	// and, before it, where that is, at home, in a room or in a private chat:
	// "room: Which colour?".
	minds map[string]map[string][]llm.ToolCall
	// asked are the requests each made.
	requests map[string][]llm.Request
	// before is called with each request, before it is answered.
	before func(ctx context.Context, name string, req llm.Request) error
}

func newHouse(t *testing.T, names ...string) *house {
	t.Helper()
	return newWorld(t).house(names...)
}

func (w *world) house(names ...string) *house {
	w.t.Helper()
	h := &house{world: w, rooms: rooms.New(w.pool, w.clock, w.bell), ids: map[string]uuid.UUID{}, minds: map[string]map[string][]llm.ToolCall{}, requests: map[string][]llm.Request{}}
	others := map[string]reply{}
	for _, name := range names {
		h.minds[name] = map[string][]llm.ToolCall{}
		others[name] = func(ctx context.Context, req llm.Request) (llm.Result, error) { return h.think(ctx, name, req) }
	}
	w.mu.Lock()
	w.others = others
	w.mu.Unlock()
	for _, name := range names {
		f := letter(name, "Hello.")
		f.Agent, f.About = uuid.New(), "About "+name+"."
		h.ids[name] = f.Agent
		w.clock.Advance(time.Millisecond) // who is older comes first
		w.write(f)
		w.until(name+" is awake", func() bool { a, _ := w.find(f.Agent); return a.Awake })
		w.rested()
	}
	return h
}

// think answers what was heard last, once: it calls again only what did not
// run, and nothing it does not have, was told not to or wrote down wrongly. So it answers the same whenever it is asked.
func (h *house) think(ctx context.Context, name string, req llm.Request) (llm.Result, error) {
	h.mu.Lock()
	h.requests[name] = append(h.requests[name], req)
	before := h.before
	h.mu.Unlock()
	if before != nil {
		if err := before(ctx, name, req); err != nil {
			return llm.Result{}, err
		}
	}
	if req.NoTools {
		return llm.Result{Text: "We looked at things."}, nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	place := "home: "
	if inRoom(req) {
		place = "room: "
	} else if inPrivate(req) {
		place = "chat: "
	}
	var plan []llm.ToolCall
	done := map[string]bool{}
	for _, m := range req.Messages[:req.History] {
		if m.Result != nil && isDone(req, *m.Result) {
			done[m.Result.Name] = true
		}
		if m.Role != llm.RoleUser {
			continue
		}
		latest := -1 // what a message quotes comes before what it says
		for heard, calls := range h.minds[name] {
			about, ok := strings.CutPrefix(heard, place)
			if at := strings.LastIndex(m.Text, about); ok && at > latest {
				plan, done, latest = calls, map[string]bool{}, at
			}
		}
	}
	plan = slices.DeleteFunc(slices.Clone(plan), func(c llm.ToolCall) bool { return done[c.Name] })
	return llm.Result{ToolCalls: plan}, nil
}

// isDone says whether a call is not made once more after this answer: it worked, or there is
// no use in it.
func isDone(req llm.Request, r llm.ToolResult) bool {
	says := func(parts ...string) bool {
		return slices.ContainsFunc(parts, func(part string) bool { return strings.Contains(r.Text, part) })
	}
	if !r.IsError || says(`"error":"unknown_tool"`, `"error":"invalid_arguments"`, `"process":"process_`) {
		return true
	}
	if says(`"ran":false`, `"error":"said_meanwhile"`) {
		return false
	}
	return inPrivate(req) || slices.Contains([]string{"open_room", "pass_on", "invite", "room_history", "read_attachment", "view_picture", "change_self", "edit_memory", "run_js", "draw_picture", "ask_for_secret_file"}, r.Name) ||
		r.Name == "say" && !says(`"error":"answer_expected"`, `"error":"already_said"`)
}

func inRoom(req llm.Request) bool { return strings.Contains(req.System, "# This room") }

func inPrivate(req llm.Request) bool {
	return strings.Contains(req.System, "# Here\n") || strings.Contains(req.System, "# 这里\n")
}

func (h *house) mind(name, heard string, calls ...llm.ToolCall) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.minds[name][heard] = calls
}

func (h *house) asked(name string) []llm.Request {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.requests[name])
}

func (h *house) open(text string, with ...string) uuid.UUID {
	h.t.Helper()
	o := rooms.Opening{ID: uuid.New(), Text: text, TZ: "Asia/Shanghai"}
	for _, n := range with {
		o.With = append(o.With, h.ids[n])
	}
	if err := h.rooms.Open(h.t.Context(), o); err != nil {
		h.t.Fatal(err)
	}
	return o.ID
}

func (h *house) tells(room uuid.UUID, text string, to ...string) {
	h.t.Helper()
	m := agents.Said{Conversation: room, ID: uuid.New(), Text: text, TZ: "Asia/Shanghai"}
	for _, n := range to {
		m.To = append(m.To, h.ids[n])
	}
	if err := h.agents.Say(h.t.Context(), m); err != nil {
		h.t.Fatal(err)
	}
}

// asks is what the user says to everybody in a room.
func (h *house) asks(room uuid.UUID, text string) {
	h.t.Helper()
	if err := h.agents.Say(h.t.Context(), agents.Said{Conversation: room, ID: uuid.New(), Text: text, TZ: "Asia/Shanghai", All: true}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *house) nudges(room uuid.UUID, name string) {
	h.t.Helper()
	if err := h.rooms.Nudge(h.t.Context(), room, uuid.New(), h.ids[name], "Asia/Shanghai"); err != nil {
		h.t.Fatal(err)
	}
}

func (h *house) home(name string) agents.Agent {
	h.t.Helper()
	a, ok := h.find(h.ids[name])
	if !ok {
		h.t.Fatalf("no %s", name)
	}
	return a
}

// passed lets time go by until nobody has to wake.
func (h *house) passed() {
	h.t.Helper()
	h.until("rest", func() bool {
		h.clock.Advance(100 * time.Millisecond)
		rows, err := dbq.New(h.pool).ListWakes(context.Background())
		return err == nil && len(rows) == 0
	})
}

// talk is what happened in a conversation.
func (h *house) talk(room uuid.UUID) string {
	h.t.Helper()
	list, _, err := events.Before(h.t.Context(), h.pool, room, 0, 100)
	if err != nil {
		h.t.Fatal(err)
	}
	var out []string
	for _, e := range list {
		who := "Kim"
		for name, id := range h.ids {
			if id == e.Author {
				who = name
			}
		}
		switch e.Kind {
		case events.KindMessage:
			var m events.Message
			if err := e.Decode(&m); err != nil {
				h.t.Fatal(err)
			}
			out = append(out, who+": "+m.Text)
		case events.KindLetter, events.KindDaily:
		default:
			out = append(out, who+" "+e.Kind)
		}
	}
	return strings.Join(out, "|")
}

func sayTo(text string, to ...string) llm.ToolCall {
	args, _ := json.Marshal(map[string]any{"text": text, "to": to})
	return llm.ToolCall{ID: "say-" + text, Name: "say", Args: args}
}

func TestARoundInARoom(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	h.mind("Ada", "room: Which colour?", sayTo("Blue.", "Bea"))
	h.mind("Bea", "room: Blue.", sayTo("Why blue?", "Ada"))
	h.mind("Ada", "room: Why blue?", sayTo("It is calm.", "Kim"))
	room := h.open("Which colour?", "Ada", "Bea")
	h.passed()
	if got := h.talk(room); got != "Kim: Which colour?|Ada: Blue.|Bea: Why blue?|Ada: It is calm." {
		t.Errorf("they said %s", got)
	}
	bea := h.asked("Bea")[1] // after the letter
	if !inRoom(bea) || !strings.Contains(bea.System, "You are Bea.") || !strings.Contains(bea.System, "What it is about: Which colour?") ||
		!strings.Contains(bea.System, "- Kim: the user\n- Ada: About Ada.") || strings.Contains(bea.System, "- Bea") {
		t.Errorf("Bea is told %s", bea.System)
	}
	if got := last(bea); got != "<message time=\"2026-12-23 Wed 17:00\" from=\"Ada\" to=\"you\">\nBlue.\n</message>" {
		t.Errorf("Bea hears last %q", got)
	}
	ada := h.asked("Ada")
	if got := last(ada[len(ada)-2]); got != "<message time=\"2026-12-23 Wed 17:00\" from=\"Bea\" to=\"you\">\nWhy blue?\n</message>" {
		t.Errorf("Ada hears last %q", got)
	}

	// All wake for what is for everybody, and one that is not meant sleeps.
	n := len(h.asked("Bea"))
	h.mind("Bea", "room: Anything else?", sayTo("No."))
	h.asks(room, "Anything else?")
	h.passed()
	h.tells(room, "Sure?")
	h.passed()
	if got := h.talk(room); !strings.HasSuffix(got, "|Kim: Anything else?|Bea: No.|Kim: Sure?") {
		t.Errorf("then %s", got)
	}
	if got := len(h.asked("Bea")); got != n+2 {
		t.Errorf("Bea was asked %d times more", got-n)
	}
	if tools := toolNames(bea); tools != "say react read_memory search_past read_attachment view_picture find_stickers collect_sticker set_reminder list_wakes cancel_wake set_wake_rule add_event_listener open_room list_rooms room_history pass_on archive_room run_js describe_function" {
		t.Errorf("the tools of a room: %s", tools)
	}
	h.tells(h.home("Ada").Conversation, "Hello at home.")
	h.passed()
	home := h.asked("Ada")
	if tools := toolNames(home[len(home)-1]); tools != "say react change_self edit_memory read_memory search_past read_attachment view_picture find_stickers collect_sticker set_reminder list_wakes cancel_wake set_wake_rule add_event_listener open_room list_rooms room_history pass_on archive_room run_js describe_function" {
		t.Errorf("the tools at home: %s", tools)
	}

	// Of the rooms without an agent it hears only while the user lets it see them.
	for _, sees := range []bool{false, true, false} {
		if err := h.agents.SetSeesAgentless(t.Context(), h.ids["Ada"], sees); err != nil {
			t.Fatal(err)
		}
		h.tells(h.home("Ada").Conversation, "Hello again.")
		h.passed()
		home = h.asked("Ada")
		if req := home[len(home)-1]; strings.Contains(fmt.Sprint(req.Tools), "without an agent") != sees {
			t.Errorf("let %v: %s %v", sees, req.System, req.Tools)
		}
	}
}

func toolNames(req llm.Request) string {
	var out []string
	for _, t := range req.Tools {
		out = append(out, t.Name)
	}
	return strings.Join(out, " ")
}

// Nobody waits for another who thinks, and that one sees what they said before its next
// step.
func TestEverybodyWakesAtOnce(t *testing.T) {
	h := newHouse(t, "Ada", "Bea", "Cy")
	thinks, thought := make(chan struct{}), make(chan struct{})
	begins := sync.OnceFunc(func() { close(thinks) })
	h.before = func(_ context.Context, name string, req llm.Request) error {
		if name == "Bea" && inRoom(req) && strings.Contains(all(req), "Which colour?") {
			begins()
			<-thought
		}
		return nil
	}
	h.mind("Ada", "room: Which colour?", sayTo("Blue."))
	h.mind("Cy", "room: Which colour?", sayTo("Red.", "Ada"))
	h.mind("Ada", "room: Red.", sayTo("Not red.", "Cy"))
	h.mind("Bea", "room: Which colour?", call("list_wakes", map[string]any{}))
	h.mind("Bea", "room: Not red.", sayTo("White, then."))
	room := h.open("Hello.", "Ada", "Bea", "Cy")
	h.passed()
	h.asks(room, "Which colour?")
	h.until("the others have talked while Bea thinks", func() bool {
		h.clock.Advance(100 * time.Millisecond)
		select {
		case <-thinks:
			return strings.HasSuffix(h.talk(room), "|Ada: Not red.")
		default:
			return false
		}
	})
	close(thought)
	h.passed()
	if got := h.talk(room); !strings.HasSuffix(got, "|Ada: Not red.|Bea: White, then.") {
		t.Errorf("they said %s", got)
	}
}

// What somebody says while an agent thinks of its words is before it when it speaks: they are
// kept back once, whoever spoke, and then go out though somebody has spoken again.
func TestAnAgentLooksBeforeItSpeaks(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	room := h.open("Hello.", "Ada", "Bea")
	h.passed()
	h.mind("Ada", "room: Which colour?", sayTo("Blue."))
	h.mind("Ada", "room: Bea likes blue.", sayTo("Then I take red."), sayTo("Or pink."))
	h.mind("Bea", "room: Which colour?", sayTo("Green."))
	meanwhile := []string{"Bea likes blue.", "Go on, both."}
	h.mu.Lock()
	h.before = func(_ context.Context, name string, req llm.Request) error {
		if name == "Ada" && len(meanwhile) > 0 && strings.Contains(all(req), "Which colour?") {
			h.tells(room, meanwhile[0], "Bea")
			meanwhile = meanwhile[1:]
		}
		return nil
	}
	h.mu.Unlock()
	h.tells(room, "Which colour?", "Ada")
	h.passed()
	if got := h.talk(room); !strings.HasSuffix(got, "Kim: Which colour?|Kim: Bea likes blue.|Kim: Go on, both.|Ada: Then I take red.|Ada: Or pink.|Bea: Green.") {
		t.Errorf("they said %s", got)
	}
	troubled, err := timeline.Wakes(t.Context(), h.pool, timeline.WakeQuery{Agent: h.ids["Ada"], Only: timeline.WakesTroubled, Most: 10, Now: h.clock.Now()})
	if err != nil || len(troubled.Wakes) > 0 {
		t.Errorf("that counts as trouble: %+v, %v", troubled.Wakes, err)
	}
}

// Agents that are awake at the same time answer each other no faster than their rules say:
// what one is to wake for later does not keep it awake once it has spoken.
func TestIntervalsHoldForWhoeverIsAwake(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	h.mind("Ada", "room: Slowly.", call("set_wake_rule", map[string]any{"event": nil, "speaker": "agent", "place": "here", "wake": "slow", "quiet": nil, "gap": "10m", "max_gap": nil}))
	h.mind("Bea", "room: Slowly.", sayTo("Yes.", "Ada"))
	room := h.open("Hello.", "Ada", "Bea")
	h.passed()
	h.asks(room, "Slowly.")
	h.passed()

	answered := make(chan struct{})
	h.mu.Lock()
	h.before = func(_ context.Context, name string, req llm.Request) error {
		r := req.Messages[len(req.Messages)-1].Result
		switch spoke := r != nil && r.Name == "say"; {
		case spoke && name == "Bea" && strings.Contains(all(req), "Blue."):
			close(answered)
		case spoke && name == "Ada" && strings.Contains(all(req), "Which colour?") && !strings.Contains(all(req), "Why blue?"):
			<-answered // so she is still awake when it comes
		}
		return nil
	}
	h.mu.Unlock()
	h.mind("Ada", "room: Which colour?", sayTo("Blue.", "Bea"))
	h.mind("Bea", "room: Blue.", sayTo("Why blue?", "Ada"))
	h.mind("Ada", "room: Why blue?", sayTo("It is calm."))
	h.tells(room, "Which colour?", "Ada")
	h.until("nobody is awake any more", func() bool {
		h.clock.Advance(100 * time.Millisecond)
		rows, err := dbq.New(h.pool).ListWakes(context.Background())
		return err == nil && strings.Contains(h.talk(room), "Why blue?") && !slices.ContainsFunc(rows, func(r dbq.PendingWake) bool { return r.DueAt.Before(h.clock.Now().Add(time.Minute)) })
	})
	if got := h.talk(room); !strings.HasSuffix(got, "|Ada: Blue.|Bea: Why blue?") {
		t.Errorf("they said %s", got)
	}
	h.passes(10 * time.Minute)
	h.until("she answers", func() bool { return strings.HasSuffix(h.talk(room), "|Bea: Why blue?|Ada: It is calm.") })
}

func TestStoppingWhileOneThinks(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	thinks := make(chan struct{})
	var once sync.Once
	h.before = func(ctx context.Context, name string, req llm.Request) error {
		if name == "Ada" && inRoom(req) && strings.Contains(all(req), "Which colour?") && !strings.Contains(all(req), "Go on.") {
			once.Do(func() { close(thinks) })
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	h.mind("Ada", "room: Go on.", sayTo("Gladly."))
	h.mind("Bea", "room: The light one.", sayTo("Sky, then."))
	room := h.open("Hello.", "Ada", "Bea")
	h.passed()
	h.asks(room, "Which colour?")
	h.until("Ada thinks", func() bool {
		h.clock.Advance(100 * time.Millisecond)
		select {
		case <-thinks:
			return true
		default:
			return false
		}
	})
	if err := h.rooms.Stop(t.Context(), room); err != nil {
		t.Fatal(err)
	}
	h.passed()
	before := len(h.asked("Ada"))
	h.passes(time.Hour)
	if got := len(h.asked("Ada")); got != before {
		t.Errorf("Ada was asked %d times more", got-before)
	}
	if list, err := h.rooms.List(t.Context(), false); err != nil || list[0].Agents[0].Problem != nil {
		t.Errorf("being stopped is no problem: %+v %v", list, err)
	}
	h.tells(room, "Go on.", "Ada")
	h.passed()
	// What is said just before a stop is not taken back by it.
	h.tells(room, "The light one.", "Bea")
	if err := h.rooms.Stop(t.Context(), room); err != nil {
		t.Fatal(err)
	}
	h.passed()
	if got := h.talk(room); got != "Kim: Hello.|Kim: Which colour?|Kim stopped|Kim: Go on.|Ada: Gladly.|Kim: The light one.|Bea: Sky, then." {
		t.Errorf("they said %s", got)
	}
	if asked := h.asked("Ada"); !strings.Contains(all(asked[len(asked)-1]), `{"stopped":["everyone in this room"]}`) {
		t.Errorf("Ada sees %s", all(asked[len(asked)-1]))
	}
}

// What a model wrote before the room was stopped has no effect after it, even
// when the user has gone on already.
func TestNoCallRunsAfterAStop(t *testing.T) {
	h := newHouse(t, "Ada")
	var room uuid.UUID
	stopped := make(chan struct{})
	h.before = func(_ context.Context, _ string, req llm.Request) error {
		if inRoom(req) && strings.Contains(last(req), "Which colour?") {
			if err := h.rooms.Stop(t.Context(), room); err != nil {
				t.Error(err)
			}
			h.tells(room, "Never mind.")
			close(stopped)
		}
		return nil
	}
	h.mind("Ada", "room: Which colour?", sayTo("Blue."), call("pass_on", map[string]any{"room": "main", "text": "Blue."}))
	h.mind("Ada", "room: Never mind.")
	room = uuid.New()
	if err := h.rooms.Open(t.Context(), rooms.Opening{ID: room, With: []uuid.UUID{h.ids["Ada"]}, Text: "Which colour?"}); err != nil {
		t.Fatal(err)
	}
	h.until("it is stopped", func() bool {
		h.clock.Advance(100 * time.Millisecond)
		select {
		case <-stopped:
			return true
		default:
			return false
		}
	})
	h.passed()
	if got := h.talk(room); got != "Kim: Which colour?|Kim stopped|Kim: Never mind." {
		t.Errorf("they said %s", got)
	}
}

// In its main conversation an agent is stopped alone, and goes on in its rooms. What
// the user said that it had not seen yet wakes it right after, and then it knows of
// the stop.
func TestStoppingAtHome(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	home := h.home("Ada").Conversation
	thinks := make(chan struct{})
	h.before = func(ctx context.Context, name string, req llm.Request) error {
		if name == "Ada" && !inRoom(req) && strings.Contains(last(req), "\nWhich colour?\n") {
			close(thinks)
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	h.mind("Ada", "home: Which colour?", say("Blue."))
	h.mind("Ada", "home: Quickly.", say("At once."))
	h.mind("Ada", "room: Which tree?", sayTo("An oak."))
	h.tells(home, "Which colour?")
	h.until("Ada thinks", func() bool {
		h.clock.Advance(100 * time.Millisecond)
		select {
		case <-thinks:
			return true
		default:
			return false
		}
	})
	h.tells(home, "Quickly.")
	room := h.open("Which tree?", "Ada", "Bea")
	if err := h.rooms.Stop(t.Context(), home); err != nil {
		t.Fatal(err)
	}
	h.passed()
	h.passes(time.Hour)
	if got := h.talk(room); got != "Kim: Which tree?|Ada: An oak." {
		t.Errorf("in the room %s", got)
	}
	if got := h.talk(home); !strings.HasSuffix(got, "Kim: Which colour?|Kim: Quickly.|Kim stopped|Ada: At once.") {
		t.Errorf("at home %s", got)
	}
	if got := all(latest(slices.DeleteFunc(h.asked("Ada"), inRoom))); !strings.Contains(got, `from="Letterati" by="Kim">`) || !strings.Contains(got, `"still_holds":"what Kim said before that and you see only now"`) {
		t.Errorf("Ada sees %s", tail(got))
	}
}

func TestAnAgentIsAwakeInTwoPlaces(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	home := h.home("Ada").Conversation
	both := make(chan struct{})
	var there atomic.Int32
	h.before = func(ctx context.Context, name string, req llm.Request) error {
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
	h.mind("Ada", "room: Say it.", sayTo("The same."))
	h.mind("Ada", "home: Say it.", say("The same."))
	room := h.open("Say it.", "Ada", "Bea")
	h.tells(home, "Say it.")
	h.passed()
	if got := h.talk(room); got != "Kim: Say it.|Ada: The same." {
		t.Errorf("in the room %s", got)
	}
	if got := h.talk(home); got != "Kim: Say it.|Ada: The same." {
		t.Errorf("at home %s", got)
	}
	if a := h.home("Ada"); a.Unread != 1 {
		t.Errorf("unread at home: %d", a.Unread)
	}

	// From home she finds what was said in the room, by whom, with what was
	// around it there and nothing from elsewhere.
	h.mind("Bea", "room: Bea?", sayTo("Emerald, I say."))
	h.tells(room, "Bea?", "Bea")
	h.passed()
	h.mind("Ada", "home: Look.", call("search_past", map[string]any{"words": "emerald", "from": nil, "to": nil}))
	h.tells(home, "Look.")
	h.passed()
	asked := h.asked("Ada")
	found := last(asked[len(asked)-1])
	_, lines, _ := strings.Cut(found, "\n")
	if want := "2026-12-23 Wed 17:00, “Say it.” you: The same.\n2026-12-23 Wed 17:00, “Say it.” Kim: Bea?\n» 2026-12-23 Wed 17:00, “Say it.” Bea: Emerald, I say."; lines != want {
		t.Errorf("found %s", found)
	}
}

func TestOneThatFailsHoldsUpNobody(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	var down atomic.Bool
	h.before = func(_ context.Context, name string, req llm.Request) error {
		if name == "Ada" && inRoom(req) && down.Load() {
			return &llm.Error{Kind: llm.KindLimit, Provider: "openai"}
		}
		return nil
	}
	h.mind("Ada", "room: Which colour?", sayTo("Blue."))
	h.mind("Bea", "room: Which colour?", sayTo("Red."))
	room := h.open("Hello.", "Ada", "Bea")
	h.passed()
	down.Store(true)
	h.asks(room, "Which colour?")
	var list []rooms.Room
	h.until("Bea has spoken, and Ada failed", func() bool {
		h.clock.Advance(100 * time.Millisecond)
		var err error
		if list, err = h.rooms.List(t.Context(), false); err != nil || len(list) != 1 {
			t.Fatalf("the room %+v %v", list, err)
		}
		return h.talk(room) == "Kim: Hello.|Kim: Which colour?|Bea: Red." && list[0].Agents[0].Problem != nil
	})
	if list[0].Agents[1].Problem != nil {
		t.Errorf("the room %+v", list)
	}
	if a := h.home("Ada"); a.Problem != nil {
		t.Errorf("at home nothing is in her way: %+v", a.Problem)
	}
	down.Store(false)
	if err := h.agents.TryAgain(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.until("Ada has spoken", func() bool { return h.talk(room) == "Kim: Hello.|Kim: Which colour?|Bea: Red.|Ada: Blue." })
	h.passed()
	if list, err := h.rooms.List(t.Context(), false); err != nil || list[0].Agents[0].Problem != nil {
		t.Errorf("then %+v %v", list, err)
	}
}

// One that forgets to name whoever asked it is told so once: the other would
// otherwise never hear the answer.
func TestAnAnswerNamesWhoeverAsked(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	h.mind("Ada", "home: Ask Bea.", call("open_room", map[string]any{"topic": "Colours", "with": []string{"Bea"}, "text": "Bea, which colour?"}))
	h.mind("Bea", "room: Bea, which colour?", sayTo("Blue."))
	h.tells(h.home("Ada").Conversation, "Ask Bea.")
	h.passed()
	bea := h.asked("Bea")
	req := bea[len(bea)-2]
	if got := req.Messages[len(req.Messages)-1].Result; got == nil || !got.IsError || !strings.Contains(all(req), `{"error":"answer_expected","by":["Ada"]`) {
		t.Errorf("Bea is told %s", all(req))
	}
	list, err := h.rooms.List(t.Context(), false)
	if err != nil || len(list) != 1 {
		t.Fatalf("%d rooms, %v", len(list), err)
	}
	// It holds to it, and nobody waits any more.
	if got := h.talk(list[0].ID); got != "Ada: Bea, which colour?|Bea: Blue." {
		t.Errorf("they said %s", got)
	}
}

func TestWhoComesInCatchesUpAndWhoIsRemovedIsDone(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	h.mind("Ada", "room: Hello, Ada.", sayTo("Hello."), call("invite", map[string]any{"name": "Bea"}))
	h.mind("Bea", "room: by=\"Ada\">\n{\"who\":\"you\"}", sayTo("Hello, all."))
	room := h.open("Hello, Ada.", "Ada")
	h.passed()
	if got := h.talk(room); got != "Kim: Hello, Ada.|Ada: Hello.|Ada joined|Bea: Hello, all." {
		t.Errorf("they said %s", got)
	}
	bea := h.asked("Bea")
	if got := regexp.MustCompile(`message_\d+, `).ReplaceAllString(all(bea[1]), ""); len(bea) != 3 || !strings.Contains(got, "sent in the room while you were away") || !strings.Contains(got, "17:00, Kim: Hello, Ada.\n") || !strings.Contains(got, "17:00, Ada: Hello.") {
		t.Errorf("Bea, asked %d times, sees %s", len(bea), got)
	}
	ada := h.asked("Ada")
	if got := toolNames(ada[1]); got != "say react read_memory search_past read_attachment view_picture find_stickers collect_sticker set_reminder list_wakes cancel_wake set_wake_rule add_event_listener open_room list_rooms room_history pass_on archive_room invite run_js describe_function" {
		t.Errorf("Ada can %s", got)
	}
	if got := all(ada[len(ada)-1]); !strings.Contains(got, `{"ok":true,"joined":"Bea"}`) {
		t.Errorf("Ada, who brought Bea, sees %s", got)
	}
	// Ada hears that Bea is gone when she wakes, and Bea does not.
	if err := h.rooms.Remove(t.Context(), room, h.ids["Bea"]); err != nil {
		t.Fatal(err)
	}
	h.tells(room, "Alone again.")
	h.passed()
	ada = h.asked("Ada")
	if got := all(ada[len(ada)-1]); !strings.Contains(got, "by=\"Kim\">\n{\"who\":\"Bea\"}") || strings.Contains(got, `type="joined"`) {
		t.Errorf("Ada sees %s", got)
	}
	if got := len(h.asked("Bea")); got != 3 {
		t.Errorf("Bea was asked %d times", got)
	}
}

func TestMemoryIsReadOnlyInARoom(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	edit := call("edit_memory", map[string]any{"memory": "private", "old_text": "", "new_text": "- Kim likes blue"})
	h.mind("Ada", "home: Remember blue.", edit)
	h.tells(h.home("Ada").Conversation, "Remember blue.")
	h.passed()
	h.mind("Ada", "room: Which colour?", edit, call("change_self", map[string]any{"hue": 200}), sayTo("Blue.", "Bea"))
	room := h.open("Which colour?", "Ada", "Bea")
	h.passed()
	ada := h.asked("Ada")
	end := ada[len(ada)-1]
	if !strings.Contains(end.System, "You can change it only in your main conversation") || !strings.HasSuffix(end.System, "\n\n- Kim likes blue") {
		t.Errorf("Ada is told %s", end.System)
	}
	if n := strings.Count(all(end), "unknown_tool"); n < 2 {
		t.Errorf("%d calls were refused: %s", n, all(end))
	}
	if got := h.count("SELECT count(*) FROM memories"); got != 1 {
		t.Errorf("%d versions", got)
	}
	if bea := h.asked("Bea"); strings.Contains(all(bea[len(bea)-1]), "likes blue") {
		t.Error("Bea sees Ada's list")
	}
	if got := h.talk(room); got != "Kim: Which colour?|Ada: Blue." {
		t.Errorf("they said %s", got)
	}
}

func TestALongRoomIsSummedUp(t *testing.T) {
	h := newHouse(t, "Ada")
	h.stop()
	h.long, h.keep = 1500, 100
	h.run()
	h.world.mu.Lock()
	think := h.others["Ada"]
	h.others["Ada"] = func(ctx context.Context, req llm.Request) (llm.Result, error) {
		if req.NoTools {
			if !strings.Contains(last(req), "who said what") {
				t.Errorf("asked with %q", last(req))
			}
			return llm.Result{Text: "They like rain."}, nil
		}
		return think(ctx, req)
	}
	h.world.mu.Unlock()
	room := h.open("Hello.", "Ada")
	h.passed()
	if err := h.rooms.Rename(t.Context(), room, "Rain"); err != nil {
		t.Fatal(err)
	}
	h.tells(room, strings.Repeat("and so on ", 800))
	h.passed()
	asked := h.asked("Ada")
	end := all(asked[len(asked)-1])
	if !strings.Contains(end, "They like rain.") || !strings.Contains(end, "What it is about: Rain") || !strings.Contains(end, "The summary is written") {
		t.Errorf("then she sees %.6000s", end)
	}
}

// killer ends a core right after some transaction of its own.
type killer struct {
	left atomic.Int32
	kill context.CancelFunc
}

type tracedKey struct{}

func (k *killer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, tracedKey{}, d.SQL)
}

func (k *killer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	sql, _ := ctx.Value(tracedKey{}).(string)
	// The two steps of taking a file are statements by themselves.
	written := strings.EqualFold(sql, "commit") || strings.Contains(sql, "name: InsertFile") || strings.Contains(sql, "name: FinishFile")
	if written && k.left.Add(-1) == 0 {
		k.kill()
	}
}

// A core may be killed after any of its transactions. The next one goes on,
// and in the end everything has happened once.
func TestACoreIsKilledAtAnyMoment(t *testing.T) {
	t.Parallel()
	const want = "Kim: Which colour?|Ada: Blue.|Bea: Why blue?|Ada pass|Ada: Kim likes it.|Bea: Fine."
	const kills = 45
	var survived atomic.Int32
	for n := range int32(kills) {
		t.Run(fmt.Sprint(n+1), func(t *testing.T) {
			h := newHouse(t, "Ada", "Bea")
			h.stop()
			h.mind("Ada", "room: Which colour?", sayTo("Blue.", "Bea"))
			h.mind("Bea", "room: Blue.", sayTo("Why blue?", "Ada"))
			h.mind("Ada", "room: Why blue?", call("pass_on", map[string]any{"room": "main", "text": "Kim likes blue."}), sayTo("Kim likes it.", "Bea"))
			h.mind("Bea", "room: Kim likes it.", sayTo("Fine."))
			h.mind("Ada", "home: Kim likes blue.", call("edit_memory", map[string]any{"memory": "private", "old_text": "", "new_text": "- likes blue"}), say("You like blue."))
			room := h.open("Which colour?", "Ada", "Bea")

			k := &killer{}
			k.left.Store(n + 1)
			cfg := h.pool.Config()
			cfg.ConnConfig.Tracer = k
			core, err := pgxpool.NewWithConfig(context.Background(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			h.core = core
			killed := make(chan struct{})
			k.kill = sync.OnceFunc(func() { close(killed) })
			h.run()
			stop := h.stop
			h.until("the end, or a kill", func() bool {
				h.clock.Advance(100 * time.Millisecond)
				select {
				case <-killed:
					return true
				default:
				}
				rows, err := dbq.New(h.pool).ListWakes(context.Background())
				return err == nil && len(rows) == 0
			})
			stop()
			core.Close()
			select {
			case <-killed:
			default:
				survived.Add(1)
			}
			h.core = nil
			h.run()
			h.passed()
			h.stop()
			if got := h.talk(room); got != want {
				t.Errorf("they said %s", got)
			}
			if got := h.talk(h.home("Ada").Conversation); got != "Ada: You like blue." {
				t.Errorf("at home %s", got)
			}
			if got := h.count("SELECT count(*) FROM memories"); got != 1 {
				t.Errorf("%d versions of her list", got)
			}
			if got := h.count(unhandled); got > 1 { // Bea's last word wakes nobody, and Ada may still be awake
				t.Errorf("%d deliveries left", got)
			}
		})
	}
	t.Cleanup(func() {
		if survived.Load() == 0 {
			t.Errorf("there are more than %d transactions", kills)
		}
	})
}

func TestARoomAnAgentOpens(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	h.mind("Ada", "home: Ask Bea.", call("open_room", map[string]any{"topic": "Paint", "with": "Bea", "text": "Which colour, Bea?"}), say("I asked."))
	h.mind("Bea", "room: Which colour, Bea?", sayTo("Green.", "Ada"))
	h.tells(h.home("Ada").Conversation, "Ask Bea.")
	h.passed()
	list, err := h.rooms.List(t.Context(), false)
	if err != nil || len(list) != 1 || list[0].Topic != "Paint" || list[0].Unread != 2 {
		t.Fatalf("rooms %+v %v", list, err)
	}
	if got := h.talk(list[0].ID); got != "Ada: Which colour, Bea?|Bea: Green." {
		t.Errorf("they said %s", got)
	}
	ada := h.asked("Ada")
	i := slices.IndexFunc(ada, inRoom)
	if i < 0 || unnumbered(ada[i].Messages[0].Text) != "<message time=\"2026-12-23 Wed 17:00\" from=\"you\" to=\"Bea\">\nWhich colour, Bea?\n</message>" || last(ada[i]) != "<message time=\"2026-12-23 Wed 17:00\" from=\"Bea\" to=\"you\">\nGreen.\n</message>" {
		t.Errorf("Ada wakes in the room with %+v", ada[i].Messages)
	}
}

// What an agent tells itself is no word of the user's: it neither puts a nap
// off nor brings another, and a room has none.
func TestAPassBringsNoNap(t *testing.T) {
	h := newHouse(t, "Ada")
	h.tells(h.home("Ada").Conversation, "Hello.")
	h.passed()
	h.mind("Ada", "room: Note this.", call("pass_on", map[string]any{"room": "main", "text": "Kim likes blue."}))
	room := h.open("Note this.", "Ada")
	h.passed()
	h.until("a nap", func() bool { h.clock.Advance(time.Minute); return h.count(naps) == 1 })
	h.passed()
	asked := h.asked("Ada")
	if got := last(asked[len(asked)-1]); !strings.Contains(got, "you can rest now") {
		t.Errorf("last heard %q", got)
	}
	h.mind("Ada", "room: And this.", call("pass_on", map[string]any{"room": "main", "text": "Kim likes green."}))
	h.tells(room, "And this.")
	h.passed()
	asked = h.asked("Ada")
	if got := last(asked[len(asked)-1]); got != fmt.Sprintf("<event type=\"passed_on\" time=\"%s\" from=\"you\">\n{\"in\":{\"kind\":\"room\",\"room\":\"room_%s\",\"topic\":\"Note this.\",\"link\":\"/rooms/%s\"},\"note\":\"not something Kim said\"}\nKim likes green.\n</event>", got[len(`<event type="passed_on" time="`):len(`<event type="passed_on" time="2026-12-23 Wed 17:00`)], room.String()[:8], room) {
		t.Errorf("last heard %q", got)
	}
	h.passes(5 * time.Hour)
	h.passed()
	if got := h.count(naps); got != 1 {
		t.Errorf("%d naps", got)
	}
}

// A nudge has one that rests look at once at what was said to others, and one that
// is awake before it rests. The others are not told, and find nothing of it.
func TestANudge(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	thinks, thought := make(chan struct{}), make(chan struct{})
	h.before = func(_ context.Context, name string, req llm.Request) error {
		if name == "Bea" && inRoom(req) && strings.Contains(last(req), "Which shape?") {
			close(thinks)
			<-thought
		}
		return nil
	}
	h.mind("Ada", "room: Which colour?", sayTo("Blue."))
	room := h.open("Which colour?", "Ada", "Bea")
	h.passed()
	n := len(h.asked("Bea"))
	h.mind("Bea", "room: Blue.", sayTo("Not blue."))
	h.nudges(room, "Bea")
	h.until("Bea has spoken", func() bool { return h.talk(room) == "Kim: Which colour?|Ada: Blue.|Kim nudge|Bea: Not blue." }) // no time goes by
	h.passed()
	first := h.asked("Bea")[n]
	if got := all(first); !strings.Contains(got, "from=\"Kim\" to=\"Ada\">\nWhich colour?") || !strings.Contains(got, "from=\"Ada\">\nBlue.") {
		t.Errorf("Bea sees %s", got)
	}
	if got := last(first); !strings.HasPrefix(got, `<event type="nudge" time="2026-12-23 Wed 17:00" from="Letterati" by="Kim">`) {
		t.Errorf("last she sees %q", got)
	}

	h.tells(room, "Which shape?", "Bea")
	h.until("Bea thinks", func() bool {
		h.clock.Advance(100 * time.Millisecond)
		select {
		case <-thinks:
			return true
		default:
			return false
		}
	})
	h.mind("Ada", "room: Meanwhile.")
	h.tells(room, "Meanwhile.", "Ada")
	h.nudges(room, "Bea")
	h.nudges(room, "Bea")
	h.mind("Bea", `room: type="nudge"`, sayTo("Round."))
	close(thought)
	h.passed()
	if got := h.talk(room); !strings.HasSuffix(got, "|Kim: Which shape?|Kim: Meanwhile.|Kim nudge|Bea: Round.") {
		t.Errorf("they said %s", got)
	}
	h.mind("Ada", "room: What was said?", history(map[string]any{"room": "here", "before": nil, "turn": nil}))
	h.tells(room, "What was said?", "Ada")
	h.passed()
	for _, req := range h.asked("Ada") {
		if strings.Contains(all(req), "Kim nudged") {
			t.Errorf("Ada reads of it: %s", all(req))
		}
	}
	if got := all(latest(h.asked("Ada"))); !strings.Contains(got, "Bea: Round.") {
		t.Errorf("she has read %s", got)
	}
}

// Of much that others have said to each other, whoever wakes is shown the latest
// and told how many came before, which it can read. What was for it is always
// there, even when the room was stopped before it saw that.
func TestMuchHasPiledUp(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		said, shown int
		text        string
	}{
		"many": {said: 60, shown: 50},
		"long": {said: 4, shown: 2, text: strings.Repeat("x", 12_000)},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHouse(t, "Ada", "Bea")
			room := h.open("Which colour?", "Ada", "Bea")
			h.passed()
			n := len(h.asked("Bea"))
			h.tells(room, "For Bea.", "Bea")
			for _, sql := range []string{"UPDATE deliveries SET wakes = false", "DELETE FROM pending_wakes"} { // as a stop does
				if _, err := h.pool.Exec(t.Context(), sql); err != nil {
					t.Fatal(err)
				}
			}
			h.passed()
			for i := range c.said {
				h.tells(room, fmt.Sprintf("Note %d.%s", i+1, c.text), "Ada")
			}
			h.passed()
			if got := h.asked("Bea")[n:]; len(got) > 0 {
				t.Fatalf("Bea woke %d times", len(got))
			}
			left := c.said - c.shown
			before := h.count(fmt.Sprintf("SELECT id FROM events WHERE payload->>'text' LIKE 'Note %d.%%'", left+1))
			h.mind("Bea", `room: type="nudge"`, history(map[string]any{"room": "here", "before": before, "turn": nil}))
			h.nudges(room, "Bea")
			h.passed()
			asked := h.asked("Bea")[n:]
			if len(asked) != 2 {
				t.Fatalf("Bea was asked %d times", len(asked))
			}
			got := all(asked[0])
			if strings.Contains(got, ">\nWhich colour?") || strings.Contains(got, fmt.Sprintf("Note %d.", left)) || strings.Count(got, "Note ") != c.shown {
				t.Errorf("%d are shown: %s", strings.Count(got, "Note "), tail(got))
			}
			// The one the room was opened with is left out as well.
			if want := fmt.Sprintf("%d earlier messages exchanged among others here were omitted before this point. To read them, use room_history with before = %d.", left+1, before); strings.Count(got, want) != 1 {
				t.Errorf("she is not told %q: %s", want, tail(got))
			}
			if !strings.Contains(got, "from=\"Kim\" to=\"you\">\nFor Bea.") {
				t.Errorf("what was for her is not there: %s", tail(got))
			}
			if got := last(asked[1]); !strings.Contains(got, fmt.Sprintf("Note %d.", left)) || strings.Contains(got, fmt.Sprintf("Note %d.", left+1)) {
				t.Errorf("she looks it up and finds %s", tail(got))
			}
			if n := h.count("SELECT count(*) FROM deliveries WHERE state = 'pending'"); n != 0 {
				t.Errorf("%d are still to be seen", n)
			}
		})
	}
}

// tail is the end of what a model was shown, without what is long.
func tail(s string) string {
	s = regexp.MustCompile("x{100,}").ReplaceAllString(s, "x…")
	return s[max(0, len(s)-4_000):]
}

// Its main conversation has events that no room has, such as a new day, and it reads what was
// said there all the same.
func TestItReadsItsMainConversationFromARoom(t *testing.T) {
	h := newHouse(t, "Ada")
	home := h.home("Ada").Conversation
	h.mind("Ada", "home: The locker is B47.", say("Noted."))
	h.tells(home, "The locker is B47.")
	h.passed()
	h.mind("Ada", "home: Open one.", call("open_room", map[string]any{"topic": "Moving", "with": []string{}, "text": "About moving."}))
	h.tells(home, "Open one.")
	h.passed()
	if h.count("SELECT count(*) FROM events WHERE kind = 'daily'") == 0 {
		t.Fatal("no day has begun")
	}
	var room uuid.UUID
	if err := h.pool.QueryRow(t.Context(), "SELECT id FROM conversations WHERE topic = 'Moving'").Scan(&room); err != nil {
		t.Fatal(err)
	}
	h.mind("Ada", "room: What did I say?", history(map[string]any{"room": "main", "before": nil, "turn": nil}))
	h.tells(room, "What did I say?", "Ada")
	h.passed()
	got := results(latest(h.asked("Ada")), "room_history")
	if len(got) != 1 || !strings.HasPrefix(got[0], `{"room":"main",`) || !strings.Contains(got[0], "Kim: Hello.\n") || !strings.Contains(got[0], "Kim: The locker is B47.\n") {
		t.Errorf("she reads %q", got)
	}
}
