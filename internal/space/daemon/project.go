package daemon

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// inProject says whether a file that is open lies where somebody at work in a
// project directory may take it from: in that directory, in another worktree of
// the same repository, or among the temporary files. It asks the kernel where the
// open file is, so that neither a link nor a file put in its place meanwhile
// makes a difference.
func (s *service) inProject(f *os.File, project string) bool {
	real, err := realPath(f)
	if err != nil {
		return false
	}
	in := func(dir string) bool {
		dir, err := filepath.EvalSymlinks(dir)
		return err == nil && filepath.IsAbs(dir) && within(real, dir)
	}
	if in(project) || in(os.TempDir()) {
		return true
	}
	home, err := filepath.EvalSymlinks(s.l.home)
	if err != nil {
		return false
	}
	for _, tree := range worktrees(project) {
		// Some keep all their settings in a repository that is their whole home
		// directory. A project somewhere below is not at work on that.
		if !within(home, tree) && in(tree) {
			return true
		}
	}
	return false
}

// realPath is where a file that is open lies, as the kernel has it.
func realPath(f *os.File) (string, error) {
	return os.Readlink(fmt.Sprintf("/proc/self/fd/%d", f.Fd()))
}

func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

// worktrees are the directories in which the repository that dir is in is checked
// out. Whoever is at work there can write into the repository, and claim that
// anything is a worktree of it: so each has to say the same of itself.
func worktrees(dir string) []string {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil
	}
	git := filepath.Join(dir, ".git")
	info, err := os.Lstat(git)
	for err != nil {
		if dir == filepath.Dir(dir) {
			return nil
		}
		dir = filepath.Dir(dir)
		git = filepath.Join(dir, ".git")
		info, err = os.Lstat(git)
	}
	common := git
	switch {
	case info.IsDir():
	case info.Mode().IsRegular(): // one that was added to a repository elsewhere
		own := pointer(git, "gitdir: ")
		if own == "" || pointer(filepath.Join(own, "gitdir"), "") != git {
			return []string{dir}
		}
		if common = pointer(filepath.Join(own, "commondir"), ""); common == "" {
			return []string{dir}
		}
	default:
		return []string{dir}
	}
	out := []string{dir}
	if filepath.Base(common) == ".git" {
		out = append(out, filepath.Dir(common))
	}
	added, _ := os.ReadDir(filepath.Join(common, "worktrees")) // often there are none
	for _, one := range added {
		record := filepath.Join(common, "worktrees", one.Name())
		if at := pointer(filepath.Join(record, "gitdir"), ""); filepath.Base(at) == ".git" && pointer(at, "gitdir: ") == record {
			out = append(out, filepath.Dir(at))
		}
	}
	return out
}

// pointer is the path that a file of git's holds after some words, or empty.
func pointer(file, words string) string {
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(file) //nolint:gosec // git's own
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, 8<<10))
	path, ok := strings.CutPrefix(strings.TrimRight(string(b), "\r\n"), words)
	if err != nil || !ok || path == "" {
		return ""
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(filepath.Dir(file), path)
	}
	return filepath.Clean(path)
}
