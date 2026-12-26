package codingagent_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/codingagent/codingtest"
	"github.com/letterati/letterati/internal/codingagent/driver"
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

func (d *desk) process() (id string) {
	d.T.Helper()
	if err := d.Pool.QueryRow(context.Background(), "SELECT process_id FROM coding_agents c JOIN members m ON m.coding_agent_id = c.id WHERE m.conversation_id = $1", d.room).Scan(&id); err != nil {
		d.T.Fatal(err)
	}
	return id
}

func TestAConversationWithAVendorsProgram(t *testing.T) {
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
		for range 40 {
			d.clock.Advance(time.Second)
			time.Sleep(25 * time.Millisecond)
		}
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
	each(t, func(t *testing.T, d *desk) {
		d.joined()
		d.openWith("run sleep 3\nsay one")
		d.nudge()
		d.works()
		d.sayTo("say two", "Ada")
		d.nudge()
		for range 40 {
			d.clock.Advance(time.Second)
			time.Sleep(25 * time.Millisecond)
		}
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
	each(t, func(t *testing.T, d *desk) {
		answer := func(how driver.Verdict, reason string) {
			t.Helper()
			d.until("a request", func() bool { return len(d.agent().Requests) == 1 })
			if err := d.host.Answer(t.Context(), d.agent().Requests[0].ID, how, reason); err != nil {
				t.Fatal(err)
			}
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
	})
}

func TestAVendorsProgramIsStoppedOrGone(t *testing.T) {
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

func TestAVendorsProgramFails(t *testing.T) {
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

// As TestACoreIsKilledAtAnyMoment, with what the vendors' programs say.
func TestACoreIsKilledWhileAVendorsProgramWorks(t *testing.T) {
	const kills = 28
	for vendor := range codingtest.Vendors {
		var survived atomic.Int32
		for n := range int32(kills) {
			t.Run(fmt.Sprintf("%s after %d", vendor, n+1), func(t *testing.T) {
				d := withVendors(t, vendor)
				d.stop()
				d.open("run echo one >> log\nask echo two >> log\nsay First.")
				k := &killer{}
				k.left.Store(n + 1)
				d.core = d.traced(k)
				killed := make(chan struct{})
				k.kill = sync.OnceFunc(func() {
					close(killed)
					go d.stop()
				})
				d.run()
				first, said := true, 1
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
						_ = d.host.Answer(context.Background(), a.Requests[0].ID, driver.Approve, "") // again if it was killed
					}
					if said == 1 && len(turns) == 1 && turns[0].Ended != nil {
						said++
						d.say("run echo three >> log\nrun sleep 0.5")
					}
					if said == 2 && len(turns) == 2 && a.Turn != nil && a.Turn.Steps > 1 {
						said++
						d.say("run echo four >> log\nsay Last.")
					}
					if len(turns) >= 2 && a.Turn == nil && said == 2 {
						said++ // it was too quick
						d.say("run echo four >> log\nsay Last.")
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
				log := strings.Join(strings.Fields(d.Machine.Root("cat "+d.Machine.Home+"/log")), " ")
				if log != "one two three four" {
					t.Errorf("it ran %s\n%s", log, d.did())
				}
				if got := d.talk(); strings.Count(got, "It: Last.") != 1 || !strings.HasSuffix(got, "It: Last.") || strings.Count(got, "It: First.") != 1 {
					t.Errorf("they said %s", got)
				}
				if did := d.did(); strings.Contains(did, "running") {
					t.Errorf("it did %s", did)
				}
				if n := d.count("SELECT count(*) FROM coding_steps WHERE kind = 'command'"); n != 5 {
					t.Errorf("%d commands: %s", n, d.did())
				}
			})
		}
		t.Cleanup(func() {
			if survived.Load() == 0 {
				t.Errorf("%s: there are more than %d transactions", vendor, kills)
			}
		})
	}
}
