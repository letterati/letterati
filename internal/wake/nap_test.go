package wake_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
)

// writes is a last step: words that nobody is told.
func writes(text string) reply {
	return func(context.Context, llm.Request) (llm.Result, error) { return llm.Result{Text: text}, nil }
}

func (w *world) count(query string) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(w.t.Context(), query).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

const (
	naps      = "SELECT count(*) FROM events WHERE kind = 'nap'"
	summaries = "SELECT count(*) FROM timeline WHERE kind = 'summary'"
	unhandled = "SELECT count(*) FROM deliveries WHERE state <> 'handled'"
)

// passes lets time go by, and gives the runner the chance to do something
// about it.
func (w *world) passes(d time.Duration) {
	for range 20 {
		w.clock.Advance(d / 20)
		time.Sleep(2 * time.Millisecond)
	}
}

// meet has an agent read its letter and say hello.
func meet(t *testing.T, script ...reply) *world {
	t.Helper()
	w := newWorld(t, append([]reply{calls(say("Hello.")), rests}, script...)...)
	w.write(letter("Ferney", "The letter."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()
	return w
}

// undisturbed takes the daily reminder from the agents that are awake, for the
// tests that let more than a day go by and are about something else.
func (w *world) undisturbed() {
	w.t.Helper()
	if _, err := w.pool.Exec(w.t.Context(), "UPDATE reminders SET state = 'cancelled', ended_at = $1 WHERE preset", w.clock.Now()); err != nil {
		w.t.Fatal(err)
	}
}

// slept waits until as many naps are over.
func (w *world) slept(n int) {
	w.t.Helper()
	w.until("a nap", func() bool { w.clock.Advance(time.Minute); return w.count(naps) >= n && w.count(unhandled) == 0 })
	w.rested()
}

// all is everything a request shows.
func all(req llm.Request) string {
	out := []string{req.System}
	for _, m := range req.Messages {
		if out = append(out, m.Text); m.Result != nil {
			out = append(out, m.Result.Text)
		}
	}
	return strings.Join(out, "\n")
}

func TestANapEndsWithASummary(t *testing.T) {
	var w *world
	unseen := func(next reply) reply {
		return func(ctx context.Context, req llm.Request) (llm.Result, error) {
			if since := w.runner.WorkingSince(w.agent().Member); !since.IsZero() {
				t.Error("the page is told that it works")
			}
			return next(ctx, req)
		}
	}
	w = meet(t, unseen(calls(note(nil, "- Kim sleeps badly"))), unseen(writes("We said hello.")),
		calls(say("Still here.")), rests, writes("Then we met again."))
	w.undisturbed()
	w.passes(2*time.Hour - time.Second)
	if n := w.count(naps); n != 0 {
		t.Fatalf("%d naps too early", n)
	}
	w.slept(1)
	nap := w.asked[2]
	if got := last(nap); !strings.HasPrefix(got, "[A note from Letterati, not something Kim said]") || !strings.Contains(got, "it has 0 characters now, and room for 10000") {
		t.Errorf("told %s", got)
	}
	if nap.CacheKey != w.asked[0].CacheKey || nap.NoTools {
		t.Error("a nap is no wake like others")
	}
	w.passes(24 * time.Hour) // the same quiet
	if n := w.count(naps); n != 1 || len(w.asked) != 4 {
		t.Errorf("%d naps, asked %d times", n, len(w.asked))
	}

	w.message("Are you there?")
	w.answered(6)
	next := w.asked[4]
	text := all(next)
	for _, has := range []string{"# Your memory list", "- Kim sleeps badly", "The letter.", "a summary you wrote", "We said hello."} {
		if strings.Count(text, has) != 1 {
			t.Errorf("%q is there %d times: %s", has, strings.Count(text, has), text)
		}
	}
	if strings.Contains(text, "look back over them") || strings.Contains(text, "of at most 10000") || strings.Contains(text, "The summary is written") ||
		strings.Index(text, "The letter.") > strings.Index(text, "We said hello.") || next.CacheKey == nap.CacheKey {
		t.Errorf("after the nap: %s", text)
	}
	if got := w.said(); got != "Hello.|Still here." {
		t.Errorf("said %q", got)
	}
	w.slept(2)
	if n := w.count(summaries); n != 2 {
		t.Errorf("%d summaries", n)
	}
}

func TestANapWithoutASummaryChangesNothing(t *testing.T) {
	w := meet(t, rests, rests)
	w.undisturbed()
	w.slept(1)
	w.passes(24 * time.Hour)
	w.message("Are you there?")
	w.answered(4)
	if n := w.count(summaries); n != 0 || w.asked[3].CacheKey != w.asked[0].CacheKey || !strings.Contains(all(w.asked[3]), "look back over them") {
		t.Errorf("%d summaries, shown %s", n, all(w.asked[3]))
	}
}

// What an agent says during a nap is no new quiet, or it would nap for ever.
func TestSpeakingInANapBringsNoOther(t *testing.T) {
	w := meet(t, calls(say("Good night.")), rests)
	w.undisturbed()
	w.slept(1)
	w.passes(24 * time.Hour)
	if n := w.count(naps); n != 1 || w.said() != "Hello.|Good night." {
		t.Errorf("%d naps, said %q", n, w.said())
	}
}

func TestAMessageDuringANapIsAnswered(t *testing.T) {
	var w *world
	w = meet(t,
		func(context.Context, llm.Request) (llm.Result, error) {
			w.message("Awake?")
			return llm.Result{Text: "We said hello."}, nil
		},
		func(_ context.Context, req llm.Request) (llm.Result, error) {
			if !strings.Contains(last(req), "Awake?") || w.runner.WorkingSince(w.agent().Member).IsZero() {
				t.Errorf("last heard %q", last(req))
			}
			return llm.Result{ToolCalls: []llm.ToolCall{say("Yes.")}}, nil
		},
		writes("I answered."), writes("We said hello, and good night."))
	w.slept(1)
	if n := w.count(summaries); n != 0 || w.said() != "Hello.|Yes." || w.count(naps) != 1 {
		t.Errorf("%d summaries, said %q", n, w.said())
	}
	w.slept(2)
	if n := w.count(summaries); n != 1 {
		t.Errorf("%d summaries after the next quiet", n)
	}
}

func TestANapIsTakenOnceThoughTheCoreStops(t *testing.T) {
	reached := make(chan struct{})
	w := meet(t,
		func(ctx context.Context, _ llm.Request) (llm.Result, error) {
			close(reached)
			<-ctx.Done()
			return llm.Result{}, ctx.Err()
		},
		writes("We said hello."), rests)
	w.stop()
	w.clock.Advance(10 * time.Hour)
	w.run() // long after it was due
	<-reached
	w.stop()
	if w.count(naps) != 1 || w.count(unhandled) != 1 {
		t.Fatal("the nap got lost")
	}

	// This one stops between the last words and what they lead to.
	for _, q := range []string{
		"CREATE FUNCTION wait() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN PERFORM pg_sleep(60); RETURN NEW; END'",
		"CREATE TRIGGER wait BEFORE INSERT ON timeline FOR EACH ROW WHEN (NEW.kind = 'summary') EXECUTE FUNCTION wait()",
	} {
		if _, err := w.pool.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	const waits = "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event = 'PgSleep'"
	w.run()
	w.until("the last words", func() bool { return w.count(waits) == 1 })
	w.stop()
	if w.count(summaries) != 0 || w.count(unhandled) != 1 || w.agent().Problem != nil {
		t.Fatal("half of it is there")
	}
	if _, err := w.pool.Exec(t.Context(), "DROP TRIGGER wait ON timeline"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		w.run()
		w.rested()
		w.passes(5 * time.Hour)
		if w.count(summaries) != 1 || w.count(naps) != 1 || w.count(unhandled) != 0 || len(w.asked) != 4 {
			t.Errorf("%d summaries of %d naps, asked %d times", w.count(summaries), w.count(naps), len(w.asked))
		}
		w.stop()
	}
	w.run()
	w.message("Are you there?")
	w.answered(5)
	if text := all(w.asked[4]); strings.Count(text, "We said hello.") != 1 || strings.Contains(text, "look back over them") {
		t.Errorf("then %s", text)
	}
}

func TestWhoTakesNoNap(t *testing.T) {
	w := newWorld(t, fails(llm.KindLimit))
	w.write(letter("Ferney", "Nobody reads this."))
	w.until("a problem", func() bool { return w.agent().Problem != nil })
	w.passes(10 * time.Hour)
	if n := w.count(naps); n != 0 {
		t.Error("one that sleeps takes a nap")
	}

	w.mu.Lock()
	w.script = []reply{calls(say("Hello.")), rests, calls(say("There you are.")), rests}
	w.mu.Unlock()
	w.write(letter("Ferney", "Hello."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()
	// What was said while no core was there is answered before any nap.
	w.stop()
	w.message("Are you there?")
	w.clock.Advance(3 * time.Hour)
	w.run()
	w.answered(5)
	if got := last(w.asked[3]); !strings.HasSuffix(got, "Are you there?") || w.count(naps) != 0 {
		t.Errorf("%d naps, last heard %q", w.count(naps), got)
	}

	// One that cannot go on has something else to do first.
	failing := true
	w.mu.Lock()
	w.others = map[string]reply{"Ferney": func(_ context.Context, req llm.Request) (llm.Result, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		if failing {
			return llm.Result{}, &llm.Error{Kind: llm.KindLimit, Provider: "openai"}
		}
		return llm.Result{}, nil
	}}
	w.mu.Unlock()
	w.message("And now?")
	w.until("a problem", func() bool { w.clock.Advance(time.Second); return w.agent().Problem != nil })
	w.passes(10 * time.Hour)
	if n := w.count(naps); n != 0 || w.agent().Problem == nil {
		t.Errorf("%d naps with a problem", n)
	}
	w.mu.Lock()
	failing = false
	w.mu.Unlock()
	w.slept(1)
}

func TestANapThatFailsIsTriedAgain(t *testing.T) {
	w := meet(t, fails(llm.KindRateLimited), fails(llm.KindRateLimited), writes("We said hello."))
	w.slept(1)
	if w.count(naps) != 1 || w.count(summaries) != 1 || w.agent().Problem != nil || last(w.asked[2]) != last(w.asked[4]) {
		t.Errorf("%d naps, %d summaries, problem %v", w.count(naps), w.count(summaries), w.agent().Problem)
	}
}

// After a nap the latest words stay, and the latest ten summaries.
func TestWhatStaysAfterANap(t *testing.T) {
	const rounds = 12
	var script []reply
	for i := range rounds {
		script = append(script, rests, writes(fmt.Sprintf("Day %02d.", i)))
	}
	w := meet(t, append(script, rests)...)
	w.undisturbed()
	for i := range rounds {
		w.message(fmt.Sprintf("Message %02d%s", i, strings.Repeat(" and so on and on", 600))) // 2,550 tokens
		w.answered(2 + 2*i + 1)
		w.slept(i + 1)
	}
	w.message("Are you there?")
	w.answered(2 + 2*rounds + 1)
	text := all(w.asked[2+2*rounds])
	for i := range rounds {
		if got, want := strings.Contains(text, fmt.Sprintf("Day %02d.", i)), i >= rounds-10; got != want {
			t.Errorf("summary %d: %v", i, got)
		}
		if got, want := strings.Contains(text, fmt.Sprintf("Message %02d", i)), i >= rounds-2; got != want {
			t.Errorf("message %d: %v", i, got)
		}
	}
}

func TestANapInAContextThatIsTooLong(t *testing.T) {
	w := newWorld(t)
	w.stop()
	w.long, w.keep = 1000, 100
	w.script = []reply{calls(say("Hello.")), rests, rests, writes("Kim likes rain."), writes("Good night."), rests}
	w.run()
	w.write(letter("Ferney", "The letter."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()
	w.message("So" + strings.Repeat(" and so on and on", 160))
	w.answered(3)
	w.slept(1)
	if !w.asked[3].NoTools || !strings.Contains(all(w.asked[4]), "look back over them") {
		t.Fatalf("asked %s", all(w.asked[4]))
	}
	w.message("Are you there?")
	w.answered(6)
	text := all(w.asked[5])
	if rain, night := strings.Index(text, "Kim likes rain."), strings.Index(text, "Good night."); rain < 0 || night < rain || strings.Contains(text, "look back over them") {
		t.Errorf("then %s", text)
	}
}

func TestOneNapsWhileAnotherIsSpokenWith(t *testing.T) {
	w := meet(t, writes("Quiet."))
	awake := func(context.Context, llm.Request) (llm.Result, error) { return llm.Result{}, nil }
	w.mu.Lock()
	w.others = map[string]reply{"Voltaire": awake}
	w.mu.Unlock()
	ferney := w.agent()
	voltaire := letter("Voltaire", "Hello.")
	voltaire.Agent = uuid.New()
	w.clock.Advance(time.Hour)
	w.write(voltaire)
	w.until("awake", func() bool { a, _ := w.find(voltaire.Agent); return a.Awake })
	w.rested()
	w.passes(61 * time.Minute)
	w.until("one nap", func() bool { w.clock.Advance(time.Second); return w.count(summaries) == 1 })
	var member uuid.UUID
	if err := w.pool.QueryRow(t.Context(), "SELECT member_id FROM deliveries d JOIN events e ON e.id = d.event_id WHERE e.kind = $1", events.KindNap).Scan(&member); err != nil || member != ferney.Member || w.count(naps) != 1 {
		t.Errorf("%d naps, %v", w.count(naps), err)
	}
}
