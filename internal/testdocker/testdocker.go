// Package testdocker gives a test a keeper on the real Docker, with an image
// that is small and there already (`mise run test-machine`).
//
// What tests make has the label of a keeper of that name alone. Each takes away
// its own, and what a run that was broken off has left behind goes with the
// next one an hour later.
package testdocker

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/keeper"
)

// EnvImage names the environment variable with the image to use.
const EnvImage = "LETTERATI_TEST_MACHINE_IMAGE"

// Name is what the keepers of all tests go by: they share a network, of which
// Docker has few.
const Name = "letterati-test-machine"

// Socket is the engine's.
const Socket = "/var/run/docker.sock"

// Keeper is a keeper that can go away and come back.
type Keeper struct {
	*keeper.Client
	// Path is where it listens.
	Path string
	// Options may be changed before it is started again.
	keeper.Options

	t      testing.TB
	stop   func()
	engine *engine

	mu    sync.Mutex
	asked map[string]bool
}

var tidied sync.Once

// New starts a keeper. Whatever machine it is asked for is gone after the test.
func New(t testing.TB, name string) *Keeper {
	t.Helper()
	if testing.Short() {
		t.Skip("needs Docker; skipped with -short")
	}
	image := os.Getenv(EnvImage)
	if image == "" {
		t.Fatalf("%s is not set; run the tests with `mise run test` or with -short", EnvImage)
	}
	tidied.Do(func() { tidy(t) })
	// The path of a socket has to be short, and a test's own directory is not.
	dir, err := os.MkdirTemp("", "keeper")
	if err != nil {
		t.Fatal(err)
	}
	k := &Keeper{
		Path: filepath.Join(dir, "keeper.sock"), t: t, asked: map[string]bool{},
		Options: keeper.Options{Name: name, Image: image, Memory: 512 << 20, Log: slog.New(slog.NewTextHandler(t.Output(), nil))},
	}
	k.Client = keeper.NewClient(k.Path)
	k.listenAsDocker(dir)
	t.Cleanup(func() {
		k.Leave()
		_ = os.RemoveAll(dir)
		for id := range k.asked {
			remove(t, name+"-"+id)
		}
	})
	k.Listen()
	return k
}

// Listen has it listen; an earlier one stops.
func (k *Keeper) Listen() {
	k.t.Helper()
	k.Leave()
	k.engine.mend()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	one := keeper.New(k.Options)
	go func() { done <- one.Serve(ctx, k.Path) }()
	k.stop = sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			k.t.Error(err)
		}
	})
	for k.Ping(k.t.Context()) != nil {
		time.Sleep(10 * time.Millisecond) //nolint:forbidigo // waits for a real keeper
	}
}

// Leave ends it, with all that goes through it.
func (k *Keeper) Leave() {
	if k.stop != nil {
		k.stop()
	}
}

// Mine has a machine taken away after the test.
func (k *Keeper) Mine(id uuid.UUID) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.asked[id.String()] = true
}

// Machine is what a keeper calls a machine's container.
func (k *Keeper) Machine(id uuid.UUID) string { return k.Name + "-" + id.String() }

// Run runs Docker's own program, and returns what it prints.
func Run(t testing.TB, args ...string) string {
	t.Helper()
	out, err := Try(args...)
	if err != nil {
		t.Fatalf("docker %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return out
}

// Try is Run for what may fail.
func Try(args ...string) (string, error) {
	out, err := exec.CommandContext(context.Background(), "docker", args...).CombinedOutput() //nolint:gosec // only tests call it
	return strings.TrimSpace(string(out)), err
}

// remove takes a container with a home away, if they are the tests'.
func remove(t testing.TB, name string) {
	for _, one := range [][]string{{"container", "rm", "-fv", name}, {"volume", "rm", "-f", name + "-home"}} {
		if out, err := Try(one...); err != nil && !strings.Contains(strings.ToLower(out), "no such") {
			t.Errorf("docker %v: %v: %s", one, err, out)
		}
	}
}

// tidy takes away what earlier runs have left. A run that goes on now, in
// another worktree, has nothing as old.
func tidy(t testing.TB) {
	before := time.Now().Add(-time.Hour) //nolint:forbidigo // Docker's clock
	for _, what := range []string{"container", "volume"} {
		args := []string{what, "ls", "-q", "--filter", "label=letterati.keeper"}
		if what == "container" {
			args = append(args, "-a")
		}
		for _, id := range strings.Fields(Run(t, args...)) {
			var found []struct {
				Created, CreatedAt time.Time
				Labels             map[string]string
				Config             struct{ Labels map[string]string }
			}
			out, err := Try(what, "inspect", id)
			if err != nil || json.Unmarshal([]byte(out), &found) != nil || len(found) != 1 {
				continue // gone meanwhile
			}
			one := found[0]
			labels, made := one.Labels, one.CreatedAt
			if what == "container" {
				labels, made = one.Config.Labels, one.Created
			}
			if strings.HasPrefix(labels["letterati.keeper"], Name) && made.Before(before) {
				_, _ = Try(what, "rm", "-f", id)
			}
		}
	}
}
