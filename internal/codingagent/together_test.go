package codingagent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

// joined makes the desk's agent one that is awake. No runner wakes it here: what
// is asked is whether it would.
func (d *desk) joined() {
	d.T.Helper()
	d.exec("UPDATE persons SET name = 'Ada' WHERE id = $1", d.Agent)
	d.exec("UPDATE agents SET awake_at = $2 WHERE person_id = $1", d.Agent, start)
}

func (d *desk) exec(sql string, args ...any) {
	d.T.Helper()
	if _, err := d.Pool.Exec(context.Background(), sql, args...); err != nil {
		d.T.Fatal(err)
	}
}

// openWith opens a room with the agent, for which the first message is.
func (d *desk) openWith(text string) {
	d.T.Helper()
	d.room = uuid.New()
	if err := d.host.Open(d.T.Context(), codingagent.Opening{ID: d.room, Space: d.ID, Vendor: d.vendor, Agent: d.Agent, Text: text, TZ: "Asia/Shanghai", Language: "en"}); err != nil {
		d.T.Fatal(err)
	}
}

// ada is what the agent says; it goes on as if it had rested.
func (d *desk) ada(text string, to ...string) rooms.Result {
	d.T.Helper()
	c := rooms.Call{Agent: d.Agent, Conversation: d.room, ID: uuid.NewString(), Now: d.clock.Now(), User: "Kim", Self: "you"}
	var res rooms.Result
	if err := pgx.BeginFunc(d.T.Context(), d.Pool, func(tx pgx.Tx) (err error) {
		if err = tx.QueryRow(d.T.Context(), "SELECT id FROM members WHERE conversation_id = $1 AND person_id = $2", d.room, d.Agent).Scan(&c.Member); err != nil {
			return err
		}
		res, err = c.Say(d.T.Context(), tx, []rooms.Saying{{Text: text}}, to)
		return err
	}); err != nil {
		d.T.Fatal(err)
	}
	d.Bell.Ring()
	return res
}

// woken is how often there was something for the agent to wake for, and what
// was the last: the text, or how a turn stands that ended without one.
func (d *desk) woken() (int, string, events.Turn) {
	d.T.Helper()
	rows, err := d.Pool.Query(context.Background(), `SELECT e.payload, e.kind FROM deliveries d JOIN members m ON m.id = d.member_id JOIN events e ON e.id = d.event_id
		JOIN members a ON a.id = e.author_id WHERE m.person_id = $1 AND d.wakes AND a.coding_agent_id IS NOT NULL ORDER BY e.id`, d.Agent)
	if err != nil {
		d.T.Fatal(err)
	}
	var (
		n       int
		last    string
		turn    events.Turn
		payload []byte
		kind    string
	)
	if _, err := pgx.ForEachRow(rows, []any{&payload, &kind}, func() error {
		n++
		turn = events.Turn{}
		if kind == events.KindTurn {
			last = ""
			return json.Unmarshal(payload, &turn)
		}
		var m events.Message
		err := json.Unmarshal(payload, &m)
		last, turn = m.Text, *m.Turn
		return err
	}); err != nil {
		d.T.Fatal(err)
	}
	return n, last, turn
}

func (d *desk) wakes(n int, last string) events.Turn {
	d.T.Helper()
	var turn events.Turn
	d.until(fmt.Sprintf("%d reasons to wake, the last of them %q", n, last), func() bool {
		var got int
		var text string
		got, text, turn = d.woken()
		return got == n && text == last
	})
	return turn
}

// Whoever asked is answered, and what else was said comes along.
func TestAnAgentHandsOver(t *testing.T) {
	d := newDesk(t)
	d.joined()
	d.openWith("Ada, see to the door.")
	d.clock.Advance(time.Minute)
	d.ada("I will.")
	if d.count(running) != 0 || len(d.turns()) != 0 {
		t.Error("it began for what is not for it")
	}

	d.ada("now; step one; Done.", "Claude Code")
	turn := d.wakes(1, "Done.")
	if turn.ID != d.turns()[0].ID.String()[:8] || turn.State != "done" || turn.Commands != 0 {
		t.Errorf("the turn is told as %+v", turn)
	}
	heard := d.left("heard")
	if want := "[This_was_said_in_the_room_since_you_were_last_spoken_to,_in_order_of_time._It_is_here_for_you_to_know,_and_asks_nothing_of_you.]" +
		"__[the_user_→_Ada]_Ada,_see_to_the_door.__[Ada]_I_will.__[That_was_before._This_is_said_to_you_now]__[Ada_→_you]_now;_step_one;_Done."; heard[0] != want {
		t.Errorf("it heard %s", heard[0])
	}
	if n := d.count("SELECT count(*) FROM deliveries d JOIN members m ON m.id = d.member_id WHERE m.coding_agent_id IS NOT NULL AND d.state <> 'handled'"); n != 0 {
		t.Errorf("%d are not dealt with", n)
	}

	// The user asks, and only they are answered; what begins by itself after
	// that answers them too.
	d.sayTo("now; later; For Kim.", "claude")
	d.until("the answers", func() bool { return strings.HasSuffix(d.talk(), "It: For Kim.|It: by itself") })
	d.wakes(1, "Done.")

	// Both ask, one while it works for the other.
	d.sayTo("now; hold", "claude")
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	d.ada("too; later; For both.", "claude code")
	d.wakes(3, "by itself")
	found, _, err := events.Before(t.Context(), d.Pool, d.room, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if to, err := found[0].Members(); err != nil || len(to) != 2 {
		t.Errorf("it is for %v %v", to, err)
	}
	if n := d.count("SELECT count(*) FROM events WHERE kind = 'turn'"); n != 0 {
		t.Errorf("%d turns are told by themselves", n)
	}
}

// sayTo is what the user says to one of them, or to nobody in particular.
func (d *desk) sayTo(text, to string) {
	d.T.Helper()
	said := rooms.Said{Conversation: d.room, ID: uuid.New(), Text: text, TZ: "Asia/Shanghai"}
	switch to {
	case "claude":
		said.To = []uuid.UUID{d.agent().ID}
	case "Ada":
		said.To = []uuid.UUID{d.Agent}
	}
	if err := pgx.BeginFunc(d.T.Context(), d.Pool, func(tx pgx.Tx) error { return rooms.Say(d.T.Context(), tx, said, d.clock.Now()) }); err != nil {
		d.T.Fatal(err)
	}
	d.Bell.Ring()
}

// An agent never waits in vain, but for one that the user has stopped.
func TestATurnWithoutALastWord(t *testing.T) {
	d := newDesk(t)
	d.joined()
	d.openWith("Ada, see to the door.")
	d.ada("now; die", "Claude Code")
	turn := d.wakes(1, "")
	if turn.State != "failed" || turn.Problem != driver.ProblemEnded || turn.Detail != "it hurts" {
		t.Errorf("it failed as %+v", turn)
	}
	d.ada("now; step one; settings", "Claude Code") // it has none, and so nothing to say
	if turn = d.wakes(2, ""); turn.State != "done" || turn.ID == "" {
		t.Errorf("it ended as %+v", turn)
	}
	if got := d.talk(); strings.Count(got, "It: ") != 2 || strings.Contains(got, "turn") {
		t.Errorf("the page has %s", got)
	}
	if list, err := d.rooms.List(t.Context(), false); err != nil || list[0].Unread != 2 { // what the agent said
		t.Errorf("in the list %+v %v", list, err)
	}

	// The user stops it, and speaks on before it has.
	d.ada("now; stubborn; hold", "Claude Code")
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	d.stopRoom()
	d.sayTo("Ada, leave it.", "")
	d.passes("the end of the stop", func() bool { return !d.agent().Stopping })
	d.wakes(0, "") // what the agent has not seen does not wake it either

	// What waits when the user stops it does not begin a turn later, but comes
	// along with what does.
	d.Wire.Silence(true)
	d.Wire.Cut()
	d.until("the machine to be away", func() bool { return d.agent().Away })
	d.ada("Oil it.", "Claude Code")
	d.stopRoom()
	d.sayTo("Ada, not that either.", "")
	d.Wire.Silence(false)
	d.until("the machine to be back", func() bool { return !d.agent().Away })
	d.rests()
	if n := len(d.turns()); n != 3 {
		t.Errorf("%d turns: what was said before the stop began one", n)
	}
	d.sayTo("now; Go on.", "claude")
	d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: Go on.") })
	heard := d.left("heard")
	if got := heard[len(heard)-1]; !strings.Contains(got, "[the_user_→_Ada]_Ada,_leave_it.__[Ada_→_you]_Oil_it.__[the_user_→_Ada]_Ada,_not") {
		t.Errorf("it heard %s", got)
	}
	d.wakes(0, "")
	// The user waits for nothing but that.
	d.rests()
	if all, theirs := len(d.turns()), d.count("SELECT count(*) FROM coding_turns WHERE asked_by_user"); all != 4 || theirs != 1 {
		t.Errorf("%d of %d turns are what the user asked for", theirs, all)
	}
}

// What keeps it from beginning is told once, and again when it is tried again.
func TestATurnThatCannotBegin(t *testing.T) {
	d := newDesk(t)
	d.joined()
	d.Machine.Root("mkdir " + d.Machine.Home + "/work && chown " + d.Machine.User + " " + d.Machine.Home + "/work")
	d.room = uuid.New()
	if err := d.host.Open(t.Context(), codingagent.Opening{ID: d.room, Space: d.ID, Vendor: d.vendor, Agent: d.Agent, Directory: "~/work", Text: "Hello.", Language: "en"}); err != nil {
		t.Fatal(err)
	}
	d.Machine.Root("rmdir " + d.Machine.Home + "/work")
	d.ada("now; one", "Claude Code")
	turn := d.wakes(1, "")
	if turn.State != events.TurnUnbegun || turn.Problem != driver.ProblemDirectory || !strings.HasSuffix(turn.Detail, "/work") || turn.ID != "" {
		t.Errorf("it is told as %+v", turn)
	}
	d.run()
	d.ada("I see.")
	d.ada("now; two", "Claude Code")
	d.wakes(2, "")
	d.Machine.Root("mkdir " + d.Machine.Home + "/work && chown " + d.Machine.User + " " + d.Machine.Home + "/work")
	d.sayTo("It is there again.", "Ada")
	d.wakes(4, "two") // what waited is done now, one after another

	// The Space is taken away, while it works and while something waits.
	d.ada("now; hold", "Claude Code")
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	// Its process is ended some time before the Space is somebody else's.
	d.exec("CREATE FUNCTION slowly() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(1); RETURN NEW; END $$")
	d.exec("CREATE TRIGGER slowly BEFORE INSERT ON space_grants FOR EACH ROW EXECUTE FUNCTION slowly()")
	d.Give(d.ID, d.NewAgent(), space.Exclusive)
	if turn = d.wakes(5, ""); turn.State != "stopped" || turn.Problem != codingagent.ProblemExclusive {
		t.Errorf("it is told as %+v", turn)
	}
	if res := d.ada("now; three", "Claude Code"); res.Say != "room_coding_shut" || !res.Refused {
		t.Errorf("handed over all the same: %+v", res)
	}
}

// The words of an agent that wait for the machine do not wait for a Space that
// is gone.
func TestTheSpaceGoesBeforeATurnBegins(t *testing.T) {
	d := newDesk(t)
	d.joined()
	d.openWith("Hello.")
	d.Wire.Silence(true)
	d.Wire.Cut()
	d.until("the machine to be away", func() bool { return d.agent().Away })
	d.ada("now; one", "Claude Code")
	d.exec("DELETE FROM spaces")
	d.Bell.Ring()
	if turn := d.wakes(1, ""); turn.State != events.TurnUnbegun || turn.Problem != codingagent.ProblemGone {
		t.Errorf("it is told as %+v", turn)
	}
}

// One that is taken out ends there and then, whatever it was at, though its machine is
// away: its credential opens nothing, and the agent that waits is told. Another one that
// comes begins with what was said.
func TestACodingAgentIsTakenOut(t *testing.T) {
	d := newDesk(t)
	d.joined()
	d.openWith("Ada, see to the door.")
	d.ada("now; step one; ask it", "Claude Code")
	d.until("a request", func() bool { return len(d.agent().Requests) == 1 })
	first, credential := d.credential()
	d.ada("And the window.", "Claude Code")
	d.Wire.Silence(true)
	d.Wire.Cut()
	d.until("the machine to be away", func() bool { return d.agent().Away })
	if err := d.rooms.Remove(t.Context(), d.room, first); err != nil {
		t.Fatal(err)
	}
	if a, err := d.host.Call(t.Context(), space.Call{Space: d.ID, Credential: credential, ID: uuid.NewString(), Tool: "room_say", Arguments: json.RawMessage(`{"text":"Hi."}`)}); err != nil || !a.Failed {
		t.Errorf("it said something still: %+v %v", a, err)
	}
	d.until("both to be told", func() bool { n, _, _ := d.woken(); return n == 2 })
	if turn := d.turns()[0]; turn.State != driver.Stopped || turn.Of != first || d.count("SELECT count(*) FROM coding_requests WHERE state = 'waiting'") != 0 {
		t.Errorf("it left %+v", turn)
	}
	if n := d.count("SELECT count(*) FROM events WHERE kind = 'turn' AND payload->>'problem' = 'removed'"); n != 2 {
		t.Errorf("she was told of %d", n)
	}
	d.Wire.Silence(false)
	d.until("its process to end", func() bool { return d.count("SELECT count(*) FROM space_processes") == 0 })

	d.clock.Advance(time.Minute)
	second := uuid.New()
	if err := d.host.Join(t.Context(), d.room, codingagent.Opening{ID: second, Vendor: d.vendor, Language: "en"}); err != nil {
		t.Fatal(err)
	}
	d.ada("Mine now.", "Claude Code")
	// The program does what it is told in what was said before, too, and asks again.
	d.until("the second to ask", func() bool { a := d.agent(); return a != nil && a.ID == second && len(a.Requests) == 1 })
	heard := d.left("heard")
	if got := heard[len(heard)-1]; len(heard) != 2 || !strings.HasPrefix(got, "[You_have_just_come_into_this_room.") || !strings.Contains(got, "And_the_window.") {
		t.Errorf("the second heard %v", heard)
	}
	if turns := d.turns(); len(turns) != 2 || turns[1].Of != second {
		t.Errorf("the turns are %+v", turns)
	}
}

// A process knows who was there when it began. Another takes its place when that
// has changed, once it rests, and the session goes on.
func TestTheAgentComesAndGoes(t *testing.T) {
	d := newDesk(t)
	d.joined()
	d.open("hold")
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	process := func() string {
		var id string
		if err := d.Pool.QueryRow(t.Context(), "SELECT process_id FROM coding_agents").Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := process()
	d.clock.Advance(time.Second)
	if err := d.rooms.Invite(t.Context(), d.room, d.Agent); err != nil {
		t.Fatal(err)
	}
	d.sayTo("on; hold", "")
	d.until("what is said meanwhile", func() bool { return len(d.left("heard")) == 2 })
	if process() != first {
		t.Error("the process was ended in a turn")
	}
	d.ada("on; One.", "Claude Code")
	d.wakes(1, "One.")
	d.until("the process to end", func() bool { return process() == "" })
	d.ada("now; Two.", "Claude Code")
	d.wakes(2, "Two.")
	second := process()
	d.ada("now; Three.", "Claude Code")
	d.wakes(3, "Three.")
	if process() != second {
		t.Error("the process was ended though nothing has changed")
	}

	// It asked, and is taken out before it is answered.
	d.ada("now; hold", "Claude Code")
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	d.ada("Nothing for you.")
	if err := d.rooms.Remove(t.Context(), d.room, d.Agent); err != nil {
		t.Fatal(err)
	}
	d.sayTo("Four.", "")
	d.until("an answer", func() bool { return strings.Contains(d.talk(), "It: ") && d.agent().Turn == nil })
	d.wakes(3, "Three.")
	d.until("the process to end", func() bool { return process() == "" })
	// From here on it hears the user's very words.
	d.sayTo("Five.", "")
	d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: Five.") })
	heard := d.left("heard")
	if got := heard[len(heard)-2:]; !strings.Contains(got[0], "[Ada]_Nothing_for_you.") || !strings.HasSuffix(got[0], "[the_user]_Four.") || got[1] != "Five." {
		t.Errorf("it heard %v", got)
	}
	if sessions := d.Machine.Root("ls " + d.Machine.Home + "/toy | grep -c session"); strings.TrimSpace(sessions) != "1" {
		t.Errorf("%s sessions", sessions)
	}
}

func (d *desk) nudge() {
	d.T.Helper()
	if err := d.rooms.Nudge(d.T.Context(), d.room, uuid.New(), d.agent().ID, "Asia/Shanghai"); err != nil {
		d.T.Fatal(err)
	}
}

// A nudge brings what was not for it, whatever it is doing, and nobody else reads
// of it.
func TestANudgedCodingAgent(t *testing.T) {
	d := newDesk(t)
	d.joined()
	d.openWith("now; hold; step one")
	d.rests()
	if len(d.turns()) != 0 {
		t.Error("it began for what is not for it")
	}
	d.nudge() // it has not begun yet
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	d.sayTo("on; Two", "Ada")
	d.nudge()
	d.until("an answer", func() bool { return strings.Contains(d.talk(), "It: Two  [That was before.") })
	if n := len(d.turns()); n != 1 {
		t.Errorf("%d turns", n)
	}
	heard := d.left("heard")
	if len(heard) != 2 || !strings.Contains(heard[0], "_order_of_time.]__[the_user_→_Ada]_now;_hold;_step_one__[That_was_before._The_user_nudged_you_now") ||
		!strings.Contains(heard[1], "[the_user_→_Ada]_on;_Two__[That_was_before._The_user_nudged_you_now") {
		t.Errorf("it heard %v", heard)
	}
	d.wakes(0, "") // the user asked, and is answered
	for _, turn := range d.turns() {
		for _, s := range d.steps(turn.ID) {
			if s.Kind == codingagent.Heard {
				t.Errorf("the turn tells of the nudge: %+v", s)
			}
		}
	}

	// With nothing to see it is told just that, and once.
	d.Wire.Silence(true)
	d.Wire.Cut()
	d.until("the machine to be away", func() bool { return d.agent().Away })
	d.nudge()
	d.nudge()
	d.Wire.Silence(false)
	d.until("a second turn", func() bool { return len(d.turns()) == 2 && d.agent().Turn == nil })
	if heard = d.left("heard"); len(heard) != 3 || !strings.HasPrefix(heard[2], "[The_user_nudged_you_now") {
		t.Errorf("it heard %v", heard)
	}

	// What waited when the room was stopped is no reason to begin, and a nudge is.
	d.stopRoom()
	d.sayTo("Ada, a word.", "Ada")
	d.rests()
	d.stopRoom()
	d.nudge()
	d.until("a third turn", func() bool { return len(d.turns()) == 3 && d.agent().Turn == nil })
	if heard = d.left("heard"); !strings.Contains(heard[len(heard)-1], "[the_user_→_Ada]_Ada,_a_word.__[That_was_before._The_user_nudged") {
		t.Errorf("it heard %v", heard)
	}
}

// A nudge is there once whenever the core is killed after it.
func TestACoreIsKilledAfterANudge(t *testing.T) {
	const kills = 14
	var survived atomic.Int32
	for n := range int32(kills) {
		t.Run(fmt.Sprint(n+1), func(t *testing.T) {
			d := newDesk(t)
			d.joined()
			d.openWith("now; step one; One.")
			d.stop()
			d.nudge()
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
				return strings.Contains(d.talk(), "It: One.") && d.agent().Turn == nil &&
					d.count("SELECT count(*) FROM deliveries d JOIN members m ON m.id = d.member_id WHERE m.coding_agent_id IS NOT NULL AND d.state <> 'handled'") == 0
			})
			if first {
				survived.Add(1)
				d.stop()
				d.core.Close()
				d.core = nil
				d.run()
			}
			if heard := d.left("heard"); len(heard) != 1 || strings.Count(d.talk(), "It: One.") != 1 {
				t.Errorf("it heard %v, and they said %s", heard, d.talk())
			}
		})
	}
	t.Cleanup(func() {
		if survived.Load() == 0 {
			t.Errorf("there are more than %d transactions", kills)
		}
	})
}
