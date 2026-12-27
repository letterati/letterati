package rooms_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
)

// Of what waits for the user the right agent is told, once, of all that is for it, and of
// nothing that is over, that they have seen, or that an agent is told of anyway.
func TestWhatWaitsForTheUserIsTold(t *testing.T) {
	w := newWorld(t, "Ada", "Bea", "Cy")
	in := func(fn func(tx pgx.Tx) error) error { return pgx.BeginFunc(t.Context(), w.pool, fn) }
	member := func(room, who uuid.UUID) (id uuid.UUID) {
		t.Helper()
		w.must(w.pool.QueryRow(t.Context(), "SELECT m.id FROM members m LEFT JOIN persons p ON p.id = m.person_id WHERE m.conversation_id = $1 AND (m.coding_agent_id = $2 OR m.person_id = $2 OR $2 = '00000000-0000-0000-0000-000000000000' AND p.kind = 'user')", room, who).Scan(&id))
		return id
	}
	hers := w.coding("Fix the door.", "Ada")
	hersCodex := w.ids["Codex"]
	other := w.coding("Fix the window.", "Ada")
	otherCodex := w.ids["Codex"]
	alone := w.coding("Fix the roof.")
	aloneCodex := w.ids["Codex"]
	ends := func(room, codex uuid.UUID, state, text string, by ...uuid.UUID) {
		t.Helper()
		id := uuid.NewString()
		end := rooms.TurnEnd{Conversation: room, Member: member(room, codex), Request: id, Text: text, Turn: events.Turn{ID: id[:8], State: state}, Now: w.clock.Now()}
		for _, who := range by {
			end.For = append(end.For, member(room, who))
		}
		w.must(in(func(tx pgx.Tx) error { return rooms.EndTurn(t.Context(), tx, end) }))
	}
	asks := func(room, codex uuid.UUID, what string) uuid.UUID {
		t.Helper()
		id := uuid.New()
		w.must(in(func(tx pgx.Tx) error {
			if err := dbq.New(tx).PutCodingRequest(t.Context(), dbq.PutCodingRequestParams{ID: id, CodingAgentID: codex, TurnID: uuid.New(), Body: []byte("{}"), Now: w.clock.Now()}); err != nil {
				return err
			}
			return rooms.Asks(t.Context(), tx, room, id, what, events.Waits{By: "Codex", Request: json.RawMessage(`{"command":"` + what + `"}`)}, w.clock.Now())
		}))
		return id
	}
	last := w.count("SELECT max(id) FROM events")
	var seenAt time.Time
	broken := errors.New("killed")
	// told is what whom was told after a while, by a core that is killed before it is
	// done, and by the next.
	told := func() string {
		t.Helper()
		w.clock.Advance(rooms.AwayFor)
		tell := func(then error) error {
			all, err := rooms.WaitsForUser(t.Context(), w.pool)
			w.must(err)
			var ids []int64
			for _, one := range all {
				ids = append(ids, one.ID)
			}
			return in(func(tx pgx.Tx) error {
				if err := rooms.TellAway(t.Context(), tx, ids, seenAt.After, w.clock.Now()); err != nil {
					return err
				}
				return then
			})
		}
		if err := tell(broken); !errors.Is(err, broken) {
			t.Fatal(err)
		}
		w.must(tell(nil))
		w.must(tell(nil))
		rows, err := w.pool.Query(t.Context(), `SELECT p.name, e.payload, d.wakes AND e.conversation_id = a.main_conversation_id FROM events e
			JOIN deliveries d ON d.event_id = e.id JOIN members m ON m.id = d.member_id JOIN persons p ON p.id = m.person_id JOIN agents a ON a.person_id = p.id
			WHERE e.kind = 'away' AND e.id > $1 ORDER BY e.id`, last)
		w.must(err)
		var (
			out     []string
			name    string
			payload []byte
			wakes   bool
		)
		_, err = pgx.ForEachRow(rows, []any{&name, &payload, &wakes}, func() error {
			var a events.Away
			if err := json.Unmarshal(payload, &a); err != nil {
				return err
			}
			var each []string
			for _, one := range a.Waits {
				what := string(one.Request)
				if one.Turn != nil {
					what = one.Turn.State + " " + one.Last
				}
				each = append(each, one.Topic+" "+one.By+" "+what)
			}
			out = append(out, fmt.Sprintf("%s %v: %s", name, wakes, strings.Join(each, ", ")))
			return nil
		})
		w.must(err)
		last = w.count("SELECT max(id) FROM events")
		w.want("nothing is left", fmt.Sprint(w.count("SELECT count(*) FROM user_waits")), "0")
		return strings.Join(out, "|")
	}
	user := uuid.Nil

	asks(hers, hersCodex, "make")
	ends(other, otherCodex, "failed", "No glass.", user)
	w.want("two rooms at once", told(), `Ada true: Fix the door. Codex {"command": "make"}, Fix the window. Codex failed No glass.`)

	w.want("answered before", fmt.Sprint(in(func(tx pgx.Tx) error {
		_, err := dbq.New(tx).DecideCodingRequest(t.Context(), dbq.DecideCodingRequestParams{ID: asks(hers, hersCodex, "rm"), State: "denied", StepState: "stopped", Now: w.clock.Now()})
		return err
	})), "<nil>")
	w.want("of what is answered", told(), "")

	ends(hers, hersCodex, "done", "Fixed.", user)
	seenAt = w.clock.Now().Add(time.Minute)
	w.want("a user who was at a page since", told(), "")
	seenAt = time.Time{}

	ends(hers, hersCodex, "stopped", "", user)
	ends(hers, hersCodex, "done", "For her.", w.ids["Ada"])
	ends(hers, hersCodex, "done", "For both.", w.ids["Ada"], user)
	w.want("what they stopped, or an agent is told of", told(), "")

	ends(hers, hersCodex, "done", "Fixed.", user)
	w.ids["Codex"] = hersCodex
	w.must(w.user(hers, "And the hinges.", "Codex"))
	asks(other, otherCodex, "make")
	w.must(w.rooms.Archive(t.Context(), other))
	w.want("where it goes on, and an archived room", told(), "")

	w.want("set", w.awaits("Ada", hers, rooms.Awaiting{Action: "set", Condition: "stopped", Every: true, Text: "Look."}).Say, "await_set")
	asks(hers, hersCodex, "make")
	ends(hers, hersCodex, "done", "Fixed.", user)
	w.want("what she waits for herself", told(), "")

	ends(alone, aloneCodex, "done", "Dry.", user)
	w.want("nobody may see a room without an agent", told(), "")
	w.exec("UPDATE agents SET sees_agentless_rooms = true WHERE person_id IN ($1, $2)", w.ids["Bea"], w.ids["Cy"])
	w.must(w.user(w.main("Bea"), "Hello."))
	ends(alone, aloneCodex, "unbegun", "", user)
	w.want("the one they spoke to last", told(), "Bea true: Fix the roof. Codex unbegun ")
}
