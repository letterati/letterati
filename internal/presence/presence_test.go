package presence

import (
	"context"
	"log/slog"
	"slices"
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
	return &tab{w: w, r: Report{Page: uuid.New(), Visible: true, MessageSounds: true}}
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
	p.r.Visible, p.r.InAdministration, p.r.Focused = true, true, true
	p.use()
	w.is(false, "in the administration")
	p.r.InAdministration = false
	p.report()
	w.is(true, "on the way out of it")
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
	a, b := w.tab(), w.tab()
	last := w.Sound()
	rings := func(want *tab, what string) {
		t.Helper()
		w.ring()
		now := w.Sound()
		switch {
		case want == nil && now != last:
			t.Errorf("a sound: %s", what)
		case want != nil && (now.Number == last.Number || now.Page != want.r.Page):
			t.Errorf("not by the right one: %s", what)
		}
		last = now
	}
	rings(nil, "nobody is there")
	a.use()
	w.clock.Advance(time.Second)
	b.use()
	rings(b, "the one used last")
	w.passes(5*time.Second, a, b)
	rings(nil, "right after another")
	w.passes(5*time.Second, a, b)
	b.r.MessageSounds = false
	b.report()
	rings(a, "the one that can")

	w.passes(apart, a, b)
	b.r.Focused = true
	b.report()
	rings(nil, "the user looks at one")
	b.r.InAdministration = true
	b.report()
	rings(a, "in the administration they see nothing of it")
	w.passes(apart, a, b)
	b.r.InAdministration, b.r.Visible = false, false
	b.report()
	a.r.MessageSounds = false
	a.report()
	rings(nil, "none can")
	a.r.MessageSounds = true
	a.report()
	rings(a, "one that nobody made does not count")
	w.passes(inUse, a, b)
	rings(nil, "they left")
}

// home is a database with the user Kim, an agent Ada, its main conversation, and a
// room with both and a coding agent.
type home struct {
	*world
	pool                 *pgxpool.Pool
	main, room           uuid.UUID
	kim, ada, codex, own uuid.UUID // members of the room, and Ada of the main conversation
	coding               uuid.UUID
	h                    heard
}

func (h *home) exec(q string, args ...any) {
	h.t.Helper()
	if _, err := h.pool.Exec(h.t.Context(), q, args...); err != nil {
		h.t.Fatalf("%s: %v", q, err)
	}
}

func newHome(t *testing.T) *home {
	t.Helper()
	pool := testpg.Pool(t)
	if _, err := dbq.New(pool).EnsureInstallation(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	id := uuid.New
	h := &home{world: newWorld(t, pool), pool: pool, main: id(), room: id(), kim: id(), ada: id(), codex: id(), own: id(), coding: id()}
	kim, ada := id(), id()
	h.exec("INSERT INTO conversations (id, topic, created_at) VALUES ($1, '', now()), ($2, 'Paint', now())", h.main, h.room)
	h.exec("INSERT INTO persons (id, kind, name, created_at) VALUES ($1, 'user', 'Kim', now()), ($2, 'agent', 'Ada', now())", kim, ada)
	h.exec("INSERT INTO agents (person_id, main_conversation_id, about, user_name, language) VALUES ($1, $2, '', '', 'en')", ada, h.main)
	h.exec("INSERT INTO coding_agents (id, vendor, space_name, directory, model, effort, permission, language, created_at) VALUES ($1, 'codex', 'Laptop', '/work', 'm', '', 'config', 'en', now())", h.coding)
	h.exec("INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ($1, $2, $3, now()), ($4, $5, $6, now()), ($7, $5, $3, now())", h.own, h.main, ada, h.kim, h.room, kim, h.ada)
	h.exec("INSERT INTO members (id, conversation_id, coding_agent_id, joined_at) VALUES ($1, $2, $3, now())", h.codex, h.room, h.coding)
	return h
}

func (h *home) happens(kind string, in, by uuid.UUID) (event int64) {
	h.t.Helper()
	if err := h.pool.QueryRow(h.t.Context(), "INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz) VALUES ($1, $2, $3, $4, '{}', now(), '') RETURNING id", uuid.NewString(), kind, in, by).Scan(&event); err != nil {
		h.t.Fatal(err)
	}
	return event
}

// listens is what Run does each time. Run itself does it once more after each sound,
// since that rings the bell too, and nobody can tell from outside which round has seen
// what.
func (h *home) listens() {
	h.t.Helper()
	if err := h.listen(h.t.Context(), &h.h); err != nil {
		h.t.Fatal(err)
	}
}

// What an agent says to the user in its main conversation makes a sound, once each,
// and what was there before does not.
func TestWhatIsHeardOfMessages(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	h.happens("message", h.main, h.own)
	page := h.tab()
	page.use()
	h.listens()
	if h.Sound().Number != 0 {
		t.Fatal("what was there before makes a sound")
	}
	for what, c := range map[string]struct {
		happens func()
		sound   bool
	}{
		"an agent speaks to the user":  {func() { h.happens("message", h.main, h.own) }, true},
		"twice":                        {func() { h.happens("message", h.main, h.own); h.happens("message", h.main, h.own) }, true},
		"in a room":                    {func() { h.happens("message", h.room, h.ada) }, false},
		"a coding agent ends its turn": {func() { h.happens("message", h.room, h.codex) }, false},
		"the user speaks":              {func() { h.happens("message", h.room, h.kim) }, false},
		"something else happens":       {func() { h.happens("nap", h.main, h.own) }, false},
	} {
		h.passes(apart, page)
		last := h.Sound().Number
		c.happens()
		h.listens()
		want := last
		if c.sound {
			want++
		}
		if got := h.Sound().Number; got != want {
			t.Errorf("%s: %d sounds", what, got-last)
		}
	}

	// Run does so when the bell rings.
	var running sync.WaitGroup
	ctx, cancel := context.WithCancel(t.Context())
	defer running.Wait()
	defer cancel()
	running.Go(func() { h.Run(ctx) })
	for h.clock.Waiters() == 0 {
		time.Sleep(time.Millisecond)
	}
	h.passes(apart, page)
	last := h.Sound().Number
	h.happens("message", h.main, h.own)
	h.Bell.Ring()
	for deadline := time.Now().Add(10 * time.Second); h.Sound().Number == last; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no sound when the bell rings")
		}
	}
}

// What the user waits for from a coding agent makes a sound when it is done or needs
// them, whether they are there or not.
func TestWhatIsHeardOfCodingAgents(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	begins := func() uuid.UUID {
		id := uuid.New()
		h.clock.Advance(time.Minute)
		h.exec("INSERT INTO coding_turns (id, coding_agent_id, model, effort, permission, state, started_at) VALUES ($1, $2, '', '', '', 'running', $3)", id, h.coding, h.clock.Now())
		return id
	}
	ends := func(turn uuid.UUID, state string, byUser bool) {
		h.exec("UPDATE coding_turns SET state = $2, asked_by_user = $3, ended_at = $4 WHERE id = $1", turn, state, byUser, h.clock.Now())
	}
	sends := func(turn uuid.UUID) { // a subagent
		h.exec("INSERT INTO coding_steps (turn_id, key, parent, kind, state, body, brief, started_at) VALUES ($1, 'sub', '', 'agent', 'running', '{}', '{}', now())", turn)
	}
	returns := func(turn uuid.UUID, state string) {
		h.clock.Advance(time.Second)
		h.exec("UPDATE coding_steps SET state = $2, ended_at = $3 WHERE turn_id = $1", turn, state, h.clock.Now())
	}
	var last int64
	hears := func(what string, want ...bool) { // whether each needs the user
		t.Helper()
		h.listens()
		var all []CodingSound
		all, last = h.CodingSounds(last)
		var got []bool
		for _, one := range all {
			got = append(got, one.NeedsUser)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, not %v", what, got, want)
		}
	}
	const done, needs = false, true

	ends(begins(), "done", true)
	under := begins()
	hears("what was there before")
	h.happens("message", h.room, h.codex)
	hears("what it says on the way")
	ends(under, "done", true)
	hears("what the user asked for is done, and began before the core did", done)
	hears("that is heard once")
	ends(begins(), "failed", true)
	hears("it failed", needs)
	ends(begins(), "stopped", true)
	hears("the user stopped it")
	ends(begins(), "done", false)
	hears("it did something for an agent")
	ends(begins(), "failed", false)
	hears("that failed")

	turn := begins()
	sends(turn)
	ends(turn, "done", true)
	hears("a subagent goes on")
	returns(turn, "done")
	hears("it reports, and the coding agent may go on with that")
	turn = begins()
	hears("it does")
	ends(turn, "done", true)
	hears("now it is done", done)
	for state, want := range map[string][]bool{"done": {done}, "failed": {done}, "stopped": nil, "unanswered": {needs}} {
		turn = begins()
		sends(turn)
		ends(turn, "done", true)
		returns(turn, state)
		hears("not yet: " + state)
		if h.h.again.Sub(h.clock.Now()) != goesOn {
			t.Errorf("it listens again at %v", h.h.again)
		}
		h.clock.Advance(goesOn)
		hears("nothing followed the subagent: "+state, want...)
	}

	request := uuid.New()
	ask := func() {
		h.exec("INSERT INTO coding_requests (id, coding_agent_id, body, asked_at) VALUES ($1, $2, '{}', now())", request, h.coding)
	}
	turn = begins()
	ask()
	hears("it asks", needs)
	h.exec("UPDATE coding_requests SET state = 'approved' WHERE id = $1", request)
	hears("it has its answer")
	ends(turn, "done", true)
	request = uuid.New()
	ask()
	hears("two things at once", needs)

	unbegun := func(by uuid.UUID) {
		h.exec("INSERT INTO deliveries (event_id, member_id, state, wakes) VALUES ($1, $2, 'pending', true)", h.happens("message", h.room, by), h.codex)
		h.exec(`UPDATE coding_agents SET problem = '{"kind": "missing"}' WHERE id = $1`, h.coding)
	}
	unbegun(h.ada)
	hears("it cannot begin what an agent said")
	unbegun(h.kim)
	hears("it cannot begin what the user said", needs)
	hears("that lasts")

	turn = begins()
	ends(turn, "done", true)
	h.exec("UPDATE conversations SET archived_at = now() WHERE id = $1", h.room)
	hears("its room was archived")
	h.exec("UPDATE conversations SET archived_at = NULL WHERE id = $1", h.room)
	hears("its room is back")
}

// Of the pages that ask, the one used last makes the sound for a coding agent.
func TestOnePageMakesTheSoundOfACodingAgent(t *testing.T) {
	w := newWorld(t, nil)
	// asks has pages ask for the latest sound, used so long ago each, and returns those
	// that were told to make it.
	asks := func(idle ...time.Duration) []time.Duration {
		t.Helper()
		all, _ := w.CodingSounds(w.coding.number - 1)
		if len(all) != 1 {
			t.Fatalf("%d sounds", len(all))
		}
		granted := make([]bool, len(idle))
		var pages sync.WaitGroup
		for i, one := range idle {
			n := w.clock.Waiters()
			pages.Go(func() { granted[i] = w.ClaimCodingSound(t.Context(), all[0].ID, one) })
			for w.clock.Waiters() == n {
				time.Sleep(time.Millisecond)
			}
		}
		w.clock.Advance(gathers)
		pages.Wait()
		var out []time.Duration
		for i, yes := range granted {
			if yes {
				out = append(out, idle[i])
			}
		}
		return out
	}
	want := func(what string, got []time.Duration, want ...time.Duration) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, not %v", what, got, want)
		}
	}
	w.offer(false)
	want("something is done", asks(time.Hour, time.Minute, 2*time.Hour), time.Minute)
	w.offer(false)
	want("another right after it", asks(time.Minute))
	w.offer(true)
	want("one that needs the user", asks(time.Minute), time.Minute)
	w.offer(true)
	want("another of these", asks(time.Minute))
	w.clock.Advance(apart)
	w.offer(false)
	want("later", asks(0), 0)

	w.clock.Advance(apart)
	w.offer(false)
	all, last := w.CodingSounds(0)
	if len(all) != 1 || last != all[0].Number {
		t.Errorf("%v are open, the last is %d", all, last)
	}
	w.clock.Advance(expires)
	if w.ClaimCodingSound(t.Context(), all[0].ID, 0) {
		t.Error("it is too late for it")
	}
	w.offer(false)
	want("one that nobody made does not count", asks(0), 0)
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
