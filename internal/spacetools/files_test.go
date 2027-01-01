package spacetools_test

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/tests3"
)

func (b *bench) keep(name, what string) events.File {
	b.t.Helper()
	f, err := b.files.Take(b.t.Context(), name, -1, strings.NewReader(what))
	if err != nil {
		b.t.Fatal(err)
	}
	return f
}

// hearsOf says a message with files where the agent is.
func (b *bench) hearsOf(fs ...events.File) {
	b.t.Helper()
	err := pgx.BeginFunc(b.t.Context(), b.Pool, func(tx pgx.Tx) error {
		_, _, err := events.Record(b.t.Context(), tx, events.New{
			RequestID: uuid.NewString(), Kind: events.KindMessage, Conversation: b.agent.Conversation, Payload: events.Message{Files: fs}, At: start,
		})
		return err
	})
	if err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) send(in string, paths ...string) ([]uuid.UUID, spacetools.Result) {
	b.t.Helper()
	ids, res, err := b.tools.Send(b.t.Context(), b.call("say", nil), in, paths)
	if err != nil {
		b.t.Fatalf("send %v: %v", paths, err)
	}
	return ids, res
}

func (b *bench) in(id uuid.UUID) (string, string) {
	b.t.Helper()
	f, err := b.files.Get(b.t.Context(), id)
	if err != nil {
		b.t.Fatal(err)
	}
	r, err := b.files.Open(b.t.Context(), id)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	all, err := io.ReadAll(r)
	if err != nil {
		b.t.Fatal(err)
	}
	return f.Name, string(all)
}

func TestFilesLeaveASpace(t *testing.T) {
	b := newBench(t)
	if ids, res := b.send("Test", "a"); res.Say != "space_unknown" || !res.Refused || ids != nil {
		t.Errorf("without a Space: %+v", res)
	}
	b.Connect()
	home := b.Machine.Home
	b.run("mkdir -p out; echo one > out/a.txt; echo two > 'b c.txt'; ln -s out/a.txt link.md; mkfifo pipe; head -c 1048577 /dev/zero > big; echo no > shut; chmod 0 shut; : > empty", nil)

	ids, res := b.send("Test", "out/a.txt", home+"/b c.txt", "~/link.md", "empty")
	if res.Refused || len(ids) != 4 {
		t.Fatalf("sent %v: %+v", ids, res)
	}
	for i, want := range [][2]string{{"a.txt", "one\n"}, {"b c.txt", "two\n"}, {"link.md", "one\n"}, {"empty", ""}} {
		if name, what := b.in(ids[i]); name != want[0] || what != want[1] {
			t.Errorf("sent %q %q, not %q", name, what, want)
		}
	}

	for _, c := range []struct {
		paths  []string
		say    string
		at     string
		reason string
	}{
		{[]string{"out/a.txt", "nothing"}, "file_missing", home + "/nothing", ""},
		{[]string{"out/a.txt", "out"}, "file_refused", home + "/out", "is not a regular file"},
		{[]string{"pipe"}, "file_refused", home + "/pipe", "file"},
		{[]string{"shut"}, "file_refused", home + "/shut", "permission denied"},
		{[]string{"out/a.txt", "big"}, "file_too_big", home + "/big", ""},
		{[]string{" "}, "file_no_path", "", ""},
		{strings.Split(strings.Repeat("empty ", events.MaxFiles+1), " ")[:events.MaxFiles+1], "files_many", "", ""},
	} {
		ids, res := b.send("Test", c.paths...)
		if ids != nil || !res.Refused || res.Say != c.say || !strings.HasSuffix(c.at, res.File.Path) || !strings.Contains(res.Reason, c.reason) {
			t.Errorf("%v: %v %+v", c.paths, ids, res)
		}
	}
	if _, res := b.send("elsewhere", "out/a.txt"); res.Say != "space_unknown" {
		t.Errorf("a Space there is not: %+v", res)
	}

	// All of it was only for messages, and nobody said one.
	b.clock.Advance(25 * time.Hour)
	if err := b.files.Clear(t.Context()); err != nil || b.count("SELECT count(*) FROM files") != 0 {
		t.Errorf("%d files are left, %v", b.count("SELECT count(*) FROM files"), err)
	}
}

func TestAFileComesIntoASpace(t *testing.T) {
	b := newBench(t)
	b.Attach()
	b.Give(b.ID, b.agent.ID, space.Authorized)
	plan, sheet, secret := b.keep("Plan für Oslo.txt", "the plan"), b.keep("a.csv", strings.Repeat("1,2\n", 200_000)), b.keep("secret.txt", "x")
	b.hearsOf(plan, sheet)
	home := b.Machine.Home
	save := func(a args) spacetools.Result { return b.make(b.call(spacetools.SaveAttachment, a)) }

	if got := save(args{"file": plan.Number}); got.Say != "file_saved" || got.File.Path != home+"/"+plan.Name || got.Files[0].ID != plan.ID {
		t.Fatalf("saved: %+v", got)
	}
	if got := save(args{"file": sheet.Number, "path": "deep/er/b.csv"}); got.Say != "file_saved" {
		t.Errorf("into a directory: %+v", got)
	}
	if got := b.run("cat 'Plan für Oslo.txt'; wc -c < deep/er/b.csv", nil).Command.Output; got != "the plan800000" {
		t.Errorf("there is %q", got)
	}
	// What is there stays, unless the agent says otherwise.
	b.run("echo mine > 'Plan für Oslo.txt'", nil)
	if got := save(args{"file": plan.Number}); got.Say != "file_there" || !got.Refused {
		t.Errorf("over a file: %+v", got)
	}
	if got := b.run("cat 'Plan für Oslo.txt'", nil).Command.Output; got != "mine" {
		t.Errorf("there is %q", got)
	}
	if got := save(args{"file": plan.Number, "replace": true}); got.Say != "file_saved" || b.run("cat 'Plan für Oslo.txt'", nil).Command.Output != "the plan" {
		t.Errorf("over a file, as it was told: %+v", got)
	}
	if n := b.count("SELECT count(*) FROM space_log WHERE kind = 'create' AND state = 'done'"); n != 2 {
		t.Errorf("%d new files in the log", n)
	}

	// Nobody gets at what was said elsewhere, or not at all.
	for _, n := range []int64{secret.Number, 0, 999} {
		if got := save(args{"file": n}); got.Say != "file_unknown" || got.Files[0].Number != n {
			t.Errorf("file %d: %+v", n, got)
		}
	}
	bea := b.somebody("Bea")
	b.Give(b.ID, bea.ID, space.Authorized)
	c := b.call(spacetools.SaveAttachment, args{"file": plan.Number})
	c.Agent, c.Member = bea.ID, bea.Member
	if got := b.make(c); got.Say != "file_unknown" {
		t.Errorf("of another agent's conversation: %+v", got)
	}
}

func TestAPictureInASpace(t *testing.T) {
	b := newBench(t)
	b.Connect()
	f := b.keep("chart.png", string(tests3.PNG(300, 200)))
	b.hearsOf(f)
	b.make(b.call(spacetools.SaveAttachment, args{"file": f.Number}))
	got := b.make(b.call(spacetools.ReadFile, args{"path": "chart.png"}))
	if got.Say != "file_picture" || got.Refused || len(got.Pictures()) != 1 || got.Pictures()[0].Copy == "" || got.Pictures()[0].Width != 300 {
		t.Fatalf("a picture: %+v", got)
	}
	// It stays, though it is in no message.
	b.clock.Advance(25 * time.Hour)
	if err := b.files.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := b.files.Copy(t.Context(), got.Pictures()[0].ID); err != nil {
		t.Errorf("its copy: %v", err)
	}
	b.run("head -c 60 chart.png > half.png; { cat chart.png; head -c 1048576 /dev/zero; } > huge.png", nil)
	for _, path := range []string{"half.png", "huge.png"} {
		if got := b.make(b.call(spacetools.ReadFile, args{"path": path})); got.Say != "file_picture_shut" || !got.Refused || got.Pictures() != nil {
			t.Errorf("%s: %+v", path, got)
		}
	}
}
