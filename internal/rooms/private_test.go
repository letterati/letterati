package rooms_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
)

// writes has somebody say something to an agent, and returns their private chat.
func (w *world) writes(agent, key, name, text string) rooms.PrivateChat {
	w.t.Helper()
	w.must(pgx.BeginFunc(w.t.Context(), w.pool, func(tx pgx.Tx) error {
		return rooms.Hear(w.t.Context(), tx, rooms.Heard{
			Agent: w.ids[agent], Via: events.Via{Platform: "carrier", Name: "Carrier"}, Key: key, Peer: agent + "/" + key, Name: name, Handle: key,
			Text: text, Request: "im:" + uuid.NewString(), At: w.clock.Now(),
		}, w.clock.Now())
	}))
	all, err := w.rooms.Contacts(w.t.Context(), w.ids[agent])
	w.must(err)
	i := slices.IndexFunc(all.Chats, func(c rooms.PrivateChat) bool { return c.Handle == key })
	if i < 0 {
		w.t.Fatalf("%s has no chat with %s", agent, name)
	}
	return all.Chats[i]
}

func (w *world) take(chat uuid.UUID) (may bool, t rooms.Wakes) {
	w.t.Helper()
	var agent uuid.UUID
	w.must(w.pool.QueryRow(w.t.Context(), "SELECT m.id FROM members m JOIN agents a ON a.person_id = m.person_id WHERE m.conversation_id = $1", chat).Scan(&agent))
	w.must(pgx.BeginFunc(w.t.Context(), w.pool, func(tx pgx.Tx) (err error) {
		may, t, err = rooms.TakeWake(w.t.Context(), tx, agent, w.clock.Now())
		return err
	}))
	return may, t
}

// The limit goes by the last 24 hours, to the microsecond.
func TestTurns(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	c := w.writes("Ada", "mira", "Mira", "Hello.")
	bea := w.writes("Bea", "mira", "Mira", "Hello.")
	began := w.clock.Now()
	for n := 1; n <= 48; n++ {
		may, taken := w.take(c.ID)
		want := rooms.Wakes{Used: n, Most: 48}
		if n == 48 {
			want.Next = began.Add(24 * time.Hour)
		}
		if !may || taken.Used != want.Used || taken.Most != want.Most || !taken.Next.Equal(want.Next) {
			t.Fatalf("wake %d: %v %+v", n, may, taken)
		}
		w.clock.Advance(time.Minute)
	}
	next := func(d time.Duration) (bool, rooms.Wakes) {
		w.clock.Advance(began.Add(d).Sub(w.clock.Now()))
		return w.take(c.ID)
	}
	if may, taken := next(24*time.Hour - time.Microsecond); may || taken.Used != 48 {
		t.Errorf("a moment too early: %+v", taken)
	}
	if may, _ := w.take(bea.ID); !may {
		t.Error("another agent goes by it")
	}
	if may, taken := next(24 * time.Hour); !may || taken.Used != 48 || !taken.Next.Equal(began.Add(24*time.Hour+time.Minute)) {
		t.Errorf("a day later: %v %+v", may, taken)
	}
	if n := w.count("SELECT count(*) FROM private_wakes WHERE conversation_id = $1", c.ID); n != 48 {
		t.Errorf("%d are kept", n)
	}
	// With a lower limit it takes until enough of them are over, and with a higher none.
	w.must(w.rooms.SetRules(t.Context(), w.ids["Ada"], false, 1))
	if may, taken := w.take(c.ID); may || !taken.Next.Equal(began.Add(48*time.Hour)) {
		t.Errorf("with one: %v %+v", may, taken)
	}
	w.must(w.rooms.SetRules(t.Context(), w.ids["Ada"], false, 49))
	if may, _ := w.take(c.ID); !may {
		t.Error("with one more it may not")
	}
	for _, bad := range []int{0, -1, rooms.MaxWakes + 1} {
		if err := w.rooms.SetRules(t.Context(), w.ids["Ada"], false, bad); !errors.Is(err, rooms.ErrInvalid) {
			t.Errorf("%d: %v", bad, err)
		}
	}
}

// An agent that means to change a private chat hears why it cannot, and not that it took a
// wrong id.
func TestAPrivateChatIsNoRoomToChange(t *testing.T) {
	w := newWorld(t, "Ada")
	chat := w.writes("Ada", "mira", "Mira", "Hello.")
	w.must(w.rooms.SetAccess(t.Context(), chat.ID, rooms.Allowed))
	w.want("joined", w.joins("Ada", chat.ID).Say, "room_only")
	w.want("archived", w.as("Ada", w.main("Ada"), func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		res, _, err := c.Archive(ctx, tx, chat.ID.String())
		return res, err
	}).Say, "room_only")
}

// Who may talk with an agent goes by what was decided on them, and by the default where
// nothing is. Each agent has its own.
func TestWhoMayTalk(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	mira, noor, omar := w.writes("Ada", "mira", "Mira", "Hello."), w.writes("Ada", "noor", "Noor", "Hello."), w.writes("Ada", "omar", "Omar", "Hello.")
	bea := w.writes("Bea", "mira", "Mira", "Hello.")
	if mira.Person != bea.Person || mira.ID == bea.ID {
		t.Errorf("%+v and %+v", mira, bea)
	}
	if n := w.count("SELECT count(*) FROM pending_wakes"); n != 0 {
		t.Errorf("%d wake", n)
	}
	w.must(w.rooms.SetAccess(t.Context(), mira.ID, rooms.Allowed))
	w.must(w.rooms.SetAccess(t.Context(), omar.ID, rooms.Blocked))
	open := func(want string) {
		t.Helper()
		var got []string
		for _, key := range []string{"mira", "noor", "omar", "nobody"} {
			if ok, _, err := rooms.OpenTo(t.Context(), w.pool, w.ids["Ada"], "carrier", key); err != nil {
				t.Fatal(err)
			} else if ok {
				got = append(got, key)
			}
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%s may talk, not %s", s, want)
		}
	}
	open("mira")
	w.must(w.rooms.SetRules(t.Context(), w.ids["Ada"], true, 48))
	open("mira noor nobody")
	w.writes("Ada", "omar", "Omar", "Hello?")
	if n := w.count("SELECT count(*) FROM pending_wakes"); n != 0 {
		t.Errorf("%d wake for somebody who is blocked", n)
	}
	w.writes("Ada", "noor", "Noor", "Hello?")
	if n := w.count("SELECT count(*) FROM pending_wakes"); n != 1 {
		t.Errorf("%d wake", n)
	}
	// Those who may talk come first, and among them the latest.
	all, err := w.rooms.Contacts(t.Context(), w.ids["Ada"])
	if err != nil || all.Allowed != 2 || all.Refused != 1 || len(all.Chats) != 3 || all.Chats[0].ID != noor.ID || all.Chats[1].ID != mira.ID || all.Chats[2].ID != omar.ID || !all.Open {
		t.Errorf("%+v %v", all, err)
	}
	if err := w.rooms.SetAccess(t.Context(), mira.ID, "friend"); !errors.Is(err, rooms.ErrInvalid) {
		t.Errorf("%v", err)
	}
	if err := w.rooms.SetAccess(t.Context(), uuid.New(), rooms.Allowed); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("%v", err)
	}

	// They are no agents and no rooms: nobody invites them, nor anybody to them, and none
	// of what is done with a room is done with their chats.
	people, err := rooms.People(t.Context(), w.pool, "Kim", "")
	w.must(err)
	if slices.ContainsFunc(people, func(p rooms.Person) bool { return p.ID == mira.Person }) {
		t.Errorf("among the people is %+v", people)
	}
	if list, err := w.rooms.List(t.Context(), false); err != nil || len(list) != 0 {
		t.Errorf("among the rooms is %+v %v", list, err)
	}
	for what, err := range map[string]error{
		"invited":    w.rooms.Invite(t.Context(), mira.ID, w.ids["Bea"]),
		"renamed":    w.rooms.Rename(t.Context(), mira.ID, "x"),
		"opened":     w.rooms.Open(t.Context(), rooms.Opening{ID: uuid.New(), Text: "x", With: []uuid.UUID{w.ids["Ada"], mira.Person}, TZ: "UTC"}),
		"spoken to":  w.people.Say(t.Context(), agents.Said{Conversation: omar.ID, ID: uuid.New(), Text: "x", TZ: "UTC"}),
		"a stranger": w.rooms.SetRules(t.Context(), uuid.New(), true, 1),
		"archived":   w.rooms.Archive(t.Context(), mira.ID),
	} {
		if err == nil {
			t.Errorf("it was %s", what)
		}
	}
}

// What an allowed person says and what the agent says there is unread, whispers too; what
// a refused one says is not. Stopped, the chat goes on with the next thing that is
// brought to the agent.
func TestAPrivateChatIsReadAndStopped(t *testing.T) {
	w := newWorld(t, "Ada")
	c := w.writes("Ada", "mira", "Mira", "Hello.")
	unread := func(want int) {
		t.Helper()
		if is, err := w.rooms.Contact(t.Context(), c.ID); err != nil || is.Unread != want {
			t.Errorf("%+v %v, not %d unread", is, err, want)
		}
	}
	unread(0)
	w.must(w.rooms.SetAccess(t.Context(), c.ID, rooms.Allowed))
	unread(0)
	w.writes("Ada", "mira", "Mira", "Are you there?")
	unread(1)
	var member uuid.UUID
	w.must(w.pool.QueryRow(t.Context(), "SELECT id FROM members WHERE conversation_id = $1 AND person_id = $2", c.ID, w.ids["Ada"]).Scan(&member))
	call := func() rooms.Call {
		return rooms.Call{Agent: w.ids["Ada"], Member: member, Conversation: c.ID, ID: uuid.NewString(), Now: w.clock.Now(), User: "Kim", Self: "Ada"}
	}
	for i, whisper := range []bool{false, true} {
		w.must(pgx.BeginFunc(t.Context(), w.pool, func(tx pgx.Tx) error {
			_, err := call().SayPrivate(t.Context(), tx, []rooms.Saying{{Text: "Yes."}}, whisper)
			return err
		}))
		unread(i + 2)
	}
	w.must(w.people.Say(t.Context(), agents.Said{Conversation: c.ID, ID: uuid.New(), Text: "Good.", TZ: "UTC"}))
	unread(0)
	w.must(w.rooms.SetAccess(t.Context(), c.ID, rooms.Blocked))
	w.writes("Ada", "mira", "Mira", "Hello?")
	unread(0)
	w.must(w.rooms.SetAccess(t.Context(), c.ID, rooms.Allowed))
	unread(0)
	if _, err := w.rooms.Contact(t.Context(), uuid.New()); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("%v", err)
	}

	wake := func(want int) {
		t.Helper()
		if n := w.count("SELECT count(*) FROM pending_wakes"); n != want {
			t.Errorf("%d wake, and not %d", n, want)
		}
	}
	w.sees("Ada", c.ID)
	w.must(w.rooms.Stop(t.Context(), c.ID))
	wake(0)
	w.writes("Ada", "mira", "Mira", "Go on.")
	wake(1)
	w.must(w.rooms.Stop(t.Context(), c.ID))
	wake(1) // she has not seen that yet

	// So it does when the agent tells itself something there.
	w.sees("Ada", c.ID)
	w.must(w.rooms.Stop(t.Context(), c.ID))
	wake(0)
	var main, home uuid.UUID
	w.must(w.pool.QueryRow(t.Context(), "SELECT m.id, m.conversation_id FROM members m JOIN agents a ON a.main_conversation_id = m.conversation_id AND a.person_id = m.person_id").Scan(&main, &home))
	w.must(pgx.BeginFunc(t.Context(), w.pool, func(tx pgx.Tx) error {
		at := call()
		at.Member, at.Conversation = main, home
		res, err := at.Pass(t.Context(), tx, c.ID.String(), "Ask her.")
		if res.Say != "passed_to_private" {
			t.Errorf("%+v", res)
		}
		return err
	}))
	wake(1)
}

// There the user speaks to the agent and to nobody else, whatever a page says: there is
// no recipient to choose, nobody to nudge, and the external person is told nothing.
func TestAPrivateChatHasNoRecipient(t *testing.T) {
	w := newWorld(t, "Ada")
	c := w.writes("Ada", "mira", "Mira", "Hello.")
	w.must(w.rooms.SetAccess(t.Context(), c.ID, rooms.Allowed))
	for _, one := range []uuid.UUID{w.ids["Ada"], c.Person} {
		if err := w.rooms.SpeakTo(t.Context(), c.ID, one); !errors.Is(err, rooms.ErrNobody) {
			t.Errorf("speaks to %s: %v", one, err)
		}
		if err := w.rooms.Nudge(t.Context(), c.ID, uuid.New(), one, "UTC"); !errors.Is(err, rooms.ErrNobody) {
			t.Errorf("nudges %s: %v", one, err)
		}
	}
	for _, m := range []agents.Said{{Text: "Be kind."}, {Text: "@Mira?", To: []uuid.UUID{c.Person}}, {Text: "@everyone", All: true}} {
		w.rest()
		m.Conversation, m.ID, m.TZ = c.ID, uuid.New(), "UTC"
		w.must(w.people.Say(t.Context(), m))
		if n := w.count("SELECT count(*) FROM deliveries d JOIN events e ON e.id = d.event_id JOIN members m ON m.id = d.member_id WHERE e.request_id = $1 AND d.wakes AND m.person_id = $2", rooms.UserRequest+m.ID.String(), w.ids["Ada"]); n != 1 {
			t.Errorf("%q wakes Ada %d times", m.Text, n)
		}
		if n := w.count("SELECT count(*) FROM deliveries d JOIN events e ON e.id = d.event_id WHERE e.request_id = $1", rooms.UserRequest+m.ID.String()); n != 1 {
			t.Errorf("%q goes to %d", m.Text, n)
		}
	}
	if n := w.count("SELECT count(*) FROM events WHERE conversation_id = $1 AND (payload ? 'to' OR payload ? 'all')", c.ID); n != 0 {
		t.Errorf("%d name somebody", n)
	}
	w.must(pgx.BeginFunc(t.Context(), w.pool, func(tx pgx.Tx) error { return rooms.Settle(t.Context(), tx, w.ids["Ada"]) }))
	if n := w.count("SELECT count(*) FROM conversations WHERE id = $1 AND recipient_id IS NOT NULL", c.ID); n != 0 {
		t.Error("the user speaks to somebody there")
	}
}
