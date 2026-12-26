package wake_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/timeline"
)

// line is a world in which an agent has several models, each with a script of its own.
type line struct {
	*world
	scripts map[string][]reply
	// order is who was asked, and requests what.
	order    []string
	requests []llm.Request
}

var (
	head = llm.Target{Provider: "openai", Model: "head"}
	one  = llm.Target{Provider: "gemini", Model: "gemini-one"}
	two  = llm.Target{Provider: "anthropic", Model: "two"}
)

// breaks is a failure of one of them.
func breaks(of llm.Target, kind llm.ErrorKind) reply {
	return func(context.Context, llm.Request) (llm.Result, error) {
		return llm.Result{}, &llm.Error{Kind: kind, Provider: of.Provider, Err: errors.New("says " + of.Model)}
	}
}

// inLine is a world whose agent has met the user, with the first of the models. Then
// each of them has the script it is given.
func inLine(t *testing.T, scripts map[string][]reply, with ...llm.Target) *line {
	t.Helper()
	l := &line{world: newWorld(t), scripts: map[string][]reply{with[0].Model: {calls(say("Hello.")), rests}}}
	l.stop()
	l.target, l.behind, l.outages = with[0], with[1:], models.NewOutages(l.clock)
	l.others = map[string]reply{}
	for _, m := range with {
		l.others[m.Model] = func(ctx context.Context, req llm.Request) (llm.Result, error) {
			l.mu.Lock()
			l.order, l.requests = append(l.order, m.Model), append(l.requests, req)
			script := l.scripts[m.Model]
			if len(script) == 0 {
				l.mu.Unlock()
				t.Errorf("%s was asked once too often", m.Model)
				return llm.Result{}, &llm.Error{Kind: llm.KindBadRequest, Provider: m.Provider}
			}
			l.scripts[m.Model] = script[1:]
			l.mu.Unlock()
			return script[0](ctx, req)
		}
	}
	l.run()
	l.write(letter("Ferney", "Hello."))
	l.until("awake", func() bool { return l.agent().Awake })
	l.rested()
	l.plays(scripts)
	return l
}

// plays gives the models new scripts, and forgets who was asked.
func (l *line) plays(scripts map[string][]reply) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.scripts, l.order, l.requests = scripts, nil, nil
}

// hears says something to the agent and waits until it rests again, or has a problem.
func (l *line) hears(text string) {
	l.t.Helper()
	l.message(text)
	l.settles()
}

func (l *line) settles() {
	l.t.Helper()
	l.until("it rests, or cannot go on", func() bool {
		l.clock.Advance(100 * time.Millisecond)
		if l.count(unhandled) == 0 {
			return true
		}
		return l.agent().Problem != nil && l.runner.WorkingSince(l.agent().Member).IsZero() && l.count("SELECT count(*) FROM wakes WHERE due_at > '"+l.clock.Now().Format(time.RFC3339)+"'") > 0
	})
}

func (l *line) wereAsked(want ...llm.Target) {
	l.t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	var names []string
	for _, m := range want {
		names = append(names, m.Model)
	}
	if !slices.Equal(l.order, names) {
		l.t.Errorf("asked %v, not %v", l.order, names)
	}
}

// steps are the model of each step since the letter was read, and of each summary that
// is no nap's, with whom it answered for.
func (l *line) steps() string {
	l.t.Helper()
	rows, err := l.pool.Query(l.t.Context(), "SELECT body FROM timeline WHERE kind = 'step' OR kind = 'summary' AND NOT body ? 'nap' ORDER BY seq OFFSET 2")
	if err != nil {
		l.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var raw []byte
		var s timeline.Step
		if err := errors.Join(rows.Scan(&raw), json.Unmarshal(raw, &s)); err != nil {
			l.t.Fatal(err)
		}
		if s.For != nil {
			s.Model += " for " + s.For.Model + ", " + string(s.For.Kind)
		}
		out = append(out, s.Model)
	}
	return strings.Join(out, "|")
}

// replaced is what the user was told of the first model being replaced.
func (l *line) replaced() (told string) {
	l.t.Helper()
	if err := l.pool.QueryRow(l.t.Context(), `SELECT COALESCE(string_agg(concat_ws(', ', concat_ws(' by ', payload->>'model', payload->>'by'), payload->>'kind'), '|' ORDER BY id), '')
		FROM events WHERE kind = 'replaced'`).Scan(&told); err != nil {
		l.t.Fatal(err)
	}
	return told
}

func TestWhichFailuresTheNextOneHelpsWith(t *testing.T) {
	for kind, c := range map[llm.ErrorKind]struct {
		times      int
		goesOn     bool
		needsUser  bool
		sameForAll bool
	}{
		llm.KindNotConnected: {1, true, true, true},
		llm.KindAuth:         {1, true, true, true},
		llm.KindLimit:        {1, true, true, true},
		llm.KindRateLimited:  {1, true, false, false},
		llm.KindUnavailable:  {2, true, false, false}, // most of these are over the moment they happen
		llm.KindNoModel:      {1, true, true, false},
		llm.KindEffort:       {1, true, true, false},
		llm.KindNoTools:      {1, true, false, false},
		llm.KindTooSmall:     {1, true, false, false},
		llm.KindUnknown:      {1, true, false, false},
		llm.KindBadRequest:   {1, false, false, false},
	} {
		t.Run(string(kind), func(t *testing.T) {
			sister := llm.Target{Provider: head.Provider, Model: "sister"}
			l := inLine(t, map[string][]reply{
				"head": {breaks(head, kind), breaks(head, kind)}, "sister": {calls(say("It is I.")), rests}, one.Model: {calls(say("Here.")), rests},
			}, head, sister, one)
			l.hears("Are you there?")
			asked := slices.Repeat([]llm.Target{head}, c.times)
			a := l.agent()
			if !c.goesOn {
				l.wereAsked(asked...)
				if a.Problem == nil || a.Problem.Kind != kind || l.replaced() != "" {
					t.Errorf("problem %+v, told %s", a.Problem, l.replaced())
				}
				return
			}
			next := sister
			if c.sameForAll { // then its sister cannot be asked either
				next = one
			}
			l.wereAsked(append(asked, next, next)...)
			if want := next.Model + " for head, " + string(kind); l.steps() != want+"|"+want {
				t.Errorf("steps %s", l.steps())
			}
			told := ""
			if c.needsUser {
				told = "head by " + next.Model + ", " + string(kind)
			}
			if a.Problem != nil || l.replaced() != told || a.Unread != 1 { // which is what it said
				t.Errorf("problem %+v, told %s, %d unread", a.Problem, l.replaced(), a.Unread)
			}
		})
	}
}

func TestTheyAreAskedInTheirOrderAndTheFirstComesBack(t *testing.T) {
	l := inLine(t, map[string][]reply{
		"head": {breaks(head, llm.KindLimit)}, one.Model: {breaks(one, llm.KindNoModel)}, "two": {calls(say("One.")), calls(say("Two.")), rests},
	}, head, one, two)
	l.hears("Are you there?")
	l.wereAsked(head, one, two, two, two) // the wake stays with it

	// What is known to be in trouble is not asked, until a minute is over.
	l.plays(map[string][]reply{"two": {rests}})
	l.hears("Still?")
	l.wereAsked(two)

	// It is asked first then. When it fails again, it is left alone for twice as long.
	l.passes(time.Minute)
	l.plays(map[string][]reply{"head": {breaks(head, llm.KindLimit)}, one.Model: {rests}})
	l.hears("And now?")
	l.wereAsked(head, one)
	l.passes(time.Minute)
	l.plays(map[string][]reply{one.Model: {rests}})
	l.hears("Well?")
	l.wereAsked(one)
	// The user was told when it began, and not with each word since, nor when it is over.
	const told = "head by two, limit"
	if got := l.replaced(); got != told {
		t.Errorf("told %s", got)
	}
	l.passes(time.Minute)
	l.plays(map[string][]reply{"head": {calls(say("I am back.")), rests}})
	l.hears("Hello?")
	l.wereAsked(head, head)
	if a := l.agent(); a.Problem != nil || !strings.HasSuffix(l.said(), "|I am back.") || l.replaced() != told {
		t.Errorf("%+v said %s, told %s", a, l.said(), l.replaced())
	}
	// When it happens again, that is news.
	l.plays(map[string][]reply{"head": {breaks(head, llm.KindLimit)}, one.Model: {rests}})
	l.hears("And today?")
	if got := l.replaced(); got != told+"|head by "+one.Model+", limit" {
		t.Errorf("told %s", got)
	}
}

// Another effort holds from the next request on, within a wake too, and what was refused
// with one says nothing of the same model with another.
func TestAnEffortIsChangedWithinAWake(t *testing.T) {
	hard, less := head, head
	hard.Effort, less.Effort = "max", "low"
	var l *line
	set := func(to llm.Target, then reply) reply {
		return func(ctx context.Context, req llm.Request) (llm.Result, error) {
			l.mu.Lock()
			l.target = to
			l.mu.Unlock()
			return then(ctx, req)
		}
	}
	l = inLine(t, map[string][]reply{"head": {set(less, calls(say("One."))), set(head, calls(say("Two."))), rests}}, hard, one)
	l.hears("Are you there?")
	l.wereAsked(head, head, head)
	var efforts string
	if err := l.pool.QueryRow(t.Context(), "SELECT string_agg(COALESCE(body->>'effort', 'none set'), '|' ORDER BY seq) FROM timeline WHERE kind = 'step'").Scan(&efforts); err != nil {
		t.Fatal(err)
	}
	if efforts != "max|max|max|low|none set" {
		t.Errorf("the steps had %s", efforts)
	}

	l.mu.Lock()
	l.target = hard
	l.mu.Unlock()
	l.plays(map[string][]reply{"head": {breaks(hard, llm.KindEffort)}, one.Model: {rests}})
	l.hears("And now?")
	l.wereAsked(head, one)
	l.mu.Lock()
	l.target = less
	l.mu.Unlock()
	l.plays(map[string][]reply{"head": {rests}})
	l.hears("And with less?")
	l.wereAsked(head)
}

func TestAProviderSaysWhenItMayBeAskedAgain(t *testing.T) {
	l := inLine(t, map[string][]reply{
		"head": {func(context.Context, llm.Request) (llm.Result, error) {
			return llm.Result{}, &llm.Error{Kind: llm.KindLimit, Provider: "openai", RetryAfter: 5 * time.Hour}
		}}, one.Model: {rests, rests},
	}, head, one)
	l.hears("Are you there?")
	l.passes(time.Hour)
	l.hears("And now?")
	l.wereAsked(head, one, one)
}

func TestTheOneThatAnsweredFailsWithinTheWake(t *testing.T) {
	l := inLine(t, map[string][]reply{
		"head": {breaks(head, llm.KindAuth)}, one.Model: {calls(say("One.")), breaks(one, llm.KindRateLimited)}, "two": {calls(say("Two.")), rests},
	}, head, one, two)
	l.hears("Are you there?")
	l.wereAsked(head, one, one, two, two)
	if got := l.steps(); got != one.Model+" for head, auth|two for head, auth|two for head, auth" {
		t.Errorf("steps %s", got)
	}
	if got := l.said(); got != "Hello.|One.|Two." {
		t.Errorf("said %s", got)
	}
}

func TestNoneOfThemCanBeAsked(t *testing.T) {
	l := inLine(t, map[string][]reply{"head": {breaks(head, llm.KindAuth)}, one.Model: {breaks(one, llm.KindRateLimited)}}, head, one)
	l.hears("Are you there?")
	l.wereAsked(head, one)
	if a := l.agent(); a.Problem == nil || *a.Problem != (agents.Problem{Kind: llm.KindAuth, Provider: "openai", Detail: "says head"}) || l.replaced() != "" {
		t.Errorf("problem %+v, told %s", a.Problem, l.replaced())
	}
	// To ask those in trouble is better than to do nothing when the user says something.
	l.plays(map[string][]reply{"head": {breaks(head, llm.KindAuth)}, one.Model: {rests}})
	l.message("Please.")
	l.until("it rests", func() bool { l.clock.Advance(100 * time.Millisecond); return l.count(unhandled) == 0 })
	l.wereAsked(head, one)
	if a := l.agent(); a.Problem != nil || l.replaced() != "head by "+one.Model+", auth" {
		t.Errorf("problem %+v, told %s", a.Problem, l.replaced())
	}
}

// A goodbye ends when nothing is to be hoped for from any of the models, and goes on
// as long as one of them may answer in a while.
func TestAGoodbyeWithSeveralModels(t *testing.T) {
	farewell := []reply{calls(say("Farewell.")), rests}
	for name, c := range map[string]struct {
		first, next []reply
		// known is what the next was in trouble with before.
		known llm.ErrorKind
		words string
	}{
		"the next answers":             {first: []reply{breaks(head, llm.KindAuth)}, next: farewell, words: "Farewell."},
		"the next comes back":          {first: []reply{breaks(head, llm.KindAuth)}, next: append([]reply{breaks(one, llm.KindRateLimited)}, farewell...), words: "Farewell."},
		"the next in trouble does":     {first: []reply{breaks(head, llm.KindAuth)}, next: farewell, known: llm.KindRateLimited, words: "Farewell."},
		"the first comes back":         {first: append([]reply{breaks(head, llm.KindUnavailable), breaks(head, llm.KindUnavailable)}, farewell...), next: []reply{breaks(one, llm.KindAuth)}, words: "Farewell."},
		"none of them can":             {first: []reply{breaks(head, llm.KindAuth)}, next: []reply{breaks(one, llm.KindLimit)}},
		"the next refuses the request": {first: []reply{breaks(head, llm.KindAuth)}, next: []reply{breaks(one, llm.KindBadRequest)}},
	} {
		t.Run(name, func(t *testing.T) {
			// The first is refused as often as it is asked, however long it takes.
			refused := func(ctx context.Context, req llm.Request) (llm.Result, error) { return c.first[0](ctx, req) }
			if len(c.first) == 1 {
				c.first = append(c.first, slices.Repeat([]reply{refused}, 20)...)
			} else {
				c.next = slices.Repeat(c.next, 20)
			}
			l := inLine(t, map[string][]reply{"head": c.first, one.Model: c.next}, head, one)
			if c.known != "" {
				l.outages.Failed(one, &llm.Error{Kind: c.known, Provider: one.Provider})
			}
			began := l.clock.Now()
			if err := l.agents.SayGoodbye(t.Context(), l.agent().ID, "", "Asia/Shanghai"); err != nil {
				t.Fatal(err)
			}
			l.until("they have parted", func() bool {
				l.clock.Advance(100 * time.Millisecond)
				return !l.agent().DormantSince.IsZero()
			})
			if got := strings.TrimPrefix(strings.TrimPrefix(l.said(), "Hello."), "|"); got != c.words {
				t.Errorf("said %q, not %q", got, c.words)
			}
			if a := l.agent(); a.Problem != nil {
				t.Errorf("problem %+v", a.Problem)
			}
			if took := l.clock.Now().Sub(began); took > 10*time.Minute || c.words == "" && took > time.Minute {
				t.Errorf("that took %s", took)
			}
		})
	}
}

// What the next one says of the request is not why the agent has to do without the first.
func TestTheNextOneRefusesARequest(t *testing.T) {
	l := inLine(t, map[string][]reply{"head": {breaks(head, llm.KindUnavailable), breaks(head, llm.KindUnavailable)}, one.Model: {breaks(one, llm.KindBadRequest)}}, head, one, two)
	l.hears("Are you there?")
	l.wereAsked(head, head, one)
	if p := l.agent().Problem; p == nil || p.Kind != llm.KindUnavailable || p.Provider != "openai" {
		t.Errorf("problem %+v", p)
	}
}

// Nobody is asked whom the user has taken out of the list, even while the call that
// failed was still going on; and another model that the user chooses is asked at once.
func TestTheUserChangesTheListMeanwhile(t *testing.T) {
	var l *line
	changes := func(target llm.Target, behind ...llm.Target) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.target, l.behind = target, behind
	}
	l = inLine(t, map[string][]reply{
		"head": {func(ctx context.Context, req llm.Request) (llm.Result, error) {
			changes(head, two)
			return breaks(head, llm.KindLimit)(ctx, req)
		}},
		"two": {func(ctx context.Context, req llm.Request) (llm.Result, error) {
			changes(one)
			return calls(say("Two."))(ctx, req)
		}},
		one.Model: {rests},
	}, head, one, two)
	l.hears("Are you there?")
	l.wereAsked(head, two, one)
	if got := l.steps(); got != "two for head, limit|"+one.Model {
		t.Errorf("steps %s", got)
	}
	if got := l.replaced(); got != "head by two, limit" {
		t.Errorf("told %s", got)
	}
}

// A core is killed after the first has failed and before the next has answered.
func TestACoreIsKilledBetweenTwoModels(t *testing.T) {
	reached := make(chan struct{})
	l := inLine(t, map[string][]reply{
		"head": {breaks(head, llm.KindLimit), breaks(head, llm.KindLimit)},
		one.Model: {func(ctx context.Context, _ llm.Request) (llm.Result, error) {
			close(reached)
			<-ctx.Done()
			return llm.Result{}, ctx.Err()
		}, calls(say("Here.")), rests},
	}, head, one)
	l.message("Are you there?")
	l.until("the next one is asked", func() bool {
		l.clock.Advance(100 * time.Millisecond)
		select {
		case <-reached:
			return true
		default:
			return false
		}
	})
	l.stop()
	if got := l.steps(); got != "" || l.agent().Problem != nil {
		t.Errorf("steps %s, problem %+v", got, l.agent().Problem)
	}
	l.outages = models.NewOutages(l.clock) // a new core knows nothing of it
	l.run()
	l.settles()
	l.wereAsked(head, one, head, one, one)
	if got := l.said(); got != "Hello.|Here." {
		t.Errorf("said %s", got)
	}
}

// The next one may take less than the first: then the conversation is summed up before,
// as it is when the user chooses such a one, and by that one.
func TestTheNextOneTakesLess(t *testing.T) {
	const whole = 32_000
	small := llm.Target{Provider: "compatible:1", Model: "small", Context: whole}
	l := inLine(t, map[string][]reply{"head": slices.Repeat([]reply{rests}, 8)}, head, small)
	for range 8 {
		l.hears(strings.Repeat("and so on and on ", 1_200)) // 5,100 tokens
	}
	l.plays(map[string][]reply{"head": {breaks(head, llm.KindLimit)}, "small": {writes("A long story."), calls(say("Here.")), rests}})
	l.hears("Are you there?")
	l.wereAsked(head, small, small, small)
	if got := l.steps(); !strings.HasSuffix(got, "|head|small for head, limit|small for head, limit|small for head, limit") || l.count(summaries) != 1 {
		t.Errorf("steps %s", got)
	}
	for _, req := range l.requests[1:] {
		if n := length(req); n > whole*7/8+200 {
			t.Errorf("sent %d tokens", n)
		}
	}
}

func TestASummaryInAnOutage(t *testing.T) {
	l := inLine(t, map[string][]reply{"head": {rests, rests}}, head, one)
	l.stop()
	l.long, l.keep = 6_000, 1_000
	l.run()
	l.hears(strings.Repeat("and so on and on ", 500))
	l.hears(strings.Repeat("and so on and on ", 500))
	l.plays(map[string][]reply{"head": {breaks(head, llm.KindUnavailable), breaks(head, llm.KindUnavailable)}, one.Model: {writes("A long story."), rests}})
	l.hears(strings.Repeat("and so on and on ", 500))
	l.wereAsked(head, head, one, one)
	if !l.requests[2].NoTools || l.count(summaries) != 1 || l.agent().Problem != nil {
		t.Errorf("%d summaries, problem %+v", l.count(summaries), l.agent().Problem)
	}
}

func TestANapInAnOutage(t *testing.T) {
	l := inLine(t, map[string][]reply{"head": {breaks(head, llm.KindRateLimited)}, one.Model: {writes("We said hello.")}}, head, one)
	l.undisturbed()
	l.slept(1)
	l.wereAsked(head, one)
	if n := l.count(summaries + " AND body->>'model' = 'gemini-one' AND body->'for'->>'model' = 'head'"); n != 1 {
		t.Errorf("%d summaries by the next one", n)
	}
}

// Without a model chosen for it, a search is done by the one that answers now, if that
// can, and by nobody else.
func TestASearchInAnOutage(t *testing.T) {
	for name, c := range map[string]struct {
		by   llm.Target
		told string
	}{
		"it can":    {one, "It rains."},
		"it cannot": {two, "There is no model that can search at the moment."},
	} {
		t.Run(name, func(t *testing.T) {
			finds := []reply{calls(search("Does it rain?"))}
			asked := []llm.Target{head, c.by}
			if c.by.Searches() {
				finds, asked = append(finds, writes("It rains.")), append(asked, c.by)
			}
			l := inLine(t, map[string][]reply{"head": {breaks(head, llm.KindLimit)}, c.by.Model: append(finds, rests)}, head, c.by)
			l.hears("Does it rain?")
			l.wereAsked(append(asked, c.by)...)
			if got := last(l.requests[len(l.requests)-1]); !strings.Contains(got, c.told) {
				t.Errorf("told %s", got)
			}
		})
	}
}

// What one agent found out, another need not.
func TestTwoAgentsShareWhatIsKnown(t *testing.T) {
	l := inLine(t, map[string][]reply{"head": {breaks(head, llm.KindAuth)}, one.Model: {rests, calls(say("Hello.")), rests}}, head, one)
	l.hears("Are you there?")
	ada := letter("Ada", "Hello.")
	ada.Agent = uuid.New()
	ferney := l.agent().ID
	l.write(ada)
	l.until("the other is awake", func() bool { a, _ := l.find(ada.Agent); return a.Awake })
	l.rested()
	l.wereAsked(head, one, one, one)
	// Each says so where it talks with the user, and in a room one word does for both.
	told := "head by " + one.Model + ", auth"
	if got := l.replaced(); got != told+"|"+told {
		t.Errorf("told %s", got)
	}
	l.plays(map[string][]reply{one.Model: {rests, rests}})
	l.stop() // so that both wake at once, each for all that was said
	room := rooms.Opening{ID: uuid.New(), With: []uuid.UUID{ferney, ada.Agent}, Text: "Are you both there?"}
	if err := rooms.New(l.pool, l.clock, l.bell).Open(t.Context(), room); err != nil {
		t.Fatal(err)
	}
	if err := l.agents.Say(t.Context(), agents.Said{Conversation: room.ID, ID: uuid.New(), Text: "Both of you.", TZ: "Asia/Shanghai", All: true}); err != nil {
		t.Fatal(err)
	}
	l.run()
	l.until("both have looked", func() bool { l.clock.Advance(100 * time.Millisecond); return l.count(unhandled) == 0 })
	l.rested()
	l.wereAsked(one, one)
	if got := l.replaced(); got != told+"|"+told+"|"+told {
		t.Errorf("told %s", got)
	}
}
