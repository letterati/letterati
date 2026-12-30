package rooms_test

import (
	"context"
	"fmt"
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
	set := func(on, place, wake, quiet string) {
		t.Helper()
		w.want("set", w.rules("Ada", home, rooms.Ruling{On: on, Place: place, Wake: wake, Quiet: quiet}), "rule_set")
	}
	set("", "", events.WakeNever, "")
	says(room, "")
	w.want("it is there all the same", fmt.Sprint(w.count("SELECT count(*) FROM deliveries WHERE state = 'pending' AND NOT wakes AND member_id = (SELECT id FROM members WHERE conversation_id = $1 AND person_id = $2)", room, w.ids["Ada"])), "1")
	set(events.OnMessage, "", events.WakeNow, "")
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

	set(events.OnMessage, "rooms", events.WakeNow, "")
	w.rest()
	for i := range 7 {
		w.says("Bea", room, fmt.Sprint(i), "Ada")
	}
	w.exec("UPDATE deliveries SET state = 'handled' WHERE event_id < (SELECT max(id) FROM events)")
	w.exec("DELETE FROM pending_wakes")
	w.says("Bea", room, "Well?", "Ada")
	if got := w.wakes(room); got == "Ada 0s" || got == "" {
		t.Errorf("agents by themselves wake it as fast as it likes: %q", got)
	}
	w.want("a room it is not in", w.rules("Ada", home, rooms.Ruling{Place: theirs.String(), Wake: events.WakeNever}), "rule_no_place")
	nap := func(place, wake, quiet, want string) {
		t.Helper()
		w.want("a nap", w.rules("Ada", home, rooms.Ruling{On: rooms.OnNap, Place: place, Wake: wake, Quiet: quiet}), want)
	}
	const minutes = "SELECT COALESCE(nap_minutes, 0) FROM agents WHERE person_id = $1"
	nap("here", events.WakeQuiet, "3h", "rule_set")
	w.want("after so long", fmt.Sprint(w.count(minutes, w.ids["Ada"])), "180")
	nap("", events.WakeNever, "", "rule_set")
	w.want("never", fmt.Sprint(w.count(minutes, w.ids["Ada"])), "0")
	nap("", "default", "", "rule_set")
	w.want("as Bea does", fmt.Sprint(w.count(minutes, w.ids["Ada"])), fmt.Sprint(w.count(minutes, w.ids["Bea"])))
	nap("", events.WakeQuiet, "1m", "nap_no_quiet")
	nap("", events.WakeNow, "", "nap_no_wake")
	nap("rooms", events.WakeNever, "", "nap_no_place")
	w.want("nobody else's", w.rules("Bea", w.main("Bea"), rooms.Ruling{On: events.OnMessage, Wake: "default"}), "rule_unknown")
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
	set("listener_never", "Ada", home, events.OnCoding, "", false)
	set("listener_never", "Ada", talk, events.OnCoding, "", false)
	set("listener_set", "Ada", home, events.OnCoding, room.String()[:8], false)   // 1
	set("listener_set", "Ada", room, events.OnCoding, "", true)                   // 2
	set("listener_set", "Ada", home, events.OnMessage, talk.String()[:8], false)  // 3
	set("listener_set", "Ada", talk, events.OnMessage, "", false)                 // 4
	set("listener_set", "Ada", home, events.OnMessage, "", true)                  // 5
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
		w.says("Bea", talk, fmt.Sprint(i))
	}
	w.rest()
	w.says("Bea", talk, "And?")
	if got := w.wakes(home); got == "Ada 3s" || got == "" {
		t.Errorf("agents by themselves wake her as fast as they like: %q", got)
	}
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
