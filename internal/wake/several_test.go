package wake_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
)

func (w *world) find(id uuid.UUID) (agents.Agent, bool) {
	list, err := w.agents.List(context.Background())
	if err != nil {
		w.t.Error(err)
	}
	i := slices.IndexFunc(list, func(a agents.Agent) bool { return a.ID == id })
	if i < 0 {
		return agents.Agent{}, false
	}
	return list[i], true
}

// One thinks for long, and another fails meanwhile and tries again.
func TestTwoAgentsAreAwakeAtOnce(t *testing.T) {
	w := newWorld(t, rests)
	w.write(letter("Ferney", "Hello."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()

	thinks, thought := make(chan struct{}), make(chan struct{})
	w.mu.Lock()
	w.script = []reply{func(context.Context, llm.Request) (llm.Result, error) {
		close(thinks)
		<-thought
		return llm.Result{ToolCalls: []llm.ToolCall{say("Here.")}}, nil
	}, rests}
	answers := []reply{rests, fails(llm.KindLimit), calls(say("Here too.")), rests}
	w.others = map[string]reply{"Voltaire": func(ctx context.Context, req llm.Request) (llm.Result, error) {
		w.mu.Lock()
		next := answers[0]
		answers = answers[1:]
		w.mu.Unlock()
		return next(ctx, req)
	}}
	w.mu.Unlock()
	ferney := w.agent()
	voltaire := letter("Voltaire", "Hello.")
	voltaire.Agent = uuid.New()
	w.write(voltaire)
	w.until("the other awake", func() bool { a, _ := w.find(voltaire.Agent); return a.Awake })
	w.rested()
	other, _ := w.find(voltaire.Agent)

	for _, room := range []uuid.UUID{ferney.Conversation, other.Conversation} {
		if err := w.agents.Say(t.Context(), agents.Said{Conversation: room, ID: uuid.New(), Text: "Are you there?"}); err != nil {
			t.Fatal(err)
		}
	}
	w.until("one thinks and the other has failed", func() bool {
		w.clock.Advance(time.Second)
		a, _ := w.find(voltaire.Agent)
		select {
		case <-thinks:
			return a.Problem != nil
		default:
			return false
		}
	})
	if a, _ := w.find(ferney.ID); a.Problem != nil || w.runner.WorkingSince(a.Member).IsZero() {
		t.Errorf("the one that thinks: %+v", a)
	}
	// Nor does the one that thinks keep the other from going on.
	if err := w.agents.TryAgain(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.until("the other has spoken", func() bool { a, _ := w.find(voltaire.Agent); return a.Unread == 1 && a.Problem == nil })
	if w.runner.WorkingSince(ferney.Member).IsZero() {
		t.Error("the first no longer thinks")
	}
	close(thought)
	w.rested()
	if a, _ := w.find(ferney.ID); a.Unread != 1 || a.Problem != nil {
		t.Errorf("the first: %+v", a)
	}
}

// nothingLeft checks that there is no agent, nor anything of one.
func (w *world) nothingLeft() {
	w.t.Helper()
	for _, table := range []string{"agents", "conversations", "members", "events", "deliveries", "pending_wakes", "contexts", "timeline", "context_items"} {
		var n int
		if err := w.pool.QueryRow(w.t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil || n != 0 {
			w.t.Errorf("%d left in %s, %v", n, table, err)
		}
	}
	w.until("the runner forgot it", func() bool { return w.runner.Failures() == 0 })
}

func TestALetterIsTakenBack(t *testing.T) {
	asked, answer := make(chan struct{}), make(chan struct{})
	w := newWorld(t, func(ctx context.Context, req llm.Request) (llm.Result, error) {
		close(asked)
		<-answer
		return fails(llm.KindLimit)(ctx, req)
	})
	w.write(letter("Ferney", "Hello."))
	<-asked
	if err := w.agents.Withdraw(t.Context(), w.first); !errors.Is(err, agents.ErrExists) {
		t.Errorf("while it is read: %v", err)
	}
	close(answer)
	w.until("a problem", func() bool { return w.agent().Problem != nil })
	for range 2 {
		if err := w.agents.Withdraw(t.Context(), w.first); err != nil {
			t.Fatal(err)
		}
	}
	w.nothingLeft()
	var name string
	if err := w.pool.QueryRow(t.Context(), "SELECT name FROM persons").Scan(&name); err != nil || name != "Kim" {
		t.Errorf("the user is %q, %v", name, err)
	}
}

// A letter comes back while its wake is still coming to its end. Sent again
// and taken back in that moment, it is one or the other, and never read once
// too often.
func TestTakingBackRacesWithTheWake(t *testing.T) {
	w := newWorld(t)
	var read atomic.Int32
	w.others = map[string]reply{"Ferney": func(ctx context.Context, req llm.Request) (llm.Result, error) {
		read.Add(1)
		return fails(llm.KindLimit)(ctx, req)
	}}
	// Something always happens, so the runner looks at any moment for whom to
	// wake.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			w.bell.Ring()
		}
	}()
	const rounds = 30
	for range rounds {
		w.write(letter("Ferney", "Hello."))
		back := func() bool { a, ok := w.find(w.first); return !ok || a.Problem != nil }
		w.until("it comes back", back)
		var both sync.WaitGroup
		both.Go(func() {
			if err := w.agents.Withdraw(t.Context(), w.first); err != nil && !errors.Is(err, agents.ErrExists) {
				t.Error(err)
			}
		})
		both.Go(func() {
			f := letter("Ferney", "Hello again.")
			f.Agent, f.Language = w.first, "en"
			if err := w.agents.Write(t.Context(), f); err != nil {
				t.Error(err)
			}
		})
		both.Wait()
		w.until("it comes back again", back)
		if err := w.agents.Withdraw(t.Context(), w.first); err != nil {
			t.Fatal(err)
		}
		w.nothingLeft()
	}
	if n := read.Load(); n != 2*rounds {
		t.Errorf("%d letters were read %d times", 2*rounds, n)
	}
}

// Nothing takes an agent away while it is awake. Should that happen all the
// same, its wake ends and leaves nothing behind.
func TestAWakeWhoseAgentIsGoneEndsQuietly(t *testing.T) {
	t.Parallel()
	for name, then := range map[string]reply{"answered": calls(say("Hello?")), "refused": fails(llm.KindLimit)} {
		t.Run(name, func(t *testing.T) {
			asked, answer := make(chan struct{}), make(chan struct{})
			w := newWorld(t, func(ctx context.Context, req llm.Request) (llm.Result, error) {
				close(asked)
				<-answer
				return then(ctx, req)
			})
			w.write(letter("Ferney", "Hello."))
			<-asked
			a := w.agent()
			if err := dbq.New(w.pool).SetProblem(t.Context(), dbq.SetProblemParams{MemberID: a.Member, Problem: []byte(`{}`)}); err != nil {
				t.Fatal(err)
			}
			if err := w.agents.Withdraw(t.Context(), a.ID); err != nil {
				t.Fatal(err)
			}
			close(answer)
			w.until("it ends", func() bool { return w.runner.WorkingSince(a.Member).IsZero() })
			w.nothingLeft()
		})
	}
}
