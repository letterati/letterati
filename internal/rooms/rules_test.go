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

func (w *world) awaits(name string, in uuid.UUID, a rooms.Awaiting) rooms.Result {
	w.t.Helper()
	return w.as(name, in, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) { return c.Await(ctx, tx, a) })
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

func TestWaitingForSomethingInARoom(t *testing.T) {
	w := newWorld(t, "Ada", "Bea")
	room, home := w.coding("Fix the door.", "Ada"), w.main("Ada")
	due := func() {
		t.Helper()
		list, err := rooms.AwaitsBy(t.Context(), w.pool, w.clock.Now())
		w.must(err)
		for _, d := range list {
			w.must(pgx.BeginFunc(t.Context(), w.pool, func(tx pgx.Tx) error { return rooms.Awaited(t.Context(), tx, d, w.clock.Now()) }))
		}
	}
	// told is what came of all that was waited for since the last time.
	last := 0
	told := func() string {
		t.Helper()
		rows, err := w.pool.Query(t.Context(), "SELECT concat_ws(' ', payload->>'number', NULLIF(payload->>'how', ''), NULLIF(payload->>'last', '')) FROM events WHERE kind = 'await' AND id > $1 ORDER BY id", last)
		w.must(err)
		out, err := pgx.CollectRows(rows, pgx.RowTo[string])
		w.must(err)
		last = w.count("SELECT max(id) FROM events")
		return strings.Join(out, ", ")
	}
	// Whether the others are quiet can no longer be waited for, but what was set before is.
	w.want("one from before", w.awaits("Ada", home, rooms.Awaiting{Room: room.String(), Every: true, Text: "Ask."}).Say, "await_set")
	w.exec("UPDATE awaits SET quiet_seconds = 600, due_at = $1", w.clock.Now().Add(10*time.Minute))
	w.want("whether it stops", w.awaits("Ada", room, rooms.Awaiting{Every: true, Text: "Look."}).Say, "await_set")
	w.want("one that is given up", w.awaits("Ada", room, rooms.Awaiting{Within: "1h", Text: "Go on."}).Say, "await_set")
	w.want("not in a room of others", w.awaits("Bea", w.main("Bea"), rooms.Awaiting{Room: room.String(), Text: "Look."}).Say, "room_none")

	w.rest()
	w.clock.Advance(9 * time.Minute)
	w.must(w.user(room, "And the window.", "Codex"))
	w.clock.Advance(9 * time.Minute)
	w.says("Ada", room, "Do.", "Codex") // its own words are not what it waits for
	due()
	w.want("not yet", told(), "")
	w.clock.Advance(time.Minute)
	due()
	due()
	w.want("quiet, once", told(), "1 And the window.")
	w.want("where it was set", w.wakes(home), "Ada 0s")
	w.clock.Advance(20 * time.Minute)
	due()
	w.want("not for the same quiet again", told(), "")
	w.codexSays("Which paint?")
	w.clock.Advance(10 * time.Minute)
	due()
	w.want("who said it last", fmt.Sprint(w.count("SELECT count(*) FROM events WHERE kind = 'await' AND payload->>'by' = 'Codex'"), " ", told()), "1 1 Which paint?")

	end := func(id, state, text string) {
		t.Helper()
		var member uuid.UUID
		w.must(w.pool.QueryRow(t.Context(), "SELECT id FROM members WHERE coding_agent_id = $1", w.ids["Codex"]).Scan(&member))
		w.must(pgx.BeginFunc(t.Context(), w.pool, func(tx pgx.Tx) error {
			return rooms.EndTurn(t.Context(), tx, rooms.TurnEnd{Conversation: room, Member: member, Request: id, Text: text, Turn: events.Turn{ID: id, State: state}, Now: w.clock.Now()})
		}))
	}
	end("t1", "done", "All fixed.")
	w.want("it stopped", told(), "2 done All fixed., 3 done All fixed.")
	end("t2", "failed", "")
	w.want("every time, and once", told(), "2 failed")

	w.want("again", w.awaits("Ada", room, rooms.Awaiting{Within: "1h", Text: "Go on."}).Say, "await_set")
	w.want("cancelled", w.as("Ada", home, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) {
		return c.CancelAwait(ctx, tx, 1)
	}).Say, "await_cancelled")
	w.clock.Advance(time.Hour)
	due()
	due()
	w.want("given up", told(), "4 expired")
	w.must(w.rooms.Archive(t.Context(), room))
	end("t3", "stopped", "")
	w.want("nobody waits for an archived room", told(), "")
	w.want("nothing is left", fmt.Sprint(len(w.as("Ada", home, func(ctx context.Context, c rooms.Call, tx pgx.Tx) (rooms.Result, error) { return c.Wakes(ctx, tx) }).Awaits)), "0")
}
