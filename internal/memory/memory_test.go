package memory_test

import (
	"fmt"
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
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/skills"
	"github.com/letterati/letterati/internal/testpg"
	"github.com/letterati/letterati/internal/timeline"
)

var start = time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)

type world struct {
	t     *testing.T
	pool  *pgxpool.Pool
	clock *clock.Fake
	n     int
	me    *agent
}

// agent is one that is in the middle of something.
type agent struct {
	agents.Agent
	user uuid.UUID
	now  uuid.UUID
	step int64
}

func newWorld(t *testing.T) *world {
	t.Helper()
	t.Parallel()
	w := &world{t: t, pool: testpg.Pool(t), clock: clock.NewFake(start)}
	if _, err := dbq.New(w.pool).EnsureInstallation(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	w.me = w.agent("Ferney")
	return w
}

func (w *world) agent(name string) *agent {
	w.t.Helper()
	ctx, store := w.t.Context(), agents.New(w.pool, w.clock, &bell.Bell{})
	id := uuid.New()
	if err := store.Write(ctx, agents.First{Agent: id, Letter: events.Letter{To: name, Text: "Hello.", Sign: "Kim"}, Language: "en"}); err != nil {
		w.t.Fatal(err)
	}
	list, err := store.List(ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	a := &agent{Agent: list[slices.IndexFunc(list, func(a agents.Agent) bool { return a.ID == id })]}
	if err := w.pool.QueryRow(ctx, "SELECT id FROM members WHERE conversation_id = $1 AND id <> $2", a.Conversation, a.Member).Scan(&a.user); err != nil {
		w.t.Fatal(err)
	}
	w.write(a, func(_ pgx.Tx, t *timeline.Writer) error {
		c, err := t.Begin(ctx, "", "", "", "", "", skills.Standing{}, nil, nil)
		if err != nil {
			return err
		}
		a.now = c.ID
		a.step, err = t.Append(ctx, c.ID, timeline.KindStep, 0, timeline.Step{Text: "thinks of peanuts"})
		return err
	})
	return a
}

func (w *world) write(a *agent, fn func(tx pgx.Tx, t *timeline.Writer) error) {
	w.t.Helper()
	if err := pgx.BeginFunc(w.t.Context(), w.pool, func(tx pgx.Tx) error {
		t, err := timeline.Write(w.t.Context(), tx, a.ID, a.Member, w.clock.Now())
		if err != nil {
			return err
		}
		return fn(tx, t)
	}); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) edit(name, old, with string) memory.Result {
	w.t.Helper()
	var res memory.Result
	w.write(w.me, func(tx pgx.Tx, _ *timeline.Writer) (err error) {
		res, err = memory.Edit(w.t.Context(), tx, memory.Change{Agent: w.me.ID, Step: w.me.step, At: w.clock.Now(), Name: name, Old: old, New: with})
		return err
	})
	return res
}

func (w *world) read(name string, start int) memory.Result {
	w.t.Helper()
	res, err := memory.Read(w.t.Context(), w.pool, w.me.ID, name, start)
	if err != nil {
		w.t.Fatal(err)
	}
	return res
}

// is checks the text of a note, and how many versions led to it.
func (w *world) is(name, text string, n int) {
	w.t.Helper()
	all, err := memory.Versions(w.t.Context(), w.pool, w.me.ID, name)
	if err != nil {
		w.t.Fatal(err)
	}
	if len(all) != n || n > 0 && (all[0].Text != text || all[0].Version != n) {
		w.t.Fatalf("%q has %d versions, the last %+v; want %d and %q", name, len(all), all[:min(1, len(all))], n, text)
	}
}

// says checks which text a result is told with, and what is in it.
func says(t *testing.T, r memory.Result, say string, has ...string) {
	t.Helper()
	text := prompt.Voice{Language: "en", Name: "Ferney", User: "Kim"}.Memory(r)
	if r.Say != say {
		t.Errorf("%s, want %s: %s", r.Say, say, text)
	}
	for _, h := range has {
		if !strings.Contains(text, h) {
			t.Errorf("%q is not in: %s", h, text)
		}
	}
}

func TestItWritesDownWhatItKeeps(t *testing.T) {
	w := newWorld(t)
	says(t, w.read("", 0), "memory_blank", `{"memory":"private","characters":0}`)
	says(t, w.edit("", "", "- Lives in Oslo"), "memory_saved", `"characters":15,"max":8000`)
	says(t, w.edit(" ", "", "- Can’t have peanuts"), "memory_saved")
	w.is("", "- Lives in Oslo\n- Can’t have peanuts", 2)
	w.clock.Advance(time.Minute)
	says(t, w.edit("", "Oslo", "Kyoto"), "memory_saved")
	says(t, w.edit("", "- Lives in Kyoto\n", ""), "memory_saved")
	w.is("", "- Can’t have peanuts", 4)
	if list, err := memory.Private(t.Context(), w.pool, w.me.ID); err != nil || list != "- Can’t have peanuts" {
		t.Errorf("list %q %v", list, err)
	}

	// A text that ends its last line gets no empty one in between.
	says(t, w.edit("Kyoto trip", "", "24 December\n"), "memory_created", `"memory":"note:Kyoto trip","created":true`, `"max":5000`)
	says(t, w.edit("  Kyoto trip ", "", "back on the 28th \x00"), "memory_saved")
	w.is("Kyoto trip", "24 December\nback on the 28th ", 2)

	says(t, w.edit("Kyoto trip", "24 December\nback on the 28th ", " \n"), "memory_deleted", `"deleted":true`)
	says(t, w.read("Kyoto trip", 1), "memory_no_note", `"notes":[]`)
	says(t, w.edit("A diet", "", "Tea"), "memory_created")
	says(t, w.read("Kyoto trip", 1), "memory_no_note", `"memory":"note:Kyoto trip","notes":["note:A diet"]`)
	all, err := memory.Current(t.Context(), w.pool, w.me.ID)
	if err != nil || len(all) != 3 || all[0].Name != "" || all[1].Name != "A diet" || all[2].Text != "" || all[2].Version != 3 || !all[0].At.Equal(start.Add(time.Minute)) {
		t.Errorf("all %+v %v", all, err)
	}
	says(t, w.edit("Kyoto trip", "", "again"), "memory_created")
	w.is("Kyoto trip", "again", 4)
}

func TestAChangeIsRefused(t *testing.T) {
	w := newWorld(t)
	says(t, w.edit("", "this", "that"), "memory_empty", `"memory":"private"`)
	says(t, w.edit("", "", "- aaa\n- b"), "memory_saved")
	for say, c := range map[string][3]string{
		"memory_not_found":  {"", "- B", "d"},
		"memory_ambiguous":  {"", "aa", "d"}, // they overlap
		"memory_same":       {"", "aaa", "aaa"},
		"memory_nothing":    {"", "", " \n"},
		"memory_empty":      {"nothing", "a", "b"},
		"memory_name_lines": {"two\u2028lines", "", "x"},
		"memory_name_long":  {strings.Repeat("é", 61), "", "x"},
	} {
		if r := w.edit(c[0], c[1], c[2]); r.Say != say || !r.Refused {
			t.Errorf("%q: %+v, want %s", c, r, say)
		}
	}
	w.is("", "- aaa\n- b", 1)
	w.is("nothing", "", 0)
	says(t, w.edit(strings.Repeat("é", 60), "", "x"), "memory_created")
}

// What names nothing is not taken for the private memory, which has no name of its own.
func TestWhatACallNames(t *testing.T) {
	for given, want := range map[string]memory.Which{
		"private": {Private: true}, " public ": {Public: true}, "note: Kyoto trip": {Note: "Kyoto trip"}, "note:public": {Note: "public"}, "room_1A2B3C4D": {Room: "1a2b3c4d"},
		"": {}, "null": {}, "note:": {}, "note: \x00": {}, "Kyoto trip": {}, "1a2b3c4d": {}, "file_7": {},
	} {
		if got, is := memory.ReadWhich(given); got != want || is != (want != memory.Which{}) {
			t.Errorf("%q is %+v, %v", given, got, is)
		}
	}
}

func TestNothingIsCutToFit(t *testing.T) {
	w := newWorld(t)
	for name, most := range map[string]int{"": memory.MaxPrivate, "a note": memory.MaxNote} {
		full := "a" + strings.Repeat("字", most-2) + "z" // characters, not bytes
		if r := w.edit(name, "", full); r.Refused || r.Size != most {
			t.Fatalf("%q: %+v", name, r)
		}
		says(t, w.edit(name, "a", "aé"), "memory_too_long", fmt.Sprint(most+1), fmt.Sprint(most))
		w.is(name, full, 1)
		// One that is too long already, from before there was less room, may
		// get shorter, but no longer, nor stay as long.
		if _, err := w.pool.Exec(t.Context(), "UPDATE memories SET text = text || 'tenletters' WHERE name = $1", name); err != nil {
			t.Fatal(err)
		}
		says(t, w.edit(name, "a", "b"), "memory_too_long")
		says(t, w.edit(name, "a", ""), "memory_still_too_long", fmt.Sprint(most+9))
		w.is(name, full[1:]+"tenletters", 2)
	}
}

func TestALongTextIsReadInParts(t *testing.T) {
	w := newWorld(t)
	var lines []string
	for i := range 78 {
		lines = append(lines, fmt.Sprintf("%02d %s", i+1, strings.Repeat("x", 97)))
	}
	w.edit("", "", strings.Join(lines, "\n"))
	first := w.read("", 0)
	says(t, first, "memory_page", "{\"memory\":\"private\",\"first\":1,\"last\":53,\"total\":78,\"next\":54}\n01 x")
	rest := w.read("", first.Page.Next)
	says(t, rest, "memory_page", "\"first\":54,\"last\":78,\"total\":78,\"next\":null}\n54 x")
	if got := first.Page.Text + "\n" + rest.Page.Text; got != strings.Join(lines, "\n") {
		t.Errorf("the parts make %q", got)
	}
	says(t, w.read("", 79), "memory_no_line", `"line":79,"total":78`)

	w.edit("a note", "", strings.Repeat("y", memory.MaxNote))
	if r := w.read("a note", 1); len(r.Page.Text) != memory.MaxNote || r.Page.Cut {
		t.Errorf("a full note: %+v", r.Page)
	}
	w.edit("", strings.Join(lines, "\n"), strings.Repeat("z", 6000)+"\nend")
	says(t, w.read("", 1), "memory_page", `"next":2,"line_cut":true`)
	says(t, w.read("", 2), "memory_page", "\"next\":null}\nend")
}
