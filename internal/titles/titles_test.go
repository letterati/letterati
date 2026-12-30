package titles_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/calls"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/jobs"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/testpg"
	"github.com/letterati/letterati/internal/titles"
)

var (
	start         = time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	first, second = llm.Target{Provider: llm.ProviderOpenAI, Model: "m-1"}, llm.Target{Provider: llm.ProviderAnthropic, Model: "m-2"}
)

// world has one agent, a runner and a model that answers what the test says.
type world struct {
	t     *testing.T
	pool  *pgxpool.Pool
	clock *clock.Fake
	bell  *bell.Bell
	rooms *rooms.Store
	ada   uuid.UUID

	mu     sync.Mutex
	answer func(t llm.Target) (string, error)
	asked  []string // the models, in their order
	said   []string // what each was given
	whose  []uuid.UUID
}

func newWorld(t *testing.T) *world {
	t.Helper()
	t.Parallel()
	w := &world{t: t, pool: testpg.Pool(t), clock: clock.NewFake(start), bell: &bell.Bell{}, ada: uuid.New()}
	w.rooms = rooms.New(w.pool, w.clock, w.bell)
	w.rooms.Title = titles.Queue
	w.answers(func(llm.Target) (string, error) { return "Trip to Lisbon", nil })
	_, err := dbq.New(w.pool).EnsureInstallation(t.Context(), start)
	w.must(err)
	w.must(agents.New(w.pool, w.clock, w.bell).Write(t.Context(), agents.First{Agent: w.ada, Letter: events.Letter{To: "Ada", Text: "Hello.", Sign: "Kim"}, About: "It is Ada.", Language: "en", TZ: "UTC"}))
	w.exec("UPDATE agents SET awake_at = $1", start)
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

func (w *world) count(sql string) (n int) {
	w.t.Helper()
	w.must(w.pool.QueryRow(w.t.Context(), sql).Scan(&n))
	return n
}

func (w *world) answers(f func(t llm.Target) (string, error)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.answer = f
}

// Generate is the model.
func (w *world) Generate(_ context.Context, t llm.Target, req llm.Request) (llm.Result, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.asked = append(w.asked, t.Model)
	for _, m := range req.Messages {
		w.said = append(w.said, m.Text)
	}
	text, err := w.answer(t)
	return llm.Result{Text: text}, err
}

func (w *world) models() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.asked)
}

// run has a core run until the test or the returned function ends it.
func (w *world) run() (stop func()) {
	ctx, cancel := context.WithCancel(w.t.Context())
	r := jobs.New(jobs.Options{
		Pool: w.pool, Clock: w.clock, Log: slog.New(slog.DiscardHandler), Bell: w.bell, Model: w, Outages: models.NewOutages(w.clock), Kinds: []jobs.Kind{titles.Kind},
		Line: func(_ context.Context, agent uuid.UUID, usage string) ([]llm.Target, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.whose = append(w.whose, agent)
			if usage != models.Background {
				return nil, errors.New("not the list for this")
			}
			return []llm.Target{first, second}, nil
		},
	})
	var on sync.WaitGroup
	on.Go(func() { r.Run(ctx) })
	stop = func() { cancel(); on.Wait() }
	w.t.Cleanup(stop)
	return stop
}

func (w *world) open(text string) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	w.must(w.rooms.Open(w.t.Context(), rooms.Opening{ID: id, With: []uuid.UUID{w.ada}, Text: text, TZ: "UTC"}))
	return id
}

func (w *world) topic(room uuid.UUID) (topic string) {
	w.t.Helper()
	w.must(w.pool.QueryRow(w.t.Context(), "SELECT topic FROM conversations WHERE id = $1", room).Scan(&topic))
	return topic
}

// until waits for what the runner does in its own time.
func (w *world) until(what string, is func() bool) {
	w.t.Helper()
	for range 500 {
		if is() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	w.t.Fatalf("never: %s", what)
}

func (w *world) done() bool { return w.count("SELECT count(*) FROM background_jobs") == 0 }

// A room begins at once by how its message begins, and has its title once a model has made
// one, though the core was away in between. The call is written down as the agent's.
func TestARoomGetsATitle(t *testing.T) {
	w := newWorld(t)
	room := w.open("Three days in Lisbon, please.")
	if got := w.topic(room); got != "Three days in Lisbon, please." {
		t.Errorf("until then it is called %q", got)
	}
	w.run()
	w.until("the title", w.done)
	if got := w.topic(room); got != "Trip to Lisbon" {
		t.Errorf("called %q", got)
	}
	if len(w.said) != 1 || !strings.Contains(w.said[0], "Three days in Lisbon, please.") || !slices.Equal(w.whose, []uuid.UUID{w.ada}) {
		t.Errorf("asked %q by the models of %v", w.said, w.whose)
	}
	if n := w.count("SELECT count(*) FROM model_calls WHERE purpose = 'title' AND agent_id IS NOT NULL AND result = '" + calls.OK + "'"); n != 1 {
		t.Errorf("%d calls written down", n)
	}
	if n := w.count("SELECT count(*) FROM events WHERE kind = 'renamed'"); n != 0 {
		t.Errorf("the title was told as something that happened: %d", n)
	}
}

// What the user calls a room is never lost to a title, whether they did it before a model was
// asked or while it was thinking.
func TestTheNameOfTheUserStays(t *testing.T) {
	w := newWorld(t)
	before, during := w.open("Something about books."), w.open("Something about films.")
	w.must(w.rooms.Rename(t.Context(), before, "Books"))
	w.answers(func(llm.Target) (string, error) {
		return "Films to see", w.rooms.Rename(context.WithoutCancel(t.Context()), during, "Films")
	})
	w.run()
	w.until("both are over", w.done)
	if a, b := w.topic(before), w.topic(during); a != "Books" || b != "Films" {
		t.Errorf("called %q and %q", a, b)
	}
	if got := w.models(); len(got) != 1 {
		t.Errorf("asked %v, and only one of them had no name yet", got)
	}
}

// When a model cannot be asked the next one is; when none can, they are asked again later and
// not all the time; and in the end the room keeps how it began.
func TestModelsThatCannotBeAsked(t *testing.T) {
	w := newWorld(t)
	down := func(llm.Target) (string, error) { return "", &llm.Error{Kind: llm.KindUnavailable} }
	w.answers(func(t llm.Target) (string, error) {
		if t == first {
			return down(t)
		}
		return "By the second", nil
	})
	stop := w.run()
	room := w.open("What is there to do?")
	w.until("the second is asked", w.done)
	if got := w.topic(room); got != "By the second" || !slices.Equal(w.models(), []string{"m-1", "m-2"}) {
		t.Errorf("called %q by %v", got, w.models())
	}
	stop()

	w.answers(down)
	w.asked = nil
	w.run()
	room = w.open("And what tomorrow?")
	tries := func(n int) func() bool {
		return func() bool { return w.count("SELECT COALESCE(max(tries), 0) FROM background_jobs") == n }
	}
	w.until("it is put off", tries(1))
	time.Sleep(50 * time.Millisecond)
	if got := w.models(); len(got) != 2 {
		t.Errorf("asked %v without a pause", got)
	}
	w.until("it is tried again", func() bool { w.clock.Advance(10 * time.Second); return tries(2)() })
	w.until("it is given up", func() bool { w.clock.Advance(time.Minute); return w.done() })
	if got := w.topic(room); got != "And what tomorrow?" {
		t.Errorf("called %q", got)
	}
	if n := len(w.models()); n > 20 {
		t.Errorf("asked %d times within the hour", n)
	}
}

// What is no title is not taken for one, and not asked for again.
func TestAnswersThatAreNoTitle(t *testing.T) {
	w := newWorld(t)
	w.answers(func(llm.Target) (string, error) { return strings.Repeat("Of course, I can help with that! ", 5), nil })
	w.run()
	room := w.open("Help me.")
	w.until("it is over", w.done)
	if got := w.topic(room); got != "Help me." || len(w.models()) != 1 {
		t.Errorf("called %q after %v", got, w.models())
	}
	w.answers(func(llm.Target) (string, error) { return "\n「搬家清单」\n", nil })
	room = w.open("帮我列一下搬家要做的事")
	w.until("it is over", w.done)
	if got := w.topic(room); got != "搬家清单" {
		t.Errorf("called %q", got)
	}
}

// A room with nobody but a coding agent is nobody's, so the default models give it a title.
func TestTheRoomOfACodingAgent(t *testing.T) {
	w := newWorld(t)
	room, coding, machine := uuid.New(), uuid.New(), uuid.New()
	w.exec("INSERT INTO spaces (id, name, kind, config, private_key, created_at) VALUES ($1, 'Laptop', 'ssh', '{}', '', $2)", machine, start)
	at := rooms.Place{Space: machine, Directory: "/"}
	bring := rooms.Coming{ID: coding, Place: at, Make: func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), `INSERT INTO coding_agents (id, vendor, space_id, space_name, directory, model, effort, permission, language, created_at)
			VALUES ($1, 'codex', $2, 'Laptop', '/', '', '', 'config', 'en', $3)`, coding, machine, start)
		return err
	}}
	w.must(w.rooms.OpenCoding(t.Context(), rooms.Opening{ID: room, Text: "Fix the tests.", TZ: "UTC"}, bring))
	w.run()
	w.until("the title", w.done)
	if got := w.topic(room); got != "Trip to Lisbon" || !slices.Equal(w.whose, []uuid.UUID{uuid.Nil}) {
		t.Errorf("called %q by the models of %v", got, w.whose)
	}
	if n := w.count("SELECT count(*) FROM model_calls WHERE agent_id IS NULL AND result = 'ok'"); n != 1 {
		t.Errorf("%d calls written down", n)
	}
}

// Nothing is spent for an agent that the user has paused.
func TestADormantAgentWaits(t *testing.T) {
	w := newWorld(t)
	room := w.open("Something for later.")
	w.exec("UPDATE agents SET dormant_since = $1", start)
	w.run()
	time.Sleep(200 * time.Millisecond)
	if got := w.models(); len(got) != 0 {
		t.Errorf("asked %v", got)
	}
	w.exec("UPDATE agents SET dormant_since = NULL")
	w.bell.Ring()
	w.until("it goes on", w.done)
	if got := w.topic(room); got != "Trip to Lisbon" {
		t.Errorf("called %q", got)
	}
}
