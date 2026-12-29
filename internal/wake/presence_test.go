package wake_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/rooms"
)

func (m *messaging) tx(fn func(tx pgx.Tx) error) {
	m.t.Helper()
	if err := pgx.BeginFunc(m.t.Context(), m.pool, fn); err != nil {
		m.t.Fatal(err)
	}
	m.bell.Ring()
}

// reminds has a reminder of an agent come due. Nothing that the user said is behind it.
func (m *messaging) reminds(name, text string, preset bool) {
	m.t.Helper()
	m.tx(func(tx pgx.Tx) error {
		return rooms.Reminded(m.t.Context(), tx, m.home(name).Member, events.Reminder{Number: 7, Text: text, Preset: preset, SetAt: start}, m.clock.Now(), m.clock.Now())
	})
}

// What the user said is answered where they said it, and only there. Whatever else an
// agent wakes for, what it says goes where the user is.
func TestWhereItGoesForEachReasonToWake(t *testing.T) {
	t.Parallel()
	const words = "Here I am."
	due := func(preset bool) func(m *messaging) {
		return func(m *messaging) { m.reminds("Ada", "The reason.", preset) }
	}
	for name, c := range map[string]struct {
		heard  string
		happen func(m *messaging)
		// there says that the user spoke on the platform, and web that they did on the web.
		there, web bool
	}{
		"a message on the platform": {"The reason.", func(m *messaging) { m.carrier.Write("Ada", incoming("1", "The reason.")) }, true, false},
		"a message on the web":      {"The reason.", func(m *messaging) { m.tells(m.home("Ada").Conversation, "The reason.") }, false, true},
		"a reminder":                {"The reason.", due(false), false, false},
		"the daily wake":            {"The reason.", due(true), false, false},
		"the end of a command": {"make reason", func(m *messaging) {
			m.tx(func(tx pgx.Tx) error {
				return rooms.Ended(m.t.Context(), tx, m.home("Ada").Member, events.Command{ID: "abcdefgh", Space: "Laptop", Command: "make reason", State: "exited"}, false, m.clock.Now(), m.clock.Now())
			})
		}, false, false},
		"a passage from a room": {"The reason.", func(m *messaging) {
			m.mind("Ada", "room: Go home.", call("pass_on", map[string]any{"text": "The reason."}))
			m.open("Go home.", "Ada", "Bea")
		}, false, false},
	} {
		for _, present := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, present %v", name, present), func(t *testing.T) {
				m := newMessaging(t, "Ada", "Bea")
				m.connect("Ada", "carrier", &there)
				m.mind("Ada", "home: "+c.heard, say(words))
				m.atTheWeb.Store(present)
				c.happen(m)
				m.until("she says it", func() bool {
					m.clock.Advance(100 * time.Millisecond)
					return m.count("SELECT count(*) FROM events WHERE payload->>'text' = '"+words+"'") == 1
				})
				m.passed()
				m.until("all is sent", func() bool { return m.count("SELECT count(*) FROM im_outgoing WHERE state <> 'sent'") == 0 })
				want, told := "", "Said, on the web only, since Kim is there now. It is message_"
				switch {
				case c.there:
					want, told = words, "Said. It is being sent to Kim on Carrier, and stands on the web as well. It is message_"
				case c.web:
					told = "Said, on the web only, since that is where Kim wrote to you. It is message_"
				case !present:
					want, told = words, "Said. Since Kim is not at the web now, it is being sent to Carrier too. It is message_"
				}
				if got := sent(m.carrier.Sent("Ada")); got != want {
					t.Errorf("sent %q", got)
				}
				if got := last(m.asked("Ada")[len(m.asked("Ada"))-1]); !strings.HasPrefix(got, told) {
					t.Errorf("told %q", got)
				}
			})
		}
	}
}

// Right after a start nobody has reported yet, and the core does not take that
// for an empty house.
func TestACoreThatJustStartedWaitsForThePages(t *testing.T) {
	t.Parallel()
	for _, present := range []bool{true, false} {
		t.Run(fmt.Sprint(present), func(t *testing.T) {
			m := newMessaging(t, "Ada", "Bea")
			m.connect("Ada", "carrier", &there)
			m.mind("Ada", "home: Hello.", say("Hello yourself."))
			m.mind("Bea", "home: Hello.", say("I am Bea."))
			m.stop()
			m.run()
			began := m.clock.Now()
			said := func(name string) bool {
				return strings.Contains(m.talk(m.home(name).Conversation), name+": ")
			}
			m.reminds("Bea", "Hello.", false)
			m.reminds("Ada", "Hello.", false)
			m.until("they wake", func() bool {
				if m.clock.Now().Sub(began) < 5*time.Second {
					m.clock.Advance(100 * time.Millisecond)
				}
				return len(m.asked("Ada")) > 0 && strings.Contains(last(m.asked("Ada")[len(m.asked("Ada"))-1]), "Hello.") && said("Bea")
			})
			// Bea has nowhere else to say it, and does not wait.
			time.Sleep(50 * time.Millisecond)
			if said("Ada") {
				t.Fatal("she did not wait")
			}
			want := "Hello yourself."
			if present {
				want = ""
				m.present()
				m.until("she says it", func() bool { return said("Ada") })
			}
			m.passed()
			m.until("all is sent", func() bool { return m.count("SELECT count(*) FROM im_outgoing WHERE state <> 'sent'") == 0 })
			if got := sent(m.carrier.Sent("Ada")); got != want {
				t.Errorf("sent %q", got)
			}
			if got := m.clock.Now().Sub(began); present && got > 10*time.Second {
				t.Errorf("it took %s", got)
			}
		})
	}
}

// What an agent says while the user is away is sent though they come back before
// that.
func TestNothingIsRecalled(t *testing.T) {
	m := newMessaging(t, "Ada")
	m.connect("Ada", "carrier", &there)
	m.carrier.Answer(im.Answer{Outcome: im.NotNow})
	m.mind("Ada", "home: Hello.", say("Hello yourself."))
	m.reminds("Ada", "Hello.", false)
	m.until("a try", func() bool { m.clock.Advance(100 * time.Millisecond); return m.carrier.Tried() == 1 })
	m.until("it is sent", func() bool {
		m.present()
		m.clock.Advance(time.Second)
		return sent(m.carrier.Sent("Ada")) == "Hello yourself."
	})
}
