package keeper_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/keeper"
	"github.com/letterati/letterati/internal/testdocker"
)

func machine(t *testing.T, k *testdocker.Keeper) uuid.UUID {
	t.Helper()
	id := uuid.New()
	k.Mine(id)
	if m, err := k.Start(t.Context(), id); err != nil || !m.Running {
		t.Fatal(m, err)
	}
	return id
}

func run(t *testing.T, k *testdocker.Keeper, id uuid.UUID, script string) string {
	t.Helper()
	r, err := k.Run(t.Context(), id, script, nil)
	if err != nil || r.ExitCode != 0 {
		t.Fatalf("%s: %+v, %v", script, r, err)
	}
	return strings.TrimSpace(r.Stdout)
}

func kind(err error) keeper.Kind {
	if e, ok := errors.AsType[*keeper.Error](err); ok {
		return e.Kind
	}
	return ""
}

func TestAMachine(t *testing.T) {
	t.Parallel()
	k, ctx := testdocker.New(t, testdocker.Name), t.Context()
	id := uuid.New()
	k.Mine(id)
	if m, err := k.State(ctx, id); err != nil || m.ID != "" || m.Running || m.Name != k.Machine(id) {
		t.Fatal(m, err)
	}
	if _, err := k.Run(ctx, id, "true", nil); kind(err) != keeper.Stopped {
		t.Errorf("a script nowhere: %v", err)
	}
	first, err := k.Start(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := k.Start(ctx, id); err != nil || again != first {
		t.Errorf("started twice: %+v, %v", again, err)
	}

	if got := run(t, k, id, `id -un; pwd; echo "$HOME $USER"; stat -c %U .; sudo -n id -u; cat /proc/1/comm`); got != "agent\n/home/agent\n/home/agent agent\nagent\n0\ndocker-init" {
		t.Errorf("it is\n%s", got)
	}
	want := "true unless-stopped false 536870912 4096 " + testdocker.Name + " [] [] letterati"
	if got := testdocker.Run(t, "inspect", first.ID, "--format", "{{.HostConfig.Init}} {{.HostConfig.RestartPolicy.Name}} {{.HostConfig.Privileged}} {{.HostConfig.Memory}} {{.HostConfig.PidsLimit}} {{.HostConfig.NetworkMode}} {{.HostConfig.Binds}} {{.HostConfig.CapAdd}} {{.Config.Hostname}}"); got != want {
		t.Errorf("it has %s, want %s", got, want)
	}
	if got := testdocker.Run(t, "inspect", first.ID, "--format", "{{range .Mounts}}{{.Type}} {{.Name}} {{.Destination}};{{end}}"); got != "volume "+k.Machine(id)+"-home /home/agent;" {
		t.Errorf("it is mounted: %s", got)
	}

	// What goes in and out, and how it ended.
	in := bytes.Repeat([]byte("0123456789abcdef"), 1<<18)
	r, err := k.Run(ctx, id, `cat > big; wc -c < big; echo "it's" >&2; exit 3`, in)
	if err != nil || r != (keeper.Ran{ExitCode: 3, Stdout: "4194304\n", Stderr: "it's\n"}) {
		t.Errorf("a script: %+v, %v", r, err)
	}
	r, err = k.Run(ctx, id, "yes | head -c 50000000; echo end", nil)
	if err != nil || len(r.Stdout) > 200_000 || !strings.HasSuffix(r.Stdout, "y\nend\n") {
		t.Errorf("one that prints much: %d, %v", len(r.Stdout), err)
	}
	if r, err = k.Run(ctx, id, "exit 0", in); err != nil || r.ExitCode != 0 {
		t.Errorf("one that does not read: %+v, %v", r, err)
	}
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if _, err = k.Run(short, id, "sleep 100", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("one that takes too long: %v", err)
	}

	if err := k.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	if m, err := k.State(ctx, id); err != nil || m.Running || m.ID != first.ID {
		t.Errorf("stopped: %+v, %v", m, err)
	}
	if err := k.Stop(ctx, id); err != nil {
		t.Errorf("stopped twice: %v", err)
	}
	if m, err := k.Start(ctx, id); err != nil || m != first {
		t.Errorf("started again: %+v, %v", m, err)
	}

	run(t, k, id, "echo kept > kept; sudo touch /gone")
	anew, err := k.Rebuild(ctx, id)
	if err != nil || anew.ID == first.ID || !anew.Running {
		t.Fatalf("made anew: %+v, %v", anew, err)
	}
	if got := run(t, k, id, "cat kept; [ -e /gone ] || echo gone"); got != "kept\ngone" {
		t.Errorf("after it was made anew: %s", got)
	}
	// Behind our back.
	testdocker.Run(t, "rm", "-f", anew.ID)
	if m, err := k.Start(ctx, id); err != nil || m.ID == anew.ID {
		t.Errorf("after it was removed: %+v, %v", m, err)
	}
	if got := run(t, k, id, "cat kept"); got != "kept" {
		t.Errorf("its home has %q", got)
	}
	for range 2 {
		if err := k.Delete(ctx, id); err != nil {
			t.Error(err)
		}
	}
	if out, err := testdocker.Try("volume", "inspect", k.Machine(id)+"-home"); err == nil {
		t.Errorf("its home is still there: %s", out)
	}
}

// Whatever is not a UUID in the one way of writing it is refused, and so is
// everything else there is no call for.
func TestWhatIsRefused(t *testing.T) {
	t.Parallel()
	k := testdocker.New(t, testdocker.Name)
	h := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", k.Path)
	}}}
	good := uuid.NewString()
	for _, id := range []string{
		"x", "letterati-test-postgres", strings.ToUpper("a" + good[1:]), "{" + good + "}", "urn:uuid:" + good, strings.ReplaceAll(good, "-", ""),
		good + "%2F..%2Fx", "..%2Fnetworks", good + "%0A", good + "?x", uuid.Nil.String(), "%00",
	} {
		for _, ask := range [][2]string{{"GET", ""}, {"DELETE", ""}, {"POST", "/start"}, {"POST", "/rebuild"}, {"POST", "/stop"}, {"POST", "/run?script=true"}, {"POST", "/connect"}} {
			if ask[1] == "" && strings.HasSuffix(id, "?x") {
				continue // that is the machine, asked for with a query
			}
			req, err := http.NewRequestWithContext(t.Context(), ask[0], "http://keeper/machines/"+id+ask[1], nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := h.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			if res.StatusCode != http.StatusBadRequest && res.StatusCode != http.StatusMethodNotAllowed && res.StatusCode != http.StatusNotFound {
				t.Errorf("%s %s%s: %s", ask[0], id, ask[1], res.Status)
			}
		}
	}
	for _, path := range []string{"/containers/json", "/machines", "/v1.43/info"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://keeper"+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := h.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %s", path, res.Status)
		}
	}
}

// What has the name of ours but not our label is somebody else's.
func TestWhatIsNotOurs(t *testing.T) {
	t.Parallel()
	k, ctx := testdocker.New(t, testdocker.Name), t.Context()
	for _, label := range []string{"some=thing", "letterati.keeper=" + testdocker.Name + "-other"} {
		id := uuid.New()
		name := k.Machine(id)
		t.Cleanup(func() {
			_, _ = testdocker.Try("rm", "-fv", name)
			_, _ = testdocker.Try("volume", "rm", "-f", name+"-home")
		})
		testdocker.Run(t, "run", "-d", "--init", "--name", name, "--label", label, "--label", "letterati.machine="+id.String(), k.Image, "sleep", "infinity")
		testdocker.Run(t, "volume", "create", "--label", label, name+"-home")
		for what, err := range map[string]error{
			"start": second(k.Start(ctx, id)), "rebuild": second(k.Rebuild(ctx, id)), "stop": k.Stop(ctx, id),
			"run": second(k.Run(ctx, id, "touch x", nil)), "connect": second(k.Connect(ctx, id)),
		} {
			if kind(err) != keeper.Refused || !strings.Contains(err.Error(), "not Letterati's") {
				t.Errorf("%s: %v", what, err)
			}
		}
		if err := k.Delete(ctx, id); err != nil {
			t.Errorf("deleted: %v", err)
		}
		if got := testdocker.Run(t, "inspect", name, "--format", "{{.State.Running}}"); got != "true" {
			t.Errorf("the container runs: %s", got)
		}
		testdocker.Run(t, "volume", "inspect", name+"-home")
		// Only the volume is there: no container of ours is put on it.
		testdocker.Run(t, "rm", "-f", name)
		if _, err := k.Start(ctx, id); kind(err) != keeper.Refused {
			t.Errorf("with a home of somebody else's: %v", err)
		}
	}
}

func second[T any](_ T, err error) error { return err }

func TestTwoOnOneDocker(t *testing.T) {
	t.Parallel()
	a, b, ctx := testdocker.New(t, testdocker.Name), testdocker.New(t, testdocker.Name+"-other"), t.Context()
	// The databases may be copies of each other, so that the ids are the same.
	id := machine(t, a)
	b.Mine(id)
	if m, err := b.State(ctx, id); err != nil || m.ID != "" {
		t.Errorf("the other sees %+v, %v", m, err)
	}
	if m, err := b.Start(ctx, id); err != nil || !m.Running {
		t.Fatal(m, err)
	}
	run(t, a, id, "echo a > whose")
	run(t, b, id, "[ ! -e whose ]")
	if err := b.Delete(ctx, id); err != nil {
		t.Error(err)
	}
	if got := run(t, a, id, "cat whose"); got != "a" {
		t.Errorf("after the other was deleted: %q", got)
	}
}

// A machine reaches neither another one nor what is on another network of
// Docker's, as the core and its database are, but the world outside.
func TestWhatAMachineReaches(t *testing.T) {
	t.Parallel()
	k := testdocker.New(t, testdocker.Name)
	one, two := machine(t, k), machine(t, k)
	reaches := func(from uuid.UUID, to string) bool {
		r, err := k.Run(t.Context(), from, `timeout 3 bash -c "exec 3<>/dev/tcp/`+to+`" 2>&1`, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r.ExitCode == 0
	}
	address := func(container string) string {
		return testdocker.Run(t, "inspect", container, "--format", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}")
	}
	// sshd is in the test image, and stands for whatever listens there.
	listen := "sudo mkdir -p /run/sshd && sudo ssh-keygen -A >/dev/null && sudo /usr/sbin/sshd"
	run(t, k, two, listen)
	core := k.Machine(uuid.New()) + "-core"
	t.Cleanup(func() {
		_, _ = testdocker.Try("rm", "-fv", core)
		_, _ = testdocker.Try("network", "rm", core)
	})
	testdocker.Run(t, "network", "create", core)
	testdocker.Run(t, "run", "-d", "--init", "--name", core, "--network", core, k.Image, "sh", "-c", listen+"; sleep infinity")

	itself := address(k.Machine(two)) + "/22"
	for !reaches(two, itself) {
		time.Sleep(50 * time.Millisecond)
	}
	if reaches(one, itself) {
		t.Error("one machine reaches another")
	}
	there := address(core) + "/22"
	for testdocker.Run(t, "exec", core, "sh", "-c", "bash -c 'exec 3<>/dev/tcp/"+there+"' 2>/dev/null && echo yes || echo no") != "yes" {
		time.Sleep(50 * time.Millisecond)
	}
	if reaches(one, there) {
		t.Error("a machine reaches another network")
	}
	// The same goes the other way round.
	if _, err := testdocker.Try("exec", core, "timeout", "3", "bash", "-c", "exec 3<>/dev/tcp/"+itself); err == nil {
		t.Error("another network reaches a machine")
	}
	gateway := testdocker.Run(t, "network", "inspect", testdocker.Name, "--format", "{{(index .IPAM.Config 0).Gateway}}")
	if out, err := testdocker.Try("port", "letterati-test-postgres"); err == nil && strings.Contains(out, "127.0.0.1:56433") && reaches(one, gateway+"/56433") {
		t.Error("a machine reaches what is published on the host's loopback only")
	}
	if exec.CommandContext(t.Context(), "bash", "-c", "exec 3<>/dev/tcp/1.1.1.1/443").Run() != nil {
		t.Log("this host is not online, so nobody knows whether a machine would be")
	} else if !reaches(one, "1.1.1.1/443") {
		t.Error("a machine does not reach the internet")
	}
}

func TestAStreamLeavesNothingBehind(t *testing.T) {
	t.Parallel()
	k, ctx := testdocker.New(t, testdocker.Name), t.Context()
	id := machine(t, k)
	// In place of the daemon and its program: one that listens on the socket
	// is internal/space's to test.
	run(t, k, id, `mkdir -p .letterati/bin && printf '#!/bin/sh\necho hello; cat; echo bye\n' > .letterati/bin/letterati-spaced && chmod +x .letterati/bin/letterati-spaced`)
	programs := func() string { return run(t, k, id, `ps -eo args | grep -c "[s]paced join" || true`) }

	c, err := k.Connect(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(c, "and "); err != nil {
		t.Fatal(err)
	}
	if err := c.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(c); err != nil || string(got) != "hello\nand bye\n" {
		t.Errorf("half closed: %q, %v", got, err)
	}
	_ = c.Close()

	for what, end := range map[string]func(net.Conn){
		"closed":        func(c net.Conn) { _ = c.Close() },
		"a keeper gone": func(net.Conn) { k.Leave(); k.Listen() },
	} {
		if c, err = k.Connect(ctx, id); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(c, make([]byte, 6)); err != nil {
			t.Fatal(err)
		}
		if programs() != "1" {
			t.Errorf("%s: %s programs before", what, programs())
		}
		end(c)
		for deadline := time.Now().Add(10 * time.Second); programs() != "0"; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: a program stays behind", what)
			}
		}
	}
}

func TestWhyThereIsNone(t *testing.T) {
	t.Parallel()
	k, ctx := testdocker.New(t, testdocker.Name), t.Context()
	id := uuid.New()
	k.Mine(id)
	k.Image = "localhost/letterati-test-machine:none"
	k.Listen()
	if _, err := k.Start(ctx, id); kind(err) != keeper.Image {
		t.Errorf("no such image: %v", err)
	}
	k.Docker = k.Path + ".none"
	k.Listen()
	if _, err := k.Start(ctx, id); kind(err) != keeper.Refused {
		t.Errorf("no Docker: %v", err)
	}
	k.Leave()
	if _, err := k.Start(ctx, id); kind(err) != keeper.Away {
		t.Errorf("no keeper: %v", err)
	}
	if _, err := k.Connect(ctx, id); kind(err) != keeper.Away {
		t.Errorf("no keeper: %v", err)
	}
}
