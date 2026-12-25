package skills_test

import (
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	kibotos "github.com/felinics/kibotos-sdk/sdks/go"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/skills"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/spacetest"
	"github.com/letterati/letterati/internal/testdocker"
	"github.com/letterati/letterati/internal/tests3"
)

// shop is an agent with a real machine.
type shop struct {
	*spacetest.Fixture
	*desk
}

// newShop opens one at a fixture whose Space is the agent's own.
func newShop(t *testing.T, f *spacetest.Fixture) *shop {
	t.Helper()
	clk := clock.NewFake(time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC))
	kept, _ := tests3.Files(t, f.Pool, clk, 50<<20)
	return &shop{f, &desk{t: t, pool: f.Pool, clock: clk, agent: f.Agent, Store: skills.New(skills.Options{
		Pool: f.Pool, Clock: clk, Log: slog.New(slog.NewTextHandler(t.Output(), nil)), Files: kept,
		Machine: func(agent uuid.UUID) skills.Machine { return f.As(agent).Quietly() },
	})}}
}

func (s *shop) syncAt(id uuid.UUID) {
	s.t.Helper()
	if err := s.Sync(s.t.Context(), s.agent, id); err != nil {
		s.t.Fatal(err)
	}
}

const bread = `mkdir -p ~/skills/bake-bread/scripts && cd ~/skills/bake-bread && printf -- '---\nname: bake-bread\ndescription: >\n  How to bake\n  bread.\n---\nKnead.\n' > SKILL.md && echo knead > scripts/knead && chmod 750 scripts/knead`

func TestOnAMachineOverSSH(t *testing.T) {
	t.Parallel()
	f := spacetest.New(t)
	f.Connect()
	s := newShop(t, f)
	as := func(script string) string {
		return s.Machine.Root("su " + s.Machine.User + " -c '" + strings.ReplaceAll(script, "'", `'\''`) + "'")
	}
	s.syncAt(s.ID)
	as(bread)
	s.syncAt(s.ID)
	s.want("bake-bread:1")
	if all, err := s.All(t.Context(), s.agent); err != nil || all.Skills[0].Description != "How to bake bread." {
		t.Errorf("it is %+v %v", all, err)
	}

	// What only a real machine has: pipes, what belongs to root, names that are no text.
	as(`for n in pipe closed strange linked; do mkdir ~/skills/$n; printf -- "---\nname: $n\ndescription: x\n---\n" > ~/skills/$n/SKILL.md; done
		mkfifo ~/skills/pipe/p; ln -s /etc/passwd ~/skills/linked/l; touch ~/skills/strange/$(printf "a\377b"); ln -s /etc ~/skills/etc`)
	s.Machine.Root("install -m 600 /dev/null " + s.Machine.Home + "/skills/closed/secret")
	s.syncAt(s.ID)
	s.want("bake-bread:1 closed!unreadable etc!link linked!link pipe!unreadable strange!unreadable")
	s.Machine.Root("cd " + s.Machine.Home + "/skills && rm -r pipe closed strange linked etc")
	as("rm -r ~/skills/bake-bread/scripts")
	s.syncAt(s.ID)
	s.want("bake-bread:2")
	as(bread)
	s.syncAt(s.ID)
	s.want("bake-bread:3")

	// Another main Space.
	next, m := f.AttachAnother("Next")
	f.Give(next.ID, f.Agent, space.Exclusive)
	s.syncAt(next.ID)
	s.want("bake-bread:3")
	if got := m.Root("cd " + m.Home + "/skills/bake-bread && stat -c '%U %a %n' scripts/knead && cat scripts/knead && tail -1 SKILL.md"); got != m.User+" 750 scripts/knead\nknead\nKnead." {
		t.Errorf("there is %q", got)
	}
	s.syncAt(next.ID)
	s.want("bake-bread:3")
	// And back at the first one, where they still are, and one was changed since.
	as("echo Rest. >> ~/skills/bake-bread/SKILL.md")
	s.syncAt(s.ID)
	s.want("bake-bread:4")

	// It is not the agent who did this, and so it is not in the log of what it did.
	if n := s.count("SELECT count(*) FROM space_log"); n != 0 {
		t.Errorf("%d things are in the log", n)
	}
	// One that the agent has no way to is as good as away.
	if err := f.Revoke(t.Context(), s.ID, f.Agent); err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(t.Context(), s.agent, s.ID); !skills.Away(err) {
		t.Errorf("without a grant: %v", err)
	}
}

func TestAContainerThatIsMadeAnew(t *testing.T) {
	t.Parallel()
	f := spacetest.WithKeeper(t)
	f.ID = f.Contain("Home")
	f.Await(space.StateConnected)
	f.Give(f.ID, f.Agent, space.Exclusive)
	s := newShop(t, f)
	in := func(script string) string {
		return testdocker.Run(t, "exec", "-u", "agent", f.Keeper.Machine(f.ID), "bash", "-c", script)
	}
	in(bread)
	s.syncAt(f.ID)
	s.want("bake-bread:1")

	// With its files all is as it was.
	if err := f.Rebuild(t.Context(), f.ID); err != nil {
		t.Fatal(err)
	}
	f.Await(space.StateConnected)
	s.syncAt(f.ID)
	s.want("bake-bread:1")
	if now, err := skills.Current(t.Context(), s.pool, s.agent); err != nil || len(now.PutBack) > 0 {
		t.Errorf("something was put back: %+v %v", now, err)
	}

	// And without them it is another machine.
	if err := f.SetEnabled(t.Context(), f.ID, false); err != nil {
		t.Fatal(err)
	}
	name := f.Keeper.Machine(f.ID)
	for deadline := time.Now().Add(time.Minute); testdocker.Run(t, "container", "inspect", "--format", "{{.State.Running}}", name) != "false"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it is not stopped")
		}
	}
	testdocker.Run(t, "rm", "-f", name)
	testdocker.Run(t, "volume", "rm", name+"-home")
	if err := f.SetEnabled(t.Context(), f.ID, true); err != nil {
		t.Fatal(err)
	}
	f.Await(space.StateConnected)
	s.syncAt(f.ID)
	s.want("bake-bread:1")
	if got := in("cat ~/skills/bake-bread/scripts/knead"); got != "knead" {
		t.Errorf("there is %q", got)
	}
	if now, err := skills.Current(t.Context(), s.pool, s.agent); err != nil || !slices.Equal(now.PutBack, []string{"bake-bread"}) {
		t.Errorf("it stands %+v %v", now, err)
	}
}

// A machine that costs money while it runs is not started for this, and is not kept
// from stopping either.
func TestAStoppedMachineIsNotStarted(t *testing.T) {
	t.Parallel()
	f := spacetest.InCloud(t)
	f.Rent("Cloud")
	s := newShop(t, f)
	s.syncAt(f.ID)
	for range 31 {
		f.Pass(time.Minute)
		if f.Cloud.All()[0].Status == kibotos.WorkspaceStatusAvailable {
			if err := s.Sync(t.Context(), s.agent, f.ID); err != nil && !skills.Away(err) {
				t.Fatal(err)
			}
		}
	}
	f.Await(space.StateStopped)
	if err := s.Sync(t.Context(), s.agent, f.ID); !skills.Away(err) {
		t.Errorf("while it is stopped: %v", err)
	}
	f.Pass(time.Minute)
	if m := f.Cloud.All()[0]; m.Runs != 1 {
		t.Errorf("it was started %d times", m.Runs)
	}
	if all, err := s.All(t.Context(), s.agent); err != nil || all.Problem != skills.ProblemAway || all.Done.IsZero() {
		t.Errorf("the user sees %+v %v", all, err)
	}
}

// A machine that has fallen silent holds nobody up for long.
func TestAMachineThatIsSilent(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("it waits")
	}
	f := spacetest.New(t)
	f.Connect()
	s := newShop(t, f)
	s.syncAt(f.ID)
	f.Wire.Silence(true)
	began := time.Now()
	if err := s.Sync(t.Context(), s.agent, f.ID); err == nil {
		t.Fatal("it went through")
	}
	if took := time.Since(began); took > skills.Within+10*time.Second {
		t.Errorf("it took %s", took)
	}
	if all, err := s.All(t.Context(), s.agent); err != nil || all.Problem != skills.ProblemLate && all.Problem != skills.ProblemAway {
		t.Errorf("the user sees %+v %v", all, err)
	}
}
