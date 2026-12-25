package space_test

import (
	"errors"
	"testing"

	"github.com/letterati/letterati/internal/space"
)

// TestSpacesAfterAGoodbye: when the user and an agent part, what it has to itself
// rests and stays its own, and what it shares is taken back, also where nobody is
// connected just then. The commands of others go on.
func TestSpacesAfterAGoodbye(t *testing.T) {
	t.Parallel()
	f := contained(t)
	ctx, other, people, own := t.Context(), f.NewAgent(), f.people(), f.ID
	near, _ := f.AttachAnother("Near")
	away, machine := f.AttachAnother("Away")
	for _, id := range []space.Space{near, away} {
		f.Give(id.ID, f.Agent, space.Authorized)
	}
	f.Give(near.ID, other, space.Authorized)
	runs := func() bool { return machine.Root("pgrep -u "+machine.User+" -f 'sleep 600' || true") != "" }
	for _, id := range []space.Space{near, away} {
		if _, err := f.me().Start(ctx, id.ID, space.Command{Command: "exec sleep 600"}); err != nil {
			t.Fatal(err)
		}
	}
	theirs, err := f.As(other).Start(ctx, near.ID, space.Command{Command: "exec sleep 600"})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "it runs", func() bool { return runs() })
	f.in("echo kept > ~/kept")
	if err := f.SetEnabled(ctx, away.ID, false); err != nil {
		t.Fatal(err)
	}
	f.AwaitSpace(away.ID, space.StateDisabled)

	// One that is paused parts at once.
	if err := errors.Join(people.Pause(ctx, f.Agent), people.SayGoodbye(ctx, f.Agent, "", "")); err != nil {
		t.Fatal(err)
	}
	f.AwaitSpace(own, space.StateDisabled)
	eventually(t, "its container is stopped", func() bool { return !f.running() })
	for name, one := range map[string]struct {
		id    space.Space
		grant int
	}{"near": {near, 1}, "away": {away, 0}} {
		if s, err := f.Get(one.id.ID); err != nil || len(s.Grants) != one.grant {
			t.Errorf("%s: %+v, %v", name, s.Grants, err)
		}
	}
	if s, err := f.Get(own); err != nil || len(s.Grants) != 1 || s.Grants[0].Agent != f.Agent || s.Grants[0].Mode != space.Exclusive || !s.Enabled {
		t.Errorf("its own is %+v, %v", s, err)
	}
	if err := f.Grant(ctx, away.ID, f.Agent, space.Authorized, ""); !errors.Is(err, space.ErrNoAgent) {
		t.Errorf("given then: %v", err)
	}
	if p, err := f.As(other).Process(ctx, near.ID, theirs.ID); err != nil || p.State != space.ProcessRunning {
		t.Errorf("that of the other is %+v, %v", p, err)
	}
	if !runs() {
		t.Error("it ended with nobody there")
	}
	if err := f.SetEnabled(ctx, away.ID, true); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it ends when the core is back there", func() bool { return !runs() })

	if err := people.Meet(ctx, f.Agent); err != nil {
		t.Fatal(err)
	}
	f.AwaitSpace(own, space.StateConnected)
	if got := f.in("cat ~/kept"); got != "kept" {
		t.Errorf("then there is %q", got)
	}
	if _, err := f.me().Start(ctx, near.ID, space.Command{Command: "true"}); !errors.Is(err, space.ErrNotFound) {
		t.Errorf("a command where it has nothing any more: %v", err)
	}
}
