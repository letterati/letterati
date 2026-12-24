package wake_test

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/rooms"
)

func (m *messaging) tx(fn func(tx pgx.Tx) error) {
	m.t.Helper()
	if err := pgx.BeginFunc(m.t.Context(), m.pool, fn); err != nil {
		m.t.Fatal(err)
	}
	m.bell.Ring()
}

// Whatever an agent wakes for, what it says goes where the user is.
func TestWhereItGoesForEachReasonToWake(t *testing.T) {
	const words = "Here I am."
	due := func(preset bool) func(m *messaging) {
		return func(m *messaging) {
			m.tx(func(tx pgx.Tx) error {
				return rooms.Reminded(m.t.Context(), tx, m.home("Ada").Member, events.Reminder{Number: 7, Text: "The reason.", Preset: preset, SetAt: start}, m.clock.Now(), m.clock.Now())
			})
		}
	}
	for name, c := range map[string]struct {
		heard  string
		happen func(m *messaging)
		// there says that the user spoke on the platform.
		there bool
	}{
		"a message on the platform": {"The reason.", func(m *messaging) { m.carrier.Write("Ada", incoming("1", "The reason.")) }, true},
		"a message on the web":      {"The reason.", func(m *messaging) { m.tells(m.home("Ada").Conversation, "The reason.") }, false},
		"a reminder":                {"The reason.", due(false), false},
		"the daily wake":            {"The reason.", due(true), false},
		"the end of a command": {"make reason", func(m *messaging) {
			m.tx(func(tx pgx.Tx) error {
				return rooms.Ended(m.t.Context(), tx, m.home("Ada").Member, events.Command{ID: "abcdefgh", Space: "Laptop", Command: "make reason", State: "exited"}, false, m.clock.Now(), m.clock.Now())
			})
		}, false},
		"a passage from a room": {"The reason.", func(m *messaging) {
			m.mind("Ada", "room: Go home.", call("pass_on", map[string]any{"text": "The reason."}))
			m.open("Go home.", "Ada", "Bea")
		}, false},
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
				want, told := "", "Said, on the web only, since Kim is there now. Do not"
				switch {
				case c.there:
					want, told = words, "Said. It is being sent to Kim on Carrier, and stands on the web as well. Do not"
				case !present:
					want, told = words, "Said. Since Kim is not at the web now, it is being sent to Carrier too. Do not"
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

// The user asks on the web and leaves before the answer is there.
func TestTheUserLeavesBeforeTheAnswer(t *testing.T) {
	m := newMessaging(t, "Ada")
	m.connect("Ada", "carrier", &there)
	m.mind("Ada", "home: How long?", say("An hour."))
	m.mind("Ada", "home: And then?", say("Then it is done."))
	m.present()
	m.before = func(_ context.Context, _ string, req llm.Request) error {
		if strings.HasSuffix(last(req), "How long?") {
			m.clock.Advance(time.Minute) // the page is gone, and nobody said so
		}
		return nil
	}
	m.tells(m.home("Ada").Conversation, "How long?")
	m.passed()
	m.until("it is sent", func() bool { return sent(m.carrier.Sent("Ada")) == "An hour." })
	// Back again, they are answered here.
	m.before = func(context.Context, string, llm.Request) error { m.present(); return nil }
	m.tells(m.home("Ada").Conversation, "And then?")
	m.passed()
	if got := sent(m.carrier.Sent("Ada")); got != "An hour." {
		t.Errorf("sent %s", got)
	}
}

// Right after a start nobody has reported yet, and the core does not take that
// for an empty house.
func TestACoreThatJustStartedWaitsForThePages(t *testing.T) {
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
				return strings.Contains(m.talk(m.home(name).Conversation), "|"+name+": ")
			}
			m.tells(m.home("Bea").Conversation, "Hello.")
			m.tells(m.home("Ada").Conversation, "Hello.")
			m.until("they wake", func() bool {
				if m.clock.Now().Sub(began) < 5*time.Second {
					m.clock.Advance(100 * time.Millisecond)
				}
				return len(m.asked("Ada")) > 0 && strings.HasSuffix(last(m.asked("Ada")[len(m.asked("Ada"))-1]), "Hello.") && said("Bea")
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

// Where words go is decided once, with the words. A core that is killed at any
// moment, and the user coming back before the next one runs, change nothing about
// what was said already.
func TestACoreIsKilledBetweenDecidingAndSending(t *testing.T) {
	const kills = 24
	var survived, came atomic.Int32
	for n := range int32(kills) {
		t.Run(fmt.Sprint(n+1), func(t *testing.T) {
			m := newMessaging(t, "Ada")
			m.connect("Ada", "carrier", &there)
			m.stop()
			m.mind("Ada", "home: Hello.", say("Hello yourself."))
			m.tells(m.home("Ada").Conversation, "Hello.")
			c := &cutter{}
			c.left.Store(n + 1)
			cfg := m.pool.Config()
			cfg.ConnConfig.Tracer = c
			core, err := pgxpool.NewWithConfig(context.Background(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			const outgoing = "SELECT count(*) FROM im_outgoing"
			done := func() bool {
				return m.count(outgoing+" WHERE state IN ('waiting', 'sending')") == 0 && m.count("SELECT count(*) FROM wakes") == 0
			}
			m.core = core
			m.run()
			m.until("the end, or a kill", func() bool { m.clock.Advance(100 * time.Millisecond); return c.gone.Load() || done() })
			if !c.gone.Load() {
				survived.Add(1)
			}
			m.dies()
			core.Close()
			decided := m.count(outgoing)
			m.core = nil
			m.atTheWeb.Store(true)
			m.run()
			m.present()
			m.until("all is done", func() bool { m.clock.Advance(100 * time.Millisecond); return done() })
			if got := m.talk(m.home("Ada").Conversation); got != "Kim: Hello.|Ada: Hello yourself." {
				t.Errorf("they said %s", got)
			}
			if got := m.count(outgoing); got != decided {
				t.Errorf("%d to be sent before, %d after", decided, got)
			}
			if got := len(m.carrier.Sent("Ada")); got != decided {
				t.Errorf("sent %d times, not %d", got, decided)
			}
			if decided == 0 {
				came.Add(1)
			}
		})
	}
	t.Cleanup(func() {
		if survived.Load() == 0 || came.Load() == 0 || came.Load() == kills {
			t.Errorf("%d survived, and %d were killed before it was said", survived.Load(), came.Load())
		}
	})
}

// What an agent says while the user is away is sent though they come back before
// that.
func TestNothingIsRecalled(t *testing.T) {
	m := newMessaging(t, "Ada")
	m.connect("Ada", "carrier", &there)
	m.carrier.Answer(im.Answer{Outcome: im.NotNow})
	m.mind("Ada", "home: Hello.", say("Hello yourself."))
	m.tells(m.home("Ada").Conversation, "Hello.")
	m.until("a try", func() bool { m.clock.Advance(100 * time.Millisecond); return m.carrier.Tried() == 1 })
	m.until("it is sent", func() bool {
		m.present()
		m.clock.Advance(time.Second)
		return sent(m.carrier.Sent("Ada")) == "Hello yourself."
	})
}
