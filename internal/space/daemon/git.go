package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"

	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

// Git is asked here in a repository that whoever works there can configure, and
// outside of whatever holds them back. Git runs programs for many a setting, such as
// a filter for the files of some name, and also writes when it only compares. So the
// repository itself is asked for nothing but commits, the names of its files and a few
// settings. The files are compared in a repository of the daemon's own, made for each
// call (shadow): it has a copy of the index, borrows the objects, and none of the
// settings that could run anything are in it. The user's own settings are read as
// always.

const (
	// gitWait is how long one command may take, and gitTotal all of a call.
	gitWait  = 15 * time.Second
	gitTotal = 25 * time.Second
	// maxPrinted is how much is read of what a command lists.
	maxPrinted = 16 << 20
	// maxChanges is how many changed files are told of, and maxChangedPaths how
	// long their paths may be together.
	maxChanges      = 1000
	maxChangedPaths = 1 << 20
	// maxCompared is the biggest file that is compared by its lines, and maxNew
	// how much there may be together in files that git does not know yet.
	maxCompared = 5 << 20
	maxNew      = 200 << 20
	// maxDiff is how much of one file's diff is told.
	maxDiff = 512 << 10
)

// git runs commands in a tree that is held open.
type git struct {
	program string
	env     []string
	dir     string
	options []string
}

// gitError is a command that ended with a status of its own.
type gitError struct {
	status int
	said   string
}

func (e *gitError) Error() string { return "git: " + e.said }

// refused says that git ended with a status.
func refused(err error, status int) bool {
	ge, ok := errors.AsType[*gitError](err)
	return ok && ge.status == status
}

// newGit asks in the tree's own repository.
func (s *service) newGit(t *tree) (*git, error) {
	program, err := exec.LookPath("git")
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("git is not installed"))
	}
	g := &git{program: program, dir: held(t.f), options: []string{
		"--no-pager", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-c", "core.untrackedCache=false", "-c", "core.splitIndex=false",
		"-c", "core.bigFileThreshold=" + strconv.Itoa(maxCompared), "-c", "diff.suppressBlankEmpty=false", "-c", "diff.autoRefreshIndex=true",
	}}
	for _, kv := range s.env {
		// Any of these would lead it elsewhere, and PWD says where the daemon is.
		if name, _, _ := strings.Cut(kv, "="); !strings.HasPrefix(name, "GIT_") && name != "PWD" && name != "LC_ALL" {
			g.env = append(g.env, kv)
		}
	}
	// Where objects are missing on purpose, git would fetch them, by a program that
	// the repository names. An old git knows only the second of the two.
	g.env = append(g.env, "LC_ALL=C", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=none", "GIT_OPTIONAL_LOCKS=0", "GIT_LITERAL_PATHSPECS=1")
	return g, nil
}

// capped keeps the beginning of what is written to it.
type capped struct {
	bytes.Buffer
	most int
	// ends has the writer fail at that point, so that the command ends.
	ends, cut bool
}

func (c *capped) Write(p []byte) (int, error) {
	n := min(len(p), c.most-c.Len())
	_, _ = c.Buffer.Write(p[:n])
	if n < len(p) {
		c.cut = true
		if c.ends {
			return n, io.ErrShortWrite
		}
	}
	return len(p), nil
}

// run returns what a command prints, at most so many bytes: cut says that there
// was more.
func (g *git) run(ctx context.Context, input []byte, most int, args ...string) (out []byte, cut bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, gitWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, g.program, slices.Concat(g.options, args)...) //nolint:gosec // see above
	cmd.Dir, cmd.Env, cmd.WaitDelay = g.dir, g.env, time.Second
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	stdout, stderr := &capped{most: most, ends: true}, &capped{most: 400}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err = cmd.Run()
	ended, exited := errors.AsType[*exec.ExitError](err)
	switch {
	case stdout.cut:
		return stdout.Bytes(), true, nil
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, false, errors.New("git takes too long")
	case ctx.Err() != nil:
		return nil, false, ctx.Err()
	case exited && ended.Exited():
		return nil, false, &gitError{ended.ExitCode(), valid(strings.TrimSpace(stderr.String()))}
	case err != nil:
		return nil, false, fmt.Errorf("git: %w", err)
	}
	return stdout.Bytes(), false, nil
}

// ask is run for a question with an answer on one line, or none.
func (g *git) ask(ctx context.Context, args ...string) (string, error) {
	out, _, err := g.run(ctx, nil, maxPrinted, args...)
	if refused(err, 1) {
		return "", nil
	}
	return strings.TrimSuffix(string(out), "\n"), err
}

// isRepository says whether git takes the tree for the top of a repository, and
// the repository has nothing against that. With one that git does not get along
// with, what fails says why when its changes are asked for.
func (s *service) isRepository(ctx context.Context, t *tree) (bool, error) {
	g, err := s.newGit(t)
	if err != nil {
		_, common := gitDirectories(t.top)
		return common != "", nil // its changes say that git is missing
	}
	if own, err := g.directories(ctx, t); err != nil || own.common == "" {
		return false, err
	}
	top, err := g.ask(ctx, "rev-parse", "--show-toplevel")
	ge, said := errors.AsType[*gitError](err)
	if said {
		return !strings.Contains(ge.said, "not a git repository") && !strings.Contains(ge.said, "must be run in a work tree"), nil
	}
	return top == t.top, err
}

// keptAt is where git keeps what is a tree's own and what its worktrees share.
type keptAt struct{ own, common string }

// directories are gitDirectories, and also those of a submodule, which has none of
// the files that a worktree has: what git keeps of it names the tree in a setting.
func (g *git) directories(ctx context.Context, t *tree) (keptAt, error) {
	own, common := gitDirectories(t.top)
	if common != "" {
		return keptAt{own, common}, nil
	}
	if own = pointer(filepath.Join(t.top, ".git"), "gitdir: "); own == "" {
		return keptAt{}, nil
	}
	named, err := g.ask(ctx, "config", "--file", filepath.Join(own, "config"), "--get", "core.worktree")
	if _, said := errors.AsType[*gitError](err); said || err == nil && named == "" {
		return keptAt{}, nil
	}
	if !filepath.IsAbs(named) {
		named = filepath.Join(own, named)
	}
	if named, _ = filepath.EvalSymlinks(named); named != t.top {
		return keptAt{}, err
	}
	return keptAt{own, own}, err
}

// base is the commit that the tree is compared with, and the branch that it left
// there: HEAD and none when there is no such branch, or nothing in common with it,
// and a tree without files before the first commit.
func (g *git) base(ctx context.Context) (commit, branch string, err error) {
	const remote, local = "refs/remotes/origin/", "refs/heads/"
	find := func(name string) (string, error) {
		return g.ask(ctx, "rev-parse", "--verify", "--quiet", name+"^{commit}")
	}
	head, err := find("HEAD")
	if err != nil {
		return "", "", err
	}
	if head == "" {
		out, _, err := g.run(ctx, []byte{}, maxPrinted, "hash-object", "-t", "tree", "--stdin")
		return strings.TrimSpace(string(out)), "", err
	}
	refs := []string{remote + "main", local + "main", remote + "master", local + "master"}
	if named, err := g.ask(ctx, "symbolic-ref", "--quiet", remote+"HEAD"); err != nil {
		return "", "", err
	} else if strings.HasPrefix(named, remote) {
		refs = slices.Insert(refs, 0, named)
	}
	for _, ref := range refs {
		tip, err := find(ref)
		if err != nil {
			return "", "", err
		}
		if tip == "" {
			continue
		}
		fork, err := g.ask(ctx, "merge-base", head, tip)
		if err != nil {
			return "", "", err
		}
		if fork == "" {
			break
		}
		return fork, strings.TrimPrefix(strings.TrimPrefix(ref, remote), local), nil
	}
	return head, "", nil
}

// carried are the settings that decide how files are compared, and that name no
// program.
const carried = `^core\.(autocrlf|eol|filemode|symlinks|ignorecase|excludesfile)$`

// shadow is the repository that the tree is compared in, until remove. Files that
// are new there are in its index, too, so that git tells of them as of the others:
// of all, or of those at some paths. more says that some are left out.
func (g *git) shadow(ctx context.Context, t *tree, base string, paths ...string) (own *git, more bool, remove func(), err error) {
	from, err := g.directories(ctx, t)
	if err == nil && from.common == "" {
		err = errors.New("the repository does not know the directory")
	}
	if err != nil {
		return nil, false, nil, err
	}
	settings, _, err := g.run(ctx, nil, maxPrinted, "config", "-z", "--get-regexp", carried)
	if err != nil && !refused(err, 1) {
		return nil, false, nil, err
	}
	dir, err := os.MkdirTemp("", "letterati-git-")
	if err != nil {
		return nil, false, nil, err
	}
	remove = func() { _ = os.RemoveAll(dir) }
	defer func() {
		if err != nil {
			remove()
		}
	}()
	in := func(name string) string { return filepath.Join(dir, name) }
	config := "[core]\n\tbare = false\n"
	if len(base) == 64 {
		config = "[core]\n\tbare = false\n\trepositoryformatversion = 1\n[extensions]\n\tobjectformat = sha256\n"
	}
	err = errors.Join(
		os.Mkdir(in("refs"), 0o700), os.MkdirAll(in("objects/info"), 0o700), os.Mkdir(in("info"), 0o700),
		os.WriteFile(in("HEAD"), []byte("ref: refs/heads/none\n"), 0o600), os.WriteFile(in("config"), []byte(config), 0o600),
		// By a link, since the path may hold what this file could not.
		os.Symlink(filepath.Join(from.common, "objects"), in("borrowed")), os.WriteFile(in("objects/info/alternates"), []byte(in("borrowed")+"\n"), 0o600),
		copyFile(filepath.Join(from.common, "info/exclude"), in("info/exclude")), copyFile(filepath.Join(from.common, "info/attributes"), in("info/attributes")),
		copyFile(filepath.Join(from.own, "index"), in("index")),
	)
	// An index may be in two parts.
	parts, _ := filepath.Glob(filepath.Join(globbed(from.own), "sharedindex.*"))
	for _, part := range parts {
		err = errors.Join(err, copyFile(part, in(filepath.Base(part))))
	}
	if err != nil {
		return nil, false, nil, err
	}
	own = &git{program: g.program, dir: g.dir, env: append(slices.Clone(g.env), "GIT_DIR="+dir, "GIT_WORK_TREE="+t.top), options: slices.Clone(g.options)}
	for _, one := range terminated(settings) {
		if name, value, ok := strings.Cut(one, "\n"); ok {
			own.options = append(own.options, "-c", name+"="+value)
		}
	}
	more, err = own.takeNew(ctx, t, len(base), paths)
	return own, more, remove, err
}

// globbed is a path that a pattern takes as it is.
func globbed(path string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(path)
}

// takeNew puts the files into the index that git does not know and does not
// ignore. They are there with an object that is none, and with no time: so git reads
// the files themselves.
func (g *git) takeNew(ctx context.Context, t *tree, length int, paths []string) (more bool, err error) {
	out, more, err := g.run(ctx, nil, maxPrinted, slices.Concat([]string{"ls-files", "-z", "--others", "--exclude-standard", "--"}, paths)...)
	if err != nil {
		return false, err
	}
	// It lists them by their paths from here, and takes them from the top.
	below, err := filepath.Rel(t.top, t.path)
	if err != nil {
		return false, err
	}
	var index bytes.Buffer
	n, size := 0, int64(0)
	for _, name := range terminated(out) {
		if strings.HasSuffix(name, "/") { // a repository of its own
			continue
		}
		// What is as big as that is not read.
		if info, err := os.Lstat(filepath.Join(held(t.f), name)); err == nil && info.Size() <= maxCompared {
			size += info.Size()
		}
		if n++; n > maxChanges || size > maxNew {
			more = true
			break
		}
		fmt.Fprintf(&index, "100644 %s\t%s\x00", strings.Repeat("1", length), filepath.Join(below, name))
	}
	if index.Len() > 0 {
		_, _, err = g.run(ctx, index.Bytes(), maxPrinted, "update-index", "-z", "--index-info")
	}
	return more, err
}

// terminated are the parts of what git prints with -z. One that is cut off is not
// among them.
func terminated(out []byte) []string {
	parts := strings.Split(string(out), "\x00")
	return parts[:len(parts)-1]
}

// copyFile copies a file, if it is there, with its time: git tells by that of the
// index which files may have changed without its showing.
func copyFile(from, to string) error {
	in, info, err := openRegular(from)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // in a directory made for it
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close(), os.Chtimes(to, info.ModTime(), info.ModTime()))
}

// ignored are those of a directory's files that git ignores, by their names. What
// it cannot say is as if it ignored none.
func (s *service) ignored(ctx context.Context, t *tree, path string, entries []os.DirEntry) map[string]bool {
	g, err := s.newGit(t)
	if err != nil || len(entries) == 0 {
		return nil
	}
	var input bytes.Buffer
	for _, e := range entries {
		// A name may begin as a pattern does.
		input.WriteString("./" + filepath.Join(path, e.Name()) + "\x00")
	}
	// The one command that does not know this.
	g.env = slices.DeleteFunc(g.env, func(kv string) bool { return strings.HasPrefix(kv, "GIT_LITERAL_PATHSPECS=") })
	out, _, _ := g.run(ctx, input.Bytes(), maxPrinted, "check-ignore", "-z", "--stdin")
	all := map[string]bool{}
	for _, one := range terminated(out) {
		all[filepath.Base(one)] = true
	}
	return all
}

// names are the files in the tree that git knows, and those that it does not ignore. Some
// may not be there any more, or twice. Only the index and the directories are read for that,
// and no file, which is where a setting could have a program run.
func (s *service) names(ctx context.Context, t *tree) ([]string, error) {
	g, err := s.newGit(t)
	if err != nil {
		return nil, err
	}
	// Or a setting could have it list another directory.
	g.env = append(g.env, "GIT_WORK_TREE="+t.top)
	out, _, err := g.run(ctx, nil, maxPrinted, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	return terminated(out), told(err)
}

// diff compares the tree with a commit, in a form that no setting changes. Of a
// submodule only the commit counts: what is in it would be asked of a git that heeds
// its settings.
func (g *git) diff(ctx context.Context, most int, args ...string) ([]byte, bool, error) {
	return g.run(ctx, nil, most, slices.Concat([]string{
		"diff", "-z", "--raw", "--no-abbrev", "--no-ext-diff", "--no-textconv", "--ignore-submodules=dirty", "--submodule=short", "--find-renames", "-l400",
		"--no-color", "--unified=3", "--inter-hunk-context=0", "-O/dev/null", "--relative",
	}, args)...)
}

// readRaw takes the files from the beginning of what diff prints, and returns the
// rest. at are their places in the patch: a file that became a link is there twice.
func readRaw(out []byte) (list []*spacev1.Change, at []int, rest []byte) {
	next := func() (string, bool) {
		part, more, ok := bytes.Cut(out, []byte{0})
		if ok {
			out = more
		}
		return string(part), ok
	}
	place, seen := 0, map[string]bool{}
	for len(out) > 0 && out[0] == ':' {
		head, _ := next()
		// :<mode> <mode> <object> <object> <what><how alike>
		fields := strings.Fields(head[1:])
		path, ok := next()
		if len(fields) != 5 || !ok {
			break
		}
		c := &spacev1.Change{Path: []byte(path), OldMode: mode(fields[0]), NewMode: mode(fields[1]), Kind: spacev1.Change_KIND_CHANGE}
		sections := 1
		switch fields[4][0] {
		case 'A':
			c.Kind = spacev1.Change_KIND_ADD
		case 'D':
			c.Kind = spacev1.Change_KIND_DELETE
		case 'T':
			sections = 2
		case 'R':
			to, ok := next()
			if !ok {
				return list, at, nil
			}
			c.Kind, c.From, c.Path = spacev1.Change_KIND_RENAME, c.Path, []byte(to)
		case 'U': // in conflict: it comes again as what it is now
			continue
		}
		if !seen[string(c.Path)] {
			seen[string(c.Path)] = true
			list, at = append(list, c), append(at, place)
		}
		place += sections
	}
	return list, at, out
}

func mode(s string) uint32 {
	n, _ := strconv.ParseUint(s, 8, 32)
	return uint32(n)
}

// opened is a tree with the git to ask about it.
func (s *service) opened(ctx context.Context, named *spacev1.Tree) (*tree, *git, error) {
	t, p, err := s.tree(ctx, named)
	if err != nil {
		return nil, nil, err
	}
	if !p.repository {
		err = connect.NewError(connect.CodeFailedPrecondition, errors.New("the directory is in no repository"))
	}
	var g *git
	if err == nil {
		g, err = s.newGit(t)
	}
	if err != nil {
		t.close()
		return nil, nil, err
	}
	return t, g, nil
}

// told gives what failed the code that the core tells it by.
func told(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*connect.Error](err); ok || errors.Is(err, context.Canceled) {
		return err
	}
	return connect.NewError(connect.CodeFailedPrecondition, err)
}

func (s *service) ListChanges(ctx context.Context, req *connect.Request[spacev1.ListChangesRequest]) (*connect.Response[spacev1.ListChangesResponse], error) {
	ctx, cancel := context.WithTimeout(ctx, gitTotal)
	defer cancel()
	t, g, err := s.opened(ctx, req.Msg.GetTree())
	if err != nil {
		return nil, err
	}
	defer t.close()
	base, branch, err := g.base(ctx)
	if err != nil {
		return nil, told(err)
	}
	own, more, remove, err := g.shadow(ctx, t, base)
	if err != nil {
		return nil, told(err)
	}
	defer remove()
	out, cut, err := own.diff(ctx, maxPrinted, "--numstat", base, "--", ".")
	if err != nil {
		return nil, told(err)
	}
	list, _, counts := readRaw(out)
	slices.SortFunc(list, func(a, b *spacev1.Change) int { return bytes.Compare(a.GetPath(), b.GetPath()) })
	res := &spacev1.ListChangesResponse{Against: valid(branch), Truncated: more || cut}
	of, size := map[string]*spacev1.Change{}, 0
	for _, c := range list {
		if size += len(c.GetPath()) + len(c.GetFrom()); len(res.Changes) == maxChanges || size > maxChangedPaths {
			res.Truncated = true
			break
		}
		res.Changes = append(res.Changes, c)
		of[string(c.GetPath())] = c
	}
	// <added> TAB <removed> TAB <path>, and of a renamed file both paths after it.
	for parts := terminated(counts); len(parts) > 0; parts = parts[1:] {
		fields := strings.SplitN(parts[0], "\t", 3)
		if len(fields) != 3 {
			continue
		}
		path := fields[2]
		if path == "" && len(parts) > 2 {
			path, parts = parts[2], parts[2:]
		}
		if c := of[path]; c != nil {
			c.Binary = fields[0] == "-"
			c.Added, c.Removed = lines(fields[0]), lines(fields[1])
		}
	}
	return connect.NewResponse(res), nil
}

func lines(s string) int32 {
	n, _ := strconv.Atoi(s)
	return int32(min(max(n, 0), math.MaxInt32)) //nolint:gosec // it fits
}

// valid is text that a message can hold.
func valid(s string) string { return strings.ToValidUTF8(s, "\uFFFD") }

func (s *service) GetChange(ctx context.Context, req *connect.Request[spacev1.GetChangeRequest]) (*connect.Response[spacev1.GetChangeResponse], error) {
	path, paths := string(req.Msg.GetPath()), []string{string(req.Msg.GetPath())}
	if from := string(req.Msg.GetFrom()); from != "" {
		paths = append(paths, from)
	}
	for _, path := range paths {
		if _, err := below(path); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, gitTotal)
	defer cancel()
	t, g, err := s.opened(ctx, req.Msg.GetTree())
	if err != nil {
		return nil, err
	}
	defer t.close()
	base, _, err := g.base(ctx)
	if err != nil {
		return nil, told(err)
	}
	own, _, remove, err := g.shadow(ctx, t, base, paths...)
	if err != nil {
		return nil, told(err)
	}
	defer remove()
	// A path also names what lies below it, where a file has become a directory. What
	// comes before the hunks is short, but for the paths.
	out, cut, err := own.diff(ctx, maxDiff+64<<10, slices.Concat([]string{"--patch", base, "--"}, paths)...)
	if err != nil {
		return nil, told(err)
	}
	list, at, patch := readRaw(out)
	i := slices.IndexFunc(list, func(c *spacev1.Change) bool { return string(c.GetPath()) == path })
	if i < 0 {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("the file is as it was"))
	}
	last := at[i]
	if modes := list[i]; modes.GetOldMode()>>12 != modes.GetNewMode()>>12 && modes.GetOldMode() != 0 && modes.GetNewMode() != 0 {
		last++
	}
	res := &spacev1.GetChangeResponse{}
	res.Diff, res.Truncated = hunks(bytes.TrimPrefix(patch, []byte{0}), at[i], last, cut)
	return connect.NewResponse(res), nil
}

// hunks are those of some files in a patch, without what comes before them. Within
// one every line begins with a sign, so that no file can pass for another. cut says
// that the patch goes on.
func hunks(patch []byte, first, last int, cut bool) (diff []byte, truncated bool) {
	if cut {
		patch = patch[:bytes.LastIndexByte(patch, '\n')+1]
	}
	place, within := -1, false
	for line := range bytes.Lines(patch) {
		switch {
		case bytes.HasPrefix(line, []byte("diff --git ")):
			if place++; place > last {
				return diff, false
			}
			within = false
			continue
		case bytes.HasPrefix(line, []byte("@@ ")):
			within = true
		}
		if place < first || !within {
			continue
		}
		if len(diff)+len(line) > maxDiff {
			return diff, true
		}
		diff = append(diff, line...)
	}
	return diff, cut
}
