package favorites_test

import (
	"errors"
	"fmt"
	"math"
	"slices"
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
	"github.com/letterati/letterati/internal/favorites"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/skills"
	"github.com/letterati/letterati/internal/testpg"
	"github.com/letterati/letterati/internal/timeline"
)

// world is a room with the user, two agents and a coding agent, whose timelines the tests
// write themselves.
type world struct {
	t     *testing.T
	pool  *pgxpool.Pool
	clock *clock.Fake
	kept  favorites.Store
	room  uuid.UUID
	// ids are the persons, and members what they are in the room.
	ids, members, contexts map[string]uuid.UUID
	n                      int
}

func newWorld(t *testing.T) *world {
	t.Helper()
	t.Parallel()
	pool, clk := testpg.Pool(t), clock.NewFake(time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC))
	w := &world{t: t, pool: pool, clock: clk, kept: favorites.Store{Pool: pool, Clock: clk}, room: uuid.New(), ids: map[string]uuid.UUID{}, members: map[string]uuid.UUID{}, contexts: map[string]uuid.UUID{}}
	if _, err := dbq.New(pool).EnsureInstallation(t.Context(), clk.Now()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Ada", "Bo"} {
		w.ids[name] = uuid.New()
		w.must(agents.New(pool, clk, &bell.Bell{}).Write(t.Context(), agents.First{Agent: w.ids[name], Letter: events.Letter{To: name, Text: "Hello.", Sign: "Kim"}, About: "It is " + name + ".", Language: "en", TZ: "UTC"}))
		w.exec("UPDATE agents SET awake_at = $1 WHERE awake_at IS NULL", clk.Now())
	}
	w.must(rooms.New(pool, clk, &bell.Bell{}).Open(t.Context(), rooms.Opening{ID: w.room, With: []uuid.UUID{w.ids["Ada"], w.ids["Bo"]}, Text: "Hello, both.", TZ: "UTC"}))
	w.ids["Codex"], w.members["Codex"] = uuid.New(), uuid.New()
	w.exec("INSERT INTO coding_agents (id, vendor, space_name, directory, model, effort, permission, language, created_at) VALUES ($1, 'codex', 'Laptop', '/work', '', '', 'config', 'en', now())", w.ids["Codex"])
	w.exec("INSERT INTO members (id, conversation_id, coding_agent_id, joined_at) VALUES ($1, $2, $3, now())", w.members["Codex"], w.room, w.ids["Codex"])
	for _, name := range []string{"Ada", "Bo"} {
		w.members[name] = w.member("m.person_id = $2", w.ids[name])
		w.write(name, func(_ pgx.Tx, tl *timeline.Writer) error {
			c, err := tl.Begin(t.Context(), "", "", "", "", "", skills.Standing{}, nil, nil)
			w.contexts[name] = c.ID
			return err
		})
	}
	w.members["Kim"] = w.member("p.kind = $2", "user")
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

func (w *world) member(where string, arg any) (id uuid.UUID) {
	w.t.Helper()
	w.must(w.pool.QueryRow(w.t.Context(), "SELECT m.id FROM members m JOIN persons p ON p.id = m.person_id WHERE m.conversation_id = $1 AND "+where, w.room, arg).Scan(&id))
	return id
}

func (w *world) write(agent string, fn func(tx pgx.Tx, tl *timeline.Writer) error) {
	w.t.Helper()
	w.clock.Advance(time.Second)
	w.must(pgx.BeginFunc(w.t.Context(), w.pool, func(tx pgx.Tx) error {
		tl, err := timeline.Write(w.t.Context(), tx, w.ids[agent], w.members[agent], w.clock.Now())
		if err != nil {
			return err
		}
		return fn(tx, tl)
	}))
}

// happens is something in the room. Nobody has heard it yet.
func (w *world) happens(kind, by string) (id int64) {
	w.t.Helper()
	w.n++
	w.must(pgx.BeginFunc(w.t.Context(), w.pool, func(tx pgx.Tx) (err error) {
		id, _, err = events.Record(w.t.Context(), tx, events.New{RequestID: fmt.Sprint("test ", w.n), Kind: kind, Conversation: w.room, Author: w.members[by], Payload: events.Message{Text: "Words."}, At: w.clock.Now(), TZ: "UTC"})
		return err
	}))
	return id
}

// hears puts something on an agent's timeline, as a reason to wake.
func (w *world) hears(agent string, event int64) int64 {
	w.t.Helper()
	w.write(agent, func(tx pgx.Tx, tl *timeline.Writer) error {
		if err := events.Hold(w.t.Context(), tx, event, w.members[agent]); err != nil {
			return err
		}
		_, err := tl.Record(w.t.Context(), w.contexts[agent], timeline.KindHeard, event, nil)
		return err
	})
	return event
}

// says has an agent take a step in which it says something, and does not end its wake.
func (w *world) says(agent string) int64 {
	w.t.Helper()
	event := w.happens(events.KindMessage, agent)
	w.write(agent, func(_ pgx.Tx, tl *timeline.Writer) error {
		if _, err := tl.Record(w.t.Context(), w.contexts[agent], timeline.KindStep, 0, timeline.Step{Calls: []llm.ToolCall{{ID: "1", Name: "say"}}}); err != nil {
			return err
		}
		if _, err := tl.Append(w.t.Context(), w.contexts[agent], timeline.KindSaid, event, nil); err != nil {
			return err
		}
		_, err := tl.Record(w.t.Context(), w.contexts[agent], timeline.KindResult, 0, timeline.Result{CallID: "1", Name: "say"})
		return err
	})
	return event
}

func (w *world) rests(agent string) {
	w.t.Helper()
	w.write(agent, func(_ pgx.Tx, tl *timeline.Writer) error {
		_, err := tl.Record(w.t.Context(), w.contexts[agent], timeline.KindStep, 0, timeline.Step{Text: "That is all."})
		return err
	})
}

// is checks what messages the exchange of a message has.
func (w *world) is(message int64, on bool, want ...int64) timeline.Exchange {
	w.t.Helper()
	x, err := w.kept.Set(w.t.Context(), w.room, message, on)
	w.must(err)
	var got []int64
	for _, e := range x.Said {
		got = append(got, e.ID)
	}
	if !slices.Equal(got, want) {
		w.t.Errorf("message %d is in an exchange with %v, want %v", message, got, want)
	}
	return x
}

func TestAnExchangeIsKeptWhole(t *testing.T) {
	w := newWorld(t)
	w.hears("Ada", w.happens(events.KindMessage, "Kim"))
	w.says("Ada")
	w.rests("Ada")

	// One that goes on in several wakes, and in which the user adds something.
	asked := w.hears("Ada", w.happens(events.KindMessage, "Kim"))
	soon := w.says("Ada")
	added := w.hears("Ada", w.happens(events.KindMessage, "Kim"))
	w.rests("Ada")
	w.hears("Ada", w.happens(events.KindCommand, ""))
	built := w.says("Ada")
	w.rests("Ada")
	reviewed := w.hears("Ada", w.happens(events.KindMessage, "Codex"))
	more := w.says("Ada")
	alsoAdded := w.hears("Ada", w.happens(events.KindMessage, "Kim"))
	w.rests("Ada")
	answered := w.hears("Ada", w.happens(events.KindMessage, "Bo"))
	w.rests("Ada")
	w.hears("Ada", w.happens(events.KindAwait, ""))
	done := w.says("Ada")
	w.rests("Ada")
	all := []int64{asked, soon, added, built, reviewed, more, alsoAdded, answered, done}

	// And one that a reminder began.
	w.hears("Ada", w.happens(events.KindReminder, ""))
	reminded := w.says("Ada")
	w.rests("Ada")

	first := w.is(soon, true, all...)
	for _, message := range []int64{built, more, done} {
		if x := w.is(message, true, all...); x.First != first.First || x.Last != first.Last {
			t.Errorf("message %d is in the exchange %d to %d, want %d to %d", message, x.First, x.Last, first.First, first.Last)
		}
	}
	later := w.is(reminded, true, reminded)
	if n, err := w.kept.Count(t.Context(), w.ids["Ada"]); err != nil || n != 2 {
		t.Fatalf("%d are kept (%v), want 2", n, err)
	}
	page, older, err := w.kept.List(t.Context(), w.ids["Ada"], math.MaxInt64, 1)
	if err != nil || len(page) != 1 || page[0].First != later.First || !older {
		t.Fatalf("the first page is %+v, more %v (%v), want the later one alone and more", page, older, err)
	}
	page, older, err = w.kept.List(t.Context(), w.ids["Ada"], later.First, 1)
	if err != nil || len(page) != 1 || page[0].First != first.First || older {
		t.Fatalf("the second page is %+v, more %v (%v), want the first one alone", page, older, err)
	}

	steps, err := w.kept.Steps(t.Context(), w.ids["Ada"], first.First)
	w.must(err)
	if n := len(steps.Traces); steps.Traces[0].Seq != first.Last || steps.Traces[n-1].Seq != first.First || len(steps.Wakes) != 5 {
		t.Errorf("the steps are %d to %d in %d wakes, want %d to %d in 5", steps.Traces[n-1].Seq, steps.Traces[0].Seq, len(steps.Wakes), first.First, first.Last)
	}

	w.is(reminded, false, reminded)
	w.is(built, false, all...)
	if _, err := w.kept.Steps(t.Context(), w.ids["Ada"], first.First); !errors.Is(err, favorites.ErrNone) {
		t.Errorf("the steps of one that is no longer kept: %v, want none", err)
	}
}

func TestAKeptExchangeGrows(t *testing.T) {
	w := newWorld(t)
	asked := w.hears("Ada", w.happens(events.KindMessage, "Kim"))
	soon := w.says("Ada")
	x := w.is(soon, true, asked, soon)
	w.rests("Ada")
	w.hears("Ada", w.happens(events.KindCommand, ""))
	done := w.says("Ada")
	kept, err := w.kept.In(t.Context(), w.room)
	w.must(err)
	if len(kept) != 1 || kept[0].First != x.First || kept[0].Said[len(kept[0].Said)-1].ID != done {
		t.Errorf("kept is %+v, want the same one up to message %d", kept, done)
	}
}

func TestFavoritesBelongToOneAgent(t *testing.T) {
	w := newWorld(t)
	asked := w.happens(events.KindMessage, "Kim")
	w.hears("Ada", asked)
	w.hears("Bo", asked)
	ada, bo := w.says("Ada"), w.says("Bo")
	w.is(bo, true, asked, bo)
	if n, err := w.kept.Count(t.Context(), w.ids["Ada"]); err != nil || n != 0 {
		t.Errorf("%d are kept of Ada (%v), want none", n, err)
	}
	w.is(ada, false, asked, ada)
	if n, err := w.kept.Count(t.Context(), w.ids["Bo"]); err != nil || n != 1 {
		t.Errorf("%d are kept of Bo (%v), want 1", n, err)
	}

	// Nobody else's words are an agent's, and none is found from another conversation.
	for what, message := range map[string]int64{"the user": asked, "a coding agent": w.hears("Ada", w.happens(events.KindMessage, "Codex")), "nobody": math.MaxInt32} {
		if _, err := w.kept.Set(t.Context(), w.room, message, true); !errors.Is(err, favorites.ErrNone) {
			t.Errorf("keep what %s said: %v, want none", what, err)
		}
	}
	// What an agent opened a room with it hears of itself, once somebody answers.
	opened := w.hears("Bo", w.happens(events.KindMessage, "Bo"))
	w.is(opened, true, asked, bo, opened)
	if _, err := w.kept.Set(t.Context(), uuid.New(), ada, true); !errors.Is(err, favorites.ErrNone) {
		t.Errorf("keep a message from elsewhere: %v, want none", err)
	}
}
