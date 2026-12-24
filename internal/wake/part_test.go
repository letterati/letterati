package wake_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/codingagent/codingtest"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/space"
)

func (h *house) parts(name string) {
	h.t.Helper()
	if err := h.agents.Part(h.t.Context(), h.ids[name]); err != nil {
		h.t.Fatal(err)
	}
}

func (h *house) meets(name string) {
	h.t.Helper()
	if err := h.agents.Meet(h.t.Context(), h.ids[name]); err != nil {
		h.t.Fatal(err)
	}
}

// sees is what an agent was shown last in a conversation of its own with the user,
// or in the room that is about something.
func (h *house) sees(name, about string) string {
	h.t.Helper()
	asked := h.asked(name)
	slices.Reverse(asked)
	for _, req := range asked {
		if about == "" && !inRoom(req) || about != "" && strings.Contains(req.System, "What it is about: "+about) {
			return all(req)
		}
	}
	h.t.Fatalf("%s was not asked there", name)
	return ""
}

// once checks that an agent sees each of some things, and none of them twice.
func (h *house) once(name, about string, things ...string) {
	h.t.Helper()
	got := h.sees(name, about)
	for _, one := range things {
		if n := strings.Count(got, one); n != 1 {
			h.t.Errorf("%s sees %q %d times in %s", name, one, n, got)
		}
	}
}

// The user parts from Ada, who has a hand in everything there is. Then all that
// wakes an agent happens, and no model is asked for her. Back after three days, she
// learns of each of these once.
func TestNothingWakesADormantAgent(t *testing.T) {
	w := newWorkshop(t, "Ada", "Bea")
	w.Attach()
	codingtest.Install(t, w.Fixture)
	w.gives("Ada", space.Authorized)
	m := w.messaging()
	m.connect("Ada", "carrier", &there)
	if _, err := w.pool.Exec(t.Context(), "UPDATE reminders SET state = 'pending', ended_at = NULL WHERE preset"); err != nil {
		t.Fatal(err)
	}
	w.agents.Machines = w.Manager
	home, bea := w.home("Ada").Conversation, w.home("Bea").Conversation

	tea, plants := remind("2026-12-23 19:00", "Kim wants tea."), remind("2026-12-24 07:00", "Water the plants.", "repeat", "daily")
	plants.ID = "plants"
	w.mind("Ada", "home: Begin.", openWith("The door", "run until [ -e open ]; do sleep 0.02; done\nsay It is mended.", nil, nil, "codex"), command(waitsFor("built"), 0), tea, plants)
	w.tells(home, "Begin.")
	w.has("built-runs")
	room := w.open("Which colour?", "Ada", "Bea")
	w.passed()
	w.until("the coding agent works", func() bool { return w.count("SELECT count(*) FROM coding_turns WHERE state = 'running'") == 1 })
	w.before = func(_ context.Context, name string, req llm.Request) error {
		if name == "Ada" && strings.Contains(last(req), "Fail now.") {
			return &llm.Error{Kind: llm.KindLimit, Provider: "openai"}
		}
		return nil
	}
	w.tells(home, "Fail now.")
	w.until("she has a problem", func() bool { w.clock.Advance(100 * time.Millisecond); return w.home("Ada").Problem != nil })
	w.before = nil

	w.parts("Ada")
	if a := w.home("Ada"); a.DormantSince.IsZero() || a.Problem != nil {
		t.Errorf("she is %+v", a)
	}
	asked, passes := len(w.asked("Ada")), 0
	heard := func(what string, true string) {
		w.until(what, func() bool { w.clock.Advance(100 * time.Millisecond); return w.count(true) == 1 })
	}
	for _, way := range []struct {
		name    string
		happens func()
	}{
		{"the user writes to her", func() { w.tells(home, "On the page.") }},
		{"and on a platform", func() {
			m.carrier.Write("Ada", incoming("1", "From afar."), incoming("2", "Far away."))
			heard("she has it", "SELECT count(*) FROM events WHERE payload->>'text' = 'Far away.'")
		}},
		{"and in a room", func() { w.tells(room, "To you, Ada.", "Ada") }},
		{"another agent asks her there", func() {
			w.mind("Bea", "room: Ask her.", sayTo("Is it blue?", "Ada"))
			w.tells(room, "Ask her.", "Bea")
			w.passed()
			w.once("Bea", "Which colour?", "Kim has parted for now from Ada, who will only see this once they meet again.")
		}},
		{"a model can be tried again", func() {
			if err := w.agents.TryAgain(t.Context()); err != nil {
				t.Fatal(err)
			}
		}},
		{"her command ends", func() { heard("the end", "SELECT count(*) FROM events WHERE kind = 'command'") }},
		{"a coding agent is done", func() {
			w.touch("open")
			heard("the end", "SELECT count(*) FROM coding_turns WHERE state = 'done'")
		}},
		{"a reminder is due", func() { w.at("2026-12-23 19:00") }},
		{"another core begins", func() { w.stop(); w.run() }},
		{"three days go by", func() { w.at("2026-12-24 08:00"); w.at("2026-12-26 17:00") }},
	} {
		way.happens()
		// Whoever is due wakes in one go, so that she would have by the time that
		// Bea has answered.
		passes++
		w.mind("Bea", fmt.Sprintf("home: Round %d.", passes), say(fmt.Sprintf("After round %d.", passes)))
		w.tells(bea, fmt.Sprintf("Round %d.", passes))
		w.passed()
		if !strings.HasSuffix(w.talk(bea), fmt.Sprintf("After round %d.", passes)) {
			t.Errorf("%s: Bea says %s", way.name, w.talk(bea))
		}
		if n := len(w.asked("Ada")) - asked; n != 0 {
			t.Fatalf("%s: a model was asked for Ada %d times", way.name, n)
		}
	}
	if got := sent(m.carrier.Sent("Ada")); got != "This is Letterati, not Ada: the two of you have parted for now. What you write here is kept, and Ada sees it once you meet again, which you do in Letterati on the web." {
		t.Errorf("on the platform they read %q", got)
	}
	if got := w.talk(room); got != "Kim: Which colour?|Kim parted|Kim: To you, Ada.|Kim: Ask her.|Bea: Is it blue?" {
		t.Errorf("in the room %s", got)
	}

	w.mind("Ada", "home: You and Kim have met again.", say("Here I am."))
	w.meets("Ada")
	w.coded()
	w.passed()
	w.once("Ada", "", "Fail now.", "On the page.", "From afar.", "Far away.", "]\nKim wants tea.", "What was missed does not come again.]\nWater the plants.", ", reminder 1,", "in the background of the Space “Test”]",
		"You and Kim have met again. You had parted for now on 2026-12-23 Wed 17:")
	w.once("Ada", "Which colour?", "To you, Ada.", "Is it blue?")
	w.once("Ada", "The door", "]\nIt is mended.")
	if got := w.talk(home); !strings.HasSuffix(got, "|Kim met|Ada: Here I am.") || strings.Count(got, "Here I am.") != 1 {
		t.Errorf("at home %s", got)
	}
	if n := w.count(unhandled + " AND wakes"); n != 0 {
		t.Errorf("%d are left", n)
	}
	// She answers where he wrote last.
	m.until("it is sent", func() bool { return strings.HasSuffix(sent(m.carrier.Sent("Ada")), "|Here I am.") })
}

// What an agent does when the user parts from it ends there, wherever it is. That is
// no failure, and it goes on with it once they meet again.
func TestPartingWhileOneThinks(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	var thinks atomic.Int32
	var away atomic.Bool
	h.before = func(ctx context.Context, name string, req llm.Request) error {
		if name == "Ada" && !away.Load() {
			thinks.Add(1)
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	home := h.home("Ada").Conversation
	h.mind("Ada", "home: How are you?", say("Well."))
	h.mind("Ada", "home: have met again", say("Well, now as then."))
	h.mind("Ada", "room: Which colour?", sayTo("Blue."))
	h.tells(home, "How are you?")
	room := h.open("Which colour?", "Ada")
	h.until("she thinks in both", func() bool { h.clock.Advance(100 * time.Millisecond); return thinks.Load() == 2 })
	h.parts("Ada")
	h.until("she does no more", func() bool {
		list, err := h.rooms.List(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		return h.runner.WorkingSince(h.home("Ada").Member).IsZero() && h.runner.WorkingSince(list[0].Agents[0].ID).IsZero()
	})
	away.Store(true)
	h.passes(time.Hour)
	if a := h.home("Ada"); a.Problem != nil || h.runner.Failures() != 0 {
		t.Errorf("that is no failure: %+v, %d", a.Problem, h.runner.Failures())
	}
	h.meets("Ada")
	h.passed()
	if got := h.talk(home); got != "Kim: How are you?|Kim parted|Kim met|Ada: Well, now as then." {
		t.Errorf("at home %s", got)
	}
	if got := h.talk(room); got != "Kim: Which colour?|Kim parted|Kim met|Ada: Blue." {
		t.Errorf("in the room %s", got)
	}
	if n := thinks.Load(); n != 2 {
		t.Errorf("she was asked %d times before", n)
	}
}

// What a model wrote before they parted has no effect after it, even when they have
// met again already: it is asked anew.
func TestNoCallRunsAfterAParting(t *testing.T) {
	h := newHouse(t, "Ada")
	home := h.home("Ada").Conversation
	var once sync.Once
	h.before = func(context.Context, string, llm.Request) error {
		once.Do(func() { h.parts("Ada"); h.meets("Ada") })
		return nil
	}
	h.mind("Ada", "home: How are you?", say("Well."))
	h.mind("Ada", "home: have met again", say("Well again."))
	h.tells(home, "How are you?")
	h.until("she answers", func() bool { h.clock.Advance(100 * time.Millisecond); return strings.Contains(h.talk(home), "again.") })
	h.passed()
	if got := h.talk(home); got != "Kim: How are you?|Kim parted|Kim met|Ada: Well again." {
		t.Errorf("at home %s", got)
	}
}

// The commands of an agent end with the parting, the one it waits for and the one
// in the background, and it learns of both once they meet again.
func TestPartingInTheMiddleOfACommand(t *testing.T) {
	w := newWorkshop(t, "Ada")
	w.Attach()
	w.gives("Ada", space.Exclusive)
	w.agents.Machines = w.Manager
	first, second := command("touch first-runs; exec sleep 601", 0), command("touch second-runs; exec sleep 602", 100)
	second.ID = "second"
	w.mind("Ada", "home: Build it.", first, second)
	home := w.home("Ada").Conversation
	w.tells(home, "Build it.")
	w.has("first-runs")
	w.has("second-runs")
	w.parts("Ada")
	w.until("both are stopped", func() bool {
		return w.Machine.Root("pgrep -u "+w.Machine.User+" -f 'sleep 60[12]' || true") == ""
	})
	w.until("the end of that in the background is written down", func() bool {
		w.clock.Advance(100 * time.Millisecond)
		return w.count("SELECT count(*) FROM events WHERE kind = 'command'") == 1
	})
	w.passed()
	w.mind("Ada", "home: have met again", say("I see."))
	w.meets("Ada")
	w.ended()
	got := w.sees("Ada", "")
	if strings.Count(got, "\nStopped after ") != 2 || strings.Count(got, "or you two parted for now") != 1 || !strings.Contains(got, "in the background of the Space “Test”") {
		t.Errorf("she sees %s", got)
	}
	if got := w.talk(home); got != "Kim: Build it.|Kim parted|Kim met|Ada: I see." {
		t.Errorf("at home %s", got)
	}
}

// What an agent said before the parting still gets to a platform.
func TestPartingWhileAMessageIsSent(t *testing.T) {
	m := newMessaging(t, "Ada")
	m.connect("Ada", "carrier", &there)
	m.mind("Ada", "home: How are you?", say("Well."))
	m.carrier.Answer(im.Answer{Outcome: im.NotNow})
	m.carrier.Write("Ada", incoming("1", "How are you?"))
	tried := m.carrier.Tried()
	m.until("it does not get there", func() bool { m.clock.Advance(100 * time.Millisecond); return m.carrier.Tried() > tried })
	m.parts("Ada")
	m.until("it does later", func() bool { m.clock.Advance(time.Second); return sent(m.carrier.Sent("Ada")) == "Well." })
	m.until("that is written down", func() bool { return m.count("SELECT count(*) FROM im_outgoing WHERE state <> 'sent'") == 0 })
	if bad, err := m.im.Undelivered(t.Context(), m.home("Ada").Conversation); err != nil || len(bad) != 0 {
		t.Errorf("not delivered: %+v %v", bad, err)
	}
}

// They part and meet again and again, twice at once and while the user writes. Each
// is written down once, in turn, and nothing the user wrote is lost.
func TestPartingAgainAndAgain(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	home := h.home("Ada").Conversation
	room := h.open("Which colour?", "Ada", "Bea")
	h.passed()
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			for range 8 {
				if err := h.agents.Part(t.Context(), h.ids["Ada"]); err != nil {
					t.Error(err)
				}
				if err := h.agents.Meet(t.Context(), h.ids["Ada"]); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Go(func() {
		for i := range 8 {
			h.tells(home, fmt.Sprintf("Message %d.", i))
			h.tells(room, fmt.Sprintf("Remark %d.", i), "Ada")
		}
	})
	wg.Wait()
	h.meets("Ada")
	h.mind("Ada", "home: Are you there?", say("I am."))
	h.tells(home, "Are you there?")
	h.passed()
	for i := range 8 {
		h.once("Ada", "", fmt.Sprintf("Message %d.", i))
		h.once("Ada", "Which colour?", fmt.Sprintf("Remark %d.", i))
	}
	if got := h.talk(home); !strings.HasSuffix(got, "Kim: Are you there?|Ada: I am.") {
		t.Errorf("at home %s", got)
	}
	for _, conversation := range []uuid.UUID{home, room} {
		want := "Kim parted"
		for one := range strings.SplitSeq(h.talk(conversation), "|") {
			if one != "Kim parted" && one != "Kim met" {
				continue
			}
			if one != want {
				t.Fatalf("not in turn: %s", h.talk(conversation))
			}
			want = map[string]string{"Kim parted": "Kim met", "Kim met": "Kim parted"}[one]
		}
		if want != "Kim parted" {
			t.Errorf("they have not met: %s", h.talk(conversation))
		}
	}
	if n := h.count(unhandled + " AND wakes"); n != 0 {
		t.Errorf("%d are left", n)
	}
}

// A core may be killed after any of its transactions while they part and meet
// again. The next one goes on, no model is asked for her meanwhile, and in the end
// everything has happened once.
func TestACoreIsKilledWhileTheyPart(t *testing.T) {
	const kills = 40
	var survived atomic.Int32
	for n := range int32(kills) {
		t.Run(fmt.Sprint(n+1), func(t *testing.T) {
			h := newHouse(t, "Ada", "Bea")
			h.undisturbed()
			h.stop()
			h.mind("Ada", "room: Which colour?", sayTo("Blue.", "Bea"))
			h.mind("Bea", "room: Blue.", sayTo("Why blue?", "Ada"))
			h.mind("Ada", "room: Why blue?", sayTo("Kim likes it."))
			h.mind("Ada", "home: have met again", say("Hello."))
			room := h.open("Which colour?", "Ada", "Bea")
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
			var gone atomic.Bool
			k.kill = func() { gone.Store(true) }
			var stopped sync.Once
			// until lets time go by, and another core begin where the first is killed.
			until := func(what string, true func() bool) {
				h.until(what, func() bool {
					h.clock.Advance(100 * time.Millisecond)
					if gone.Load() {
						stopped.Do(func() { h.stop(); h.core = nil; h.run() })
					}
					return true()
				})
			}
			h.run()
			until("Bea asks", func() bool { return strings.Contains(h.talk(room), "Why blue?") })
			h.parts("Ada")
			until("Ada has stopped", func() bool { return h.runner.WorkingSince(h.home("Ada").Member).IsZero() })
			answered := strings.Contains(h.talk(room), "Ada: Kim likes it.")
			for range 20 {
				until("time", func() bool { return true })
			}
			if strings.Contains(h.talk(room), "Ada: Kim likes it.") != answered {
				t.Error("she speaks while she is not there")
			}
			h.meets("Ada")
			until("the end", func() bool { return h.count("SELECT count(*) FROM wakes") == 0 })
			if !gone.Load() {
				survived.Add(1)
			}
			h.stop()
			core.Close()
			got := h.talk(room)
			if got = strings.NewReplacer("Kim parted|", "", "|Kim parted", "", "Kim met|", "", "|Kim met", "").Replace(got); got != "Kim: Which colour?|Ada: Blue.|Bea: Why blue?|Ada: Kim likes it." {
				t.Errorf("they said %s", h.talk(room))
			}
			if got := h.talk(home); got != "Kim parted|Kim met|Ada: Hello." {
				t.Errorf("at home %s", got)
			}
		})
	}
	t.Cleanup(func() {
		if survived.Load() == 0 {
			t.Errorf("there are more than %d transactions", kills)
		}
	})
}
