package spacetools_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/drive"
	"github.com/letterati/letterati/internal/spacetools"
)

// What an agent keeps in its Drive is there without a machine, once the result of the call is,
// and nobody else has it.
func TestTheDriveKeepsFiles(t *testing.T) {
	b := newBench(t)
	read := func(path string) spacetools.Result {
		t.Helper()
		return b.make(b.call(spacetools.ReadFile, args{"path": "drive:" + path}))
	}
	edit := func(path, old, text string) spacetools.Call {
		return b.call(spacetools.EditFile, args{"path": "drive:" + path, "old_text": old, "new_text": text})
	}
	want := func(say string, got spacetools.Result) {
		t.Helper()
		if got.Say != say {
			t.Errorf("want %s: %+v", say, got)
		}
	}
	if got := read("/"); got.Say != "file_directory" || len(got.Listed) != 0 {
		t.Errorf("an empty one: %+v", got)
	}
	if got := b.make(edit("garden/plan.md", "", "peas\n")); got.Say != "edit_created" || got.File.Path != "drive:/garden/plan.md" {
		t.Errorf("made: %+v", got)
	}
	want("edit_exists", b.make(edit("~/garden//plan.md", "", "beans\n")))
	want("file_no_directory", b.make(edit("garden/plan.md/b", "", "beans\n")))
	want("file_is_directory", b.make(edit("garden", "", "beans\n")))
	want("file_path", b.make(edit("/", "", "beans\n")))

	// A core that is killed before the result is written has changed nothing.
	lost := edit("garden/plan.md", "peas", "lost")
	first := edit("garden/plan.md", "peas", "beans")
	changed, err := b.tools.Do(t.Context(), lost)
	if err != nil || changed.Say != "edit_saved" {
		t.Fatalf("not yet written: %+v %v", changed, err)
	}
	if got := read("garden/plan.md"); got.File.Text != "1\tpeas" {
		t.Errorf("before the result: %+v", got)
	}
	err = pgx.BeginFunc(t.Context(), b.Pool, func(tx pgx.Tx) error {
		known, err := b.tools.Interrupted(t.Context(), tx, lost)
		want("edit_undone", known)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	// Nor does one that read it before somebody else changed it overwrite that.
	want("edit_saved", b.make(first))
	err = pgx.BeginFunc(t.Context(), b.Pool, func(tx pgx.Tx) error {
		late, err := b.tools.Settle(t.Context(), tx, changed)
		if late.Say != "file_changed" || !late.Refused {
			t.Errorf("too late: %+v", late)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	want("edit_created", b.make(edit("garden/old/note.md", "", "x")))
	want("file_moved", b.make(b.call(spacetools.MoveFile, args{"from_path": "drive:garden/old/note.md", "to_path": "drive:"})))
	want("file_there", b.make(b.call(spacetools.MoveFile, args{"from_path": "drive:/note.md", "to_path": "drive:garden/plan.md"})))
	if got := read(""); len(got.Listed) != 2 || got.Listed[0].Name != "garden" || !got.Listed[0].Dir || got.Listed[1].Name != "note.md" {
		t.Errorf("the top: %+v", got)
	}
	want("file_deleted", b.make(b.call(spacetools.DeleteFile, args{"path": "drive:note.md"})))
	want("file_missing", read("note.md"))

	// It lasts, and only that is left of all that was taken in.
	b.clock.Advance(25 * time.Hour)
	if err := b.files.Clear(t.Context()); err != nil || b.count("SELECT count(*) FROM files") != 1 {
		t.Errorf("%d files are left, %v", b.count("SELECT count(*) FROM files"), err)
	}
	ids, res := b.send("Drive:garden/plan.md")
	if res.Refused || len(ids) != 1 {
		t.Fatalf("sent: %+v", res)
	}
	if name, what := b.in(ids[0]); name != "plan.md" || what != "beans\n" {
		t.Errorf("sent %q %q", name, what)
	}
	ada := b.agent
	b.agent = b.somebody("Bea")
	want("file_missing", read("garden/plan.md"))
	b.agent = ada

	// To a machine and back.
	b.Connect()
	move := func(from, to string, replace bool) spacetools.Result {
		t.Helper()
		return b.make(b.call(spacetools.CopyFile, args{"from_path": from, "to_path": to, "replace": replace}))
	}
	want("file_copied", move("drive:garden/plan.md", "Test:plan.md", false))
	b.run("echo corn >> plan.md", nil)
	want("file_there", move("Test:plan.md", "drive:garden/", false))
	want("file_copied", move("Test:plan.md", "drive:garden/", true))
	if got := read("garden/plan.md"); got.File.Text != "1\tbeans\n2\tcorn" {
		t.Errorf("came back: %+v", got)
	}
	want("file_missing", move("Test:nothing", "drive:a", false))
	want("space_refused", move("Test:.", "drive:a", false))
	want("file_nowhere", move("plan.md", "drive:a", false))
	all, err := drive.All(t.Context(), b.Pool, drive.Of{Agent: b.agent.ID})
	if err != nil || len(all) != 1 || all[0].ID == uuid.Nil || all[0].Size != int64(len("beans\ncorn\n")) || strings.HasPrefix(all[0].Path, "/") {
		t.Errorf("in the end: %+v %v", all, err)
	}
}
