package daemon

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/google/uuid"
)

// TestSpaceID makes the id from many daemons at once: they all agree, and
// one that is there is never replaced.
func TestSpaceID(t *testing.T) {
	t.Parallel()
	l := layout{root: t.TempDir()}
	ids := make([]string, 20)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() {
			id, err := l.spaceID()
			if err != nil {
				t.Error(err)
			}
			ids[i] = id
		})
	}
	wg.Wait()
	if _, err := uuid.Parse(ids[0]); err != nil {
		t.Fatalf("id %q: %v", ids[0], err)
	}
	for _, id := range ids {
		if id != ids[0] {
			t.Errorf("ids differ: %q", ids)
			break
		}
	}
	if left, _ := filepath.Glob(filepath.Join(l.root, ".space-id-*")); len(left) != 0 {
		t.Errorf("litter: %v", left)
	}

	other := layout{root: t.TempDir()}
	if id, err := other.spaceID(); err != nil || id == ids[0] {
		t.Errorf("another directory has %q, %v", id, err)
	}

	const kept = "0b6a6f4e-5c43-4f53-9a3e-3c1f0f7d2a11"
	if err := os.WriteFile(other.spaceIDFile(), []byte(kept+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if id, err := other.spaceID(); err != nil || id != kept {
		t.Errorf("a file that is there: %q, %v", id, err)
	}
	if err := os.WriteFile(other.spaceIDFile(), []byte("not an id"), 0o600); err != nil {
		t.Fatal(err)
	}
	if id, err := other.spaceID(); err == nil {
		t.Errorf("a broken file gave %q", id)
	}
	if b, _ := os.ReadFile(other.spaceIDFile()); string(b) != "not an id" {
		t.Errorf("a broken file was replaced: %q", b)
	}
}
