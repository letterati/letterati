package codingagent_test

import (
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/spacetest"
)

// TestSetupInAContainer: nobody logs in to one, so the commands lead into it,
// and what a program finds there is what it would find after a login.
func TestSetupInAContainer(t *testing.T) {
	t.Parallel()
	f := spacetest.WithKeeper(t)
	h := &codingagent.Host{Options: codingagent.Options{Spaces: f.Manager}}
	f.ID = f.Contain("Home")
	f.Await(space.StateConnected)
	for _, vendor := range codingagent.Vendors {
		s, err := h.Setup(t.Context(), f.ID, vendor)
		if err != nil || s.Container != f.Keeper.Machine(f.ID) {
			t.Fatalf("%s: %+v, %v", vendor, s, err)
		}
		// Whoever is in there already needs no way in.
		if s.Here == "" || strings.Contains(s.Here, "docker") || !strings.Contains(s.Install, s.Here) {
			t.Errorf("%s: from within %s", vendor, s.Here)
		}
		for _, command := range []string{s.Install, s.SignIn} {
			if !strings.HasPrefix(command, "docker exec -it "+s.Container+" bash -lc '") || strings.Count(command, "'") != 2 {
				t.Errorf("%s: %s", vendor, command)
			}
		}
	}
}
