package presence

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/testpg"
)

var start = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

type world struct {
	*Service
	t     *testing.T
	clock *clock.Fake
}

func newWorld(t *testing.T, pool *pgxpool.Pool) *world {
	t.Helper()
	c := clock.NewFake(start)
	return &world{New(Options{Pool: pool, Clock: c, Log: slog.New(slog.DiscardHandler), Bell: &bell.Bell{}}), t, c}
}

func (w *world) is(want bool, when string) {
	w.t.Helper()
	if w.Present() != want {
		w.t.Errorf("present %v %s", !want, when)
	}
}

// tab is a page as it behaves: it reports every five seconds while it is seen.
type tab struct {
	w    *world
	r    Report
	used time.Time
}

func (w *world) tab() *tab {
	return &tab{w: w, r: Report{Page: uuid.New(), Visible: true, Sounds: true}}
}

func (p *tab) report() {
	p.r.Number++
	p.r.Idle = p.w.clock.Now().Sub(p.used)
	p.w.Report(p.r)
}

func (p *tab) use() {
	p.used = p.w.clock.Now()
	p.r.Uses++
	p.report()
}

func (w *world) passes(d time.Duration, open ...*tab) {
	for range d / (5 * time.Second) {
		w.clock.Advance(5 * time.Second)
		for _, p := range open {
			p.report()
		}
	}
}

func TestOnlyWhoDoesSomethingIsThere(t *testing.T) {
	w := newWorld(t, nil)
	p := w.tab()
	p.report()
	w.is(false, "at a page that was only opened")
	p.use()
	w.is(true, "at a page in use")
	w.passes(15*time.Minute-5*time.Second, p)
	w.is(true, "almost 15 minutes later")
	w.passes(5*time.Second, p)
	w.is(false, "15 minutes later")
	p.r.Visible = false
	p.report()
	p.r.Visible = true
	p.report()
	w.is(false, "at a page that is seen again")
	p.use()
	w.is(true, "back again")
	p.r.Visible = false
	p.report()
	w.is(false, "behind another tab")
}

func TestWhoSpeaksElsewhereHasLeft(t *testing.T) {
	w := newWorld(t, nil)
	p := w.tab()
	p.use()
	w.passes(5*time.Second, p)
	w.Elsewhere(w.clock.Now())
	w.is(false, "after they spoke elsewhere")
	w.passes(time.Minute, p)
	w.is(false, "at a page that is still open")
	p.use()
	w.is(true, "back again")
	w.Elsewhere(w.clock.Now().Add(-time.Second))
	w.is(true, "when it is told late")
}

func TestAPageGoesAway(t *testing.T) {
	w := newWorld(t, nil)
	p, other := w.tab(), w.tab()
	p.use()
	w.passes(10 * time.Second)
	w.is(true, "when two reports got lost")
	w.passes(5 * time.Second)
	w.is(false, "when three did")
	// The machine slept, and the first thing the page does is to report.
	w.clock.Advance(time.Hour)
	p.report()
	w.is(false, "when the machine wakes up")
	p.use()
	other.use()
	p.r.Visible = false
	p.report()
	w.is(true, "while another page is open")
	w.passes(15*time.Second, p)
	w.is(false, "when that is gone too")
}

func TestReportsThatComeLate(t *testing.T) {
	w := newWorld(t, nil)
	p := w.tab()
	p.use()
	open := p.r
	open.Number++
	p.r.Number = open.Number + 1
	p.r.Visible = false
	w.Report(p.r)
	w.Report(open)
	w.is(false, "by a report from before the page went")

	// Each is ten seconds on its way, and says how things stood when it left.
	p.r.Visible = true
	p.use()
	for range 14*6 + 5 {
		idle := w.clock.Now().Sub(p.used)
		w.clock.Advance(10 * time.Second)
		p.r.Number++
		p.r.Idle = idle
		w.Report(p.r)
	}
	w.is(true, "just before 15 minutes")
	w.clock.Advance(10 * time.Second)
	p.r.Number++
	p.r.Idle = 0 // however wrong it is
	w.Report(p.r)
	w.is(false, "by the same use, told anew")
	p.r.Idle = -time.Hour
	p.r.Uses++
	p.r.Number++
	w.Report(p.r)
	w.passes(15*time.Minute, p)
	w.is(false, "by a use in the future")
}

func TestPagesAreForgotten(t *testing.T) {
	w := newWorld(t, nil)
	for range 50 {
		w.tab().use()
	}
	w.clock.Advance(inUse)
	w.tab().use()
	if len(w.pages) != 1 {
		t.Errorf("%d pages are known", len(w.pages))
	}
}

func TestRightAfterAStart(t *testing.T) {
	w := newWorld(t, nil)
	wait := func() chan error {
		done := make(chan error, 1)
		n := w.clock.Waiters()
		go func() { done <- w.Wait(t.Context()) }()
		for w.clock.Waiters() == n {
			time.Sleep(time.Millisecond)
		}
		return done
	}
	nobody := wait()
	w.clock.Advance(first - time.Second)
	idle := w.tab()
	idle.report() // it says nothing about others
	if w.Known() {
		t.Error("it is known already")
	}
	select {
	case err := <-nobody:
		t.Fatalf("it did not wait: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	w.clock.Advance(time.Second)
	if err := <-nobody; err != nil || !w.Known() || w.Present() {
		t.Errorf("%v, known %v", err, w.Known())
	}
	w = newWorld(t, nil)
	somebody := wait()
	w.tab().use()
	if err := <-somebody; err != nil || w.clock.Now() != start {
		t.Error(err)
	}
	w = newWorld(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := w.Wait(ctx); err == nil {
		t.Error("it does not end with the core")
	}
}

func TestOnePageMakesTheSound(t *testing.T) {
	w := newWorld(t, nil)
	here, there := uuid.New(), uuid.New()
	a, b := w.tab(), w.tab()
	last := w.Sound()
	rings := func(want *tab, what string) {
		t.Helper()
		now := w.Sound()
		switch {
		case want == nil && now != last:
			t.Errorf("a sound: %s", what)
		case want != nil && (now.Number == last.Number || now.Page != want.r.Page):
			t.Errorf("not by the right one: %s", what)
		}
		last = now
	}
	w.ring(here)
	rings(nil, "nobody is there")
	a.use()
	w.clock.Advance(time.Second)
	b.use()
	w.ring(here)
	rings(b, "the one used last")
	w.passes(5*time.Second, a, b)
	w.ring(here)
	w.ring(there)
	rings(nil, "right after another")
	w.passes(5*time.Second, a, b)
	b.r.Sounds = false
	b.report()
	w.ring(here)
	rings(a, "the one that can")

	w.passes(10*time.Second, a, b)
	b.r.Reading = here
	b.use()
	w.ring(here)
	rings(nil, "the user reads along")
	w.ring(there)
	rings(a, "in another conversation")
	w.passes(readingAlong, a, b)
	w.ring(here)
	rings(a, "they have not moved for a while")
	a.r.Sounds = false
	w.passes(10*time.Second, a, b)
	w.ring(here)
	a.r.Sounds = true
	a.report()
	w.ring(here)
	rings(a, "one that nobody made does not count")
	w.passes(inUse, a, b)
	w.ring(here)
	rings(nil, "they left")
}

// What is for the user makes a sound, once each, and what was there before does
// not.
func TestWhatMakesASound(t *testing.T) {
	t.Parallel()
	pool := testpg.Pool(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := dbq.New(pool).EnsureInstallation(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	room, coding := uuid.New(), uuid.New()
	exec("INSERT INTO conversations (id, topic, created_at) VALUES ($1, 'Paint', now())", room)
	member := map[string]uuid.UUID{}
	for _, name := range []string{"Kim", "Ada", "Bea"} {
		person := uuid.New()
		member[name] = uuid.New()
		exec("INSERT INTO persons (id, kind, name, created_at) VALUES ($1, CASE $2::text WHEN 'Kim' THEN 'user' ELSE 'agent' END, $2, now())", person, name)
		exec("INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ($1, $2, $3, now())", member[name], room, person)
	}
	member["Codex"] = uuid.New()
	exec("INSERT INTO coding_agents (id, vendor, space_name, directory, model, effort, permission, language, created_at) VALUES ($1, 'codex', 'Laptop', '/work', 'm', '', 'config', 'en', now())", coding)
	exec("INSERT INTO members (id, conversation_id, coding_agent_id, joined_at) VALUES ($1, $2, $3, now())", member["Codex"], room, coding)

	w := newWorld(t, pool)
	happens := func(kind, by string, to ...string) {
		t.Helper()
		payload := map[string]any{"text": "hello"}
		var named []uuid.UUID
		for _, name := range to {
			named = append(named, member[name])
		}
		if len(named) > 0 {
			payload["to"] = named
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		exec("INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) VALUES ($1, $2, $3, $4, $5, now(), '')", uuid.NewString(), kind, room, member[by], raw)
	}
	asks := func() uuid.UUID {
		id := uuid.New()
		exec("INSERT INTO coding_requests (id, coding_agent_id, body, asked_at) VALUES ($1, $2, '{}', now())", id, coding)
		return id
	}
	happens("message", "Ada")
	before := asks()

	page := w.tab()
	page.use()
	// Each time it listens is one call here. Run listens once more after each sound,
	// since that rings the bell too, and nobody can tell from outside which round has
	// seen what.
	h := &heard{asked: map[uuid.UUID]bool{}}
	listen := func() {
		t.Helper()
		if err := w.listen(t.Context(), h); err != nil {
			t.Fatal(err)
		}
	}
	listen()
	if w.Sound().Number != 0 {
		t.Fatal("what was there before makes a sound")
	}
	for what, c := range map[string]struct {
		happens func()
		sound   bool
	}{
		"an agent speaks to everybody":    {func() { happens("message", "Ada") }, true},
		"to the user among others":        {func() { happens("message", "Ada", "Bea", "Kim") }, true},
		"to another agent alone":          {func() { happens("message", "Ada", "Bea") }, false},
		"the user speaks":                 {func() { happens("message", "Kim") }, false},
		"a coding agent ends its turn":    {func() { happens("message", "Codex") }, true},
		"a coding agent answers an agent": {func() { happens("message", "Codex", "Ada") }, false},
		"a room gets another name":        {func() { happens("renamed", "Ada") }, false},
		"a coding agent asks":             {func() { asks() }, true},
		"it asks no more":                 {func() { exec("UPDATE coding_requests SET state = 'gone' WHERE id = $1", before) }, false},
		"several things happen":           {func() { happens("message", "Bea"); happens("message", "Ada"); asks() }, true},
	} {
		w.passes(apart, page)
		last := w.Sound().Number
		c.happens()
		listen()
		want := last
		if c.sound {
			want++
		}
		if got := w.Sound().Number; got != want {
			t.Errorf("%s: %d sounds", what, got-last)
		}
	}

	// Run does so when the bell rings.
	var running sync.WaitGroup
	ctx, cancel := context.WithCancel(t.Context())
	defer running.Wait()
	defer cancel()
	running.Go(func() { w.Run(ctx) })
	for w.clock.Waiters() == 0 {
		time.Sleep(time.Millisecond)
	}
	w.passes(apart, page)
	last := w.Sound().Number
	happens("message", "Ada")
	w.Bell.Ring()
	for deadline := time.Now().Add(10 * time.Second); w.Sound().Number == last; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no sound when the bell rings")
		}
	}
}

// Whoever has a conversation open is at that, though they do nothing, and at no other.
func TestWhoHasAConversationOpen(t *testing.T) {
	w := newWorld(t, nil)
	chat := uuid.New()
	at := func(want bool, when string) {
		t.Helper()
		if w.At(chat) != want {
			t.Errorf("there %v %s", !want, when)
		}
	}
	one, two := w.tab(), w.tab()
	one.report()
	at(false, "with another page")
	two.r.Open = chat
	two.report()
	at(true, "when one shows it")
	w.is(false, "for that")
	w.clock.Advance(3*time.Minute - time.Second)
	at(true, "while it may only be out of reach")
	w.clock.Advance(time.Second)
	at(false, "after three minutes without a word")
	two.report()
	two.r.Visible = false
	two.report()
	at(false, "behind another tab")
	two.r.Visible, two.r.Open = true, uuid.New()
	two.report()
	at(false, "with another conversation")
}
