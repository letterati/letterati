package rooms_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/testpg"
)

var start = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

// world has agents that are awake and no runner: what is asked is who would
// wake, and when.
type world struct {
	t      *testing.T
	pool   *pgxpool.Pool
	clock  *clock.Fake
	people *agents.Store
	rooms  *rooms.Store
	ids    map[string]uuid.UUID
	calls  int
}

func newWorld(t *testing.T, names ...string) *world {
	t.Helper()
	t.Parallel()
	pool, clk := testpg.Pool(t), clock.NewFake(start)
	if _, err := dbq.New(pool).EnsureInstallation(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, pool: pool, clock: clk, people: agents.New(pool, clk, &bell.Bell{}), rooms: rooms.New(pool, clk, &bell.Bell{}), ids: map[string]uuid.UUID{}}
	for _, name := range names {
		w.ids[name] = uuid.New()
		w.must(w.people.Write(t.Context(), agents.First{Agent: w.ids[name], Letter: events.Letter{To: name, Text: "Hello.", Sign: "Kim"}, About: "It is " + name + ".", Language: "en", TZ: "Asia/Shanghai"}))
		clk.Advance(time.Minute)
		w.exec("UPDATE agents SET awake_at = $1 WHERE awake_at IS NULL", clk.Now())
	}
	w.rest()
	return w
}

func (w *world) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	_, err := w.pool.Exec(w.t.Context(), sql, args...)
	w.must(err)
}

func (w *world) count(sql string, args ...any) (n int) {
	w.t.Helper()
	w.must(w.pool.QueryRow(w.t.Context(), sql, args...).Scan(&n))
	return n
}

// rest is as if everybody had woken and seen everything.
func (w *world) rest() {
	w.t.Helper()
	w.exec("DELETE FROM pending_wakes")
	w.exec("UPDATE deliveries SET state = 'handled'")
}

func (w *world) open(text string, with ...string) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	w.must(w.rooms.Open(w.t.Context(), rooms.Opening{ID: id, With: w.of(with...), Text: text, TZ: "Asia/Shanghai"}))
	return id
}

func (w *world) of(names ...string) []uuid.UUID {
	var out []uuid.UUID
	for _, n := range names {
		out = append(out, w.ids[n])
	}
	return out
}

func (w *world) user(room uuid.UUID, text string, to ...string) error {
	return w.people.Say(w.t.Context(), rooms.Said{Conversation: room, ID: uuid.New(), Text: text, TZ: "Asia/Shanghai", To: w.of(to...)})
}

func (w *world) toAll(room uuid.UUID, text string) error {
	return w.people.Say(w.t.Context(), rooms.Said{Conversation: room, ID: uuid.New(), Text: text, TZ: "Asia/Shanghai", All: true})
}

func (w *world) nudge(room uuid.UUID, who string) error {
	return w.rooms.Nudge(w.t.Context(), room, uuid.New(), w.ids[who], "Asia/Shanghai")
}

// room is one as the user is shown it.
func (w *world) room(id uuid.UUID) rooms.Room {
	w.t.Helper()
	for _, archived := range []bool{false, true} {
		list, err := w.rooms.List(w.t.Context(), archived)
		w.must(err)
		if i := slices.IndexFunc(list, func(r rooms.Room) bool { return r.ID == id }); i >= 0 {
			return list[i]
		}
	}
	w.t.Fatalf("no room %s", id)
	return rooms.Room{}
}

func (w *world) called(id uuid.UUID) string {
	for name, one := range w.ids {
		if one == id {
			return name
		}
	}
	return "nobody"
}

// recipient is whom the user speaks to in a room.
func (w *world) recipient(room uuid.UUID) string {
	w.t.Helper()
	return w.called(w.room(room).Recipient)
}

// unseen is how much each has not seen.
func (w *world) unseen(room uuid.UUID) string {
	w.t.Helper()
	var out []string
	for who, n := range w.room(room).Unseen {
		out = append(out, fmt.Sprintf("%s %d", w.called(who), n))
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

// lines are what an agent reads in a room.
func (w *world) lines(name string, room uuid.UUID) []string {
	w.t.Helper()
	return strings.Split(talk(w.history(name, room, "", 0)), "\n")
}

// wakes are who wakes in a conversation, in order, and after how long.
func (w *world) wakes(room uuid.UUID) string {
	w.t.Helper()
	rows, err := w.pool.Query(w.t.Context(), `SELECT p.name, w.due_at FROM pending_wakes w JOIN members m ON m.id = w.member_id JOIN persons p ON p.id = m.person_id
		WHERE m.conversation_id = $1 ORDER BY w.due_at`, room)
	w.must(err)
	var out []string
	var name string
	var due time.Time
	_, err = pgx.ForEachRow(rows, []any{&name, &due}, func() error {
		out = append(out, fmt.Sprintf("%s %s", name, due.Sub(w.clock.Now()).Truncate(time.Second/10)))
		return nil
	})
	w.must(err)
	return strings.Join(out, ", ")
}

func (w *world) main(name string) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	w.must(w.pool.QueryRow(w.t.Context(), "SELECT main_conversation_id FROM agents WHERE person_id = $1", w.ids[name]).Scan(&id))
	return id
}

// as does something as an agent in a conversation.
func (w *world) as(name string, in uuid.UUID, do func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error)) rooms.Result {
	w.t.Helper()
	w.calls++
	c := rooms.Call{Agent: w.ids[name], Conversation: in, ID: fmt.Sprintf("%s:%d:0", w.ids[name], w.calls), Now: w.clock.Now(), User: "Kim", Self: "you"}
	w.must(w.pool.QueryRow(w.t.Context(), "SELECT id FROM members WHERE conversation_id = $1 AND person_id = $2", in, c.Agent).Scan(&c.Member))
	var res rooms.Result
	w.must(pgx.BeginFunc(w.t.Context(), w.pool, func(tx pgx.Tx) (err error) {
		res, err = do(w.t.Context(), c, tx)
		return err
	}))
	return res
}

func (w *world) says(name string, in uuid.UUID, text string, to ...string) rooms.Result {
	w.t.Helper()
	return w.as(name, in, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.Say(ctx, tx, []rooms.Saying{{Text: text}}, to)
	})
}

func (w *world) passes(name string, in uuid.UUID, room, text string) rooms.Result {
	w.t.Helper()
	return w.as(name, in, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.Pass(ctx, tx, room, text)
	})
}

func (w *world) opens(name string, topic string, with ...string) rooms.Result {
	w.t.Helper()
	return w.as(name, w.main(name), func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.Open(ctx, tx, topic, with, "The first word.", rooms.Place{})
	})
}

func (w *world) history(name string, in uuid.UUID, room string, before int64) rooms.Result {
	w.t.Helper()
	return w.as(name, in, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.History(ctx, tx, room, before)
	})
}

func (w *world) want(what, got, want string) {
	w.t.Helper()
	if got != want {
		w.t.Errorf("%s: %q, want %q", what, got, want)
	}
}

func TestWhatIsForAllWakesThemInTurn(t *testing.T) {
	w := newWorld(t, "Ada", "Bea", "Cy")
	room := w.open("Hello.", "Cy", "Bea", "Ada")
	w.want("the first is for the one chosen first", w.wakes(room), "Cy 3s")
	w.rest()
	for i, want := range []string{"Ada 3s, Bea 3s, Cy 3s", "Bea 3s, Cy 3s, Ada 3s", "Cy 3s, Ada 3s, Bea 3s", "Ada 3s, Bea 3s, Cy 3s"} {
		w.must(w.toAll(room, "And?"))
		w.want(fmt.Sprint("round ", i), w.wakes(room), want)
		w.rest()
	}
	w.must(w.user(room, "You two?", "Cy", "Ada"))
	w.want("the named", w.wakes(room), "Ada 3s, Cy 3s")
	w.want("the others get it", fmt.Sprint(w.count("SELECT count(*) FROM deliveries WHERE state = 'pending'")), "3")
	w.rest()
	w.must(w.toAll(room, "All?")) // a message with a name is no turn
	w.want("after one with names", w.wakes(room), "Bea 3s, Cy 3s, Ada 3s")
	if err := w.user(room, " "); !errors.Is(err, rooms.ErrInvalid) {
		t.Errorf("nothing said: %v", err)
	}
	// The wake waits for quiet, for all of them alike.
	w.clock.Advance(2 * time.Second)
	w.must(w.toAll(room, "All of you?"))
	w.want("one more", w.wakes(room), "Cy 3s, Ada 3s, Bea 3s")
	w.want("they read", strings.Join(w.lines("Ada", room)[4:7], "|"), "Kim → all: And?|Kim → Cy, you: You two?|Kim → all: All?")
	w.want("whom the user speaks to", w.recipient(room), "Cy")

	// Alone with one, there is nobody else to mean.
	alone := w.open("Hello.", "Bea")
	w.must(w.toAll(alone, "Everybody?"))
	w.want("alone", strings.Join(w.lines("Bea", alone), "|"), "Kim: Hello.|Kim: Everybody?")
	w.must(w.toAll(w.main("Bea"), "Here too?"))
	w.want("in the main conversation", w.wakes(w.main("Bea")), "Bea 3s")
}

func TestAnAgentWakesOnlyWhomItNames(t *testing.T) {
	w := newWorld(t, "Ada", "Bea", "Cy")
	room := w.open("Hello.", "Ada", "Bea")
	w.rest()
	w.says("Ada", room, "Just so you know.")
	w.want("nobody named", w.wakes(room), "")
	w.want("the other gets it", fmt.Sprint(w.count("SELECT count(*) FROM deliveries WHERE state = 'pending'")), "1")
	res := w.says("Ada", room, "What do you think?", "bea", "Kim", "@Bea")
	w.want("one named", w.wakes(room), "Bea 0s")
	w.want("which the agent is told", strings.Join(res.Woken, ", "), "Bea")
	w.want("once", fmt.Sprint(w.count("SELECT jsonb_array_length(payload->'to') FROM events ORDER BY id DESC LIMIT 1")), "2")

	before := w.count("SELECT count(*) FROM events")
	for _, name := range []string{"Cy", "you", "Ada", "everyone"} {
		res := w.says("Ada", room, "Are you there?", name)
		if !res.Refused || res.Say != "room_not_here" || !slices.Equal(res.Names, []string{"Kim", "Bea"}) {
			t.Errorf("to %s: %+v", name, res)
		}
	}
	w.want("said", fmt.Sprint(w.count("SELECT count(*) FROM events")), fmt.Sprint(before))
	// In its main conversation it needs no names.
	if res := w.says("Ada", w.main("Ada"), "Hello, Kim.", "Bea"); res.Refused || len(res.Woken) != 0 {
		t.Errorf("in the main conversation: %+v", res)
	}
	// It is not left to wait for one that sleeps.
	w.rest()
	w.must(w.people.Pause(t.Context(), w.ids["Bea"]))
	if res := w.says("Ada", room, "And now?", "Bea"); len(res.Woken) != 0 {
		t.Errorf("Bea is paused, and is told to wake: %v", res.Woken)
	}
}

// Whoever was asked is held to name the one that did, or that never hears the answer. An
// answer is no question, also when the one that asked has spoken since.
func TestAnAnswerIsNoQuestion(t *testing.T) {
	w := newWorld(t, "Ada", "Bea", "Cy")
	room := w.open("Hello.", "Ada", "Bea", "Cy")
	waiting := func(name string) string {
		return strings.Join(w.as(name, room, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) { return c.Waiting(ctx, tx) }).Names, ", ")
	}
	for _, one := range []struct{ who, says, to, ada, bea string }{
		{"Ada", "How many?", "Bea", "", "Ada"},
		{"Cy", "And how late?", "Bea", "", "Ada, Cy"},
		{"Ada", "Bea will know.", "", "", "Ada, Cy"},
		{"Bea", "Four.", "Ada", "", ""},
		{"Bea", "Who cooks?", "Ada", "Bea", ""},
		{"Ada", "Cy does.", "Bea", "", ""},
		{"Bea", "What does he cook?", "Ada", "Bea", ""},
		{"Ada", "Soup.", "", "", ""}, // she was reminded, and holds to it
		{"Ada", "Do you like that?", "Bea", "", "Ada"},
		{"Bea", "I do.", "", "", ""},
		{"Bea", "Do you?", "Ada", "Bea", ""},
	} {
		if one.to == "" {
			w.says(one.who, room, one.says)
		} else {
			w.says(one.who, room, one.says, one.to)
		}
		if ada, bea := waiting("Ada"), waiting("Bea"); ada != one.ada || bea != one.bea {
			t.Errorf("after %q %q waits for Ada, and %q for Bea", one.says, ada, bea)
		}
	}
}

// Several messages at once are one time of speaking, however many they are.
func TestWhatIsSaidAtOnceCountsOnce(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	room := w.open("Hello.", "Ada", "Bea")
	w.rest()
	who := []string{"Ada", "Bea"}
	for i, want := range []string{"0s", "0s", "0s", "0s", "0s", "0s", "30s"} {
		w.calls++
		res := w.as(who[i%2], room, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
			return c.Say(ctx, tx, []rooms.Saying{{Text: "One."}, {Text: "Two."}, {Text: "Three."}}, []string{who[1-i%2]})
		})
		if len(res.Events) != 3 || !slices.IsSorted(res.Events) {
			t.Errorf("events %v", res.Events)
		}
		w.want(fmt.Sprint("after ", i), w.wakes(room), who[1-i%2]+" "+want)
		w.rest()
	}
}

func TestAgentsAloneGetSlower(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	room := w.open("Hello.", "Ada", "Bea")
	w.rest()
	talk := func() (out []string) {
		who := []string{"Ada", "Bea"}
		for i := range 15 {
			w.says(who[i%2], room, fmt.Sprint(i), who[1-i%2])
			out = append(out, strings.Fields(w.wakes(room))[1])
			w.rest()
		}
		return out
	}
	want := "0s 0s 0s 0s 0s 0s 30s 1m0s 2m0s 4m0s 8m0s 16m0s 32m0s 1h0m0s 1h0m0s"
	w.want("the pauses", strings.Join(talk(), " "), want)

	// What was put off comes at once when the user speaks to it, and not when
	// they speak to another.
	w.says("Ada", room, "Well?", "Bea")
	w.want("put off", w.wakes(room), "Bea 1h0m0s")
	w.must(w.user(room, "Ada?", "Ada"))
	w.want("the other one is meant", w.wakes(room), "Ada 3s, Bea 1h0m0s")
	w.must(w.user(room, "Bea!", "Bea"))
	w.want("it is meant", w.wakes(room), "Ada 3s, Bea 3s")
	w.rest()
	w.want("the pauses begin anew", strings.Join(talk(), " "), want)
}

// What was said to one that is awake counts from when it was said, and is
// there after its wake.
func TestAWakeEndsWithTheNextOne(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	room := w.open("Hello.", "Ada", "Bea")
	w.rest()
	var bea uuid.UUID
	w.must(w.pool.QueryRow(t.Context(), "SELECT id FROM members WHERE conversation_id = $1 AND person_id = $2", room, w.ids["Bea"]).Scan(&bea))
	end := func() string {
		t.Helper()
		w.must(pgx.BeginFunc(t.Context(), w.pool, func(tx pgx.Tx) error { return rooms.Rest(t.Context(), tx, bea, w.clock.Now()) }))
		return w.wakes(room)
	}
	for i := range 7 {
		w.says("Ada", room, fmt.Sprint(i))
	}
	w.must(w.user(room, "Hello, Bea.", "Bea"))
	w.clock.Advance(3 * time.Second)
	w.want("she wakes", w.wakes(room), "Bea 0s")
	w.exec("UPDATE deliveries SET state = 'handled'")
	for i := range 7 {
		w.says("Ada", room, fmt.Sprint(i), "Bea")
	}
	w.want("a core that is killed goes on at once", w.wakes(room), "Bea 0s")
	w.clock.Advance(10 * time.Second)
	w.want("the first six were at once", end(), "Bea -9.9s")
	w.exec("UPDATE deliveries SET state = 'handled' WHERE event_id < (SELECT max(id) FROM events)")
	w.want("the seventh waits", end(), "Bea 20s")
	w.exec("UPDATE deliveries SET state = 'handled'")
	w.want("nothing left", end(), "")
}

func TestStoppingARoom(t *testing.T) {
	w := newWorld(t, "Ada", "Bea", "Cy")
	room := w.open("Hello.", "Ada", "Bea")
	w.sees("Ada", room)
	w.exec("UPDATE members SET problem = '{}' WHERE conversation_id = $1 AND person_id = $2", room, w.ids["Ada"])
	for range 2 {
		w.must(w.rooms.Stop(t.Context(), room))
	}
	w.want("stopped", w.wakes(room), "")
	w.want("one event", fmt.Sprint(w.count("SELECT count(*) FROM events WHERE kind = 'stopped'")), "1")
	w.want("unseen stays", fmt.Sprint(w.count("SELECT count(*) FROM deliveries d JOIN events e ON e.id = d.event_id WHERE d.state = 'pending' AND e.kind = 'message'")), "1")
	if list, err := w.rooms.List(t.Context(), false); err != nil || len(list) != 1 || list[0].Agents[0].Problem != nil || !list[0].NextAt.IsZero() {
		t.Errorf("listed %+v %v", list, err)
	}
	// Only what comes afterwards wakes anybody, whoever it is from.
	w.must(w.user(room, "Go on, Bea.", "Bea"))
	w.want("Bea goes on", w.wakes(room), "Bea 3s")
	if res := w.passes("Ada", w.main("Ada"), room.String(), "Remember."); res.Refused {
		t.Errorf("a pass: %+v", res)
	}
	w.want("and Ada", w.wakes(room), "Ada 0s, Bea 3s")
	w.rest()
	w.must(w.rooms.Stop(t.Context(), room))
	w.want("nothing to stop", fmt.Sprint(w.count("SELECT count(*) FROM events WHERE kind = 'stopped'")), "1")

	// In one that is put away nobody wakes, until somebody goes on there.
	w.must(w.rooms.Archive(t.Context(), room))
	w.must(w.rooms.Invite(t.Context(), room, w.ids["Cy"]))
	w.want("put away", w.wakes(room), "")
	if res := w.passes("Ada", w.main("Ada"), room.String(), "Remember more."); res.Refused {
		t.Errorf("a pass: %+v", res)
	}
	w.want("taken up again", w.wakes(room)+listed(w, true), "Ada 0s")
}

// What the user said wakes whom it is for, as long as nobody has seen it. What agents
// said does not, nor what one of them has taken up already.
func TestAStopTakesNoWordBack(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	room := w.open("Hello.", "Ada", "Bea")
	w.rest()
	stop := func(stops, wakes string) {
		t.Helper()
		w.must(w.rooms.Stop(t.Context(), room))
		w.want("stops", fmt.Sprint(w.count("SELECT count(*) FROM events WHERE kind = 'stopped'")), stops)
		w.want("who wakes", w.wakes(room), wakes)
	}
	w.must(w.toAll(room, "Paint the wall."))
	stop("0", "Ada 3s, Bea 3s")
	w.sees("Ada", room)
	stop("1", "")
	w.rest()

	w.says("Ada", room, "Which colour?", "Bea")
	w.sees("Bea", room)
	w.says("Ada", room, "And why?", "Bea")
	w.must(w.user(room, "Only the door, I mean.", "Bea"))
	w.sees("Ada", room) // in passing: it was not for Ada
	stop("2", "Bea 3s")
	w.want("for that alone", fmt.Sprint(w.count("SELECT count(*) FROM deliveries WHERE state = 'pending' AND wakes")), "1")
	stop("2", "Bea 3s")
	w.rest()

	w.must(w.nudge(room, "Ada"))
	stop("2", "Ada 0s")
	w.must(w.rooms.Archive(t.Context(), room))
	w.want("put away", w.wakes(room), "")
}

// Stopping an agent in its main conversation stops it nowhere else.
func TestStoppingAMainConversation(t *testing.T) {
	w := newWorld(t, "Ada")
	home, room := w.main("Ada"), w.open("Hello.", "Ada")
	stop := func() int {
		t.Helper()
		w.must(w.rooms.Stop(t.Context(), home))
		return w.count("SELECT count(*) FROM events WHERE kind = 'stopped' AND conversation_id = $1", home)
	}
	if n := stop(); n != 0 {
		t.Errorf("%d stops of one that rests", n)
	}
	w.must(w.user(home, "Paint the wall."))
	w.sees("Ada", home)
	if n := stop(); n != 1 || w.wakes(home) != "" || w.wakes(room) != "Ada 3s" {
		t.Errorf("%d stops; at home %q wakes, in the room %q", n, w.wakes(home), w.wakes(room))
	}
	w.must(w.user(home, "Paint the door."))
	if n := stop(); n != 1 {
		t.Errorf("%d stops while nothing goes on", n)
	}
	w.want("it goes on", w.wakes(home), "Ada 3s")
	w.want("what it wakes for", fmt.Sprint(w.count("SELECT count(*) FROM deliveries d JOIN members m ON m.id = d.member_id WHERE m.conversation_id = $1 AND d.wakes AND d.state = 'pending'", home)), "1")
	w.must(w.people.SayGoodbye(t.Context(), w.ids["Ada"], "Farewell.", "UTC"))
	if err := w.rooms.Stop(t.Context(), home); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("stopped while it says goodbye: %v", err)
	}
}

func TestComingAndGoing(t *testing.T) {
	w := newWorld(t, "Ada", "Bea", "Cy")
	room := w.open("Hello.", "Ada", "Bea")
	member := func(name string) (id uuid.UUID) {
		w.must(w.pool.QueryRow(t.Context(), "SELECT id FROM members WHERE conversation_id = $1 AND person_id = $2", room, w.ids[name]).Scan(&id))
		return id
	}
	pending := func(name string) string {
		return fmt.Sprint(w.count("SELECT count(*) FROM deliveries WHERE member_id = $1 AND state = 'pending'", member(name)))
	}
	w.rest()
	for range 2 {
		w.must(w.rooms.Invite(t.Context(), room, w.ids["Cy"]))
	}
	w.want("invited", w.wakes(room), "Cy 0s")
	w.want("the others hear of it", pending("Ada"), "1")
	cy := member("Cy")
	w.rest()

	w.must(w.user(room, "Hello, Cy.", "Ada", "Cy"))
	for range 2 {
		w.must(w.rooms.Remove(t.Context(), room, w.ids["Cy"]))
	}
	w.want("removed", w.wakes(room), "Ada 3s")
	stands, err := rooms.Stand(t.Context(), w.pool, cy, member("Ada"))
	if err != nil || !stands[cy].Out || stands[cy].Halted == 0 || stands[member("Ada")] != (rooms.Standing{}) {
		t.Errorf("they stand %+v %v", stands, err)
	}
	w.must(w.user(room, "Without Cy."))
	w.want("Cy hears nothing", pending("Cy"), "1")
	if err := w.user(room, "Cy?", "Cy"); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("to one that is not there: %v", err)
	}
	w.must(w.user(room, "Cy, Bea?", "Cy", "Bea"))

	// An agent brings it back, as the same member. It has not heard two.
	res := w.as("Ada", room, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.Invite(ctx, tx, "cy")
	})
	if res.Refused || res.Name != "Cy" || member("Cy") != cy {
		t.Errorf("invited %+v", res)
	}
	joined := int64(w.count("SELECT max(id) FROM events WHERE kind = 'joined'"))
	missed := w.as("Cy", room, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.Before(ctx, tx, joined)
	})
	w.want("what Cy missed", texts(missed), "Hello.|Without Cy.|Cy, Bea?")
	for name, want := range map[string]string{"cy": "room_there", "Kim": "room_there", "Dora": "room_unknown"} {
		if res := w.as("Ada", room, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
			return c.Invite(ctx, tx, name)
		}); !res.Refused || res.Say != want {
			t.Errorf("invite %s: %+v", name, res)
		}
	}
	w.rest()
	w.must(w.rooms.Remove(t.Context(), room, w.ids["Bea"]))
	w.must(w.toAll(room, "Who is there?"))
	if got := w.wakes(room); strings.Contains(got, "Bea") || strings.Count(got, ",") != 1 {
		t.Errorf("after Bea was removed: %s", got)
	}

	w.must(w.rooms.Rename(t.Context(), room, " About\npaint [x] "))
	w.want("renamed", listed(w, false), "About paint (x)")
	for name, err := range map[string]error{
		"the user goes":   w.rooms.Remove(t.Context(), room, w.count2("SELECT id FROM persons WHERE kind = 'user'")),
		"no name":         w.rooms.Rename(t.Context(), room, " \n"),
		"a long name":     w.rooms.Rename(t.Context(), room, strings.Repeat("x", 81)),
		"no room":         w.rooms.Stop(t.Context(), uuid.New()),
		"no room at all":  w.rooms.Rename(t.Context(), w.main("Ada"), "Home"),
		"nobody known":    w.rooms.Invite(t.Context(), room, uuid.New()),
		"open with none":  w.rooms.Open(t.Context(), rooms.Opening{ID: uuid.New(), Text: "Hello."}),
		"open with other": w.rooms.Open(t.Context(), rooms.Opening{ID: uuid.New(), With: []uuid.UUID{w.ids["Ada"], uuid.New()}, Text: "Hello."}),
		"open silently":   w.rooms.Open(t.Context(), rooms.Opening{ID: uuid.New(), With: w.of("Ada")}),
	} {
		if !errors.Is(err, rooms.ErrInvalid) && !errors.Is(err, rooms.ErrNobody) {
			t.Errorf("%s: %v", name, err)
		}
	}
	w.want("nothing was left behind", listed(w, false), "About paint (x)")
	w.want("coming and going is not unread", fmt.Sprint(w.count("SELECT count(*) FROM events WHERE kind = 'message' AND author_id IN (SELECT m.id FROM members m JOIN agents a ON a.person_id = m.person_id)")), "0")
	if list, _ := w.rooms.List(t.Context(), false); list[0].Unread != 0 {
		t.Errorf("unread %d", list[0].Unread)
	}
}

func (w *world) count2(sql string) (id uuid.UUID) {
	w.t.Helper()
	w.must(w.pool.QueryRow(w.t.Context(), sql).Scan(&id))
	return id
}

func listed(w *world, archived bool) string {
	w.t.Helper()
	list, err := w.rooms.List(w.t.Context(), archived)
	w.must(err)
	var out []string
	for _, r := range list {
		out = append(out, r.Topic)
	}
	return strings.Join(out, "|")
}

func texts(r rooms.Result) string {
	var out []string
	for _, l := range r.Page.Lines {
		out = append(out, l.Text)
	}
	return strings.Join(out, "|")
}

func TestARoomIsOpenedOnceAndPutAway(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	o := rooms.Opening{ID: uuid.New(), With: w.of("Ada", "Ada"), Text: "Which colour shall we paint the kitchen? It gets little light.\nThink about it."}
	for range 2 {
		w.must(w.rooms.Open(t.Context(), o))
	}
	w.want("messages", fmt.Sprint(w.count("SELECT count(*) FROM events WHERE conversation_id = $1", o.ID)), "1")
	w.want("called", listed(w, false), "Which colour shall we paint the kitchen…")
	w.clock.Advance(time.Minute)
	other := w.open("Later.", "Bea")
	w.want("the latest first", listed(w, false), "Later.|Which colour shall we paint the kitchen…")
	w.must(w.rooms.SetPinned(t.Context(), other, true))
	w.want("pinned", fmt.Sprint(w.room(other).Pinned), "true")
	w.must(w.rooms.Archive(t.Context(), other))
	w.must(w.rooms.Archive(t.Context(), other))
	if err := w.rooms.SetPinned(t.Context(), other, true); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("an archived room is pinned: %v", err)
	}
	w.want("listed", listed(w, false), "Which colour shall we paint the kitchen…")
	w.want("archived", listed(w, true), "Later.")
	w.want("nobody wakes there", w.wakes(other), "")
	w.must(w.user(other, "Now."))
	w.want("back", listed(w, false), "Later.|Which colour shall we paint the kitchen…")
	w.want("and awake", w.wakes(other), "Bea 3s")
	w.want("not pinned again", fmt.Sprint(w.room(other).Pinned), "false")

	// Put back on the list by hand, nobody wakes there, not for what was stopped nor for
	// what came meanwhile.
	w.must(w.rooms.Archive(t.Context(), other))
	w.must(w.rooms.Invite(t.Context(), other, w.of("Ada")[0]))
	w.says("Bea", other, "Blue it is.", "Ada")
	events := w.count("SELECT count(*) FROM events WHERE conversation_id = $1", other)
	for range 2 {
		w.must(w.rooms.Unarchive(t.Context(), other))
	}
	w.want("on the list", listed(w, false), "Later.|Which colour shall we paint the kitchen…")
	w.want("nobody wakes", w.wakes(other), "")
	w.want("nothing is said of it", fmt.Sprint(w.count("SELECT count(*) FROM events WHERE conversation_id = $1", other)-events), "0")
	if err := w.rooms.Unarchive(t.Context(), w.main("Ada")); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("a main conversation: %v", err)
	}
}

func TestAgentsOpenRoomsButNotWithoutEnd(t *testing.T) {
	w := newWorld(t, "Ada", "Bea", "Rob")
	w.exec("UPDATE persons SET name = 'Bea' WHERE name = 'Rob'") // from before names had to differ
	res := w.opens("Ada", " The [garden] ", "Bea", "Kim", "bea (2)")
	if res.Refused || res.Room.Topic != "The (garden)" || !slices.Equal(res.Names, []string{"Bea", "Bea (2)"}) {
		t.Fatalf("opened %+v", res)
	}
	list, err := w.rooms.List(t.Context(), false)
	w.must(err)
	if len(list) != 1 || len(list[0].Agents) != 3 || list[0].Unread != 1 || !strings.HasPrefix(list[0].ID.String(), res.Room.ID) {
		t.Fatalf("rooms %+v", list)
	}
	if got := w.wakes(list[0].ID); got != "Bea 0s, Bea 0s" {
		t.Errorf("wakes %s", got)
	}
	// It has its own words before it when it wakes there itself.
	w.want("it gets its own words", fmt.Sprint(w.count("SELECT count(*) FROM deliveries WHERE NOT wakes AND state = 'pending'")), "1")

	for topic, with := range map[string][]string{"": {"Bea"}, strings.Repeat("x", 81): {"Bea"}, "Who": {"Dora"}} {
		if res := w.opens("Ada", topic, with...); !res.Refused {
			t.Errorf("%q with %v: %+v", topic, with, res)
		}
	}
	w.clock.Advance(time.Second)
	w.opens("Ada", "Two", "Bea")
	w.clock.Advance(time.Second)
	w.opens("Ada", "Three", "Bea")
	if res := w.opens("Ada", "Four", "Bea"); !res.Refused || res.Say != "room_too_many" {
		t.Errorf("the fourth: %+v", res)
	}
	w.want("rooms", listed(w, false), "Three|Two|The (garden)")
	// Where it goes on alone it wakes nobody else, so there is nothing to bound.
	if res := w.opens("Ada", "Alone", "Ada", "Kim"); res.Refused || res.Say != "room_opened_alone" {
		t.Errorf("alone: %+v", res)
	}
	if res := w.opens("Bea", "Hers", "Ada"); res.Refused {
		t.Errorf("another agent: %+v", res)
	}
	w.must(w.user(w.main("Bea"), "Hello.")) // anywhere
	if res := w.opens("Ada", "Four", "Bea"); res.Refused {
		t.Errorf("after the user spoke: %+v", res)
	}
}

func TestPassingOn(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	room := w.open("Hello.", "Ada", "Bea")
	w.rest()
	res := w.passes("Ada", room, "", "Kim likes blue.")
	if res.Refused || res.Say != "passed_to_main" {
		t.Fatalf("passed %+v", res)
	}
	w.want("she wakes at home", w.wakes(w.main("Ada")), "Ada 0s")
	w.want("and nobody here", w.wakes(room), "")
	w.want("nobody else hears", fmt.Sprint(w.count("SELECT count(*) FROM deliveries WHERE state = 'pending'")), "1")
	w.rest()
	home := w.main("Ada")
	for _, id := range []string{"", "0", uuid.NewString(), room.String()[:7]} {
		if res := w.passes("Ada", home, id, "Blue it is."); !res.Refused {
			t.Errorf("to %q: %+v", id, res)
		}
	}
	for i := range 7 {
		w.passes("Ada", home, strings.ToUpper(room.String()[:8]), fmt.Sprint("Blue ", i))
		w.want(fmt.Sprint("into the room ", i), w.wakes(room), "Ada 0s")
		w.rest()
	}
	w.want("nor does what goes out wait", w.passes("Bea", room, "", "Slow.").Say+" "+w.wakes(w.main("Bea")), "passed_to_main Bea 0s")

	if got := texts(w.history("Ada", home, room.String(), 0)); strings.Contains(got, "Slow.") || !strings.Contains(got, "Kim likes blue.") {
		t.Errorf("Ada reads %s", got)
	}
	if got := texts(w.history("Bea", room, "", 0)); got != "Hello.|Slow." {
		t.Errorf("Bea reads %s", got)
	}
}

// What was found out in a room gets back to the one that asked for it, wakes the agent
// there once, and stands in both. Who is not in that one goes to their main conversation.
func TestWhatComesBackToWhereARoomWasOpened(t *testing.T) {
	w := newWorld(t, "Ada", "Bea", "Cyd")
	asks := w.open("Hello.", "Ada", "Bea")
	w.rest()
	opened := w.as("Ada", asks, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.Open(ctx, tx, "Aside", []string{"Cyd"}, "Which blue?", rooms.Place{})
	})
	if opened.Refused {
		t.Fatalf("opened %+v", opened)
	}
	var aside uuid.UUID
	w.must(w.pool.QueryRow(t.Context(), "SELECT id FROM conversations WHERE topic = 'Aside'").Scan(&aside))
	w.rest()
	w.want("back", w.passes("Ada", aside, "", "Navy.").Say, "passed_to_room")
	w.want("she wakes where she asked", w.wakes(asks), "Ada 0s")
	w.want("and not here", w.wakes(aside)+w.wakes(w.main("Ada")), "")
	w.want("it is told once", fmt.Sprint(w.count("SELECT count(*) FROM deliveries WHERE state = 'pending'")), "1")
	for _, room := range []uuid.UUID{asks, aside} {
		if got := texts(w.history("Ada", room, "", 0)); !strings.Contains(got, "Navy.") {
			t.Errorf("Ada reads %s", got)
		}
	}
	w.want("nobody else reads it", texts(w.history("Bea", asks, "", 0)), "Hello.")
	w.rest()
	w.want("Cyd was not asked there", w.passes("Cyd", aside, "", "Navy.").Say+" "+w.wakes(w.main("Cyd")), "passed_to_main Cyd 0s")
	w.want("nor may she say it there", w.passes("Cyd", aside, asks.String(), "Navy.").Say, "room_none")
	w.want("to the main one by its name", w.passes("Ada", aside, "main", "Navy.").Say, "passed_to_main")

	w.rest()
	archive := func(room uuid.UUID) func(context.Context, rooms.Call, pgx.Tx) (rooms.Result, error) {
		return func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
			res, _, err := c.Archive(ctx, tx, room.String())
			return res, err
		}
	}
	w.want("not hers", w.as("Cyd", aside, archive(asks)).Say, "room_none")
	w.want("another one of hers", w.as("Ada", aside, archive(asks)).Say, "room_archived")
	w.want("archived", listed(w, true), "Hello.")

	// In the one it is in it goes on with what it is at, and nobody else does.
	w.must(w.toAll(aside, "Navy?"))
	w.want("both are to wake", w.wakes(aside), "Ada 3s, Cyd 3s")
	w.want("the one she is in", w.as("Ada", aside, archive(aside)).Say, "room_archived")
	stands := func(name string) rooms.Standing {
		id := w.count2("SELECT m.id FROM members m JOIN persons p ON p.id = m.person_id WHERE m.conversation_id = '" + aside.String() + "' AND p.name = '" + name + "'")
		all, err := rooms.Stand(t.Context(), w.pool, id)
		w.must(err)
		return all[id]
	}
	if ada, cyd := stands("Ada"), stands("Cyd"); ada.Out || ada.Halted != 0 || cyd.Halted == 0 {
		t.Errorf("Ada stands %+v and Cyd %+v", ada, cyd)
	}
	w.says("Ada", aside, "Navy it is.", "Cyd")
	if got := w.wakes(aside); strings.Contains(got, "Cyd") {
		t.Errorf("wakes there: %s", got)
	}
}

func TestHistoryIsReadInPages(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	room := w.open("Hello.", "Ada")
	var want []string
	for i := range 60 {
		w.must(w.user(room, fmt.Sprintf("%d\nsecond line %s", i, strings.Repeat("x", i*8)), "Ada"))
		want = append(want, fmt.Sprint(i))
	}
	w.must(w.user(room, strings.Repeat("long", 5_500), "Ada"))
	var got []string
	before, pages := int64(0), 0
	for {
		res := w.history("Ada", w.main("Ada"), room.String()[:8], before)
		size := 0
		var some []string
		for _, l := range res.Page.Lines {
			size += len([]rune(l.Text))
			first, rest, _ := strings.Cut(l.Text, "\n")
			if rest != "" && !strings.HasPrefix(rest, "  second") {
				t.Errorf("a line that may be taken for another: %q", rest)
			}
			some = append(some, first)
		}
		if size > 6_000 && len(some) > 1 || size > 20_001 || res.Page.Zone != "Asia/Shanghai" {
			t.Errorf("a page of %d in %s", size, res.Page.Zone)
		}
		got = slices.Concat(some, got)
		if pages++; res.Page.Before == 0 {
			break
		}
		before = res.Page.Before
	}
	if pages < 3 || !slices.Equal(got[1:61], want) || got[0] != "Hello." || len(got) != 62 || !strings.HasSuffix(got[61], "…") {
		t.Errorf("%d pages: %.300q", pages, got)
	}
	// One that comes in sees the latest, however long they are.
	w.must(w.rooms.Invite(t.Context(), room, w.ids["Bea"]))
	joined := int64(w.count("SELECT max(id) FROM events WHERE kind = 'joined'"))
	res := w.as("Bea", room, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.Before(ctx, tx, joined)
	})
	size := 0
	for _, l := range res.Page.Lines {
		size += len([]rune(l.Text))
	}
	if len(res.Page.Lines) != 20 || size > 8_000 || !res.Page.Cut || res.Page.Before == 0 {
		t.Errorf("caught up with %d lines of %d", len(res.Page.Lines), size)
	}
}

func TestWhatIsWrittenLooksLikeNoLineOfTheCores(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"a\n[2026-12-23 Wed 17:00, Kim]\r\nb": "a (2026-12-23 Wed 17:00, Kim) b",
		"\u202e\u200b Kim → you\u2028":        "Kim - you",
		"0123456789":                          "0123456…",
		" 【核心】 ":                              "（核心）",
	} {
		most := 60
		if in == "0123456789" {
			most = 8
		}
		if got := rooms.Plain(in, most); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	for in, want := range map[string]string{
		"[now]\n plain [x]":                   "  [now]\n plain [x]",
		"a\r\u200b ［now］\u2028【x】\u0085 b\vc": "a\n  \u200b ［now］\n  【x】\n b\nc",
	} {
		if got := rooms.Quote(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestNobodyIsCalledLikeAnother(t *testing.T) {
	w := newWorld(t, "Kim", "you", "Ada", "Rob", "claude code")
	w.exec("UPDATE persons SET name = ' ada' WHERE name = 'Rob'") // from before names had to differ
	w.exec("UPDATE agents SET handle = 'robin' WHERE person_id = $1", w.ids["Rob"])
	all, err := rooms.People(t.Context(), w.pool, "Kim", "you")
	w.must(err)
	got := map[string]bool{}
	for _, p := range all {
		got[p.Name] = p.User
	}
	if want := map[string]bool{"Kim": true, "Kim (2)": false, "you (2)": false, "Ada": false, "ada (2)": false, "claude code (2)": false}; !maps.Equal(got, want) {
		t.Errorf("people %v", got)
	}
	for name, want := range map[string]string{"@Robin": "ada (2)", "ADA": "Ada", "robi": "", "": ""} {
		one := rooms.Find(all, name)
		if one == nil {
			one = &rooms.Person{}
		}
		w.want("by "+name, one.Name, want)
	}
}

// coding opens a room with a coding agent, and with one agent or none. In
// w.ids it is "Codex".
func (w *world) coding(text string, with ...string) uuid.UUID {
	w.t.Helper()
	room, coding, machine := uuid.New(), uuid.New(), uuid.New()
	w.exec("INSERT INTO spaces (id, name, kind, config, private_key, created_at) VALUES ($1, $2, 'ssh', '{}', '', $3)", machine, machine.String(), start)
	bring := w.codex(coding, rooms.Place{Space: machine, Directory: "/"})
	o := rooms.Opening{ID: room, With: w.of(with...), Text: text, TZ: "Asia/Shanghai"}
	w.must(w.rooms.OpenCoding(w.t.Context(), o, bring))
	o.Text = "Not said."
	w.must(w.rooms.OpenCoding(w.t.Context(), o, bring)) // once
	w.ids["Codex"] = coding
	return room
}

// codex is a coding agent that comes to work somewhere.
func (w *world) codex(id uuid.UUID, at rooms.Place) rooms.Coming {
	return rooms.Coming{ID: id, Place: at, Make: func(tx pgx.Tx) error {
		_, err := tx.Exec(w.t.Context(), `INSERT INTO coding_agents (id, vendor, space_id, space_name, directory, model, effort, permission, language, created_at)
			VALUES ($1, 'codex', $2, 'Laptop', $3, '', '', 'config', 'en', $4)`, id, at.Space, at.Directory, start)
		return err
	}}
}

// hears is what the coding agent has not taken; what is not for it is in
// brackets.
func (w *world) hears() string {
	w.t.Helper()
	rows, err := w.pool.Query(w.t.Context(), `SELECT CASE WHEN d.wakes THEN e.payload->>'text' ELSE '(' || (e.payload->>'text') || ')' END
		FROM deliveries d JOIN members m ON m.id = d.member_id JOIN events e ON e.id = d.event_id
		WHERE m.coding_agent_id = $1 AND d.state = 'pending' ORDER BY e.id`, w.ids["Codex"])
	w.must(err)
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	w.must(err)
	return strings.Join(out, " ")
}

// sees has somebody take up all that waits for them there, and stay awake.
func (w *world) sees(name string, room uuid.UUID) {
	w.t.Helper()
	w.exec("UPDATE deliveries d SET state = 'seen' FROM members m WHERE m.id = d.member_id AND m.conversation_id = $1 AND COALESCE(m.person_id, m.coding_agent_id) = $2 AND d.state = 'pending'", room, w.ids[name])
}

// given is a process of the coding agent's that was given all the user has said, and
// has yet to say that it took it.
func (w *world) given() {
	w.t.Helper()
	w.exec("UPDATE coding_agents SET process_id = 'p', state = (SELECT jsonb_build_object('given', jsonb_agg(split_part(request_id, ':', 2))) FROM events WHERE request_id LIKE 'user:%' OR request_id LIKE 'nudge:%')")
}

// tool is a coding agent's call of a tool.
func (w *world) tool(id string, do func(ctx context.Context, c rooms.CodingCall, tx pgx.Tx) (rooms.Result, error)) rooms.Result {
	w.t.Helper()
	c := rooms.CodingCall{Coding: w.ids["Codex"], ID: id, Now: w.clock.Now(), User: "the user", Self: "you"}
	var res rooms.Result
	w.must(pgx.BeginFunc(w.t.Context(), w.pool, func(tx pgx.Tx) (err error) {
		res, err = do(w.t.Context(), c, tx)
		return err
	}))
	return res
}

func (w *world) codexSays(text string, to ...string) rooms.Result {
	w.t.Helper()
	w.calls++
	return w.tool(fmt.Sprint(w.calls), func(ctx context.Context, c rooms.CodingCall, tx pgx.Tx) (rooms.Result, error) {
		return c.Say(ctx, tx, text, to, nil)
	})
}

func (w *world) listed() rooms.Room {
	w.t.Helper()
	list, err := w.rooms.List(w.t.Context(), false)
	if err != nil || len(list) != 1 {
		w.t.Fatalf("rooms %+v %v", list, err)
	}
	return list[0]
}

// Alone with the user, it hears whatever they say.
func TestARoomWithACodingAgent(t *testing.T) {
	w := newWorld(t, "Ada")
	ctx, room := t.Context(), w.coding("Fix the door.")
	if err := w.user(room, "Ada, look at this.", "Ada"); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("said to one who is not there: %v", err)
	}
	w.must(w.user(room, "And the window."))
	w.must(w.user(room, "Both.", "Codex"))
	w.want("it hears", w.hears(), "Fix the door. And the window. Both.")
	if n := w.count("SELECT count(*) FROM pending_wakes"); n != 0 {
		t.Errorf("%d agents wake", n)
	}
	if got := w.history("Ada", w.main("Ada"), room.String()[:8], 0); len(got.Page.Lines) != 0 {
		t.Errorf("an agent read %+v", got)
	}

	// What it says is news to the user, as an agent's is.
	w.clock.Advance(time.Hour)
	w.want("said", w.codexSays("Fixed.").Say, "coding_said")
	if r := w.listed(); r.Unread != 1 || !r.LastAt.Equal(w.clock.Now()) || r.Topic != "Fix the door." || len(r.Agents) != 0 || r.Recipient != w.ids["Codex"] {
		t.Errorf("room %+v", r)
	}

	w.exec("UPDATE coding_agents SET problem = '{}'")
	w.must(w.rooms.Stop(ctx, room))
	w.want("what it was not given is not taken back", w.hears(), "Fix the door. And the window. Both.")
	w.given()
	w.must(w.rooms.Stop(ctx, room))
	w.want("after the stop it hears", w.hears(), "(Fix the door.) (And the window.) (Both.)")
	w.exec("UPDATE coding_agents SET stopping_at = now()")
	w.want("while it stops it says", w.codexSays("Still here.").Say, "coding_say_stopped")
	w.exec("UPDATE coding_agents SET stopping_at = NULL")
	w.calls -= 2
	w.want("what it has said and says again", w.codexSays("Fixed.").Say, "coding_said") // the answer to it got lost
	w.calls++
	w.must(w.user(room, "Go on."))
	if n := w.count("SELECT count(*) FROM coding_agents WHERE problem IS NULL AND stopping_at IS NULL"); n != 1 {
		t.Error("it does not try again")
	}
	w.exec("DELETE FROM spaces")
	if err := w.user(room, "Hello?"); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("said with the Space gone: %v", err)
	}
	w.must(w.rooms.Rename(ctx, room, "The door"))
	w.must(w.rooms.Archive(ctx, room))
}

// Whoever is named and is not there comes with the message, or neither does. Where the
// room works is said once.
func TestWhoIsNamedComesWithTheMessage(t *testing.T) {
	w := newWorld(t, "Ada", "Bob", "Cy")
	ctx, room := t.Context(), w.coding("Fix the door.")
	first := w.listed().Place
	here, elsewhere := rooms.Place{Space: first.Space, Directory: first.Directory}, rooms.Place{Space: first.Space, Directory: "/srv"}
	stands := func(what, who string, said int) {
		t.Helper()
		var there []string
		rows, err := w.pool.Query(ctx, `SELECT COALESCE(p.name, c.vendor) FROM members m LEFT JOIN persons p ON p.id = m.person_id LEFT JOIN coding_agents c ON c.id = m.coding_agent_id
			WHERE m.conversation_id = $1 AND m.left_at IS NULL AND p.kind IS DISTINCT FROM 'user' ORDER BY 1`, room)
		w.must(err)
		there, err = pgx.CollectRows(rows, pgx.RowTo[string])
		w.must(err)
		w.want(what+" there are", strings.Join(there, " "), who)
		if n := w.count("SELECT count(*) FROM events WHERE conversation_id = '" + room.String() + "' AND kind = 'message'"); n != said {
			t.Errorf("%s %d things were said, want %d", what, n, said)
		}
	}
	id := uuid.New()
	says := func(m rooms.Said) error {
		m.Conversation, m.Text = room, "Look."
		if m.ID == uuid.Nil {
			m.ID = uuid.New()
		}
		return pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error { return rooms.Say(ctx, tx, m, w.clock.Now()) })
	}
	w.clock.Advance(time.Minute)
	for name, m := range map[string]rooms.Said{
		"two agents beside a coding agent": {Joining: w.of("Ada", "Bob")},
		"somebody unknown":                 {Joining: []uuid.UUID{uuid.New()}},
		"no file":                          {Joining: w.of("Ada"), Files: []uuid.UUID{uuid.New()}},
	} {
		if err := says(m); err == nil {
			t.Errorf("%s: it was said", name)
		}
		stands(name, "codex", 1)
	}
	for range 2 { // sent twice it is said once
		w.must(says(rooms.Said{ID: id, Joining: w.of("Ada")}))
	}
	stands("after she is named", "Ada codex", 2)
	w.want("she", w.wakes(room), "Ada 3s")
	w.want("the coding agent hears", w.hears(), "Fix the door. (Look.)")

	// With all of them gone the user speaks to nobody, until they name somebody.
	w.must(w.rooms.Remove(ctx, room, w.ids["Codex"]))
	w.must(w.rooms.Remove(ctx, room, w.ids["Ada"]))
	if err := says(rooms.Said{}); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("said to nobody: %v", err)
	}
	w.must(w.rooms.Archive(ctx, room))
	bad := w.codex(uuid.New(), elsewhere)
	if err := says(rooms.Said{Joining: w.of("Ada"), JoiningCoding: &bad}); !errors.Is(err, rooms.ErrPlaced) {
		t.Errorf("one that works elsewhere: %v", err)
	}
	stands("after that", "", 2)
	good := w.codex(uuid.New(), here)
	w.must(says(rooms.Said{Joining: w.of("Ada"), JoiningCoding: &good}))
	stands("in the end", "Ada codex", 3)
	if r := w.listed(); r.Place != first || r.Recipient != w.ids["Ada"] {
		t.Errorf("the room is %+v", r)
	}

	// Only once its Space is gone can the room work elsewhere.
	other := uuid.New()
	w.exec("INSERT INTO spaces (id, name, kind, config, private_key, created_at) VALUES ($1, 'Other', 'ssh', '{}', '', $2)", other, start)
	if err := w.rooms.SetPlace(ctx, room, rooms.Place{Space: other, Directory: "/"}); !errors.Is(err, rooms.ErrPlaced) {
		t.Errorf("another place: %v", err)
	}
	w.exec("DELETE FROM spaces WHERE id = $1", here.Space)
	w.must(w.rooms.SetPlace(ctx, room, rooms.Place{Space: other, Directory: "/new"}))
	if at := w.listed().Place; at.Name != "Other" || at.Directory != "/new" {
		t.Errorf("it works at %+v", at)
	}
	stands("then the coding agent, which cannot work there,", "Ada", 3)
}

// Who may meet, and whom the user speaks to without naming anybody.
func TestAnAgentJoinsACodingAgent(t *testing.T) {
	w := newWorld(t, "Ada", "Bob")
	ctx := t.Context()
	if err := w.rooms.OpenCoding(ctx, rooms.Opening{ID: uuid.New(), Text: "All of you.", With: w.of("Ada", "Bob")}, w.codex(uuid.New(), rooms.Place{})); err == nil {
		t.Error("a room with two agents and a coding agent")
	}
	if err := w.rooms.OpenCoding(ctx, rooms.Opening{ID: uuid.New(), Text: "Hello.", With: []uuid.UUID{uuid.New()}}, rooms.Coming{}); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("opened with nobody: %v", err)
	}

	room := w.coding("Fix the door.")
	hears := func(what, who string) {
		t.Helper()
		w.want(what+" the user speaks to", w.listed().Recipient.String(), w.ids[who].String())
	}
	w.clock.Advance(time.Minute)
	w.must(w.rooms.Invite(ctx, room, w.ids["Ada"]))
	w.must(w.rooms.Invite(ctx, room, w.ids["Ada"]))
	w.want("invited", w.wakes(room), "Ada 0s")
	if err := w.rooms.Invite(ctx, room, w.ids["Bob"]); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("invited a second: %v", err)
	}
	hears("after one came in", "Codex")
	w.exec("DELETE FROM spaces")
	hears("with the Space gone", "Ada")
	w.rest()
	w.must(w.user(room, "Ada, can you see it?"))
	w.want("with the Space gone", w.wakes(room), "Ada 3s")
	if err := w.user(room, "Codex?", "Codex"); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("said to one whose Space is gone: %v", err)
	}
	w.want("to one whose Space is gone", w.says("Ada", room, "Go on.", "Codex").Say, "room_coding_shut")
	w.must(w.rooms.Archive(ctx, room))

	room = w.coding("Paint the door.", "Ada")
	w.want("opened", w.wakes(room), "Ada 3s")
	hears("when both came with the room", "Ada")
	w.must(w.rooms.Remove(ctx, room, w.ids["Ada"]))
	hears("when the agent is gone", "Codex")
	w.clock.Advance(time.Minute)
	w.must(w.rooms.Invite(ctx, room, w.ids["Ada"]))
	hears("when it is back", "Codex")
	w.must(w.rooms.Remove(ctx, room, w.ids["Ada"]))
	w.must(w.rooms.Invite(ctx, room, w.ids["Bob"]))
	hears("when another is there", "Codex")
	w.want("an agent invites", w.as("Bob", room, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.Invite(ctx, tx, "Ada")
	}).Say, "room_coding_there")
	if others := w.as("Bob", room, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (r rooms.Result, err error) {
		r.People, err = c.Others(ctx, tx)
		return r, err
	}).People; len(others) != 0 {
		t.Errorf("it could bring %+v", others)
	}
}

// joins has an agent come into a room by itself, from its main conversation.
func (w *world) joins(name string, room uuid.UUID) rooms.Result {
	w.t.Helper()
	return w.as(name, w.main(name), func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.Join(ctx, tx, room.String()[:8])
	})
}

// shut asks for a room in all the ways an agent has, and wants the answers there are
// for a room that does not exist.
func (w *world) shut(what, name string, room uuid.UUID) {
	w.t.Helper()
	list := w.as(name, w.main(name), func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.List(ctx, tx, false)
	})
	if len(list.Agentless) != 0 || list.Alone != 0 || slices.ContainsFunc(list.Listed, func(l rooms.Listed) bool { return strings.HasPrefix(room.String(), l.ID) }) {
		w.t.Errorf("%s: %s has it listed: %+v", what, name, list)
	}
	if got, want := w.joins(name, room), w.joins(name, uuid.New()); !got.Refused || !reflect.DeepEqual(got, want) {
		w.t.Errorf("%s: %s joins: %+v, want %+v", what, name, got, want)
	}
	if got, want := w.history(name, w.main(name), room.String(), 0), w.history(name, w.main(name), uuid.NewString(), 0); !got.Refused || !reflect.DeepEqual(got, want) {
		w.t.Errorf("%s: %s reads: %+v, want %+v", what, name, got, want)
	}
}

func TestARoomWithoutAnAgent(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	lets := func(name string, sees bool) {
		t.Helper()
		w.must(w.people.SetSeesAgentless(t.Context(), w.ids[name], sees))
	}
	room := w.coding("Fix the door.")
	w.shut("nobody was let", "Ada", room)
	lets("Ada", true)
	w.shut("another was let", "Bea", room)
	list := w.as("Ada", w.main("Ada"), func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.List(ctx, tx, false)
	})
	if list.Say != "rooms_listed" || list.Alone != 1 || len(list.Agentless) != 1 || !list.Agentless[0].Coding {
		t.Errorf("listed %+v", list)
	}
	w.want("read", texts(w.history("Ada", w.main("Ada"), room.String(), 0)), "Fix the door.")
	w.want("reading brings it nowhere", w.passes("Ada", w.main("Ada"), room.String(), "Look.").Say, "room_none")
	lets("Ada", false)
	w.shut("switched off since", "Ada", room)

	lets("Ada", true)
	lets("Bea", true)
	w.want("joined", w.joins("Ada", room).Say, "room_joined")
	w.want("by itself", w.wakes(room), "")
	w.want("seen in the room", fmt.Sprint(w.count("SELECT count(*) FROM events WHERE conversation_id = $1 AND kind = 'joined'", room)), "1")
	w.want("again", w.joins("Ada", room).Say, "room_joined_already")
	w.shut("another is there", "Bea", room)
	w.must(w.user(room, "Ada?", "Ada"))
	w.want("a member like any", w.wakes(room), "Ada 3s")

	// Whom the user took out may come back like any other, while no agent is there and
	// the user lets it.
	w.must(w.rooms.Remove(t.Context(), room, w.ids["Ada"]))
	w.want("taken out, it reads what was said", texts(w.history("Ada", w.main("Ada"), room.String(), 0))[:13], "Fix the door.")
	lets("Ada", false)
	w.shut("taken out and switched off", "Ada", room)
	lets("Ada", true)
	w.want("back by itself", w.joins("Ada", room).Say, "room_joined")
	w.want("as the member it was", fmt.Sprint(w.count("SELECT count(*) FROM members WHERE conversation_id = $1 AND person_id = $2 AND left_at IS NULL", room, w.ids["Ada"])), "1")
	w.shut("it is there again", "Bea", room)
	w.must(w.rooms.Remove(t.Context(), room, w.ids["Ada"]))
	w.want("another after it", w.joins("Bea", room).Say, "room_joined")
	w.shut("another came first", "Ada", room)

	// What an agent has with the user alone, or with somebody else, is no such room, whoever
	// is still in it.
	theirs := w.main("Bea")
	w.exec("UPDATE members SET left_at = $1 WHERE person_id = $2", w.clock.Now(), w.ids["Bea"])
	w.must(w.rooms.Archive(t.Context(), room))
	w.exec("INSERT INTO persons (id, kind, name, created_at) VALUES ($1, 'external', 'Mel', $2)", room, w.clock.Now())
	private := w.coding("Hush.")
	w.exec("INSERT INTO private_chats (conversation_id, agent_id, person_id, platform, platform_name, peer_id, handle, last_heard_at) VALUES ($1, $2, $3, 'telegram', 'Telegram', '1', '', $4)", private, w.ids["Bea"], room, w.clock.Now())
	for _, id := range []uuid.UUID{theirs, private} {
		if got, want := w.joins("Ada", id), w.joins("Ada", uuid.New()); !got.Refused || !reflect.DeepEqual(got, want) {
			t.Errorf("joins what is not hers: %+v", got)
		}
		if got := w.history("Ada", w.main("Ada"), id.String(), 0); !got.Refused {
			t.Errorf("reads what is not hers: %+v", got)
		}
	}

	room = w.coding("Oil the door.")
	w.must(w.rooms.Archive(t.Context(), room))
	w.want("an archived one is read, also that it stopped", texts(w.history("Ada", w.main("Ada"), room.String(), 0)), "Oil the door.|")
	w.want("and not joined", w.joins("Ada", room).Say, "room_join_archived")
}

// The second to come finds an agent there, though it asked before the first was in.
func TestTwoJoinARoomAtOnce(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	ctx := t.Context()
	room := w.coding("Fix the door.")
	call := map[string]rooms.Call{}
	for _, name := range []string{"Ada", "Bea"} {
		w.must(w.people.SetSeesAgentless(ctx, w.ids[name], true))
		c := rooms.Call{Agent: w.ids[name], Conversation: w.main(name), ID: name, Now: w.clock.Now(), User: "Kim", Self: "you"}
		w.must(w.pool.QueryRow(ctx, "SELECT id FROM members WHERE conversation_id = $1 AND person_id = $2", c.Conversation, c.Agent).Scan(&c.Member))
		call[name] = c
	}
	first, err := w.pool.Begin(ctx)
	w.must(err)
	defer func() { _ = first.Rollback(context.WithoutCancel(ctx)) }()
	res, err := call["Ada"].Join(ctx, first, room.String())
	w.must(err)
	w.want("the first", res.Say, "room_joined")

	type answer struct {
		res rooms.Result
		err error
	}
	second := make(chan answer, 1)
	go func() {
		var a answer
		a.err = pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) (err error) {
			a.res, err = call["Bea"].Join(ctx, tx, room.String())
			return err
		})
		second <- a
	}()
	for w.count("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'") == 0 {
		select {
		case a := <-second:
			t.Fatalf("the second did not wait: %+v", a)
		case <-ctx.Done():
			t.Fatal("the second never waited")
		default:
			runtime.Gosched()
		}
	}
	w.must(first.Commit(ctx))
	a := <-second
	w.must(a.err)
	w.want("the second", a.res.Say, "room_none")
	w.want("agents there", fmt.Sprint(w.count("SELECT count(*) FROM members m JOIN agents a ON a.person_id = m.person_id WHERE m.conversation_id = $1", room)), "1")
}

// Whoever took the coding agent out knows that it stopped, and is not woken for it.
func TestAnAgentTakesACodingAgentOut(t *testing.T) {
	w := newWorld(t, "Ada")
	room := w.coding("Fix the door.", "Ada")
	w.want("it waits for the end", w.awaits("Ada", room, rooms.Awaiting{Action: "set", Condition: "stopped", Text: "Look."}).Say, "await_set")
	coding := w.count2("SELECT id FROM members WHERE coding_agent_id IS NOT NULL")
	ada := w.count2("SELECT m.id FROM members m JOIN conversations c ON c.id = m.conversation_id JOIN persons p ON p.id = m.person_id WHERE c.topic <> '' AND p.name = 'Ada'")
	w.rest()
	dismiss := func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.Dismiss(ctx, tx, "")
	}
	w.want("taken out", w.as("Ada", room, dismiss).Say, "coding_dismissed")
	w.must(pgx.BeginFunc(t.Context(), w.pool, func(tx pgx.Tx) error {
		return rooms.EndTurn(t.Context(), tx, rooms.TurnEnd{Conversation: room, Member: coding, Request: "t1", For: []uuid.UUID{ada}, Turn: events.Turn{ID: "t1", State: "stopped"}, Now: w.clock.Now()})
	}))
	w.want("nobody wakes", w.wakes(room), "")
	w.want("it waits no more", fmt.Sprint(len(w.awaits("Ada", room, rooms.Awaiting{Action: "list"}).Awaits)), "0")
	w.want("there is none left", w.as("Ada", room, dismiss).Say, "room_no_coding")
}

func TestWhoHearsWhatBesideACodingAgent(t *testing.T) {
	w := newWorld(t, "Ada", "codex")
	ctx, room := t.Context(), w.coding("Fix the door.", "Ada")
	step := func(what, wakes, hears string) {
		t.Helper()
		w.want(what+", who wakes", w.wakes(room), wakes)
		w.want(what+", what it hears", w.hears(), hears)
		w.rest()
	}
	step("the first message", "Ada 3s", "(Fix the door.)")
	w.must(w.user(room, "Begin with the lock.", "Codex"))
	step("the user names the coding agent", "", "Begin with the lock.")
	w.must(w.user(room, "Both, now.", "Ada", "Codex"))
	step("the user names both", "Ada 3s", "Both, now.")
	w.must(w.user(room, "Well?"))
	step("the user names nobody", "Ada 3s", "(Well?)")
	w.exec("UPDATE coding_agents SET problem = '{}'")
	res := w.says("Ada", room, "I wonder.")
	w.want("the agent names nobody", res.Say+" "+res.Name, "said Codex")
	step("the agent names nobody", "", "(I wonder.)")
	if n := w.count("SELECT count(*) FROM coding_agents WHERE problem IS NULL"); n != 0 {
		t.Error("it tries again for what is not for it")
	}
	res = w.says("Ada", room, "Oil the hinges.", "@codex", "Kim")
	w.want("the agent names it", res.Say+" "+res.Name, "said ")
	step("the agent names it", "", "Oil the hinges.")
	if n := w.count("SELECT count(*) FROM coding_agents WHERE problem IS NULL"); n != 1 {
		t.Error("it does not try again")
	}
	w.codexSays("Two of three are rusty.")
	step("it names nobody", "", "")
	w.codexSays("Shall I replace them?", "Ada", "the user")
	step("it names the agent", "Ada 0s", "")
	res = w.codexSays("Hello?", "Bob")
	w.want("it names one who is not there", res.Say+" "+strings.Join(res.Names, ", "), "room_not_here the user, Ada")
	w.want("it says nothing", w.codexSays(" \n").Say, "say_empty")
	if n := w.as("Ada", room, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) { return c.Waiting(ctx, tx) }); len(n.Names) != 0 {
		t.Errorf("%v wait for an answer", n.Names)
	}

	// A call that comes twice is said once.
	for range 2 {
		w.want("said twice", w.tool("same", func(ctx context.Context, c rooms.CodingCall, tx pgx.Tx) (rooms.Result, error) {
			return c.Say(ctx, tx, "Done.", []string{"Ada"}, nil)
		}).Say, "coding_said")
	}
	if n := w.count("SELECT count(*) FROM events WHERE payload->>'text' = 'Done.'"); n != 1 {
		t.Errorf("said %d times", n)
	}

	want := `Kim → you: Fix the door.
Kim → Codex: Begin with the lock.
Kim → you, Codex: Both, now.
Kim → you: Well?
you: I wonder.
you → Codex, Kim: Oil the hinges.
Codex: Two of three are rusty.
Codex → you, Kim: Shall I replace them?
Codex → you: Done.`
	w.want("the agent reads", talk(w.history("Ada", room, "", 0)), want)
	w.want("the coding agent reads", talk(w.tool("", func(ctx context.Context, c rooms.CodingCall, tx pgx.Tx) (rooms.Result, error) {
		return c.History(ctx, tx, 0)
	})),
		strings.NewReplacer("Kim", "the user", "you", "Ada", "Codex", "you").Replace(want))
	here := w.as("Ada", room, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.Here(ctx, tx, "Ada")
	})
	if len(here.People) != 2 || here.People[1].Name != "Codex" || !here.People[1].Coding {
		t.Errorf("there are %+v", here.People)
	}
	listed := w.as("Ada", w.main("Ada"), func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.List(ctx, tx, false)
	})
	w.want("in the list", strings.Join(listed.Listed[0].Names, ", "), "Codex")
	w.must(w.rooms.Remove(ctx, room, w.ids["Ada"]))
	w.must(w.rooms.Invite(ctx, room, w.ids["codex"]))
	w.want("one with its name", w.as("codex", room, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.Here(ctx, tx, "codex")
	}).Name, "codex (2)")
}

// talk is a history, a line for each message.
func talk(r rooms.Result) string {
	var out []string
	for _, l := range r.Page.Lines {
		who := l.By
		if l.All {
			who += " → all"
		} else if len(l.To) > 0 {
			who += " → " + strings.Join(l.To, ", ")
		}
		out = append(out, who+": "+l.Text)
	}
	return strings.Join(out, "\n")
}

func TestBesideACodingAgentItGetsSlowerLater(t *testing.T) {
	w := newWorld(t, "Ada")
	room := w.coding("Fix the door.", "Ada")
	for i := range 21 {
		w.rest()
		if i%2 == 0 {
			w.says("Ada", room, fmt.Sprint(i), "Codex")
			w.want("it hears at once", w.hears(), fmt.Sprint(i))
			continue
		}
		w.codexSays(fmt.Sprint(i), "Ada")
		w.want(fmt.Sprintf("word %d", i+1), w.wakes(room), "Ada 0s")
	}
	w.rest()
	w.codexSays("22", "Ada")
	w.want("word 22", w.wakes(room), "Ada 1m0s")
}

func TestStoppingARoomWithBoth(t *testing.T) {
	w := newWorld(t, "Ada")
	ctx, room := t.Context(), w.coding("Fix the door.", "Ada")
	w.sees("Ada", room)
	w.says("Ada", room, "Oil the hinges.", "Codex")
	w.given()
	w.must(w.rooms.Stop(ctx, room))
	w.want("stopped", w.wakes(room), "")
	w.want("it hears", w.hears(), "(Fix the door.) (Oil the hinges.)")
	if n := w.count("SELECT count(*) FROM coding_agents WHERE stopping_at IS NOT NULL"); n != 1 {
		t.Error("the coding agent goes on")
	}
	w.must(w.user(room, "Leave the hinges."))
	w.want("it goes on", w.wakes(room), "Ada 3s")
	w.want("it hears", w.hears(), "(Fix the door.) (Oil the hinges.) (Leave the hinges.)")
}

// Nobody brings an agent anywhere that the user has paused. It stays where it
// is, and whoever speaks to it is told that it sees that only later.
func TestADormantAgent(t *testing.T) {
	w := newWorld(t, "Ada", "Bea", "Cy")
	room := w.open("Which colour?", "Ada", "Bea")
	w.rest()
	w.must(w.people.Pause(t.Context(), w.ids["Ada"]))
	if err := w.rooms.Open(t.Context(), rooms.Opening{ID: uuid.New(), With: w.of("Ada", "Bea"), Text: "And now?"}); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("a new room: %v", err)
	}
	other := w.open("Which tree?", "Bea", "Cy")
	w.rest()
	if err := w.rooms.Invite(t.Context(), other, w.ids["Ada"]); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("brought into another: %v", err)
	}
	w.must(w.toAll(room, "What do you both say?"))
	w.want("both are to wake, which waits for one", fmt.Sprint(strings.Count(w.wakes(room), "3s")), "2")
	if res := w.says("Bea", room, "Blue?", "Ada", "Kim"); res.Refused || !slices.Equal(res.Dormant, []string{"Ada"}) {
		t.Errorf("Bea asks: %+v", res)
	}
	if res := w.opens("Bea", "Hers", "Cy", "Ada"); !res.Refused || res.Say != "room_paused" || res.Name != "Ada" {
		t.Errorf("Bea opens a room: %+v", res)
	}
	if res := w.opens("Bea", "Hers", "Dora"); !res.Refused || !slices.Equal(res.Names, []string{"Cy"}) {
		t.Errorf("Bea learns who could come: %+v", res)
	}
	all, err := w.rooms.List(t.Context(), false)
	w.must(err)
	if i := slices.IndexFunc(all, func(r rooms.Room) bool { return r.ID == room }); len(all[i].Agents) != 2 {
		t.Errorf("there are %+v", all[i].Agents)
	}
}

// Whom the user speaks to without naming anybody is one of those who are there. It
// changes when they choose another, or when that one is gone and somebody else is
// there, and never back by itself.
func TestWhomTheUserSpeaksTo(t *testing.T) {
	w := newWorld(t, "Ada", "Bea", "Cy", "Dora")
	ctx, room := t.Context(), w.open("Hello.", "Bea", "Ada", "Cy")
	w.want("the first chosen", w.recipient(room), "Bea")
	w.want("who wakes", w.wakes(room), "Bea 3s")
	w.want("the others see it later", w.unseen(room), "Ada 1, Bea 1, Cy 1")
	w.rest()
	w.must(w.rooms.SpeakTo(ctx, room, w.ids["Cy"]))
	w.want("chosen", w.recipient(room), "Cy")
	w.must(w.user(room, "Ada, a word.", "Ada"))
	w.must(w.user(room, "Go on."))
	w.want("a name counts once", w.wakes(room), "Ada 3s, Cy 3s")
	w.want("they read", strings.Join(w.lines("Ada", room), "|"), "Kim → Bea: Hello.|Kim → you: Ada, a word.|Kim → Cy: Go on.")
	// Another device may have changed it: it goes where the box said.
	w.rest()
	w.must(w.user(room, "Still for Bea.", "Bea"))
	w.want("as the page showed it", w.wakes(room)+" "+w.recipient(room), "Bea 3s Cy")

	w.must(w.rooms.Remove(ctx, room, w.ids["Cy"]))
	w.want("the first who came takes over", w.recipient(room), "Ada")
	w.must(w.rooms.Invite(ctx, room, w.ids["Cy"]))
	w.want("nothing changes back", w.recipient(room), "Ada")
	if err := w.user(room, "Dora?", "Dora"); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("said to one who is not there: %v", err)
	}
	w.must(w.people.Pause(ctx, w.ids["Ada"]))
	w.want("the first is paused", w.recipient(room), "Bea")
	w.must(w.people.Pause(ctx, w.ids["Bea"]))
	w.want("the second is paused", w.recipient(room), "Cy")
	w.must(w.people.Pause(ctx, w.ids["Cy"]))
	w.want("all are", w.recipient(room), "Cy")
	w.rest()
	w.must(w.user(room, "Anybody?"))
	w.want("it waits for that one", w.wakes(room), "Cy 3s")
	w.must(w.people.Resume(ctx, w.ids["Ada"]))
	w.want("one of them is back", w.recipient(room), "Ada")
	w.must(w.people.Resume(ctx, w.ids["Cy"]))
	w.want("and another", w.recipient(room), "Ada")
	w.must(w.rooms.Archive(ctx, room))
	w.must(w.people.SayGoodbye(ctx, w.ids["Ada"], "", ""))
	w.want("one says goodbye", w.recipient(room), "Cy")

	for what, err := range map[string]error{
		"one who is paused":      w.rooms.SpeakTo(ctx, room, w.ids["Bea"]),
		"one who is gone":        w.rooms.SpeakTo(ctx, room, w.ids["Ada"]),
		"one who is not there":   w.rooms.SpeakTo(ctx, room, w.ids["Dora"]),
		"the user":               w.rooms.SpeakTo(ctx, room, w.count2("SELECT id FROM persons WHERE kind = 'user'")),
		"in a main conversation": w.rooms.SpeakTo(ctx, w.main("Cy"), w.ids["Cy"]),
	} {
		if !errors.Is(err, rooms.ErrNobody) {
			t.Errorf("chose %s: %v", what, err)
		}
	}

	// Everybody else in a room that an agent opens is there for what it wants.
	w.opens("Cy", "Hers", "Dora")
	list, err := w.rooms.List(ctx, false)
	w.must(err)
	w.want("in a room an agent opened", w.called(list[0].Recipient), "Cy")
}

func TestWhomTheUserSpeaksToBesideACodingAgent(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	ctx, room := t.Context(), w.coding("Fix the door.", "Ada")
	w.want("both came together", w.recipient(room), "Ada")
	w.rest()
	w.must(w.rooms.SpeakTo(ctx, room, w.ids["Codex"]))
	w.must(w.user(room, "Begin."))
	w.want("it hears", w.hears()+"; "+w.wakes(room), "Begin.; ")
	w.must(w.toAll(room, "Both of you."))
	w.want("both hear", w.hears()+"; "+w.wakes(room), "Begin. Both of you.; Ada 3s")
	w.want("unseen", w.unseen(room), "Ada 2, Codex 2")
	w.codexSays("Done.")
	w.want("its own words are not among them", w.unseen(room), "Ada 3, Codex 2")
	w.exec("DELETE FROM spaces")
	w.want("its Space is gone", w.recipient(room), "Ada")
	if err := w.rooms.SpeakTo(ctx, room, w.ids["Codex"]); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("chose one whose Space is gone: %v", err)
	}
}

// A nudge wakes one at once for what it has not seen, and tells nobody else.
func TestANudge(t *testing.T) {
	w := newWorld(t, "Ada", "Bea", "Cy")
	ctx, room := t.Context(), w.open("Hello.", "Ada", "Bea")
	w.rest()
	w.must(w.user(room, "What do you think of blue?"))
	w.want("not seen", w.unseen(room), "Ada 1, Bea 1")
	id := uuid.New()
	for range 2 { // the answer to it got lost
		w.must(w.rooms.Nudge(ctx, room, id, w.ids["Bea"], "Asia/Shanghai"))
	}
	w.want("she wakes at once", w.wakes(room), "Bea 0s, Ada 3s")
	w.must(w.nudge(room, "Bea"))
	nudges := "SELECT count(*) FROM events WHERE kind = 'nudge'"
	w.want("another adds nothing", fmt.Sprint(w.count(nudges)), "1")
	w.want("nobody else is told", fmt.Sprint(w.count("SELECT count(*) FROM deliveries d JOIN events e ON e.id = d.event_id WHERE e.kind = 'nudge'")), "1")
	w.want("nor reads of it", strings.Join(append(w.lines("Ada", room), w.lines("Bea", room)...), "|"),
		"Kim → you: Hello.|Kim → you: What do you think of blue?|Kim → Ada: Hello.|Kim → Ada: What do you think of blue?")
	w.want("it is no message to see", w.unseen(room), "Ada 1, Bea 1")
	w.want("whom the user speaks to", w.recipient(room), "Ada")
	w.rest()
	w.want("all seen", w.unseen(room), "")
	w.must(w.nudge(room, "Bea"))
	w.want("with nothing to see", w.wakes(room), "Bea 0s")
	w.want("a new one", fmt.Sprint(w.count(nudges)), "2")

	// One that waits for something else, such as a model, tries again.
	w.exec("UPDATE pending_wakes SET due_at = due_at + interval '1 hour'")
	w.must(w.nudge(room, "Bea"))
	w.want("it tries again", w.wakes(room)+fmt.Sprint(w.count(nudges)), "Bea 0s2")

	// Whoever comes later is not told either.
	w.must(w.rooms.Invite(ctx, room, w.ids["Cy"]))
	joined := int64(w.count("SELECT max(id) FROM events WHERE kind = 'joined'"))
	w.want("what Cy missed", texts(w.as("Cy", room, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.Before(ctx, tx, joined)
	})),
		"Hello.|What do you think of blue?")

	w.must(w.people.Pause(ctx, w.ids["Cy"]))
	for what, err := range map[string]error{
		"one who is paused":    w.nudge(room, "Cy"),
		"one who is not there": w.nudge(room, "Dora"),
		"in main":              w.nudge(w.main("Ada"), "Ada"),
	} {
		if !errors.Is(err, rooms.ErrNobody) {
			t.Errorf("nudged %s: %v", what, err)
		}
	}
	w.rest()
	w.must(w.rooms.Archive(ctx, room))
	if err := w.nudge(room, "Ada"); !errors.Is(err, rooms.ErrNobody) || listed(w, true) != "Hello." {
		t.Errorf("nudged in an archived room: %v", err)
	}
	w.want("nobody wakes", w.wakes(room), "")
}

// It is as good as a word of the user's.
func TestANudgeCountsAsAWord(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	room := w.open("Hello.", "Ada", "Bea")
	w.rest()
	for i := range 8 {
		w.says("Ada", room, fmt.Sprint(i), "Bea")
	}
	w.rest()
	w.says("Ada", room, "Slow?", "Bea")
	w.want("before", w.wakes(room), "Bea 2m0s")
	w.must(w.nudge(room, "Bea"))
	w.want("she does not wait", w.wakes(room), "Bea 0s")
	w.rest()
	w.says("Ada", room, "And now?", "Bea")
	w.want("after", w.wakes(room), "Bea 0s")
	for _, topic := range []string{"One", "Two", "Three"} {
		w.opens("Ada", topic, "Bea")
	}
	w.want("one room more", w.opens("Ada", "Four", "Bea").Say, "room_too_many")
	w.must(w.nudge(room, "Bea"))
	w.want("after a nudge", w.opens("Ada", "Four", "Bea").Say, "room_opened")
}

func TestANudgeAfterAStop(t *testing.T) {
	w := newWorld(t, "Ada")
	ctx, room := t.Context(), w.coding("Fix the door.", "Ada")
	nudged := func() int { return w.count("SELECT count(*) FROM events WHERE kind = 'nudge'") }
	w.must(w.nudge(room, "Codex"))
	w.want("it hears what was not for it", fmt.Sprint(w.count("SELECT count(*) FROM deliveries d JOIN members m ON m.id = d.member_id JOIN events e ON e.id = d.event_id WHERE m.coding_agent_id IS NOT NULL AND d.wakes AND e.kind = 'nudge'")), "1")
	w.sees("Ada", room)
	w.given()
	w.must(w.rooms.Stop(ctx, room))
	w.exec("UPDATE coding_agents SET problem = '{}'")
	w.must(w.nudge(room, "Codex"))
	w.want("a new one", fmt.Sprint(nudged()), "2")
	if r := w.room(room); w.wakes(room) != "" || w.count("SELECT count(*) FROM coding_agents WHERE problem IS NULL") != 1 {
		t.Errorf("the room %+v, %s", r, w.wakes(room))
	}
	w.must(w.nudge(room, "Codex"))
	w.want("no third", fmt.Sprint(nudged()), "2")

	w.must(w.nudge(room, "Ada"))
	w.want("she wakes", w.wakes(room), "Ada 0s")
	w.exec("DELETE FROM spaces")
	if err := w.nudge(room, "Codex"); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("nudged one whose Space is gone: %v", err)
	}
}

// replies is the user replying to a message, with the names of whom they speak to besides.
func (w *world) replies(room uuid.UUID, text string, to int64, also ...string) error {
	return w.people.Say(w.t.Context(), rooms.Said{Conversation: room, ID: uuid.New(), Text: text, TZ: "Asia/Shanghai", To: w.of(also...), ReplyTo: &rooms.ReplyTo{Event: to}})
}

func TestAReplyIsForWhomeverItAnswers(t *testing.T) {
	w := newWorld(t, "Ada", "Bea", "Cy")
	room := w.open("Hello.", "Ada", "Bea", "Cy")
	said := w.says("Bea", room, "Shall I?", "Kim").Events[0]
	last := func() rooms.Line {
		lines := w.history("Cy", room, "", 0).Page.Lines
		return lines[len(lines)-1]
	}
	w.rest()
	w.must(w.replies(room, "Yes.", said))
	w.want("whoever said it wakes", w.wakes(room)+" "+w.recipient(room), "Bea 3s Ada")
	if l := last(); l.ReplyTo == nil || l.ReplyTo.Event != said || l.ReplyTo.Text != "Shall I?" || l.ReplyBy != "Bea" || strings.Join(l.To, ", ") != "Bea" {
		t.Errorf("it is read as %+v", l)
	}
	w.rest()
	w.must(w.replies(room, "And you.", said, "Cy"))
	w.want("and whoever is named", w.wakes(room), "Bea 3s, Cy 3s")
	w.rest()
	w.must(w.replies(room, "I meant that.", last().Number))
	w.want("to oneself it goes where all does", w.wakes(room), "Ada 3s")
	w.rest()

	// What is not in this room does not hold up the words.
	other := w.open("Elsewhere.", "Ada")
	there := w.says("Ada", other, "Not here.", "Kim").Events[0]
	for _, id := range []int64{there, 1 << 40} {
		w.must(w.replies(room, "That one.", id))
		if l := last(); l.Text != "That one." || l.ReplyTo == nil || l.ReplyTo.Event != 0 || l.ReplyTo.Text != "" {
			t.Errorf("a reply to nothing is read as %+v", l)
		}
	}
	w.must(w.rooms.Remove(t.Context(), room, w.ids["Bea"]))
	w.rest()
	w.must(w.replies(room, "Too late.", said))
	w.want("whoever said it is gone", w.wakes(room), "Ada 3s")
	w.rest()

	// An agent speaks to whom it replies to, too.
	reply := func(name string, to int64) rooms.Result {
		return w.as(name, room, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
			r, no, err := c.Replied(ctx, tx, to, false)
			if err != nil || no != nil {
				return *cmp.Or(no, &rooms.Result{}), err
			}
			return c.Say(ctx, tx, []rooms.Saying{{Text: "Blue.", ReplyTo: r}, {Text: "I think."}}, nil)
		})
	}
	ada := w.says("Ada", room, "Which colour?", "Kim").Events[0]
	w.rest()
	if res := reply("Cy", ada); res.Refused || len(res.Events) != 2 {
		t.Fatalf("%+v", res)
	}
	w.want("she wakes", w.wakes(room)[:3], "Ada")
	if l := last(); l.ReplyTo != nil || l.Text != "I think." {
		t.Errorf("the second is a reply too: %+v", l)
	}
	for _, id := range []int64{there, 1 << 40} {
		if res := reply("Cy", id); !res.Refused || res.Say != "reply_unknown" || res.Number != id {
			t.Errorf("%+v", res)
		}
	}
}
