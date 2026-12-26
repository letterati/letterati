package space_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/spacetest"
	"github.com/letterati/letterati/internal/testssh"
)

// fixture is a core with a machine, seen by the agent that has it.
type fixture struct{ *spacetest.Fixture }

func newFixture(t *testing.T) *fixture { return &fixture{spacetest.New(t)} }

// me is what the agent the Space was given to can do, with the core that
// runs now.
func (f *fixture) me() space.Agent { return f.As(f.Agent) }

func (f *fixture) start(command string) space.Process {
	f.T.Helper()
	return f.startAs(f.Agent, command)
}

func (f *fixture) startAs(agent uuid.UUID, command string) space.Process {
	f.T.Helper()
	p, err := f.As(agent).Start(f.T.Context(), f.ID, space.Command{Command: command})
	if err != nil {
		f.T.Fatal(err)
	}
	return p
}

func (f *fixture) follow(id string, offset int64) (string, space.Process) {
	f.T.Helper()
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(f.T.Context(), 60*time.Second)
	defer cancel()
	p, err := f.me().Follow(ctx, f.ID, id, offset, func(b []byte) error { out.Write(b); return nil })
	if err != nil {
		f.T.Fatalf("follow: %v after %d bytes", err, out.Len())
	}
	return out.String(), p
}

func TestAddSpace(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	for want, p := range map[error]space.Place{
		space.ErrName: {Name: " ", Host: "h", Port: 22, User: "u"},
		space.ErrHost: {Name: "x", Host: "ssh://h", Port: 22, User: "u"},
		space.ErrPort: {Name: "x", Host: "h", Port: 0, User: "u"},
		space.ErrUser: {Name: "x", Host: "h", Port: 22, User: "u v"},
	} {
		if _, err := f.Create(ctx, p); !errors.Is(err, want) {
			t.Errorf("%+v: %v, want %v", p, err, want)
		}
	}
	id, err := f.Create(ctx, f.Place())
	if err != nil {
		t.Fatal(err)
	}
	f.ID = id
	again := f.Place()
	again.Name = "TEST"
	if _, err := f.Create(ctx, again); !errors.Is(err, space.ErrNameTaken) {
		t.Errorf("a second Space of the same name: %v", err)
	}

	s := f.Await(space.StateConfirmHostKey)
	if s.HostKeyChanged {
		t.Error("the first key counts as changed")
	}
	if real := f.Machine.Root("cat /etc/ssh/ssh_host_*_key.pub | ssh-keygen -lf -"); !strings.Contains(real, s.HostKeyFingerprint) {
		t.Errorf("fingerprint %s is not one of the machine's:\n%s", s.HostKeyFingerprint, real)
	}
	if err := f.ConfirmHostKey(ctx, s.ID, "SHA256:other"); !errors.Is(err, space.ErrFingerprint) {
		t.Errorf("confirming another fingerprint: %v", err)
	}
	if err := f.ConfirmHostKey(ctx, s.ID, s.HostKeyFingerprint); err != nil {
		t.Fatal(err)
	}
	// The key is not on the machine yet.
	if s = f.Await(space.StateFailed); s.Problem.Kind != space.ProblemKeyRefused || s.RetryAt.IsZero() {
		t.Errorf("before the key is added: %v, retry at %v", s.Problem, s.RetryAt)
	}
	f.Machine.Authorize(s.PublicKey)
	if err := f.Retry(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	s = f.Await(space.StateConnected)
	if s.Info.User != f.Machine.User || s.Info.Home != f.Machine.Home || !s.Info.Administrator || s.Info.DiskTotal == 0 || !strings.Contains(s.Info.OS, "Debian") {
		t.Errorf("info = %+v", s.Info)
	}
	if _, err := uuid.Parse(s.Info.SpaceID); err != nil {
		t.Errorf("space id %q: %v", s.Info.SpaceID, err)
	}
	if len(s.Grants) != 0 {
		t.Errorf("added given: %+v", s.Grants)
	}

	// Off and on again: programs go on.
	f.Give(s.ID, f.Agent, space.Exclusive)
	p := f.start("sleep 600")
	if err := f.SetEnabled(ctx, s.ID, false); err != nil {
		t.Fatal(err)
	}
	f.Await(space.StateDisabled)
	if _, err := f.me().Processes(ctx, f.ID); !errors.Is(err, space.ErrNotConnected) {
		t.Errorf("while off: %v", err)
	}
	if _, err := f.me().Wait(ctx, f.ID, p.ID); !errors.Is(err, space.ErrNotConnected) {
		t.Errorf("waiting while off: %v", err)
	}
	if err := f.SetEnabled(ctx, s.ID, true); err != nil {
		t.Fatal(err)
	}
	f.Await(space.StateConnected)
	if ps, err := f.me().Processes(ctx, f.ID); err != nil || len(ps) != 1 || ps[0].ID != p.ID || ps[0].State != space.ProcessRunning {
		t.Errorf("processes = %+v, %v", ps, err)
	}
}

func TestUnknownSpace(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx, none := t.Context(), uuid.New()
	_, deleting := f.Delete(ctx, none)
	_, renewing := f.RenewKey(ctx, none)
	for what, err := range map[string]error{
		"delete": deleting, "renew the key": renewing, "update": f.Update(ctx, none, f.Place()), "enable": f.SetEnabled(ctx, none, true),
		"retry": f.Retry(ctx, none), "confirm": f.ConfirmHostKey(ctx, none, "SHA256:x"), "grant": f.Grant(ctx, none, f.Agent, space.Exclusive, ""),
		"revoke": f.Revoke(ctx, none, f.Agent), "set main": f.SetMain(ctx, none, f.Agent),
	} {
		if !errors.Is(err, space.ErrNotFound) {
			t.Errorf("%s: %v", what, err)
		}
	}
}

func TestHostKeyChanged(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	s := f.Connect()
	ctx := t.Context()
	f.StopCore()
	// As if the machine had been another one when the user confirmed.
	const other = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
	if _, err := f.Pool.Exec(ctx, `UPDATE spaces SET config = jsonb_set(config, '{host_key}', to_jsonb($1::text))`, other); err != nil {
		t.Fatal(err)
	}
	f.Core(0)
	now := f.Await(space.StateConfirmHostKey)
	if !now.HostKeyChanged || now.HostKeyFingerprint != s.HostKeyFingerprint {
		t.Errorf("changed = %v, fingerprint %s, want %s", now.HostKeyChanged, now.HostKeyFingerprint, s.HostKeyFingerprint)
	}
	if _, err := f.me().Start(ctx, f.ID, space.Command{Command: "true"}); !errors.Is(err, space.ErrNotConnected) {
		t.Errorf("a command on a host that changed: %v", err)
	}
	if err := f.ConfirmHostKey(ctx, s.ID, now.HostKeyFingerprint); err != nil {
		t.Fatal(err)
	}
	f.Await(space.StateConnected)

	// Another place is another machine.
	p := f.Place()
	p.Host = "localhost"
	if err := f.Update(ctx, s.ID, p); err != nil {
		t.Fatal(err)
	}
	if now = f.Await(space.StateConfirmHostKey); now.HostKeyChanged {
		t.Error("a new place counts as a changed key")
	}
}

// TestForwardingRefused is a machine whose sshd lets the core in, but not
// through to the daemon's socket.
func TestForwardingRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	id, err := f.Create(ctx, f.Place())
	if err != nil {
		t.Fatal(err)
	}
	f.ID = id
	s := f.Await(space.StateConfirmHostKey)
	f.Machine.Authorize("no-port-forwarding " + s.PublicKey)
	if err := f.ConfirmHostKey(ctx, id, s.HostKeyFingerprint); err != nil {
		t.Fatal(err)
	}
	if s = f.Await(space.StateFailed); s.Problem.Kind != space.ProblemForwarding {
		t.Errorf("problem = %v", s.Problem)
	}
}

// TestLostKeyFile covers a core whose key file is another one: the private
// key opens no more, and a new pair brings the Space back.
func TestLostKeyFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	before := f.Connect()
	ctx := t.Context()
	f.KeyFile += "2"
	f.Core(0)
	if s := f.Await(space.StateKeyLost); s.PublicKey != before.PublicKey || !s.RetryAt.IsZero() {
		t.Errorf("without the key file: %+v", s)
	}
	public, err := f.RenewKey(ctx, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s := f.Await(space.StateFailed); s.Problem.Kind != space.ProblemKeyRefused || s.PublicKey != public || public == before.PublicKey {
		t.Errorf("before the new key is on the machine: %+v, %v", s, s.Problem)
	}
	f.Machine.Authorize(public)
	if err := f.Retry(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	f.Await(space.StateConnected)
}

// TestRevision covers what pages watch: every change is another number and
// rings the bell, also those nobody asked for.
func TestRevision(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Connect()
	ctx := t.Context()
	changes := func(what string, change func()) {
		t.Helper()
		before, ring := f.Revision(), f.Bell.Next()
		change()
		select {
		case <-ring:
		case <-time.After(30 * time.Second):
			t.Fatalf("%s: no ring", what)
		}
		if f.Revision() == before {
			t.Errorf("%s: still revision %d", what, before)
		}
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	changes("another note", func() { check(f.ChangeGrant(ctx, f.ID, f.Agent, space.Exclusive, "x")) })
	changes("another name", func() { p := f.Place(); p.Name = "x"; check(f.Update(ctx, f.ID, p)) })
	changes("main", func() { check(f.SetMain(ctx, f.ID, f.Agent)) })
	changes("the connection broke", f.Wire.Cut)
	f.Await(space.StateConnected)
	changes("taken back", func() { check(f.Revoke(ctx, f.ID, f.Agent)) })
	changes("deleted", func() { _, err := f.Delete(ctx, f.ID); check(err) })
}

// wherever does a test in a machine over SSH, and in one of Kibotos Cloud: the way in
// is another, and the rest must not show it.
func wherever(t *testing.T, test func(*testing.T, *fixture)) {
	t.Parallel()
	for name, connect := range map[string]func(*testing.T) *fixture{
		"ssh": func(t *testing.T) *fixture {
			f := newFixture(t)
			f.Connect()
			return f
		},
		"kibotos": func(t *testing.T) *fixture {
			f := &fixture{spacetest.InCloud(t)}
			f.Rent("Cloud")
			return f
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test(t, connect(t))
		})
	}
}

func TestCommands(t *testing.T) { wherever(t, testCommands) }

func testCommands(t *testing.T, f *fixture) {
	ctx, me := t.Context(), f.me()
	out, p := f.follow(f.start("echo hé; sudo -n id -u; exit 4").ID, 0)
	if out != "hé\n0\n" || p.State != space.ProcessExited || p.ExitCode != 4 || p.EndedAt.IsZero() {
		t.Errorf("output %q, process %+v", out, p)
	}
	// More than any buffer on the way.
	id := f.start("head -c 20000000 /dev/zero | tr '\\0' x").ID
	if out, _ = f.follow(id, 0); len(out) != 20_000_000 {
		t.Errorf("%d bytes of output", len(out))
	}
	for _, offset := range []int64{0, -100_000} {
		if part, err := me.Output(ctx, f.ID, id, offset, 100_000); err != nil || len(part) != 100_000 {
			t.Errorf("a part from %d: %d bytes, %v", offset, len(part), err)
		}
	}
	id = f.start("sleep 600").ID
	if p, err := me.Stop(ctx, f.ID, id); err != nil || p.State != space.ProcessStopped {
		t.Errorf("stopped: %+v, %v", p, err)
	}
	if _, err := me.Stop(ctx, f.ID, "none"); !errors.Is(err, space.ErrMissing) {
		t.Errorf("an unknown process: %v", err)
	}
	var bad *space.InvalidError
	for what, c := range map[string]space.Command{"an empty command": {Command: " "}, "a NUL": {Command: "a\x00"}, "an id": {ID: "../x", Command: "true"}, "a directory": {Command: "true", Directory: "/none"}} {
		p, err := me.Start(ctx, f.ID, c)
		if what == "a directory" && err == nil && p.State == space.ProcessFailed && p.Error != "" {
			continue
		}
		if !errors.As(err, &bad) {
			t.Errorf("%s: %+v, %v", what, p, err)
		}
	}
	wrong := errors.New("enough")
	if _, err := me.Follow(ctx, f.ID, f.start("echo a; sleep 600").ID, 0, func([]byte) error { return wrong }); !errors.Is(err, wrong) {
		t.Errorf("a reader that stops: %v", err)
	}
}

func TestCommandOptions(t *testing.T) { wherever(t, testCommandOptions) }

func testCommandOptions(t *testing.T, f *fixture) {
	ctx, me := t.Context(), f.me()
	run := func(c space.Command) (string, space.Process) {
		t.Helper()
		p, err := me.Start(ctx, f.ID, c)
		if err != nil {
			t.Fatal(err)
		}
		out, p := f.follow(p.ID, 0)
		return out, p
	}
	twice := space.Command{ID: "k3f9", Command: "pwd; cat; echo ran >> ran", Directory: "/tmp", InitialInput: []byte("input\n")}
	twice.Command = "pwd; cat; echo ran >> ~/ran"
	for range 2 {
		if out, p := run(twice); out != "/tmp\ninput\n" || p.ID != "k3f9" {
			t.Errorf("output %q, process %+v", out, p)
		}
	}
	if ran, _ := f.follow(f.start("cat ~/ran").ID, 0); ran != "ran\n" {
		t.Errorf("the same id twice: %q", ran)
	}
	if _, p := run(space.Command{Command: "sleep 60", Timeout: 200 * time.Millisecond}); p.State != space.ProcessTimedOut {
		t.Errorf("a command over its time: %+v", p)
	}
	p, err := me.Start(ctx, f.ID, space.Command{Command: "cat", InitialInput: []byte("a"), KeepInput: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := me.WriteInput(ctx, f.ID, p.ID, []byte("b"), true); err != nil {
		t.Fatal(err)
	}
	if end, err := me.Wait(ctx, f.ID, p.ID); err != nil || end.State != space.ProcessExited || end.OutputBytes != 2 || end.OutputPath == "" {
		t.Errorf("waited: %+v, %v", end, err)
	}
}

func TestFiles(t *testing.T) { wherever(t, testFiles) }

func testFiles(t *testing.T, f *fixture) {
	ctx, me, home := t.Context(), f.me(), f.Await(space.StateConnected).Info.Home
	big := bytes.Repeat([]byte("binary\xff\x00"), 100_000)
	made, err := me.WriteFile(ctx, f.ID, "dir/f", bytes.NewReader(big), 0, true)
	if err != nil || made.Path != home+"/dir/f" || made.Size != int64(len(big)) || made.Mode != 0o644 {
		t.Fatalf("made %+v, %v", made, err)
	}
	if _, err := me.WriteFile(ctx, f.ID, "dir/f", bytes.NewReader(big), 0, true); !errors.Is(err, space.ErrFileExists) {
		t.Errorf("made twice: %v", err)
	}
	for _, part := range []struct{ offset, limit, from, to int64 }{
		{0, 0, 0, int64(len(big))}, {5, 0, 5, int64(len(big))}, {300_000, 400_000, 300_000, 700_000}, {int64(len(big)), 0, 0, 0},
	} {
		got, r, err := me.OpenFile(ctx, f.ID, "~/dir/f", part.offset, part.limit)
		if err != nil {
			t.Fatal(err)
		}
		if b, err := io.ReadAll(r); err != nil || !bytes.Equal(b, big[part.from:part.to]) || got != made {
			t.Errorf("%+v: read %d bytes of %+v, %v", part, len(b), got, err)
		}
		_ = r.Close()
	}
	if _, _, err := me.OpenFile(ctx, f.ID, "none", 0, 0); !errors.Is(err, space.ErrMissing) {
		t.Errorf("a missing file: %v", err)
	}
	if got, err := me.Stat(ctx, f.ID, "dir"); err != nil || !got.Dir {
		t.Errorf("a directory: %+v, %v", got, err)
	}
	if _, err := me.Stat(ctx, f.ID, "none"); !errors.Is(err, space.ErrMissing) {
		t.Errorf("looking at a missing file: %v", err)
	}
	// What breaks off on its way leaves no file, whatever it is that breaks it off.
	for _, broken := range []error{io.ErrUnexpectedEOF, errors.New("no more")} {
		_, err := me.WriteFile(ctx, f.ID, "dir/half", io.MultiReader(strings.NewReader("half"), iotest.ErrReader(broken)), 0, true)
		if !errors.Is(err, broken) {
			t.Errorf("half a file: %v", err)
		}
		if _, err := me.Stat(ctx, f.ID, "dir/half"); !errors.Is(err, space.ErrMissing) {
			t.Errorf("half a file is there: %v", err)
		}
	}
	var bad *space.InvalidError
	if _, err := me.WriteFile(ctx, f.ID, "/etc/hosts", strings.NewReader(""), 0, false); !errors.As(err, &bad) || !strings.Contains(bad.Reason, "permission denied") {
		t.Errorf("a file of root's: %v", err)
	}

	// A mode is given exactly, whatever the umask.
	script := []byte("#!/bin/sh\necho ran\n")
	if made, err := me.WriteFile(ctx, f.ID, "list/run", bytes.NewReader(script), 0o755, true); err != nil || made.Mode != 0o755 {
		t.Fatalf("an executable: %+v, %v", made, err)
	}
	if out, p := f.follow(f.start("~/list/run").ID, 0); out != "ran\n" || p.ExitCode != 0 {
		t.Errorf("running it: %q, %+v", out, p)
	}
	if made, err := me.WriteFile(ctx, f.ID, "list/open", strings.NewReader(""), 0o777, false); err != nil || made.Mode != 0o777 {
		t.Errorf("a mode the umask would change: %+v, %v", made, err)
	}
	if out, p := f.follow(f.start("cd ~/list && mkdir -m 700 sub && ln -s run link && ln -s sub dirlink").ID, 0); p.ExitCode != 0 {
		t.Fatalf("making links: %q", out)
	}
	list, more, err := me.List(ctx, f.ID, "~/list")
	if err != nil || more {
		t.Fatal(more, err)
	}
	kinds := map[string]string{}
	for _, e := range list {
		kind := "file"
		switch {
		case e.Link:
			kind = "link"
		case e.Dir:
			kind = "dir"
		}
		kinds[strings.TrimPrefix(e.Path, home+"/list/")] = fmt.Sprintf("%s %o", kind, e.Mode)
		if e.ModifiedAt.Before(time.Now().Add(-time.Hour)) || e.ModifiedAt.After(time.Now().Add(time.Hour)) {
			t.Errorf("%s modified at %v", e.Path, e.ModifiedAt)
		}
	}
	if want := map[string]string{"run": "file 755", "open": "file 777", "sub": "dir 700", "link": "link 777", "dirlink": "link 777"}; !maps.Equal(kinds, want) {
		t.Errorf("listed %v, want %v", kinds, want)
	}
	if _, _, err := me.List(ctx, f.ID, "none"); !errors.Is(err, space.ErrMissing) {
		t.Errorf("a missing directory: %v", err)
	}
}

// count prints numbers slowly enough for the connection to break meanwhile.
const count = "for i in $(seq 1 60); do echo $i; sleep 0.1; done; echo end"

func counted() string {
	var b strings.Builder
	for i := range 60 {
		fmt.Fprintln(&b, i+1)
	}
	return b.String() + "end\n"
}

func TestConnectionBreaks(t *testing.T) {
	t.Parallel()
	for name, breakIt := range map[string]func(*fixture){
		"cut": func(f *fixture) {
			for range 3 {
				time.Sleep(time.Second)
				f.Wire.Cut()
			}
		},
		"silence": func(f *fixture) {
			time.Sleep(time.Second)
			f.Wire.Silence(true)
			time.Sleep(4 * time.Second)
			f.Wire.Silence(false)
		},
		// The agent may stop it: the way in stays open.
		"daemon killed": func(f *fixture) {
			time.Sleep(time.Second)
			f.killDaemon()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.Connect()
			id := f.start(count).ID
			go breakIt(f)
			out, p := f.follow(id, 0)
			if out != counted() || p.State != space.ProcessExited || p.ExitCode != 0 {
				t.Errorf("output %q, process %+v", out, p)
			}
		})
	}
}

// TestCoreRestarts covers the core going away while a command runs, and the
// one after it carrying another daemon.
func TestCoreRestarts(t *testing.T) {
	t.Parallel()
	for name, build := range map[string]int{"same daemon": 0, "upgraded daemon": 1} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			before := f.Connect()
			id := f.start(count).ID
			f.Core(build)
			after := f.Await(space.StateConnected)
			if same := before.Info.DaemonVersion == after.Info.DaemonVersion; same != (build == 0) {
				t.Errorf("daemon %s before, %s after", before.Info.DaemonVersion, after.Info.DaemonVersion)
			}
			if before.Info.SpaceID == "" || after.Info.SpaceID != before.Info.SpaceID {
				t.Errorf("space id %q before, %q after", before.Info.SpaceID, after.Info.SpaceID)
			}
			if out, p := f.follow(id, 0); out != counted() || p.State != space.ProcessExited {
				t.Errorf("output %q, process %+v", out, p)
			}
		})
	}
}

// registered is the file that says whose a home directory is.
const registered = ".letterati/registration"

// add adds a machine as a Space whose key is there. The connection begins
// with what it returns.
func (f *fixture) add(m *testssh.Machine) (confirm func() error) {
	f.T.Helper()
	ctx := f.T.Context()
	var err error
	if f.ID, err = f.Create(ctx, space.Place{Name: "Test", Host: m.Host, Port: m.Port, User: m.User}); err != nil {
		f.T.Fatal(err)
	}
	w := f.Await(space.StateConfirmHostKey)
	m.Authorize(w.PublicKey)
	return func() error { return f.ConfirmHostKey(ctx, f.ID, w.HostKeyFingerprint) }
}

// TestOneCoreOnAMachine covers two cores given the same user of a machine:
// the second one leaves the first one's daemon alone, and gets in once the
// first one's Space is deleted.
func TestOneCoreOnAMachine(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	first, second := newFixture(t), newFixture(t)
	second.Core(1)
	before := first.Connect()
	if err := second.add(first.Machine)(); err != nil {
		t.Fatal(err)
	}
	w := second.Await(space.StateTaken)
	if !w.RetryAt.IsZero() || w.Problem != nil {
		t.Errorf("taken: %v, retry at %v", w.Problem, w.RetryAt)
	}
	second.Give(second.ID, second.Agent, space.Exclusive)
	if _, err := second.As(second.Agent).Start(ctx, second.ID, space.Command{Command: "true"}); !errors.Is(err, space.ErrNotConnected) {
		t.Errorf("a command there: %v", err)
	}
	if n := first.Machine.Root("ls " + first.Machine.Home + "/.letterati/bin | grep -c ^spaced-"); n != "1" {
		t.Errorf("%s daemons installed", n)
	}
	// The first one checks every second.
	time.Sleep(1500 * time.Millisecond)
	if now := first.Await(space.StateConnected); now.Info.DaemonVersion != before.Info.DaemonVersion || !now.ConnectedAt.Equal(before.ConnectedAt) {
		t.Errorf("the first core's connection: %+v, then %+v", before, now)
	}

	if cleaned, err := first.Delete(ctx, first.ID); err != nil || !cleaned {
		t.Fatalf("deleting: %v, %v", cleaned, err)
	}
	if err := second.Retry(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	second.Await(space.StateConnected)
}

// TestTwoCoresAtOnce has both find nobody's home directory.
func TestTwoCoresAtOnce(t *testing.T) {
	t.Parallel()
	a, b := newFixture(t), newFixture(t)
	b.Core(1)
	var begin sync.WaitGroup
	for _, confirm := range []func() error{a.add(a.Machine), b.add(a.Machine)} {
		begin.Go(func() {
			if err := confirm(); err != nil {
				t.Error(err)
			}
		})
	}
	begin.Wait()
	settled := func(f *fixture) space.State {
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			w, err := f.Get(f.ID)
			if err != nil {
				t.Fatal(err)
			}
			if w.State == space.StateConnected || w.State == space.StateTaken {
				return w.State
			}
		}
		t.Fatal("not settled")
		return ""
	}
	if x, y := settled(a), settled(b); x == y {
		t.Errorf("both are %s", x)
	}
}

// TestRegistrationChanges covers the file under a connected core: gone, it
// is written again; another's, the core leaves. Moved to another user, the
// Space gives up the first.
func TestRegistrationChanges(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFixture(t)
	f.Connect()
	file := f.Machine.Home + "/" + registered
	if got := f.Machine.Root("cat " + file); got != f.ID.String() {
		t.Fatalf("registered as %q", got)
	}
	f.Machine.Root("rm " + file)
	f.Machine.Root("for i in $(seq 100); do [ -s " + file + " ] && exit 0; sleep 0.1; done; exit 1")

	moved := testssh.New(t)
	w := f.Await(space.StateConnected)
	moved.Authorize(w.PublicKey)
	if err := f.Update(ctx, f.ID, space.Place{Name: w.Name, Host: w.Host, Port: w.Port, User: moved.User}); err != nil {
		t.Fatal(err)
	}
	if w = f.Await(space.StateConnected); w.Info.User != moved.User {
		t.Fatalf("connected as %s", w.Info.User)
	}
	f.Machine.Root("[ ! -e " + file + " ]")

	other := uuid.NewString()
	moved.Root("echo " + other + " > " + moved.Home + "/" + registered)
	f.Await(space.StateTaken)
	if cleaned, err := f.Delete(ctx, f.ID); err != nil || cleaned {
		t.Fatalf("deleting: %v, %v", cleaned, err)
	}
	if got := moved.Root("cat " + moved.Home + "/" + registered); got != other {
		t.Errorf("another's registration became %q", got)
	}
}

// TestReleaseDuringCheck gives up a home directory while the connection to it
// still checks whose it is: a check does not write the registration again.
func TestReleaseDuringCheck(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.Connect()
	if err := f.ClaimWhileReleasing(t.Context(), f.ID); err != nil {
		t.Fatal(err)
	}
	f.Machine.Root("[ ! -e " + f.Machine.Home + "/" + registered + " ]")
}

// TestInstallInterrupted breaks the connection over and over while the daemon
// is put on the machine: it ends up there whole, and nothing else does.
func TestInstallInterrupted(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if err := f.add(f.Machine)(); err != nil {
		t.Fatal(err)
	}
	p := f.Place() // over the wire, which the machine's own address is not
	if err := f.Update(t.Context(), f.ID, p); err != nil {
		t.Fatal(err)
	}
	s := f.Await(space.StateConfirmHostKey)
	f.Machine.Root("rm -rf " + f.Machine.Home + "/.letterati/bin")
	if err := f.ConfirmHostKey(t.Context(), f.ID, s.HostKeyFingerprint); err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		time.Sleep(time.Duration(60+20*i) * time.Millisecond)
		f.Wire.Cut()
		_ = f.Retry(t.Context(), f.ID)
	}
	// The last cut may be noticed only after the last retry, which then did
	// nothing, and by now the core waits longer than Await does.
	for range 100 {
		if s, err := f.Get(f.ID); err == nil && s.State == space.StateFailed {
			_ = f.Retry(t.Context(), f.ID)
		}
		time.Sleep(20 * time.Millisecond)
	}
	f.Await(space.StateConnected)
	time.Sleep(500 * time.Millisecond) // what was cut off cleans up after itself
	if got := f.Machine.Root("ls -A " + f.Machine.Home + "/.letterati/bin"); !strings.HasPrefix(got, "letterati\nletterati-spaced\nspaced-") || strings.Count(got, "\n") != 2 {
		t.Errorf("installed: %q", got)
	}
}
