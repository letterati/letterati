package daemon_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

// Somebody at work in a project gets at the project, and at nothing else that the
// user of the machine may read.
func TestReadingInAProject(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	// The home directory of a test is among the temporary files.
	s.env = append(s.env, "TMPDIR="+s.home+"/tmp")
	c, _ := s.start(0)
	run := func(script string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "sh", "-ec", script)
		cmd.Dir, cmd.Env = s.home, append(s.env, "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	run(`
		mkdir -p tmp work/sub other plain .ssh real
		for f in tmp/t work/a work/sub/b other/o plain/p .ssh/key real/r; do echo "in $f" >$f; done
		mkfifo work/pipe
		for d in work other; do (cd $d; git init -q; git -c user.name=a -c user.email=a@example.org commit -q --allow-empty -m a); done
		git -C work worktree add -q "$HOME/tree one" -b one; echo "in tree" >"tree one/w"
		git -C other worktree add -q "$HOME/theirs" -b two; echo "in theirs" >theirs/x
		ln -s ../.ssh/key work/link; ln -s ../.ssh work/dir; ln work/a tmp/hard; ln -s "$HOME/tree one/w" plain/totree
		ln -s work linked
	`)
	read := func(project, path string) (string, error) {
		stream, err := c.ReadFile(t.Context(), connect.NewRequest(&spacev1.ReadFileRequest{Path: path, Project: project}))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = stream.Close() }()
		var out strings.Builder
		heeded := false
		for stream.Receive() {
			heeded = heeded || stream.Msg().GetInProject()
			out.Write(stream.Msg().GetData())
		}
		if stream.Err() == nil && !heeded {
			t.Errorf("%s: it does not say that it looked", path)
		}
		return strings.TrimSpace(out.String()), stream.Err()
	}
	at := func(name string) string { return filepath.Join(s.home, name) }
	for _, ok := range []struct{ project, path, want string }{
		{"work", "a", "in work/a"}, {"work", "sub/b", "in work/sub/b"}, {"work", at("work/a"), "in work/a"}, {"work", "~/work/a", "in work/a"},
		{"work/sub", "../a", "in work/a"}, {"work", at("tmp/t"), "in tmp/t"}, {"work", "../tree one/w", "in tree"},
		{"tree one", at("work/a"), "in work/a"}, {"linked", "a", "in work/a"}, {"plain", "p", "in plain/p"},
	} {
		if got, err := read(at(ok.project), ok.path); err != nil || got != ok.want {
			t.Errorf("%s in %s: %q, %v", ok.path, ok.project, got, err)
		}
	}
	outside := func(why, project, path string) {
		t.Helper()
		if got, err := read(at(project), path); connect.CodeOf(err) != connect.CodeOutOfRange || got != "" {
			t.Errorf("%s: %q, %v", why, got, err)
		}
	}
	outside("beside it", "work", at(".ssh/key"))
	outside("upwards", "work", "../.ssh/key")
	outside("through a link", "work", "link")
	outside("through a directory", "work", "dir/key")
	outside("another repository", "work", at("other/o"))
	outside("a worktree of another", "work", at("theirs/x"))
	outside("a repository, from a directory that is in none", "plain", "totree")
	if _, err := read(at("work"), "pipe"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a pipe: %v", err)
	}

	// It can write what it likes into its own repository.
	run(`mkdir -p work/.git/worktrees/x; echo "$HOME/.ssh/.git" >work/.git/worktrees/x/gitdir`)
	outside("a claimed worktree", "work", at(".ssh/key"))
	run(`mv work/.git kept; echo "gitdir: $HOME/other/.git/worktrees/theirs" >work/.git`)
	outside("a claimed repository", "work", at("other/o"))
	run(`rm work/.git; ln -s "$HOME/other/.git" work/.git`)
	outside("a repository through a link", "work", at("other/o"))
	outside("and its worktree", "work", at("theirs/x"))
	run(`rm work/.git; mkdir work/.git; ln -s "$HOME/other/.git/worktrees" work/.git/worktrees`)
	outside("worktrees through a link", "work", at("theirs/x"))

	// All of the home directory may be a repository, for the settings in it.
	run(`rm -r work/.git; git init -q`)
	outside("the home directory", "work", at(".ssh/key"))
	if got, err := read(at("work"), "a"); err != nil || got != "in work/a" {
		t.Errorf("in it: %q, %v", got, err)
	}
}

func TestWhatWasSentIsRemoved(t *testing.T) {
	t.Parallel()
	s := newSpace(t)
	old, young := filepath.Join(s.home, ".letterati/files/a/b/old"), filepath.Join(s.home, ".letterati/files/a/c/young")
	for _, path := range []string{old, young} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if at := time.Now().Add(-31 * 24 * time.Hour); os.Chtimes(old, at, at) != nil {
		t.Fatal("the time of a file cannot be set")
	}
	s.start(0)
	waitFor(t, func() bool { _, err := os.Stat(filepath.Dir(old)); return os.IsNotExist(err) })
	if _, err := os.Stat(young); err != nil {
		t.Error(err)
	}
}
