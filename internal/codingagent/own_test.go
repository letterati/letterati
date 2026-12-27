package codingagent_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

// met makes the desk's agent one that is awake, and has met the user.
func (d *desk) met() {
	d.T.Helper()
	d.joined()
	if _, err := dbq.New(d.Pool).PutUser(d.T.Context(), dbq.PutUserParams{ID: uuid.New(), Now: start}); err != nil {
		d.T.Fatal(err)
	}
}

// brings has the agent open a room with a coding agent in its own Space, or in
// one it shares with the user.
func (d *desk) brings(own bool, text string) codingagent.Standing {
	d.T.Helper()
	return d.bringsTo("", own, text)
}

func (d *desk) bringsTo(directory string, own bool, text string) codingagent.Standing {
	d.T.Helper()
	ctx := d.T.Context()
	stands, maker, err := d.host.Prepare(ctx, codingagent.Place{Agent: d.Agent, Space: d.ID, Directory: directory, Own: own, Vendor: d.vendor, Language: "en"})
	if err != nil {
		d.T.Fatal(err)
	}
	c := rooms.Call{Agent: d.Agent, ID: uuid.NewString(), Now: d.clock.Now(), User: "Kim", Self: "you"}
	if err := d.Pool.QueryRow(ctx, "SELECT main_conversation_id FROM agents WHERE person_id = $1", d.Agent).Scan(&c.Conversation); err != nil {
		d.T.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, d.Pool, func(tx pgx.Tx) error {
		res, err := c.OpenCoding(ctx, tx, "The door", d.vendor, text, maker(ctx, own))
		if err == nil && res.Refused {
			err = errors.New(res.Say)
		}
		return err
	}); err != nil {
		d.T.Fatal(err)
	}
	if err := d.Pool.QueryRow(ctx, "SELECT conversation_id FROM members WHERE coding_agent_id IS NOT NULL").Scan(&d.room); err != nil {
		d.T.Fatal(err)
	}
	d.Bell.Ring()
	return stands
}

// atWork says whether its process is there on the machine.
func (d *desk) atWork() bool {
	d.T.Helper()
	return d.Machine.Root("pgrep -u "+d.Machine.User+" -f '[t]oy/session' || true") != ""
}

// It works in the agent's own Space for as long as that agent has it to itself and
// is in the room, and goes on when that is so again.
func TestInAnAgentsOwnSpace(t *testing.T) {
	t.Parallel()
	pause := func(since string) func(*desk) error {
		return func(d *desk) error {
			d.exec("UPDATE agents SET awake_at = now(), dormant_since = " + since)
			d.Bell.Ring()
			return nil
		}
	}
	for name, way := range map[string]struct {
		problem    string
		shut, open func(*desk) error
	}{
		"removed": {codingagent.ProblemLeft,
			func(d *desk) error { return d.rooms.Remove(d.T.Context(), d.room, d.Agent) },
			func(d *desk) error { return d.rooms.Invite(d.T.Context(), d.room, d.Agent) }},
		"paused": {codingagent.ProblemLeft, pause("now()"), pause("NULL")},
		"taken back": {codingagent.ProblemTaken,
			func(d *desk) error { return d.Revoke(d.T.Context(), d.ID, d.Agent) },
			func(d *desk) error { return d.Grant(d.T.Context(), d.ID, d.Agent, space.Exclusive, "") }},
		"shared": {codingagent.ProblemTaken,
			func(d *desk) error { return d.ChangeGrant(d.T.Context(), d.ID, d.Agent, space.Authorized, "") },
			func(d *desk) error { return d.ChangeGrant(d.T.Context(), d.ID, d.Agent, space.Exclusive, "") }},
	} {
		for _, busy := range []bool{true, false} {
			t.Run(name+map[bool]string{true: ", in a turn", false: ", at rest"}[busy], func(t *testing.T) {
				d := newDesk(t)
				d.met()
				d.Give(d.ID, d.Agent, space.Exclusive)
				text := "now; One."
				if busy {
					text = "now; hold"
				}
				d.brings(true, text)
				if a := d.agent(); !a.Own || !a.Free {
					t.Errorf("it came as %+v", a)
				}
				if busy {
					d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
				} else {
					d.wakes(1, "One.")
				}
				if !d.atWork() {
					t.Error("there is no process")
				}
				// Another note changes nothing.
				if err := d.ChangeGrant(t.Context(), d.ID, d.Agent, space.Exclusive, "Yours."); err != nil {
					t.Fatal(err)
				}
				if d.Bell.Ring(); d.count(running) != 1 || !d.atWork() {
					t.Error("a note ended it")
				}

				if err := way.shut(d); err != nil {
					t.Fatal(err)
				}
				d.until("the process to end", func() bool { return d.count(running) == 0 && !d.atWork() })
				if p := d.agent().Problem; p == nil || p.Kind != way.problem {
					t.Errorf("its problem is %+v", p)
				}
				if turn := d.turns()[0]; len(d.turns()) != 1 || busy && turn.State != driver.Stopped || !busy && turn.State != driver.Done {
					t.Errorf("there was %s", d.did())
				}
				d.until("its commands to be forgotten", func() bool { return d.count("SELECT count(*) FROM space_commands WHERE ending") == 0 })
				d.sayTo("now; Two.", "claude")
				d.run()
				d.passes("a while", func() bool { return d.clock.Now().Sub(start).Minutes() > 2 })
				if len(d.turns()) != 1 || d.count(running) != 0 {
					t.Error("something was asked of it all the same")
				}

				if err := way.open(d); err != nil {
					t.Fatal(err)
				}
				d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: Two.") })
				if d.agent().Problem != nil {
					t.Error("it has a problem still")
				}
			})
		}
	}
}

// What was to be ended while the machine was away is ended once it is back.
func TestAnOwnSpaceIsTakenWhileAway(t *testing.T) {
	d := newDesk(t)
	d.met()
	d.Give(d.ID, d.Agent, space.Exclusive)
	d.brings(true, "now; hold")
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	d.Wire.Silence(true)
	d.Wire.Cut()
	d.until("the machine to be away", func() bool { return d.agent().Away })
	if err := d.rooms.Remove(t.Context(), d.room, d.Agent); err != nil {
		t.Fatal(err)
	}
	d.until("the turn to end", func() bool { return d.agent().Turn == nil })
	if !d.atWork() {
		t.Fatal("there is nothing left to end")
	}
	d.Wire.Silence(false)
	d.until("the process to end", func() bool { return !d.atWork() })
}

// Nothing a page can ask for reaches a Space that an agent has to itself, whatever
// goes on there for a coding agent, nor what was found there once it is shared. What
// is seen of where the coding agent works is in TestWhereItWorksInAnOwnSpace.
func TestThePagesSeeNothingOfAnOwnSpace(t *testing.T) {
	d := newDesk(t)
	d.met()
	d.Give(d.ID, d.Agent, space.Exclusive)
	d.Machine.Root("mkdir " + d.Machine.Home + "/secret")
	closed := func(when string) {
		t.Helper()
		ctx := t.Context()
		_, _, look := d.host.LookAround(ctx, d.ID, false)
		_, _, again := d.host.LookAround(ctx, d.ID, true)
		_, list := d.host.Directories(ctx, d.ID, "~")
		opening := codingagent.Opening{ID: uuid.New(), Space: d.ID, Vendor: "claude", Text: "x"}
		other := d.NewAgent()
		d.exec("UPDATE agents SET awake_at = $2 WHERE person_id = $1", other, start)
		if err := d.rooms.Open(ctx, rooms.Opening{ID: opening.ID, With: []uuid.UUID{other}, Text: "Hello."}); err != nil {
			t.Fatal(err)
		}
		for what, err := range map[string]error{
			"look": look, "look again": again, "list": list,
			"open": d.host.Open(ctx, codingagent.Opening{ID: uuid.New(), Space: d.ID, Vendor: "claude", Text: "x"}),
			"join": d.host.Join(ctx, opening.ID, codingagent.Opening{ID: uuid.New(), Space: d.ID, Vendor: "claude"}),
		} {
			if !errors.Is(err, space.ErrExclusive) {
				t.Errorf("%s: %s: %v", when, what, err)
			}
		}
	}
	closed("before")
	if stands := d.brings(true, "now; hold"); stands.Version != "toy 1" {
		t.Errorf("she found %+v", stands)
	}
	closed("after she looked there")
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	closed("while it works there")
	var process string
	if err := d.Pool.QueryRow(t.Context(), "SELECT process_id FROM coding_agents").Scan(&process); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ForUser().Process(t.Context(), d.ID, process); !errors.Is(err, space.ErrExclusive) {
		t.Errorf("the user's own include it: %v", err)
	}
	if list, err := d.As(d.Agent).Processes(t.Context(), d.ID); err != nil || len(list) != 0 {
		t.Errorf("her commands are %+v %v", list, err)
	}
	// What a page is told of it was found when it came.
	if found, in, err := d.host.Found(t.Context(), d.room); err != nil || in != d.ID || found.Vendor != "claude" || found.Version != "toy 1" {
		t.Errorf("found %+v in %s, %v", found, in, err)
	}

	if err := d.ChangeGrant(t.Context(), d.ID, d.Agent, space.Authorized, ""); err != nil {
		t.Fatal(err)
	}
	d.until("its end there", func() bool {
		return d.count(running) == 0 && d.count("SELECT count(*) FROM space_commands WHERE ending") == 0
	})
	looks := func() int { return d.count("SELECT count(*) FROM space_commands WHERE by_user") }
	before := looks()
	_, recent, err := d.host.LookAround(t.Context(), d.ID, false)
	if err != nil || len(recent) != 0 {
		t.Errorf("once it is shared the page is told of %v %v", recent, err)
	}
	if looks() == before {
		t.Error("the page is told what she found")
	}
}

// Another agent's way there, or a coding agent's of another room, is none.
func TestOnlyTheOneInTheRoomWorksThere(t *testing.T) {
	d := newDesk(t)
	d.met()
	d.Give(d.ID, d.Agent, space.Exclusive)
	bob := d.NewAgent()
	if _, _, err := d.host.Prepare(t.Context(), codingagent.Place{Agent: bob, Space: d.ID, Own: true, Vendor: "claude"}); !errors.Is(err, space.ErrNotFound) {
		t.Errorf("another agent looks there: %v", err)
	}
	if _, _, err := d.host.Prepare(t.Context(), codingagent.Place{Agent: d.Agent, Space: d.ID, Vendor: "claude"}); !errors.Is(err, space.ErrExclusive) {
		t.Errorf("as if it were shared: %v", err)
	}
	d.brings(true, "now; One.")
	d.wakes(1, "One.")
	if err := d.rooms.Remove(t.Context(), d.room, d.Agent); err != nil {
		t.Fatal(err)
	}
	if err := d.rooms.Invite(t.Context(), d.room, bob); err == nil {
		t.Fatal("one that is not awake came")
	}
	d.exec("UPDATE agents SET awake_at = $1", start)
	if err := d.rooms.Invite(t.Context(), d.room, bob); err != nil {
		t.Fatal(err)
	}
	if p := d.agent().Problem; p == nil || p.Kind != codingagent.ProblemLeft {
		t.Errorf("beside an agent that does not have the Space its problem is %+v", p)
	}
	d.exec("UPDATE coding_agents SET own = false, standing = NULL")
	if p := d.agent().Problem; p == nil || p.Kind != codingagent.ProblemExclusive {
		t.Errorf("one that was never let in has the problem %+v", p)
	}
}

// Whether it asks is settled by where it works, and by nobody else.
func TestWhoLoosensWhat(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		own  bool
		not  string
		free bool
	}{"own": {true, "", true}, "own, as root": {true, "not as root", false}, "shared": {false, "", false}} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t)
			d.met()
			d.drivers["claude"] = held{toy{}, c.not}
			d.run()
			d.Give(d.ID, d.Agent, map[bool]space.Mode{true: space.Exclusive, false: space.Authorized}[c.own])
			d.brings(c.own, "now; settings")
			if a := d.agent(); a.Free != c.free || a.Own != c.own {
				t.Fatalf("it came as %+v", a)
			}
			ctx := t.Context()
			if err := d.host.Change(ctx, d.room, driver.Settings{Model: "big", Effort: "low", Free: c.free}); err != nil {
				t.Errorf("another model: %v", err)
			}
			err := d.host.Change(ctx, d.room, driver.Settings{Model: "small", Free: !c.free})
			if c.own != errors.Is(err, codingagent.ErrInvalid) || !c.own && err != nil {
				t.Errorf("another permission: %v", err)
			}
			if a := d.agent(); a.Free != (c.free != !c.own) || c.own && a.Model != "big" {
				t.Errorf("then it is %+v", a)
			}
			if err := d.host.Change(ctx, uuid.New(), driver.Settings{}); !errors.Is(err, codingagent.ErrNone) {
				t.Errorf("in no such room: %v", err)
			}
		})
	}
}

// held is a program that says why it cannot be let free.
type held struct {
	toy
	why string
}

func (h held) Look(run driver.Run) (driver.Standing, error) {
	s, err := h.toy.Look(run)
	s.NotFree = h.why
	return s, err
}

// joins has the page bring one into a room that is there.
func (d *desk) joins(id, room uuid.UUID) error {
	return d.host.Join(d.T.Context(), room, codingagent.Opening{ID: id, Space: d.ID, Vendor: d.vendor, Settings: driver.Settings{Model: "m"}, Language: "en"})
}

func TestItComesIntoARoom(t *testing.T) {
	d := newDesk(t)
	d.met()
	ctx := t.Context()
	d.room = uuid.New()
	if err := d.rooms.Open(ctx, rooms.Opening{ID: d.room, With: []uuid.UUID{d.Agent}, Text: "The key is under the mat."}); err != nil {
		t.Fatal(err)
	}
	d.ada("I shall remember.")
	d.exec("DELETE FROM pending_wakes")
	id := uuid.New()
	for range 2 { // sent twice it is one
		if err := d.joins(id, d.room); err != nil {
			t.Fatal(err)
		}
	}
	// The same when the machine is away by then.
	if err := d.host.Join(ctx, d.room, codingagent.Opening{ID: id, Space: uuid.New(), Vendor: d.vendor}); err != nil {
		t.Errorf("the same again: %v", err)
	}
	if err := d.joins(uuid.New(), d.room); !errors.Is(err, rooms.ErrNobody) {
		t.Errorf("a second one: %v", err)
	}
	if a := d.agent(); a.ID != id || a.Model != "m" || a.Own {
		t.Errorf("there is %+v", a)
	}
	if got := d.talk(); got != "Kim: The key is under the mat.|It: I shall remember.|joined" {
		t.Errorf("they said %s", got)
	}
	// It does nothing, and nobody wakes; and what the user says to nobody is hers.
	d.sayTo("Is it dry?", "")
	d.run()
	if d.count("SELECT count(*) FROM pending_wakes") != 1 || d.count(running) != 0 || len(d.turns()) != 0 {
		t.Error("somebody began")
	}
	d.ada("Yes.")
	d.sayTo("now; Fetch it.", "claude")
	d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: Fetch it.") })
	heard := d.left("heard")
	if want := "[You_have_just_come_into_this_room._This_was_said_here_last,_in_order_of_time,_and_room_history_has_what_was_said_before_that.]" +
		"__[the_user]_The_key_is_under_the_mat.__[Ada]_I_shall_remember.__[the_user_→_Ada]_Is_it_dry?__[Ada]_Yes.__[That_was_before._This_is_said_to_you_now]__[the_user_→_you]_now;_Fetch_it."; heard[0] != want {
		t.Errorf("it heard %s", heard[0])
	}
	d.sayTo("now; And back.", "claude")
	d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: And back.") })
	if heard = d.left("heard"); heard[1] != "[the_user_→_you]_now;_And_back." {
		t.Errorf("then it heard %s", heard[1])
	}
	// Now it has something to lose.
	d.rests()
	d.Machine.Root("rm " + d.Machine.Home + "/toy/session-*")
	d.sayTo("now; Who am I?", "claude")
	d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: Who am I?") })
	heard = d.left("heard")
	if got := heard[len(heard)-1]; !strings.HasPrefix(got, "[You_have_worked_in_this_room_before,") {
		t.Errorf("without its session it heard %s", got)
	}
	if !strings.Contains(d.did(), "notice/done") {
		t.Errorf("nothing tells that it lost it: %s", d.did())
	}
}

// One that has taken nothing has lost nothing, however often the core or its
// program was started before, and it hears the user's next words where no agent is.
func TestItHasJustComeWhateverHappened(t *testing.T) {
	d := newDesk(t)
	d.met()
	ctx := t.Context()
	d.room = uuid.New()
	if err := d.rooms.Open(ctx, rooms.Opening{ID: d.room, With: []uuid.UUID{d.Agent}, Text: "The key is under the mat."}); err != nil {
		t.Fatal(err)
	}
	if err := d.rooms.Remove(ctx, d.room, d.Agent); err != nil {
		t.Fatal(err)
	}
	if err := d.joins(uuid.New(), d.room); err != nil {
		t.Fatal(err)
	}
	d.run()
	// A session was opened, and is gone before it was told anything.
	d.exec(`UPDATE coding_agents SET session_id = 'none', state = '{"settings": {}}'`)
	d.say("now; Hello.")
	d.until("an answer", func() bool { return strings.HasSuffix(d.talk(), "It: Hello.") })
	if got := d.left("heard"); len(got) != 1 || !strings.HasPrefix(got[0], "[You_have_just_come_into_this_room.") || !strings.Contains(got[0], "[The_user]_The_key_is_under_the_mat.") {
		t.Errorf("it heard %v", got)
	}
	if strings.Contains(d.did(), "notice") {
		t.Errorf("it is said to have lost something: %s", d.did())
	}
}

func TestWhereNoneCanCome(t *testing.T) {
	d := newDesk(t)
	d.met()
	bob := d.NewAgent()
	d.exec("UPDATE persons SET name = 'Bob' WHERE id = $1", bob)
	d.exec("UPDATE agents SET awake_at = $1", start)
	ctx := t.Context()
	open := func(with ...uuid.UUID) uuid.UUID {
		t.Helper()
		id := uuid.New()
		if err := d.rooms.Open(ctx, rooms.Opening{ID: id, With: with, Text: "Hello."}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	archived := open(d.Agent)
	if err := d.rooms.Archive(ctx, archived); err != nil {
		t.Fatal(err)
	}
	var home uuid.UUID
	if err := d.Pool.QueryRow(ctx, "SELECT main_conversation_id FROM agents WHERE person_id = $1", d.Agent).Scan(&home); err != nil {
		t.Fatal(err)
	}
	for name, room := range map[string]uuid.UUID{"with two agents": open(d.Agent, bob), "archived": archived, "at home": home, "nowhere": uuid.New()} {
		if err := d.joins(uuid.New(), room); !errors.Is(err, rooms.ErrNobody) {
			t.Errorf("%s: %v", name, err)
		}
	}
	room := open(d.Agent)
	for name, c := range map[string]struct {
		o    codingagent.Opening
		want error
	}{
		"no id":        {codingagent.Opening{Space: d.ID, Vendor: "claude"}, codingagent.ErrInvalid},
		"no vendor":    {codingagent.Opening{ID: uuid.New(), Space: d.ID}, codingagent.ErrInvalid},
		"no Space":     {codingagent.Opening{ID: uuid.New(), Space: uuid.New(), Vendor: "claude"}, space.ErrNotFound},
		"no directory": {codingagent.Opening{ID: uuid.New(), Space: d.ID, Vendor: "claude", Directory: "~/none"}, codingagent.ErrNoDirectory},
	} {
		if err := d.host.Join(ctx, room, c.o); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := d.count("SELECT count(*) FROM coding_agents"); n != 0 {
		t.Errorf("%d are there", n)
	}
	// Two pages at once bring one.
	done := make(chan error, 2)
	for range 2 {
		go func() {
			done <- d.host.Join(context.WithoutCancel(ctx), room, codingagent.Opening{ID: uuid.New(), Space: d.ID, Vendor: "claude"})
		}()
	}
	if got := []error{<-done, <-done}; slices.Index(got, nil) < 0 || !errors.Is(errors.Join(got...), rooms.ErrNobody) {
		t.Errorf("two at once: %v", got)
	}
}

// Where its program cannot be let free any more, it asks from then on: nobody but
// the machine could change that.
func TestItCannotBeFreeAnyMore(t *testing.T) {
	d := withVendors(t, "claude")
	d.met()
	d.Give(d.ID, d.Agent, space.Exclusive)
	d.brings(true, "ask echo one\nsay One.")
	d.wakes(1, "One.")
	d.Machine.Root("mkdir -p " + d.Machine.Home + "/.fake-coding && echo '{\"claude\": {\"not_free\": true}}' > " + d.Machine.Home + "/.fake-coding/settings.json && chown -R " + d.Machine.User + " " + d.Machine.Home + "/.fake-coding")
	d.rests()
	d.ada("say Two.", "Claude Code")
	if turn := d.wakes(2, ""); turn.Problem != driver.ProblemNotFree {
		t.Errorf("it is told as %+v", turn)
	}
	if a := d.agent(); a.Free || !a.Own {
		t.Errorf("then it is %+v", a)
	}
	d.ada("ask echo three\nsay Three.", "Claude Code")
	d.until("a request", func() bool { return len(d.agent().Requests) == 1 })
	if err := d.host.Answer(t.Context(), d.agent().Requests[0].ID, driver.Approve, ""); err != nil {
		t.Fatal(err)
	}
	d.wakes(3, "Three.")
}
