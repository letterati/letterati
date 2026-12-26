package lark

import (
	"context"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/lark/larktest"
	"github.com/letterati/letterati/internal/presence"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/testpg"
	"github.com/letterati/letterati/internal/tests3"
	"github.com/letterati/letterati/internal/vault"
)

// house is a core as far as it has to do with Lark, with two agents.
type house struct {
	t      *testing.T
	pool   *pgxpool.Pool
	clock  *clock.Fake
	server *larktest.Server
	vault  *vault.Vault
	im     *im.Service
	scans  *Scans
	files  *files.Store
	home   map[uuid.UUID]uuid.UUID
	member map[uuid.UUID]uuid.UUID
	ada    uuid.UUID
	bea    uuid.UUID
	stop   func()
}

func newHouse(t *testing.T) *house {
	t.Helper()
	s, _, c := served(t)
	h := &house{t: t, pool: testpg.Pool(t), clock: c, server: s, ada: uuid.New(), bea: uuid.New(), home: map[uuid.UUID]uuid.UUID{}, member: map[uuid.UUID]uuid.UUID{}}
	if _, err := dbq.New(h.pool).EnsureInstallation(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	user := uuid.New()
	h.exec("INSERT INTO persons (id, kind, name, created_at) VALUES ($1, 'user', 'Kim', now())", user)
	for name, id := range map[string]uuid.UUID{"Ada": h.ada, "Bea": h.bea} {
		home, member := uuid.New(), uuid.New()
		h.home[id], h.member[id] = home, member
		h.exec("INSERT INTO persons (id, kind, name, created_at) VALUES ($1, 'agent', $2, now())", id, name)
		h.exec("INSERT INTO conversations (id, created_at) VALUES ($1, now())", home)
		h.exec("INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ($1, $2, $3, now())", uuid.New(), home, user)
		h.exec("INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ($1, $2, $3, now())", member, home, id)
		h.exec("INSERT INTO agents (person_id, main_conversation_id, about, user_name, language, awake_at) VALUES ($1, $2, '', 'Kim', 'en', now())", id, home)
		h.exec("INSERT INTO agent_versions (agent_id, version, name, about, user_name, by_self, created_at) SELECT id, 1, name, '', 'Kim', false, now() FROM persons WHERE id = $1", id)
	}
	var err error
	if h.vault, err = vault.Open(filepath.Join(t.TempDir(), "key"), slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	h.files, _ = tests3.Files(t, h.pool, c, 1<<20)
	h.run()
	t.Cleanup(func() { h.stop() })
	return h
}

// run starts a core that knows no more than the database.
func (h *house) run() {
	log, ring := slog.New(slog.DiscardHandler), &bell.Bell{}
	l := New(h.server.URL, h.clock)
	pages := presence.New(presence.Options{Pool: h.pool, Clock: h.clock, Log: log, Bell: ring})
	h.im = im.New(im.Options{Pool: h.pool, Vault: h.vault, Clock: h.clock, Log: log, Bell: ring, Files: h.files, Presence: pages, Adapters: map[string]im.Adapter{Platform: l}})
	h.scans = NewScans(l, h.im, log)
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() { h.im.Run(ctx) })
	running.Go(func() { h.scans.Run(ctx) })
	h.stop = sync.OnceFunc(func() { cancel(); running.Wait() })
}

func (h *house) exec(q string, args ...any) {
	h.t.Helper()
	if _, err := h.pool.Exec(h.t.Context(), q, args...); err != nil {
		h.t.Fatalf("%s: %v", q, err)
	}
}

func (h *house) passes(what string, so func() bool) {
	h.t.Helper()
	until(h.t, what, func() bool {
		if so() {
			return true
		}
		h.clock.Advance(500 * time.Millisecond)
		time.Sleep(2 * time.Millisecond)
		return so()
	})
}

// scan has the user scan a code for an agent.
func (h *house) scan(agent uuid.UUID, brand string) *larktest.App {
	h.t.Helper()
	if err := h.scans.Begin(h.t.Context(), agent); err != nil {
		h.t.Fatal(err)
	}
	a := h.server.Agree(brand)
	h.passes("they are paired, and told so", func() bool { return len(a.Sent()) == 1 && a.Lines() == 1 && h.waits() == 0 })
	return a
}

func (h *house) waits() (n int) {
	h.t.Helper()
	if err := h.pool.QueryRow(h.t.Context(), "SELECT count(*) FROM im_outgoing WHERE state IN ('waiting', 'sending')").Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

// heard is what the user said to an agent.
func (h *house) heard(agent uuid.UUID) string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), "SELECT payload->>'text' FROM events WHERE conversation_id = $1 AND kind = 'message' AND author_id <> $2 ORDER BY id", h.home[agent], h.member[agent])
	if err != nil {
		h.t.Fatal(err)
	}
	all, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		h.t.Fatal(err)
	}
	return strings.Join(all, "|")
}

func (h *house) say(agent uuid.UUID, text string, with ...events.File) {
	h.t.Helper()
	h.says(agent, rooms.Saying{Text: text, Files: with})
}

func (h *house) reply(agent uuid.UUID, text string, to int64) {
	h.t.Helper()
	h.says(agent, rooms.Saying{Text: text, ReplyTo: &events.Reply{Event: to}})
}

func (h *house) says(agent uuid.UUID, what rooms.Saying) {
	h.t.Helper()
	err := pgx.BeginFunc(h.t.Context(), h.pool, func(tx pgx.Tx) error {
		r, err := h.im.Route(h.t.Context(), tx, agent, h.member[agent])
		if err != nil {
			return err
		}
		res, err := rooms.Call{Agent: agent, Member: h.member[agent], Conversation: h.home[agent], ID: uuid.NewString(), Now: h.clock.Now(), Via: r.Via}.Say(h.t.Context(), tx, []rooms.Saying{what}, nil)
		if err != nil {
			return err
		}
		_, err = h.im.Queue(h.t.Context(), tx, r, []rooms.Saying{what}, res.Events)
		return err
	})
	if err != nil {
		h.t.Fatal(err)
	}
	h.im.Bell.Ring()
}

func said(a *larktest.App) string {
	var all []string
	for _, m := range a.Sent()[1:] { // after the first, which says that they are paired
		all = append(all, m.Text())
	}
	return strings.Join(all, "|")
}

// Two agents with an app each, one in China and one abroad, from the code to an
// answer. Neither hears what is said to the other.
func TestFromACodeToAnAnswer(t *testing.T) {
	h := newHouse(t)
	ada, bea := h.scan(h.ada, larktest.Feishu), h.scan(h.bea, larktest.Lark)
	if got := ada.Sent()[0].Text(); !strings.HasPrefix(got, "Letterati: Paired with Ada.") {
		t.Errorf("told %s", got)
	}
	ada.Write("Hello, Ada.")
	bea.Write("Hello, Bea.")
	until(t, "each hears", func() bool { return h.heard(h.ada) == "Hello, Ada." && h.heard(h.bea) == "Hello, Bea." })
	h.say(h.ada, "I am Ada.")
	h.say(h.bea, "I am Bea.")
	until(t, "each answers", func() bool { return said(ada) == "I am Ada." && said(bea) == "I am Bea." })
	of, err := h.im.Of(t.Context(), h.ada)
	if err != nil || of[0].Account.Peer == nil || of[0].Account.User() != "" || of[0].Account.Bot() != ada.Name {
		t.Errorf("%+v, %v", of, err)
	}
	// Somebody scans again: another app takes the place of the one before.
	other := h.scan(h.ada, larktest.Feishu)
	until(t, "the one before is left alone", func() bool { return ada.Lines() == 0 })
	other.Write("Here now.")
	until(t, "it is heard", func() bool { return h.heard(h.ada) == "Hello, Ada.|Here now." })
}

// What the user wrote while no core ran, or was not answered in time, is heard in
// order and once, whether Lark brings it again or not.
func TestHeardOnceWhateverHappens(t *testing.T) {
	h := newHouse(t)
	a := h.scan(h.ada, larktest.Feishu)
	one := a.Write("one")
	until(t, "it is heard", func() bool { return h.heard(h.ada) == "one" && len(a.Acked()) == 1 })
	h.stop()
	h.clock.Advance(3 * time.Hour)
	two := a.Write("two")
	h.clock.Advance(time.Second)
	three := a.Write("three")
	h.run()
	h.passes("it is made up for", func() bool { return h.heard(h.ada) == "one|two|three" && a.Lines() == 1 })
	// A core was killed after it wrote down the first, before it could say so, and
	// Lark brings the others again hours later.
	for _, m := range []larktest.Message{one, three, two} {
		a.Push(m, "p2p", 1)
	}
	a.Write("four")
	until(t, "all are answered", func() bool { return len(a.Acked()) == 5 })
	if got := h.heard(h.ada); got != "one|two|three|four" {
		t.Errorf("heard %s", got)
	}
}

// When nobody knows whether something arrived, it is asked again with the same
// key, for as long as Lark knows that.
func TestSentOnceWhenTheAnswerIsLost(t *testing.T) {
	h := newHouse(t)
	a := h.scan(h.ada, larktest.Feishu)
	const post = "POST " + messages
	h.server.Next(post, h.server.Lose, h.server.Lose)
	h.say(h.ada, "once")
	h.passes("it is known", func() bool { return h.waits() == 0 })
	if got := said(a); got != "once" {
		t.Errorf("sent %s", got)
	}
	bad, err := h.im.Undelivered(t.Context(), h.home[h.ada])
	if len(bad) != 0 || err != nil {
		t.Errorf("%+v, %v", bad, err)
	}
	h.server.Next(post, slices.Repeat([]http.HandlerFunc{larktest.HangUp}, 1000)...)
	began, before := h.clock.Now(), h.server.Asked(messages)
	h.say(h.ada, "never")
	until(t, "it is given up", func() bool {
		h.clock.Advance(30 * time.Second)
		time.Sleep(3 * time.Millisecond)
		return h.waits() == 0
	})
	if took := h.clock.Now().Sub(began); took < 59*time.Minute || took > 75*time.Minute || h.server.Asked(messages)-before < 5 {
		t.Errorf("after %s", took)
	}
	if bad, err := h.im.Undelivered(t.Context(), h.home[h.ada]); len(bad) != 1 || bad[0].Reason != im.ReasonUnknown || err != nil {
		t.Errorf("%+v, %v", bad, err)
	}
}

// An app that waits for an administrator keeps what is said until it is allowed.
func TestWaitingForAnAdministrator(t *testing.T) {
	h := newHouse(t)
	if err := h.scans.Begin(t.Context(), h.ada); err != nil {
		t.Fatal(err)
	}
	a := h.server.Agree(larktest.Feishu)
	a.Status(0)
	problem := func() string {
		of, err := h.im.Of(t.Context(), h.ada)
		if err != nil {
			t.Fatal(err)
		}
		if of[0].Account == nil {
			return "none"
		}
		return of[0].Account.Problem
	}
	// Allowed just between being refused and asking why, it would not know that the
	// refusal was no more than that.
	h.passes("it is known, and what was said waits", func() bool {
		var tried int
		if err := h.pool.QueryRow(t.Context(), "SELECT count(*) FROM im_outgoing WHERE state = 'waiting' AND tries > 0").Scan(&tried); err != nil {
			t.Fatal(err)
		}
		return tried == 1 && problem() == im.ProblemUnapproved
	})
	h.clock.Advance(time.Hour)
	a.Status(2)
	until(t, "it goes on", func() bool {
		h.clock.Advance(time.Minute)
		time.Sleep(3 * time.Millisecond)
		return problem() == "" && len(a.Sent()) == 1
	})
}

// A reply is one on both sides, also when no core ran when it was written.
func TestReplies(t *testing.T) {
	h := newHouse(t)
	a := h.scan(h.ada, larktest.Feishu)
	first := a.Write("Which colour?")
	until(t, "it is heard", func() bool { return h.heard(h.ada) != "" })
	event := func(text string) (id int64) {
		t.Helper()
		if err := h.pool.QueryRow(t.Context(), "SELECT id FROM events WHERE payload->>'text' = $1", text).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	h.reply(h.ada, "Blue.", event("Which colour?"))
	until(t, "it is sent", func() bool { return said(a) == "Blue." })
	if got := a.Sent()[1]; got.ReplyTo != first.ID || got.To != a.User {
		t.Errorf("%+v", got)
	}
	h.stop()
	h.clock.Advance(time.Hour)
	a.Keep(larktest.Message{Type: "text", Content: `{"text":"Why?"}`, Parent: "om_sent_2"})
	h.run()
	h.passes("it is made up for", func() bool { return h.heard(h.ada) == "Which colour?|Why?" })
	var to int64
	if err := h.pool.QueryRow(t.Context(), "SELECT payload->'reply_to'->'event' FROM events WHERE payload->>'text' = 'Why?'").Scan(&to); err != nil || to != event("Blue.") {
		t.Errorf("it is a reply to %d, %v", to, err)
	}
	// Taken back meanwhile.
	h.server.Next("POST "+messages+"/"+first.ID+"/reply", larktest.Refuse(400, 230011, "The message was recalled."))
	h.reply(h.ada, "Or green.", event("Which colour?"))
	h.passes("it is known", func() bool { return h.waits() == 0 })
	bad, err := h.im.Undelivered(t.Context(), h.home[h.ada])
	if err != nil || len(bad) != 1 || bad[0].Reason != im.ReasonOriginal || said(a) != "Blue." {
		t.Errorf("%+v, %v, sent %s", bad, err, said(a))
	}
}
