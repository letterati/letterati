// Package codingtest puts programs on a test's machine that speak as the
// vendors' do and ask no model (internal/codingagent/driver/fake).
package codingtest

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/space/spacetest"
)

var fake = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "fake")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "fake")
	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags", "-s -w", "-o", path, "github.com/letterati/letterati/internal/codingagent/driver/fake") //nolint:gosec,noctx // our own program
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, b)
	}
	return os.ReadFile(path) //nolint:gosec // just built
})

// Vendors are the drivers of the programs that Install puts there, and
// programs where those are in the home directory.
var (
	Vendors  = map[string]driver.Driver{"codex": driver.Codex(), "claude": driver.Claude(), "antigravity": driver.Antigravity(), "pi": driver.Pi()}
	programs = []string{".local/bin/codex", ".local/bin/claude", ".local/bin/agy", ".pi/agent/bin/pi"}
)

// Install puts all the programs into the fixture's Space, where their own
// installers put them.
func Install(t testing.TB, f *spacetest.Fixture) {
	t.Helper()
	program, err := fake()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range programs {
		if _, err := f.ForUser().WriteFile(t.Context(), f.ID, "~/"+name, bytes.NewReader(program), 0o755, true); err != nil {
			t.Fatal(err)
		}
	}
}
