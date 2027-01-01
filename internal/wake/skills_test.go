package wake_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	kibotos "github.com/felinics/kibotos-sdk/sdks/go"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/spacetest"
)

// writesSkill is the script that makes a Skill as an agent does.
func writesSkill(name, description string) string {
	return fmt.Sprintf(`mkdir -p ~/skills/%[1]s && printf -- '---\nname: %[1]s\ndescription: %[2]s\n---\nThe whole of %[1]s.\n' > ~/skills/%[1]s/SKILL.md`, name, description)
}

// as runs a script on the machine as its user.
func (w *workshop) as(script string) string {
	return w.Machine.Root("su " + w.Machine.User + " -c '" + strings.ReplaceAll(script, "'", `'\''`) + "'")
}

const listed = "# Your Skills"

// An agent writes a Skill down with the tools it has. From its next wake on it has it
// before it, in the main conversation and in rooms, while its instructions stay as they
// are; and what is not taken it hears of once.
func TestAnAgentHasItsSkillsBeforeIt(t *testing.T) {
	w := newWorkshop(t, "Ada", "Bea")
	w.Attach()
	w.gives("Ada", space.Exclusive)
	home := w.home("Ada").Conversation
	w.mind("Ada", "home: Bake.", command(writesSkill("bake-bread", "How to bake bread."), 100), say("It is baked."))
	w.tells(home, "Bake.")
	w.passed()
	first := latest(w.asked("Ada"))
	if !strings.Contains(first.System, "# Skills\n") || strings.Contains(first.System, listed) {
		t.Errorf("she is told %s", first.System)
	}

	w.tells(home, "And now?")
	w.passed()
	next := latest(w.asked("Ada"))
	if next.System != first.System || next.CacheKey != first.CacheKey {
		t.Error("a Skill more changes her instructions")
	}
	if got := all(next); strings.Count(got, "- There is bake-bread now: How to bake bread.") != 1 || strings.Contains(got, "\nThe whole of bake-bread.") {
		t.Errorf("she sees %s", got)
	}
	w.tells(home, "And then?")
	w.passed()
	if got := w.sees("Ada", ""); strings.Count(got, "There is bake-bread now") != 1 {
		t.Errorf("she is told again: %s", got)
	}

	// In a room it is in the list from the start.
	room := w.open("Which colour?", "Ada", "Bea")
	w.passed()
	if got := latest(w.asked("Ada")); !inRoom(got) || !strings.Contains(got.System, listed) || !strings.Contains(got.System, "- bake-bread: How to bake bread.") || strings.Contains(all(got), "There is bake-bread now") {
		t.Errorf("in a room she is told %s", all(got))
	}
	if got := latest(w.asked("Bea")); strings.Contains(all(got), "Skill") {
		t.Errorf("Bea hears of Skills: %s", all(got))
	}

	// Changed past her, deleted, and something that is none.
	w.as(writesSkill("bake-bread", "How to bake any bread.") + "; mkdir ~/skills/sketch")
	for range 2 {
		w.tells(home, "What is new?")
		w.passed()
	}
	if got := w.sees("Ada", ""); strings.Count(got, "- bake-bread is now described as: How to bake any bread.") != 1 || strings.Count(got, "- sketch: there is no SKILL.md in it") != 1 {
		t.Errorf("she sees %s", got)
	}
	w.as("rm -r ~/skills/bake-bread")
	w.tells(home, "And now?")
	w.passed()
	if got := w.sees("Ada", ""); strings.Count(got, "- bake-bread is gone") != 1 || strings.Count(got, "- sketch: ") != 1 {
		t.Errorf("she sees %s", got)
	}
	w.tells(room, "Sure?", "Ada")
	w.passed()
	if got := w.sees("Ada", "Which colour?"); strings.Count(got, "- bake-bread is gone") != 1 || strings.Count(got, "- sketch: ") != 1 {
		t.Errorf("in the room she sees %s", got)
	}
}

// After a nap the list is before her as it is, and the notes of the changes are not.
func TestAContextBeginsWithTheSkillsThereAre(t *testing.T) {
	w := newWorkshop(t, "Ada")
	w.undisturbed()
	w.Attach()
	w.gives("Ada", space.Exclusive)
	home, thinks := w.home("Ada").Conversation, w.others["Ada"]
	w.mu.Lock()
	w.others["Ada"] = func(ctx context.Context, req llm.Request) (llm.Result, error) {
		res, err := thinks(ctx, req)
		if strings.Contains(last(req), "you can rest now") {
			res.Text = "We baked."
		}
		return res, err
	}
	w.mu.Unlock()
	w.as("mkdir -p ~/skills/sketch")
	w.tells(home, "Begin.")
	w.passed()
	w.as(writesSkill("bake-bread", "How to bake bread."))
	w.tells(home, "And now?")
	w.passed()
	if got := w.sees("Ada", ""); !strings.Contains(got, "There is bake-bread now") {
		t.Fatalf("she sees %s", got)
	}
	w.slept(1)
	if got := w.sees("Ada", ""); !strings.Contains(got, "goes into a Skill, not into your memory") {
		t.Errorf("when she looks back she is told %s", got)
	}
	w.tells(home, "Good morning.")
	w.passed()
	req := latest(w.asked("Ada"))
	if !strings.Contains(req.System, "- bake-bread: How to bake bread.") {
		t.Errorf("she is told %s", req.System)
	}
	if got := all(req); strings.Contains(got, "There is bake-bread now") || strings.Count(got, "- sketch: ") > 1 {
		t.Errorf("she sees %s", got)
	}
}

// Skills are only where an agent is at home: not on a machine it is a guest on, and not
// on another of its own.
func TestSkillsOfTheUsersOwnMachine(t *testing.T) {
	w := newWorkshop(t, "Ada")
	w.Attach()
	w.gives("Ada", space.Authorized)
	home := w.home("Ada").Conversation
	w.as(writesSkill("private-things", "Of the user."))
	w.mind("Ada", "home: Look.", command("true", 100), say("Yes."))
	w.tells(home, "Look.")
	w.passed()
	if got := all(latest(w.asked("Ada"))); strings.Contains(got, "Skill") || strings.Contains(got, "private-things") {
		t.Errorf("she is told %s", got)
	}
	if n := w.count("SELECT count(*) FROM skills") + w.count("SELECT count(*) FROM skill_syncs"); n != 0 {
		t.Error("something was read there")
	}
	if got := w.as("ls -a ~/.letterati"); strings.Contains(got, "skills") {
		t.Errorf("something was written there: %s", got)
	}
}

// After a goodbye all of them are kept. The machine stays the agent's own, but if it is
// given another at the reunion, they are there before anything is done.
func TestSkillsAfterAGoodbye(t *testing.T) {
	w := newWorkshop(t, "Ada")
	w.Attach()
	w.gives("Ada", space.Exclusive)
	w.agents.Machines = w.Manager
	home := w.home("Ada").Conversation
	w.as(writesSkill("bake-bread", "How to bake bread."))
	w.tells(home, "Begin.")
	w.passed()
	// Her last words are about it, too: it is kept what she does then.
	w.mind("Ada", "home: is saying goodbye to you", command(writesSkill("water-plants", "Which wants how much."), 100), say("Until then."))
	w.goodbye("Ada", "Farewell.")
	w.parted("Ada")
	if n := w.count("SELECT count(*) FROM skills"); n != 2 {
		t.Fatalf("%d versions are kept", n)
	}

	w.mind("Ada", "home: have met again", say("Here I am."))
	w.meets("Ada")
	w.passed()
	if n := w.count("SELECT count(*) FROM skills"); n != 2 {
		t.Fatalf("after the reunion %d versions are kept", n)
	}
	if err := w.Revoke(t.Context(), w.ID, w.ids["Ada"]); err != nil {
		t.Fatal(err)
	}
	w.tells(home, "Without a machine.")
	w.passed()
	if got := latest(w.asked("Ada")); strings.Contains(all(got), listed) {
		t.Errorf("with nowhere to have them she is told %s", all(got))
	}
	next, m := w.AttachAnother("Next")
	w.Give(next.ID, w.ids["Ada"], space.Exclusive)
	w.mind("Ada", "home: Look.", commandIn("Next", "tail -qn1 ~/skills/*/SKILL.md", 100), say("Yes."))
	w.tells(home, "Look.")
	w.passed()
	if got := w.sees("Ada", ""); !strings.Contains(got, "The whole of bake-bread.\nThe whole of water-plants.") ||
		strings.Count(got, "Your main Space is another machine now. These Skills were put back into ~/skills/: bake-bread, water-plants. The software") != 1 || !strings.Contains(got, "- water-plants: Which wants how much.") {
		t.Errorf("she sees %s", got)
	}
	if got := m.Root("ls " + m.Home + "/skills"); got != "bake-bread\nwater-plants" {
		t.Errorf("there is %s", got)
	}
	if n := w.count("SELECT count(*) FROM skills"); n != 2 {
		t.Errorf("%d versions are kept", n)
	}
}

// A machine in the cloud that is stopped is not started when she wakes. Once she does
// something there it is, and what it lacks is there before that.
func TestSkillsOnAMachineThatStops(t *testing.T) {
	t.Parallel()
	f := spacetest.InCloud(t)
	w := &workshop{worldIn(t, f.Pool, f.Bell, func() *space.Manager { return f.Manager }).house("Ada"), f, t}
	w.undisturbed()
	home := w.home("Ada").Conversation
	f.Rent("Cloud")
	if err := f.Revoke(t.Context(), f.ID, f.Agent); err != nil {
		t.Fatal(err)
	}
	w.gives("Ada", space.Exclusive)
	w.mind("Ada", "home: Bake.", commandIn("Cloud", writesSkill("bake-bread", "How to bake bread."), 100), say("Baked."))
	w.tells(home, "Bake.")
	w.passed()
	if n := w.count("SELECT count(*) FROM skills"); n != 1 {
		t.Fatalf("%d versions are kept", n)
	}
	f.Pass(31 * time.Minute)
	f.Await(space.StateStopped)
	w.tells(home, "Are you there?")
	w.passed()
	if got := latest(w.asked("Ada")); !strings.Contains(all(got), "bake-bread") {
		t.Errorf("without the machine she is not told of what is kept: %s", all(got))
	}
	f.Pass(time.Minute)
	if m := f.Cloud.All()[0]; m.Runs != 1 || m.Status == kibotos.WorkspaceStatusAvailable {
		t.Errorf("it was started %d times, and is %s", m.Runs, m.Status)
	}

	// Another main Space, that is stopped before it was ever looked at.
	next, err := f.CreateWorkspace(t.Context(), "Next", "", space.Size{})
	if err != nil {
		t.Fatal(err)
	}
	f.AwaitSpace(next, space.StateConnected)
	f.Pass(31 * time.Minute)
	f.AwaitSpace(next, space.StateStopped)
	if err := f.Revoke(t.Context(), f.ID, w.ids["Ada"]); err != nil {
		t.Fatal(err)
	}
	f.Give(next, w.ids["Ada"], space.Exclusive)
	w.mind("Ada", "home: Look.", commandIn("Next", "tail -n1 ~/skills/bake-bread/SKILL.md", 100), say("Yes."))
	w.tells(home, "Look.")
	w.passed()
	if got := w.sees("Ada", ""); !strings.Contains(got, "}\nThe whole of bake-bread.") || strings.Count(got, "Your main Space is another machine now.") != 1 {
		t.Errorf("she sees %s", got)
	}
}
