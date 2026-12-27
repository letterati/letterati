package wake_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/codingagent/codingtest"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/reminders"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

// goodbye is said to an agent, with some words or none.
func (h *house) goodbye(name, words string) {
	h.t.Helper()
	if err := h.agents.SayGoodbye(h.t.Context(), h.ids[name], words, "Asia/Shanghai"); err != nil {
		h.t.Fatal(err)
	}
}

func (h *house) meets(name string) {
	h.t.Helper()
	if err := h.agents.Meet(h.t.Context(), h.ids[name]); err != nil {
		h.t.Fatal(err)
	}
}

// parted waits until the user and an agent have, without letting much time go by.
func (h *house) parted(name string) {
	h.t.Helper()
	h.until("they have parted", func() bool {
		h.clock.Advance(100 * time.Millisecond)
		a := h.home(name)
		return !a.DormantSince.IsZero() && !a.GoodbyeAt.IsZero()
	})
}

// remembers is a call by which an agent writes something on its list.
func remembers(text string) llm.ToolCall {
	return call("edit_memory", map[string]any{"name": nil, "old_text": "", "new_text": text})
}

func pastOf(words string) llm.ToolCall {
	return call("search_past", map[string]any{"words": words, "from": nil, "to": nil})
}

func (h *house) archives(room uuid.UUID) {
	h.t.Helper()
	if err := h.rooms.Archive(h.t.Context(), room); err != nil {
		h.t.Fatal(err)
	}
}

// room is one of all there are, and whether it is archived.
func (h *house) room(id uuid.UUID) (rooms.Room, bool) {
	h.t.Helper()
	for _, archived := range []bool{false, true} {
		list, err := h.rooms.List(h.t.Context(), archived)
		if err != nil {
			h.t.Fatal(err)
		}
		for _, r := range list {
			if r.ID == id {
				return r, archived
			}
		}
	}
	h.t.Fatal("no such room")
	return rooms.Room{}, false
}

// Ada has a hand in everything there is when the user says goodbye. She keeps what
// she wants and answers. From then on nothing reaches her, and after three days she
// learns what came to an end, once.
func TestAGoodbyeAndMeetingAgain(t *testing.T) {
	w := newWorkshop(t, "Ada", "Bea", "Cy")
	w.Attach()
	codingtest.Install(t, w.Fixture)
	w.gives("Ada", space.Authorized)
	m := w.messaging()
	m.connect("Ada", "carrier", &there)
	if _, err := w.pool.Exec(t.Context(), "UPDATE reminders SET state = 'pending', ended_at = NULL WHERE preset"); err != nil {
		t.Fatal(err)
	}
	w.agents.Machines = w.Manager
	home := w.home("Ada").Conversation

	tea, plants := remind("2026-12-23 19:00", "Kim wants tea."), remind("2026-12-24 07:00", "Water the plants.", "repeat", "daily")
	plants.ID = "plants"
	w.mind("Ada", "home: Begin.", openWith("The door", "run until [ -e open ]; do sleep 0.02; done\nsay It is mended.", nil, nil, "codex"), command("touch built-runs; exec sleep 601", 0), tea, plants)
	w.tells(home, "Begin.")
	w.has("built-runs")
	door := w.onlyRoom()
	both, alone := w.open("Which colour?", "Ada", "Bea"), w.open("Which tree?", "Ada")
	oldBoth, oldAlone := w.open("Which bird?", "Ada", "Bea"), w.open("Which stone?", "Ada")
	w.passed()
	w.archives(oldBoth)
	w.archives(oldAlone)
	w.until("the coding agent works", func() bool { return w.count("SELECT count(*) FROM coding_turns WHERE state = 'running'") == 1 })

	w.mind("Ada", "home: is saying goodbye to you", remembers("- The door is not mended yet."), say("Until then, Kim."))
	w.goodbye("Ada", "It was good to have you here.")
	w.parted("Ada")
	w.once("Ada", "", "It was good to have you here.", "Kim is saying goodbye to you.", "in 15 minutes at the latest")
	if got := w.talk(home); !strings.HasSuffix(got, "|Kim: It was good to have you here.|Ada: Until then, Kim.|Kim parted") {
		t.Errorf("at home %s", got)
	}
	m.until("her answer is sent", func() bool { return strings.HasSuffix(sent(m.carrier.Sent("Ada")), "Until then, Kim.") })
	w.until("her command has ended", func() bool {
		return w.Machine.Root("pgrep -u "+w.Machine.User+" -f 'sleep 601' || true") == ""
	})
	for _, one := range []struct {
		name     string
		room     uuid.UUID
		archived bool
		agents   int
		says     string
	}{
		{"with a coding agent", door, false, 0, "|Kim parted"},
		{"with Bea", both, false, 1, "Kim: Which colour?|Kim parted"},
		{"alone", alone, true, 1, "Kim: Which tree?|Kim parted"},
		{"with Bea, archived", oldBoth, true, 1, "Kim: Which bird?|Kim parted"},
		{"alone, archived", oldAlone, true, 1, "Kim: Which stone?"},
	} {
		if r, archived := w.room(one.room); archived != one.archived || len(r.Agents) != one.agents || !strings.HasSuffix(w.talk(one.room), one.says) {
			t.Errorf("%s: %+v, %s", one.name, r, w.talk(one.room))
		}
	}
	if left := w.pending("Ada"); len(left) != 1 || !left[0].Preset {
		t.Errorf("she still wants to be reminded of %+v", left)
	}
	if n := w.count("SELECT count(*) FROM space_grants"); n != 0 {
		t.Errorf("she has %d Spaces", n)
	}

	// Nobody reaches her, and nothing wakes her.
	asked := len(w.asked("Ada"))
	if err := w.agents.Say(t.Context(), agents.Said{Conversation: home, ID: uuid.New(), Text: "Are you there?"}); !errors.Is(err, agents.ErrNobody) {
		t.Errorf("said to her: %v", err)
	}
	if err := w.rooms.Invite(t.Context(), both, w.ids["Ada"]); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("invited: %v", err)
	}
	w.mind("Bea", "home: Ask Ada.", openWith("Doors", "Is it mended?", nil, nil, "Ada"))
	w.tells(w.home("Bea").Conversation, "Ask Ada.")
	w.mind("Bea", "room: Who is here?", say("I am."))
	w.tells(both, "Who is here?", "Bea")
	w.passed()
	w.once("Bea", "", "Nothing done: Kim said goodbye to Ada, who cannot come.")
	w.once("Bea", "Which colour?", "Kim and Ada said goodbye")
	m.carrier.Write("Ada", incoming("1", "From afar."), incoming("2", "Far away."))
	const answer = "This is Letterati, not Ada: the two of you have said goodbye. What you write here does not reach Ada and is not kept. You can meet again in Letterati on the web, under Administration → Ada."
	m.until("they are answered there", func() bool {
		w.clock.Advance(100 * time.Millisecond)
		return strings.HasSuffix(sent(m.carrier.Sent("Ada")), "|"+answer)
	})
	w.touch("open")
	w.at("2026-12-23 19:00")
	w.at("2026-12-24 12:00")
	w.stop()
	w.run()
	w.at("2026-12-26 17:30")
	w.passed()
	if n := len(w.asked("Ada")) - asked; n != 0 {
		t.Errorf("a model was asked for her %d times", n)
	}
	if n := strings.Count(sent(m.carrier.Sent("Ada")), answer); n != 1 {
		t.Errorf("they were answered %d times", n)
	}
	if n := w.count("SELECT count(*) FROM events WHERE payload->>'text' IN ('From afar.', 'Far away.')"); n != 0 {
		t.Errorf("%d messages were kept", n)
	}

	w.mind("Ada", "home: have met again", say("Here I am."))
	w.meets("Ada")
	w.passed()
	w.once("Ada", "", "You and Kim have met again. You said goodbye on 2026-12-23 Wed 17:", "3 days ago, and have not been awake since.",
		"cancelled: “Kim wants tea.”, “Water the plants.”", "taken back: “Test”", "archived: “Which tree?”", "You left these rooms: ", "“Which bird?”", "“Which colour?”", "- The door is not mended yet.")
	if got := w.sees("Ada", ""); !strings.Contains(strings.SplitAfter(got, "You left these rooms: ")[1], "“The door”") || strings.Contains(got, "You could not be woken") || strings.Contains(got, ", reminder ") {
		t.Errorf("she sees %s", got)
	}
	if got := w.talk(home); !strings.HasSuffix(got, "|Kim parted|Kim met|Ada: Here I am.") {
		t.Errorf("at home %s", got)
	}
	if left := w.pending("Ada"); len(left) != 1 || !left[0].Preset || !left[0].Due.After(w.clock.Now()) || left[0].Due.Sub(w.clock.Now()) > 24*time.Hour {
		t.Errorf("then she is reminded of %+v at %s", left, w.clock.Now())
	}
	if a := w.home("Ada"); !a.DormantSince.IsZero() || !a.GoodbyeAt.IsZero() {
		t.Errorf("she is %+v", a)
	}
	if n := w.count(unhandled + " AND wakes"); n != 0 {
		t.Errorf("%d are left", n)
	}
	// And all is as with anybody.
	if err := w.rooms.Invite(t.Context(), both, w.ids["Ada"]); err != nil {
		t.Error(err)
	}
	if r, _ := w.room(both); len(r.Agents) != 2 {
		t.Errorf("there are %+v", r.Agents)
	}
}

// What was on its way when they part does not come later, not even with the agent
// invited anew. It can be looked up.
func TestWhatWaitedIsNotHandedOver(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	h.undisturbed()
	home := h.home("Ada").Conversation
	room := h.open("Which colour?", "Ada", "Bea")
	h.passed()
	h.pauses("Ada")
	h.tells(home, "The key is under the mat.")
	h.tells(room, "The paint is in the shed.", "Ada")
	h.goodbye("Ada", "Farewell.\n\nKim") // she is paused, so that is the end of it
	if got := h.talk(home); got != "Kim paused|Kim: The key is under the mat.|Kim: Farewell.\n\nKim|Kim parted" {
		t.Errorf("at home %s", got)
	}
	h.passes(time.Hour)
	h.mind("Ada", "home: have met again", pastOf("key paint"), say("I looked it up."))
	h.meets("Ada")
	h.passed()
	h.once("Ada", "", "You could not be woken for it then, so this is the first you hear of it. Kim said to you:", "Farewell.\n\nKim")
	asked := h.asked("Ada")
	for _, req := range asked {
		if strings.Contains(all(req), "has met again") && strings.Contains(req.Messages[req.History-1].Text, "under the mat") {
			t.Errorf("she is told %s", req.Messages[req.History-1].Text)
		}
	}
	if got := h.sees("Ada", ""); strings.Count(got, "The key is under the mat.") != 1 || strings.Count(got, "The paint is in the shed.") != 1 || !strings.Contains(got, "The daily reminder") {
		t.Errorf("she finds %s", got)
	}
	if n := h.count("SELECT count(*) FROM deliveries d JOIN events e ON e.id = d.event_id WHERE d.state = 'unheard' AND e.payload->>'text' LIKE 'The %'"); n != 2 {
		t.Errorf("%d are unheard", n)
	}
	if err := h.rooms.Invite(t.Context(), room, h.ids["Ada"]); err != nil {
		t.Fatal(err)
	}
	h.passed()
	h.once("Ada", "Which colour?", "The paint is in the shed.") // as what was said without her
}

// A goodbye ends also when the agent does nothing for it, or cannot.
func TestAGoodbyeEnds(t *testing.T) {
	t.Parallel()
	hangs := func(ctx context.Context, _ string, _ llm.Request) error { <-ctx.Done(); return ctx.Err() }
	failing := func(kind llm.ErrorKind) func(context.Context, string, llm.Request) error {
		return func(context.Context, string, llm.Request) error { return &llm.Error{Kind: kind, Provider: "openai"} }
	}
	for name, way := range map[string]struct {
		before func(context.Context, string, llm.Request) error
		// late says that it takes all the time there is.
		late bool
	}{
		"she says nothing":              {nil, false},
		"the model never answers":       {hangs, true},
		"the model is away":             {failing(llm.KindUnavailable), true},
		"it is too much for now":        {failing(llm.KindRateLimited), true},
		"nobody knows why":              {failing(llm.KindUnknown), true},
		"there is no model":             {failing(llm.KindNotConnected), false},
		"the model is not there":        {failing(llm.KindNoModel), false},
		"the user is not let in":        {failing(llm.KindAuth), false},
		"what was paid for is used up":  {failing(llm.KindLimit), false},
		"the model refuses the request": {failing(llm.KindBadRequest), false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHouse(t, "Ada")
			h.undisturbed()
			room := h.open("Which colour?", "Ada")
			h.passed()
			h.mu.Lock()
			h.before = way.before
			h.mu.Unlock()
			h.goodbye("Ada", "")
			if way.late {
				h.until("it is tried", func() bool { return len(h.asked("Ada")) > 2 })
				h.passes(14 * time.Minute)
				if a := h.home("Ada"); a.GoodbyeAt.IsZero() || !a.DormantSince.IsZero() {
					t.Errorf("they have parted after 14 minutes: %+v", a)
				}
				h.passes(time.Minute)
				h.soon("they have parted", func() bool { return !h.home("Ada").DormantSince.IsZero() })
			} else {
				h.soon("they have parted", func() bool { return !h.home("Ada").DormantSince.IsZero() })
				if a := h.home("Ada"); a.DormantSince.Sub(a.GoodbyeAt) > time.Minute {
					t.Errorf("that took %s", a.DormantSince.Sub(a.GoodbyeAt))
				}
			}
			h.until("she does no more", func() bool { return h.runner.WorkingSince(h.home("Ada").Member).IsZero() })
			if a := h.home("Ada"); a.Problem != nil {
				t.Errorf("she has a problem: %+v", a.Problem)
			}
			if got := h.talk(h.home("Ada").Conversation) + "|" + h.talk(room); got != "Kim parted|Kim: Which colour?|Kim parted" {
				t.Errorf("what happened: %s", got)
			}
			h.passes(time.Hour)
			if n := h.count("SELECT count(*) FROM pending_wakes"); n != 0 {
				t.Errorf("she is still to wake %d times", n)
			}
			h.mu.Lock()
			h.before = nil
			h.mu.Unlock()
			h.mind("Ada", "home: have met again", say("Hello."))
			h.meets("Ada")
			h.passed()
			h.once("Ada", "", "is saying goodbye to you", "have met again") // it was before her when the model failed
			if got := h.talk(h.home("Ada").Conversation); got != "Kim parted|Kim met|Ada: Hello." {
				t.Errorf("at home %s", got)
			}
		})
	}
}

// What an agent does in a room ends there with the goodbye. What it does at home
// goes on, and it answers when it is done with that.
func TestAGoodbyeWhileOneThinks(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	var thinks atomic.Int32
	inRoomNow, goOn := make(chan struct{}), make(chan struct{})
	h.before = func(ctx context.Context, name string, req llm.Request) error {
		if name != "Ada" {
			return nil
		}
		if inRoom(req) {
			thinks.Add(1)
			close(inRoomNow)
			<-ctx.Done()
			return ctx.Err()
		}
		if thinks.CompareAndSwap(1, 2) {
			select {
			case <-goOn:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	home := h.home("Ada").Conversation
	h.mind("Ada", "room: Which colour?", sayTo("Blue."))
	h.mind("Ada", "home: How are you?", say("Well."))
	h.mind("Ada", "home: is saying goodbye to you", say("Farewell."))
	room := h.open("Which colour?", "Ada", "Bea")
	h.until("she thinks there", func() bool {
		h.clock.Advance(100 * time.Millisecond)
		select {
		case <-inRoomNow:
			return true
		default:
			return false
		}
	})
	h.tells(home, "How are you?")
	h.until("she thinks at home", func() bool { h.clock.Advance(100 * time.Millisecond); return thinks.Load() == 2 })
	h.goodbye("Ada", "Goodbye.")
	there, _ := h.room(room)
	member := there.Agents[0].ID
	h.until("she does no more in the room", func() bool { return h.runner.WorkingSince(member).IsZero() })
	if h.runner.WorkingSince(h.home("Ada").Member).IsZero() {
		t.Error("she has stopped at home")
	}
	close(goOn)
	h.parted("Ada")
	if got := h.talk(home); got != "Kim: How are you?|Kim: Goodbye.|Ada: Well.|Ada: Farewell.|Kim parted" {
		t.Errorf("at home %s", got)
	}
	if got := h.talk(room); got != "Kim: Which colour?|Kim parted" {
		t.Errorf("in the room %s", got)
	}
}

// While an agent says goodbye nothing new gets to it, and what it does still counts.
func TestNothingReachesOneThatSaysGoodbye(t *testing.T) {
	m := newMessaging(t, "Ada", "Bea")
	m.connect("Ada", "carrier", &there)
	home, room := m.home("Ada").Conversation, m.open("Which colour?", "Ada", "Bea")
	m.passed()
	begun, goOn := make(chan struct{}), make(chan struct{})
	var once sync.Once
	m.before = func(ctx context.Context, name string, _ llm.Request) error {
		if name == "Ada" {
			once.Do(func() { close(begun) })
			select {
			case <-goOn:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	m.mind("Ada", "home: is saying goodbye to you", say("Farewell."))
	m.goodbye("Ada", "")
	<-begun
	if err := m.agents.Say(t.Context(), agents.Said{Conversation: home, ID: uuid.New(), Text: "One more thing."}); !errors.Is(err, agents.ErrNobody) {
		t.Errorf("said to her: %v", err)
	}
	m.mind("Bea", "room: Ask her.", sayTo("Is it blue?", "Ada"))
	m.tells(room, "Ask her.", "Bea")
	m.carrier.Write("Ada", incoming("1", "From afar."))
	m.until("they are answered there", func() bool {
		m.clock.Advance(100 * time.Millisecond)
		return strings.HasPrefix(sent(m.carrier.Sent("Ada")), "This is Letterati, not Ada: the two of you have said goodbye.")
	})
	m.until("Bea has asked", func() bool {
		m.clock.Advance(100 * time.Millisecond)
		return strings.HasSuffix(m.talk(room), "Bea: Is it blue?")
	})
	m.until("she knows that it does not get there", func() bool {
		return strings.Contains(m.sees("Bea", "Which colour?"), "Kim said goodbye to Ada, whom this does not reach.")
	})
	if err := m.agents.Pause(t.Context(), m.ids["Ada"]); err != nil || !m.home("Ada").DormantSince.IsZero() {
		t.Errorf("she is paused as well: %v", err)
	}
	close(goOn)
	m.parted("Ada")
	if got := m.talk(home); got != "Ada: Farewell.|Kim parted" {
		t.Errorf("at home %s", got)
	}
	if got := m.sees("Ada", ""); strings.Contains(got, "From afar.") || strings.Contains(got, "blue") {
		t.Errorf("she saw %s", got)
	}
	m.carrier.Write("Ada", incoming("2", "Far away."))
	m.passes(time.Minute)
	m.until("it is taken", func() bool {
		return m.count("SELECT count(*) FROM im_outgoing WHERE state <> 'sent'") == 0
	})
	if got := sent(m.carrier.Sent("Ada")); strings.Count(got, "This is Letterati") != 1 || !strings.Contains(got, "Farewell.") {
		t.Errorf("on the platform they read %s", got)
	}
}

// They say goodbye and meet again and again, twice at once and while others write.
// Each is written down once, in turn, and she speaks at the end.
func TestGoodbyeAgainAndAgain(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	h.undisturbed()
	home := h.home("Ada").Conversation
	h.mind("Ada", "home: is saying goodbye to you", say("Farewell."))
	h.mind("Ada", "home: have met again", say("Hello."))
	for range 2 {
		h.goodbye("Ada", "Goodbye.")
		h.goodbye("Ada", "Goodbye once more.") // that is so already
		h.parted("Ada")
		h.meets("Ada")
		h.meets("Ada")
		h.passed()
	}
	const once = "Kim: Goodbye.|Ada: Farewell.|Kim parted|Kim met|Ada: Hello."
	if got := h.talk(home); got != once+"|"+once {
		t.Fatalf("at home %s", got)
	}

	room := h.open("Which colour?", "Ada", "Bea")
	h.passed()
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			for range 6 {
				h.goodbye("Ada", "")
				h.meets("Ada") // does nothing unless they have parted by then
				h.pauses("Ada")
				h.resumes("Ada")
			}
		})
	}
	wg.Go(func() {
		for i := range 8 {
			h.tells(room, fmt.Sprintf("Remark %d.", i), "Bea")
		}
	})
	wg.Wait()
	h.until("they are done", func() bool {
		h.clock.Advance(100 * time.Millisecond)
		h.meets("Ada")
		a := h.home("Ada")
		return a.GoodbyeAt.IsZero() && a.DormantSince.IsZero()
	})
	h.passed()
	h.mind("Ada", "home: Are you there?", say("I am."))
	h.tells(home, "Are you there?")
	h.passed()
	if got := h.talk(home); !strings.HasSuffix(got, "Kim: Are you there?|Ada: I am.") {
		t.Errorf("at home %s", got)
	}
	state := "here"
	for one := range strings.SplitSeq(h.talk(home), "|") {
		next := map[string]string{"here Kim paused": "paused", "paused Kim resumed": "here", "here Kim parted": "parted", "paused Kim parted": "parted", "parted Kim met": "here"}
		if !strings.HasPrefix(one, "Kim ") {
			continue
		}
		if state = next[state+" "+one]; state == "" {
			t.Fatalf("not in turn: %s", h.talk(home))
		}
	}
	if n := h.count("SELECT count(*) FROM pending_wakes"); n != 0 {
		t.Errorf("%d are left", n)
	}
}

// A core may be killed after any of its transactions while an agent says goodbye
// and meets the user again. The next one goes on, and in the end everything has
// happened once.
func TestACoreIsKilledDuringAGoodbye(t *testing.T) {
	t.Parallel()
	const kills = 30
	var survived atomic.Int32
	for n := range int32(kills) {
		t.Run(fmt.Sprint(n+1), func(t *testing.T) {
			h := newHouse(t, "Ada", "Bea")
			h.undisturbed()
			both, alone := h.open("Which colour?", "Ada", "Bea"), h.open("Which tree?", "Ada")
			h.passed()
			h.stop()
			h.mind("Ada", "home: is saying goodbye to you", remembers("- Kim said goodbye."), say("Farewell."))
			h.mind("Ada", "home: have met again", say("Hello."))
			home := h.home("Ada").Conversation

			k := &killer{}
			k.left.Store(n + 1)
			cfg := h.pool.Config()
			cfg.ConnConfig.Tracer = k
			core, err := pgxpool.NewWithConfig(context.Background(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			h.core = core
			people := h.agents
			h.agents = agents.New(core, h.clock, h.bell) // it is the core that ends a goodbye
			var gone atomic.Bool
			k.kill = func() { gone.Store(true) }
			var stopped sync.Once
			until := func(what string, true func() bool) {
				h.until(what, func() bool {
					h.clock.Advance(100 * time.Millisecond)
					if gone.Load() {
						stopped.Do(func() { h.stop(); h.core, h.agents = nil, people; h.run() })
					}
					return true()
				})
			}
			h.run()
			if err := people.SayGoodbye(t.Context(), h.ids["Ada"], "Goodbye.", "Asia/Shanghai"); err != nil {
				t.Fatal(err)
			}
			until("they have parted", func() bool { return h.count("SELECT count(*) FROM agents WHERE dormant_since IS NOT NULL") == 1 })
			if a := h.count("SELECT count(*) FROM pending_wakes w JOIN members m ON m.id = w.member_id JOIN persons p ON p.id = m.person_id WHERE p.name = 'Ada'"); a != 0 {
				t.Errorf("she is still to wake %d times", a)
			}
			if err := people.Meet(t.Context(), h.ids["Ada"]); err != nil {
				t.Fatal(err)
			}
			until("the end", func() bool { return h.count("SELECT count(*) FROM pending_wakes") == 0 })
			if !gone.Load() {
				survived.Add(1)
			}
			h.stop()
			core.Close()
			h.agents = people
			if got := h.talk(home); got != "Kim: Goodbye.|Ada: Farewell.|Kim parted|Kim met|Ada: Hello." {
				t.Errorf("at home %s", got)
			}
			if got := h.talk(both) + "|" + h.talk(alone); got != "Kim: Which colour?|Kim parted|Kim: Which tree?|Kim parted" {
				t.Errorf("in the rooms %s", got)
			}
			if r, archived := h.room(both); len(r.Agents) != 1 || archived {
				t.Errorf("with Bea it is %+v", r)
			}
			if r, archived := h.room(alone); !archived {
				t.Errorf("alone it is %+v", r)
			}
			h.once("Ada", "", "left these rooms: “Which colour?”")
			if list, err := memory.List(t.Context(), h.pool, h.ids["Ada"]); err != nil || list != "- Kim said goodbye." {
				t.Errorf("she remembers %q, %v", list, err)
			}
		})
	}
	t.Cleanup(func() {
		if survived.Load() == 0 {
			t.Errorf("there are more than %d transactions", kills)
		}
	})
}

// What an agent said before the goodbye still gets to a platform after it.
func TestAGoodbyeWhileAMessageIsSent(t *testing.T) {
	m := newMessaging(t, "Ada")
	m.connect("Ada", "carrier", &there)
	m.mind("Ada", "home: How are you?", say("Well."))
	m.carrier.Answer(im.Answer{Outcome: im.NotNow})
	m.carrier.Write("Ada", incoming("1", "How are you?"))
	tried := m.carrier.Tried()
	m.until("it does not get there", func() bool { m.clock.Advance(100 * time.Millisecond); return m.carrier.Tried() > tried })
	m.goodbye("Ada", "")
	m.parted("Ada")
	m.until("it does later", func() bool { m.clock.Advance(time.Second); return sent(m.carrier.Sent("Ada")) == "Well." })
}

// The daily reminder goes on from its next time, unless the agent has cancelled it.
func TestTheDailyReminderAfterAGoodbye(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	before := h.pending("Ada")[0].Due
	if _, err := h.pool.Exec(t.Context(), "UPDATE reminders SET state = 'cancelled', ended_at = now() WHERE preset AND agent_id = $1", h.ids["Bea"]); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Ada", "Bea"} {
		h.goodbye(name, "")
		h.parted(name)
	}
	h.passes(5*24*time.Hour + time.Hour)
	h.meets("Ada")
	h.meets("Bea")
	if got := h.pending("Ada"); len(got) != 1 || !got[0].Due.After(h.clock.Now()) || got[0].Due.Sub(before)%(24*time.Hour) != 0 {
		t.Errorf("due %+v, before %s", got, before)
	}
	if got := h.pending("Bea"); len(got) != 0 {
		t.Errorf("Bea has %+v", got)
	}
	h.passed()
	if n := h.count(told); n != 0 {
		t.Errorf("%d reminders came", n)
	}
	h.at(h.pending("Ada")[0].Due.In(reminders.Place("Asia/Shanghai")).Format("2006-01-02 15:04"))
	h.passed()
	if n := h.count(told); n != 1 {
		t.Errorf("%d reminders came on the next day", n)
	}
}
