package space_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	kibotos "github.com/felinics/kibotos-sdk/sdks/go"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/kibotostest"
	"github.com/letterati/letterati/internal/space/spacetest"
	"github.com/letterati/letterati/internal/testdocker"
)

func inCloud(t *testing.T) *fixture { return &fixture{spacetest.InCloud(t)} }

// rented is a machine that is there and is the agent's own.
func rented(t *testing.T) *fixture {
	t.Helper()
	f := inCloud(t)
	f.Rent("Cloud")
	return f
}

// machine is the only one there is.
func (f *fixture) machine() kibotostest.Machine {
	f.T.Helper()
	all := f.Cloud.All()
	if len(all) != 1 {
		f.T.Fatalf("there are %d machines", len(all))
	}
	return all[0]
}

// awaitMachine waits until the only machine stands like this.
func (f *fixture) awaitMachine(status kibotos.WorkspaceStatus) {
	f.T.Helper()
	eventually(f.T, "the machine is "+string(status), func() bool {
		all := f.Cloud.All()
		return len(all) == 1 && all[0].Status == status
	})
}

// sleeps waits until it is stopped for want of use.
func (f *fixture) sleeps() {
	f.T.Helper()
	f.Await(space.StateStopped)
	f.awaitMachine(kibotos.WorkspaceStatusStopped)
}

// failed waits for a problem of a kind.
func (f *fixture) failed(kind space.ProblemKind) space.Space {
	f.T.Helper()
	var s space.Space
	eventually(f.T, "its problem is "+string(kind), func() bool {
		var err error
		if s, err = f.Get(f.ID); err != nil {
			f.T.Fatal(err)
		}
		return s.State == space.StateFailed && s.Problem.Kind == kind
	})
	return s
}

func (f *fixture) says(command string) string {
	f.T.Helper()
	out, _ := f.follow(f.start(command).ID, 0)
	return strings.TrimSpace(out)
}

func (f *fixture) count(query string, args ...any) (n int) {
	f.T.Helper()
	if err := f.Pool.QueryRow(f.T.Context(), query, args...).Scan(&n); err != nil {
		f.T.Fatal(err)
	}
	return n
}

func (f *fixture) do(what string, err error) {
	f.T.Helper()
	if err != nil {
		f.T.Fatalf("%s: %v", what, err)
	}
}

// TestTheAccount: a key is taken once it does what is needed, which is found out
// without changing anything.
func TestTheAccount(t *testing.T) {
	t.Parallel()
	f := inCloud(t)
	ctx := t.Context()
	if a, err := f.Account(ctx); err != nil || a.Since.IsZero() || a.Spaces != 0 || a.Leaving != 0 {
		t.Errorf("it is %+v, %v", a, err)
	}
	dead := f.Cloud.AddKey(spacetest.Organisation)
	f.Cloud.Kill(dead)
	for what, c := range map[string]struct {
		key  string
		want error
	}{
		"none":              {" ", space.ErrAccountKey},
		"two lines":         {"kb_a\nkb_b", space.ErrAccountKey},
		"unknown":           {"kb_nobodys", space.ErrAccountKey},
		"revoked":           {dead, space.ErrAccountKey},
		"only for reading":  {f.Cloud.AddKey(spacetest.Organisation, kibotostest.Read), space.ErrAccountWrite},
		"only for changing": {f.Cloud.AddKey(spacetest.Organisation, kibotostest.Write), space.ErrAccountRead},
	} {
		if err := f.SetAccount(ctx, c.key); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", what, err, c.want)
		}
	}
	f.Cloud.Leave()
	if err := f.SetAccount(ctx, f.Key); !errors.Is(err, space.ErrAccountAway) {
		t.Errorf("nobody answers: %v", err)
	}
	f.Cloud.Mend()
	if f.Cloud.Made() != 0 || f.Cloud.Asked(kibotostest.Create)+f.Cloud.Asked(kibotostest.Delete) != 0 {
		t.Error("something was changed to find that out")
	}
	// The first one is still there, and works.
	zones, err := f.Zones(ctx)
	if err != nil || len(zones) != 2 || !zones[0].Default || zones[1].Name != "TEST-2" {
		t.Errorf("the zones are %+v, %v", zones, err)
	}
	if n := f.count("SELECT count(*) FROM kibotos_account WHERE position(convert_to($1, 'UTF8') in api_key) > 0", f.Key); n != 0 {
		t.Error("the key can be read in the database")
	}
	if n := f.count("SELECT count(*) FROM kibotos_account"); n != 1 {
		t.Errorf("there are %d accounts", n)
	}

	if err := f.SetFirstInCloud(ctx, true); err != nil {
		t.Fatal(err)
	}
	f.do("remove it", f.RemoveAccount(ctx, 0))
	if a, err := f.Account(ctx); err != nil || !a.Since.IsZero() {
		t.Errorf("removed, it is %+v, %v", a, err)
	}
	if first, err := f.FirstInCloud(ctx); err != nil || first {
		t.Errorf("a new agent's machine is still to be there: %v", err)
	}
	if _, err := f.CreateWorkspace(ctx, "Cloud", "", space.Size{}); !errors.Is(err, space.ErrNoAccount) {
		t.Errorf("a machine without an account: %v", err)
	}
	if err := f.SetFirstInCloud(ctx, true); !errors.Is(err, space.ErrNoAccount) {
		t.Errorf("a new agent's machine there without an account: %v", err)
	}
	if _, err := f.Zones(ctx); !errors.Is(err, space.ErrNoAccount) {
		t.Errorf("the zones without an account: %v", err)
	}
}

// TestAMachineInTheCloud goes through all that the user does with one.
func TestAMachineInTheCloud(t *testing.T) {
	t.Parallel()
	f := inCloud(t)
	ctx := t.Context()
	var log lockedBuffer
	f.Log = io.MultiWriter(t.Output(), &log)
	f.Core(0)
	// These are none of Letterati's, and none of this Space's.
	others := []string{f.Cloud.Add(spacetest.Organisation, "mine", nil), f.Cloud.Add(spacetest.Organisation, "another", map[string]string{"managed-by": "letterati", "letterati.space": uuid.NewString()})}

	if _, err := f.CreateWorkspace(ctx, " ", "", space.Size{}); !errors.Is(err, space.ErrName) {
		t.Errorf("one without a name: %v", err)
	}
	if _, err := f.CreateWorkspace(ctx, "Cloud", "", space.Size{CPUs: -1}); !errors.Is(err, space.ErrSize) {
		t.Errorf("one of no size: %v", err)
	}
	letGo := f.Cloud.Hold(kibotos.WorkspaceStatusCreating)
	id, err := f.CreateWorkspace(ctx, "Cloud", "", space.Size{})
	f.do("make one", err)
	f.ID = id
	if s := f.Await(space.StatePreparing); s.Workspace == nil || s.Workspace.PreparingSince.IsZero() {
		t.Errorf("while it is prepared: %+v", s)
	}
	letGo()
	s := f.Await(space.StateConnected)
	all := f.Cloud.All()
	m := all[len(all)-1]
	if s.Workspace.ID != m.ID || s.Workspace.Zone != "test-1" || s.Workspace.Size != space.UsualSize || s.Workspace.Always || s.Info.User != "agent" {
		t.Errorf("it is %+v, %+v", s.Workspace, s.Info)
	}
	if m.Resources.Vcpus != 2 || m.Resources.MemoryMib != 4096 || m.Resources.DiskMib != 20480 || m.Labels["letterati.space"] != id.String() || m.Labels["managed-by"] != "letterati" {
		t.Errorf("what was asked for is %+v, %v", m.Resources, m.Labels)
	}
	f.Give(id, f.Agent, space.Exclusive)
	if _, err := f.CreateWorkspace(ctx, "cloud", "", space.Size{}); !errors.Is(err, space.ErrNameTaken) {
		t.Errorf("a second one of this name: %v", err)
	}
	if err := f.ConfirmHostKey(ctx, id, ""); !errors.Is(err, space.ErrKind) {
		t.Errorf("confirm a host key: %v", err)
	}
	if err := f.Rebuild(ctx, id); !errors.Is(err, space.ErrKind) {
		t.Errorf("rebuild it: %v", err)
	}
	if err := f.Replace(ctx, id); !errors.Is(err, space.ErrNotGone) {
		t.Errorf("replace one that is there: %v", err)
	}
	f.do("rename it", f.Update(ctx, id, space.Place{Name: "Den"}))
	if err := f.RemoveAccount(ctx, 9); !errors.Is(err, space.ErrAccountInUse) {
		t.Errorf("remove the account: %v", err)
	}

	// The key is in no program's reach there, and nothing listens to the network.
	if got := f.says("{ env; grep -rIl kb_test ~ /tmp /proc/[0-9]*/environ /proc/[0-9]*/cmdline; } 2>/dev/null | grep kb_test"); got != "" {
		t.Errorf("the key is there: %s", got)
	}
	if got := f.says("cat /proc/net/tcp /proc/net/tcp6 | awk '$4 == \"0A\" {print $2}' | grep -v -e ^0100007F -e ^0B00007F"); got != "" {
		t.Errorf("something listens: %s", got)
	}

	// Off means off, and on again it is as it was.
	f.says("echo kept > ~/kept")
	f.do("disable it", f.SetEnabled(ctx, id, false))
	f.Await(space.StateDisabled)
	status := func() kibotos.WorkspaceStatus {
		for _, one := range f.Cloud.All() {
			if one.ID == m.ID {
				return one.Status
			}
		}
		return ""
	}
	eventually(t, "a disabled one is stopped", func() bool { return status() == kibotos.WorkspaceStatusStopped })
	if _, err := f.me().Stat(ctx, id, "~"); !errors.Is(err, space.ErrNotConnected) {
		t.Errorf("a disabled one is used: %v", err)
	}
	f.do("enable it", f.SetEnabled(ctx, id, true))
	f.Await(space.StateConnected)
	if got := f.says("cat ~/kept"); got != "kept" {
		t.Errorf("its files are %q", got)
	}

	if _, err := f.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it is deleted", func() bool { return status() == "" })
	eventually(t, "nothing is left to delete", func() bool { a, err := f.Account(ctx); return err == nil && a.Spaces+a.Leaving == 0 })
	if left := f.Cloud.All(); len(left) != 2 || left[0].ID != others[0] || left[1].ID != others[1] {
		t.Errorf("of the others there are %+v", left)
	}
	if _, err := testdocker.Try("container", "inspect", m.Container); err == nil {
		t.Error("the machine is still there")
	}
	if strings.Contains(log.String(), f.Key) {
		t.Error("the key is in the log")
	}
	f.do("remove the account", f.RemoveAccount(ctx, 0))
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// TestStopsUnused: a machine is stopped half an hour after its last use, and not
// before, and is started by whoever uses it, with its files.
func TestStopsUnused(t *testing.T) {
	t.Parallel()
	f := rented(t)
	ctx := t.Context()
	f.says("echo kept > ~/kept; nohup sleep 100000 >/dev/null 2>&1 &")
	f.Pass(25 * time.Minute)
	if m := f.machine(); m.Status != kibotos.WorkspaceStatusAvailable {
		t.Fatalf("after 25 minutes it is %s", m.Status)
	}
	// A look at it is a use when an agent does it, and none when the user's page does.
	if _, err := f.me().Stat(ctx, f.ID, "~/kept"); err != nil {
		t.Fatal(err)
	}
	f.Pass(25 * time.Minute)
	if m := f.machine(); m.Status != kibotos.WorkspaceStatusAvailable || m.Runs != 1 {
		t.Fatalf("25 minutes after it was used it is %s", m.Status)
	}
	if _, err := f.AsUser().Stat(ctx, f.ID, "~/kept"); err != nil {
		t.Fatal(err)
	}
	f.Pass(7 * time.Minute)
	f.sleeps()
	if g := f.has(f.Agent); g.State != space.StateStopped || !g.Stops {
		t.Errorf("the agent sees %+v", g)
	}

	// Nothing of this starts it, nor does a core that starts, nor time.
	if _, err := f.AsUser().Stat(ctx, f.ID, "~"); !errors.Is(err, space.ErrNotConnected) {
		t.Errorf("the page reads a file there: %v", err)
	}
	if _, err := f.me().Quietly().Stat(ctx, f.ID, "~"); !errors.Is(err, space.ErrNotConnected) {
		t.Errorf("the core looks at it: %v", err)
	}
	if _, err := f.me().Quietly().Find(ctx, f.ID, space.Within{Project: "~"}, "kept", 20); !errors.Is(err, space.ErrNotConnected) {
		t.Errorf("somebody types there: %v", err)
	}
	f.Core(1)
	f.Await(space.StateStopped)
	f.Pass(2 * time.Hour)
	f.sleeps()
	if m := f.machine(); m.Runs != 1 {
		t.Fatalf("it was started %d times", m.Runs)
	}
	if _, err := f.As(uuid.New()).Stat(ctx, f.ID, "~"); !errors.Is(err, space.ErrNotFound) {
		t.Errorf("somebody who does not have it: %v", err)
	}
	if _, err := f.As(uuid.New()).Reach(ctx, f.ID); !errors.Is(err, space.ErrNotFound) || f.machine().Runs != 1 {
		t.Errorf("somebody who does not have it starts it: %v", err)
	}

	if state, err := f.me().Reach(ctx, f.ID); err != nil || state != space.StateConnected {
		t.Fatalf("reached: %s, %v", state, err)
	}
	if got := f.says("cat ~/kept; pgrep -f 'sleep 10000[0]'"); got != "kept" {
		t.Errorf("there is %q", got)
	}
	f.Pass(35 * time.Minute)
	f.sleeps()
	// Whatever it is that uses it, it need not know of this.
	if got := f.says("cat ~/kept"); got != "kept" {
		t.Errorf("there is %q", got)
	}
	f.Pass(35 * time.Minute)
	f.sleeps()
	f.do("start it", f.Start(ctx, f.ID))
	f.Await(space.StateConnected)
	f.Pass(25 * time.Minute)
	if m := f.machine(); m.Status != kibotos.WorkspaceStatusAvailable {
		t.Errorf("25 minutes after the user started it it is %s", m.Status)
	}
	f.Pass(10 * time.Minute)
	f.sleeps()
}

// TestReasonsToRun: a machine goes on for a command in the background, for a coding
// agent that is at work or waits for the user, and when the user wants it to.
func TestReasonsToRun(t *testing.T) {
	t.Parallel()
	f := rented(t)
	ctx := t.Context()
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := f.Pool.Exec(ctx, query, args...)
		f.do(query, err)
	}
	goesOn := func(why string) {
		t.Helper()
		f.Pass(3 * time.Hour)
		if m := f.machine(); m.Status != kibotos.WorkspaceStatusAvailable {
			t.Fatalf("%s: it is %s", why, m.Status)
		}
	}
	runs := f.machine().Runs
	exec("INSERT INTO background_commands (process_id, space_id, space_name, command, member_id, started_at) VALUES ('abcdefgh', $1, 'Cloud', 'make', $2, now())", f.ID, f.Agent)
	goesOn("a command in the background")
	exec("DELETE FROM background_commands")
	f.Pass(35 * time.Minute)
	f.sleeps()

	f.do("have it run always", f.SetAlways(ctx, f.ID, true))
	f.Await(space.StateConnected)
	goesOn("always")
	if g := f.has(f.Agent); g.Stops {
		t.Error("the agent is told that it stops")
	}
	f.Core(0)
	f.Await(space.StateConnected)
	goesOn("always, with another core")
	f.do("have it stop again", f.SetAlways(ctx, f.ID, false))
	f.sleeps()
	if got := f.machine().Runs; got != runs+1 {
		t.Errorf("it was started %d times", got)
	}

	// Many at once start it once.
	var all sync.WaitGroup
	for i := range 20 {
		all.Go(func() {
			if p, err := f.me().Start(ctx, f.ID, space.Command{Command: fmt.Sprintf("echo %d >> ~/all", i)}); err != nil {
				t.Errorf("one of many: %v", err)
			} else if _, err := f.me().Wait(ctx, f.ID, p.ID); err != nil {
				t.Errorf("one of many: %v", err)
			}
		})
	}
	all.Wait()
	if got := f.says("wc -l < ~/all"); got != "20" || f.machine().Runs != runs+2 {
		t.Errorf("%s of them ran, and it was started %d times", got, f.machine().Runs)
	}
}

// TestUsedWhileItStops: whoever comes while it stops waits until it is back, and
// nothing is lost.
func TestUsedWhileItStops(t *testing.T) {
	t.Parallel()
	f := rented(t)
	letGo := f.Cloud.Hold(kibotos.WorkspaceStatusStopping)
	f.Pass(35 * time.Minute)
	f.Await(space.StateStopped)
	f.awaitMachine(kibotos.WorkspaceStatusStopping)
	done := make(chan string, 1)
	go func() {
		p, err := f.me().Start(t.Context(), f.ID, space.Command{Command: "echo here"})
		if err != nil {
			done <- err.Error()
			return
		}
		p, err = f.me().Wait(t.Context(), f.ID, p.ID)
		done <- fmt.Sprintf("%s %v", p.State, err)
	}()
	f.Await(space.StateStarting)
	letGo()
	if got := <-done; got != "exited <nil>" {
		t.Errorf("it ended %s", got)
	}

	// One that takes too long is told so, and it goes on starting.
	f.Pass(35 * time.Minute)
	f.sleeps()
	letGo = f.Cloud.Hold(kibotos.WorkspaceStatusStarting)
	go func() {
		_, err := f.me().Stat(t.Context(), f.ID, "~")
		done <- fmt.Sprint(errors.Is(err, space.ErrStarting) && errors.Is(err, space.ErrNotConnected))
	}()
	f.awaitMachine(kibotos.WorkspaceStatusStarting)
	select {
	case got := <-done:
		t.Fatalf("it did not wait: %s", got)
	case <-time.After(500 * time.Millisecond):
	}
	for len(done) == 0 {
		f.Moving.Advance(10 * time.Second)
		time.Sleep(10 * time.Millisecond)
	}
	if got := <-done; got != "true" {
		t.Error("it was not told that it is starting")
	}
	letGo()
	f.Await(space.StateConnected)
}

// TestBegunAsItStops has things begin at any moment around the one it is stopped at.
func TestBegunAsItStops(t *testing.T) {
	t.Parallel()
	f := rented(t)
	ctx := t.Context()
	for i := range 8 {
		f.Pass(29 * time.Minute)
		over := make(chan struct{})
		go func() {
			defer close(over)
			for range 12 {
				f.Moving.Advance(10 * time.Second)
				time.Sleep(20 * time.Millisecond)
			}
		}()
		time.Sleep(time.Duration(rand.IntN(300)) * time.Millisecond)
		p, err := f.me().Start(ctx, f.ID, space.Command{Command: "sleep 0.2; echo done"})
		if err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
		if p, err = f.me().Wait(ctx, f.ID, p.ID); err != nil || p.State != space.ProcessExited {
			t.Fatalf("round %d: %+v, %v", i, p, err)
		}
		<-over
	}
}

// TestWithoutACore: when Letterati is gone, a machine stops by itself at the latest
// after the hour, or what the organisation allows, and the next core finds that out.
func TestWithoutACore(t *testing.T) {
	t.Parallel()
	for name, limit := range map[string]time.Duration{"an hour": 0, "less": 20 * time.Minute} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := inCloud(t)
			f.Cloud.Limit(spacetest.Organisation, limit)
			f.Rent("Cloud")
			ctx := t.Context()
			p := f.start("sleep 1000")
			_, err := f.Pool.Exec(ctx, "INSERT INTO background_commands (process_id, space_id, space_name, command, member_id, started_at) VALUES ($1, $2, 'Cloud', 'sleep', $3, now())", p.ID, f.ID, f.Agent)
			f.do("put it in the background", err)
			f.Pass(3 * time.Hour)
			if m := f.machine(); m.Status != kibotos.WorkspaceStatusAvailable || m.Runs != 1 {
				t.Fatalf("with a core it is %s", m.Status)
			}
			f.StopCore()
			for range 61 {
				f.Moving.Advance(time.Minute)
			}
			f.awaitMachine(kibotos.WorkspaceStatusStopped)
			// The agent has yet to be told what became of its command.
			f.Core(0)
			f.Await(space.StateConnected)
			if p, err := f.me().Wait(ctx, f.ID, p.ID); err != nil || p.State != space.ProcessLost {
				t.Errorf("the command is %+v, %v", p, err)
			}
		})
	}
}

// TestKilledWhileItIsMade kills the core wherever that can happen, and has answers
// get lost: there is only ever one machine.
func TestKilledWhileItIsMade(t *testing.T) {
	t.Parallel()
	forever := -1
	for name, fault := range map[string]kibotostest.Fault{
		"before it is looked for":                   {On: kibotostest.List, Times: forever},
		"before it is made":                         {On: kibotostest.Create, Times: forever},
		"made, and nobody heard of it":              {On: kibotostest.Create, Done: true, Times: forever},
		"made, and the answer is that nobody knows": {On: kibotostest.Create, Done: true, Times: forever, Status: http.StatusServiceUnavailable, Code: "outcome_unknown", Retryable: true},
		"while it is waited for":                    {On: kibotostest.Wait, Times: forever},
		"before there is a way in":                  {On: kibotostest.Session, Times: forever},
		"while the daemon is put there":             {On: kibotostest.Input, Times: forever},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := inCloud(t)
			f.Cloud.Break(fault)
			before := f.Cloud.Asked(fault.On)
			id, err := f.CreateWorkspace(t.Context(), "Cloud", "test-2", space.Size{CPUs: 1, MemoryMiB: 2048, DiskMiB: 10240})
			f.do("make one", err)
			f.ID = id
			eventually(t, "it comes that far", func() bool { return f.Cloud.Asked(fault.On) > before })
			f.StopCore()
			f.do("rename it", f.Update(t.Context(), id, space.Place{Name: "Den"}))
			f.Cloud.Mend()
			f.Core(0)
			s := f.Await(space.StateConnected)
			if f.Cloud.Made() != 1 || s.Workspace.ID != f.machine().ID || s.Workspace.Zone != "test-2" || s.Workspace.CPUs != 1 {
				t.Errorf("%d were made, and it is %+v", f.Cloud.Made(), s.Workspace)
			}
		})
	}
}

// TestTwoCoresMakeOne: two cores on one database make one machine.
func TestTwoCoresMakeOne(t *testing.T) {
	t.Parallel()
	f := inCloud(t)
	f.Furnish()
	one := f.StopCore
	f.StopCore = nil
	f.Core(0)
	defer one()
	for i := range 3 {
		id, err := f.CreateWorkspace(t.Context(), fmt.Sprint("Cloud ", i), "", space.Size{})
		f.do("make one", err)
		f.ID = id
		f.Await(space.StateConnected)
	}
	if n := f.Cloud.Made(); n != 3 {
		t.Errorf("%d were made for 3 Spaces", n)
	}
}

// TestStoppingAndStartingBrokenOff: with a core killed on the way, or no answer, a
// machine that is to be stopped is stopped, and one that is used starts.
func TestStoppingAndStartingBrokenOff(t *testing.T) {
	t.Parallel()
	for _, done := range []bool{false, true} {
		for _, killed := range []bool{false, true} {
			t.Run(fmt.Sprintf("done %t, killed %t", done, killed), func(t *testing.T) {
				t.Parallel()
				f := rented(t)
				f.says("echo kept > ~/kept")
				brokenOff := func(on string) {
					t.Helper()
					before := f.Cloud.Asked(on)
					f.Cloud.Break(kibotostest.Fault{On: on, Done: done, Times: -1})
					if on == kibotostest.Stop {
						f.Pass(31 * time.Minute)
					} else {
						f.do("start it", f.Start(t.Context(), f.ID))
					}
					eventually(t, "it comes that far", func() bool { return f.Cloud.Asked(on) > before })
					if killed {
						f.StopCore()
						f.Core(0)
					}
					f.Cloud.Mend()
				}
				brokenOff(kibotostest.Stop)
				f.sleeps()
				brokenOff(kibotostest.Start)
				f.Await(space.StateConnected)
				if got := f.says("cat ~/kept"); got != "kept" || f.Cloud.Made() != 1 || f.machine().Runs != 2 {
					t.Errorf("there is %q, %d were made, and it was started %d times", got, f.Cloud.Made(), f.machine().Runs)
				}
			})
		}
	}
}

// TestDeletedForGood: whatever is in the way when a Space is deleted, its machine is
// deleted in the end, and until then the account stays.
func TestDeletedForGood(t *testing.T) {
	t.Parallel()
	gone := func(f *fixture) {
		f.T.Helper()
		eventually(f.T, "the machine is deleted", func() bool {
			f.Moving.Advance(time.Second) // it is tried again after a while only
			return len(f.Cloud.All()) == 0
		})
		eventually(f.T, "nothing is left to delete", func() bool {
			f.Moving.Advance(time.Second)
			return f.count("SELECT count(*) FROM workspace_cleanups") == 0
		})
	}
	kept := func(f *fixture) {
		f.T.Helper()
		if _, err := f.Get(f.ID); !errors.Is(err, space.ErrNotFound) {
			f.T.Errorf("the Space is still there: %v", err)
		}
		if err := f.RemoveAccount(f.T.Context(), 0); !errors.Is(err, space.ErrAccountInUse) {
			f.T.Errorf("the account goes before the machine: %v", err)
		}
	}
	for name, test := range map[string]func(*fixture){
		"the core is killed": func(f *fixture) {
			f.Cloud.Break(kibotostest.Fault{On: kibotostest.Delete, Times: -1})
			_, err := f.Delete(f.T.Context(), f.ID)
			f.do("delete it", err)
			f.StopCore()
			kept(f)
			f.Cloud.Mend()
			f.Core(0)
		},
		"nobody answers": func(f *fixture) {
			f.Cloud.Leave()
			_, err := f.Delete(f.T.Context(), f.ID)
			f.do("delete it", err)
			kept(f)
			f.Cloud.Mend()
		},
		"the key is dead": func(f *fixture) {
			f.Cloud.Kill(f.Key)
			_, err := f.Delete(f.T.Context(), f.ID)
			f.do("delete it", err)
			kept(f)
			eventually(f.T, "the user can read of it", func() bool {
				f.Moving.Advance(time.Second)
				return f.count("SELECT count(*) FROM notices WHERE kind = 'machine' AND space_id = $1 AND details @> '{\"what\": \"deleting\", \"error\": \"api_key\"}' AND details->>'workspace' <> ''", f.ID) == 1
			})
			f.do("enter another", f.SetAccount(f.T.Context(), f.Cloud.AddKey(spacetest.Organisation)))
		},
		"the key is another organisation's": func(f *fixture) {
			f.do("enter another", f.SetAccount(f.T.Context(), f.Cloud.AddKey("theirs")))
			cleaned, err := f.Delete(f.T.Context(), f.ID)
			f.do("delete it", err)
			f.Pass(10 * time.Minute)
			if kept(f); cleaned || len(f.Cloud.All()) != 1 {
				f.T.Error("it is as good as deleted")
			}
			f.do("enter the first", f.SetAccount(f.T.Context(), f.Key))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := rented(t)
			test(f)
			for range 10 {
				f.Moving.Advance(time.Minute)
				time.Sleep(50 * time.Millisecond)
			}
			gone(f)
		})
	}
	t.Run("nobody knows whether it was made", func(t *testing.T) {
		t.Parallel()
		f := inCloud(t)
		f.Cloud.Break(kibotostest.Fault{On: kibotostest.Create, Done: true, Times: -1})
		id, err := f.CreateWorkspace(t.Context(), "Cloud", "", space.Size{})
		f.do("make one", err)
		f.ID = id
		eventually(t, "it was asked for", func() bool { return f.Cloud.Made() == 1 })
		f.StopCore()
		f.Core(0)
		_, err = f.Delete(t.Context(), id)
		f.do("delete it", err)
		f.Cloud.Mend()
		for range 5 {
			f.Moving.Advance(time.Minute)
			time.Sleep(100 * time.Millisecond)
		}
		gone(f)
		if f.Cloud.Made() != 1 {
			t.Errorf("%d were made", f.Cloud.Made())
		}
	})
}

// TestGivenUp: the account can go while machines are still to be deleted, but only
// when the user has said so of as many as there are.
func TestGivenUp(t *testing.T) {
	t.Parallel()
	f := rented(t)
	ctx := t.Context()
	f.do("have it come with the letter", f.SetFirstInCloud(ctx, true))
	f.Cloud.Kill(f.Key)
	_, err := f.Delete(ctx, f.ID)
	f.do("delete it", err)
	if a, err := f.Account(ctx); err != nil || a.Spaces != 0 || a.Leaving != 1 {
		t.Fatalf("the account has %+v, %v", a, err)
	}
	if err := f.RemoveAccount(ctx, 0); !errors.Is(err, space.ErrAccountInUse) || f.count("SELECT count(*) FROM workspace_cleanups") != 1 {
		t.Errorf("without a word it goes: %v", err)
	}
	f.do("give it up", f.RemoveAccount(ctx, 1))
	if a, err := f.Account(ctx); err != nil || !a.Since.IsZero() || f.count("SELECT count(*) FROM workspace_cleanups") != 0 {
		t.Errorf("then there is %+v, %v", a, err)
	}
	if first, err := f.FirstInCloud(ctx); err != nil || first {
		t.Errorf("the next agent still gets one there: %v", err)
	}
	// What was given up is not looked for again with a new key.
	f.do("enter another", f.SetAccount(ctx, f.Cloud.AddKey(spacetest.Organisation)))
	f.Pass(10 * time.Minute)
	if len(f.Cloud.All()) != 1 {
		t.Error("it was deleted all the same")
	}
}

// TestAMachineThatIsGone: nothing is made in its place by itself, a wrong key changes
// nothing, and the user can have another one made.
func TestAMachineThatIsGone(t *testing.T) {
	t.Parallel()
	f := rented(t)
	ctx := t.Context()
	f.says("echo kept > ~/kept")
	first := f.machine().ID

	f.do("enter another organisation's key", f.SetAccount(ctx, f.Cloud.AddKey("theirs")))
	f.failed(space.ProblemGone)
	f.Pass(10 * time.Minute)
	if f.Cloud.Made() != 1 || f.machine().ID != first {
		t.Errorf("%d were made", f.Cloud.Made())
	}
	if state, err := f.me().Reach(ctx, f.ID); err != nil || state != space.StateFailed {
		t.Errorf("used, it is %s, %v", state, err)
	}
	f.do("enter the first key", f.SetAccount(ctx, f.Key))
	f.Await(space.StateConnected)
	if got := f.says("cat ~/kept"); got != "kept" {
		t.Errorf("then there is %q", got)
	}

	// One that has lost its labels is not touched, whatever its id.
	f.Cloud.Relabel(first, "letterati.space", uuid.NewString())
	f.Core(0)
	f.failed(space.ProblemGone)
	stops := f.Cloud.Asked(kibotostest.Stop)
	f.do("disable it", f.SetEnabled(ctx, f.ID, false))
	time.Sleep(300 * time.Millisecond)
	if f.Cloud.Asked(kibotostest.Stop) != stops {
		t.Error("one that is not the Space's was stopped")
	}
	f.Cloud.Relabel(first, "letterati.space", f.ID.String())
	f.do("enable it", f.SetEnabled(ctx, f.ID, true))
	f.Await(space.StateConnected)

	// While it is connected, that is found out on the way in.
	f.do("lose it", f.Cloud.Lose(ctx, first))
	if s := f.Await(space.StateFailed); s.Problem.Kind != space.ProblemGone {
		t.Errorf("the first that is said of it is %v", s.Problem)
	}
	if f.Cloud.Made() != 1 {
		t.Fatal("another one was made by itself")
	}
	f.do("replace it", f.Replace(ctx, f.ID))
	f.Await(space.StateConnected)
	if m := f.machine(); m.ID == first || f.Cloud.Made() != 2 || f.told(f.Agent) != 1 {
		t.Errorf("it is %s, %d were made, and the agent was told %d times", m.ID, f.Cloud.Made(), f.told(f.Agent))
	}
	if got := f.says("cat ~/kept 2>/dev/null; echo new"); got != "new" {
		t.Errorf("on the new one there is %q", got)
	}
}

// TestWhyThereIsNoMachine: each reason is told apart, and what does not pass by
// itself is not asked about over and over.
func TestWhyThereIsNoMachine(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		fault kibotostest.Fault
		want  space.ProblemKind
	}{
		"the key":              {kibotostest.Fault{Status: http.StatusUnauthorized, Code: "unauthenticated"}, space.ProblemAPIKey},
		"a permission":         {kibotostest.Fault{Status: http.StatusForbidden, Code: "permission_denied", Scope: kibotostest.Write}, space.ProblemPermission},
		"a quota":              {kibotostest.Fault{Status: http.StatusForbidden, Code: "quota_exceeded"}, space.ProblemLimit},
		"a suspended one":      {kibotostest.Fault{Status: http.StatusForbidden, Code: "organization_suspended"}, space.ProblemLimit},
		"no room":              {kibotostest.Fault{Status: http.StatusServiceUnavailable, Code: "capacity_unavailable", Retryable: true}, space.ProblemCapacity},
		"no such zone":         {kibotostest.Fault{Status: http.StatusForbidden, Code: "zone_not_permitted"}, space.ProblemPermission},
		"too many calls":       {kibotostest.Fault{Status: http.StatusTooManyRequests, Code: "rate_limited", Retryable: true}, space.ProblemCloud},
		"something was amiss":  {kibotostest.Fault{Status: http.StatusBadRequest, Code: "invalid_request"}, space.ProblemFailed},
		"nobody answers":       {kibotostest.Fault{}, space.ProblemCloud},
		"nobody knows whether": {kibotostest.Fault{Status: http.StatusServiceUnavailable, Code: "outcome_unknown", Retryable: true}, space.ProblemCloud},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := inCloud(t)
			f.Furnish()
			c.fault.On, c.fault.Times = kibotostest.Create, -1
			f.Cloud.Break(c.fault)
			id, err := f.CreateWorkspace(t.Context(), "Cloud", "", space.Size{})
			f.do("make one", err)
			f.ID = id
			s := f.failed(c.want)
			if s.RetryAt.IsZero() || s.Problem.Detail == "" {
				t.Errorf("it is %+v", s)
			}
			if c.want != space.ProblemCloud {
				asked := f.Cloud.Asked(kibotostest.Create)
				if in := s.RetryAt.Sub(f.Clock.Now()); in < 30*time.Second {
					t.Errorf("it is tried again in %s", in)
				}
				time.Sleep(3 * time.Second)
				if f.Cloud.Asked(kibotostest.Create) != asked {
					t.Error("it is asked over and over")
				}
			}
			f.Cloud.Mend()
			f.do("try again", f.Retry(t.Context(), id))
			f.Await(space.StateConnected)
			if f.Cloud.Made() != 1 {
				t.Errorf("%d were made", f.Cloud.Made())
			}
		})
	}
}

// TestAStreamThatBreaks: with much going both ways at once, a line that is cut costs
// nothing, and output that is lost for good is noticed and got again another way.
func TestAStreamThatBreaks(t *testing.T) {
	t.Parallel()
	const size = 24 << 20
	for name, breaks := range map[string]func(*fixture){
		"cut":                    func(f *fixture) { f.Cloud.Cut() },
		"cut, and a piece lost":  func(f *fixture) { f.Cloud.DropOutput(1); f.Cloud.Cut() },
		"an answer to input":     func(f *fixture) { f.Cloud.Break(kibotostest.Fault{On: kibotostest.Input, Done: true}) },
		"input that never came":  func(f *fixture) { f.Cloud.Break(kibotostest.Fault{On: kibotostest.Input}) },
		"nobody there for a bit": func(f *fixture) { f.Cloud.Leave(); time.Sleep(300 * time.Millisecond); f.Cloud.Mend() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := rented(t)
			broken, over := context.WithCancel(t.Context())
			defer over()
			data := make([]byte, size)
			_, _ = rand.NewChaCha8([32]byte{1}).Read(data)
			sum := fmt.Sprintf("%x", sha256.Sum256(data))
			// It prints all the time, while files are written.
			p := f.start("i=0; while [ $i -lt 400000 ]; do echo line $i of something that is a little longer; i=$((i+1)); done")
			var breaking sync.WaitGroup
			breaking.Go(func() {
				// On a slow machine nobody may get in between two of them, and each time that
				// fails the next try is twice as long in coming: it ends before those add up.
				for began := time.Now(); broken.Err() == nil && time.Since(began) < 15*time.Second; {
					time.Sleep(400 * time.Millisecond)
					f.Cloud.Mend() // what nobody met does not add up
					breaks(f)
				}
				f.Cloud.Mend()
			})
			var printed string
			var both sync.WaitGroup
			both.Go(func() { printed, _ = f.follow(p.ID, 0) })
			for try := 0; ; try++ {
				// The whole file or nothing: whoever writes it hears that it was not.
				if _, err := f.me().WriteFile(t.Context(), f.ID, "~/big", bytes.NewReader(data), 0, false); err == nil {
					break
				} else if !errors.Is(err, space.ErrNotConnected) || try > 100 {
					t.Fatalf("write: %v", err)
				}
				if try == 5 {
					over() // it has to come to an end
				}
				time.Sleep(200 * time.Millisecond)
			}
			both.Wait()
			over()
			breaking.Wait()
			lines := strings.Split(strings.TrimSuffix(printed, "\n"), "\n")
			for i, line := range lines {
				if line != fmt.Sprintf("line %d of something that is a little longer", i) {
					t.Fatalf("line %d is %q", i, line)
				}
			}
			if len(lines) != 400_000 {
				t.Errorf("%d lines", len(lines))
			}
			eventually(t, "the file is as it was sent", func() bool {
				p, err := f.me().Start(t.Context(), f.ID, space.Command{Command: "sha256sum < ~/big"})
				if err != nil {
					return false
				}
				if _, err := f.me().Wait(t.Context(), f.ID, p.ID); err != nil {
					return false
				}
				out, err := f.me().Output(t.Context(), f.ID, p.ID, 0, 100)
				return err == nil && strings.HasPrefix(string(out), sum)
			})
		})
	}
}

// TestAMachineRestsWithItsAgent: also one that is to run always.
func TestAMachineRestsWithItsAgent(t *testing.T) {
	t.Parallel()
	f := rented(t)
	ctx, people := t.Context(), f.people()
	f.do("have it run always", f.SetAlways(ctx, f.ID, true))
	f.do("pause", people.Pause(ctx, f.Agent))
	if s := f.Await(space.StateDisabled); !s.Enabled {
		t.Errorf("it is %+v", s)
	}
	f.awaitMachine(kibotos.WorkspaceStatusStopped)
	f.do("resume", people.Resume(ctx, f.Agent))
	f.Await(space.StateConnected)
	f.do("have it stop", f.SetAlways(ctx, f.ID, false))
	f.Pass(35 * time.Minute)
	f.sleeps()
	f.do("pause", people.Pause(ctx, f.Agent))
	f.Await(space.StateDisabled)
	runs := f.machine().Runs
	f.do("resume", people.Resume(ctx, f.Agent))
	f.sleeps()
	if f.machine().Runs != runs {
		t.Error("it was started for nobody")
	}

	// What was to be ended on a stopped machine has: it is not started for that.
	f.Await(space.StateStopped)
	p := f.start("sleep 1000")
	_, err := f.Pool.Exec(ctx, "UPDATE spaces SET used_at = NULL WHERE id = $1", f.ID)
	f.do("forget its use", err)
	f.StopCore()
	for range 61 {
		f.Moving.Advance(time.Minute)
	}
	f.awaitMachine(kibotos.WorkspaceStatusStopped)
	runs = f.machine().Runs
	f.do("take it back", f.Revoke(ctx, f.ID, f.Agent))
	f.Core(0)
	f.sleeps()
	if n := f.count("SELECT count(*) FROM space_commands WHERE process_id = $1", p.ID); n != 0 || f.machine().Runs != runs {
		t.Errorf("%d rows are left of the command, and it was started %d times", n, f.machine().Runs-runs)
	}
}

// TestTheFirstMachine: what comes with an agent's first letter is what the user
// chose, and goes with a letter that is taken back.
func TestTheFirstMachine(t *testing.T) {
	t.Parallel()
	f := inCloud(t)
	ctx := t.Context()
	in := func(do func(pgx.Tx) error) {
		t.Helper()
		f.do("in a transaction", db.InTx(ctx, f.Pool, do))
		f.Look()
	}
	give := func(name string) {
		t.Helper()
		in(func(tx pgx.Tx) error { return f.GiveOwn(ctx, tx, f.Agent, name) })
	}
	give("Ferney")
	if all, err := f.Spaces(ctx); err != nil || len(all) != 0 {
		t.Fatalf("without a keeper, and before it was chosen, there is %+v, %v", all, err)
	}
	f.do("choose it", f.SetFirstInCloud(ctx, true))
	give("Ferney")
	all, err := f.Spaces(ctx)
	if err != nil || len(all) != 1 || all[0].Workspace == nil || all[0].Name != "Ferney" || len(all[0].Grants) != 1 || !all[0].Grants[0].Main {
		t.Fatalf("there is %+v, %v", all, err)
	}
	f.ID = all[0].ID
	f.Await(space.StateConnected)
	give("Voltaire") // written anew
	if s := f.Await(space.StateConnected); s.Name != "Voltaire" || f.Cloud.Made() != 1 {
		t.Errorf("it is %+v, and %d were made", s, f.Cloud.Made())
	}
	in(func(tx pgx.Tx) error { return f.TakeOwn(ctx, tx, f.Agent) })
	eventually(t, "it is deleted there", func() bool {
		f.Moving.Advance(time.Second)
		return len(f.Cloud.All()) == 0 && f.count("SELECT count(*) FROM workspace_cleanups") == 0
	})
}
