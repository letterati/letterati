package rooms_test

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
)

func (w *world) rules(name string, in uuid.UUID, r rooms.Ruling) string {
	w.t.Helper()
	return w.as(name, in, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) { return c.Rule(ctx, tx, r) }).Say
}

func (w *world) listens(name string, in uuid.UUID, l rooms.Listening) string {
	w.t.Helper()
	return w.as(name, in, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) { return c.Listen(ctx, tx, l) }).Say
}

// Of its own rules the one that says most about something counts, and none reaches
// what no agent decides.
func TestAnAgentsOwnRules(t *testing.T) {
	w := newWorld(t, "Ada", "Bea", "Cy")
	room, other, theirs := w.open("Paint.", "Ada", "Bea"), w.open("Food.", "Ada", "Bea"), w.open("Doors.", "Bea", "Cy")
	home := w.main("Ada")
	says := func(where uuid.UUID, want string) {
		t.Helper()
		w.rest()
		w.must(w.user(where, "Hello?", "Ada"))
		w.want("who wakes", w.wakes(where), want)
	}
	set := func(speaker, place, wake, quiet string) {
		t.Helper()
		w.want("set", w.rules("Ada", home, rooms.Ruling{Speaker: speaker, Place: place, Wake: wake, Quiet: quiet}), "rule_set")
	}
	set("", "everywhere", events.WakeNever, "")
	says(room, "")
	w.want("it is there all the same", fmt.Sprint(w.count("SELECT count(*) FROM deliveries WHERE state = 'pending' AND NOT wakes AND member_id = (SELECT id FROM members WHERE conversation_id = $1 AND person_id = $2)", room, w.ids["Ada"])), "1")
	set(events.ByUser, "everywhere", events.WakeNow, "")
	says(room, "Ada 0s")
	set("", "rooms", events.WakeQuiet, "1m")
	says(room, "Ada 1m0s")
	w.must(w.user(home, "Hello?"))
	w.want("at home", w.wakes(home), "Ada 0s")
	set("", room.String()[:8], events.WakeNever, "")
	says(room, "")
	says(other, "Ada 1m0s")
	for range 6 {
		w.clock.Advance(50 * time.Second)
		w.must(w.user(other, "And?", "Ada"))
	}
	w.want("five times as long at the most", w.wakes(other), "Ada 0s")
	w.want("deleted", w.rules("Ada", room, rooms.Ruling{Place: "here", Wake: "default"}), "rule_deleted")
	w.want("and gone", w.rules("Ada", room, rooms.Ruling{Place: "here", Wake: "default"}), "rule_unknown")
	says(room, "Ada 1m0s")

	slow := func(gap, most, want string) {
		t.Helper()
		w.want("at intervals", w.rules("Ada", home, rooms.Ruling{Speaker: events.ByAgent, Place: "everywhere", Wake: events.WakeSlow, Gap: gap, MaxGap: most}), want)
	}
	hears := func(want string) {
		t.Helper()
		var got []string
		for i := range 5 {
			w.rest()
			if i == 0 {
				w.must(w.user(room, "Go on.", "Bea"))
				w.rest()
			}
			w.says("Bea", room, "Well?", "Ada")
			got = append(got, strings.TrimPrefix(w.wakes(room), "Ada "))
		}
		w.want("what another agent says", strings.Join(got, " "), want)
	}
	for _, place := range []string{"everywhere", "rooms"} {
		w.want("deleted", w.rules("Ada", home, rooms.Ruling{Place: place, Wake: "default"}), "rule_deleted")
	}
	hears("0s 1s 2s 4s 8s") // a rule for what people say is none for that
	set(events.ByAgent, "everywhere", events.WakeNow, "")
	hears("0s 0s 0s 0s 0s")
	slow("2m", "5m", "rule_set")
	hears("0s 2m0s 4m0s 5m0s 5m0s")
	slow("", "5m", "rule_no_gap")
	slow("2m", "1m", "rule_no_max_gap")
	slow("2m", "", "rule_set")
	w.rest()
	w.clock.Advance(time.Hour)
	hears("0s 2m0s 2m0s 2m0s 2m0s")
	set(events.ByAgent, "everywhere", events.WakeNever, "")
	hears("    ")
	w.want("nowhere", w.rules("Ada", home, rooms.Ruling{Wake: events.WakeNever}), "rule_no_place")
	w.want("a room it is not in", w.rules("Ada", home, rooms.Ruling{Place: theirs.String(), Wake: events.WakeNever}), "rule_no_place")
	nap := func(place, wake, quiet, want string) {
		t.Helper()
		w.want("a nap", w.rules("Ada", home, rooms.Ruling{On: rooms.OnNap, Place: place, Wake: wake, Quiet: quiet}), want)
	}
	const minutes = "SELECT COALESCE(nap_minutes, 0) FROM agents WHERE person_id = $1"
	nap("here", events.WakeQuiet, "3h", "rule_set")
	w.want("after so long", fmt.Sprint(w.count(minutes, w.ids["Ada"])), "180")
	nap("main", events.WakeNever, "", "rule_set")
	w.want("never", fmt.Sprint(w.count(minutes, w.ids["Ada"])), "0")
	nap("main", "default", "", "rule_set")
	w.want("as Bea does", fmt.Sprint(w.count(minutes, w.ids["Ada"])), fmt.Sprint(w.count(minutes, w.ids["Bea"])))
	nap("main", events.WakeQuiet, "1m", "nap_no_quiet")
	nap("main", events.WakeNow, "", "nap_no_wake")
	nap("rooms", events.WakeNever, "", "nap_no_place")
	w.want("of nobody she knows", w.rules("Ada", home, rooms.Ruling{Speaker: "Bea", Place: "everywhere", Wake: events.WakeNow}), "rule_no_speaker")
	w.want("nobody else's", w.rules("Bea", w.main("Bea"), rooms.Ruling{On: events.OnMessage, Place: "everywhere", Wake: "default"}), "rule_unknown")
}

// What people from outside, the user and other agents say is one and the same event, in a group
// as elsewhere: so a rule can slow down one of them and leave the others as they were.
func TestRulesGoByWhoSpeaks(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	via, garden, account := events.Via{Platform: "carrier", Name: "Carrier"}, rooms.Group{ID: "-100", Name: "Garden"}, uuid.New()
	var group uuid.UUID
	for _, name := range []string{"Ada", "Bea"} {
		w.must(pgx.BeginFunc(t.Context(), w.pool, func(tx pgx.Tx) error {
			_, err := rooms.StandInGroup(t.Context(), tx, rooms.Stood{Agent: w.ids[name], Via: via, Group: garden, In: true, At: w.clock.Now()}, w.clock.Now())
			return err
		}))
		all, _, err := w.rooms.Groups(t.Context(), w.ids[name])
		w.must(err)
		group = all[0].ID
		w.must(w.rooms.SetGroupAccess(t.Context(), group, w.ids[name], rooms.Allowed))
	}
	w.exec("INSERT INTO im_accounts (id, agent_id, platform, account, name, handle, credential, connected_at) VALUES ($1, $2, 'carrier', '1', 'Ada', 'ada_bot', '', now())", account, w.ids["Ada"])
	n := 0
	says := func(what string, by rooms.Speaker, all bool, want string) {
		t.Helper()
		n++
		w.rest()
		w.must(pgx.BeginFunc(t.Context(), w.pool, func(tx pgx.Tx) error {
			return rooms.HearInGroup(t.Context(), tx, rooms.HeardInGroup{
				Agent: w.ids["Ada"], Account: account, Via: via, Group: garden, By: by, Text: "Ada?", Written: "Ada?", Meant: !all, ToAll: all,
				ID: strconv.Itoa(n), Request: "im:carrier:group:-100:" + strconv.Itoa(n), At: w.clock.Now(),
			}, w.clock.Now())
		}))
		w.want(what, w.wakes(group), want)
	}
	mira, kim := rooms.Speaker{Key: "mira", Name: "Mira"}, rooms.Speaker{User: true}
	says("Mira, by default", mira, false, "Ada 3s")
	says("the user", kim, false, "Ada 3s")
	w.want("set", w.rules("Ada", w.main("Ada"), rooms.Ruling{Speaker: events.ByGuest, Place: rooms.Short(group), Wake: events.WakeSlow, Gap: "10m"}), "rule_set")
	says("Mira", mira, false, "Ada 0s")
	says("Mira again", mira, false, "Ada 10m0s")
	says("Mira, to everybody", mira, true, "Bea 3s, Ada 10m0s")
	says("the user as before", kim, false, "Ada 3s")
	w.want("set", w.rules("Ada", w.main("Ada"), rooms.Ruling{On: events.OnEveryone, Place: rooms.InGroups, Wake: events.WakeNever}), "rule_set")
	says("to everybody", kim, true, "Bea 3s")
	says("to her", kim, false, "Ada 3s")
}

// An agent that speaks to everyone wakes all agents there, each by its own rule, and none of
// them owes it an answer. What it reacts with is heard by whoever listens, as slowly as what
// it says.
func TestAnAgentSpeaksToEveryone(t *testing.T) {
	w := newWorld(t, "Ada", "Bea", "Cy")
	room := w.open("Let us play.", "Ada", "Bea", "Cy")
	w.rest()
	w.want("at once", w.rules("Cy", room, rooms.Ruling{Speaker: events.ByAgent, Place: "here", Wake: events.WakeNow}), "rule_set")
	var got []string
	for range 3 {
		if res := w.says("Ada", room, "Next round.", "Everyone"); res.Say != "said" || strings.Join(res.Woken, " ") != "Bea Cy" {
			t.Fatalf("she says it: %+v", res)
		}
		all := strings.Split(w.wakes(room), ", ")
		slices.Sort(all)
		got = append(got, strings.Join(all, " "))
		w.rest()
	}
	w.want("who wakes", strings.Join(got, "; "), "Bea 0s Cy 0s; Bea 1s Cy 0s; Bea 2s Cy 0s")
	waits := w.as("Bea", room, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) { return c.Waiting(ctx, tx) })
	w.want("whom Bea owes an answer", strings.Join(waits.Names, " "), "")

	w.want("listens", w.listens("Bea", room, rooms.Listening{On: events.OnReaction, Place: "here", Text: "Look."}), "listener_set")
	last := int64(w.count("SELECT max(id) FROM events WHERE kind = 'message'"))
	w.as("Cy", room, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.React(ctx, tx, &events.Reply{Event: last, By: w.of("Ada")[0]}, "👍")
	})
	w.want("what Cy reacts with", w.wakes(room), "Bea 4s")
}

// An agent listens for what others say and do where it is, and nowhere else. It hears each
// of these once, where it asked for that, whomever it is for.
func TestListening(t *testing.T) {
	w := newWorld(t, "Ada", "Bea", "Cy")
	room, talk, theirs := w.coding("Fix the door.", "Ada"), w.open("Paint.", "Ada", "Bea"), w.open("Doors.", "Bea", "Cy")
	home := w.main("Ada")
	last := 0
	told := func() string {
		t.Helper()
		rows, err := w.pool.Query(t.Context(), `SELECT concat_ws(' ', p.name, e.payload->>'number', e.payload->>'by', e.payload->>'state', e.payload->>'said', e.payload->>'here')
			FROM events e JOIN members m ON m.id = e.author_id JOIN persons p ON p.id = m.person_id WHERE e.kind = 'listener' AND e.id > $1 ORDER BY e.id`, last)
		w.must(err)
		out, err := pgx.CollectRows(rows, pgx.RowTo[string])
		w.must(err)
		last = w.count("SELECT max(id) FROM events")
		return strings.Join(out, ", ")
	}
	set := func(want, name string, in uuid.UUID, on, place string, once bool) {
		t.Helper()
		w.want("listens for "+on, w.listens(name, in, rooms.Listening{On: on, Place: place, Text: "Look.", Once: once}), want)
	}
	set("listener_no_event", "Ada", home, "letter", "everywhere", false)
	set("listener_no_place", "Ada", home, events.OnMessage, theirs.String()[:8], false)
	set("listener_never", "Ada", home, events.OnCoding, "here", false)
	set("listener_never", "Ada", talk, events.OnCoding, "here", false)
	set("listener_set", "Ada", home, events.OnCoding, room.String()[:8], false)   // 1
	set("listener_set", "Ada", room, events.OnCoding, "here", true)               // 2
	set("listener_set", "Ada", home, events.OnMessage, talk.String()[:8], false)  // 3
	set("listener_set", "Ada", talk, events.OnMessage, "here", false)             // 4
	set("listener_set", "Ada", home, events.OnMessage, "here", true)              // 5
	set("listener_set", "Cy", w.main("Cy"), events.OnMessage, "everywhere", true) // 1
	w.rest()

	end := func(id, state, text string, by ...uuid.UUID) {
		t.Helper()
		member := w.count2("SELECT id FROM members WHERE coding_agent_id IS NOT NULL")
		w.must(pgx.BeginFunc(t.Context(), w.pool, func(tx pgx.Tx) error {
			return rooms.EndTurn(t.Context(), tx, rooms.TurnEnd{Conversation: room, Member: member, Request: id, Text: text, For: by, Turn: events.Turn{ID: id, State: state}, Now: w.clock.Now()})
		}))
	}
	end("t1", "done", "Hers.", w.count2("SELECT m.id FROM members m JOIN members c ON c.conversation_id = m.conversation_id AND c.coding_agent_id IS NOT NULL JOIN agents a ON a.person_id = m.person_id"))
	w.want("what she asked for herself", told(), "Ada 1 Codex done Hers., Ada 2 Codex done true")
	end("t2", "done", "All fixed.")
	w.want("what others did, and once", told(), "Ada 1 Codex done All fixed.")
	w.want("where she set that", w.wakes(home)+", "+w.wakes(room), "Ada 0s, Ada 0s")
	end("t3", "failed", "")
	w.want("every time", told(), "Ada 1 Codex failed")

	w.rest()
	w.must(w.user(talk, "Red or blue?", "Ada"))
	w.must(w.toAll(talk, "Well?"))
	w.must(w.user(home, "Hello."))
	w.want("what is for her", told(), "Ada 3 Red or blue?, Ada 4 true, Ada 3 Well?, Ada 4 true, Ada 5 true")
	w.want("no more than one wake", w.wakes(talk), "Ada 3s, Bea 3s")
	w.rest()
	w.must(w.user(talk, "Bea, which?", "Bea"))
	w.want("what is for another", told(), "Ada 3 Bea, which?, Ada 4 true")
	w.want("once they are quiet", w.wakes(home)+", "+w.wakes(talk), "Ada 3s, Ada 3s, Bea 3s")
	w.says("Ada", talk, "Blue.", "Bea")
	w.want("not her own words", told(), "")
	w.must(w.user(theirs, "Bea, doors.", "Bea"))
	w.want("wherever she is, and nowhere else", told(), "Cy 1 Bea, doors.")
	for i := range 7 {
		w.rest()
		w.says("Bea", talk, fmt.Sprint(i))
	}
	w.want("agents by themselves are slower", w.wakes(home), "Ada 32s")
	told()

	w.want("cancelled", w.as("Ada", home, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		_, err := c.CancelListener(ctx, tx, 3)
		w.must(err)
		return c.CancelListener(ctx, tx, 4)
	}).Say, "listener_cancelled")
	w.must(w.user(talk, "Bea?", "Bea"))
	w.must(w.rooms.Archive(t.Context(), room))
	end("t4", "stopped", "")
	w.want("nobody listens any more", told(), "")
	w.want("nothing is left", fmt.Sprint(len(w.as("Ada", home, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) { return c.Wakes(ctx, tx) }).Listeners)), "0")
}

// One that is for all places of a kind hears in those that come later, and in no others.
func TestListeningInAKindOfPlace(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	home := w.main("Ada")
	w.must(w.user(w.open("Paint.", "Ada"), "Blue."))
	w.must(w.user(home, "Hello."))
	for on, place := range map[string]string{events.OnCoding: rooms.InPrivate, events.OnCoding + " ": rooms.InGroups} {
		w.want("no coding agent is there", w.listens("Ada", home, rooms.Listening{On: on, Place: place, Text: "Look."}), "listener_never")
	}
	heard := func(number int) int {
		return w.count("SELECT count(*) FROM events WHERE kind = 'listener' AND (payload->>'number')::int = $1", number)
	}
	for i, place := range []string{rooms.InRooms, rooms.InPrivate, rooms.InGroups} {
		got := w.as("Ada", home, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
			return c.Listen(ctx, tx, rooms.Listening{On: events.OnMessage, Place: place, Filter: "() => true", Text: "Look."})
		})
		// It is tried on what was said in such a place alone.
		if got.Say != "listener_set" || got.Listeners[0].Place != place || got.Tried.Of != []int{2, 0, 0}[i] {
			t.Errorf("in %s: %+v", place, got)
		}
	}
	w.must(w.user(home, "Well?"))
	w.must(w.user(w.open("Doors.", "Bea"), "Red."))
	w.want("neither her main conversation nor where she is not", fmt.Sprint(heard(1), heard(2), heard(3)), "0 0 0")
	w.must(w.user(w.open("Doors.", "Ada"), "Red."))
	w.want("a room that came later", fmt.Sprint(heard(1), heard(2), heard(3)), "2 0 0")
	chat := w.writes("Ada", "mira_m", "Mira", "Hello.")
	w.must(w.rooms.SetAccess(t.Context(), chat.ID, rooms.Allowed))
	w.writes("Ada", "mira_m", "Mira", "It rains.")
	w.want("a private chat", fmt.Sprint(heard(1), heard(2), heard(3)), "2 1 0")
}

// A filter decides which of these wake an agent. One that goes wrong is refused, or is over
// once it does so later, and its agent is told: it must not listen in vain.
func TestFilters(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	room, talk := w.coding("Fix the door.", "Ada"), w.open("Paint.", "Ada", "Bea")
	set := func(in uuid.UUID, on, filter string, once bool) rooms.Result {
		t.Helper()
		return w.as("Ada", in, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
			return c.Listen(ctx, tx, rooms.Listening{On: on, Place: "here", Filter: filter, Text: "Look.", Once: once})
		})
	}
	heard := func() string {
		t.Helper()
		rows, err := w.pool.Query(t.Context(), `SELECT concat_ws(' ', payload->>'number', payload->>'said', payload->>'message', payload->>'failed') FROM events WHERE kind = 'listener' ORDER BY id`)
		w.must(err)
		out, err := pgx.CollectRows(rows, pgx.RowTo[string])
		w.must(err)
		w.exec("UPDATE events SET kind = 'await' WHERE kind = 'listener'")
		return strings.Join(out, ", ")
	}
	w.says("Bea", talk, "Red.")
	w.must(w.user(talk, "Blue.", "Bea"))
	w.says("Bea", talk, "Blue, then.")
	got := set(talk, events.OnMessage, `e => e.from === "Bea" && e.text.startsWith("Blue")`, true)
	if got.Say != "listener_set" || got.Tried.Of < 3 || got.Tried.Through != 1 || got.Tried.Shown[0].Text != "Blue, then." {
		t.Fatalf("tried on what she heard: %+v", got)
	}
	if got := set(talk, events.OnMessage, `e => e.by === "Bea"`, true); got.Say != "listener_filter_wrong" || got.Tried.Problem == "" {
		t.Errorf("a filter that reads what there is not: %+v", got)
	}
	w.must(w.user(talk, "Blue it is.", "Bea"))
	w.want("not what it leaves out", heard(), "")
	w.says("Bea", talk, "Blue it is.")
	last := w.count("SELECT max(id) FROM events WHERE kind = 'message'")
	w.want("what it lets through", heard(), fmt.Sprintf("1 %d", last))
	w.says("Bea", talk, "Blue it was.")
	w.want("and once", heard(), "")

	set(talk, events.OnMessage, `e => e.text.length < 20 || e.text.words() > 1`, false)
	w.says("Bea", talk, "It takes two coats, and a day between them.")
	if got := heard(); !strings.Contains(got, "TypeError") {
		t.Errorf("a filter that goes wrong: %q", got)
	}
	w.says("Bea", talk, "Done.")
	w.want("it is over", heard(), "")

	// Somebody from outside is found by their name and by their account, and who has none is
	// no mistake.
	chat := w.writes("Ada", "mira_m", "Mira", "Hello.")
	w.must(w.rooms.SetAccess(t.Context(), chat.ID, rooms.Allowed))
	for _, by := range []string{`e.from === "Mira"`, `e.account === "@mira_m"`, `e.account === null`} {
		got := w.as("Ada", w.main("Ada"), func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
			return c.Listen(ctx, tx, rooms.Listening{On: events.OnMessage, Place: rooms.Short(chat.ID), Filter: "e => " + by, Text: "Look."})
		})
		w.want("listens to her by "+by, got.Say, "listener_set")
	}
	w.writes("Ada", "mira_m", "Mira", "It rains.")
	if got := heard(); strings.Count(got, "It rains.") != 2 {
		t.Errorf("by name and by account: %q", got)
	}

	// A turn is told of with its first files alone, and a filter looks at all of them.
	set(room, events.OnCoding, `e => e.files.some(f => f.path === "db/29.sql")`, false)
	turn, coding := uuid.New(), w.count2("SELECT coding_agent_id FROM members WHERE coding_agent_id IS NOT NULL")
	if _, err := w.pool.Exec(t.Context(), `INSERT INTO coding_turns (id, coding_agent_id, model, effort, permission, state, started_at, ended_at) VALUES ($1, $2, '', '', '', 'done', now(), now())`, turn, coding); err != nil {
		t.Fatal(err)
	}
	if _, err := w.pool.Exec(t.Context(), `INSERT INTO coding_steps (turn_id, key, parent, kind, state, body, brief, started_at)
		SELECT $1::uuid, n::text, '', 'edit', 'done', '{}', jsonb_build_object('files', jsonb_build_array(jsonb_build_object('path', rtrim(c.directory, '/') || '/db/' || n || '.sql', 'kind', 'create', 'added', 1, 'removed', 0))), now()
		FROM generate_series(1, 30) n, coding_agents c WHERE c.id = $2`, turn, coding); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{uuid.New(), turn} {
		w.must(pgx.BeginFunc(t.Context(), w.pool, func(tx pgx.Tx) error {
			return rooms.EndTurn(t.Context(), tx, rooms.TurnEnd{
				Conversation: room, Member: w.count2("SELECT id FROM members WHERE coding_agent_id IS NOT NULL"), Request: rooms.TurnRequest + id.String(), Text: "Done.",
				Turn: events.Turn{ID: rooms.Short(id), State: "done"}, Now: w.clock.Now(),
			})
		}))
	}
	if got := heard(); got != "6" {
		t.Errorf("it hears of the turn that changed the file: %q", got)
	}
}
