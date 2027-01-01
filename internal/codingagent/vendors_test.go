package codingagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/codingagent/codingtest"
	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/live"
	"github.com/letterati/letterati/internal/space"
)

// withVendors is a desk on whose machine the programs are installed.
func withVendors(t *testing.T, vendor string) *desk {
	t.Helper()
	d := newDesk(t)
	d.vendor, d.drivers = vendor, codingtest.Vendors
	d.run()
	codingtest.Install(t, d.Fixture)
	return d
}

func each(t *testing.T, test func(t *testing.T, d *desk)) {
	t.Helper()
	for vendor := range codingtest.Vendors {
		t.Run(vendor, func(t *testing.T) { test(t, withVendors(t, vendor)) })
	}
}

// answered waits until a turn is over and it has said this last.
func (d *desk) answered(want string) {
	d.T.Helper()
	d.until("the answer "+want, func() bool { return strings.HasSuffix(d.talk(), "|It: "+want) && d.agent().Turn == nil })
}

func (d *desk) works() {
	d.T.Helper()
	d.until("a step under way", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
}

// owes says whether the program has not shown yet that what it was told has arrived. That
// may take a busy machine a while, and ten seconds without it end the process.
func (d *desk) owes() bool {
	d.T.Helper()
	var state struct{ Session json.RawMessage }
	if err := d.Pool.QueryRow(d.T.Context(), "SELECT c.state FROM coding_agents c JOIN members m ON m.coding_agent_id = c.id WHERE m.conversation_id = $1", d.room).Scan(&state); err != nil {
		d.T.Fatal(err)
	}
	if len(state.Session) == 0 {
		return false
	}
	session, err := d.drivers[d.vendor].Load(state.Session)
	if err != nil {
		d.T.Fatal(err)
	}
	return session.Unanswered()
}

// listensLate lets 40 seconds go by in which it need not have listened to what it was told.
// They pass more slowly while it owes that sign.
func (d *desk) listensLate() {
	d.T.Helper()
	for range 40 {
		d.clock.Advance(time.Second)
		if d.owes() {
			time.Sleep(200 * time.Millisecond)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func (d *desk) process() (id string) {
	d.T.Helper()
	if err := d.Pool.QueryRow(context.Background(), "SELECT process_id FROM coding_agents c JOIN members m ON m.coding_agent_id = c.id WHERE m.conversation_id = $1", d.room).Scan(&id); err != nil {
		d.T.Fatal(err)
	}
	return id
}

func TestAConversationWithAVendorsProgram(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, d *desk) {
		d.open("say I look.\nrun echo hi; exit 3\nedit a.txt x\nsay Done.")
		d.answered("Done.")
		if got := d.did(); got != "done words/done:I look. command/failed edit/done" {
			t.Errorf("it did %s", got)
		}
		turn := d.turns()[0]
		if turn.Files != 1 || turn.Added != 1 || turn.Steps != 3 {
			t.Errorf("the turn is %+v", turn)
		}
		if one, err := d.host.Step(t.Context(), d.steps(turn.ID)[1].ID); err != nil || strings.TrimSpace(one.Output) != "hi" || *one.ExitCode != 3 {
			t.Errorf("the command is %+v %v", one, err)
		}

		// Into the turn that runs, which may take a while to hear it.
		process := d.process()
		d.say("run sleep 3\nsay one")
		d.works()
		d.say("say two")
		d.listensLate()
		d.answered("two")
		if got := d.did(); !strings.Contains(got, "heard/done") || len(d.turns()) != 2 {
			t.Errorf("it did %s", got)
		}
		if d.process() != process {
			t.Error("it was ended though it had only not listened yet")
		}

		model := "fake-small"
		if d.vendor == "pi" {
			model = "fake/fake-small" // with who serves it
		}
		if err := d.host.Change(t.Context(), d.room, driver.Settings{Model: model, Effort: "low", Free: true}); err != nil {
			t.Fatal(err)
		}
		d.say("settings")
		free := "free"
		if d.vendor == "antigravity" {
			free = "asks" // and is told yes: there is no such setting
		}
		d.answered("model fake-small, effort low, " + free)

		// The session outlives the process, and what it runs in the background
		// keeps that.
		d.rests()
		d.say("heard")
		d.answered("5")
		d.say("instructions")
		d.until("what it was told", func() bool { return strings.Contains(d.talk(), "It: You are in a chat room with the user") })
		if d.vendor == "pi" {
			d.rests() // it has no background
			return
		}
		d.say("background sleep 4\nsay Off it goes.")
		d.answered("Off it goes.")
		process = d.process()
		d.until("all it was told to arrive", func() bool { return !d.owes() })
		d.clock.Advance(11 * time.Minute)
		time.Sleep(200 * time.Millisecond)
		if d.process() != process {
			t.Error("it was ended with something in the background")
		}
		d.rests()
	})
}

// A nudge begins a turn with what was said to another, or comes into the one that
// runs.
func TestAVendorsProgramIsNudged(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, d *desk) {
		d.joined()
		d.openWith("run sleep 3\nsay one")
		d.nudge()
		d.works()
		d.sayTo("say two", "Ada")
		d.nudge()
		d.listensLate()
		d.answered("two")
		if n := len(d.turns()); n != 1 {
			t.Errorf("%d turns: %s", n, d.did())
		}
		d.nudge() // for nothing
		d.until("a second turn", func() bool { return len(d.turns()) == 2 && d.agent().Turn == nil })
		if got := d.talk(); !strings.Contains(got, "heard: [The user nudged you now") {
			t.Errorf("they said %s", got)
		}
	})
}

func TestWhatAVendorsProgramAsks(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, d *desk) {
		answer := func(how driver.Verdict, reason string) {
			t.Helper()
			d.until("a request", func() bool { return len(d.agent().Requests) == 1 })
			if err := d.host.Answer(t.Context(), d.agent().Requests[0].ID, how, reason); err != nil {
				t.Fatal(err)
			}
			d.clock.Advance(time.Second) // so that one is later than the other
		}
		d.open("ask echo a >> log\nsay A.")
		answer(driver.Approve, "")
		d.answered("A.")
		d.say("ask echo b >> log\nsay B.")
		answer(driver.Deny, "Not that.")
		// It goes on, and Codex is told why as if the user had said it.
		d.until("the end of the turn", func() bool { return len(d.turns()) == 2 && d.agent().Turn == nil })
		if got := d.talk() + d.did(); !strings.Contains(got, "asked/done:denied") || !strings.Contains(got, "with these words: Not that.") || !strings.Contains(got, "B.") {
			t.Errorf("after a refusal %s", got)
		}
		d.say("ask echo c >> log\nsay C.")
		d.until("a request", func() bool { return len(d.agent().Requests) == 1 })
		if d.agent().Requests[0].Scope == "" {
			t.Fatal("it cannot be approved for the room")
		}
		answer(driver.ApproveRoom, "")
		d.answered("C.")
		// Neither the same process nor the next one asks again.
		d.say("ask echo c >> log\nsay D.")
		d.answered("D.")
		d.rests()
		d.say("ask echo c >> log\nsay E.")
		d.answered("E.")
		if got := d.Machine.Root("cat " + d.Machine.Home + "/log | tr '\\n' ' '"); strings.TrimSpace(got) != "a c c c" {
			t.Errorf("it ran %s", got)
		}
		// One that waits when it is stopped is gone.
		d.say("ask echo d >> log")
		d.until("a request", func() bool { return len(d.agent().Requests) == 1 })
		d.stopRoom()
		d.until("the end of the stop", func() bool { return !d.agent().Stopping })
		turns := d.turns()
		if last := turns[len(turns)-1]; last.State != driver.Stopped || len(d.agent().Requests) != 0 || d.count("SELECT count(*) FROM coding_requests WHERE state = 'gone'") != 1 {
			t.Errorf("then it did %s", d.did())
		}
		asks, all, err := d.host.Asks(t.Context(), d.room, uuid.Nil)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, a := range asks {
			if step, err := d.host.Step(t.Context(), a.Step); err != nil || step.Request.ID != a.ID || a.Turn == uuid.Nil || a.Answered == nil {
				t.Errorf("%+v is asked at %+v %v", a, step, err)
			}
			got = append(got, a.Command+": "+a.State)
		}
		if want := "echo d >> log: gone, echo c >> log: approved_room, echo b >> log: denied, echo a >> log: approved"; strings.Join(got, ", ") != want || all != 4 {
			t.Errorf("of %d there were asked %s", all, got)
		}
		if before, all, err := d.host.Asks(t.Context(), d.room, asks[1].ID); err != nil || len(before) != 2 || before[0].ID != asks[2].ID || all != 4 {
			t.Errorf("before the second there are %+v of %d %v", before, all, err)
		}
	})
}

func TestAVendorsProgramIsStoppedOrGone(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, d *desk) {
		d.open("run sleep 600")
		d.works()
		d.stopRoom()
		d.until("the end of the stop", func() bool { return !d.agent().Stopping })
		// The command may end after its turn.
		d.awaitTurns("stopped command/stopped")
		process := d.process()
		d.say("say Yes.")
		d.answered("Yes.")
		if d.process() != process {
			t.Error("a stop took the process")
		}

		// A stop right after it was given a word ends the turn that begins with it.
		for i := range 4 {
			d.say("run sleep 600; echo no >> log")
			d.until("the word to be given", func() bool {
				return d.count("SELECT count(*) FROM coding_agents c WHERE c.state ? 'given' OR EXISTS (SELECT FROM coding_turns t WHERE t.coding_agent_id = c.id AND t.state = 'running')") == 1
			})
			time.Sleep(time.Duration(i) * 5 * time.Millisecond)
			d.stopRoom()
			d.until("the end of the stop", func() bool { return !d.agent().Stopping && d.agent().Turn == nil })
			if _, err := d.Pool.Exec(t.Context(), "UPDATE deliveries SET state = 'handled'"); err != nil {
				t.Fatal(err) // what it had not heard yet would come with the next
			}
		}

		d.say("run echo x >> log\nrun sleep 600")
		d.until("the second command", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil && a.Turn.Steps == 2 })
		d.Machine.Root("pkill -KILL -u " + d.Machine.User + " -x 'codex|claude|agy|pi'")
		d.until("the turn to fail", func() bool { return strings.Contains(d.did(), "failed(ended)") })
		d.say("say Here again.")
		d.answered("Here again.")
		if got := d.Machine.Root("cat " + d.Machine.Home + "/log"); got != "x" {
			t.Errorf("it ran %q", got)
		}

		d.rests()
		d.Machine.Root("rm " + d.Machine.Home + "/.fake-coding/sessions/*")
		d.Machine.Root("rm " + d.Machine.Home + "/log")
		if _, err := d.Pool.Exec(t.Context(), `UPDATE events SET payload = '{"text": "Hello."}' WHERE payload->>'text' LIKE '%sleep%'`); err != nil {
			t.Fatal(err) // else it does all that again
		}
		d.say("heard")
		d.until("the first in a new session", func() bool { return strings.HasSuffix(d.talk(), "Kim: heard|It: 1") })
		turns := d.turns()
		if steps := d.steps(turns[len(turns)-1].ID); steps[0].Kind != driver.Notice {
			t.Errorf("a lost session is told with %+v", steps)
		}
		if err := d.rooms.Archive(t.Context(), d.room); err != nil {
			t.Fatal(err)
		}
		d.until("the process to end", func() bool { return d.count(running) == 0 })
	})
}

// The user ends one of two things in the background, and presses twice. Only that one
// ends, and the program is told, also when it has ended itself before anything else was
// said. Where nothing may be done for the room, nothing is ended.
func TestOneOfItsTasksIsEnded(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, d *desk) {
		if d.vendor == "pi" {
			t.Skip("it has nothing in the background")
		}
		d.open("background sleep 611\nbackground sleep 612\nsay Off they go.")
		d.answered("Off they go.")
		d.until("both to go on", func() bool { return len(d.agent().Tasks) == 2 })
		one, other := d.agent().Tasks[0], d.agent().Tasks[1]
		if one.Command != "sleep 611" || !one.CanEnd || one.Started.IsZero() {
			t.Fatalf("there goes on %+v", one)
		}
		for range 2 {
			if err := d.host.EndTasks(t.Context(), d.room, []int64{one.ID}); err != nil {
				t.Fatal(err)
			}
		}
		d.until("one to end", func() bool { return len(d.agent().Tasks) == 1 })
		if left := d.agent().Tasks[0]; left.ID != other.ID || left.Ending {
			t.Errorf("then there goes on %+v", left)
		}
		if got := d.Machine.Root("pgrep -u " + d.Machine.User + " -x sleep -a | grep -o 'sleep 61.' | sort | uniq | tr '\\n' ' '"); strings.TrimSpace(got) != "sleep 612" {
			t.Errorf("there runs %q", got)
		}
		if got, err := d.host.Step(t.Context(), one.ID); err != nil || got.State != driver.Stopped {
			t.Errorf("it is %+v %v", got.State, err)
		}
		d.Machine.Root("pkill -KILL -u " + d.Machine.User + " -x 'codex|claude|agy'")
		d.until("the end of the program", func() bool { return len(d.agent().Tasks) == 0 })
		d.say("Hello.")
		d.until("what it is told", func() bool {
			return strings.Contains(d.talk(), "It: heard: The user ended this while it ran, and it is not to be started again unless they ask for it: `sleep 611` Hello.")
		})

		d.say("background sleep 613\nsay Again.")
		d.answered("Again.")
		d.until("it to go on", func() bool { return len(d.agent().Tasks) == 1 })
		shut := d.agent().Tasks[0].ID
		d.Give(d.ID, d.Agent, space.Exclusive)
		if err := d.host.EndTasks(t.Context(), d.room, []int64{shut}); !errors.Is(err, codingagent.ErrNone) {
			t.Errorf("in a Space that is an agent's own: %v", err)
		}
	})
}

// Claude Code says what a command printed only at its end, and of one in the background only
// in which file that is.
func TestWhatACommandPrintsWhileItRuns(t *testing.T) {
	d := withVendors(t, "claude")
	shown := func(want string) {
		t.Helper()
		d.until("it to show "+want, func() bool {
			d.clock.Advance(time.Second)
			time.Sleep(50 * time.Millisecond)
			now, _ := d.live.Snapshot()
			return slices.ContainsFunc(now, func(i live.Item) bool { return i.Kind == live.Output && i.Text == want })
		})
	}
	wait := func(name string) string {
		return "until [ -e " + d.Machine.Home + "/" + name + " ]; do sleep 0.1; done"
	}
	d.open("run echo one; " + wait("a") + "; echo two; " + wait("b") + "\nbackground echo three; " + wait("c") + "; echo four\nsay Done.")
	shown("one\n")
	d.Machine.Root("touch " + d.Machine.Home + "/a")
	shown("one\ntwo\n")
	d.Machine.Root("touch " + d.Machine.Home + "/b")
	d.answered("Done.")
	steps := d.steps(d.turns()[0].ID)
	shown("three\n") // the end of the turn is not its own
	d.Machine.Root("touch " + d.Machine.Home + "/c")
	d.until("its end", func() bool { return len(d.agent().Tasks) == 0 })
	for i, want := range []string{"one\ntwo", "three\nfour\n"} {
		if got, err := d.host.Step(t.Context(), steps[i].ID); err != nil || got.Output != want || got.Cut {
			t.Errorf("in the end it printed %q, cut %v, %v", got.Output, got.Cut, err)
		}
	}
	if now, _ := d.live.Snapshot(); len(now) != 0 {
		t.Errorf("it still shows %+v", now)
	}
}

// What was before it was made shorter is told of no more, and what is known stays
// known without a process.
func TestHowLongItsConversationIs(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, d *desk) {
		d.open("context 120000\nsay Long.")
		d.answered("Long.")
		want := driver.Context{Tokens: 120000, Window: 200000, Limit: 160000}
		if d.vendor == "antigravity" {
			want.Limit = 0
		}
		d.until("the length", func() bool { return d.agent().Context == want })
		d.Machine.Root("pkill -KILL -u " + d.Machine.User + " -x 'codex|claude|agy|pi'")
		d.say("say Again.")
		d.answered("Again.")
		if got := d.agent().Context; got != want {
			t.Errorf("a new process has it as %+v", got)
		}
		d.say("compact\nsay Short.")
		d.answered("Short.")
		d.until("the length after that", func() bool { return d.agent().Context.Tokens == 21000 })
	})
}

func TestAVendorsProgramFails(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, d *desk) {
		d.open("fail limit")
		d.awaitTurns("failed(limit)")
		d.say("die")
		d.until("the program to die", func() bool { return strings.HasPrefix(d.did(), "failed(limit)|failed(ended)") })
		d.say("say Fine.")
		d.answered("Fine.")
		found, _, err := d.host.LookAround(t.Context(), d.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range found {
			if s.Failure != "" || !s.Installed || !s.SignedIn || len(s.Models) < 2 || s.Version == "" {
				t.Errorf("there is %+v", s)
			}
		}
	})
}

// Agents may ask in a loop, and the vendors count how often they are asked.
func TestAQuotaIsNotAskedForAgain(t *testing.T) {
	d := withVendors(t, "claude")
	d.Give(d.ID, d.Agent, space.Authorized)
	home := d.Machine.Home + "/.fake-coding"
	stands := func(settings string) {
		d.Machine.Root("mkdir -p " + home + " && echo '" + settings + "' > " + home + "/settings.json && chown -R " + d.Machine.User + " " + home)
	}
	ask := func() (time.Time, driver.Account) {
		t.Helper()
		all, err := d.host.Accounts(t.Context(), d.Agent)
		if err != nil || len(all) != 1 || len(all[0].Found) != len(codingagent.Vendors) {
			t.Fatalf("there is %+v %v", all, err)
		}
		return all[0].Found[1].At, all[0].Found[1].Account
	}
	asked := func(times int) {
		t.Helper()
		if n := strings.Count(d.Machine.Root("cat "+home+"/quotas"), "claude"); n != times {
			t.Errorf("Claude Code was asked %d times, not %d", n, times)
		}
	}
	stands("{}")
	first, a := ask()
	if len(a.Windows) != 3 || a.Plan != "max" {
		t.Errorf("it has %+v", a)
	}
	d.clock.Advance(4 * time.Minute)
	if at, again := ask(); !at.Equal(first) || !reflect.DeepEqual(again, a) {
		t.Errorf("asked again it has %+v of %s", again, at)
	}
	asked(1)

	stands(`{"claude": {"refuses": "429 Too Many Requests"}}`)
	d.clock.Advance(2 * time.Minute)
	for range 2 {
		if at, a := ask(); a.Unknown != driver.ReasonTooOften || !at.Equal(start.Add(6*time.Minute)) {
			t.Errorf("refused it has %+v of %s", a, at)
		}
		d.clock.Advance(time.Minute)
	}
	asked(2)
}

// The user is told of the program in a room wherever it works, but only for as long as it
// may work there, and the vendor is asked no more often for it than it has to be.
func TestThePagesAreToldOfAProgram(t *testing.T) {
	t.Parallel()
	for name, own := range map[string]bool{"own": true, "shared": false} {
		t.Run(name, func(t *testing.T) {
			ctx, d := t.Context(), withVendors(t, "claude")
			d.met()
			d.Give(d.ID, d.Agent, map[bool]space.Mode{true: space.Exclusive, false: space.Authorized}[own])
			home := d.Machine.Home + "/.fake-coding"
			stands := func(settings string) {
				d.Machine.Root("mkdir -p " + home + " && echo '" + settings + "' > " + home + "/settings.json && chown -R " + d.Machine.User + " " + home)
			}
			d.brings(own, "say One.")
			d.wakes(1, "One.")
			ask := func(again bool, asked int) (codingagent.Account, driver.Reason) {
				t.Helper()
				a, why, err := d.host.AccountIn(ctx, d.room, again)
				if err != nil {
					t.Fatal(err)
				}
				if n := strings.Count(d.Machine.Root("cat "+home+"/quotas"), "claude"); n != asked {
					t.Errorf("Claude Code was asked %d times, not %d", n, asked)
				}
				return a, why
			}
			first, why := ask(false, 1)
			if len(first.Windows) != 3 || why != "" {
				t.Errorf("it has %+v, %s", first, why)
			}
			ask(true, 1)
			d.clock.Advance(2 * time.Minute)
			ask(false, 1)
			if a, _ := ask(true, 2); !a.At.After(first.At) {
				t.Errorf("asked again it is of %s", a.At)
			}
			// Once it is used up, what was found before is wrong.
			d.sayTo("fail limit", "claude")
			d.until("the quota to be used up", func() bool { turns := d.turns(); return turns[len(turns)-1].Problem != nil })
			last, _ := ask(false, 3)
			// What is known stays, with why there is nothing newer.
			stands(`{"claude": {"refuses": "429 Too Many Requests"}}`)
			d.clock.Advance(6 * time.Minute)
			for range 2 {
				if a, why := ask(true, 4); why != driver.ReasonTooOften || !reflect.DeepEqual(a, last) {
					t.Errorf("refused it has %+v, %s", a, why)
				}
				d.clock.Advance(2 * time.Minute)
			}

			if s, err := d.host.Found(ctx, d.room); err != nil || s.Vendor != "claude" || len(s.Models) < 2 {
				t.Errorf("found %+v, %v", s, err)
			}
			if own {
				if err := d.rooms.Remove(ctx, d.room, d.Agent); err != nil {
					t.Fatal(err)
				}
			} else if err := d.ChangeGrant(ctx, d.ID, d.Agent, space.Exclusive, ""); err != nil {
				t.Fatal(err)
			}
			if a, _, err := d.host.AccountIn(ctx, d.room, false); !errors.Is(err, space.ErrNotFound) {
				t.Errorf("where it may not work any more it has %+v, %v", a, err)
			}
		})
	}
}

// The user installs the vendors' own programs and signs in with them, in an agent's own
// Space as well: with a code, or in a terminal in which that runs, which goes once it is
// done.
func TestInstallingAndSigningIn(t *testing.T) {
	d := withVendors(t, "codex")
	d.Give(d.ID, d.Agent, space.Exclusive)
	ctx, home := t.Context(), d.Machine.Home+"/.fake-coding"
	d.Machine.Root("mkdir -p " + home + ` && echo '{"codex": {"signed_out": true}, "claude": {"signed_out": true}}' > ` + home + "/settings.json && chown -R " + d.Machine.User + " " + home)
	stands := func(i int) codingagent.Program {
		t.Helper()
		found, err := d.host.Programs(ctx, d.ID, false)
		if err != nil || len(found) != len(codingagent.Vendors) {
			t.Fatalf("there is %+v %v", found, err)
		}
		return found[i]
	}
	if codex, claude := stands(0), stands(1); codex.SignedIn || !codex.ByCode || claude.SignedIn || claude.ByCode {
		t.Fatalf("at first Codex is %+v and Claude Code %+v", codex, claude)
	}

	// The program takes the file away as soon as it is there, so it comes there whole.
	enter := func(what string) {
		d.Machine.Root("cd " + home + " && echo " + what + " > entering && chown " + d.Machine.User + " entering && mv entering code-entered")
	}
	for range 2 {
		c, err := d.host.BeginSignIn(ctx, d.ID, "codex")
		if err != nil || c.Code != "FAKE-CODE1" || c.URL != "https://vendor.example/device" || c.Over {
			t.Fatalf("the code is %+v %v", c, err)
		}
	}
	enter("no")
	d.until("the code to have failed", func() bool { c := stands(0).Code; return c != nil && c.Over && c.Failed != "" })
	if c, err := d.host.BeginSignIn(ctx, d.ID, "codex"); err != nil || c.Over {
		t.Fatalf("another code is %+v %v", c, err)
	}
	enter("yes")
	d.until("Codex to be signed in", func() bool { now := stands(0); return now.SignedIn && now.Code == nil })
	if _, err := d.host.BeginSignIn(ctx, d.ID, "claude"); !errors.Is(err, codingagent.ErrInvalid) {
		t.Errorf("Claude Code has no code, but %v", err)
	}

	own, err := d.OwnTerminal(d.ID).Open(ctx, nil, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	// does has the user do something in a terminal, and says how many are left of it once
	// somebody has looked how the program stands.
	does := func(what codingagent.Doing, types string) int {
		t.Helper()
		at, err := d.host.Terminal(d.ID, what, "claude")
		if err != nil {
			t.Fatal(err)
		}
		one, err := at.Open(ctx, nil, 80, 24)
		if err != nil || one.ID == own.ID {
			t.Fatalf("the terminal is %+v %v", one, err)
		}
		time.Sleep(300 * time.Millisecond) // what it said is not lost, should it be over by now
		page, over, said := space.TerminalPage{Page: "page", Stream: uuid.NewString()}, space.TerminalState(""), ""
		err = at.Follow(ctx, one.ID, space.TerminalFollow{TerminalPage: page, Count: 1}, func(e space.TerminalEvent) error {
			over = e.Over
			if e.Output != nil {
				said += string(e.Output.Data)
			}
			if e.CaughtUp && types != "" {
				return at.Write(ctx, one.ID, page, 1, []byte(types))
			}
			return nil
		})
		if err != nil || over != space.TerminalExited || said == "" {
			t.Fatalf("it is over: %q %v, after %q", over, err, said)
		}
		stands(1)
		left, err := at.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range left {
			if err := at.End(ctx, l.ID); err != nil {
				t.Error(err)
			}
		}
		return len(left)
	}
	// What the vendor's installer would do, which nobody is asked for here.
	bin := d.Machine.Home + "/.local/bin/"
	installer := func(script string) {
		d.Machine.Root("cat > " + bin + "curl <<'END'\n#!/bin/sh\necho '" + script + "'\nEND\nchmod 755 " + bin + "curl")
	}
	d.Machine.Root("mv " + bin + "claude " + bin + "kept")
	installer("echo There is no room left.")
	if left := does(codingagent.Installing, ""); left != 1 || stands(1).Installed {
		t.Errorf("where nothing was installed %d terminals are left, and it is %+v", left, stands(1))
	}
	installer("cp " + bin + "kept " + bin + "claude; echo Installed.")
	if left := does(codingagent.Installing, ""); left != 0 || !stands(1).Installed || stands(1).SignedIn {
		t.Errorf("once it is installed %d terminals are left, and it is %+v", left, stands(1))
	}
	if left := does(codingagent.SigningIn, "right\r"); left != 0 || !stands(1).SignedIn {
		t.Errorf("once somebody signed in %d terminals are left, and it is %+v", left, stands(1))
	}
	if left, err := d.OwnTerminal(d.ID).List(ctx); err != nil || len(left) != 1 || left[0].State != space.TerminalRunning {
		t.Errorf("the user's own terminal is %+v %v", left, err)
	}
}
