package wake_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/wake"
)

// Whoever speaks while an agent waits for a picture is answered first. What was to come after
// the picture does not begin, the picture is drawn once, and how that went is told once, also
// when the core is killed in the meantime.
func TestWhoeverSpeaksDoesNotWaitForAPicture(t *testing.T) {
	w := newWorkshop(t, "Ada")
	home := w.home("Ada").Conversation
	reached, held := make(chan string, 9), make(chan struct{})
	asked := w.paints(func(r *http.Request, what string) {
		reached <- what
		select {
		case <-held:
		case <-r.Context().Done():
		}
	})
	w.hasty()
	begins := func(text, file string) {
		w.mind("Ada", "home: "+text, draw(file, "drive:/"+file+".png", nil), draw("more", "drive:/more.png", nil), say("Here they are."))
		w.tells(home, text)
		w.until("a model draws", func() bool { w.clock.Advance(100 * time.Millisecond); return len(reached) == 1 })
		<-reached
	}
	told := func(what string) int { return strings.Count(all(latest(w.asked("Ada"))), what) }

	begins("Draw.", "cat")
	w.mind("Ada", "home: So?", say("On it."))
	w.tells(home, "So?")
	w.passed()
	ada := latest(w.asked("Ada"))
	if got := results(ada, "draw_picture"); len(got) != 2 || !strings.HasPrefix(got[0], `{"state":"running","process":"process_`) || !strings.HasPrefix(got[1], `{"error":"not_started"`) {
		t.Errorf("of the pictures she is told %s", got)
	}
	if got := w.talk(home); got != "Kim: Draw.|Kim: So?|Ada: On it." {
		t.Errorf("they said %s", got)
	}
	// Nobody could stop what no page shows.
	member := w.home("Ada").Member
	if now := w.runner.Work(member); now.Since.IsZero() || now.Doing != wake.Drawing {
		t.Errorf("while she rests the user sees %+v", now)
	}
	held <- struct{}{}
	w.alone()
	w.until("the user sees nothing any more", func() bool { return w.runner.Work(member) == wake.Work{} })
	if got := latest(w.asked("Ada")); told(`type="call_ended"`) != 1 || told(`"ok":true,"path":"drive:/cat.png"`) != 1 || len(pictures(t, got)) != 1 {
		t.Errorf("she is told %s, and sees %d pictures", all(got), len(pictures(t, got)))
	}

	begins("Once more.", "dog")
	w.mind("Ada", "home: And?", say("Soon."))
	w.tells(home, "And?")
	w.passed()
	w.stop() // with that one in the background
	w.run()
	w.alone()
	if got := all(latest(w.asked("Ada"))); told(`type="call_ended"`) != 2 || told(`"error":"interrupted","drawn":"unknown","cost":"unknown"`) != 1 {
		t.Errorf("she is told %s", got)
	}
	if got := strings.Join(asked(), "|"); got != "cat|dog" {
		t.Errorf("models were asked for %s", got)
	}
}

// Another agent does not call one away from its work, as it would all the time where they talk
// with each other.
func TestAnotherAgentWaitsForAPicture(t *testing.T) {
	w := newWorkshop(t, "Ada", "Bea")
	reached, held := make(chan string, 9), make(chan struct{})
	w.paints(func(_ *http.Request, what string) { reached <- what; <-held })
	w.hasty()
	w.mind("Ada", "room: Draw.", draw("cat", "drive:/cat.png", nil))
	w.mind("Bea", "room: Cheer.", sayTo("You can do it!", "Ada"))
	room := w.open("Draw.", "Ada")
	w.until("a model draws", func() bool { w.clock.Advance(100 * time.Millisecond); return len(reached) == 1 })
	if err := w.rooms.Invite(t.Context(), room, w.ids["Bea"]); err != nil {
		t.Fatal(err)
	}
	w.tells(room, "Cheer.", "Bea")
	w.until("she cheers", func() bool {
		w.clock.Advance(100 * time.Millisecond)
		return strings.HasSuffix(w.talk(room), "Bea: You can do it!")
	})
	for range 600 {
		w.clock.Advance(100 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	close(held)
	w.passed()
	if got := results(latest(w.asked("Ada")), "draw_picture"); len(got) != 1 || !strings.HasPrefix(got[0], `{"ok":true,`) {
		t.Errorf("she is told %s", got)
	}
}

// What an agent was about to say aloud is taken back when somebody speaks before it is heard,
// but only once: whoever keeps talking would never hear a word from it.
func TestWordsAreTakenBackOnce(t *testing.T) {
	s, h := speaks(t), newHouse(t, "Ada")
	h.speaks = true
	m := h.messaging()
	m.voices(s, "Ada", "warm")
	s.held = make(chan struct{})
	m.hasty()
	home := m.home("Ada").Conversation
	hears := func(text string) {
		m.tells(home, text)
		m.until("she speaks", func() bool { m.clock.Advance(100 * time.Millisecond); return len(s.begun) > 0 })
		<-s.begun
	}
	m.mind("Ada", "home: Speak.", aloud("Here I am."))
	m.mind("Ada", "home: Louder.", aloud("HERE I AM."))
	hears("Speak.")
	hears("Louder.")
	if got := results(latest(m.asked("Ada")), "say"); len(got) != 1 || !strings.HasPrefix(got[0], `{"error":"said_meanwhile","sent":false`) {
		t.Errorf("she is told %s", got)
	}
	m.tells(home, "Well?")
	for range 100 {
		m.clock.Advance(100 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	close(s.held)
	m.passed()
	if got := m.talk(home); got != "Kim: Speak.|Kim: Louder.|Kim: Well?|Ada: HERE I AM." {
		t.Errorf("they said %s", got)
	}
}
