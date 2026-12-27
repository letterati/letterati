package codingagent_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/space"
)

// types opens a terminal in the desk's room and types there what runs a program that
// can be told from the others.
func (d *desk) types(as string) (id uuid.UUID) {
	d.T.Helper()
	ctx, cancel := context.WithCancel(d.T.Context())
	defer cancel()
	opened, err := d.host.OpenTerminal(ctx, d.room, "", 80, 24)
	if err != nil {
		d.T.Fatal(err)
	}
	all, err := d.host.Terminals(ctx, d.room)
	if err != nil {
		d.T.Fatal(err)
	}
	page := space.TerminalPage{Page: "page", Stream: "one"}
	done := errors.New("done")
	err = all.Follow(ctx, opened.ID, space.TerminalFollow{TerminalPage: page, Count: 1}, func(e space.TerminalEvent) error {
		if !e.CaughtUp {
			return nil
		}
		if err := all.Write(ctx, opened.ID, page, 1, []byte(as+"bash -c 'trap \"\" HUP; exec -a typed-"+d.Machine.User+" sleep 600'\n")); err != nil {
			return err
		}
		return done
	})
	if !errors.Is(err, done) {
		d.T.Fatal(err)
	}
	d.until("what was typed to run", d.typed)
	return opened.ID
}

func (d *desk) typed() bool {
	return d.Machine.Root("pgrep -f '^[t]yped-"+d.Machine.User+"' || true") != ""
}

// What the user is logged in to on their machine is not handed on with it: it ends
// before an agent has the machine to itself, or that agent does not get it.
func TestTerminalsEndBeforeAMachineIsGiven(t *testing.T) {
	d := newDesk(t)
	home, ctx, rules := d.project(), t.Context(), "/etc/sudoers.d/"+d.Machine.User
	// So that what root runs is in the terminal's own session, as with an older sudo.
	d.Machine.Root("echo 'Defaults:" + d.Machine.User + " !use_pty' >>" + rules)
	d.openIn(home+"/project", "now; One.")
	other := d.room
	d.openIn(home+"/project", "now; Two.")
	id := d.types("sudo -n ")

	theirs, err := d.host.Terminals(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	page := space.TerminalPage{Page: "page", Stream: "two"}
	for what, err := range map[string]error{
		"end":    theirs.End(ctx, id),
		"write":  theirs.Write(ctx, id, page, 1, []byte("x")),
		"follow": theirs.Follow(ctx, id, space.TerminalFollow{TerminalPage: page, Count: 1, Take: true}, func(space.TerminalEvent) error { return nil }),
	} {
		if !errors.Is(err, space.ErrNotFound) {
			t.Errorf("%s from another room: %v", what, err)
		}
	}
	if list, err := theirs.List(ctx); err != nil || len(list) != 0 {
		t.Errorf("another room has %+v, %v", list, err)
	}

	// An agent more that shares the machine is no reason to end anything.
	if err := d.Grant(ctx, d.ID, d.Agent, space.Authorized, ""); err != nil {
		t.Fatal(err)
	}
	stays := func(why string) {
		t.Helper()
		if err := d.ChangeGrant(ctx, d.ID, d.Agent, space.Exclusive, ""); !errors.Is(err, space.ErrTerminalLeft) {
			t.Errorf("%s: %v", why, err)
		}
		if gs, err := d.As(d.Agent).Spaces(ctx); err != nil || len(gs) != 1 || gs[0].Mode != space.Authorized || !d.typed() {
			t.Errorf("%s: it has %+v, %v; typed: %v", why, gs, err, d.typed())
		}
	}
	d.Machine.Root("mv " + rules + " /root/" + d.Machine.User)
	stays("what only root can end")
	d.Machine.Root("mv /root/" + d.Machine.User + " " + rules)
	if err := d.SetEnabled(ctx, d.ID, false); err != nil {
		t.Fatal(err)
	}
	d.Await(space.StateDisabled)
	stays("not connected")
	if err := d.SetEnabled(ctx, d.ID, true); err != nil {
		t.Fatal(err)
	}
	d.Await(space.StateConnected)

	if err := d.ChangeGrant(ctx, d.ID, d.Agent, space.Exclusive, ""); err != nil {
		t.Fatal(err)
	}
	if n := d.count("SELECT count(*) FROM terminals"); d.typed() || n != 0 {
		t.Errorf("what was typed runs: %v, terminals: %d", d.typed(), n)
	}
	if _, err := d.host.OpenTerminal(ctx, d.room, "", 80, 24); err == nil {
		t.Error("a room opened a terminal on a machine that an agent has to itself")
	}
}

// Nor does what they are logged in to in an agent's own Space stay there when that
// changes, or when the coding agent that the agent brought may not work there any more.
func TestTerminalsEndWithAnOwnSpace(t *testing.T) {
	t.Parallel()
	for name, shut := range map[string]func(*desk) error{
		"taken back": func(d *desk) error { return d.Revoke(d.T.Context(), d.ID, d.Agent) },
		"shared":     func(d *desk) error { return d.ChangeGrant(d.T.Context(), d.ID, d.Agent, space.Authorized, "") },
		"deleted": func(d *desk) error {
			_, err := d.Delete(d.T.Context(), d.ID)
			return err
		},
		"removed": func(d *desk) error {
			err := d.rooms.Remove(d.T.Context(), d.room, d.Agent)
			d.TidySoon(d.ID)
			d.until("what was typed to end", func() bool { return !d.typed() })
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t)
			d.met()
			d.Give(d.ID, d.Agent, space.Exclusive)
			d.bringsTo(d.project()+"/project", true, "now; One.")
			d.wakes(1, "One.")
			id := d.types("sudo -n ")
			if err := shut(d); err != nil {
				t.Fatal(err)
			}
			if d.typed() {
				t.Error("what was typed still runs")
			}
			if all, err := d.host.Terminals(t.Context(), d.room); err == nil {
				if err := all.End(t.Context(), id); err == nil {
					t.Error("the room still reaches it")
				}
			}
		})
	}
}
