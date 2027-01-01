package daemon_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
	"github.com/letterati/letterati/rpc/letterati/space/v1/spacev1connect"
)

// looker looks at projects in a home directory of its own.
type looker struct {
	*space
	c spacev1connect.DaemonServiceClient
}

func newLooker(t *testing.T) *looker {
	t.Helper()
	s := newSpace(t)
	s.env = append(s.env, "TMPDIR="+s.home+"/tmp")
	if err := os.Mkdir(filepath.Join(s.home, "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	c, _ := s.start(0)
	return &looker{s, c}
}

func (l *looker) at(name string) string { return filepath.Join(l.home, name) }

// run runs a script in the home directory. In it, ci commits all there is.
func (l *looker) run(script string) {
	l.t.Helper()
	cmd := exec.CommandContext(l.t.Context(), "bash", "-ec", `ci() { git add -A && git commit -qm "$1"; }; `+script)
	cmd.Dir = l.home
	cmd.Env = append(l.env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_COUNT=3", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=a", "GIT_CONFIG_KEY_1=user.email",
		"GIT_CONFIG_VALUE_1=a@example.org", "GIT_CONFIG_KEY_2=init.defaultBranch", "GIT_CONFIG_VALUE_2=main")
	if out, err := cmd.CombinedOutput(); err != nil {
		l.t.Fatalf("%v: %s", err, out)
	}
}

func (l *looker) tree(project, tree string) *spacev1.Tree {
	t := &spacev1.Tree{Project: l.at(project)}
	if tree != "" {
		t.Path = []byte(l.at(tree))
	}
	return t
}

func (l *looker) look(project string) *spacev1.LookAtProjectResponse {
	l.t.Helper()
	res, err := l.c.LookAtProject(l.t.Context(), connect.NewRequest(&spacev1.LookAtProjectRequest{Project: l.at(project)}))
	if err != nil {
		l.t.Fatal(err)
	}
	return res.Msg
}

// trees are the places of a project, relative to the home directory, with the
// branches.
func (l *looker) trees(project string) string {
	l.t.Helper()
	var out []string
	for _, one := range l.look(project).GetTrees() {
		path, _ := strings.CutPrefix(string(one.GetPath()), l.home+"/")
		out = append(out, path+"="+one.GetBranch())
	}
	return strings.Join(out, " ")
}

func (l *looker) changes(project, tree string) *spacev1.ListChangesResponse {
	l.t.Helper()
	res, err := l.c.ListChanges(l.t.Context(), connect.NewRequest(&spacev1.ListChangesRequest{Tree: l.tree(project, tree)}))
	if err != nil {
		l.t.Fatal(err)
	}
	return res.Msg
}

// listed writes changes down, one on each line.
func listed(res *spacev1.ListChangesResponse) string {
	var out strings.Builder
	for _, c := range res.GetChanges() {
		fmt.Fprintf(&out, "%s %q", strings.ToLower(strings.TrimPrefix(c.GetKind().String(), "KIND_")), c.GetPath())
		if len(c.GetFrom()) > 0 {
			fmt.Fprintf(&out, " from %q", c.GetFrom())
		}
		if c.GetBinary() {
			out.WriteString(" binary")
		} else {
			fmt.Fprintf(&out, " +%d -%d", c.GetAdded(), c.GetRemoved())
		}
		if c.GetOldMode() != 0 && c.GetNewMode() != 0 && c.GetOldMode() != c.GetNewMode() {
			fmt.Fprintf(&out, " %o to %o", c.GetOldMode(), c.GetNewMode())
		}
		out.WriteString("\n")
	}
	return out.String()
}

func (l *looker) diff(project, path, from string) (string, error) {
	res, err := l.c.GetChange(l.t.Context(), connect.NewRequest(&spacev1.GetChangeRequest{Tree: l.tree(project, ""), Path: []byte(path), From: []byte(from)}))
	if err != nil {
		return "", err
	}
	return string(res.Msg.GetDiff()), nil
}

func (l *looker) list(project, tree, path string, ignored bool) ([]string, error) {
	res, err := l.c.ListProjectFiles(l.t.Context(), connect.NewRequest(&spacev1.ListProjectFilesRequest{Tree: l.tree(project, tree), Path: []byte(path), Ignored: ignored}))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range res.Msg.GetFiles() {
		name := string(f.GetName())
		switch f.GetKind() {
		case spacev1.FileKind_FILE_KIND_DIRECTORY:
			name += "/"
		case spacev1.FileKind_FILE_KIND_LINK:
			name += "@" + string(f.GetTarget())
		case spacev1.FileKind_FILE_KIND_OTHER:
			name += "|"
		}
		if f.GetIgnored() {
			name += " ignored"
		}
		out = append(out, name)
	}
	return out, nil
}

func (l *looker) find(project, words string) []string {
	l.t.Helper()
	res, err := l.c.FindProjectFiles(l.t.Context(), connect.NewRequest(&spacev1.FindProjectFilesRequest{Tree: l.tree(project, ""), Words: words, Limit: 20}))
	if err != nil {
		l.t.Fatal(err)
	}
	var out []string
	for _, path := range res.Msg.GetPaths() {
		out = append(out, string(path))
	}
	return out
}

func (l *looker) read(req *spacev1.ReadProjectFileRequest) (string, error) {
	req.Limit = 1000
	res, err := l.c.ReadProjectFile(l.t.Context(), connect.NewRequest(req))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(res.Msg.GetData())), nil
}

func same(t *testing.T, what, got, want string) {
	t.Helper()
	if want = strings.TrimPrefix(want, "\n"); got != want {
		t.Errorf("%s:\n%s\nwant:\n%s", what, got, want)
	}
}

func isCode(t *testing.T, what string, err error, want connect.Code) {
	t.Helper()
	if connect.CodeOf(err) != want {
		t.Errorf("%s: %v, want %v", what, err, want)
	}
}

const grown = `for i in 1 2 3 4 5 6 7 8 9 10; do echo "line $i"; done`

// All that differs from where the branch left the default one is told, whatever has
// become of it in git.
func TestChanges(t *testing.T) {
	t.Parallel()
	l := newLooker(t)
	l.run(`
		git init -q work; cd work
		` + grown + ` >long; seq 20 40 >moved; seq 10 >gone; cp long mode; cp long staged; cp long back; cp long touched
		printf 'a\0b' >binary; echo '*.log' >.gitignore; echo x >kind; echo x >taken
		ci one
		git checkout -qb topic
		sed -i 's/line 5/line five/' long; ci two
		git checkout -q main; echo later >later; ci "on main"; git checkout -q topic
		sed -i 's/line 1$/line one/' staged; git add staged; sed -i '$d' staged
		git mv moved elsewhere
		rm gone; chmod +x mode; printf 'a\0c' >binary; printf 'new\nfile' >new; echo no >a.log; mkdir dir; echo in >dir/in; : >empty
		echo y >>back; ci back; git checkout -q main -- back
		rm kind; ln -s /etc/hostname kind
		git rm -q --cached taken; echo y >>taken
		sleep 0.01; touch touched
		cp .git/index ../before; find .git -type f -printf '%p %T@ %s\n' | sort >../before.txt
	`)
	res := l.changes("work", "")
	same(t, "the changes", listed(res), `
change "binary" binary
add "dir/in" +1 -0
rename "elsewhere" from "moved" +0 -0
add "empty" +0 -0
delete "gone" +0 -10
change "kind" +1 -1 100644 to 120000
change "long" +1 -1
change "mode" +0 -0 100644 to 100755
add "new" +2 -0
change "staged" +1 -2
change "taken" +1 -0
`)
	if res.GetAgainst() != "main" || res.GetTruncated() {
		t.Errorf("compared with %q, truncated %v", res.GetAgainst(), res.GetTruncated())
	}
	for _, one := range []struct{ path, from, want string }{
		{"new", "", "@@ -0,0 +1,2 @@\n+new\n+file\n\\ No newline at end of file\n"},
		{"kind", "", "@@ -1 +0,0 @@\n-x\n@@ -0,0 +1 @@\n+/etc/hostname\n\\ No newline at end of file\n"},
		{"taken", "", "@@ -1 +1,2 @@\n x\n+y\n"},
		{"elsewhere", "moved", ""}, {"binary", "", ""}, {"mode", "", ""}, {"empty", "", ""},
		{"long", "", "@@ -2,7 +2,7 @@ line 1\n line 2\n line 3\n line 4\n-line 5\n+line five\n line 6\n line 7\n line 8\n"},
	} {
		got, err := l.diff("work", one.path, one.from)
		if err != nil {
			t.Errorf("%s: %v", one.path, err)
		}
		same(t, one.path, got, one.want)
	}
	for _, path := range []string{"touched", "a.log", "later", "none"} {
		_, err := l.diff("work", path, "")
		isCode(t, path, err, connect.CodeNotFound)
	}
	for _, path := range []string{"", "..", "../work/long", ".git/config", "/etc/hostname", "dir//in", "./long"} {
		_, err := l.diff("work", path, "")
		isCode(t, path, err, connect.CodeOutOfRange)
	}
	// Nothing was written there, and nothing left behind.
	l.run(`cd work; cmp .git/index ../before; find .git -type f -printf '%p %T@ %s\n' | sort | diff ../before.txt -; [ -z "$(ls ../tmp)" ]`)

	// A file that has become a directory, and one in conflict.
	l.run(`cd work; git reset -q --hard; git clean -qfd; rm long; mkdir long; echo in >long/in
		git checkout -q main -- mode; echo a >mode; git add mode; git commit -qm mode
		git checkout -qf main; echo b >mode; ci other; git checkout -qf topic; git merge -q main || true; rm -rf long; mkdir long; echo in >long/in`)
	got := listed(l.changes("work", ""))
	for _, want := range []string{"delete \"long\"", "add \"long/in\" +1 -0", "change \"mode\" +5 -"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in\n%s", want, got)
		}
	}
	if n := strings.Count(got, `"mode"`); n != 1 {
		t.Errorf("a file in conflict is told of %d times", n)
	}
	if diff, err := l.diff("work", "long", ""); err != nil || !strings.HasPrefix(diff, "@@ -1,10 +0,0 @@\n") || strings.Contains(diff, "+in") {
		t.Errorf("a file whose name is a directory now: %q, %v", diff, err)
	}
}

func TestWhatIsComparedWith(t *testing.T) {
	t.Parallel()
	l := newLooker(t)
	against := func(name, want, files string) {
		t.Helper()
		res := l.changes(name, "")
		var paths []string
		for _, c := range res.GetChanges() {
			paths = append(paths, string(c.GetPath()))
		}
		if got := strings.Join(paths, " "); res.GetAgainst() != want || got != files {
			t.Errorf("%s: compared with %q: %q, want %q: %q", name, res.GetAgainst(), got, want, files)
		}
	}
	l.run(`git init -q empty; cd empty; echo x >staged; git add staged; echo y >new`)
	against("empty", "", "new staged")
	l.run(`git init -qb odd none; cd none; echo x >x; ci one; echo y >y; ci two; echo z >z`)
	against("none", "", "z")
	l.run(`git init -qb master master; cd master; echo x >x; ci one; git checkout -qb topic; echo y >y; ci two; echo z >z; git checkout -q --detach`)
	against("master", "master", "y z")

	// What the remote calls its default branch counts before any name, and what was
	// not pushed yet is a change.
	l.run(`git init -qb trunk far; cd far; echo x >x; ci one; git branch main; echo y >y; ci two; cd ..
		git clone -q far clone; cd clone; echo z >z; ci three`)
	against("clone", "trunk", "z")
	l.run(`git -C clone remote set-head origin -d`)
	against("clone", "main", "y z")

	// A clone without the past may not know where the branches part.
	l.run(`cd far; git checkout -qb topic; echo a >a; ci four; echo b >b; ci five; git checkout -q trunk; cd ..
		git clone -q --depth 1 --no-single-branch -b topic "file://$HOME/far" shallow; echo c >shallow/c`)
	against("shallow", "", "c")
	l.run(`git init -q --object-format=sha256 long; cd long; echo x >x; ci one; git checkout -qb topic; echo y >y; ci two; echo z >z`)
	against("long", "main", "y z")
	l.run(`git init -q split; cd split; echo x >x; ci one; git update-index --split-index; echo y >y; git add y`)
	against("split", "main", "y")

	// A repository in another is one file of it, and a repository itself.
	l.run(`git -C master checkout -q master; git init -q outer; cd outer; echo x >x; ci one; git -c protocol.file.allow=always submodule --quiet add "$HOME/master" sub; ci sub; echo n >sub/n; git init -q nested; echo n >nested/n`)
	against("outer", "main", "")
	against("outer/sub", "master", "n")
	if got := l.trees("outer/sub"); got != "outer/sub=" {
		t.Errorf("the trees of a submodule: %s", got)
	}
}

// Whatever the settings of a repository say, nothing of it runs here.
func TestNothingRuns(t *testing.T) {
	t.Parallel()
	l := newLooker(t)
	l.run(`
		git init -q work; cd work; echo a >a; echo b >b.x; echo c >c.x; ci one
		cat >../ran.sh <<-'S'
			#!/bin/sh
			echo "$0 $*" >>"` + l.home + `/ran"
			cat
		S
		chmod +x ../ran.sh; R="$HOME/ran.sh"
		git config core.fsmonitor "$R"; git config diff.external "$R"; git config core.pager "$R"; git config pager.diff "$R"
		git config diff.x.command "$R"; git config diff.x.textconv "$R"; git config core.sshCommand "$R"; git config core.alternateRefsCommand "$R"
		git config filter.x.clean "$R"; git config filter.x.smudge "$R"; git config filter.x.required true
		git config "filter.a=b.process" "$R"; git config "filter.a=b.clean" "$R"
		git config extensions.partialClone origin; git config remote.origin.promisor true; git config remote.origin.url "ext::$R"
		mkdir hooks; for h in post-index-change reference-transaction pre-auto-gc; do cp "$R" hooks/$h; cp "$R" .git/hooks/$h; done; git config core.hooksPath "$PWD/hooks"
		printf '*.x filter=x diff=x\n*.y filter=a=b diff=x\n' >.gitattributes
		echo bb >b.x; echo y >new.y; touch c.x; rm -f ../ran
	`)
	same(t, "the changes", listed(l.changes("work", "")), `
add ".gitattributes" +2 -0
change "b.x" +1 -1
add "hooks/post-index-change" +3 -0
add "hooks/pre-auto-gc" +3 -0
add "hooks/reference-transaction" +3 -0
add "new.y" +1 -0
`)
	if diff, err := l.diff("work", "b.x", ""); err != nil || diff != "@@ -1 +1 @@\n-b\n+bb\n" {
		t.Errorf("a diff: %q, %v", diff, err)
	}
	if _, err := l.list("work", "", "", true); err != nil {
		t.Error(err)
	}
	l.look("work")
	if got := l.find("work", ".x"); !slices.Equal(got, []string{"b.x", "c.x"}) {
		t.Errorf("found %q", got)
	}
	// Nor are missing objects fetched.
	l.run(`cd work; rm -f ../ran; rm .git/objects/$(git rev-parse HEAD:a | sed 's/^../&\//'); rm -f ../ran; rm a`)
	_, _ = l.c.ListChanges(t.Context(), connect.NewRequest(&spacev1.ListChangesRequest{Tree: l.tree("work", "")}))
	if b, err := os.ReadFile(l.at("ran")); err == nil {
		t.Errorf("it ran:\n%s", b)
	}
	// They would have, for anybody else.
	l.run(`cd work; git diff >/dev/null 2>&1 || true; [ -s ../ran ]`)
}

func TestTrees(t *testing.T) {
	t.Parallel()
	l := newLooker(t)
	l.run(`
		git init -q work; cd work; mkdir sub; echo a >sub/a; echo b >b; ci one
		git worktree add -q "$HOME/tree one" -b feature/one; git worktree add -q --detach ../bare; rm -r ../bare/sub
		echo two >>"$HOME/tree one/sub/a"; echo n >"$HOME/tree one/n"; echo c >../work/sub/c
		mkdir -p ../secret ../plain; echo s >../secret/s
		mkdir .git/worktrees/fake; echo "$HOME/secret/.git" >.git/worktrees/fake/gitdir
	`)
	for project, want := range map[string]string{
		"work": "work=main bare= tree one=feature/one", "work/sub": "work/sub=main tree one/sub=feature/one", "tree one": "tree one=feature/one work=main bare=", "plain": "plain=",
	} {
		if got := l.trees(project); got != want {
			t.Errorf("%s: %s, want %s", project, got, want)
		}
	}
	if l.look("plain").GetRepository() || !l.look("work/sub").GetRepository() {
		t.Error("what is a repository")
	}
	same(t, "another worktree", listed(l.changes("work", "tree one")), "add \"n\" +1 -0\nchange \"sub/a\" +1 -0\n")
	// Below the top, only that part is seen, wherever.
	same(t, "a part", listed(l.changes("work/sub", "")), "add \"c\" +1 -0\n")
	same(t, "a part of another worktree", listed(l.changes("work/sub", "tree one/sub")), "change \"a\" +1 -0\n")
	if got, err := l.diff("work/sub", "c", ""); err != nil || got != "@@ -0,0 +1 @@\n+c\n" {
		t.Errorf("a diff there: %q, %v", got, err)
	}
	refused := func(project, tree string) {
		t.Helper()
		_, err := l.list(project, tree, "", false)
		isCode(t, tree+" for "+project, err, connect.CodeOutOfRange)
		_, err = l.c.ListChanges(t.Context(), connect.NewRequest(&spacev1.ListChangesRequest{Tree: l.tree(project, tree)}))
		isCode(t, "the changes of "+tree+" for "+project, err, connect.CodeOutOfRange)
	}
	refused("work", "secret")
	refused("work/sub", "work")
	refused("work/sub", "tree one")
	refused("work", ".")
	refused("plain", "work")

	_, err := l.c.ListChanges(t.Context(), connect.NewRequest(&spacev1.ListChangesRequest{Tree: l.tree("plain", "")}))
	isCode(t, "no repository", err, connect.CodeFailedPrecondition)
	_, err = l.c.LookAtProject(t.Context(), connect.NewRequest(&spacev1.LookAtProjectRequest{Project: l.at("nowhere")}))
	isCode(t, "no directory", err, connect.CodeNotFound)

	// What a directory says of itself does not make it part of another repository,
	// nor another directory part of it.
	l.run(`mkdir claim made; echo "gitdir: $HOME/work/.git/worktrees/fake" >claim/.git
		mkdir made/own; echo "gitdir: $HOME/made/own" >made/.git; echo "$HOME/made/.git" >made/own/gitdir; echo "$HOME/secret/.git" >made/own/commondir`)
	for _, project := range []string{"claim", "made"} {
		if got := l.look(project); got.GetRepository() || len(got.GetTrees()) != 1 {
			t.Errorf("%s: %v", project, got)
		}
	}
	refused("made", "secret")
	stream, err := l.c.ReadFile(t.Context(), connect.NewRequest(&spacev1.ReadFileRequest{Path: l.at("secret/s"), Project: l.at("made")}))
	if err != nil {
		t.Fatal(err)
	}
	if stream.Receive() || connect.CodeOf(stream.Err()) != connect.CodeOutOfRange {
		t.Errorf("a file of a claimed repository: %v", stream.Err())
	}
	_ = stream.Close()

	// The home directory may be a repository for the settings in it.
	l.run(`git init -q; mkdir own; echo x >own/x`)
	if got := l.look("own"); got.GetRepository() {
		t.Error("a project is at work on the home directory")
	}
}

func TestProjectFiles(t *testing.T) {
	t.Parallel()
	l := newLooker(t)
	l.run(`
		git init -q work; cd work; mkdir -p b/deep .config out; echo z >z; echo in >b/deep/in; printf 'out\n*.log\n[x\n' >.gitignore; echo o >out/o; echo l >a.log; echo x >'[x'
		echo secret >../secret; mkdir ../away; echo f >../away/f
		ln -s ../secret link; ln -s ../away dir; mkfifo pipe
		echo d >-dash; echo s >' s p '; echo n >"$(printf 'two\nlines')"; echo b >"$(printf 'bad\xff')"; echo q >'"q"'; echo c >':(top)c'
	`)
	got, err := l.list("work", "", "", false)
	want := []string{".config/", "b/", " s p ", "\"q\"", "-dash", ".gitignore", ":(top)c", "[x", "bad\xff", "dir@../away", "link@../secret", "pipe|", "two\nlines", "z"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("the files: %q, %v\nwant %q", got, err, want)
	}
	if got, err = l.list("work", "", "", true); err != nil || !slices.Contains(got, "out/ ignored") || !slices.Contains(got, "a.log ignored") || len(got) != len(want)+2 {
		t.Errorf("with those that are ignored: %q, %v", got, err)
	}
	if got, err = l.list("work", "", "b/deep", false); err != nil || !slices.Equal(got, []string{"in"}) {
		t.Errorf("further down: %q, %v", got, err)
	}
	read := func(path string) (string, error) {
		return l.read(&spacev1.ReadProjectFileRequest{Tree: l.tree("work", ""), Path: []byte(path)})
	}
	for path, want := range map[string]string{"-dash": "d", " s p ": "s", "two\nlines": "n", "bad\xff": "b", "b/deep/in": "in", "out/o": "o", ":(top)c": "c"} {
		if got, err := read(path); err != nil || got != want {
			t.Errorf("%q: %q, %v", path, got, err)
		}
		if strings.HasPrefix(path, "out/") {
			continue
		}
		if got, err := l.diff("work", path, ""); err != nil || got != "@@ -0,0 +1 @@\n+"+want+"\n" {
			t.Errorf("the diff of %q: %q, %v", path, got, err)
		}
	}
	for _, path := range []string{"link", "dir/f", "../secret", ".git/config", "b/../z", "pipe", "b", "/etc/hostname", "z/x", "nul\x00"} {
		_, err := read(path)
		isCode(t, path, err, connect.CodeOutOfRange)
	}
	_, err = read("none")
	isCode(t, "none", err, connect.CodeNotFound)
	for _, path := range []string{"dir", "..", ".git", "z"} {
		_, err := l.list("work", "", path, false)
		isCode(t, "the files of "+path, err, connect.CodeOutOfRange)
	}

	// One file by its name, and through no link.
	edited := func(path string) (string, error) {
		return l.read(&spacev1.ReadProjectFileRequest{Edited: []byte(path)})
	}
	if got, err := edited(l.at("secret")); err != nil || got != "secret" {
		t.Errorf("a file outside: %q, %v", got, err)
	}
	for _, path := range []string{"secret", l.at("work/link"), l.at("work/dir/f"), l.home + "/work/../secret", l.at("away"), "/"} {
		_, err := edited(path)
		isCode(t, "outside: "+path, err, connect.CodeOutOfRange)
	}
}

// Nothing outside of a directory is found in it, whatever git or a link says, and nothing
// that git ignores.
func TestFindingFiles(t *testing.T) {
	t.Parallel()
	l := newLooker(t)
	l.run(`
		mkdir -p away/deep; echo f >away/Found; echo f >away/deep/found
		git init -q work; cd work; mkdir -p sub/found moved out; echo '/out' >.gitignore
		for f in found.go sub/Found sub/refound sub/found/x sub/gone-found moved/found out/found; do echo f >$f; done
		ci one; rm sub/gone-found; rm -r moved; ln -s ../away moved; ln -s ../away/Found link-found; echo f >sub/found.new
		cd ..; git init -q led; git -C led config core.worktree "$HOME/away"
		mkdir -p plain/sub plain/.cache; cd plain; touch found sub/found .cache/found; ln -s ../away found-link
	`)
	for project, want := range map[string][]string{
		"work": {"found.go", "sub/Found", "sub/found.new", "sub/refound", "sub/found/x"}, "work/sub": {"Found", "found.new", "refound", "found/x"},
		"led": nil, "plain": {"found", "sub/found"},
	} {
		if got := l.find(project, "FOUND"); !slices.Equal(got, want) {
			t.Errorf("in %s: %q, not %q", project, got, want)
		}
	}
	_, err := l.c.FindProjectFiles(t.Context(), connect.NewRequest(&spacev1.FindProjectFilesRequest{Tree: l.tree("work", "away"), Words: "found", Limit: 20}))
	isCode(t, "elsewhere", err, connect.CodeOutOfRange)
}

func TestBoundsOfAProject(t *testing.T) {
	t.Parallel()
	l := newLooker(t)
	l.run(`git init -q work; cd work; echo x >x; ci one; git checkout -qb topic
		mkdir many; (cd many; seq 1 2100 | xargs touch)
		seq 1 200000 >long; head -c 6000000 /dev/zero | tr '\0' 'a' >big`)
	res := l.changes("work", "")
	if len(res.GetChanges()) != 1000 || !res.GetTruncated() {
		t.Errorf("%d changes, truncated %v", len(res.GetChanges()), res.GetTruncated())
	}
	diff, err := l.c.GetChange(t.Context(), connect.NewRequest(&spacev1.GetChangeRequest{Tree: l.tree("work", ""), Path: []byte("long")}))
	if err != nil || !diff.Msg.GetTruncated() || len(diff.Msg.GetDiff()) > 512<<10 || !strings.HasSuffix(string(diff.Msg.GetDiff()), "\n") {
		t.Errorf("a long diff: %d bytes, %v", len(diff.Msg.GetDiff()), err)
	}
	files, err := l.c.ListProjectFiles(t.Context(), connect.NewRequest(&spacev1.ListProjectFilesRequest{Tree: l.tree("work", ""), Path: []byte("many")}))
	if err != nil || len(files.Msg.GetFiles()) != 2000 || !files.Msg.GetTruncated() {
		t.Errorf("%d files, %v", len(files.Msg.GetFiles()), err)
	}
	l.run(`rm -r work/many`)
	same(t, "one that is too big to compare", listed(l.changes("work", "")), "add \"big\" binary\nadd \"long\" +200000 -0\n")
	big, err := l.c.ReadProjectFile(t.Context(), connect.NewRequest(&spacev1.ReadProjectFileRequest{Tree: l.tree("work", ""), Path: []byte("big"), Limit: 1 << 30}))
	if err != nil || big.Msg.GetSize() != 6000000 || len(big.Msg.GetData()) != 3<<20 {
		t.Errorf("a big file: %d of %d, %v", len(big.Msg.GetData()), big.Msg.GetSize(), err)
	}
}
