package wake_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/codingagent/codingtest"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/notices"
	"github.com/letterati/letterati/internal/presence"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/push"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/skills"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/testpg"
	"github.com/letterati/letterati/internal/tests3"
	"github.com/letterati/letterati/internal/vault"
	"github.com/letterati/letterati/internal/voices"
	"github.com/letterati/letterati/internal/wake"
)

var start = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

// reply is one answer of the scripted model.
type reply func(ctx context.Context, req llm.Request) (llm.Result, error)

func calls(cs ...llm.ToolCall) reply {
	return func(context.Context, llm.Request) (llm.Result, error) { return llm.Result{ToolCalls: cs}, nil }
}

func say(text string) llm.ToolCall {
	args, _ := json.Marshal(map[string]string{"text": text})
	return llm.ToolCall{ID: "say-" + text, Name: "say", Args: args}
}

func color(hue string) llm.ToolCall {
	return llm.ToolCall{ID: "color-" + hue, Name: "change_self", Args: json.RawMessage(`{"hue":` + hue + `}`)}
}

func fails(kind llm.ErrorKind) reply {
	return func(context.Context, llm.Request) (llm.Result, error) {
		return llm.Result{}, &llm.Error{Kind: kind, Provider: "openai", Err: errors.New("as the provider says")}
	}
}

var rests = calls()

type world struct {
	t      *testing.T
	pool   *pgxpool.Pool
	clock  *clock.Fake
	bell   *bell.Bell
	agents *agents.Store
	runner *wake.Runner
	stop   func()
	// spaces are the core's; nil when it has none.
	spaces func() *space.Manager
	// coding looks after the coding agents there.
	coding *codingagent.Host
	// files is the test's own way to them, storage where the core looks, and
	// blind what the model is said to be.
	files   *files.Store
	bucket  tests3.Bucket
	storage string
	blind   bool
	// im carries what is said to messaging platforms; nil without any.
	im       *im.Service
	pages    *presence.Service
	adapters map[string]im.Adapter
	secrets  *vault.Vault
	// speaks says that agents may have voices, and notifies that browsers may show
	// notifications; both take secrets.
	speaks, notifies bool
	// first is whom a letter is to that names nobody.
	first uuid.UUID

	// core is the core's own connection to the database; nil when it is pool.
	core *pgxpool.Pool
	// long and keep are when a context is too long, and what the next keeps.
	long, keep int

	mu     sync.Mutex
	script []reply
	asked  []llm.Request
	target llm.Target
	// behind are asked after target, and outages what is known of all of them; nil
	// for what the runner itself knows.
	behind  []llm.Target
	outages *models.Outages
	// outside are asked in private chats, if there are any, and target otherwise.
	outside []llm.Target
	// searchers are the models that search the web, if there are any.
	searchers []llm.Target
	// others are what the model does as the agents that have a target of
	// their own, by its model.
	others map[string]reply
}

func (w *world) Generate(ctx context.Context, t llm.Target, req llm.Request) (llm.Result, error) {
	req = untagged(w.t, req)
	w.mu.Lock()
	if other := w.others[t.Model]; other != nil {
		w.mu.Unlock()
		return other(ctx, req)
	}
	w.asked = append(w.asked, req)
	if len(w.script) == 0 {
		w.mu.Unlock()
		w.t.Error("the model was asked once too often")
		return llm.Result{}, &llm.Error{Kind: llm.KindBadRequest}
	}
	next := w.script[0]
	w.script = w.script[1:]
	w.mu.Unlock()
	return next(ctx, req)
}

// untagged is a request without the tags around what Letterati did not write, which only
// TestTags of internal/prompt is about. Here they have to be those that the agent was told of.
func untagged(t *testing.T, req llm.Request) llm.Request {
	mark := prompt.NonceIn(req.System)
	if mark == "" {
		return req // a question to the web, which is no agent's
	}
	req.Messages = slices.Clone(req.Messages)
	for i, m := range req.Messages {
		if req.Messages[i].Text = bare(t, mark, m.Text); m.Result != nil {
			r := *m.Result
			r.Text = bare(t, mark, r.Text)
			req.Messages[i].Result = &r
		}
	}
	return req
}

func bare(t *testing.T, mark, text string) string {
	pair := regexp.MustCompile(`(?s)^(\{[^\n]*\n)?<(message|file|output|result)-` + mark + `>\n(.*)\n</(message|file|output|result)-` + mark + `>$`)
	text = pair.ReplaceAllString(text, "$1$3")
	if strings.Contains(text, "-"+mark+">") {
		t.Errorf("tags that no pair makes: %s", text)
	}
	return text
}

func newWorld(t *testing.T, script ...reply) *world {
	t.Helper()
	t.Parallel()
	return worldIn(t, testpg.Pool(t), &bell.Bell{}, nil, script...)
}

// worldIn is a world in a database, with Spaces unless they are nil.
func worldIn(t *testing.T, pool *pgxpool.Pool, ring *bell.Bell, spaces func() *space.Manager, script ...reply) *world {
	t.Helper()
	w := &world{t: t, pool: pool, clock: clock.NewFake(start), bell: ring, spaces: spaces, first: uuid.New(), script: script, target: llm.Target{Provider: "openai", Model: "m"}}
	if _, err := dbq.New(w.pool).EnsureInstallation(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	w.agents = agents.New(w.pool, w.clock, w.bell)
	w.files, w.bucket = tests3.Files(t, pool, w.clock, 1<<20)
	w.storage = w.bucket.URL
	w.run()
	return w
}

// run starts a core; the one before it has to be stopped.
func (w *world) run() {
	ctx, cancel := context.WithCancel(context.Background())
	pool := w.pool
	if w.core != nil {
		pool = w.core
	}
	log := slog.New(slog.DiscardHandler)
	kept, err := files.New(files.Options{Pool: pool, Clock: w.clock, Log: log, URL: w.storage, Max: w.files.Max})
	if err != nil {
		w.t.Fatal(err)
	}
	var tools *spacetools.Tools
	var ways *skills.Store
	w.coding = nil
	if w.spaces != nil {
		w.coding = codingagent.New(codingagent.Options{
			Pool: pool, Clock: w.clock, Log: log, Bell: w.bell, Spaces: w.spaces(), Rooms: rooms.New(pool, w.clock, w.bell), Files: kept, Drivers: codingtest.Vendors,
		})
		tools = spacetools.New(spacetools.Options{Pool: pool, Clock: w.clock, Log: log, Bell: w.bell, Spaces: w.spaces(), Files: kept})
		ways = skills.New(skills.Options{Pool: pool, Clock: w.clock, Log: log, Files: kept, Machine: func(agent uuid.UUID) skills.Machine { return w.spaces().As(agent).Quietly() }})
	}
	w.im, w.pages = nil, presence.New(presence.Options{Pool: pool, Clock: w.clock, Log: log, Bell: w.bell})
	if w.adapters != nil {
		w.im = im.New(im.Options{Pool: pool, Vault: w.secrets, Clock: w.clock, Log: log, Bell: w.bell, Files: kept, Presence: w.pages, Adapters: w.adapters})
	}
	var aloud *voices.Service
	if w.speaks {
		aloud = voices.New(voices.Options{Pool: pool, Clock: w.clock, Log: log, Models: models.New(pool, w.secrets, w.clock, log), Files: kept})
	}
	var tells *push.Service
	if w.notifies {
		if tells, err = push.New(ctx, push.Options{Pool: pool, Vault: w.secrets, Clock: w.clock, Log: log, Bell: w.bell, Presence: w.pages, Origin: "https://letterati.example"}); err != nil {
			w.t.Fatal(err)
		}
	}
	w.runner = wake.New(wake.Options{
		Voices:  aloud,
		Push:    tells,
		Notices: notices.New(pool, w.clock, log, w.bell),
		Pool:    pool, Clock: w.clock, Log: log, Spaces: tools, Skills: ways, Coding: w.coding, IM: w.im, Presence: w.pages, Bell: w.bell, Agents: w.agents, Model: w, MaxContext: w.long, Keep: w.keep, Files: kept,
		Outages: w.outages,
		Searchers: func(context.Context, uuid.UUID) ([]llm.Target, bool, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if len(w.searchers) == 0 && w.target.Searches() && len(w.behind) > 0 {
				return []llm.Target{w.target}, false, nil
			}
			return w.searchers, true, nil
		},
		Sees: func(context.Context, llm.Target) bool { return !w.blind },
		Line: func(ctx context.Context, agent uuid.UUID, usage string) ([]llm.Target, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if usage == models.Outside && len(w.outside) > 0 {
				return w.outside, nil
			}
			list, err := w.agents.List(ctx)
			for _, a := range list {
				if a.ID == agent && w.others[a.Name] != nil {
					return []llm.Target{{Provider: "openai", Model: a.Name}}, nil
				}
			}
			if w.target.Provider == "" {
				return nil, err
			}
			return append([]llm.Target{w.target}, w.behind...), err
		},
	})
	var running sync.WaitGroup
	running.Go(func() { w.runner.Run(ctx) })
	if service := w.im; service != nil {
		running.Go(func() { service.Run(ctx) })
	}
	if tools != nil {
		running.Go(func() { tools.Run(ctx) })
		coding := w.coding
		running.Go(func() { coding.Run(ctx) })
	}
	w.stop = sync.OnceFunc(func() { cancel(); running.Wait() })
	w.t.Cleanup(func() { w.stop() })
}

func (w *world) write(f agents.First) {
	w.t.Helper()
	if f.Language == "" {
		f.Language = "en"
	}
	if f.Agent == uuid.Nil {
		f.Agent = w.first
	}
	if err := w.agents.Write(w.t.Context(), f); err != nil {
		w.t.Fatal(err)
	}
}

func letter(to, text string) agents.First {
	return agents.First{Letter: events.Letter{To: to, Text: text, Sign: "Kim"}, TZ: "Asia/Shanghai"}
}

// until waits for what is to come true.
func (w *world) until(what string, true func() bool) {
	w.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !true(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			w.t.Fatalf("never: %s", what)
		}
	}
}

func (w *world) agent() agents.Agent {
	w.t.Helper()
	list, err := w.agents.List(w.t.Context())
	if err != nil || len(list) != 1 {
		w.t.Fatalf("agents %+v %v", list, err)
	}
	return list[0]
}

// rested waits until nobody has to wake.
func (w *world) rested() {
	w.t.Helper()
	w.until("rest", func() bool {
		rows, err := dbq.New(w.pool).ListWakes(context.Background())
		return err == nil && len(rows) == 0
	})
}

func (w *world) said() string {
	w.t.Helper()
	list, err := events.After(w.t.Context(), w.pool, 0, 1000)
	if err != nil {
		w.t.Fatal(err)
	}
	var out []string
	for _, e := range list {
		if e.Kind != events.KindMessage || e.Author != w.agent().ID {
			continue
		}
		var m events.Message
		if err := e.Decode(&m); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, m.Text)
	}
	return strings.Join(out, "|")
}

// message is what the user says next.
func (w *world) message(text string) {
	w.t.Helper()
	if err := w.agents.Say(w.t.Context(), agents.Said{Conversation: w.agent().Conversation, ID: uuid.New(), Text: text, TZ: "Asia/Shanghai"}); err != nil {
		w.t.Fatal(err)
	}
}

// last is what a request shows last, but for the note that says what time it
// is.
func last(req llm.Request) string {
	m := req.Messages[req.History-1]
	if m.Result != nil {
		return unnumbered(m.Result.Text)
	}
	return unnumbered(m.Text)
}

var numbers = regexp.MustCompile(`(?m)^(\s*\[)message_\d+, |(?:It is|These are) message_\d+(?:, message_\d+)*\. |"message":"message_\d+",`)

// unnumbered is a text without the numbers of the messages in it, which depend on all
// that a test did before. TestAReplyOfAnAgent is about them.
func unnumbered(text string) string { return numbers.ReplaceAllString(text, "$1") }

func TestALetterWakesAnAgent(t *testing.T) {
	w := newWorld(t, calls(color("250"), say("Good morning.")), rests)
	w.write(letter(" Ferney ", "Hello there."))
	w.rested()
	a := w.agent()
	if a.Name != "Ferney" || !a.Awake || a.Hue == nil || *a.Hue != 250 || a.Problem != nil {
		t.Errorf("agent %+v", a)
	}
	if got := w.said(); got != "Good morning." {
		t.Errorf("said %q", got)
	}
	first := w.asked[0]
	if !strings.HasPrefix(first.System, "You are Ferney.") || !strings.Contains(first.Messages[0].Text, `{"time":"2026-12-23 Wed 17:00","message":"message_1","from":"Kim","letter":true}`) ||
		!strings.Contains(first.Messages[0].Text, "Hello there.") || !strings.Contains(last(first), "first time") {
		t.Errorf("asked %+v", first.Messages)
	}
	// What time it is comes with something new. Behind the result of its own
	// words an agent would answer it.
	if end := first.Messages[len(first.Messages)-1]; end.Role != llm.RoleDeveloper || !strings.Contains(end.Text, "17:00") {
		t.Errorf("the letter ends with %+v", end)
	}
	if end := w.asked[1].Messages[len(w.asked[1].Messages)-1]; end.Role != llm.RoleTool || !strings.HasPrefix(end.Result.Text, `{"ok":true,`) {
		t.Errorf("its own words end with %+v", end)
	}
	if err := w.agents.Write(t.Context(), agents.First{Agent: a.ID, Letter: events.Letter{To: "Another", Text: "Hello."}, Language: "en"}); !errors.Is(err, agents.ErrExists) {
		t.Errorf("a second letter to it: %v", err)
	}
}

// Some models say the same once more, in the same step or after the result.
func TestTheSameMessageIsSaidOnce(t *testing.T) {
	w := newWorld(t, calls(say("Hello."), say("Hello. ")), rests, calls(say("Hello.")), calls(say("Hello.")), rests)
	w.write(letter("Ferney", "The letter."))
	w.answered(2)
	if got := w.count("SELECT count(*) FROM timeline WHERE kind = 'said'"); got != 1 {
		t.Errorf("said %d times", got)
	}
	if got := last(w.asked[1]); !strings.HasPrefix(got, `{"error":"already_said"}`) {
		t.Errorf("told %q", got)
	}
	w.message("Say hello again.") // now it is an answer
	w.answered(5)
	if got := w.count("SELECT count(*) FROM timeline WHERE kind = 'said'"); got != 2 {
		t.Errorf("said %d times in all", got)
	}
	if got := last(w.asked[4]); !strings.HasPrefix(got, `{"error":"already_said"}`) {
		t.Errorf("told %q then", got)
	}
}

func TestALetterNobodyCouldReadIsWrittenAgain(t *testing.T) {
	w := newWorld(t, fails(llm.KindLimit), calls(say("Hello.")), rests)
	w.write(letter("Ferney", "The first try."))
	w.until("a problem", func() bool { return w.agent().Problem != nil })
	if a := w.agent(); a.Awake || *a.Problem != (agents.Problem{Kind: llm.KindLimit, Provider: "openai", Detail: "as the provider says"}) {
		t.Errorf("agent %+v %+v", a, a.Problem)
	}
	w.rested() // it does not try again on its own
	before := w.agent()
	w.write(letter("Voltaire", "The second try."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()
	if a := w.agent(); a.ID != before.ID || a.Name != "Voltaire" || a.Problem != nil || w.said() != "Hello." {
		t.Errorf("agent %+v said %q", a, w.said())
	}
	if all := fmt.Sprintf("%+v", w.asked[1].Messages); strings.Contains(all, "first try") || strings.Count(all, "second try") != 1 {
		t.Errorf("asked %s", all)
	}
}

func TestWithoutAModelTheLetterComesBack(t *testing.T) {
	w := newWorld(t)
	w.target = llm.Target{}
	w.write(letter("Ferney", "Hello."))
	w.until("a problem", func() bool { return w.agent().Problem != nil })
	if p := w.agent().Problem; p.Kind != llm.KindNotConnected {
		t.Errorf("problem %+v", p)
	}
}

func TestAnAwakeAgentTriesAgainLater(t *testing.T) {
	w := newWorld(t, rests, fails(llm.KindRateLimited), fails(llm.KindRateLimited), calls(say("Here.")), rests)
	w.write(letter("Ferney", "Hello."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()
	w.message("Are you there?")
	tried := func(n int) func() bool {
		return func() bool {
			w.mu.Lock()
			defer w.mu.Unlock()
			return len(w.asked) >= n
		}
	}
	// It waits until the user has been quiet for a moment.
	time.Sleep(20 * time.Millisecond)
	if tried(2)() {
		t.Error("it did not wait")
	}
	for i, wait := range []time.Duration{3 * time.Second, time.Minute, 2 * time.Minute} {
		w.until(fmt.Sprintf("try %d", i+1), func() bool { w.clock.Advance(wait / 50); return tried(i + 2)() })
	}
	w.rested()
	if got := w.said(); got != "Here." || w.agent().Problem != nil {
		t.Errorf("said %q, problem %+v", got, w.agent().Problem)
	}
}

// The provider is disconnected between two steps, and another is connected.
func TestAProviderGoesAwayWhileItIsUsed(t *testing.T) {
	var w *world
	leaves := func(ctx context.Context, req llm.Request) (llm.Result, error) {
		w.mu.Lock()
		w.target = llm.Target{}
		w.mu.Unlock()
		return calls(say("One moment."))(ctx, req)
	}
	w = newWorld(t, rests, leaves, rests)
	w.write(letter("Ferney", "Hello."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()
	w.message("Are you there?")
	w.until("a problem", func() bool { w.clock.Advance(time.Second / 10); return w.agent().Problem != nil })
	if p := w.agent().Problem; p.Kind != llm.KindNotConnected || w.said() != "One moment." {
		t.Errorf("problem %+v, said %q", p, w.said())
	}
	w.mu.Lock()
	w.target = llm.Target{Provider: "compatible:1", Model: "m"}
	w.mu.Unlock()
	if err := w.agents.TryAgain(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.until("no problem", func() bool { return w.agent().Problem == nil })
	w.rested()
	if got := w.said(); got != "One moment." {
		t.Errorf("said %q", got)
	}
}

func TestItTriesAgainAtOnceWhenAsked(t *testing.T) {
	w := newWorld(t, rests, fails(llm.KindLimit), calls(say("Here.")), rests)
	w.write(letter("Ferney", "Hello."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()
	if err := w.agents.TryAgain(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.message("Are you there?")
	w.until("a problem", func() bool { w.clock.Advance(time.Second / 10); return w.agent().Problem != nil })
	if err := w.agents.TryAgain(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.rested() // though no time passes
	if got := w.said(); got != "Here." || w.agent().Problem != nil {
		t.Errorf("said %q, problem %+v", got, w.agent().Problem)
	}
}

func TestSayingSomething(t *testing.T) {
	w := newWorld(t, fails(llm.KindLimit), rests, rests)
	w.write(letter("Ferney", "Hello."))
	w.until("a problem", func() bool { return w.agent().Problem != nil })
	said := agents.Said{Conversation: w.agent().Conversation, ID: uuid.New(), Text: " Morning. ", TZ: "nowhere"}
	if err := w.agents.Say(t.Context(), said); !errors.Is(err, agents.ErrNobody) {
		t.Errorf("to one that sleeps: %v", err)
	}
	w.write(letter("Ferney", "Hello."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()
	for range 2 { // the page did not hear that it arrived
		if err := w.agents.Say(t.Context(), said); err != nil {
			t.Fatal(err)
		}
	}
	w.until("heard", func() bool {
		w.clock.Advance(time.Second)
		w.mu.Lock()
		defer w.mu.Unlock()
		return len(w.asked) == 3
	})
	if got := fmt.Sprintf("%+v", w.asked[2].Messages); strings.Count(got, "\"from\":\"Kim\"}\nMorning.") != 1 {
		t.Errorf("asked %s", got)
	}
	for _, bad := range []agents.Said{{Conversation: said.Conversation, Text: " \x00 "}, {Conversation: said.Conversation, Text: strings.Repeat("x", 50_001)}} {
		if err := w.agents.Say(t.Context(), bad); !errors.Is(err, agents.ErrInvalid) {
			t.Errorf("%.10q: %v", bad.Text, err)
		}
	}
	if err := w.agents.Say(t.Context(), agents.Said{Conversation: uuid.New(), Text: "Hello?"}); !errors.Is(err, agents.ErrNobody) {
		t.Errorf("nowhere: %v", err)
	}
}

// Some models say the same again and again, or nothing, or put one emoji after the other on
// a message, and each time costs money. After the third in a row the wake is over; whatever
// else is done or comes counts anew. An emoji stays the only one of a wake on its message,
// and none gets on an agent's own.
func TestSayingAgainAndAgain(t *testing.T) {
	w := newWorld(t, rests)
	w.write(letter("Ferney", "Hello."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()
	asked := func() int {
		w.mu.Lock()
		defer w.mu.Unlock()
		return len(w.asked)
	}
	several := func(texts ...string) llm.ToolCall { return call("say", map[string]any{"text": texts}) }
	work := func(id string) llm.ToolCall { c := note(nil, "- "+id); c.ID = id; return c }
	late := func(ctx context.Context, req llm.Request) (llm.Result, error) {
		w.message("One more thing.") // while it is about to say its second
		return calls(say("b"))(ctx, req)
	}
	var first int64
	if err := w.pool.QueryRow(t.Context(), "SELECT id FROM events WHERE kind = 'letter'").Scan(&first); err != nil {
		t.Fatal(err)
	}
	on := func(message int64, emoji string) llm.ToolCall {
		c := call("react", map[string]any{"message": message, "emoji": emoji})
		c.ID = fmt.Sprint(message, emoji)
		return c
	}
	own := func(ctx context.Context, _ llm.Request) (llm.Result, error) {
		var id int64
		err := w.pool.QueryRow(ctx, "SELECT max(id) FROM events WHERE kind = 'message' AND payload->>'text' = 'b'").Scan(&id)
		return llm.Result{ToolCalls: []llm.ToolCall{on(id, "👍")}}, err
	}
	for _, one := range []struct {
		what   string
		script []reply
		said   string
		asked  int
	}{
		{"in other words", []reply{calls(say("a")), calls(say("b")), calls(say("c")), calls(say("d"))}, "a|b|c", 3},
		{"several messages at once are one", []reply{calls(several("a", "b", "c")), calls(several("d", "e")), rests}, "a|b|c|d|e", 3},
		{"without a word", []reply{calls(say("a")), calls(say(" ")), calls(say("b"))}, "a", 2},
		{"its words in the wrong place", []reply{calls(call("say", map[string]any{"words": "a"})), calls(say("a")), rests}, "a", 3},
		{"the same words", []reply{calls(say("a")), calls(say("a")), calls(say("a")), calls(say("b"))}, "a", 3},
		{"work between", []reply{calls(say("a")), calls(say("b")), calls(work("one")), calls(say("c")), calls(say("d")), calls(work("two")), calls(say("e")), rests}, "a|b|c|d|e", 8},
		{"work beside", []reply{calls(say("a")), calls(say("b")), calls(say("c"), work("three")), calls(say("d")), rests}, "a|b|c|d", 5},
		{"work alone", []reply{calls(work("4")), calls(work("5")), calls(work("6")), calls(work("7")), calls(say("a")), rests}, "a", 6},
		{"an emoji between", []reply{calls(say("a")), calls(on(first, "👍")), calls(say("b")), calls(say("c"))}, "a|b", 3},
		{"emoji alone", []reply{calls(on(first, "🎉"), on(first, "👍")), own, calls(say("a"))}, "", 2},
		{"something new", []reply{calls(say("a")), late, calls(say("c")), calls(say("d")), calls(say("e")), calls(say("f"))}, "a|c|d|e", 5},
	} {
		w.mu.Lock()
		w.script = one.script
		w.mu.Unlock()
		before, so := w.said(), asked()
		w.message("Go on.")
		w.until(one.what, func() bool { w.clock.Advance(time.Second); return asked() > so })
		w.rested()
		if got := strings.TrimPrefix(strings.TrimPrefix(w.said(), before), "|"); got != one.said || asked()-so != one.asked {
			t.Errorf("%s: said %q in %d steps, want %q in %d", one.what, got, asked()-so, one.said, one.asked)
		}
	}
	// The second wake put another in the place of the first one's, and nothing after that.
	if all, err := events.Reactions(t.Context(), w.pool, first); err != nil || len(all[first]) != 1 || !slices.Equal(all[first][0].Emoji, []string{"🎉"}) || w.count("SELECT count(*) FROM events WHERE kind = 'reaction'") != 2 {
		t.Errorf("there is %+v, %v", all, err)
	}
}

func TestALongConversationIsSummedUp(t *testing.T) {
	writes := func(text string) reply {
		return func(_ context.Context, req llm.Request) (llm.Result, error) {
			if !req.NoTools || len(req.Tools) == 0 || !strings.Contains(last(req), "write the summary directly") {
				t.Errorf("not asked for a summary: %q", last(req))
			}
			return llm.Result{Text: text}, nil
		}
	}
	w := newWorld(t)
	w.stop()
	w.long, w.keep = 1200, 300
	w.script = []reply{
		calls(say("one")), rests, // the letter
		calls(say("two")), rests, // the first message fits
		fails(llm.KindRateLimited),                            // the summary fails, and is asked for again
		writes("Kim likes rain."), calls(say("three")), rests, // the second does not
		writes("Kim likes snow."), calls(say("four")), rests,
		writes(" "), calls(say("five")), rests, // nothing written: it goes on as it was
	}
	w.run()
	long := func(about string) string { return about + strings.Repeat(" and so on and on", 200) }
	w.write(letter("Ferney", "The letter."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()
	for i, about := range []string{"First,", "Second,", "Third,", "Fourth,"} {
		w.message(long(about))
		want := []string{"one|two", "one|two|three", "one|two|three|four", "one|two|three|four|five"}[i]
		w.until(want, func() bool { w.clock.Advance(time.Second); return w.said() == want })
		w.until("rest", func() bool {
			rows, err := dbq.New(w.pool).ListWakes(context.Background())
			return err == nil && len(rows) == 0
		})
	}
	if len(w.script) != 0 {
		t.Fatalf("%d answers left", len(w.script))
	}
	text := func(n int) string {
		var all []string
		for _, m := range w.asked[n].Messages {
			all = append(all, m.Text)
		}
		return strings.Join(all, "\n")
	}
	third := text(6)
	if strings.Contains(third, "The letter.") || strings.Contains(third, "First,") || !strings.Contains(third, "Second,") ||
		!strings.Contains(third, `"event":"summary","from":"you"`) || !strings.Contains(third, "Kim likes rain.") || !strings.Contains(last(w.asked[6]), "The summary is written") {
		t.Errorf("after the first summary: %s", third)
	}
	if strings.Contains(third, "write the summary directly") {
		t.Error("it is asked for the summary again")
	}
	fourth := text(9)
	if rain, snow := strings.Index(fourth, "rain."), strings.Index(fourth, "snow."); rain < 0 || snow < rain ||
		strings.Contains(fourth, "Second,") || !strings.Contains(fourth, "Third,") || strings.Count(fourth, "The summary is written") != 1 {
		t.Errorf("after the second summary: %s", fourth)
	}
	if w.asked[9].CacheKey == w.asked[6].CacheKey {
		t.Error("the context goes on, though it was too long")
	}
	if fifth := text(12); !strings.Contains(fifth, "Third,") || !strings.Contains(fifth, "Fourth,") {
		t.Errorf("without a summary: %s", fifth)
	}
}

// length is how many tokens a request has, by the estimate the core goes by.
func length(req llm.Request) int {
	n, wide := len(req.System), 0
	count := func(s string) {
		for _, r := range s {
			if r > 0x2E80 {
				wide++
			} else {
				n++
			}
		}
	}
	for _, m := range req.Messages {
		count(m.Text)
		if m.Result != nil {
			count(m.Result.Text)
		}
		for _, c := range m.ToolCalls {
			count(string(c.Args))
		}
	}
	for _, t := range req.Tools {
		n += len(t.Name) + len(t.Description) + len(t.Parameters)
	}
	return wide*9/10 + n/4
}

// A model that takes no more than any has to refuses what is longer. An agent goes on with
// it all the same, whatever comes at once.
func TestAConversationWithTheSmallestContext(t *testing.T) {
	w := newWorld(t)
	w.stop()
	w.long, w.keep = 0, 0 // as it is by default
	w.target = llm.Target{Provider: "compatible:1", Model: "small"}
	refused, summed := 0, 0
	w.others = map[string]reply{"small": func(ctx context.Context, req llm.Request) (llm.Result, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		if length(req) > llm.SmallestContext-llm.MaxReply {
			refused++
			return llm.Result{}, &llm.Error{Kind: llm.KindBadRequest, Provider: "compatible:1", Err: errors.New("too long")}
		}
		w.asked = append(w.asked, req)
		var res llm.Result
		switch {
		case req.NoTools:
			summed++
			res.Text = "A summary."
		case req.Messages[req.History-1].Result == nil:
			res, _ = calls(say(fmt.Sprint("Answer ", len(w.asked))))(ctx, req)
		}
		res.Usage.Input = int64(length(req))
		return res, nil
	}}
	w.run()
	w.write(letter("Ferney", "The letter."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()
	says := func(text string) {
		w.t.Helper()
		before := w.said()
		w.message(text)
		w.until("an answer", func() bool { w.clock.Advance(time.Second); return w.said() != before })
		w.until("rest", func() bool {
			rows, err := dbq.New(w.pool).ListWakes(context.Background())
			return err == nil && len(rows) == 0
		})
	}
	for range 12 {
		says(strings.Repeat("长", 10_000)) // 9,000 tokens
	}
	if refused != 0 || summed != 1 {
		t.Errorf("refused %d times, summed up %d times", refused, summed)
	}

	// As much at once as nobody could sum up before.
	w.stop()
	for range 3 {
		w.message("开头。" + strings.Repeat("长", 49_990) + "结尾。")
	}
	w.run()
	says("Thank you.")
	w.mu.Lock()
	defer w.mu.Unlock()
	if refused == 0 || !slices.ContainsFunc(w.asked, func(req llm.Request) bool {
		got := all(req)
		return strings.Contains(got, "开头。") && strings.Contains(got, "结尾。") && strings.Contains(got, "Letterati left something out here")
	}) {
		t.Errorf("refused %d times, and never asked with less", refused)
	}
	if a := w.agent(); a.Problem != nil {
		t.Errorf("%+v", a.Problem)
	}
	w.retold(w.agent(), w.asked)
}

// What is said while the agent is at work is heard before it says anything.
func TestAMessageDuringAWake(t *testing.T) {
	var w *world
	asked, answer := make(chan struct{}), make(chan struct{})
	w = newWorld(t, rests,
		func(context.Context, llm.Request) (llm.Result, error) {
			close(asked)
			<-answer
			return llm.Result{ToolCalls: []llm.ToolCall{say("Hello.")}}, nil
		},
		func(_ context.Context, req llm.Request) (llm.Result, error) {
			if !strings.Contains(last(req), "One more thing") {
				t.Errorf("last heard %q", last(req))
			}
			return llm.Result{ToolCalls: []llm.ToolCall{say("Yes?")}}, nil
		}, rests)
	w.write(letter("Ferney", "Hello."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()
	w.message("How are you?")
	w.until("an answer on its way", func() bool {
		w.clock.Advance(time.Second)
		select {
		case <-asked:
			return true
		default:
			return false
		}
	})
	w.message("One more thing")
	close(answer)
	w.until("it answered both", func() bool { return w.said() == "Yes?" })
	w.until("rest", func() bool {
		w.clock.Advance(time.Second)
		rows, err := dbq.New(w.pool).ListWakes(context.Background())
		return err == nil && len(rows) == 0
	})
}

// Whatever takes many steps is done to its end.
func TestAWakeHasNoLimit(t *testing.T) {
	var script []reply
	for part := range 4 {
		for i := range 20 {
			script = append(script, calls(color(strconv.Itoa(50+20*part+i))))
		}
		script = append(script, calls(say(strconv.Itoa(20*(part+1)))))
	}
	w := meet(t, append(script, rests)...)
	w.message("Count.")
	for part := range 4 {
		w.until("the next twenty", func() bool {
			w.clock.Advance(100 * time.Millisecond)
			return strings.Contains(w.said()+"|", "|"+strconv.Itoa(20*(part+1))+"|")
		})
	}
	w.rested()
	if n := w.count("SELECT count(*) FROM timeline WHERE kind = 'heard'"); n > 2 {
		t.Errorf("it woke more than once: heard %d times", n)
	}
}

func TestStrangeAnswersStopNobody(t *testing.T) {
	cut := func(context.Context, llm.Request) (llm.Result, error) {
		return llm.Result{Text: "and so on", Truncated: true, ToolCalls: []llm.ToolCall{say("half")}}, nil
	}
	w := newWorld(t,
		calls(llm.ToolCall{ID: "x", Name: "fly", Args: json.RawMessage(`{}`)}, llm.ToolCall{Name: "say", Raw: "{"}, color(`"blue"`), color("400"),
			call("edit_memory", map[string]any{"name": 3, "old_text": "", "new_text": "x"}), call("edit_memory", nil), call("search_past", nil)),
		calls(say("nul \x00 and half a pair \xed\xa0\x80")),
		cut, cut, cut)
	w.write(letter("Ferney", "Hello."))
	w.until("awake", func() bool { return w.agent().Awake })
	w.rested()
	if got := w.said(); !strings.HasPrefix(got, "nul  and half a pair") || strings.Contains(got, "half|") {
		t.Errorf("said %q", got)
	}
	for _, m := range w.asked[1].Messages {
		if m.Result != nil && !m.Result.IsError {
			t.Errorf("taken for good: %+v", m.Result)
		}
	}
}
