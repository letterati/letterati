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
	mainModel = llm.Target{Provider: "openai", Model: "main"}
	one       = llm.Target{Provider: "gemini", Model: "gemini-one"}
	two       = llm.Target{Provider: "anthropic", Model: "two"}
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
	l.target, l.backups, l.outages = with[0], with[1:], models.NewOutages(l.clock)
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

func TestWhichFailuresABackupHelpsWith(t *testing.T) {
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
		llm.KindNoTools:      {1, true, false, false},
		llm.KindTooSmall:     {1, true, false, false},
		llm.KindUnknown:      {1, true, false, false},
		llm.KindBadRequest:   {1, false, false, false},
	} {
		t.Run(string(kind), func(t *testing.T) {
			sister := llm.Target{Provider: mainModel.Provider, Model: "sister"}
			l := inLine(t, map[string][]reply{
				"main": {breaks(mainModel, kind), breaks(mainModel, kind)}, "sister": {calls(say("It is I.")), rests}, one.Model: {calls(say("Here.")), rests},
			}, mainModel, sister, one)
			l.hears("Are you there?")
			asked := slices.Repeat([]llm.Target{mainModel}, c.times)
			a := l.agent()
			if !c.goesOn {
				l.wereAsked(asked...)
				if a.Problem == nil || a.Problem.Kind != kind || a.StandIn != nil {
					t.Errorf("problem %+v, stands in %+v", a.Problem, a.StandIn)
				}
				return
			}
			next := sister
			if c.sameForAll { // then its sister cannot be asked either
				next = one
			}
			l.wereAsked(append(asked, next, next)...)
			if want := next.Model + " for main, " + string(kind); l.steps() != want+"|"+want {
				t.Errorf("steps %s", l.steps())
			}
			var in *agents.StandIn
			if c.needsUser {
				in = &agents.StandIn{Provider: next.Provider, Model: next.Model, For: "main", Problem: agents.Problem{Kind: kind, Provider: "openai", Detail: "says main"}}
			}
			if a.Problem != nil || (a.StandIn == nil) != (in == nil) || in != nil && *a.StandIn != *in {
				t.Errorf("problem %+v, stands in %+v", a.Problem, a.StandIn)
			}
		})
	}
}

func TestTheBackupsAreAskedInTheirOrderAndTheFirstComesBack(t *testing.T) {
	l := inLine(t, map[string][]reply{
		"main": {breaks(mainModel, llm.KindLimit)}, one.Model: {breaks(one, llm.KindNoModel)}, "two": {calls(say("One.")), calls(say("Two.")), rests},
	}, mainModel, one, two)
	l.hears("Are you there?")
	l.wereAsked(mainModel, one, two, two, two) // the wake stays with it

	// What is known to be in trouble is not asked, until a minute is over.
	l.plays(map[string][]reply{"two": {rests}})
	l.hears("Still?")
	l.wereAsked(two)

	// It is asked first then. When it fails again, it is left alone for twice as long.
	l.passes(time.Minute)
	l.plays(map[string][]reply{"main": {breaks(mainModel, llm.KindLimit)}, one.Model: {rests}})
	l.hears("And now?")
	l.wereAsked(mainModel, one)
	l.passes(time.Minute)
	l.plays(map[string][]reply{one.Model: {rests}})
	l.hears("Well?")
	l.wereAsked(one)
	if in := l.agent().StandIn; in == nil || in.Model != one.Model {
		t.Errorf("stands in %+v", in)
	}
	l.passes(time.Minute)
	l.plays(map[string][]reply{"main": {calls(say("I am back.")), rests}})
	l.hears("Hello?")
	l.wereAsked(mainModel, mainModel)
	if a := l.agent(); a.StandIn != nil || a.Problem != nil || !strings.HasSuffix(l.said(), "|I am back.") {
		t.Errorf("%+v said %s", a, l.said())
	}
}

func TestAProviderSaysWhenItMayBeAskedAgain(t *testing.T) {
	l := inLine(t, map[string][]reply{
		"main": {func(context.Context, llm.Request) (llm.Result, error) {
			return llm.Result{}, &llm.Error{Kind: llm.KindLimit, Provider: "openai", RetryAfter: 5 * time.Hour}
		}}, one.Model: {rests, rests},
	}, mainModel, one)
	l.hears("Are you there?")
	in := l.agent().StandIn
	if in == nil || in.Until.Before(l.clock.Now().Add(4*time.Hour)) {
		t.Fatalf("stands in %+v", in)
	}
	l.passes(time.Hour)
	l.hears("And now?")
	l.wereAsked(mainModel, one, one)
}

func TestTheOneThatAnsweredFailsWithinTheWake(t *testing.T) {
	l := inLine(t, map[string][]reply{
		"main": {breaks(mainModel, llm.KindAuth)}, one.Model: {calls(say("One.")), breaks(one, llm.KindRateLimited)}, "two": {calls(say("Two.")), rests},
	}, mainModel, one, two)
	l.hears("Are you there?")
	l.wereAsked(mainModel, one, one, two, two)
	if got := l.steps(); got != one.Model+" for main, auth|two for main, auth|two for main, auth" {
		t.Errorf("steps %s", got)
	}
	if got := l.said(); got != "Hello.|One.|Two." {
		t.Errorf("said %s", got)
	}
}

func TestNoneOfThemCanBeAsked(t *testing.T) {
	l := inLine(t, map[string][]reply{"main": {breaks(mainModel, llm.KindAuth)}, one.Model: {breaks(one, llm.KindRateLimited)}}, mainModel, one)
	l.hears("Are you there?")
	l.wereAsked(mainModel, one)
	if a := l.agent(); a.Problem == nil || *a.Problem != (agents.Problem{Kind: llm.KindAuth, Provider: "openai", Detail: "says main"}) || a.StandIn != nil {
		t.Errorf("problem %+v, stands in %+v", a.Problem, a.StandIn)
	}
	// To ask those in trouble is better than to do nothing when the user says something.
	l.plays(map[string][]reply{"main": {breaks(mainModel, llm.KindAuth)}, one.Model: {rests}})
	l.message("Please.")
	l.until("it rests", func() bool { l.clock.Advance(100 * time.Millisecond); return l.count(unhandled) == 0 })
	l.wereAsked(mainModel, one)
	if a := l.agent(); a.Problem != nil || a.StandIn == nil {
		t.Errorf("problem %+v, stands in %+v", a.Problem, a.StandIn)
	}
}

// A goodbye ends when nothing is to be hoped for from any of the models, and goes on
// as long as one of them may answer in a while.
func TestAGoodbyeWithBackups(t *testing.T) {
	farewell := []reply{calls(say("Farewell.")), rests}
	for name, c := range map[string]struct {
		main, backup []reply
		// known is what the backup was in trouble with before.
		known llm.ErrorKind
		words string
	}{
		"a backup answers":             {main: []reply{breaks(mainModel, llm.KindAuth)}, backup: farewell, words: "Farewell."},
		"a backup comes back":          {main: []reply{breaks(mainModel, llm.KindAuth)}, backup: append([]reply{breaks(one, llm.KindRateLimited)}, farewell...), words: "Farewell."},
		"a backup in trouble does":     {main: []reply{breaks(mainModel, llm.KindAuth)}, backup: farewell, known: llm.KindRateLimited, words: "Farewell."},
		"the main one comes back":      {main: append([]reply{breaks(mainModel, llm.KindUnavailable), breaks(mainModel, llm.KindUnavailable)}, farewell...), backup: []reply{breaks(one, llm.KindAuth)}, words: "Farewell."},
		"none of them can":             {main: []reply{breaks(mainModel, llm.KindAuth)}, backup: []reply{breaks(one, llm.KindLimit)}},
		"a backup refuses the request": {main: []reply{breaks(mainModel, llm.KindAuth)}, backup: []reply{breaks(one, llm.KindBadRequest)}},
	} {
		t.Run(name, func(t *testing.T) {
			// The main one is refused as often as it is asked, however long it takes.
			main := func(ctx context.Context, req llm.Request) (llm.Result, error) { return c.main[0](ctx, req) }
			if len(c.main) == 1 {
				c.main = append(c.main, slices.Repeat([]reply{main}, 20)...)
			} else {
				c.backup = slices.Repeat(c.backup, 20)
			}
			l := inLine(t, map[string][]reply{"main": c.main, one.Model: c.backup}, mainModel, one)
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

// What a backup says of the request is not why the agent has to do without its model.
func TestABackupRefusesARequest(t *testing.T) {
	l := inLine(t, map[string][]reply{"main": {breaks(mainModel, llm.KindUnavailable), breaks(mainModel, llm.KindUnavailable)}, one.Model: {breaks(one, llm.KindBadRequest)}}, mainModel, one, two)
	l.hears("Are you there?")
	l.wereAsked(mainModel, mainModel, one)
	if p := l.agent().Problem; p == nil || p.Kind != llm.KindUnavailable || p.Provider != "openai" {
		t.Errorf("problem %+v", p)
	}
}

func TestWithoutAMainModelTheBackupsServe(t *testing.T) {
	l := inLine(t, map[string][]reply{one.Model: {calls(say("Here.")), rests}}, mainModel, one)
	l.mu.Lock()
	l.target = llm.Target{}
	l.mu.Unlock()
	l.hears("Are you there?")
	l.wereAsked(one, one)
	if in := l.agent().StandIn; in == nil || in.Problem != (agents.Problem{Kind: llm.KindNotConnected}) || in.For != "" {
		t.Errorf("stands in %+v", in)
	}
}

// Nobody is asked whom the user has taken out of the list, even while the call that
// failed was still going on; and another model that the user chooses is asked at once.
func TestTheUserChangesTheListMeanwhile(t *testing.T) {
	var l *line
	changes := func(target llm.Target, backups ...llm.Target) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.target, l.backups = target, backups
	}
	l = inLine(t, map[string][]reply{
		"main": {func(ctx context.Context, req llm.Request) (llm.Result, error) {
			changes(mainModel, two)
			return breaks(mainModel, llm.KindLimit)(ctx, req)
		}},
		"two": {func(ctx context.Context, req llm.Request) (llm.Result, error) {
			changes(one)
			return calls(say("Two."))(ctx, req)
		}},
		one.Model: {rests},
	}, mainModel, one, two)
	l.hears("Are you there?")
	l.wereAsked(mainModel, two, one)
	if got := l.steps(); got != "two for main, limit|"+one.Model {
		t.Errorf("steps %s", got)
	}
	if in := l.agent().StandIn; in != nil {
		t.Errorf("stands in %+v", in)
	}
}

// A core is killed after the first has failed and before the next has answered.
func TestACoreIsKilledBetweenTwoModels(t *testing.T) {
	reached := make(chan struct{})
	l := inLine(t, map[string][]reply{
		"main": {breaks(mainModel, llm.KindLimit), breaks(mainModel, llm.KindLimit)},
		one.Model: {func(ctx context.Context, _ llm.Request) (llm.Result, error) {
			close(reached)
			<-ctx.Done()
			return llm.Result{}, ctx.Err()
		}, calls(say("Here.")), rests},
	}, mainModel, one)
	l.message("Are you there?")
	l.until("the backup is asked", func() bool {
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
	l.wereAsked(mainModel, one, mainModel, one, one)
	if got := l.said(); got != "Hello.|Here." {
		t.Errorf("said %s", got)
	}
}

// A backup may take less than the main model: then the conversation is summed up
// first, as it is when the user chooses such a one, and by the backup.
func TestABackupTakesLess(t *testing.T) {
	const whole = 32_000
	small := llm.Target{Provider: "compatible:1", Model: "small", Context: whole}
	l := inLine(t, map[string][]reply{"main": slices.Repeat([]reply{rests}, 8)}, mainModel, small)
	for range 8 {
		l.hears(strings.Repeat("and so on and on ", 1_200)) // 5,100 tokens
	}
	l.plays(map[string][]reply{"main": {breaks(mainModel, llm.KindLimit)}, "small": {writes("A long story."), calls(say("Here.")), rests}})
	l.hears("Are you there?")
	l.wereAsked(mainModel, small, small, small)
	if got := l.steps(); !strings.HasSuffix(got, "|main|small for main, limit|small for main, limit|small for main, limit") || l.count(summaries) != 1 {
		t.Errorf("steps %s", got)
	}
	for _, req := range l.requests[1:] {
		if n := length(req); n > whole*7/8+200 {
			t.Errorf("sent %d tokens", n)
		}
	}
}

func TestASummaryInAnOutage(t *testing.T) {
	l := inLine(t, map[string][]reply{"main": {rests, rests}}, mainModel, one)
	l.stop()
	l.long, l.keep = 6_000, 1_000
	l.run()
	l.hears(strings.Repeat("and so on and on ", 500))
	l.hears(strings.Repeat("and so on and on ", 500))
	l.plays(map[string][]reply{"main": {breaks(mainModel, llm.KindUnavailable), breaks(mainModel, llm.KindUnavailable)}, one.Model: {writes("A long story."), rests}})
	l.hears(strings.Repeat("and so on and on ", 500))
	l.wereAsked(mainModel, mainModel, one, one)
	if !l.requests[2].NoTools || l.count(summaries) != 1 || l.agent().Problem != nil {
		t.Errorf("%d summaries, problem %+v", l.count(summaries), l.agent().Problem)
	}
}

func TestANapInAnOutage(t *testing.T) {
	l := inLine(t, map[string][]reply{"main": {breaks(mainModel, llm.KindRateLimited)}, one.Model: {writes("We said hello.")}}, mainModel, one)
	l.undisturbed()
	l.slept(1)
	l.wereAsked(mainModel, one)
	if n := l.count(summaries + " AND body->>'model' = 'gemini-one' AND body->'for'->>'model' = 'main'"); n != 1 {
		t.Errorf("%d summaries by the backup", n)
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
			asked := []llm.Target{mainModel, c.by}
			if c.by.Searches() {
				finds, asked = append(finds, writes("It rains.")), append(asked, c.by)
			}
			l := inLine(t, map[string][]reply{"main": {breaks(mainModel, llm.KindLimit)}, c.by.Model: append(finds, rests)}, mainModel, c.by)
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
	l := inLine(t, map[string][]reply{"main": {breaks(mainModel, llm.KindAuth)}, one.Model: {rests, calls(say("Hello.")), rests}}, mainModel, one)
	l.hears("Are you there?")
	ada := letter("Ada", "Hello.")
	ada.Agent = uuid.New()
	l.write(ada)
	l.until("the other is awake", func() bool { a, _ := l.find(ada.Agent); return a.Awake })
	l.rested()
	l.wereAsked(mainModel, one, one, one)
	if a, _ := l.find(ada.Agent); a.StandIn == nil || a.StandIn.Problem.Detail != "says main" {
		t.Errorf("stands in for the other %+v", a.StandIn)
	}
	// The user connects it again.
	l.outages.Worked(mainModel)
	if err := l.agents.ModelsChanged(t.Context()); err != nil {
		t.Fatal(err)
	}
	if a, _ := l.find(ada.Agent); a.StandIn != nil {
		t.Errorf("still stands in %+v", a.StandIn)
	}
}
