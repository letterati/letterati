package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"connectrpc.com/connect"

	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

const (
	// maxTrees is how many worktrees of a repository are told of, and maxEntries
	// how many files of a directory.
	maxTrees   = 100
	maxEntries = 2000
	// maxRead is how much of a file one answer holds.
	maxRead = 3 << 20
)

// project is where somebody works: the directory, as it really is, and with a
// repository the same place in each of its worktrees, the directory first.
type project struct {
	places     []place
	repository bool
}

// place is a directory that may be looked at, and the worktree it is in; empty
// where that does not count.
type place struct{ path, top string }

func (s *service) project(ctx context.Context, name string) (project, error) {
	directory, err := filepath.EvalSymlinks(s.path(name))
	if err != nil {
		return project{}, fileError(err)
	}
	if info, err := os.Stat(directory); err != nil {
		return project{}, fileError(err)
	} else if !info.IsDir() {
		return project{}, connect.NewError(connect.CodeNotFound, fmt.Errorf("%s is not a directory", directory))
	}
	p := project{places: []place{{path: directory}}}
	home, err := filepath.EvalSymlinks(s.l.home)
	if err != nil {
		return project{}, fileError(err)
	}
	// As in inProject: whoever works below a home directory that is a repository is
	// not at work on that.
	all := worktrees(directory)
	if len(all) == 0 || within(home, all[0]) && all[0] != directory {
		return p, nil
	}
	below, err := filepath.Rel(all[0], directory)
	if err != nil {
		return project{}, fileError(err)
	}
	own, err := openTree(place{all[0], all[0]})
	if err != nil {
		return project{}, err
	}
	defer own.close()
	if p.repository, err = s.isRepository(ctx, own); err != nil || !p.repository {
		return p, told(err)
	}
	p.places[0].top = all[0]
	for _, top := range all[1:] {
		at := place{filepath.Join(top, below), top}
		// One that is not there, or not where it says that it is, is none.
		if real, err := filepath.EvalSymlinks(at.path); err != nil || real != at.path || within(home, top) || len(p.places) >= maxTrees {
			continue
		}
		if info, err := os.Stat(at.path); err == nil && info.IsDir() {
			p.places = append(p.places, at)
		}
	}
	return p, nil
}

// tree is a directory that is held open: all that is looked at in it is reached
// from there, whatever is put in its place meanwhile.
type tree struct {
	f *os.File
	place
}

func (t *tree) close() { _ = t.f.Close() }

// held is the way to the open directory for a program, too.
func held(f *os.File) string { return fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), f.Fd()) }

func openTree(at place) (*tree, error) {
	f, err := os.OpenFile(at.path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0) //nolint:gosec // looked up by whoever calls
	if err != nil {
		return nil, fileError(err)
	}
	if real, err := os.Readlink(held(f)); err != nil || real != at.path {
		_ = f.Close()
		return nil, outside()
	}
	return &tree{f, at}, nil
}

// tree opens the one that a request names, if it is of the project.
func (s *service) tree(ctx context.Context, named *spacev1.Tree) (*tree, project, error) {
	p, err := s.project(ctx, named.GetProject())
	if err != nil {
		return nil, p, err
	}
	path := cmp.Or(string(named.GetPath()), p.places[0].path)
	i := slices.IndexFunc(p.places, func(one place) bool { return one.path == path })
	if i < 0 {
		return nil, p, outside()
	}
	t, err := openTree(p.places[i])
	return t, p, err
}

func outside() error {
	return connect.NewError(connect.CodeOutOfRange, errors.New("that is outside the project"))
}

// below are the names that lead to a path in a tree. What git keeps is none of
// its files, and may hold a password.
func below(path string) ([]string, error) {
	names := strings.Split(path, "/")
	for _, name := range names {
		if name == "" || name == "." || name == ".." || name == ".git" || strings.ContainsRune(name, 0) {
			return nil, outside()
		}
	}
	return names, nil
}

// onlyPath opens a directory for no more than to go on from there, which takes no
// right to read it (O_PATH, the same on every machine that a daemon is made for).
const onlyPath = 0x200000

// enter opens the directory that names lead to, and follows no link.
func (t *tree) enter(names []string) (*os.File, error) {
	at, err := os.OpenFile(held(t.f), onlyPath|syscall.O_DIRECTORY, 0)
	for _, name := range names {
		if err != nil {
			break
		}
		var next int
		next, err = syscall.Openat(int(at.Fd()), name, onlyPath|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0) //nolint:gosec // a descriptor fits
		_ = at.Close()
		if err == nil {
			at = os.NewFile(uintptr(next), "directory") //nolint:gosec // it is one
		}
	}
	switch {
	case errors.Is(err, syscall.ENOTDIR), errors.Is(err, syscall.ELOOP):
		return nil, outside() // through a link, or a file
	case err != nil:
		return nil, fileError(err)
	}
	return at, nil
}

func (s *service) LookAtProject(ctx context.Context, req *connect.Request[spacev1.LookAtProjectRequest]) (*connect.Response[spacev1.LookAtProjectResponse], error) {
	p, err := s.project(ctx, req.Msg.GetProject())
	if err != nil {
		return nil, err
	}
	res := &spacev1.LookAtProjectResponse{Directory: []byte(p.places[0].path), Repository: p.repository}
	for _, at := range p.places {
		one := &spacev1.ProjectTree{Path: []byte(at.path)}
		if p.repository {
			// Where git keeps no branch in this file, it writes one that cannot be.
			own, _ := gitDirectories(at.top)
			if branch := after(filepath.Join(own, "HEAD"), "ref: refs/heads/"); own != "" && branch != ".invalid" {
				one.Branch = valid(branch)
			}
		}
		res.Trees = append(res.Trees, one)
	}
	return connect.NewResponse(res), nil
}

func (s *service) ListProjectFiles(ctx context.Context, req *connect.Request[spacev1.ListProjectFilesRequest]) (*connect.Response[spacev1.ListProjectFilesResponse], error) {
	t, p, err := s.tree(ctx, req.Msg.GetTree())
	if err != nil {
		return nil, err
	}
	defer t.close()
	var names []string
	if path := string(req.Msg.GetPath()); path != "" {
		if names, err = below(path); err != nil {
			return nil, err
		}
	}
	dir, err := t.enter(names)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	entries, err := os.ReadDir(held(dir))
	if err != nil {
		return nil, fileError(err)
	}
	ignored := map[string]bool{}
	if p.repository {
		ignored = s.ignored(ctx, t, string(req.Msg.GetPath()), entries)
		if !req.Msg.GetIgnored() {
			entries = slices.DeleteFunc(entries, func(e os.DirEntry) bool { return ignored[e.Name()] })
		}
	}
	entries = slices.DeleteFunc(entries, func(e os.DirEntry) bool { return e.Name() == ".git" })
	slices.SortFunc(entries, func(a, b os.DirEntry) int {
		if a.IsDir() != b.IsDir() {
			if a.IsDir() {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name(), b.Name())
	})
	res := &spacev1.ListProjectFilesResponse{}
	if len(entries) > maxEntries {
		entries, res.Truncated = entries[:maxEntries], true
	}
	for _, e := range entries {
		at := held(dir) + "/" + e.Name()
		info, err := os.Lstat(at)
		if err != nil {
			continue // removed since
		}
		f := file("", info)
		one := &spacev1.ProjectFile{Name: []byte(e.Name()), Kind: f.GetKind(), Size: f.GetSize(), Ignored: ignored[e.Name()]}
		if one.Kind == spacev1.FileKind_FILE_KIND_LINK {
			to, _ := os.Readlink(at)
			one.Target = []byte(to[:min(len(to), 1000)])
		}
		res.Files = append(res.Files, one)
	}
	return connect.NewResponse(res), nil
}

func (s *service) ReadProjectFile(ctx context.Context, req *connect.Request[spacev1.ReadProjectFileRequest]) (*connect.Response[spacev1.ReadProjectFileResponse], error) {
	var t *tree
	var names []string
	var err error
	if edited := string(req.Msg.GetEdited()); edited != "" {
		if !filepath.IsAbs(edited) || filepath.Clean(edited) != edited || edited == "/" || strings.ContainsRune(edited, 0) {
			return nil, outside()
		}
		names = strings.Split(edited[1:], "/")
		t, err = openTree(place{path: "/"})
	} else {
		if names, err = below(string(req.Msg.GetPath())); err != nil {
			return nil, err
		}
		t, _, err = s.tree(ctx, req.Msg.GetTree())
	}
	if err != nil {
		return nil, err
	}
	defer t.close()
	last := len(names) - 1
	dir, err := t.enter(names[:last])
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	// Before it is opened, since that alone may have an effect with a device.
	info, err := os.Lstat(held(dir) + "/" + names[last])
	if err != nil {
		return nil, fileError(err)
	}
	if !info.Mode().IsRegular() {
		return nil, outside()
	}
	fd, err := syscall.Openat(int(dir.Fd()), names[last], syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0) //nolint:gosec // a descriptor fits
	if errors.Is(err, syscall.ELOOP) {
		return nil, outside()
	}
	if err != nil {
		return nil, fileError(err)
	}
	f := os.NewFile(uintptr(fd), "file") //nolint:gosec // it is one
	defer func() { _ = f.Close() }()
	if info, err = f.Stat(); err != nil {
		return nil, fileError(err)
	}
	if !info.Mode().IsRegular() {
		return nil, outside()
	}
	data, err := io.ReadAll(io.LimitReader(f, min(max(req.Msg.GetLimit(), 0), maxRead)))
	if err != nil {
		return nil, fileError(err)
	}
	return connect.NewResponse(&spacev1.ReadProjectFileResponse{Size: info.Size(), Data: data}), nil
}
