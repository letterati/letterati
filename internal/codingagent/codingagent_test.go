package codingagent_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/live"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/spacetest"
	"github.com/letterati/letterati/internal/tests3"
)

var start = time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)

// desk is a core with a machine and coding agents at work there.
type desk struct {
	*spacetest.Fixture
	clock *clock.Fake
	rooms *rooms.Store
	// core is the pool the host works with, if not the test's own.
	core *pgxpool.Pool
	host *codingagent.Host
	stop func()
	// cancel begins what stop waits for.
	cancel context.CancelFunc
	room   uuid.UUID
	// vendor is whose program it is, and drivers those there are.
	vendor  string
	drivers map[string]driver.Driver
	// files are the test's own way to them, storage where the core looks.
	files   *files.Store
	storage string
	// live is what the pages are shown before it is written down.
	live *live.Hub
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	t.Parallel()
	f := spacetest.New(t)
	f.Attach()
	return newDeskAt(t, f, clock.NewFake(start))
}

// newDeskAt has its machine from somewhere else.
func newDeskAt(t *testing.T, f *spacetest.Fixture, clk *clock.Fake) *desk {
	t.Helper()
	d := &desk{Fixture: f, clock: clk, vendor: "claude", drivers: map[string]driver.Driver{"claude": toy{}}}
	if _, err := dbq.New(d.Pool).EnsureInstallation(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	d.rooms = rooms.New(d.Pool, d.clock, d.Bell)
	kept, bucket := tests3.Files(t, d.Pool, d.clock, 1<<20)
	d.files, d.storage = kept, bucket.URL
	d.run()
	return d
}

// run starts a host; an earlier one is stopped.
func (d *desk) run() {
	if d.stop != nil {
		d.stop()
	}
	pool := d.Pool
	if d.core != nil {
		pool = d.core
	}
	kept, err := files.New(files.Options{Pool: pool, Clock: d.clock, Log: slog.New(slog.DiscardHandler), URL: d.storage, Max: d.files.Max})
	if err != nil {
		d.T.Fatal(err)
	}
	d.live = live.New(d.clock)
	d.host = codingagent.New(codingagent.Options{
		Pool: pool, Clock: d.clock, Log: slog.New(slog.NewTextHandler(d.Log, nil)), Bell: d.Bell, Spaces: d.Manager, Rooms: d.rooms, Files: kept,
		Drivers: d.drivers, Live: d.live,
	})
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	done := make(chan struct{})
	host := d.host
	go func() {
		host.Run(ctx)
		close(done)
	}()
	d.stop = sync.OnceFunc(func() {
		cancel()
		<-done
	})
	d.T.Cleanup(d.stop)
}

func (d *desk) open(text string) {
	d.T.Helper()
	d.room = uuid.New()
	if err := d.host.Open(d.T.Context(), codingagent.Opening{ID: d.room, Space: d.ID, Vendor: d.vendor, Text: text, TZ: "Asia/Shanghai", Language: "en"}); err != nil {
		d.T.Fatal(err)
	}
}

func (d *desk) say(text string) {
	d.T.Helper()
	if err := d.tryToSay(text); err != nil {
		d.T.Fatal(err)
	}
}

func (d *desk) tryToSay(text string, sent ...uuid.UUID) error {
	err := pgx.BeginFunc(d.T.Context(), d.Pool, func(tx pgx.Tx) error {
		return rooms.Say(d.T.Context(), tx, rooms.Said{Conversation: d.room, ID: uuid.New(), Text: text, TZ: "Asia/Shanghai", Files: sent}, d.clock.Now())
	})
	d.Bell.Ring()
	return err
}

func (d *desk) until(what string, done func() bool) {
	d.T.Helper()
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if done() {
			return
		}
	}
	d.T.Fatalf("waited for %s\nthere is: %s\n%s\n%+v", what, d.talk(), d.did(), d.agent())
}

// passes lets time go by, a second at a time, for as long as it takes.
func (d *desk) passes(what string, done func() bool) time.Duration {
	d.T.Helper()
	return d.passing(time.Second, what, done)
}

// rests lets time go by until its process has ended.
func (d *desk) rests() time.Duration {
	d.T.Helper()
	return d.passing(20*time.Second, "the process to end", func() bool { return d.count(running) == 0 })
}

func (d *desk) passing(step time.Duration, what string, done func() bool) time.Duration {
	d.T.Helper()
	began := d.clock.Now()
	d.until(what, func() bool {
		if done() {
			return true
		}
		d.clock.Advance(step)
		return false
	})
	return d.clock.Now().Sub(began)
}

func (d *desk) count(sql string, args ...any) (n int) {
	d.T.Helper()
	if err := d.Pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		d.T.Fatal(err)
	}
	return n
}

// agent is the one in the room as pages see it.
func (d *desk) agent() *codingagent.Agent {
	d.T.Helper()
	all, err := d.host.In(context.Background(), []uuid.UUID{d.room})
	if err != nil || all[d.room] == nil {
		d.T.Fatalf("the coding agent: %v", err)
	}
	return all[d.room]
}

// talk is what was said in the room, one after another.
func (d *desk) talk() string {
	d.T.Helper()
	found, _, err := events.Before(context.Background(), d.Pool, d.room, 0, 100)
	if err != nil {
		d.T.Fatal(err)
	}
	var out []string
	for _, e := range found {
		var m events.Message
		if err := e.Decode(&m); err != nil {
			d.T.Fatal(err)
		}
		switch {
		case e.Kind != events.KindMessage:
			out = append(out, e.Kind)
		case e.ByUser:
			out = append(out, "Kim: "+m.Text)
		default:
			out = append(out, "It: "+m.Text)
		}
	}
	return strings.Join(out, "|")
}

func (d *desk) turns() []codingagent.Turn {
	d.T.Helper()
	found, err := d.host.Turns(context.Background(), d.room, uuid.Nil)
	if err != nil {
		d.T.Fatal(err)
	}
	return found.Turns
}

func (d *desk) steps(turn uuid.UUID) []codingagent.Shown {
	d.T.Helper()
	steps, _, err := d.host.Steps(context.Background(), turn, 0)
	if err != nil {
		d.T.Fatal(err)
	}
	return steps
}

// did is every turn with how it stands and its steps.
func (d *desk) did() string {
	d.T.Helper()
	var out []string
	for _, t := range d.turns() {
		one := string(t.State)
		if t.Problem != nil {
			one += "(" + t.Problem.Kind + ")"
		}
		for _, s := range d.steps(t.ID) {
			one += " " + string(s.Kind) + "/" + string(s.State)
			if s.Text != "" {
				one += ":" + s.Text
			}
			if s.Request != nil {
				one += ":" + s.Request.State
			}
		}
		out = append(out, one)
	}
	return strings.Join(out, "|")
}

func (d *desk) awaitTurns(want string) {
	d.T.Helper()
	d.until(want, func() bool { return d.did() == want })
}

const running = "SELECT count(*) FROM coding_agents WHERE process_id <> ''"

// left is what a file of the toy's has, a line for each.
func (d *desk) left(file string) []string {
	d.T.Helper()
	return strings.Fields(strings.ReplaceAll(d.Machine.Root("cat "+d.Machine.Home+"/toy/"+file+" 2>/dev/null || true"), " ", "_"))
}

func TestAConversation(t *testing.T) {
	d := newDesk(t)
	d.open("step looks; step thinks; Hello.")
	d.awaitTurns("done words/done:looks words/done:thinks")
	if got := d.talk(); got != "Kim: step looks; step thinks; Hello.|It: Hello." {
		t.Errorf("they said %s", got)
	}
	turn := d.turns()[0]
	found, _, err := events.Before(t.Context(), d.Pool, d.room, 0, 10)
	if err != nil || turn.After != found[0].ID || turn.Steps != 2 || found[1].RequestID != rooms.TurnRequest+turn.ID.String() || found[1].TZ != "Asia/Shanghai" {
		t.Errorf("the turn %+v is shown behind the first of %+v %v", turn, found, err)
	}
	list, err := d.rooms.List(t.Context(), false)
	if err != nil || list[0].Unread != 1 || len(list[0].Agents) != 0 {
		t.Errorf("in the list %+v %v", list, err)
	}
	if n := d.count("SELECT count(*) FROM deliveries WHERE state <> 'handled'"); n != 0 {
		t.Errorf("%d are not dealt with", n)
	}

	// What is said meanwhile goes into the turn, and ends it here.
	d.say("hold")
	d.until("a turn that goes on", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil && a.Turn.At.Text == "holding" })
	d.say("Go on.")
	d.awaitTurns("done words/done:looks words/done:thinks|done words/running:holding heard/done")
	heard := d.steps(d.turns()[1].ID)[1]
	if n := d.count("SELECT id FROM events WHERE payload->>'text' = 'Go on.' AND author_id IS NOT NULL ORDER BY id LIMIT 1"); int64(n) != heard.Event {
		t.Errorf("heard event %d, not %d", heard.Event, n)
	}

	// With nothing to do the process goes, and the session stays.
	session := d.Machine.Root("ls " + d.Machine.Home + "/toy | grep session")
	if took := d.passes("the process to end", func() bool { return d.count(running) == 0 }); took < 10*time.Minute || took > 11*time.Minute {
		t.Errorf("it went after %s", took)
	}
	if n := d.count("SELECT count(*) FROM coding_agents WHERE problem IS NOT NULL OR stopping_at IS NOT NULL"); n != 0 {
		t.Error("an end like that is a problem")
	}
	d.say("later; Back.")
	d.until("the answers", func() bool { return strings.HasSuffix(d.talk(), "Kim: later; Back.|It: Back.|It: by itself") })
	if now := d.Machine.Root("ls " + d.Machine.Home + "/toy | grep session"); now != session {
		t.Errorf("sessions %s, then %s", session, now)
	}
	if n := d.count("SELECT count(*) FROM coding_agents WHERE revision > 0"); n != 1 {
		t.Error("the revision does not grow")
	}
	if n := d.count("SELECT count(*) FROM space_log"); n != 0 {
		t.Errorf("%d entries in the log of what agents did", n)
	}
}

func TestWhatItAsks(t *testing.T) {
	d := newDesk(t)
	d.open("ask rm -r it")
	d.until("a request", func() bool { return len(d.agent().Requests) == 1 })
	r := d.agent().Requests[0]
	if r.Command != "rm -r it" || r.State != "waiting" || d.did() != "running asked/running:waiting" {
		t.Errorf("asked %+v: %s", r, d.did())
	}
	ctx := t.Context()
	if err := d.host.Answer(ctx, r.ID, driver.ApproveRoom, ""); !errors.Is(err, codingagent.ErrInvalid) {
		t.Errorf("approved for the room without a scope: %v", err)
	}
	if err := d.host.Answer(ctx, uuid.New(), driver.Approve, ""); !errors.Is(err, codingagent.ErrNone) {
		t.Errorf("approved what nobody asked: %v", err)
	}
	// Two pages at once: one of them decides.
	var decided atomic.Int32
	var both sync.WaitGroup
	for range 2 {
		both.Go(func() {
			if err := d.host.Answer(ctx, r.ID, driver.Deny, "Not that one."); err == nil {
				decided.Add(1)
			} else if !errors.Is(err, codingagent.ErrDecided) {
				t.Error(err)
			}
		})
	}
	both.Wait()
	if decided.Load() != 1 {
		t.Errorf("decided %d times", decided.Load())
	}
	d.awaitTurns("done asked/done:denied")
	if got := d.left("answers"); !slices.Equal(got, []string{"denied_Not_that_one."}) {
		t.Errorf("it was told %v", got)
	}

	// What is approved for the room is given to the next process too.
	d.say("ask often")
	d.until("a request", func() bool { return len(d.agent().Requests) == 1 })
	if err := d.host.Answer(ctx, d.agent().Requests[0].ID, driver.ApproveRoom, "ignored"); err != nil {
		t.Fatal(err)
	}
	d.awaitTurns("done asked/done:denied|done asked/done:approved_room")
	d.rests()
	d.say("grants")
	d.until("what it was started with", func() bool { return strings.HasSuffix(d.talk(), `It: {"a": 1}`) })
}

func TestSettings(t *testing.T) {
	d := newDesk(t)
	d.open("settings; hold")
	d.until("a turn", func() bool { return d.agent().Turn != nil })
	if err := d.host.Change(t.Context(), d.room, driver.Settings{Model: "large", Free: true}); err != nil {
		t.Fatal(err)
	}
	d.say("on")
	d.until("the end", func() bool { return d.agent().Turn == nil })
	d.say("settings")
	d.until("its model", func() bool { return strings.HasSuffix(d.talk(), "It: large") })
	if turns := d.turns(); turns[0].Model != "" || turns[0].Free || turns[1].Model != "large" || !turns[1].Free {
		t.Errorf("turns with %+v", turns)
	}
	for name, s := range map[string]driver.Settings{"an option": {Model: "--yes"}, "a space": {Effort: "a b"}, "long": {Model: strings.Repeat("m", 300)}} {
		if err := d.host.Change(t.Context(), d.room, s); !errors.Is(err, codingagent.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := d.host.Change(t.Context(), uuid.New(), driver.Settings{}); !errors.Is(err, codingagent.ErrNone) {
		t.Errorf("a room without one: %v", err)
	}
}

// opened tells what each process was started with.
type opened struct {
	toy
	with chan driver.Open
}

func (o opened) Command(with driver.Open, errors string) string {
	o.with <- with
	return o.toy.Command(with, errors)
}

// What the user chooses about the connectors counts from the next time that somebody
// speaks to it, and the conversation goes on.
func TestConnectors(t *testing.T) {
	d := newDesk(t)
	with := make(chan driver.Open, 10)
	d.drivers["claude"] = opened{with: with}
	d.run()
	d.open("hold")
	d.until("a turn", func() bool { return d.agent().Turn != nil })
	first := <-with
	if err := d.SetConnectors(t.Context(), d.ID, "claude", driver.ConnectorsOff); err != nil {
		t.Fatal(err)
	}
	d.say("on")
	d.until("the end", func() bool { return d.agent().Turn == nil })
	if len(with) > 0 {
		t.Error("a turn was cut off for them")
	}
	d.say("again")
	d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: again") })
	second := <-with
	if first.Connectors != driver.ConnectorsConfigured || second.Connectors != driver.ConnectorsOff || second.Session == "" {
		t.Errorf("begun with %q, then with %q in session %q", first.Connectors, second.Connectors, second.Session)
	}
	d.say("and again")
	d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: and again") })
	if len(with) > 0 {
		t.Error("another process without a reason")
	}
}

func TestStop(t *testing.T) {
	d := newDesk(t)
	d.open("ask may I")
	d.until("a request", func() bool { return len(d.agent().Requests) == 1 })
	request := d.agent().Requests[0].ID
	d.stopRoom()
	if err := d.host.Answer(t.Context(), request, driver.Approve, ""); !errors.Is(err, codingagent.ErrDecided) {
		t.Errorf("answered after a stop: %v", err)
	}
	d.until("the end of the stop", func() bool { return !d.agent().Stopping })
	if got := d.did(); got != "stopped asked/stopped:gone" {
		t.Errorf("then there is %s", got)
	}
	if d.count(running) != 1 {
		t.Error("a stop that worked ended the process")
	}
	if len(d.left("answers")) != 0 {
		t.Error("it was given an answer")
	}

	// One that does not listen has 15 seconds.
	d.say("stubborn; hold")
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	d.stopRoom()
	d.say("Next.")
	if took := d.passes("the end of the stop", func() bool { return !d.agent().Stopping }); took < 15*time.Second || took > 40*time.Second { // a busy machine lets the clock run ahead
		t.Errorf("it took %s", took)
	}
	d.until("the next answer", func() bool { return strings.HasSuffix(d.talk(), "stopped|Kim: Next.|It: Next.") })
	if got := d.did(); got != "stopped asked/stopped:gone|stopped words/stopped:holding|done" {
		t.Errorf("then there is %s", got)
	}

	// While the machine is away it goes on, until that is back.
	d.say("hold")
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	d.Wire.Silence(true)
	d.Wire.Cut()
	d.until("the machine to be away", func() bool { return d.agent().Away })
	d.stopRoom()
	d.clock.Advance(time.Minute)
	if a := d.agent(); !a.Stopping || a.Turn == nil {
		t.Errorf("away and stopped: %+v", a)
	}
	d.Wire.Silence(false)
	d.until("the end of the stop", func() bool { return !d.agent().Stopping })
	if turns := d.turns(); turns[len(turns)-1].State != driver.Stopped {
		t.Errorf("then there is %s", d.did())
	}
}

func (d *desk) stopRoom() {
	d.T.Helper()
	if err := d.rooms.Stop(d.T.Context(), d.room); err != nil {
		d.T.Fatal(err)
	}
}

func TestArchive(t *testing.T) {
	d := newDesk(t)
	d.open("hold")
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	if err := d.rooms.Archive(t.Context(), d.room); err != nil {
		t.Fatal(err)
	}
	d.until("the process to end", func() bool { return d.count(running) == 0 })
	if got := d.did(); got != "stopped words/stopped:holding" {
		t.Errorf("then there is %s", got)
	}
	d.say("Again.")
	d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: Again.") })
}

// compacted is how each compaction of the room stands.
func (d *desk) compacted() string {
	d.T.Helper()
	found, err := d.host.Turns(context.Background(), d.room, uuid.Nil)
	if err != nil {
		d.T.Fatal(err)
	}
	var out []string
	for _, k := range found.Compactions {
		one := cmp.Or(string(k.State), "waiting")
		if k.Problem != nil {
			one += "(" + k.Problem.Kind + ")"
		}
		out = append(out, one)
	}
	return strings.Join(out, "|")
}

func (d *desk) compact() {
	d.T.Helper()
	if err := d.host.Compact(d.T.Context(), d.room); err != nil {
		d.T.Fatal(err)
	}
}

// Its conversation is made shorter once for each time the user wants that, whether a
// process runs or not, and whatever becomes of it is told. Nobody hears of it.
func TestCompact(t *testing.T) {
	d := newDesk(t)
	touch := func(file string) { d.Machine.Root("touch " + d.Machine.Home + "/toy/" + file) }
	remove := func(file string) { d.Machine.Root("rm -f " + d.Machine.Home + "/toy/" + file) }
	over := func(want string) {
		t.Helper()
		d.until(want, func() bool { return d.compacted() == want && d.agent().Compaction == nil && !d.agent().Stopping })
	}
	d.open("Hello.")
	d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: Hello.") })
	d.rests()
	d.compact()
	d.compact()
	over("done")

	// It waits for the turn, and is stopped together with it.
	d.say("hold")
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	d.compact()
	d.until("the process to know", func() bool { return d.count("SELECT count(*) FROM coding_agents WHERE state ? 'compaction'") == 1 })
	if a := d.agent(); a.Compaction == nil || a.Compaction.Began != nil || a.Turn == nil {
		t.Errorf("while a turn runs there is %+v", a.Compaction)
	}
	d.stopRoom()
	over("done|stopped")

	// Nobody waits for one that takes too long.
	touch("slow")
	d.compact()
	d.until("it to begin", func() bool { a := d.agent(); return a.Compaction != nil && a.Compaction.Began != nil })
	if took := d.passes("the end of it", func() bool { return d.agent().Compaction == nil }); took < 10*time.Minute || took > 12*time.Minute {
		t.Errorf("it took %s", took)
	}
	over("done|stopped|failed(late)")
	d.compact()
	d.until("it to begin", func() bool { a := d.agent(); return a.Compaction != nil && a.Compaction.Began != nil })
	d.stopRoom()
	over("done|stopped|failed(late)|stopped")
	remove("slow")

	// A process that ended in the middle may have done it: it is not done again.
	touch("dies")
	d.compact()
	over("done|stopped|failed(late)|stopped|failed(ended)")
	remove("dies")
	if got := d.left("compactions"); len(got) != 4 {
		t.Errorf("it was done %d times", len(got))
	}

	d.rests()
	remove("session-*")
	d.compact()
	over("done|stopped|failed(late)|stopped|failed(ended)|failed(nothing)")
	if err := d.host.Compact(t.Context(), d.room); !errors.Is(err, codingagent.ErrNothing) {
		t.Errorf("without a session: %v", err)
	}
	if got := d.talk(); got != "Kim: Hello.|It: Hello.|Kim: hold|stopped" {
		t.Errorf("they said %s", got)
	}
	if got := d.did(); got != "done|stopped words/unanswered:holding" || d.agent().Problem != nil {
		t.Errorf("it did %s, with %+v", got, d.agent().Problem)
	}
}

// kill ends the toy as the machine would when it has no memory left.
func (d *desk) kill() {
	d.Machine.Root("pkill -KILL -u " + d.Machine.User + " -f 'toy/[s]ession' ; true")
}

func TestTheProcessGoes(t *testing.T) {
	d := newDesk(t)
	d.open("step one; hold")
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	d.kill()
	d.awaitTurns("failed(ended) words/done:one words/unanswered:holding")
	if d.agent().Problem != nil {
		t.Error("it cannot go on")
	}
	d.say("step two; die")
	d.awaitTurns("failed(ended) words/done:one words/unanswered:holding|failed(ended) words/done:two")
	if p := d.turns()[1].Problem; p.Detail != "it hurts" {
		t.Errorf("it said %q", p.Detail)
	}
	d.say("Better.")
	d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: Better.") })
	if got := d.left("heard"); len(got) != 3 {
		t.Errorf("it heard %v", got)
	}
}

// What was written and never arrived is said again to another process, once
// it is certain that the first has it not.
func TestItHearsNothing(t *testing.T) {
	d := newDesk(t)
	d.open("Hello.")
	d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: Hello.") })
	d.say("deaf; Hm?")
	d.until("the word to arrive", func() bool { return d.Machine.Root("ls "+d.Machine.Home+"/toy | grep -c deaf || true") == "1" })
	if took := d.passes("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: Hm?") }); took < 9*time.Second || took > time.Minute {
		t.Errorf("it took %s", took)
	}
	if got := d.did(); got != "done|done" {
		t.Errorf("there is %s", got)
	}
}

func TestASessionIsLost(t *testing.T) {
	d := newDesk(t)
	d.open("Hello.")
	d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: Hello.") })
	d.rests()
	d.Machine.Root("rm " + d.Machine.Home + "/toy/session-*")
	d.say("Who am I?")
	d.until("an answer", func() bool { return d.did() != "done" && d.agent().Turn == nil && len(d.turns()) == 2 })
	steps := d.steps(d.turns()[1].ID)
	if len(steps) != 1 || steps[0].Kind != driver.Notice || !strings.Contains(steps[0].Text, "starting fresh") {
		t.Errorf("it is told with %+v", steps)
	}
	heard := d.left("heard")
	if got := heard[len(heard)-1]; !strings.Contains(got, "[The_user]_Hello.") || !strings.Contains(got, "[You]_Hello.") || !strings.HasSuffix(got, "Who_am_I?") {
		t.Errorf("it was told %s", got)
	}
	if d.agent().Problem != nil {
		t.Error("that is a problem")
	}
}

func TestTheSpaceGoes(t *testing.T) {
	d := newDesk(t)
	d.open("hold")
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	d.Give(d.ID, d.Agent, space.Exclusive)
	d.until("the process to end", func() bool { return d.count(running) == 0 })
	if p := d.agent().Problem; p == nil || p.Kind != codingagent.ProblemExclusive {
		t.Errorf("its problem is %+v", p)
	}
	d.say("Later.")
	if err := d.host.Open(t.Context(), codingagent.Opening{ID: uuid.New(), Space: d.ID, Vendor: "claude", Text: "x"}); !errors.Is(err, space.ErrExclusive) {
		t.Errorf("another room there: %v", err)
	}
	if err := d.Revoke(t.Context(), d.ID, d.Agent); err != nil {
		t.Fatal(err)
	}
	d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: Later.") })
	d.say("hold")
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	if _, err := d.Delete(t.Context(), d.ID); err != nil {
		t.Fatal(err)
	}
	d.until("the process to end", func() bool { return d.count(running) == 0 })
	if a := d.agent(); a.Space != uuid.Nil || a.SpaceName != "Test" || a.Turn != nil || a.Away {
		t.Errorf("then it is %+v", a)
	}
	if err := d.tryToSay("Hello?"); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("said to nobody: %v", err)
	}
	if got := d.did(); !strings.HasSuffix(got, "stopped words/stopped:holding") {
		t.Errorf("the room has %s", got)
	}
}

func TestItCannotBegin(t *testing.T) {
	d := newDesk(t)
	d.Machine.Root("install -d -o " + d.Machine.User + " " + d.Machine.Home + "/work")
	d.room = uuid.New()
	o := codingagent.Opening{ID: d.room, Space: d.ID, Directory: "~/work", Vendor: "claude", Text: "Hello.", Language: "fr"}
	for range 2 { // sent twice it is one
		if err := d.host.Open(t.Context(), o); err != nil {
			t.Fatal(err)
		}
	}
	d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: Hello.") })
	if a := d.agent(); a.Directory != d.Machine.Home+"/work" {
		t.Errorf("it works in %s", a.Directory)
	}
	d.rests()
	d.Machine.Root("rmdir " + d.Machine.Home + "/work")
	d.say("Still there?")
	d.until("a problem", func() bool { return d.agent().Problem != nil })
	if p := d.agent().Problem; p.Kind != driver.ProblemDirectory {
		t.Errorf("its problem is %+v", p)
	}
	d.Machine.Root("install -d -o " + d.Machine.User + " " + d.Machine.Home + "/work")
	d.say("And now?")
	d.until("both answers", func() bool { return d.agent().Turn == nil && len(d.left("heard")) == 3 })
	if a := d.agent(); a.Problem != nil {
		t.Errorf("its problem is %+v", a.Problem)
	}

	o.ID, o.Directory = uuid.New(), "~/nowhere"
	if err := d.host.Open(t.Context(), o); !errors.Is(err, codingagent.ErrNoDirectory) {
		t.Errorf("opened nowhere: %v", err)
	}
	// A new one is made where it was asked for, and not what it would lie in.
	o.Create, o.Directory = true, "~/nowhere/new"
	if err := d.host.Open(t.Context(), o); !errors.Is(err, codingagent.ErrNoDirectory) {
		t.Errorf("opened in a new one nowhere: %v", err)
	}
	o.Directory = "/proc/new"
	if err := d.host.Open(t.Context(), o); !errors.Is(err, codingagent.ErrNotMade) && !errors.Is(err, codingagent.ErrNoDirectory) {
		t.Errorf("opened where none can be made: %v", err)
	}
	o.Directory = "~/new"
	if err := d.host.Open(t.Context(), o); err != nil {
		t.Errorf("opened in a new one: %v", err)
	}
	if at, err := d.host.Directories(t.Context(), d.ID, "~/new", ""); err != nil || at.Path != d.Machine.Home+"/new" {
		t.Errorf("the new one is %+v, %v", at, err)
	}
	o.ID, o.Create = uuid.New(), false
	o.Directory = "work"
	if err := d.host.Open(t.Context(), o); !errors.Is(err, codingagent.ErrInvalid) {
		t.Errorf("opened in a relative directory: %v", err)
	}
	o.Directory, o.Vendor = "", "codex" // which has no driver here
	if err := d.host.Open(t.Context(), o); !errors.Is(err, codingagent.ErrInvalid) {
		t.Errorf("opened with nothing: %v", err)
	}
}

// broken is a toy that is not there, or ends without a word.
type broken struct {
	toy
	command string
}

func (b broken) Command(_ driver.Open, errors string) string { return b.command + " 2>" + errors }

func TestAProgramThatDoesNotRun(t *testing.T) {
	d := newDesk(t)
	d.stop()
	for command, kind := range map[string]string{"nothing-of-the-kind": driver.ProblemMissing, "sh -c 'echo no licence >&2'": driver.ProblemOther} {
		d.drivers["claude"] = broken{command: command}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			d.host.Run(ctx)
			close(done)
		}()
		d.open("Hello.")
		d.until("a problem", func() bool { return d.agent().Problem != nil })
		if p := d.agent().Problem; p.Kind != kind || kind == driver.ProblemOther && p.Detail != "no licence" {
			t.Errorf("%s: %+v", command, p)
		}
		if err := d.rooms.Archive(ctx, d.room); err != nil {
			t.Error(err)
		}
		cancel()
		<-done
	}
}

// What waits is told again with every change anywhere, so a very long request
// waits with its beginning alone. It says where the rest is, for nobody can
// approve what they have not been shown.
func TestALongRequest(t *testing.T) {
	d := newDesk(t)
	d.open("ask short; ask long")
	d.until("two requests", func() bool { return len(d.agent().Requests) == 2 })
	short, long := d.agent().Requests[0], d.agent().Requests[1]
	if short.Command != "short" { // both came at the same moment
		short, long = long, short
	}
	if short.Whole != 0 || short.Command != "short" {
		t.Errorf("a short one is told as %+v", short)
	}
	if long.Whole == 0 || len(long.Command) > 1000 {
		t.Fatalf("of a long one %d bytes are told, and the step %d", len(long.Command), long.Whole)
	}
	all, err := d.host.Step(t.Context(), long.Whole)
	if err != nil || all.Request == nil || all.Request.ID != long.ID || !strings.HasSuffix(all.Request.Command, " to the end") {
		t.Errorf("the step does not have it: %v", err)
	}
}

// One that starts slowly has a minute, three times.
func TestAProgramThatSaysNothing(t *testing.T) {
	d := newDesk(t)
	d.drivers["claude"] = broken{command: "sleep 600"}
	d.open("Hello.")
	if took := d.passes("a problem", func() bool { return d.agent().Problem != nil }); took < 3*time.Minute || took > 5*time.Minute {
		t.Errorf("it took %s", took)
	}
	if n := d.count("SELECT count(*) FROM deliveries WHERE state = 'pending'"); n != 1 || d.count(running) != 0 {
		t.Errorf("then %d are left", n)
	}
}

func TestMuchOutput(t *testing.T) {
	d := newDesk(t)
	d.open("big 3000000; nul; Done.")
	d.awaitTurns("done command/done command/done")
	steps := d.steps(d.turns()[0].ID)
	if steps[0].Output != "" || !steps[0].Brief {
		t.Error("a list has the output")
	}
	big, err := d.host.Step(t.Context(), steps[0].ID)
	if err != nil || !big.Cut || len(big.Output) > 1<<20+10 || len(big.Output) < 1<<20-10 || !strings.Contains(big.Output, "x\n…\nx") {
		t.Errorf("of the output %d are kept, cut %v, %v", len(big.Output), big.Cut, err)
	}
	if nul, err := d.host.Step(t.Context(), steps[1].ID); err != nil || nul.Output != "a\uFFFD\x1b[1mb" || string(nul.Input) != `{"a": "`+"\uFFFD"+`"}` {
		t.Errorf("kept %q and %s, %v", nul.Output, nul.Input, err)
	}
	if _, err := d.host.Step(t.Context(), 1<<40); !errors.Is(err, codingagent.ErrNone) {
		t.Errorf("a step that is not there: %v", err)
	}
}

func TestLookAround(t *testing.T) {
	d := newDesk(t)
	found, err := d.host.LookAround(t.Context(), d.ID, false)
	if err != nil || len(found) != 4 || found[0].Vendor != "codex" || found[0].Failure == "" || !found[1].Installed || found[1].Version != "toy 1" {
		t.Errorf("found %+v %v", found, err)
	}
	// What was found is remembered for a while, unless something failed.
	look := func(again bool) string {
		t.Helper()
		found, err := d.host.LookAround(t.Context(), d.ID, again)
		if err != nil {
			t.Fatal(err)
		}
		return found[0].Version
	}
	d.drivers["codex"], d.drivers["antigravity"], d.drivers["pi"] = toy{}, toy{}, toy{}
	if got := look(false); got != "toy 1" {
		t.Errorf("then there is %q", got)
	}
	delete(d.drivers, "codex")
	if a, b := look(false), look(true); a != "toy 1" || b != "" {
		t.Errorf("remembered %q, looked again %q", a, b)
	}
	d.clock.Advance(5 * time.Minute)
	if got := look(false); got != "" {
		t.Errorf("after five minutes %q", got)
	}

	home := d.Machine.Home
	d.Machine.Root("cd " + home + " && mkdir -p b a/.git .c && touch f && ln -s a link && ln -s nowhere bad")
	in := func(name, prefix string) (codingagent.Directory, map[string]bool) {
		t.Helper()
		at, err := d.host.Directories(t.Context(), d.ID, name, prefix)
		if err != nil {
			t.Fatal(err)
		}
		repositories := map[string]bool{}
		for _, one := range at.In {
			repositories[one.Name] = one.Repository
		}
		return at, repositories
	}
	at, there := in("", "")
	if at.Path != home || at.More || len(at.In) < 4 || at.In[0].Name != "a" || at.In[1].Name != "b" || at.In[2].Name != "link" || !there["a"] || !there["link"] || there["b"] {
		t.Errorf("at home %+v", at)
	}
	if _, hidden := there[".c"]; !hidden {
		t.Errorf("at home are %v", there)
	}
	if _, err := d.host.Directories(t.Context(), d.ID, "~/f", ""); !errors.Is(err, codingagent.ErrNoDirectory) {
		t.Errorf("a file: %v", err)
	}
	d.Machine.Root("cd " + home + "/b && seq 600 | xargs mkdir && mkdir Zoo")
	if at, _ := in(home+"/b", ""); len(at.In) != 500 || !at.More {
		t.Errorf("of many %d, more %v", len(at.In), at.More)
	}
	if at, _ := in(home+"/b", "zo"); len(at.In) != 1 || at.In[0].Name != "Zoo" || at.More {
		t.Errorf("of those that begin so %+v", at)
	}
	if err := d.SetEnabled(t.Context(), d.ID, false); err != nil {
		t.Fatal(err)
	}
	d.Await(space.StateDisabled)
	if _, err := d.host.LookAround(t.Context(), d.ID, false); !errors.Is(err, space.ErrNotConnected) {
		t.Errorf("away: %v", err)
	}
}

// Another version of a driver may not understand what this one wrote down.
func TestAStateThatCannotBeRead(t *testing.T) {
	d := newDesk(t)
	d.open("hold")
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	d.stop()
	if _, err := d.Pool.Exec(t.Context(), `UPDATE coding_agents SET state = '{"session": "of old"}'`); err != nil {
		t.Fatal(err)
	}
	d.run()
	d.awaitTurns("failed(ended) words/unanswered:holding")
	d.say("Go on.")
	d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: Go on.") })
	if got := d.left("heard"); len(got) != 2 {
		t.Errorf("it heard %v", got)
	}
}

// counter counts the queries of a pool.
type counter struct{ n atomic.Int32 }

func (c *counter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}
func (c *counter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// Every page asks for the coding agents again whenever anything changes.
func TestLookingAtRoomsTakesFewQueries(t *testing.T) {
	d := newDesk(t)
	d.stop()
	c := &counter{}
	d.core = d.traced(c)
	defer d.core.Close()
	var all []uuid.UUID
	for range 5 {
		d.open("hold")
		all = append(all, d.room)
	}
	d.run()
	d.until("all of them at work", func() bool { return d.count("SELECT count(*) FROM coding_steps WHERE state = 'running'") == 5 })
	d.stop()
	c.n.Store(0)
	found, err := d.host.In(t.Context(), all)
	if err != nil || len(found) != 5 || found[all[4]].Turn.At.Text != "holding" {
		t.Errorf("found %v %v", found, err)
	}
	if n := c.n.Load(); n != 6 {
		t.Errorf("%d queries", n)
	}
	c.n.Store(0)
	if _, err := d.host.In(t.Context(), []uuid.UUID{uuid.New()}); err != nil || c.n.Load() != 1 {
		t.Errorf("%d queries when there are none, %v", c.n.Load(), err)
	}
}

// killer ends a core right after some transaction of its own.
type killer struct {
	left atomic.Int32
	kill context.CancelFunc
}

type tracedKey struct{}

func (k *killer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, tracedKey{}, d.SQL)
}

func (k *killer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	if sql, _ := ctx.Value(tracedKey{}).(string); strings.EqualFold(sql, "commit") && k.left.Add(-1) == 0 {
		k.kill()
	}
}

// committed is called after each transaction of a core, before that goes on.
type committed func()

func (committed) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, tracedKey{}, d.SQL)
}

func (f committed) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	if sql, _ := ctx.Value(tracedKey{}).(string); strings.EqualFold(sql, "commit") {
		f()
	}
}

func (d *desk) traced(k pgx.QueryTracer) *pgxpool.Pool {
	d.T.Helper()
	cfg := d.Pool.Config()
	cfg.ConnConfig.Tracer = k
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		d.T.Fatal(err)
	}
	return pool
}

// A core may be stopped when it has written down which process it starts, and its
// machine has not heard of it. As often as that happens, it says nothing of the
// program: what was said is not left lying there with a problem.
func TestACoreStopsBeforeItStartsTheProcess(t *testing.T) {
	d := newDesk(t)
	d.stop()
	d.open("Hello.")
	own := d.Pool
	var last string
	for range 3 { // that many ends of a program are a problem
		var mu sync.Mutex
		stopped := make(chan struct{})
		// The Spaces write down what they start, together with whose it is.
		d.Pool = d.traced(committed(func() {
			mu.Lock()
			defer mu.Unlock()
			var id string
			if err := own.QueryRow(context.Background(), "SELECT process_id FROM coding_agents").Scan(&id); err == nil && id != "" && id != last {
				last = id
				d.cancel()
				close(stopped)
			}
		}))
		d.Core(0)
		traced := d.Pool
		d.Pool = own
		d.run()
		select {
		case <-stopped:
		case <-time.After(time.Minute):
			t.Fatalf("it started no process: %+v", d.agent())
		}
		d.stop()
		d.StopCore()
		traced.Close()
		if got := d.Machine.Root("ls " + d.Machine.Home + "/.letterati/processes"); strings.Contains(got, last) {
			t.Fatal("its machine has heard of the process")
		}
	}
	d.Core(0)
	d.run()
	d.until("the answer", func() bool { return strings.HasSuffix(d.talk(), "|It: Hello.") })
	if got := d.left("heard"); len(got) != 1 || d.agent().Problem != nil {
		t.Errorf("it heard %v, and its problem is %+v", got, d.agent().Problem)
	}
}

// A core may be killed after any of its transactions. The next one goes on,
// and in the end everything has happened once.
func TestACoreIsKilledAtAnyMoment(t *testing.T) {
	t.Parallel()
	const kills = 24
	var survived atomic.Int32
	for n := range int32(kills) {
		t.Run(fmt.Sprint(n+1), func(t *testing.T) {
			d := newDesk(t)
			d.stop()
			d.open("step one; step two; ask three; First.")
			k := &killer{}
			k.left.Store(n + 1)
			d.core = d.traced(k)
			killed := make(chan struct{})
			k.kill = sync.OnceFunc(func() {
				close(killed)
				go d.stop()
			})
			d.run()
			first := true
			d.until("the end", func() bool {
				select {
				case <-killed:
					if first {
						first = false
						d.stop()
						d.core.Close()
						d.core = nil
						d.run()
					}
				default:
				}
				d.clock.Advance(100 * time.Millisecond)
				turns, a := d.turns(), d.agent()
				if len(a.Requests) > 0 {
					if err := d.host.Answer(context.Background(), a.Requests[0].ID, driver.Approve, ""); err != nil && !errors.Is(err, codingagent.ErrDecided) {
						select {
						case <-killed: // while it answered
						default:
							t.Error(err)
						}
					}
				}
				said := strings.Count(d.talk(), "Kim: ")
				if said == 1 && len(turns) == 1 && turns[0].Ended != nil {
					d.say("step four; hold")
				}
				if said == 2 && len(turns) == 2 && a.Turn != nil && a.Turn.At != nil {
					d.say("step five; Last.")
				}
				return said == 3 && a.Turn == nil && d.count("SELECT count(*) FROM deliveries WHERE state <> 'handled'") == 0
			})
			if first {
				survived.Add(1)
				d.stop()
				d.core.Close()
				d.core = nil
				d.run()
			}
			// What was to be written when it was killed did not arrive. Nobody
			// can know, so that process was ended and with it its turn, and the
			// next one heard it.
			const (
				one, asked = "words/done:one words/done:two", "asked/done:approved"
				four, five = "words/done:four words/", "words/done:five"
			)
			if got := d.did(); !slices.Contains([]string{
				"done " + one + " " + asked + "|done " + four + "running:holding heard/done " + five,
				"done " + one + " " + asked + "|failed(ended) " + four + "unanswered:holding|done " + five,
			}, got) {
				t.Errorf("it did %s", got)
			}
			if got := strings.ReplaceAll(d.talk(), "|It: approved", ""); got != "Kim: step one; step two; ask three; First.|Kim: step four; hold|Kim: step five; Last.|It: Last." {
				t.Errorf("they said %s", got)
			}
			if got := d.left("heard"); len(got) != 3 {
				t.Errorf("it heard %v", got)
			}
			if got := d.left("answers"); len(got) != 1 {
				t.Errorf("it was answered %v", got)
			}
		})
	}
	t.Cleanup(func() {
		if survived.Load() == 0 {
			t.Errorf("there are more than %d transactions", kills)
		}
	})
}
