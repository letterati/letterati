package wake_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/reminders"
)

// remind is a call that sets a reminder; with is pairs of what else it says.
func remind(at, text string, with ...string) llm.ToolCall {
	args := map[string]any{"time": at, "text": text, "repeat": nil, "until": nil}
	for pair := range slices.Chunk(with, 2) {
		args[pair[0]] = pair[len(pair)-1]
	}
	return call("set_reminder", args)
}

const told = "SELECT count(*) FROM events WHERE kind = 'reminder'"

// soon waits for what is to come true without letting time go by, but for a
// little now and then: the runner may have looked at the clock right before it
// moved, and sleeps on then.
func (w *world) soon(what string, true func() bool) {
	w.t.Helper()
	polls := 0
	w.until(what, func() bool {
		if polls++; polls%100 == 0 {
			w.clock.Advance(10 * time.Second)
		}
		return true()
	})
}

// at lets time go by up to some time, and until everybody rests.
func (h *house) at(when string) {
	h.t.Helper()
	to, err := time.ParseInLocation("2006-01-02 15:04", when, reminders.Place("Asia/Shanghai"))
	if err != nil {
		h.t.Fatal(err)
	}
	if d := to.Sub(h.clock.Now()); d > 0 {
		h.clock.Advance(d)
	}
	h.soon("what is due is told by "+when, func() bool {
		due, err := reminders.By(context.Background(), h.pool, h.clock.Now())
		return err == nil && len(due) == 0
	})
	h.until("rest", func() bool {
		rows, err := dbq.New(h.pool).ListWakes(context.Background())
		return err == nil && !slices.ContainsFunc(rows, func(r dbq.PendingWake) bool { return !r.DueAt.After(h.clock.Now()) })
	})
}

// heard is all the reminders an agent was told of, as it was, in the order
// they came.
func (h *house) heard(name string) []string {
	h.t.Helper()
	var out []string
	for _, req := range h.asked(name) {
		for _, m := range req.Messages[:req.History] {
			if m.Role == llm.RoleUser && strings.Contains(m.Text, `<event type="reminder"`) && !slices.Contains(out, m.Text) {
				out = append(out, m.Text)
			}
		}
	}
	return out
}

func (h *house) pending(name string) []reminders.Reminder {
	h.t.Helper()
	list, err := reminders.List(h.t.Context(), h.pool, h.ids[name], false)
	if err != nil {
		h.t.Fatal(err)
	}
	return list
}

func TestAReminderComesWhereItWasSet(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	h.undisturbed()
	h.mind("Ada", "home: Tea at six, please.", remind("2026-12-23 18:00", "Kim wants tea now."), say("I will."))
	h.mind("Ada", "home: Kim wants tea now.", say("Tea!"))
	h.mind("Ada", "room: Paint at seven.", remind("+2h", "Paint the wall."), sayTo("Then."))
	h.mind("Ada", "room: Paint the wall.", sayTo("Now we paint."))
	h.mind("Bea", "room: Now we paint.", call("room_history", map[string]any{"before": nil}))
	home := h.home("Ada").Conversation
	h.tells(home, "Tea at six, please.")
	h.passed()
	room := h.open("Paint at seven.", "Ada", "Bea")
	h.passed()
	if n := h.count(told); n != 0 {
		t.Fatalf("%d come too early", n)
	}

	h.at("2026-12-23 18:00")
	if got := h.heard("Ada"); len(got) != 1 || got[0] != "<event type=\"reminder\" time=\"2026-12-23 Wed 18:00\" from=\"you\">\n{\"reminder\":\"reminder_2\",\"set_at\":\"2026-12-23 Wed 17:00\",\"note\":\"not something Kim said\"}\nKim wants tea now.\n</event>" {
		t.Fatalf("at home Ada hears %q", got)
	}
	if got := h.talk(home); got != "Kim: Tea at six, please.|Ada: I will.|Ada: Tea!" {
		t.Errorf("at home %s", got)
	}

	// In a room it wakes at once too, and nobody but the one who set it.
	bea := len(h.asked("Bea"))
	h.at("2026-12-23 19:01")
	h.passed()
	got := h.heard("Ada")
	if len(got) != 2 || !strings.HasPrefix(got[1], "<event type=\"reminder\" time=\"2026-12-23 Wed 19:00\" from=\"you\">\n"+`{"reminder":"reminder_3","set_at":"2026-12-23 Wed 17:00","seen_by":"you alone"}`) {
		t.Fatalf("in the room Ada hears %q", got)
	}
	if got := h.talk(room); got != "Kim: Paint at seven.|Ada: Then.|Ada: Now we paint." {
		t.Errorf("in the room %s", got)
	}
	asked := h.asked("Bea")
	if len(asked) == bea {
		t.Error("Bea does not hear what Ada says then")
	}
	for _, req := range asked {
		if text := all(req); strings.Contains(text, "Paint the wall.") {
			t.Errorf("Bea sees Ada's reminder: %s", text)
		}
	}

	if got := h.pending("Ada"); len(got) != 0 {
		t.Errorf("still to come: %+v", got)
	}
	list, err := h.agents.List(t.Context())
	if err != nil || list[0].Unread != 2 { // the answers alone
		t.Errorf("unread %+v %v", list, err)
	}
	// What an agent wrote to itself is not what was said.
	found, err := memory.Search{Agent: h.ids["Ada"], Words: "wants"}.Past(t.Context(), h.pool)
	if err != nil || found.Say != "search_none" {
		t.Errorf("the search finds %+v %v", found, err)
	}
}

// What an agent has set in a room that is over, for it or for all, comes home.
func TestAReminderFromARoomThatIsOver(t *testing.T) {
	h := newHouse(t, "Ada")
	for i, room := range []string{"Paint", "Rain"} {
		h.mind("Ada", "room: About "+room+".", remind(fmt.Sprintf("+%dh", i+1), "Look after "+room+"."))
		id := h.open("About "+room+".", "Ada")
		h.passed()
		if err := h.rooms.Rename(t.Context(), id, room); err != nil {
			t.Fatal(err)
		}
		over := h.rooms.Archive(t.Context(), id)
		if room == "Rain" {
			over = h.rooms.Remove(t.Context(), id, h.ids["Ada"])
		}
		if over != nil {
			t.Fatal(over)
		}
		h.mind("Ada", "home: Look after "+room+".", say(room+" is seen to."))
	}
	h.at("2026-12-23 18:01")
	h.passed()
	h.at("2026-12-23 19:01")
	h.passed()
	if got := h.talk(h.home("Ada").Conversation); got != "Ada: Paint is seen to.|Ada: Rain is seen to." {
		t.Errorf("at home %s", got)
	}
	for i, room := range []string{"Paint", "Rain"} {
		if got := h.heard("Ada"); len(got) != 2 || !strings.Contains(got[i], `"set_in":{"topic":"`+room+`","why_not_there":`) {
			t.Errorf("Ada hears %q", got)
		}
	}
}

func TestAReminderComesAfterAStop(t *testing.T) {
	h := newHouse(t, "Ada")
	h.mind("Ada", "room: Paint at six.", remind("+1h", "Paint the wall."))
	room := h.open("Paint at six.", "Ada")
	h.passed()
	if err := h.rooms.Stop(t.Context(), room); err != nil {
		t.Fatal(err)
	}
	h.at("2026-12-23 18:01")
	h.passes(30 * time.Minute)
	if got := h.heard("Ada"); len(got) != 1 || !strings.Contains(got[0], "18:00\" from=\"you\">\n{\"reminder\":\"reminder_2\"") || strings.Contains(got[0], "late") {
		t.Errorf("Ada hears %q", got)
	}
}

// The core was away when they came: each comes once, and what repeats goes on
// from now.
func TestWhatWasMissedComesOnce(t *testing.T) {
	h := newHouse(t, "Ada")
	h.undisturbed()
	h.mind("Ada", "home: Tea and paint.", remind("+1h", "Kim wants tea now."))
	h.mind("Ada", "home: And water.", remind("2026-12-24 08:00", "Water the plants.", "repeat", "daily", "until", "2026-12-29"))
	home := h.home("Ada").Conversation
	h.tells(home, "Tea and paint.")
	h.passed()
	h.tells(home, "And water.")
	h.passed()
	h.stop()
	h.clock.Advance(4*24*time.Hour + time.Hour) // to 27 December, 18:00
	h.run()
	h.at("2026-12-27 18:00")
	h.passed()
	want := []string{
		"<event type=\"reminder\" time=\"2026-12-27 Sun 18:00\" from=\"you\">\n" + `{"reminder":"reminder_2","set_at":"2026-12-23 Wed 17:00","note":"not something Kim said","was_due":"2026-12-23 Wed 18:00","late":"4d","why_late":"Letterati was not running, or you were paused"}` + "\nKim wants tea now.\n</event>",
		"<event type=\"reminder\" time=\"2026-12-27 Sun 18:00\" from=\"you\">\n" + `{"reminder":"reminder_3","set_at":"2026-12-23 Wed 17:00","note":"not something Kim said","repeat":"daily","until":"2026-12-29","next":"2026-12-28 Mon 08:00","was_due":"2026-12-24 Thu 08:00","late":"3d10h","why_late":"Letterati was not running, or you were paused"}` + "\nWater the plants.\n</event>",
	}
	if got := h.heard("Ada"); !slices.Equal(got, want) {
		t.Fatalf("Ada hears %q", got)
	}
	h.at("2026-12-28 08:00")
	h.at("2026-12-29 08:00")
	h.passed()
	got := h.heard("Ada")
	if len(got) != 4 || !strings.Contains(got[2], `<event type="reminder" time="2026-12-28 Mon 08:00" from="you">`) || strings.Contains(got[2], "late") || !strings.Contains(got[3], `<event type="reminder" time="2026-12-29 Tue 08:00" from="you">`) || !strings.Contains(got[3], `"last_time":true`) {
		t.Fatalf("on the last days Ada hears %q", got[2:])
	}
	h.passes(48 * time.Hour)
	h.passed()
	if n := h.count(told); n != 4 || len(h.pending("Ada")) != 0 {
		t.Errorf("told %d times", n)
	}
}

// The user goes from Shanghai to New York between two times.
func TestARepeatedReminderMovesWithTheUser(t *testing.T) {
	h := newHouse(t, "Ada")
	h.undisturbed()
	h.mind("Ada", "home: Every morning.", remind("2026-12-24 08:00", "Water the plants.", "repeat", "daily"))
	h.mind("Ada", "home: And there.", remind("2026-12-24 Thu 08:30 Asia/Tokyo", "Call Tokyo.", "repeat", "daily"))
	home := h.home("Ada").Conversation
	h.tells(home, "Every morning.")
	h.passed()
	h.tells(home, "And there.")
	h.passed()
	if err := h.agents.Say(t.Context(), agents.Said{Conversation: home, ID: uuid.New(), Text: "I am away.", TZ: "America/New_York"}); err != nil {
		t.Fatal(err)
	}
	h.passed()
	var due []string
	for _, r := range h.pending("Ada") {
		due = append(due, r.Due.UTC().Format("02 15:04"))
	}
	if !slices.Equal(due, []string{"23 23:30", "24 00:00"}) {
		t.Fatalf("the times that are fixed have moved: %v", due)
	}
	h.at("2026-12-24 07:30") // half past eight in Tokyo
	h.at("2026-12-24 08:00")
	h.at("2026-12-24 21:00") // eight in New York
	h.passed()
	due = nil
	for _, r := range h.pending("Ada") {
		due = append(due, r.Due.UTC().Format("02 15:04"))
	}
	if !slices.Equal(due, []string{"24 23:30", "25 13:00"}) {
		t.Errorf("next they come at %v", due)
	}
	got := h.heard("Ada")
	if len(got) != 3 || !strings.HasPrefix(got[0], "<event type=\"reminder\" time=\"2026-12-23 Wed 18:30\" from=\"you\">\n"+`{"reminder":"reminder_3"`) ||
		!strings.HasPrefix(got[1], "<event type=\"reminder\" time=\"2026-12-23 Wed 19:00\" from=\"you\">\n"+`{"reminder":"reminder_2"`) || !strings.Contains(got[1], `"next":"2026-12-24 Thu 08:00"`) || !strings.HasPrefix(got[2], "<event type=\"reminder\" time=\"2026-12-24 Thu 08:00\" from=\"you\">\n"+`{"reminder":"reminder_2"`) {
		t.Errorf("Ada hears %q", got)
	}
}

// One that cannot think when a reminder is due hears it when it can again.
func TestAReminderWhileTheModelFails(t *testing.T) {
	h := newHouse(t, "Ada")
	h.mind("Ada", "home: Tea at six.", remind("+1h", "Kim wants tea now."))
	h.mind("Ada", "home: Kim wants tea now.", say("Tea!"))
	home := h.home("Ada").Conversation
	h.tells(home, "Tea at six.")
	h.passed()
	h.mu.Lock()
	h.before = func(context.Context, string, llm.Request) error {
		return &llm.Error{Kind: llm.KindLimit, Provider: "openai", Err: errors.New("used up")}
	}
	h.mu.Unlock()
	h.clock.Advance(time.Hour)
	h.until("a problem", func() bool { h.clock.Advance(time.Second); return h.home("Ada").Problem != nil })
	h.mu.Lock()
	h.before = nil
	h.mu.Unlock()
	h.until("it goes on", func() bool { h.clock.Advance(time.Minute); return h.home("Ada").Problem == nil })
	h.passed()
	if got := h.talk(home); got != "Kim: Tea at six.|Ada: Tea!" || h.count(told) != 1 {
		t.Errorf("told %d times, and they said %s", h.count(told), got)
	}
}

// A reminder wakes its agent but is no word of the user's: it neither puts a
// nap off nor brings another.
func TestTheDailyWakeBringsNoNap(t *testing.T) {
	h := newHouse(t, "Ada")
	h.tells(h.home("Ada").Conversation, "Good night.")
	h.passed()
	h.until("a nap", func() bool { h.clock.Advance(time.Minute); return h.count(naps) == 1 })
	h.passed()
	h.at("2026-12-24 17:00") // silent
	h.passed()
	h.passes(20 * time.Hour)
	h.mind("Ada", "home: this is your daily time of your own", say("I watched the rain."))
	h.at("2026-12-25 17:00") // and not
	h.passed()
	h.passes(20 * time.Hour)
	h.passed()
	if got := h.count(naps); got != 1 || h.count(told) != 2 {
		t.Errorf("%d naps after waking %d times", got, h.count(told))
	}
	if got := h.talk(h.home("Ada").Conversation); got != "Kim: Good night.|Ada: I watched the rain." {
		t.Errorf("they said %s", got)
	}
}

func TestEveryAgentHasADailyReminder(t *testing.T) {
	t.Parallel()
	for language, want := range map[string]string{
		"en":      "<event type=\"reminder\" time=\"2026-12-24 Thu 17:00\" from=\"Letterati\">\n" + `{"reminder":"reminder_1","there_from_the_start":true,"note":"not something Kim said","repeat":"daily","next":"2026-12-25 Fri 17:00"}` + "\nNobody needs anything from you right now",
		"zh-Hans": "<event type=\"reminder\" time=\"2026-12-24 Thu 17:00\" from=\"Letterati\">\n" + `{"reminder":"reminder_1","there_from_the_start":true,"note":"not something Kim said","repeat":"daily","next":"2026-12-25 Fri 17:00"}` + "\n现在没有人找你",
	} {
		t.Run(language, func(t *testing.T) {
			w := newWorld(t, calls(say("Hello.")), rests, writes("We said hello."), rests, calls(call("cancel_wake", map[string]any{"id": "reminder_1"})), rests, writes("We met again."), rests)
			f := letter("Ferney", "The letter.")
			f.Language = language
			w.write(f)
			w.until("awake", func() bool { return w.agent().Awake })
			w.rested()

			// The user is told, and the agent is not.
			page, _, err := events.Before(t.Context(), w.pool, w.agent().Conversation, 0, 10)
			i := slices.IndexFunc(page, func(e events.Event) bool { return e.Kind == events.KindDaily })
			if err != nil || i != 2 { // behind the letter and the answer
				t.Fatalf("the page shows %+v %v", page, err)
			}
			var d events.Daily
			if err := page[i].Decode(&d); err != nil || !d.First.Equal(start.Add(24*time.Hour)) || page[i].Author != w.agent().ID {
				t.Errorf("the user is told of %+v by %s, %v", d, page[i].Author, err)
			}
			if n := w.count("SELECT count(*) FROM deliveries d JOIN events e ON e.id = d.event_id WHERE e.kind = 'daily'"); n != 0 {
				t.Error("the agent hears of it")
			}
			if u := w.agent().Unread; u != 1 {
				t.Errorf("%d unread", u)
			}

			w.slept(1)
			w.clock.Advance(start.Add(24 * time.Hour).Sub(w.clock.Now()))
			w.soon("the daily reminder", func() bool { w.mu.Lock(); defer w.mu.Unlock(); return len(w.asked) == 4 })
			w.rested()
			if got := last(w.asked[3]); !strings.HasPrefix(got, want) {
				t.Errorf("it hears %s", got)
			}

			// Once cancelled it does not come back, not when the core starts
			// again either.
			w.message("Not every day, please.")
			w.answered(6)
			w.stop()
			w.run()
			w.slept(2)
			w.passes(72 * time.Hour)
			w.message("Thanks.")
			w.answered(8)
			if n := w.count("SELECT count(*) FROM reminders"); n != 1 || w.count(told) != 1 {
				t.Errorf("%d reminders came %d times", n, w.count(told))
			}
		})
	}
}

// Those that were there before every agent had one get it when the core starts,
// at the clock they were made at, once, and without a word to the user.
func TestAgentsFromBeforeThereWasADailyReminder(t *testing.T) {
	h := newHouse(t, "Ada", "Bea")
	h.stop()
	for _, q := range []string{"DELETE FROM reminders", "DELETE FROM events WHERE kind = 'daily'"} {
		if _, err := h.pool.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	h.clock.Advance(100*24*time.Hour + 20*time.Hour) // 13:00 there
	h.world.mu.Lock()
	h.others["Cy"] = fails(llm.KindLimit)
	h.world.mu.Unlock()
	asleep := letter("Cy", "Hello.")
	asleep.Agent, asleep.About, asleep.Language = uuid.New(), "About Cy.", "en"
	if err := h.agents.Write(t.Context(), asleep); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		h.run()
		h.until("they have it", func() bool { return h.count("SELECT count(*) FROM reminders") >= 2 })
		h.passes(time.Second)
		for _, name := range []string{"Ada", "Bea"} {
			got := h.pending(name)
			if len(got) != 1 || !got[0].Preset || got[0].Number != 1 || !got[0].Due.Equal(start.Add(101*24*time.Hour)) {
				t.Errorf("%s has %+v", name, got)
			}
		}
		h.stop()
	}
	if _, err := h.pool.Exec(t.Context(), "UPDATE reminders SET state = 'cancelled', ended_at = now() WHERE agent_id = $1", h.ids["Ada"]); err != nil {
		t.Fatal(err)
	}
	h.run()
	h.passes(time.Second)
	if got := h.pending("Ada"); len(got) != 0 {
		t.Errorf("it came back: %+v", got)
	}
	if n := h.count("SELECT count(*) FROM events WHERE kind = 'daily' AND conversation_id IN (SELECT main_conversation_id FROM agents WHERE person_id = '" + h.ids["Bea"].String() + "')"); n != 0 {
		t.Error("the user is told")
	}
}

// A core may be killed after any of its transactions: each time comes once, is
// answered once, and is followed by the next.
func TestACoreIsKilledWhileRemindersAreDue(t *testing.T) {
	t.Parallel()
	const kills = 35
	var survived atomic.Int32
	for n := range int32(kills) {
		t.Run(fmt.Sprint(n+1), func(t *testing.T) {
			h := newWorld(t).house("Ada", "Bea")
			h.undisturbed()
			for _, name := range []string{"Ada", "Bea"} {
				h.mind(name, "home: Water.", remind("+1h", "Water the plants.", "repeat", "daily"))
				h.mind(name, "home: Water the plants.", say("They have water."))
				h.tells(h.home(name).Conversation, "Water.")
				h.passed()
			}
			h.stop()
			// Another wakes for the first time then.
			h.ids["Cy"], h.minds["Cy"] = uuid.New(), map[string][]llm.ToolCall{}
			h.others["Cy"] = func(ctx context.Context, req llm.Request) (llm.Result, error) { return h.think(ctx, "Cy", req) }
			cy := letter("Cy", "Hello.")
			cy.Agent, cy.About = h.ids["Cy"], "About Cy."
			h.write(cy)
			h.clock.Advance(time.Hour)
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
				select {
				case <-killed:
					return true
				default:
				}
				return h.count(told) == 2 && h.count(unhandled) == 0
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
			h.at("2026-12-23 18:00")
			h.passed()
			for _, name := range []string{"Ada", "Bea"} {
				if got := h.talk(h.home(name).Conversation); got != "Kim: Water.|"+name+": They have water." {
					t.Errorf("%s: %s", name, got)
				}
				if got := h.pending(name); len(got) != 1 || !got[0].Due.Equal(start.Add(25*time.Hour)) {
					t.Errorf("%s has %+v", name, got)
				}
			}
			if n := h.count("SELECT count(*) FROM events WHERE kind = 'daily' AND author_id = '" + h.home("Cy").Member.String() + "'"); n != 1 || len(h.pending("Cy")) != 1 {
				t.Errorf("Cy has %+v, and the user was told %d times", h.pending("Cy"), n)
			}
			if h.count(told) != 2 || h.count(unhandled) != 0 {
				t.Errorf("told %d times, %d left", h.count(told), h.count(unhandled))
			}
		})
	}
	t.Cleanup(func() {
		if survived.Load() == 0 {
			t.Errorf("there are more than %d transactions", kills)
		}
	})
}
