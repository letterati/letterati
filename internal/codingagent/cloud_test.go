package codingagent_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	kibotos "github.com/felinics/kibotos-sdk/sdks/go"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/spacetest"
	"github.com/letterati/letterati/internal/testdocker"
)

// TestAMachineThatStops: a turn keeps it, also one that waits for the user, and a
// program that only waits for the next word does not. That word starts the machine,
// and the conversation goes on.
func TestAMachineThatStops(t *testing.T) {
	t.Parallel()
	f := spacetest.InCloud(t)
	d := newDeskAt(t, f, f.Moving)
	d.Rent("Cloud")
	if err := d.Revoke(t.Context(), d.ID, d.Agent); err != nil {
		t.Fatal(err)
	}
	stands := func(what string, runs int, status kibotos.WorkspaceStatus) {
		t.Helper()
		d.until(what, func() bool { m := d.Cloud.All()[0]; return m.Runs == runs && m.Status == status })
	}
	said := func(text string) {
		t.Helper()
		d.until(text+" is answered", func() bool { return strings.HasSuffix(d.talk(), "Kim: "+text+"|It: "+text) })
	}
	for _, vendor := range []string{"codex", "antigravity", "pi"} {
		d.drivers[vendor] = toy{} // what fails is not remembered
	}
	d.open("one")
	said("one")
	if _, err := d.host.LookAround(t.Context(), d.ID, false); err != nil {
		t.Fatal(err)
	}
	asleep := func(runs int) {
		t.Helper()
		d.Await(space.StateStopped)
		stands("the machine to stop", runs, kibotos.WorkspaceStatusStopped)
	}
	d.Pass(45 * time.Minute)
	asleep(1)
	if d.agent().Away {
		t.Error("the page says that it is not connected")
	}
	// A page that is opened starts nothing.
	if found, err := d.host.LookAround(t.Context(), d.ID, false); err != nil || len(found) == 0 {
		t.Errorf("found %+v, %v", found, err)
	}
	if w, err := d.host.Workplace(t.Context(), d.room); err != nil || w.Sight != codingagent.SightStopped {
		t.Errorf("its workplace is %+v, %v", w, err)
	}
	if _, _, err := d.host.Browse(t.Context(), d.room, "", "", false); !errors.Is(err, space.ErrNotConnected) {
		t.Errorf("its files: %v", err)
	}
	stands("the machine to be left alone", 1, kibotos.WorkspaceStatusStopped)
	d.say("two")
	said("two")
	stands("the machine to run", 2, kibotos.WorkspaceStatusAvailable)

	// It stops with the program on it, which is not told.
	if err := d.SetEnabled(t.Context(), d.ID, false); err != nil {
		t.Fatal(err)
	}
	stands("the machine to be switched off", 2, kibotos.WorkspaceStatusStopped)
	d.Pass(45 * time.Minute)
	if err := d.SetEnabled(t.Context(), d.ID, true); err != nil {
		t.Fatal(err)
	}
	asleep(2)
	// Nor is it started to give up a program whose state this version of Letterati cannot
	// read.
	d.stop()
	if n := d.count("SELECT count(*) FROM coding_agents WHERE process_id <> ''"); n != 1 {
		t.Fatalf("%d programs were on it", n)
	}
	d.exec("UPDATE coding_agents SET state = '\"another\"'")
	d.run()
	d.until("the program to be given up", func() bool { return d.count("SELECT count(*) FROM coding_agents WHERE process_id = ''") == 1 })
	d.Pass(time.Minute)
	stands("the machine to be left alone still", 2, kibotos.WorkspaceStatusStopped)
	d.say("three")
	said("three")
	stands("the machine to run again", 3, kibotos.WorkspaceStatusAvailable)
	if n := d.count("SELECT count(DISTINCT session_id) FROM coding_agents WHERE session_id <> ''"); n != 1 {
		t.Errorf("there are %d sessions", n)
	}

	d.say("hold")
	d.until("a turn", func() bool { a := d.agent(); return a.Turn != nil && a.Turn.At != nil })
	d.Pass(2 * time.Hour)
	stands("the machine to go on in a turn", 3, kibotos.WorkspaceStatusAvailable)
	d.say("ask this")
	d.until("a request", func() bool { return d.count("SELECT count(*) FROM coding_requests WHERE state = 'waiting'") == 1 })
	d.Pass(2 * time.Hour)
	stands("the machine to go on while it waits", 3, kibotos.WorkspaceStatusAvailable)

	if got := strings.TrimSpace(testdocker.Run(t, "exec", d.Cloud.All()[0].Container, "sh", "-c", "ls ~/toy | grep -c session; cat ~/toy/heard")); got != "1\none\ntwo\nthree\nhold\nask this" {
		t.Errorf("there is %q", got)
	}
}

// TestARoomIsOpenedWhileItsMachineIsStopped: nobody waits for the machine where work was
// done before, and what was said first is not lost over that.
func TestARoomIsOpenedWhileItsMachineIsStopped(t *testing.T) {
	t.Parallel()
	f := spacetest.InCloud(t)
	d := newDeskAt(t, f, f.Moving)
	d.Rent("Cloud")
	if err := d.Revoke(t.Context(), d.ID, d.Agent); err != nil {
		t.Fatal(err)
	}
	d.open("one")
	d.until("the first answer", func() bool { return d.talk() == "Kim: one|It: one" })
	d.Pass(45 * time.Minute)
	d.Await(space.StateStopped)

	places, err := d.host.RecentPlaces(t.Context())
	if err != nil || len(places) != 1 || places[0].Space != d.ID {
		t.Fatalf("of late %+v, %v", places, err)
	}
	d.room = uuid.New()
	o := codingagent.Opening{ID: d.room, Space: d.ID, Directory: places[0].Directory, Vendor: d.vendor, Text: "two", TZ: "Asia/Shanghai", Language: "en"}
	if err := d.host.Open(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	if !d.Asleep(d.ID) {
		t.Error("it waited for the machine")
	}
	d.until("the second answer", func() bool { return d.talk() == "Kim: two|It: two" })
}
