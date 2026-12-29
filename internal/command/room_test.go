package command_test

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/codingagent/codingtest"
	"github.com/letterati/letterati/internal/command"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

// TestRoomPlace: a room works in the directory that an agent of it says there, once, and
// nothing but a room does. What runs there is listed for the agent that ran it alone.
func TestRoomPlace(t *testing.T) {
	b := newBench(t)
	ada, eve := b.somebody("Ada", "ada"), b.somebody("Eve", "eve")
	b.Attach()
	b.Give(b.ID, ada.ID, space.Authorized)
	b.Give(b.ID, eve.ID, space.Authorized)
	host := codingagent.New(codingagent.Options{Pool: b.Pool, Clock: clock.Real{}, Log: slog.New(slog.DiscardHandler), Bell: b.Bell, Spaces: b.Manager, Rooms: rooms.New(b.Pool, clock.Real{}, b.Bell), Drivers: codingtest.Vendors})
	b.commands.Handle("room", command.Room(command.Rooms{Pool: b.Pool, Clock: clock.Real{}, Bell: b.Bell, Host: host}))
	b.commands.Handle("process", command.Process(b.tools))

	id, there := b.room(false, ada, eve)
	_, old := b.room(true, ada)
	home := b.Machine.Home
	for _, step := range []struct {
		line   string
		in     int
		code   int
		output string
	}{
		{"letterati room", 0, 1, "say letterati room place"},
		{"letterati room place /tmp", 1, 1, "only a room can work in a directory"},
		{"letterati room place /tmp", 2, 1, "only a room can work in a directory"},
		{"letterati room place nowhere", 0, 1, "there is no directory " + home + "/nowhere"},
		{"mkdir -p work && cd work && letterati room place", 0, 0, "This room works in " + home + "/work from now on."},
		{"letterati room place work", 0, 0, "This room works in " + home + "/work"},
		{"letterati room place /tmp", 0, 1, "this room works in " + home + "/work already"},
	} {
		member := there[0]
		switch step.in {
		case 1:
			member = ada.Member
		case 2:
			member = old[0]
		}
		if c := b.runs(ada, member, step.line); c.ExitCode != step.code || !strings.Contains(c.Output, step.output) {
			t.Errorf("%s: %d %q", step.line, c.ExitCode, c.Output)
		}
	}
	if at, err := rooms.PlaceOf(t.Context(), b.Pool, id); err != nil || at.Space != b.ID || at.Directory != home+"/work" {
		t.Errorf("it works in %+v, %v", at, err)
	}

	c := b.runs(ada, there[0], "letterati process list")
	if got := cells(c.Output); c.ExitCode != 0 || !strings.HasPrefix(got, "ID|Status|Ran for|Command\nprocess_") || !strings.Contains(got, "|running|") || !strings.Contains(got, "|ended with exit code 1|") {
		t.Errorf("listed %d %q", c.ExitCode, got)
	}
	if c := b.runs(eve, there[1], "letterati process list"); strings.Contains(c.Output, "place") || strings.Count(c.Output, "process_") != 1 {
		t.Errorf("another sees %q", c.Output)
	}
}
