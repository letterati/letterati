package im_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/imtest"
	"github.com/letterati/letterati/internal/notices"
	"github.com/letterati/letterati/internal/presence"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/testpg"
	"github.com/letterati/letterati/internal/vault"
)

var start = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

// world has two agents that are awake, and nobody that thinks for them.
type world struct {
	*im.Service
	t               *testing.T
	pool            *pgxpool.Pool
	clock           *clock.Fake
	log             *written
	carrier, pigeon *imtest.Platform
	page            presence.Report
	store           *files.Store
	ears            service
	// away keeps the core from the storage.
	away     atomic.Bool
	ada, bea uuid.UUID
	home     map[uuid.UUID]uuid.UUID // conversation
	member   map[uuid.UUID]uuid.UUID
	stop     func()
}

// written is a log that is read while it is written.
type written struct {
	mu   sync.Mutex
	text strings.Builder
}

func (l *written) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(b)
}

func (l *written) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

var kim = im.Person{ID: "kim", Name: "Kim", Handle: "kim_k"}

func newWorld(t *testing.T) *world {
	t.Helper()
	t.Parallel()
	w := &world{t: t, pool: testpg.Pool(t), clock: clock.NewFake(start), log: &written{}, ada: uuid.New(), bea: uuid.New(), home: map[uuid.UUID]uuid.UUID{}, member: map[uuid.UUID]uuid.UUID{}}
	if _, err := dbq.New(w.pool).EnsureInstallation(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	user := uuid.New()
	w.exec("INSERT INTO persons (id, kind, name, created_at) VALUES ($1, 'user', 'Kim', now())", user)
	for name, id := range map[string]uuid.UUID{"Ada": w.ada, "Bea": w.bea} {
		home, member := uuid.New(), uuid.New()
		w.home[id], w.member[id] = home, member
		w.exec("INSERT INTO persons (id, kind, name, created_at) VALUES ($1, 'agent', $2, now())", id, name)
		w.exec("INSERT INTO conversations (id, created_at) VALUES ($1, now())", home)
		w.exec("INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ($1, $2, $3, now())", uuid.New(), home, user)
		w.exec("INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES ($1, $2, $3, now())", member, home, id)
		w.exec("INSERT INTO agents (person_id, main_conversation_id, about, user_name, language, awake_at) VALUES ($1, $2, '', 'Kim', 'en', now())", id, home)
		w.exec("INSERT INTO agent_versions (agent_id, version, name, about, user_name, by_self, created_at) SELECT id, 1, name, '', 'Kim', false, now() FROM persons WHERE id = $1", id)
	}
	w.carrier, w.pigeon = imtest.Two()
	log := slog.New(slog.NewTextHandler(w.log, nil))
	v, err := vault.Open(filepath.Join(t.TempDir(), "key"), log)
	if err != nil {
		t.Fatal(err)
	}
	ring := &bell.Bell{}
	pages := presence.New(presence.Options{Pool: w.pool, Clock: w.clock, Log: log, Bell: ring})
	w.stored(log)
	w.Service = im.New(im.Options{Pool: w.pool, Vault: v, Clock: w.clock, Log: log, Bell: ring, Files: w.store, Speech: w.listens(log), Presence: pages, Notices: notices.New(w.pool, w.clock, log, ring), Adapters: map[string]im.Adapter{"carrier": w.carrier, "pigeon": w.pigeon}})
	w.run()
	t.Cleanup(func() { w.stop() })
	return w
}

// comes has the user do something at a page of the web, and leaves has them close
// it.
func (w *world) comes() {
	w.clock.Advance(time.Second)
	w.page = presence.Report{Page: uuid.Max, Number: w.page.Number + 1, Visible: true, Uses: w.page.Uses + 1}
	w.Presence.Report(w.page)
}

func (w *world) leaves() {
	w.page.Number, w.page.Visible = w.page.Number+1, false
	w.Presence.Report(w.page)
}

func (w *world) run() { w.runs(context.Background()) }

func (w *world) runs(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	var running sync.WaitGroup
	running.Go(func() { w.Run(ctx) })
	w.stop = sync.OnceFunc(func() { cancel(); running.Wait() })
}

func (w *world) exec(q string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.t.Context(), q, args...); err != nil {
		w.t.Fatalf("%s: %v", q, err)
	}
}

func (w *world) count(q string, args ...any) (n int) {
	w.t.Helper()
	if err := w.pool.QueryRow(w.t.Context(), "SELECT count(*) FROM "+q, args...).Scan(&n); err != nil {
		w.t.Fatalf("%s: %v", q, err)
	}
	return n
}

func (w *world) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) until(what string, true func() bool) {
	w.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !true(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			w.t.Fatalf("never: %s", what)
		}
	}
}

// passes lets time go by in steps until something is so.
func (w *world) passes(step time.Duration, what string, so func() bool) {
	w.t.Helper()
	w.until(what, func() bool {
		if so() {
			return true
		}
		w.clock.Advance(step)
		time.Sleep(3 * time.Millisecond)
		return so()
	})
}

func bot(platform, account, secret string) im.Bot {
	return im.Bot{Platform: platform, Account: account, Name: account + "’s", Handle: account + "_bot", Credential: []byte(secret)}
}

func (w *world) connect(agent uuid.UUID, platform, account string, peer *im.Person) {
	w.t.Helper()
	before := w.of(agent, platform)
	w.must(w.Connect(w.t.Context(), agent, bot(platform, account, "secret of "+account), peer))
	if peer != nil && (before == nil || before.Peer == nil) {
		there := map[string]*imtest.Platform{"carrier": w.carrier, "pigeon": w.pigeon}[platform]
		w.until("they are told", func() bool { return there.Greeted(account) })
		w.until("it is written down", func() bool { return w.count("im_outgoing WHERE key LIKE 'im:paired:%' AND state <> 'sent'") == 0 })
		w.exec("DELETE FROM im_outgoing WHERE key LIKE 'im:paired:%'")
	}
}

func (w *world) of(agent uuid.UUID, platform string) *im.Account {
	w.t.Helper()
	all, err := w.Of(w.t.Context(), agent)
	w.must(err)
	i := slices.IndexFunc(all, func(p im.Platform) bool { return p.ID == platform })
	return all[i].Account
}

// say is an agent saying something, with files that no platform takes: they are too
// big.
func (w *world) say(agent uuid.UUID, text string, names ...string) im.Route {
	w.t.Helper()
	var big []events.File
	for i, name := range names {
		big = append(big, events.File{ID: uuid.New(), Number: int64(i + 1), Name: name, Size: 101})
		w.exec("INSERT INTO files (id, name, state, created_at) VALUES ($1, $2, 'ready', now())", big[i].ID, name)
	}
	return w.sends(agent, text, big...)
}

func (w *world) sends(agent uuid.UUID, text string, files ...events.File) im.Route {
	w.t.Helper()
	var r im.Route
	w.must(pgx.BeginFunc(w.t.Context(), w.pool, func(tx pgx.Tx) (err error) {
		if r, err = w.Route(w.t.Context(), tx, agent, w.member[agent]); err != nil {
			return err
		}
		res, err := rooms.Call{Agent: agent, Member: w.member[agent], Conversation: w.home[agent], ID: uuid.NewString(), Now: w.clock.Now(), Via: r.Via}.Say(w.t.Context(), tx, []rooms.Saying{{Text: text, Files: files}}, nil)
		if err != nil {
			return err
		}
		_, err = w.Queue(w.t.Context(), tx, r, []rooms.Saying{{Text: text, Files: files}}, res.Events)
		return err
	}))
	w.Bell.Ring()
	return r
}

// types is the user on the web.
func (w *world) types(agent uuid.UUID, text string) {
	w.t.Helper()
	w.must(pgx.BeginFunc(w.t.Context(), w.pool, func(tx pgx.Tx) error {
		return rooms.Say(w.t.Context(), tx, rooms.Said{Conversation: w.home[agent], ID: uuid.New(), Text: text, TZ: "Asia/Shanghai"}, w.clock.Now())
	}))
}

// wakes has an agent see all there is; rests has it done with that.
func (w *world) wakes(agent uuid.UUID) {
	w.exec("UPDATE deliveries SET state = 'seen' WHERE member_id = $1 AND state = 'pending'", w.member[agent])
}

func (w *world) rests(agent uuid.UUID) {
	w.exec("UPDATE deliveries SET state = 'handled' WHERE member_id = $1", w.member[agent])
}

// told is what an agent was told of its accounts.
func (w *world) told(agent uuid.UUID) []events.IM {
	w.t.Helper()
	rows, err := w.pool.Query(w.t.Context(), "SELECT e.payload FROM events e JOIN deliveries d ON d.event_id = e.id AND NOT d.wakes WHERE e.kind = 'im' AND d.member_id = $1 ORDER BY e.id", w.member[agent])
	w.must(err)
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (m events.IM, err error) {
		var raw json.RawMessage
		if err := r.Scan(&raw); err != nil {
			return m, err
		}
		return m, json.Unmarshal(raw, &m)
	})
	w.must(err)
	return list
}

func (w *world) whats(agent uuid.UUID) string {
	var out []string
	for _, m := range w.told(agent) {
		out = append(out, m.What)
	}
	return strings.Join(out, " ")
}

// heard is what an agent's user said, and where.
func (w *world) heard(agent uuid.UUID) string {
	w.t.Helper()
	list, _, err := events.Before(w.t.Context(), w.pool, w.home[agent], 0, 100)
	w.must(err)
	var out []string
	for _, e := range list {
		var m events.Message
		w.must(e.Decode(&m))
		if !e.ByUser {
			continue
		}
		if m.Via != nil {
			m.Text = m.Via.Name + ": " + m.Text
		}
		for _, f := range m.Files {
			m.Text += " [" + f.Name + "]"
		}
		out = append(out, m.Text)
	}
	return strings.Join(out, "|")
}

func texts(all []im.Outgoing) string {
	var out []string
	for _, m := range all {
		out = append(out, m.Text)
	}
	return strings.Join(out, "|")
}

func from(p im.Person, text string) im.Incoming { return im.Incoming{From: p, Text: text, At: start} }

func (w *world) link(agent uuid.UUID, platform string) string {
	w.t.Helper()
	secret, _, until, err := w.Link(w.t.Context(), agent, platform)
	w.must(err)
	if !until.Equal(w.clock.Now().Add(im.LinkTTL)) {
		w.t.Errorf("it holds until %s", until)
	}
	return secret
}

func TestPairing(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", nil)
	lee, secret := im.Person{ID: "lee", Name: "Lee"}, w.link(w.ada, "carrier")
	if n := w.count("im_links WHERE position(convert_to($1, 'UTF8') IN secret_hash) > 0", secret); n != 0 {
		t.Error("the link is kept as it is")
	}
	// Nobody is heard before, nor answered.
	w.carrier.Write("c1", from(kim, "Who are you?"), im.Incoming{From: lee, Secret: "guessed"}, im.Incoming{From: lee, Other: true}, im.Incoming{From: kim, Secret: secret}, from(kim, "Hello."), from(lee, "Me too."))
	w.until("Kim is heard", func() bool { return w.heard(w.ada) == "Carrier: Hello." })
	if a := w.of(w.ada, "carrier"); a.Peer == nil || *a.Peer != kim || a.Bot() != "c1’s (@c1_bot)" || a.User() != "Kim (@kim_k)" {
		t.Errorf("%+v", a)
	}
	// The same link once more does nothing but say so, and that to the user alone:
	// whoever else has it is one of those who are never answered.
	w.carrier.Write("c1", im.Incoming{From: lee, Secret: secret}, im.Incoming{From: kim, Secret: secret})
	w.until("the answers", func() bool { return len(w.carrier.Sent("c1")) == 2 })
	sent := w.carrier.Sent("c1")
	if !sent[0].System || !strings.Contains(sent[0].Text, "Paired with Ada") || sent[0].To != "kim" || !strings.Contains(sent[1].Text, "too old") || sent[1].To != "kim" {
		t.Errorf("%+v", sent)
	}
	// One that is too old, and one that another followed.
	old := w.link(w.ada, "carrier")
	w.clock.Advance(im.LinkTTL)
	first := w.link(w.ada, "carrier")
	second := w.link(w.ada, "carrier")
	w.carrier.Write("c1", im.Incoming{From: lee, Secret: old}, im.Incoming{From: lee, Secret: first}, from(kim, "Still me."))
	w.until("Kim is still heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "Still me.") })
	// Whoever opens the new one takes over.
	w.carrier.Write("c1", im.Incoming{From: lee, Secret: second}, from(kim, "And now?"), from(lee, "Now me."))
	w.until("Lee is heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "Still me.|Carrier: Now me.") })
	if got := w.whats(w.ada); got != "connected paired paired" {
		t.Errorf("told %s", got)
	}
	// A link is for its own bot.
	w.connect(w.bea, "carrier", "c2", nil)
	w.carrier.Write("c2", im.Incoming{From: kim, Secret: w.link(w.ada, "carrier")})
	w.carrier.Write("c2", im.Incoming{From: kim, Secret: w.link(w.bea, "carrier")}, from(kim, "To Bea."))
	w.until("Bea hears", func() bool { return w.heard(w.bea) == "Carrier: To Bea." })
	if got := w.carrier.Sent("c2"); len(got) > 1 {
		t.Errorf("%+v", got)
	}
}

func TestConnecting(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	if err := w.Connect(ctx, uuid.New(), bot("carrier", "c1", "x"), nil); !errors.Is(err, im.ErrNone) {
		t.Errorf("nobody's: %v", err)
	}
	// On some platforms it is known at once who the user is.
	w.connect(w.ada, "pigeon", "p1", &kim)
	w.connect(w.ada, "carrier", "c1", &kim)
	if got := w.whats(w.ada); got != "paired paired" {
		t.Errorf("told %s", got)
	}
	err := w.Connect(ctx, w.bea, bot("carrier", "c1", "x"), nil)
	if e, ok := errors.AsType[*im.TakenError](err); !ok || e.Agent != "Ada" {
		t.Errorf("the same bot: %v", err)
	}
	// A new credential of the same bot changes nothing else, and is used at once.
	w.must(w.Connect(ctx, w.ada, bot("carrier", "c1", "another"), nil))
	w.until("it is used", func() bool { return slices.Equal(w.carrier.Used("c1"), []string{"secret of c1", "another"}) })
	if a := w.of(w.ada, "carrier"); a.Peer == nil {
		t.Error("nobody is paired any more")
	}
	if n := w.count("im_accounts WHERE position('another'::bytea IN credential) > 0"); n != 0 {
		t.Error("the credential is not sealed")
	}
	if got := w.whats(w.ada); got != "paired paired" {
		t.Errorf("told %s", got)
	}
	// Another bot takes its place, and has to be paired.
	w.connect(w.ada, "carrier", "c3", nil)
	w.carrier.Write("c1", from(kim, "Is anybody there?"))
	if a := w.of(w.ada, "carrier"); a.Name != "c3’s" || a.Peer != nil {
		t.Errorf("%+v", a)
	}
	w.connect(w.bea, "carrier", "c1", &kim)
	w.must(w.Unpair(ctx, w.ada, "pigeon"))
	w.must(w.Unpair(ctx, w.ada, "pigeon"))
	w.must(w.Disconnect(ctx, w.ada, "pigeon"))
	if err := w.Disconnect(ctx, w.ada, "pigeon"); !errors.Is(err, im.ErrNone) {
		t.Errorf("twice: %v", err)
	}
	if got := w.whats(w.ada); got != "paired paired disconnected connected unpaired disconnected" {
		t.Errorf("told %s", got)
	}
	if strings.Contains(w.log.String(), "secret of") {
		t.Error("the log has a credential")
	}
}

func TestWhatIsSaidThereIsSaidByTheUser(t *testing.T) {
	w := newWorld(t)
	w.types(w.ada, "From the web.")
	w.rests(w.ada) // or it would be overdue by now
	w.exec("DELETE FROM wakes")
	w.connect(w.ada, "carrier", "c1", &kim)
	w.connect(w.ada, "pigeon", "p1", &kim)
	w.clock.Advance(3 * time.Hour)
	hello := im.Incoming{ID: "7", From: kim, Text: "Hello.", At: start.Add(time.Hour)}
	for account, p := range map[string]*imtest.Platform{"c1": w.carrier, "p1": w.pigeon} {
		p.Write(account, hello, hello, im.Incoming{From: kim, Text: " \x00", At: start}, im.Incoming{ID: "8", From: kim, Text: "Now.", At: w.clock.Now().Add(-time.Second)})
	}
	w.until("all is heard", func() bool { return strings.Count(w.heard(w.ada), "Now.") == 2 })
	w.pigeon.Again("p1")
	w.pigeon.Write("p1", from(kim, "Later."))
	w.until("more", func() bool { return strings.HasSuffix(w.heard(w.ada), "Later.") })
	if got := w.heard(w.ada); strings.Count(got, "Carrier: Hello.") != 1 || strings.Count(got, "Pigeon: Hello.") != 1 || strings.Count(got, "Now.") != 2 {
		t.Errorf("heard %s", got)
	}
	// It has the time it was said at when that is long ago, the zone the user is
	// in as far as anybody knows, and wakes as anything the user says does.
	if n := w.count("events WHERE payload->>'text' = 'Hello.' AND occurred_at = $1 AND tz = 'Asia/Shanghai'", hello.At); n != 2 {
		t.Errorf("%d were said then", n)
	}
	if n := w.count("events WHERE payload->>'text' = 'Now.' AND occurred_at = $1", w.clock.Now()); n != 2 {
		t.Errorf("%d were said now", n)
	}
	if n := w.count("wakes WHERE member_id = $1 AND due_at = $2", w.member[w.ada], w.clock.Now().Add(3*time.Second)); n != 1 {
		t.Error("nobody wakes")
	}
	if n := w.count("members m JOIN events e ON e.id = m.read_event_id WHERE e.payload->>'text' = 'Later.'"); n != 1 {
		t.Error("what was before it is not read")
	}
}

func TestWhatIsNeitherWordsNorAFile(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "pigeon", "p1", &kim)
	album := im.Incoming{From: kim, Other: true, Group: "g"}
	w.pigeon.Write("p1", album, album, im.Incoming{From: kim, Other: true})
	w.until("two answers", func() bool { return len(w.pigeon.Sent("p1")) == 2 })
	w.pigeon.Again("p1")
	w.pigeon.Write("p1", from(kim, "Then words."))
	w.until("words", func() bool { return w.heard(w.ada) == "Pigeon: Then words." })
	if got := w.pigeon.Sent("p1"); len(got) != 2 || !got[0].System || !strings.Contains(got[0].Text, "not passed on to Ada") {
		t.Errorf("%+v", got)
	}
	if got := w.whats(w.ada); got != "paired" {
		t.Errorf("told %s", got)
	}
}

// What the user writes to an agent that is paused is kept, and they are told so, once
// in each pause.
func TestWritingToAPausedAgent(t *testing.T) {
	w := newWorld(t)
	ctx, people := t.Context(), agents.New(w.pool, w.clock, w.Bell)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.connect(w.bea, "pigeon", "p1", &kim)
	for i, want := range []int{1, 2} {
		w.must(people.Pause(ctx, w.ada))
		w.carrier.Write("c1", from(kim, "Are you"), from(kim, "there?"))
		w.pigeon.Write("p1", from(kim, "Hello."))
		w.until("it is heard", func() bool { return strings.Count(w.heard(w.ada), "there?") == want })
		w.until("they are told", func() bool { return len(w.carrier.Sent("c1")) == want })
		if m := w.carrier.Sent("c1")[i]; !m.System || !strings.Contains(m.Text, "This is Letterati, not Ada, who is paused.") {
			t.Errorf("told %+v", m)
		}
		w.clock.Advance(time.Minute)
		w.must(people.Resume(ctx, w.ada))
		w.carrier.Write("c1", from(kim, "Well then."))
		w.until("it is heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "Well then.") })
	}
	if n := w.count("im_outgoing WHERE key NOT LIKE 'im:paused:%'"); n != 0 || len(w.carrier.Sent("c1")) != 2 || len(w.pigeon.Sent("p1")) != 0 {
		t.Errorf("%d more, and %s", n, texts(w.pigeon.Sent("p1")))
	}
}

// What the user writes to an agent after a goodbye, or during it, is not kept, whatever
// it is, and they are told so once until they say goodbye again.
func TestWritingAfterAGoodbye(t *testing.T) {
	w := newWorld(t)
	ctx, people := t.Context(), agents.New(w.pool, w.clock, w.Bell)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.carrier.Write("c1", from(kim, "Before."))
	w.until("it is heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "Before.") })
	files := w.count("files")
	for i, over := range []bool{true, false} {
		w.must(people.SayGoodbye(ctx, w.ada, "", ""))
		w.carrier.Write("c1", from(kim, "Are you"), im.Incoming{From: kim, Files: []im.Attachment{imtest.File("plan.txt", "a plan")}, At: start}, im.Incoming{From: kim, Other: true, At: start})
		w.until("they are told", func() bool { return len(w.carrier.Sent("c1")) == i+1 })
		if over {
			_, err := people.EndGoodbye(ctx, w.ada, agents.Unable)
			w.must(err)
		}
		w.carrier.Write("c1", from(kim, "there?"), from(kim, "It matters."))
		w.until("all of it is taken", func() bool { return w.count(fmt.Sprintf("im_accounts WHERE cursor = '%d'", 1+5+6*i)) == 1 })
		if m := w.carrier.Sent("c1")[i]; !m.System || !strings.Contains(m.Text, "This is Letterati, not Ada: the two of you have said goodbye.") {
			t.Errorf("told %+v", m)
		}
		if !over {
			_, err := people.EndGoodbye(ctx, w.ada, agents.Unable)
			w.must(err)
		}
		w.clock.Advance(time.Minute)
		w.must(people.Meet(ctx, w.ada))
		w.carrier.Write("c1", from(kim, "Well then."))
		w.until("it is heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "Well then.") })
	}
	if got := w.heard(w.ada); strings.Contains(got, "there?") || strings.Contains(got, "matters") || w.count("files") != files {
		t.Errorf("kept: %s, and %d files", got, w.count("files")-files)
	}
	if n := len(w.carrier.Sent("c1")); n != 2 {
		t.Errorf("told %d times", n)
	}
}

// Whoever has an agent go on does so on the web, and is answered there, though they
// wrote to it elsewhere before.
func TestResumingIsOnTheWeb(t *testing.T) {
	w := newWorld(t)
	ctx, people := t.Context(), agents.New(w.pool, w.clock, w.Bell)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.must(people.Pause(ctx, w.ada))
	w.carrier.Write("c1", from(kim, "Are you there?"))
	w.until("it is heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "there?") })
	w.comes()
	w.must(people.Resume(ctx, w.ada))
	w.wakes(w.ada)
	if r := w.say(w.ada, "Here I am."); r.Via != nil || r.Why != im.WhyWeb {
		t.Errorf("%+v", r)
	}
	w.leaves() // before they have their answer
	if r := w.say(w.ada, "Are you?"); r.Via == nil || !r.Away {
		t.Errorf("%+v", r)
	}
	w.carrier.Write("c1", from(kim, "Yes."))
	w.until("it is heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "Yes.") })
	w.wakes(w.ada)
	w.comes()
	if r := w.say(w.ada, "Good."); r.Via == nil || r.Away {
		t.Errorf("%+v", r)
	}
}

func TestWhereWordsGo(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	route := func(want string) {
		t.Helper()
		r := w.say(w.ada, "Well.")
		got := r.Why + " " + r.Platform
		if r.Via != nil {
			got = "to " + r.Via.Name
		}
		if r.Away {
			got += ", since they are away"
		}
		if got != want {
			t.Errorf("%s, not %s", got, want)
		}
	}
	w.types(w.ada, "Hello.")
	w.wakes(w.ada)
	route(" ") // there is nothing to tell
	w.rests(w.ada)
	w.connect(w.ada, "carrier", "c1", nil)
	route("unpaired Carrier")
	w.connect(w.ada, "carrier", "c1", &kim)
	route("to Carrier, since they are away")
	w.clock.Advance(time.Minute)
	w.connect(w.ada, "pigeon", "p1", &kim)
	route("to Pigeon, since they are away") // paired last
	w.comes()
	route("web ")
	w.leaves()
	speaks := func(there *imtest.Platform, account, text string) {
		t.Helper()
		w.clock.Advance(time.Second)
		there.Write(account, im.Incoming{From: kim, Text: text, At: w.clock.Now()})
		w.until("heard", func() bool { return strings.HasSuffix(w.heard(w.ada), ": "+text) })
	}
	speaks(w.carrier, "c1", "Here.")
	route("to Carrier, since they are away") // spoken on last, though it has not been seen
	w.comes()
	w.types(w.ada, "And there.")
	w.wakes(w.ada)
	route("web ")
	w.leaves() // before they have their answer
	route("to Carrier, since they are away")
	w.rests(w.ada)
	route("to Carrier, since they are away")
	speaks(w.pigeon, "p1", "Now here.")
	w.wakes(w.ada)
	route("to Pigeon")
	w.comes()
	route("to Pigeon") // it is where they spoke
	w.leaves()
	w.must(w.Unpair(ctx, w.ada, "pigeon"))
	route("unpaired Pigeon")
	w.must(w.Disconnect(ctx, w.ada, "pigeon"))
	route("disconnected Pigeon")
	w.rests(w.ada)
	route("to Carrier, since they are away")

	// Whoever speaks there has left the page they were at, though it is still open.
	w.comes()
	route("web ")
	speaks(w.carrier, "c1", "On my way.")
	route("to Carrier, since they are away")
	w.stop()
	w.Presence = presence.New(w.Presence.Options) // as in a core that runs again
	w.page.Number, w.page.Idle = w.page.Number+1, time.Second
	w.Presence.Report(w.page)
	w.run()
	w.until("gone", func() bool { return !w.Presence.Present() })
	route("to Carrier, since they are away")
	w.comes()
	route("web ")
	// It was written before that, and came late.
	w.carrier.Write("c1", im.Incoming{From: kim, Text: "Almost there.", At: w.clock.Now().Add(-time.Second)})
	w.until("heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "Almost there.") })
	route("web ")
	w.leaves()
	w.must(w.Disconnect(ctx, w.ada, "carrier"))
	route(" ")
	// Every message says where it went, also when that is not there any more.
	if n := w.count("events WHERE kind = 'message' AND payload #>> '{via,platform}' = 'carrier' AND author_id = $1", w.member[w.ada]); n != 7 {
		t.Errorf("%d went to the first", n)
	}
	if got := w.carrier.Sent("c2"); len(got) != 0 {
		t.Errorf("%+v", got)
	}
}

func (w *world) undelivered(agent uuid.UUID) string {
	w.t.Helper()
	list, err := w.Undelivered(w.t.Context(), w.home[agent])
	w.must(err)
	var out []string
	for _, u := range list {
		if u.File != "" {
			u.File += ": "
		}
		out = append(out, strings.TrimSpace(u.File+u.Reason+" "+u.Detail))
	}
	return strings.Join(out, "|")
}

func TestLongWordsGoInParts(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.connect(w.bea, "pigeon", "p1", &kim)
	text := strings.Repeat("word ", 7) + "\n\n" + strings.Repeat("more ", 7)
	w.carrier.Answer(im.Answer{Outcome: im.Sent}, im.Answer{Outcome: im.Refused, Detail: "Not that."})
	w.say(w.ada, text)
	w.say(w.bea, text)
	w.until("it is sent", func() bool {
		return len(w.pigeon.Sent("p1")) == 1 && w.carrier.Tried() == 2 && w.undelivered(w.ada) != ""
	})
	if got := w.carrier.Sent("c1"); len(got) != 1 || got[0].Text != strings.TrimSpace(strings.Repeat("word ", 7)) {
		t.Errorf("%+v", got)
	}
	// It arrived only when all of it did.
	w.until("it is written down", func() bool { return w.undelivered(w.ada) == "rejected Not that." && w.undelivered(w.bea) == "" })
	if got := w.told(w.ada); len(got) != 2 || got[1].What != events.IMNotArrived || got[1].Reason != im.ReasonRejected || got[1].Text != strings.TrimSpace(strings.Repeat("more ", 7)) {
		t.Errorf("%+v", got)
	}
}

// shape is what was sent, with a mark before what the core says itself.
func shape(all []im.Outgoing) string {
	var out []string
	for _, m := range all {
		if m.System {
			m.Text = "core: " + m.Text
		}
		out = append(out, m.Text)
	}
	return strings.Join(out, "|")
}

func TestFilesAreNamed(t *testing.T) {
	w := newWorld(t)
	w.exec("UPDATE agents SET language = 'zh-Hans' WHERE person_id = $1", w.bea)
	w.connect(w.ada, "pigeon", "p1", &kim)
	w.connect(w.bea, "pigeon", "p2", &kim)
	long := strings.Repeat("a", 90) + ".tar.gz"
	w.say(w.ada, "Here it is.", "plan.pdf")
	w.say(w.ada, "", "*cat*.png")
	w.say(w.ada, "Three.", "a.txt", "{agent}.md", long)
	w.say(w.ada, "None.")
	w.say(w.bea, "两个。", "计划.pdf", "猫.png")
	const line = "core: Sent by Ada, to be seen in Letterati on the web: "
	want := "Here it is.|" + line + "plan.pdf|" + line + "*cat*.png|Three.|" + line + "a.txt, {agent}.md, " + strings.Repeat("a", 30) + "…" + strings.Repeat("a", 22) + ".tar.gz|None."
	w.until("all of it is sent", func() bool { return len(w.pigeon.Sent("p1")) == 6 && len(w.pigeon.Sent("p2")) == 2 })
	if got := shape(w.pigeon.Sent("p1")); got != want {
		t.Errorf("sent %s\nnot  %s", got, want)
	}
	if got := shape(w.pigeon.Sent("p2")); got != "两个。|core: Bea 发了文件，在 Letterati 的网页上看：计划.pdf、猫.png" {
		t.Errorf("sent %s", got)
	}
	// What stays on the web is not named anywhere else.
	w.comes()
	w.say(w.ada, "", "web.pdf")
	if n := w.count("im_outgoing WHERE text LIKE '%web.pdf%'"); n != 0 {
		t.Error("it is sent")
	}
}

// However much is said and however long the names are, the line comes once, last,
// with every file in it, and is no longer than the platform takes.
func TestTheLineOfFilesFits(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "pigeon", "p1", &kim)
	var names []string
	for i := range events.MaxFiles {
		names = append(names, strings.Repeat("长", 60)+"."+string(rune('0'+i)))
	}
	w.say(w.ada, strings.Repeat("word ", 90), names...)
	w.until("all of it is sent", func() bool { return w.count("im_outgoing WHERE state <> 'sent'") == 0 })
	got := w.pigeon.Sent("p1")
	if len(got) < 4 {
		t.Fatalf("%+v", got)
	}
	for i, m := range got {
		if len(m.Text) > 200 || m.System != (i == len(got)-1) {
			t.Errorf("part %d has %d bytes: %+v", i, len(m.Text), m)
		}
	}
	for i := range names {
		if last := got[len(got)-1].Text; strings.Count(last, "长…"+string(rune('0'+i))) != 1 {
			t.Errorf("file %d is not in %s", i, last)
		}
	}
}

// What was said while no core ran is sent by the next one, the line as well, and
// neither twice.
func TestFilesAreNamedAfterARestart(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "pigeon", "p1", &kim)
	w.stop()
	w.say(w.ada, "Here.", "a.txt")
	if n := w.count("im_outgoing WHERE state = 'waiting'"); n != 2 || w.pigeon.Tried() != 0 {
		t.Fatalf("%d wait", n)
	}
	const want = "Here.|core: Sent by Ada, to be seen in Letterati on the web: a.txt"
	for range 2 {
		w.run()
		w.until("it is sent", func() bool { return w.count("im_outgoing WHERE state = 'sent'") == 2 })
		w.stop()
		if got := shape(w.pigeon.Sent("p1")); got != want || w.pigeon.Tried() != 2 {
			t.Errorf("sent %s, in %d", got, w.pigeon.Tried())
		}
	}
	// The line alone may be what does not arrive, and the agent is told.
	w.pigeon.Answer(im.Answer{Outcome: im.Refused, Reason: im.ReasonBlocked})
	w.say(w.ada, "", "b.txt")
	w.run()
	w.until("it is refused", func() bool { return w.undelivered(w.ada) == "blocked" })
	if got := w.told(w.ada); !strings.HasSuffix(got[len(got)-1].Text, "on the web: b.txt") {
		t.Errorf("%+v", got)
	}
}

func TestOneAfterAnother(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	no := im.Answer{Outcome: im.NotNow}
	w.carrier.Answer(no, im.Answer{Outcome: im.NotNow, After: time.Minute}, no)
	w.say(w.ada, "one")
	w.say(w.ada, "two")
	var at []time.Duration
	for n := 1; n <= 4; n++ {
		w.until("another try", func() bool {
			// Time stands still while the first of them is due. On a busy machine it
			// would otherwise run on before that is tried.
			due := w.count("(SELECT due_at FROM im_outgoing WHERE state IN ('waiting', 'sending') ORDER BY id LIMIT 1) WHERE due_at <= $1", w.clock.Now())
			if w.carrier.Tried() >= n {
				return true
			}
			if due == 0 {
				w.clock.Advance(500 * time.Millisecond)
			}
			return false
		})
		at = append(at, w.clock.Now().Sub(start))
	}
	if at[1] < 2*time.Second || at[2]-at[1] < time.Minute || at[3]-at[2] < 8*time.Second || at[3]-at[2] > 12*time.Second {
		t.Errorf("tried at %v", at)
	}
	w.until("both are there", func() bool { return texts(w.carrier.Sent("c1")) == "one|two" && w.undelivered(w.ada) == "" })

	// After a day it is given up, and each has its own day.
	w.carrier.Answer(slices.Repeat([]im.Answer{no}, 1000)...)
	w.say(w.ada, "three")
	w.clock.Advance(time.Hour)
	w.say(w.ada, "four")
	if got := w.undelivered(w.ada); got != "|" {
		t.Errorf("still to be sent: %q", got)
	}
	w.passes(10*time.Minute, "the end of a day", func() bool { return w.undelivered(w.ada) == "|late" })
	w.passes(10*time.Minute, "the end of another", func() bool { return w.undelivered(w.ada) == "late|late" })
	if got := w.told(w.ada); len(got) != 3 || got[2].Text != "four" || got[2].Reason != im.ReasonLate {
		t.Errorf("told %+v", got)
	}
}

func TestNobodyKnowsWhetherItArrived(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.connect(w.bea, "pigeon", "p1", &kim)
	w.carrier.Answer(im.Answer{})
	w.say(w.ada, "one")
	w.say(w.ada, "two")
	w.until("the rest goes on", func() bool { return texts(w.carrier.Sent("c1")) == "one|two" && w.undelivered(w.ada) == "unknown" })
	// Where it can be asked again it is, for as long as the platform knows.
	w.pigeon.Answer(im.Answer{}, im.Answer{})
	w.say(w.bea, "one")
	w.passes(time.Second, "it is known", func() bool { return w.pigeon.Tried() == 3 && w.undelivered(w.bea) == "" })
	w.pigeon.Answer(slices.Repeat([]im.Answer{{}, {Outcome: im.NotNow}}, 100)...)
	w.say(w.bea, "two")
	w.passes(time.Minute, "it has forgotten", func() bool { return w.undelivered(w.bea) == "unknown" })
	if got := texts(w.pigeon.Sent("p1")); got != "one|two" {
		t.Errorf("sent %s", got)
	}
}

func TestTroubleAndItsEnd(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	problem := func(want string) func() bool {
		return func() bool { a := w.of(w.ada, "carrier"); return a.Problem == want }
	}
	was := w.Revision()
	w.carrier.Fail(&im.Trouble{Problem: im.ProblemElsewhere, Detail: "so it says"})
	w.until("trouble", problem(im.ProblemElsewhere))
	w.until("a page learns of it", func() bool { return w.Revision() != was })
	if a := w.of(w.ada, "carrier"); a.Detail != "so it says" {
		t.Errorf("%+v", a)
	}
	if r := w.say(w.ada, "Hello?"); !r.Stuck {
		t.Errorf("%+v", r)
	}
	w.carrier.Fail(nil)
	w.passes(time.Second, "its end", problem(""))
	// Not every short failure is worth a word.
	w.carrier.Fail(errors.New("no way there"))
	w.until("it is known", func() bool { return strings.Contains(w.log.String(), "no way there") })
	if !problem("")() {
		t.Error("told at once")
	}
	w.passes(time.Second, "it is away", problem(im.ProblemAway))
	// What came meanwhile comes in order.
	w.carrier.Write("c1", from(kim, "one"), from(kim, "two"))
	w.carrier.Fail(nil)
	w.passes(time.Second, "it is back", func() bool { return w.heard(w.ada) == "Carrier: one|Carrier: two" && problem("")() })
	// Without the key a credential is worth nothing.
	w.exec("UPDATE im_accounts SET credential = 'x'")
	w.Bell.Ring()
	w.until("it has to be entered again", problem(im.ProblemRefused))
	w.connect(w.ada, "carrier", "c1", nil)
	w.until("it is", problem(""))
}

func TestWhatWasNotSentBeforeTheEnd(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.carrier.Answer(slices.Repeat([]im.Answer{{Outcome: im.NotNow}}, 100)...)
	w.say(w.ada, "one")
	w.until("a try", func() bool { return w.carrier.Tried() == 1 && w.count("im_outgoing WHERE state = 'waiting'") == 1 })
	w.must(w.Unpair(t.Context(), w.ada, "carrier"))
	// That they are paired again cannot be sent either, and what follows waits.
	w.must(w.Connect(t.Context(), w.ada, bot("carrier", "c1", "secret of c1"), &kim))
	w.say(w.ada, "two")
	w.say(w.ada, "three")
	w.until("a try", func() bool { return w.carrier.Tried() == 2 && w.count("im_outgoing WHERE state = 'waiting'") == 3 })
	w.must(w.Disconnect(t.Context(), w.ada, "carrier"))
	if got := w.undelivered(w.ada); got != "disconnected|disconnected|unpaired" {
		t.Error(got)
	}
	if got := w.told(w.ada); len(got) != 4 || got[1].Unsent != 1 || got[3].Unsent != 2 || got[3].Bot != "c1’s (@c1_bot)" {
		t.Errorf("%+v", got)
	}
}

func TestTheAgentCannotGoOn(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	trouble := func() (told bool) {
		t.Helper()
		w.must(pgx.BeginFunc(t.Context(), w.pool, func(tx pgx.Tx) (err error) {
			sent, err := w.Trouble(t.Context(), tx, w.ada, w.member[w.ada], "limit")
			told = sent.ID != 0
			return err
		}))
		w.Bell.Ring()
		return told
	}
	w.types(w.ada, "Hello?")
	w.wakes(w.ada)
	if trouble() {
		t.Error("told of what was said on the web")
	}
	w.carrier.Write("c1", from(kim, "Hello?"))
	w.until("heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "Carrier: Hello?") })
	w.wakes(w.ada)
	if !trouble() {
		t.Error("not told")
	}
	w.until("told", func() bool { return len(w.carrier.Sent("c1")) == 1 })
	if m := w.carrier.Sent("c1")[0]; !m.System || m.To != "kim" || !strings.Contains(m.Text, "used up") {
		t.Errorf("%+v", m)
	}
	w.exec("UPDATE agents SET language = 'zh-Hans'")
	trouble()
	w.until("told", func() bool { return len(w.carrier.Sent("c1")) == 2 })
	if m := w.carrier.Sent("c1")[1]; !strings.Contains(m.Text, "额度用完了") {
		t.Errorf("%+v", m)
	}
	if n := w.count("events WHERE payload::text LIKE '%used up%'"); n != 0 {
		t.Error("it is in the conversation")
	}
}

// Where an agent writes of its own accord is the user's choice, while they are
// paired with it there. It never changes where they are answered.
func TestTheUserChoosesWhereItWrites(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	route := func(want string) {
		t.Helper()
		r := w.say(w.ada, "Well.")
		if got := r.Why + r.Platform; got != want {
			t.Errorf("it goes to %q, not %q", got, want)
		}
	}
	chosen := func(want string) {
		t.Helper()
		if got, err := w.Chosen(ctx, w.ada); got != want || err != nil {
			t.Errorf("%q is chosen, %v", got, err)
		}
	}
	w.connect(w.ada, "carrier", "c1", &kim)
	w.connect(w.ada, "pigeon", "p1", nil)
	for _, unpaired := range []string{"pigeon", "nowhere"} {
		if err := w.Choose(ctx, w.ada, unpaired); !errors.Is(err, im.ErrNone) {
			t.Errorf("%s: %v", unpaired, err)
		}
	}
	w.clock.Advance(time.Minute)
	w.connect(w.ada, "pigeon", "p1", &kim)
	chosen("")
	route("Pigeon")
	w.must(w.Choose(ctx, w.ada, "carrier"))
	chosen("carrier")
	route("Carrier")
	w.comes()
	route("web")
	w.leaves()
	w.pigeon.Write("p1", from(kim, "Here."))
	w.until("heard", func() bool { return w.heard(w.ada) == "Pigeon: Here." })
	w.wakes(w.ada)
	if r := w.say(w.ada, "Yes?"); r.Platform != "Pigeon" || r.Away {
		t.Errorf("answered at %+v", r)
	}
	w.rests(w.ada)
	route("Carrier")
	// Without anybody there it follows them again, until somebody is: so another
	// account in the place of the one before changes nothing.
	w.must(w.Unpair(ctx, w.ada, "carrier"))
	route("Pigeon")
	w.must(w.Disconnect(ctx, w.ada, "carrier"))
	route("Pigeon")
	chosen("carrier")
	w.connect(w.ada, "carrier", "c2", nil)
	route("Pigeon")
	w.connect(w.ada, "carrier", "c2", &kim)
	route("Carrier")
	w.must(w.Choose(ctx, w.ada, ""))
	chosen("")
	w.must(w.Choose(ctx, w.ada, "pigeon"))
	route("Pigeon")
	if got, err := w.Chosen(ctx, w.bea); got != "" || err != nil {
		t.Errorf("Bea writes to %q, %v", got, err)
	}
}

// What was said long ago and comes only now, or comes again, does not make a
// platform the one that was spoken on last.
func TestSpokenOnLast(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	w.connect(w.ada, "pigeon", "p1", &kim)
	w.clock.Advance(time.Hour)
	w.carrier.Write("c1", im.Incoming{From: kim, Text: "Now.", At: w.clock.Now()})
	w.until("heard", func() bool { return w.heard(w.ada) == "Carrier: Now." })
	w.pigeon.Write("p1", im.Incoming{From: kim, Text: "Before.", At: w.clock.Now().Add(-time.Minute)})
	w.until("heard", func() bool { return strings.HasSuffix(w.heard(w.ada), "Pigeon: Before.") })
	w.rests(w.ada)
	if r := w.say(w.ada, "Well."); r.Platform != "Carrier" {
		t.Errorf("%+v", r)
	}
}

// Some platforms tell where to receive from only when something is sent.
func TestACursorThatComesWithAnAnswer(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "pigeon", "p1", &kim)
	cursor := func() (c string) {
		w.must(w.pool.QueryRow(t.Context(), "SELECT cursor FROM im_accounts").Scan(&c))
		return c
	}
	w.pigeon.Answer(im.Answer{Outcome: im.Sent, Cursor: "first"}, im.Answer{Outcome: im.Sent, Cursor: "second"})
	w.say(w.ada, "one")
	w.until("it is kept", func() bool { return cursor() == "first" })
	w.pigeon.Write("p1", from(kim, "Hello."))
	w.until("heard", func() bool { return w.heard(w.ada) == "Pigeon: Hello." })
	w.say(w.ada, "two")
	w.until("both are sent", func() bool { return w.count("im_outgoing WHERE state = 'sent'") == 2 })
	if got := cursor(); got != "first" {
		t.Errorf("it is %q", got)
	}
}

// What somebody has to allow is asked about less and less often: that may take
// days.
func TestWaitingToBeAllowed(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "pigeon", "p1", &kim)
	w.stop()
	// Time stands still during a try. Were it to go on, one that takes long on a busy
	// machine would count as having received for a while, and the waits begin anew.
	ctx, done := clock.BeginWork(context.Background(), w.clock)
	defer done()
	w.runs(ctx)
	w.pigeon.Fail(&im.Trouble{Problem: im.ProblemUnapproved})
	w.until("it is known", func() bool { return w.of(w.ada, "pigeon").Problem == im.ProblemUnapproved })
	w.until("many tries", func() bool { w.clock.Pass(10 * time.Second); return len(w.pigeon.Used("p1")) >= 14 })
	if got := w.clock.Now().Sub(start); got < 30*time.Minute || got > 2*time.Hour {
		t.Errorf("it took %s", got)
	}
	w.pigeon.Fail(nil)
	w.passes(10*time.Second, "it is allowed", func() bool { return w.of(w.ada, "pigeon").Problem == "" })
}

// Not every platform tells what somebody is called.
func TestAUserWithoutAName(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "pigeon", "p1", &im.Person{ID: "ou_1"})
	if a := w.of(w.ada, "pigeon"); a.Peer == nil || a.User() != "" {
		t.Errorf("%+v", a)
	}
	if got := w.told(w.ada); len(got) != 1 || got[0].What != events.IMPaired || got[0].User != "" {
		t.Errorf("told %+v", got)
	}
}

func TestWhatAnAgentIsCalled(t *testing.T) {
	w := newWorld(t)
	w.exec("UPDATE agents SET language = 'zh-Hans' WHERE person_id = $1", w.ada)
	if name, language, err := w.Called(t.Context(), w.ada); name != "Ada" || language != "zh-Hans" || err != nil {
		t.Errorf("%s %s %v", name, language, err)
	}
	w.exec("UPDATE agents SET awake_at = NULL WHERE person_id = $1", w.bea)
	for _, id := range []uuid.UUID{w.bea, uuid.New()} {
		if _, _, err := w.Called(t.Context(), id); !errors.Is(err, im.ErrNone) {
			t.Error(err)
		}
	}
}
