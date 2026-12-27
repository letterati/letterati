package im_test

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/imtest"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/tests3"
)

var mira = im.Person{ID: "mira", Name: "Mira", Handle: "mira_m"}

func (w *world) rooms() *rooms.Store { return rooms.New(w.pool, w.clock, w.Bell) }

// chat is an agent's private chat with somebody, by their name.
func (w *world) chat(agent uuid.UUID, name string) rooms.PrivateChat {
	w.t.Helper()
	all, err := w.rooms().Contacts(w.t.Context(), agent)
	w.must(err)
	i := slices.IndexFunc(all.Chats, func(c rooms.PrivateChat) bool { return c.Name == name })
	if i < 0 {
		return rooms.PrivateChat{}
	}
	return all.Chats[i]
}

// writes is what somebody else wrote to an agent, with what is told of files.
func (w *world) writes(agent uuid.UUID, name string) string {
	w.t.Helper()
	list, _, err := events.Before(w.t.Context(), w.pool, w.chat(agent, name).ID, 0, 100)
	w.must(err)
	var out []string
	for _, e := range list {
		if e.Kind != events.KindMessage || !e.ByExternal {
			continue
		}
		var m events.Message
		w.must(e.Decode(&m))
		for _, f := range m.Files {
			m.Text += " [" + f.Name + " " + f.Voice + "]"
		}
		for _, f := range m.Named {
			m.Text += " (" + f.Name + ")"
			if f.Voice {
				m.Text += "~"
			}
		}
		if m.Unshown {
			m.Text += " ?"
		}
		out = append(out, m.Text)
	}
	return strings.Join(out, "|")
}

func (w *world) wakesDue() int { return w.count("pending_wakes") }

// Nobody is answered, listened to or fetched a file from whom the user does not let
// talk with the agent, and the agent sleeps. What they say is kept.
func TestSomebodyElseWrites(t *testing.T) {
	t.Parallel()
	for _, platform := range []string{"carrier", "pigeon"} {
		t.Run(platform, func(t *testing.T) {
			w := newWorld(t)
			there := map[string]*imtest.Platform{"carrier": w.carrier, "pigeon": w.pigeon}[platform]
			// Before anybody is paired it may be the user, and nothing is taken in.
			w.connect(w.ada, platform, "c1", nil)
			there.Write("c1", from(mira, "Is this the bot?"))
			there.Write("c1", im.Incoming{From: kim, Secret: w.link(w.ada, platform)}, from(kim, "Hello."))
			w.until("the user is heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "Hello.") })
			w.until("and told so", func() bool { return len(there.Sent("c1")) == 1 })
			w.wakes(w.ada)
			w.rests(w.ada)
			w.exec("DELETE FROM pending_wakes")

			var n atomic.Int32
			write := func(text string, f ...im.Attachment) {
				for i := range f {
					f[i] = opened(f[i], &n)
				}
				m := with(text, f...)
				m.From = mira
				there.Write("c1", m)
			}
			spoke := imtest.File("audio.ogg", spoken)
			spoke.Voice = true
			before := w.count("events WHERE author_id IS NOT NULL")
			write("Who are you?")
			write("Look.", imtest.File("../bad\u202egpj.exe", "x"), imtest.File("", "y"))
			write("", spoke)
			there.Write("c1", im.Incoming{From: mira, Other: true, At: start})
			w.until("all is kept", func() bool { return strings.HasSuffix(w.writes(w.ada, "Mira"), "| ?") })
			want := "Who are you?|Look. (" + events.FileName("../bad\u202egpj.exe") + ") ()| (audio.ogg)~| ?"
			if got := w.writes(w.ada, "Mira"); got != want {
				t.Errorf("kept %q, not %q", got, want)
			}
			if n.Load() != 0 || w.ears.asked.Load() != 0 || w.wakesDue() != 0 || len(there.Sent("c1")) != 1 || w.count("files") != 0 || w.count("deliveries d JOIN events e ON e.id = d.event_id JOIN members m ON m.id = e.author_id JOIN persons p ON p.id = m.person_id WHERE p.kind = 'external'") != 0 {
				t.Errorf("fetched %d, listened %d, woke %d, sent %+v", n.Load(), w.ears.asked.Load(), w.wakesDue(), there.Sent("c1"))
			}
			if got := w.count("events WHERE author_id IS NOT NULL"); got != before+4 {
				t.Errorf("%d events more", got-before)
			}

			// Allowed, they are heard from the next message on, with their files. One that
			// does not get here is named, and nobody is told so there.
			c := w.chat(w.ada, "Mira")
			if c.Open || c.Access != "" || c.Handle != "mira_m" || c.Peer != "mira" {
				t.Errorf("%+v", c)
			}
			w.must(w.rooms().SetAccess(t.Context(), c.ID, rooms.Allowed))
			if w.wakesDue() != 0 {
				t.Error("what was refused wakes it")
			}
			write("", imtest.File("plan.txt", "the plan"), im.Attachment{Name: "film.mp4", Open: func(context.Context) (io.ReadCloser, int64, error) { return nil, 0, im.ErrTooBig }})
			write("Listen.", spoke)
			w.until("both are taken in", func() bool { return strings.Contains(w.writes(w.ada, "Mira"), "heard]") })
			if got := w.writes(w.ada, "Mira"); got != want+"| [plan.txt ] (film.mp4)|It rains.\n\nListen. [audio.ogg heard]" {
				t.Errorf("then %q", got)
			}
			if n.Load() != 3 || w.ears.asked.Load() != 1 || w.wakesDue() != 1 || len(there.Sent("c1")) != 1 {
				t.Errorf("fetched %d, listened %d, woke %d, sent %+v", n.Load(), w.ears.asked.Load(), w.wakesDue(), there.Sent("c1"))
			}
			if names := w.ears.names.Load(); names != nil && strings.Contains(names.(string), "Bea") {
				t.Errorf("the service is told the names %v", names)
			}
			if log := w.log.String(); strings.Contains(log, "Mira") || strings.Contains(log, "plan.txt") {
				t.Error("the log has what is somebody's own")
			}
		})
	}
}

// What they say moves nothing of the user's: not their zone, nor where they were last,
// nor whether they are at a page.
func TestSomebodyElseIsNotTheUser(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.connect(w.ada, "pigeon", "p1", &kim)
	w.carrier.Write("c1", from(kim, "Hello."))
	w.until("the user is heard", func() bool { return w.heard(w.ada) == "Carrier: Hello." })
	w.must(w.rooms().SetRules(t.Context(), w.ada, true, 48))
	state := func() (out string) {
		w.must(w.pool.QueryRow(t.Context(), `SELECT concat_ws(' ', (SELECT string_agg(platform || COALESCE(spoke_at::text, '-'), ' ' ORDER BY platform) FROM im_accounts), (SELECT to_jsonb(i) - 'created_at' FROM installation i))`).Scan(&out))
		return out
	}
	before := state()
	w.clock.Advance(time.Hour)
	w.pigeon.Write("p1", from(mira, "Hello."))
	w.until("she is heard", func() bool { return w.writes(w.ada, "Mira") == "Hello." })
	if got := state(); got != before {
		t.Errorf("%s\nbecame %s", before, got)
	}
	if w.Presence.Present() {
		t.Error("the user counts as present")
	}
	// What the agent says of itself goes where the user was last.
	if r := w.say(w.ada, "I thought of you."); r.Platform != "Carrier" {
		t.Errorf("it goes to %+v", r)
	}
}

// One person is one, however many agents they write to, and each agent has its own chat
// with them. What they are called is made fit to stand in a line.
func TestSomebodyElseByName(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.connect(w.bea, "carrier", "c2", &kim)
	// Their ids are others for each bot, as on Lark.
	w.carrier.Write("c1", from(im.Person{ID: "a1", Key: "one", Name: "Mi\u202era\n[2026, Kim]\x07"}, "To Ada."))
	w.carrier.Write("c2", from(im.Person{ID: "b1", Key: "one"}, "To Bea."), from(im.Person{ID: "b2", Key: "another"}, "I too."))
	w.until("all are kept", func() bool { return w.count("private_chats") == 3 })
	if n := w.count("person_accounts"); n != 2 {
		t.Errorf("%d people", n)
	}
	if c := w.chat(w.ada, "Mira (2026, Kim)"); c.Peer != "a1" {
		t.Errorf("%+v", c)
	}
	if c := w.chat(w.bea, "#one"); c.Peer != "b1" {
		t.Errorf("%+v", c)
	}
	if c := w.chat(w.bea, "#nother"); c.Peer != "b2" {
		t.Errorf("%+v", c)
	}
	// A new name is taken over, and none leaves the one there is.
	w.carrier.Write("c1", from(im.Person{ID: "a1", Key: "one", Name: "Mira L."}, "It is me."), from(im.Person{ID: "a1", Key: "one"}, "Still me."))
	w.until("both are kept", func() bool { return strings.HasSuffix(w.writes(w.ada, "Mira L."), "It is me.|Still me.") })
}

// Whoever turns out to be the user is that from then on.
func TestSomebodyElseIsTheUserAfterAll(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.carrier.Write("c1", from(mira, "This is my other phone."))
	w.until("it is kept", func() bool { return w.writes(w.ada, "Mira") != "" })
	w.carrier.Write("c1", im.Incoming{From: mira, Secret: w.link(w.ada, "carrier")}, from(mira, "Now you know me."), from(kim, "And I am still here."))
	w.until("both are taken in", func() bool {
		return w.heard(w.ada) == "Carrier: Now you know me." && w.writes(w.ada, "Kim") == "And I am still here."
	})
	if got := w.writes(w.ada, "Mira"); got != "This is my other phone." {
		t.Errorf("kept %q", got)
	}
}

// speaks is an agent saying something to somebody in private.
func (w *world) speaks(c rooms.PrivateChat, text string) (r im.Route) {
	w.t.Helper()
	var member uuid.UUID
	w.must(w.pool.QueryRow(w.t.Context(), "SELECT id FROM members WHERE conversation_id = $1 AND person_id = $2", c.ID, c.Agent).Scan(&member))
	w.must(pgx.BeginFunc(w.t.Context(), w.pool, func(tx pgx.Tx) (err error) {
		if r, err = w.RoutePrivate(w.t.Context(), tx, c); err != nil || r.Via == nil {
			return err
		}
		res, err := rooms.Call{Agent: c.Agent, Member: member, Conversation: c.ID, ID: uuid.NewString(), Now: w.clock.Now(), Via: r.Via}.SayPrivate(w.t.Context(), tx, []rooms.Saying{{Text: text}}, false)
		if err != nil || res.Refused {
			return err
		}
		_, err = w.Queue(w.t.Context(), tx, r, []rooms.Saying{{Text: text}}, res.Events)
		return err
	}))
	w.Bell.Ring()
	return r
}

func TestAnAgentWritesToSomebodyElse(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.must(w.rooms().SetRules(t.Context(), w.ada, true, 48))
	w.carrier.Write("c1", from(mira, "Hello."))
	w.until("she is heard", func() bool { return w.writes(w.ada, "Mira") == "Hello." })
	c := w.chat(w.ada, "Mira")
	if r := w.speaks(c, "Hello yourself."); r.Via == nil || r.Platform != "Carrier" {
		t.Errorf("%+v", r)
	}
	w.until("she gets it", func() bool { return len(w.carrier.Sent("c1")) == 1 })
	if got := w.carrier.Sent("c1")[0]; got.To != "mira" || got.Text != "Hello yourself." || got.System {
		t.Errorf("%+v", got)
	}
	// What does not get there is told in that chat, and nothing is sent of it.
	w.carrier.Answer(im.Answer{Outcome: im.Refused, Reason: im.ReasonBlocked})
	w.speaks(c, "Are you there?")
	w.until("the agent is told", func() bool {
		return w.count("events WHERE kind = 'im' AND conversation_id = $1 AND payload->>'reason' = 'blocked'", c.ID) == 1
	})
	if got := w.whats(w.ada); strings.Contains(got, events.IMNotArrived) || w.wakesDue() != 1 { // for her message
		t.Errorf("at home it is told %s, %d wakes", got, w.wakesDue())
	}
	// What still waits to be sent when she is blocked never is.
	w.carrier.Answer(slices.Repeat([]im.Answer{{Outcome: im.NotNow, After: time.Hour}}, 3)...)
	tried := w.carrier.Tried()
	w.speaks(c, "One more thing.")
	w.until("it was tried", func() bool { return w.carrier.Tried() > tried })
	w.must(w.rooms().SetAccess(t.Context(), c.ID, rooms.Blocked))
	w.passes(time.Hour, "it is given up", func() bool { return w.count("im_outgoing WHERE state = 'failed' AND reason = 'shut'") == 1 })
	w.must(w.rooms().SetAccess(t.Context(), c.ID, rooms.Allowed))
	w.speaks(c, "Again.")
	w.passes(time.Minute, "only that arrives", func() bool { return len(w.carrier.Sent("c1")) > 1 })
	if got := texts(w.carrier.Sent("c1")); got != "Hello yourself.|Again." {
		t.Errorf("sent %q", got)
	}
	// Without the user nothing goes there, nor is anything taken in.
	w.must(w.Unpair(t.Context(), w.ada, "carrier"))
	if r := w.speaks(c, "Hello?"); r.Via != nil || r.Why != im.WhyUnpaired {
		t.Errorf("%+v", r)
	}
	w.must(w.Disconnect(t.Context(), w.ada, "carrier"))
	if r := w.speaks(c, "Hello?"); r.Via != nil || r.Why != im.WhyDisconnected {
		t.Errorf("%+v", r)
	}
}

// After a goodbye nothing is taken in, and nobody is told so; while the agent is paused
// it waits.
func TestSomebodyElseWritesToOneThatIsAway(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.must(w.rooms().SetRules(t.Context(), w.ada, true, 48))
	w.exec("UPDATE agents SET dormant_since = now() WHERE person_id = $1", w.ada)
	w.carrier.Write("c1", from(mira, "Are you asleep?"))
	w.until("it is kept", func() bool { return w.writes(w.ada, "Mira") == "Are you asleep?" })
	if n := w.count("deliveries WHERE state = 'pending' AND wakes"); n != 1 {
		t.Errorf("%d wait", n)
	}
	w.exec("UPDATE agents SET dormant_since = NULL, goodbye_at = now() WHERE person_id = $1", w.ada)
	var n atomic.Int32
	gone := with("Goodbye?", opened(imtest.File("", string(tests3.PNG(2, 2))), &n))
	gone.From = mira
	w.carrier.Write("c1", from(mira, "Hello?"), gone, from(kim, "I am here."))
	w.until("the user is told", func() bool { return len(w.carrier.Sent("c1")) == 1 })
	if got := w.writes(w.ada, "Mira"); got != "Are you asleep?" || n.Load() != 0 || w.carrier.Sent("c1")[0].To != "kim" {
		t.Errorf("kept %q, fetched %d", got, n.Load())
	}
}

// The service that listens may be down: the message is one all the same.
func TestSomebodyElseIsNotUnderstood(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.must(w.rooms().SetRules(t.Context(), w.ada, true, 48))
	w.hears(http.StatusUnauthorized, "")
	m := voice("")
	m.From = mira
	w.carrier.Write("c1", m, from(mira, "Did you hear?"))
	w.until("both are kept", func() bool { return strings.HasSuffix(w.writes(w.ada, "Mira"), "|Did you hear?") })
	if got := w.writes(w.ada, "Mira"); got != " [audio.ogg auth]|Did you hear?" || len(w.carrier.Sent("c1")) != 0 {
		t.Errorf("kept %q", got)
	}
}

// Nor is one that is on its way at the very moment tried again.
func TestSomebodyIsBlockedWhileItIsSent(t *testing.T) {
	w := newWorld(t)
	w.stop()
	began, let := make(chan struct{}), make(chan struct{})
	w.carrier.Sending = func(m im.Outgoing) {
		if m.To == "mira" {
			began <- struct{}{}
			<-let
		}
	}
	w.run()
	w.connect(w.ada, "carrier", "c1", &kim)
	w.must(w.rooms().SetRules(t.Context(), w.ada, true, 48))
	w.carrier.Write("c1", from(mira, "Hello."))
	w.until("she is heard", func() bool { return w.writes(w.ada, "Mira") == "Hello." })
	c := w.chat(w.ada, "Mira")
	w.carrier.Answer(im.Answer{Outcome: im.NotNow})
	w.speaks(c, "Hello yourself.")
	<-began
	w.must(w.rooms().SetAccess(t.Context(), c.ID, rooms.Blocked))
	let <- struct{}{}
	w.passes(time.Second, "it is given up", func() bool { return w.count("im_outgoing WHERE state = 'failed' AND reason = 'shut'") == 1 })
	if got := w.carrier.Sent("c1"); len(got) != 0 {
		t.Errorf("sent %+v", got)
	}
}
