package space

import (
	"context"
	"io/fs"
	"slices"
	"strings"
	"unicode"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

// Project is where somebody works in a Space: a directory, and with a repository
// the same place in its other worktrees. A name on a machine is any bytes, so a path
// here may be no UTF-8, and is cleaned only by whoever shows it.
type Project struct {
	// Directory is where that really is, whatever links lead to it.
	Directory  string
	Repository bool
	// Trees begin with the directory itself.
	Trees []Tree
}

// Tree is one place of a project. Branch is empty when none is checked out.
type Tree struct{ Path, Branch string }

// Within names a place of a project; the directory itself when Tree is empty.
type Within struct{ Project, Tree string }

// Change is a file that is not as it was where the branch left the default one.
type Change struct {
	Path string
	// From is what it was called before, of a KindRename.
	From           string
	Kind           ChangeKind
	Added, Removed int
	// Binary has no lines to count.
	Binary bool
	// Before and Now are its modes as git has them; 0 where there is no file.
	Before, Now uint32
}

// ChangeKind is what happened to a file.
type ChangeKind string

const (
	KindAdd    ChangeKind = "add"
	KindChange ChangeKind = "change"
	KindDelete ChangeKind = "delete"
	KindRename ChangeKind = "rename"
)

// Changes are those of a tree. Against is the branch it was compared with; empty
// when there is none, and then these are only what is not committed. More says that
// some are left out.
type Changes struct {
	Against string
	Files   []Change
	More    bool
}

// Entry is a file of a directory.
type Entry struct {
	Name            string
	Dir, Link, File bool
	Size            int64
	// Target is where a link says that it leads.
	Target string
	// Ignored says that git ignores it.
	Ignored bool
}

const (
	// maxTrees, maxChanges and maxEntries are as many of each as are taken from an
	// answer, and maxDiff as much of a diff.
	maxTrees   = 100
	maxChanges = 1000
	maxEntries = 2000
	maxDiff    = 512 << 10
)

// path is one that the machine tells of, or empty when it cannot be one.
func path(b []byte) string {
	if len(b) > maxPath || slices.Contains(b, 0) {
		return ""
	}
	return string(b)
}

func (w Within) tree() *spacev1.Tree {
	return &spacev1.Tree{Project: w.Project, Path: []byte(w.Tree)}
}

// Project looks at a directory that somebody works in (ErrMissing). This and what
// follows only read, and nothing but what is in the project: whatever leads out of
// it is ErrOutside.
func (a Agent) Project(ctx context.Context, space uuid.UUID, directory string) (Project, error) {
	c, used, err := a.connection(ctx, space, "")
	if err != nil {
		return Project{}, err
	}
	defer used()
	res, err := c.client.LookAtProject(ctx, connect.NewRequest(&spacev1.LookAtProjectRequest{Project: directory}))
	if err != nil {
		return Project{}, c.failed(err)
	}
	out := Project{Directory: path(res.Msg.GetDirectory()), Repository: res.Msg.GetRepository()}
	for _, t := range res.Msg.GetTrees() {
		if at := path(t.GetPath()); at != "" && len(out.Trees) < maxTrees {
			out.Trees = append(out.Trees, Tree{at, say(t.GetBranch(), maxWord)})
		}
	}
	if out.Directory == "" || len(out.Trees) == 0 {
		return Project{}, &InvalidError{Reason: "the machine does not say where the directory is"}
	}
	return out, nil
}

var changeKinds = map[spacev1.Change_Kind]ChangeKind{
	spacev1.Change_KIND_ADD: KindAdd, spacev1.Change_KIND_CHANGE: KindChange, spacev1.Change_KIND_DELETE: KindDelete, spacev1.Change_KIND_RENAME: KindRename,
}

// Changes lists what changed in a place of a project.
func (a Agent) Changes(ctx context.Context, space uuid.UUID, in Within) (Changes, error) {
	c, used, err := a.connection(ctx, space, "")
	if err != nil {
		return Changes{}, err
	}
	defer used()
	res, err := c.client.ListChanges(ctx, connect.NewRequest(&spacev1.ListChangesRequest{Tree: in.tree()}))
	if err != nil {
		return Changes{}, c.failed(err)
	}
	out := Changes{Against: say(res.Msg.GetAgainst(), maxWord), More: res.Msg.GetTruncated() || len(res.Msg.GetChanges()) > maxChanges}
	for _, f := range res.Msg.GetChanges()[:min(len(res.Msg.GetChanges()), maxChanges)] {
		one := Change{
			Path: path(f.GetPath()), From: path(f.GetFrom()), Kind: changeKinds[f.GetKind()], Binary: f.GetBinary(), Before: f.GetOldMode(), Now: f.GetNewMode(),
			Added: int(max(f.GetAdded(), 0)), Removed: int(max(f.GetRemoved(), 0)),
		}
		if one.Path != "" && one.Kind != "" {
			out.Files = append(out.Files, one)
		}
	}
	return out, nil
}

// Diff is what changed in one of those files: the hunks of a unified diff, and
// whether it goes on. ErrMissing means that it is as it was.
func (a Agent) Diff(ctx context.Context, space uuid.UUID, in Within, file, from string) (diff string, more bool, err error) {
	c, used, err := a.connection(ctx, space, "")
	if err != nil {
		return "", false, err
	}
	defer used()
	res, err := c.client.GetChange(ctx, connect.NewRequest(&spacev1.GetChangeRequest{Tree: in.tree(), Path: []byte(file), From: []byte(from)}))
	if err != nil {
		return "", false, c.failed(err)
	}
	b := res.Msg.GetDiff()
	return Clean(string(b[:min(len(b), maxDiff)])), res.Msg.GetTruncated() || len(b) > maxDiff, nil
}

// Browse lists a directory in a place of a project, that itself for an empty path,
// and with ignored also what git ignores.
func (a Agent) Browse(ctx context.Context, space uuid.UUID, in Within, dir string, ignored bool) (files []Entry, more bool, err error) {
	c, used, err := a.connection(ctx, space, "")
	if err != nil {
		return nil, false, err
	}
	defer used()
	res, err := c.client.ListProjectFiles(ctx, connect.NewRequest(&spacev1.ListProjectFilesRequest{Tree: in.tree(), Path: []byte(dir), Ignored: ignored}))
	if err != nil {
		return nil, false, c.failed(err)
	}
	for _, f := range res.Msg.GetFiles()[:min(len(res.Msg.GetFiles()), maxEntries)] {
		name := path(f.GetName())
		if name == "" || strings.Contains(name, "/") || !fs.ValidPath("x/"+strings.ToValidUTF8(name, "x")) {
			continue
		}
		files = append(files, Entry{
			Name: name, Size: max(f.GetSize(), 0), Target: say(string(f.GetTarget()), maxReason), Ignored: f.GetIgnored(),
			Dir: f.GetKind() == spacev1.FileKind_FILE_KIND_DIRECTORY, Link: f.GetKind() == spacev1.FileKind_FILE_KIND_LINK, File: f.GetKind() == spacev1.FileKind_FILE_KIND_FILE,
		})
	}
	return files, res.Msg.GetTruncated() || len(res.Msg.GetFiles()) > maxEntries, nil
}

// Find finds files in a place of a project by a part of their paths, the best first, and none
// that git ignores. One whose name is no text, or not on one line, is not among them.
func (a Agent) Find(ctx context.Context, space uuid.UUID, in Within, words string, most int) ([]string, error) {
	c, used, err := a.connection(ctx, space, "")
	if err != nil {
		return nil, err
	}
	defer used()
	res, err := c.client.FindProjectFiles(ctx, connect.NewRequest(&spacev1.FindProjectFilesRequest{Tree: in.tree(), Words: words, Limit: int32(min(most, maxEntries))})) //nolint:gosec // it fits
	if err != nil {
		return nil, c.failed(err)
	}
	var files []string
	for _, b := range res.Msg.GetPaths()[:min(len(res.Msg.GetPaths()), most)] {
		if name := path(b); name != "." && fs.ValidPath(name) && !strings.ContainsFunc(name, unicode.IsControl) {
			files = append(files, name)
		}
	}
	return files, nil
}

// Read reads the beginning of a file in a place of a project, at most limit bytes,
// and says how big all of it is.
func (a Agent) Read(ctx context.Context, space uuid.UUID, in Within, file string, limit int) (data []byte, size int64, err error) {
	return a.read(ctx, space, &spacev1.ReadProjectFileRequest{Tree: in.tree(), Path: []byte(file)}, limit)
}

// ReadEdited reads a file anywhere, by its absolute path and through no link. The
// caller answers for it that whoever asks may see it.
func (a Agent) ReadEdited(ctx context.Context, space uuid.UUID, file string, limit int) (data []byte, size int64, err error) {
	return a.read(ctx, space, &spacev1.ReadProjectFileRequest{Edited: []byte(file)}, limit)
}

func (a Agent) read(ctx context.Context, space uuid.UUID, req *spacev1.ReadProjectFileRequest, limit int) ([]byte, int64, error) {
	c, used, err := a.connection(ctx, space, "")
	if err != nil {
		return nil, 0, err
	}
	defer used()
	req.Limit = int64(limit)
	res, err := c.client.ReadProjectFile(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, 0, c.failed(err)
	}
	data := res.Msg.GetData()
	return data[:min(len(data), limit)], max(res.Msg.GetSize(), int64(len(data))), nil
}
