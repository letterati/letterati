package codingagent_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

// project makes a repository on the machine, with a branch that left main, another
// worktree, and something beside them.
func (d *desk) project() (home string) {
	d.T.Helper()
	d.Machine.Root("su " + d.Machine.User + ` -c 'bash -e' <<'END'
export GIT_AUTHOR_NAME=T GIT_AUTHOR_EMAIL=t@example.com GIT_COMMITTER_NAME=T GIT_COMMITTER_EMAIL=t@example.com
mkdir -p ~/project ~/beside; cd ~/project; echo hidden >~/beside/drawer
git init -q -b main
seq 20 >kept; seq 30 50 >before; echo a >a; echo .env >.gitignore
git add -A; git commit -qm one
git checkout -qb work
git worktree add -q ../side -b side
git mv before after; echo b >>a; git commit -qam two
echo x >.env; printf '\211PNG\r\n\032\n0000' >new.png; ln -s ../beside out; mkdir sub; echo s >sub/s
echo side >../side/b
END`)
	return d.Machine.Home
}

func (d *desk) openIn(directory, text string) {
	d.T.Helper()
	d.room = uuid.New()
	if err := d.host.Open(d.T.Context(), codingagent.Opening{ID: d.room, Space: d.ID, Directory: directory, Vendor: d.vendor, Text: text, TZ: "UTC", Language: "en"}); err != nil {
		d.T.Fatal(err)
	}
}

func (d *desk) sees(want codingagent.Sight) codingagent.Workplace {
	d.T.Helper()
	w, err := d.host.Workplace(d.T.Context(), d.room)
	if err != nil || w.Sight != want {
		d.T.Fatalf("its workplace is %+v, %v, not %s", w, err, want)
	}
	return w
}

func TestWhereItWorks(t *testing.T) {
	d := newDesk(t)
	l := &logs{Writer: t.Output()}
	d.Log = l
	d.Core(0)
	d.run()
	d.Await(space.StateConnected)
	home := d.project()
	project, side := home+"/project", home+"/side"
	d.openIn(project, "edit before; edit a; edit "+project+"/a; fails kept; edit .env; edit "+home+"/beside/drawer; edit "+side+"/b; runs git status; Done.")
	d.until("its answer", func() bool { return strings.HasSuffix(d.talk(), "It: Done.") })

	w := d.sees(codingagent.SightOpen)
	if w.Directory != project || !w.Repository || len(w.Trees) != 2 || w.Trees[0] != (space.Tree{Path: project, Branch: "work"}) || w.Trees[1].Path != side || w.Recent != side {
		t.Errorf("it works in %+v", w)
	}

	ctx := t.Context()
	steps := d.steps(d.turns()[0].ID)
	at := func(file string) int64 {
		t.Helper()
		for _, s := range slices.Backward(steps) {
			if len(s.Files) == 1 && s.Files[0].Path == file {
				return s.ID
			}
		}
		t.Fatalf("no step has %s", file)
		return 0
	}
	work, err := d.host.Work(ctx, d.room, "")
	if err != nil {
		t.Fatal(err)
	}
	changed := map[string]codingagent.Changed{}
	for _, f := range work.Files {
		changed[f.Path] = f
	}
	if work.Against != "main" || len(changed) != 5 || !work.At.Equal(d.clock.Now()) {
		t.Errorf("changed against %q: %+v", work.Against, work.Files)
	}
	if f := changed["a"]; f.Kind != space.KindChange || f.Added != 1 || f.Step != at(project+"/a") || f.Turn == uuid.Nil {
		t.Errorf("a is %+v", f)
	}
	if f := changed["after"]; f.Kind != space.KindRename || f.From != "before" || f.Step != at("before") {
		t.Errorf("the renamed one is %+v", f)
	}
	if f := changed["sub/s"]; f.Kind != space.KindAdd || f.Step != 0 {
		t.Errorf("one that no step changed is %+v", f)
	}
	var edited []string
	for _, f := range work.Edited {
		edited = append(edited, f.Path)
		if f.Edits != 1 || f.Kind != "change" || f.Step != at(f.Path) {
			t.Errorf("edited %+v", f)
		}
	}
	if want := []string{side + "/b", home + "/beside/drawer", ".env"}; !slices.Equal(edited, want) {
		t.Errorf("edited %v, not %v", edited, want)
	}
	if work, err := d.host.Work(ctx, d.room, side); err != nil || len(work.Files) != 1 || work.Files[0].Path != "b" || work.Files[0].Step != at(side+"/b") || len(work.Edited) != 4 {
		t.Errorf("in the other tree %+v %v", work, err)
	}
	if diff, _, err := d.host.Diff(ctx, d.room, "", "a", ""); err != nil || !strings.Contains(diff, "+b\n") {
		t.Errorf("the diff %q %v", diff, err)
	}

	edits, more, err := d.host.Edits(ctx, d.room, ".env")
	if err != nil || more || len(edits) != 1 || edits[0].Step != at(".env") || !strings.Contains(edits[0].Diff, "+c") {
		t.Errorf("the edits %+v %v", edits, err)
	}
	for _, none := range []string{"", "kept", "a\x00", "/etc/passwd"} {
		if _, _, err := d.host.Edits(ctx, d.room, none); !errors.Is(err, codingagent.ErrNone) {
			t.Errorf("the edits of %q: %v", none, err)
		}
		if _, err := d.host.See(ctx, d.room, "", none, true); !errors.Is(err, codingagent.ErrNone) {
			t.Errorf("read %q as edited: %v", none, err)
		}
	}
	for file, want := range map[string]codingagent.SeenKind{"a": codingagent.SeenText, "new.png": codingagent.SeenPicture} {
		if seen, err := d.host.See(ctx, d.room, "", file, false); err != nil || seen.Kind != want || len(seen.Data) == 0 || seen.More {
			t.Errorf("%s: %+v %v", file, seen, err)
		}
	}
	for file, want := range map[string]string{".env": "x\n", home + "/beside/drawer": "hidden\n"} {
		if seen, err := d.host.See(ctx, d.room, "", file, true); err != nil || string(seen.Data) != want {
			t.Errorf("the edited %s: %+v %v", file, seen, err)
		}
	}
	outside := make([]error, 4)
	_, outside[0] = d.host.See(ctx, d.room, "", "../beside/drawer", false)
	_, outside[1] = d.host.See(ctx, d.room, home+"/beside", "drawer", false)
	_, _, outside[2] = d.host.Browse(ctx, d.room, "", "out", false)
	_, outside[3] = d.host.Work(ctx, d.room, home+"/beside")
	for i, err := range outside {
		if err == nil || errors.Is(err, space.ErrNotConnected) {
			t.Errorf("way %d out of it: %v", i, err)
		}
	}
	files, _, err := d.host.Browse(ctx, d.room, "", "", false)
	var names []string
	for _, f := range files {
		names = append(names, f.Name)
	}
	if err != nil || slices.Contains(names, ".env") || !slices.Contains(names, "out") || names[0] != "sub" {
		t.Errorf("there are %v %v", names, err)
	}

	if found, err := d.host.FindFiles(ctx, d.room, "AFT"); err != nil || !slices.Equal(found, []string{"after"}) {
		t.Errorf("found %q %v", found, err)
	}

	// It is told which line the user means.
	if err := pgx.BeginFunc(ctx, d.Pool, func(tx pgx.Tx) error {
		return rooms.Say(ctx, tx, rooms.Said{Conversation: d.room, ID: uuid.New(), Text: "> a:2\n> `b`\n\nWhy?", Marks: []events.Mark{{Start: 2, End: 5, File: &events.Place{Path: "a", Line: 2}}}}, d.clock.Now())
	}); err != nil {
		t.Fatal(err)
	}
	d.Bell.Ring()
	d.until("it to hear that", func() bool {
		return strings.Contains(strings.Join(d.left("heard"), "\n"), "_a:2_>_`b`__Why?")
	})

	// And which message.
	if err := pgx.BeginFunc(ctx, d.Pool, func(tx pgx.Tx) error {
		return rooms.Say(ctx, tx, rooms.Said{Conversation: d.room, ID: uuid.New(), Text: "Again?", ReplyTo: &rooms.ReplyTo{Text: "Why?", Own: true}}, d.clock.Now())
	}); err != nil {
		t.Fatal(err)
	}
	d.Bell.Ring()
	d.until("it to hear that too", func() bool {
		return strings.Contains(strings.Join(d.left("heard"), "\n"), "Again?__[In_reply_to_what_the_user_said]_>_Why?")
	})

	// A command says where it went.
	d.say("runs cd " + project + "/sub && ls; runs cd " + side + " && ls; edit a; Two.")
	d.until("its answer", func() bool { return strings.HasSuffix(d.talk(), "It: Two.") })
	if w := d.sees(codingagent.SightOpen); w.Recent != side {
		t.Errorf("it was last in %s", w.Recent)
	}

	d.Machine.Root("mv " + project + " " + home + "/elsewhere")
	d.sees(codingagent.SightGone)
	if err := d.SetEnabled(ctx, d.ID, false); err != nil {
		t.Fatal(err)
	}
	d.until("the machine to be away", func() bool { return !d.Connected(d.ID) })
	d.sees(codingagent.SightAway)
	if _, err := d.host.Work(ctx, d.room, ""); !errors.Is(err, space.ErrNotConnected) {
		t.Errorf("what changed while it is away: %v", err)
	}
	if n := d.count("SELECT count(*) FROM space_log"); n != 0 {
		t.Errorf("%d entries in the log of what agents did", n)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, name := range []string{"beside", "drawer", ".env", "/project"} {
		if strings.Contains(l.all.String(), name) {
			t.Errorf("the log has %q", name)
		}
	}
}

func TestWhereItWorksWithoutARepository(t *testing.T) {
	d := newDesk(t)
	d.openIn("", "edit notes; edit notes; Done.")
	d.until("its answer", func() bool { return strings.HasSuffix(d.talk(), "It: Done.") })
	if w := d.sees(codingagent.SightOpen); w.Repository || len(w.Trees) != 1 || w.Recent != w.Directory {
		t.Errorf("it works in %+v", w)
	}
	if w, err := d.host.Work(t.Context(), d.room, ""); err != nil || len(w.Files) != 0 || len(w.Edited) != 1 || w.Edited[0].Edits != 2 {
		t.Errorf("it did %+v %v", w, err)
	}
	// A room of agents has no such place.
	if _, err := d.host.Workplace(t.Context(), uuid.New()); !errors.Is(err, codingagent.ErrNone) {
		t.Errorf("a room without one: %v", err)
	}
	// Nor can it be seen any more once the Space is somebody's own.
	d.Give(d.ID, d.Agent, space.Exclusive)
	d.sees(codingagent.SightShut)
	if found, err := d.host.FindFiles(t.Context(), d.room, "notes"); !errors.Is(err, space.ErrNotFound) {
		t.Errorf("found %q there: %v", found, err)
	}
}

func terminals(d *desk) error {
	all, err := d.host.Terminals(d.T.Context(), d.room)
	if err == nil {
		_, err = all.List(d.T.Context())
	}
	return err
}

// In an agent's own Space the user sees where the coding agent works and nothing
// beside it, for as long as that one may work there.
func TestWhereItWorksInAnOwnSpace(t *testing.T) {
	t.Parallel()
	for name, shut := range map[string]func(*desk) error{
		"removed": func(d *desk) error { return d.rooms.Remove(d.T.Context(), d.room, d.Agent) },
		// What the user does there goes on without the coding agent, and ends with her.
		"removed last": func(d *desk) error {
			if err := d.rooms.Remove(d.T.Context(), d.room, d.agent().ID); err != nil {
				return err
			}
			d.sees(codingagent.SightOpen)
			if err := terminals(d); err != nil {
				return err
			}
			return d.rooms.Remove(d.T.Context(), d.room, d.Agent)
		},
		"paused": func(d *desk) error {
			d.exec("UPDATE agents SET awake_at = now(), dormant_since = now()")
			return nil
		},
		"taken back": func(d *desk) error { return d.Revoke(d.T.Context(), d.ID, d.Agent) },
		"shared":     func(d *desk) error { return d.ChangeGrant(d.T.Context(), d.ID, d.Agent, space.Authorized, "") },
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t)
			d.met()
			d.Give(d.ID, d.Agent, space.Exclusive)
			home := d.project()
			d.bringsTo(home+"/project", true, "now; edit a; One.")
			d.wakes(1, "One.")
			if w := d.sees(codingagent.SightOpen); w.Directory != home+"/project" || len(w.Trees) != 2 {
				t.Errorf("it works in %+v", w)
			}
			ctx := t.Context()
			calls := func() map[string]error {
				_, work := d.host.Work(ctx, d.room, "")
				_, _, diff := d.host.Diff(ctx, d.room, "", "a", "")
				_, _, list := d.host.Browse(ctx, d.room, home+"/side", "", true)
				_, see := d.host.See(ctx, d.room, "", "a", false)
				_, edited := d.host.See(ctx, d.room, "", "a", true)
				return map[string]error{"work": work, "diff": diff, "list": list, "see": see, "see edited": edited, "terminals": terminals(d)}
			}
			for what, err := range calls() {
				if err != nil {
					t.Errorf("%s: %v", what, err)
				}
			}
			for _, tree := range []string{home, home + "/beside", "/", home + "/project/sub"} {
				if files, _, err := d.host.Browse(ctx, d.room, tree, "", true); err == nil {
					t.Errorf("%s is seen: %+v", tree, files)
				}
			}
			if _, err := d.host.See(ctx, d.room, "", "out/drawer", false); err == nil {
				t.Error("a link was followed")
			}
			if _, err := d.host.Directories(ctx, d.ID, "~", ""); !errors.Is(err, space.ErrExclusive) {
				t.Errorf("the rest of the machine: %v", err)
			}

			if err := shut(d); err != nil {
				t.Fatal(err)
			}
			d.sees(codingagent.SightShut)
			for what, err := range calls() {
				if !errors.Is(err, space.ErrNotFound) && !errors.Is(err, codingagent.ErrNone) {
					t.Errorf("%s after that: %v", what, err)
				}
			}
		})
	}
}
