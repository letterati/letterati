package rooms_test

import (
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
	all, err := w.rooms.Outsiders(w.t.Context(), w.ids[agent])
	w.must(err)
	i := slices.IndexFunc(all.Chats, func(c rooms.PrivateChat) bool { return c.Handle == key })
	if i < 0 {
		w.t.Fatalf("%s has no chat with %s", agent, name)
	}
	return all.Chats[i]
}

func (w *world) turn(chat uuid.UUID) (may bool, t rooms.Turns) {
	w.t.Helper()
	w.must(pgx.BeginFunc(w.t.Context(), w.pool, func(tx pgx.Tx) (err error) {
		may, t, err = rooms.TakeTurn(w.t.Context(), tx, chat, w.clock.Now())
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
		may, turns := w.turn(c.ID)
		want := rooms.Turns{Used: n, Most: 48}
		if n == 48 {
			want.Next = began.Add(24 * time.Hour)
		}
		if !may || turns.Used != want.Used || turns.Most != want.Most || !turns.Next.Equal(want.Next) {
			t.Fatalf("turn %d: %v %+v", n, may, turns)
		}
		w.clock.Advance(time.Minute)
	}
	next := func(d time.Duration) (bool, rooms.Turns) {
		w.clock.Advance(began.Add(d).Sub(w.clock.Now()))
		return w.turn(c.ID)
	}
	if may, turns := next(24*time.Hour - time.Microsecond); may || turns.Used != 48 {
		t.Errorf("a moment too early: %+v", turns)
	}
	if may, _ := w.turn(bea.ID); !may {
		t.Error("another agent goes by it")
	}
	if may, turns := next(24 * time.Hour); !may || turns.Used != 48 || !turns.Next.Equal(began.Add(24*time.Hour+time.Minute)) {
		t.Errorf("a day later: %v %+v", may, turns)
	}
	if n := w.count("SELECT count(*) FROM private_turns WHERE conversation_id = $1", c.ID); n != 48 {
		t.Errorf("%d are kept", n)
	}
	// With a lower limit it takes until enough of them are over, and with a higher none.
	w.must(w.rooms.SetRules(t.Context(), w.ids["Ada"], false, 1))
	if may, turns := w.turn(c.ID); may || !turns.Next.Equal(began.Add(48*time.Hour)) {
		t.Errorf("with one: %v %+v", may, turns)
	}
	w.must(w.rooms.SetRules(t.Context(), w.ids["Ada"], false, 49))
	if may, _ := w.turn(c.ID); !may {
		t.Error("with one more it may not")
	}
	for _, bad := range []int{0, -1, rooms.MaxTurns + 1} {
		if err := w.rooms.SetRules(t.Context(), w.ids["Ada"], false, bad); !errors.Is(err, rooms.ErrInvalid) {
			t.Errorf("%d: %v", bad, err)
		}
	}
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
	if n := w.count("SELECT count(*) FROM wakes"); n != 0 {
		t.Errorf("%d wake", n)
	}
	fresh := func(ada, bea int) {
		t.Helper()
		got, err := w.rooms.Fresh(t.Context())
		if err != nil || got[w.ids["Ada"]] != ada || got[w.ids["Bea"]] != bea {
			t.Errorf("new are %v %v", got, err)
		}
	}
	fresh(3, 1)
	w.must(w.rooms.See(t.Context(), w.ids["Ada"]))
	fresh(0, 1)
	w.writes("Ada", "mira", "Mira", "Hello?") // whom the user has seen
	fresh(0, 1)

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
	if n := w.count("SELECT count(*) FROM wakes"); n != 0 {
		t.Errorf("%d wake for somebody who is blocked", n)
	}
	w.writes("Ada", "noor", "Noor", "Hello?")
	if n := w.count("SELECT count(*) FROM wakes"); n != 1 {
		t.Errorf("%d wake", n)
	}
	all, err := w.rooms.Outsiders(t.Context(), w.ids["Ada"])
	if err != nil || all.Undecided != 1 || all.Allowed != 1 || all.Blocked != 1 || len(all.Chats) != 3 || all.Chats[0].ID != noor.ID || all.Chats[2].ID != omar.ID || !all.Open {
		t.Errorf("%+v %v", all, err)
	}
	// All stand beside the rooms, of every agent: those who may talk come first, and among
	// them the latest.
	beside, err := w.rooms.Beside(t.Context(), false)
	if err != nil || len(beside) != 4 || beside[0].ID != noor.ID || beside[1].ID != mira.ID {
		t.Errorf("beside the rooms %+v %v", beside, err)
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
	} {
		if err == nil {
			t.Errorf("it was %s", what)
		}
	}
}

// What an allowed person says and what the agent says there is unread, whispers too; what
// a refused one says is not. Put away, the chat comes back with the next thing that is
// brought to the agent.
func TestAPrivateChatIsReadAndPutAway(t *testing.T) {
	w := newWorld(t, "Ada")
	c := w.writes("Ada", "mira", "Mira", "Hello.")
	unread := func(archived bool, want int) {
		t.Helper()
		all, err := w.rooms.Beside(t.Context(), archived)
		if err != nil || len(all) != 1 || all[0].Unread != want {
			t.Errorf("%+v %v, not %d unread", all, err, want)
		}
	}
	unread(false, 0)
	w.must(w.rooms.SetAccess(t.Context(), c.ID, rooms.Allowed))
	unread(false, 0)
	w.writes("Ada", "mira", "Mira", "Are you there?")
	unread(false, 1)
	var member uuid.UUID
	w.must(w.pool.QueryRow(t.Context(), "SELECT id FROM members WHERE conversation_id = $1 AND person_id = $2", c.ID, w.ids["Ada"]).Scan(&member))
	call := func(id string) rooms.Call {
		return rooms.Call{Agent: w.ids["Ada"], Member: member, Conversation: c.ID, ID: id, Now: w.clock.Now(), User: "Kim", Self: "Ada"}
	}
	for i, whisper := range []bool{false, true} {
		w.must(pgx.BeginFunc(t.Context(), w.pool, func(tx pgx.Tx) error {
			_, err := call(uuid.NewString()).SayPrivate(t.Context(), tx, "Yes.", whisper)
			return err
		}))
		unread(false, i+2)
	}
	w.must(w.people.Say(t.Context(), agents.Said{Conversation: c.ID, ID: uuid.New(), Text: "Good.", TZ: "UTC"}))
	unread(false, 0)

	// Refused, it neither comes back nor counts.
	w.must(w.rooms.Archive(t.Context(), c.ID))
	unread(true, 0)
	if n := w.count("SELECT count(*) FROM wakes"); n != 0 {
		t.Errorf("%d wake there", n)
	}
	w.must(w.rooms.SetAccess(t.Context(), c.ID, rooms.Blocked))
	w.writes("Ada", "mira", "Mira", "Hello?")
	unread(true, 0)
	w.must(w.rooms.SetAccess(t.Context(), c.ID, rooms.Allowed))
	unread(true, 0)
	w.writes("Ada", "mira", "Mira", "Here I am.")
	unread(false, 1)
	if n := w.count("SELECT count(*) FROM wakes"); n != 1 {
		t.Errorf("%d wake there", n)
	}

	// So it does when the agent tells itself something there.
	w.rest()
	w.must(w.rooms.Archive(t.Context(), c.ID))
	var main, home uuid.UUID
	w.must(w.pool.QueryRow(t.Context(), "SELECT m.id, m.conversation_id FROM members m JOIN agents a ON a.main_conversation_id = m.conversation_id AND a.person_id = m.person_id").Scan(&main, &home))
	w.must(pgx.BeginFunc(t.Context(), w.pool, func(tx pgx.Tx) error {
		at := call(uuid.NewString())
		at.Member, at.Conversation = main, home
		res, err := at.Pass(t.Context(), tx, c.ID.String(), "Ask her.")
		if res.Say != "passed_to_private" {
			t.Errorf("%+v", res)
		}
		return err
	}))
	unread(false, 1)
	if n := w.count("SELECT count(*) FROM wakes"); n != 1 {
		t.Errorf("%d wake there", n)
	}

	// Stopped, it goes on with the next thing said, by whichever of the two.
	w.must(w.rooms.Stop(t.Context(), c.ID))
	if n := w.count("SELECT count(*) FROM wakes"); n != 0 {
		t.Errorf("%d wake there", n)
	}
	w.writes("Ada", "mira", "Mira", "Go on.")
	if n := w.count("SELECT count(*) FROM wakes") + w.count("SELECT count(*) FROM conversations WHERE stopped_at IS NOT NULL"); n != 1 {
		t.Errorf("%d wake there, or it is still stopped", n)
	}
}
