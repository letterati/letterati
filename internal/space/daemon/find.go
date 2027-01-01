package daemon

import (
	"cmp"
	"context"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"

	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

const (
	// maxWalked is how many files and directories are gone through where there is no
	// repository, and walkWait how long that may take: it may be all of a home directory,
	// and somebody is typing.
	maxWalked = 200_000
	walkWait  = time.Second
	// maxFound is how many files are told of.
	maxFound = 100
)

func (s *service) FindProjectFiles(ctx context.Context, req *connect.Request[spacev1.FindProjectFilesRequest]) (*connect.Response[spacev1.FindProjectFilesResponse], error) {
	t, p, err := s.tree(ctx, req.Msg.GetTree())
	if err != nil {
		return nil, err
	}
	defer t.close()
	var names []string
	if p.repository {
		if names, err = s.names(ctx, t); err != nil {
			return nil, err
		}
	} else {
		names = t.walk(ctx)
	}
	res := &spacev1.FindProjectFilesResponse{}
	for _, name := range matching(names, req.Msg.GetWords()) {
		if len(res.Paths) >= min(int(req.Msg.GetLimit()), maxFound) {
			break
		}
		if t.has(name) {
			res.Paths = append(res.Paths, []byte(name))
		}
	}
	return connect.NewResponse(res), nil
}

// walk lists the files of a tree, those at its top first.
func (t *tree) walk(ctx context.Context) []string {
	ctx, cancel := context.WithTimeout(ctx, walkWait)
	defer cancel()
	var out []string
	seen := 0
	for next := [][]string{nil}; len(next) > 0 && seen < maxWalked && ctx.Err() == nil; next = next[1:] {
		for _, e := range t.read(next[0], maxWalked-seen) {
			seen++
			at := append(slices.Clip(next[0]), e.Name())
			switch {
			case e.Type().IsRegular():
				out = append(out, strings.Join(at, "/"))
			case e.IsDir() && !strings.HasPrefix(e.Name(), "."): // a cache, or what some program keeps
				next = append(next, at)
			}
		}
	}
	return out
}

// read is what is in a directory of the tree, at most so much of it, and nothing where it
// cannot be read.
func (t *tree) read(names []string, most int) []os.DirEntry {
	at, err := t.enter(names)
	if err != nil {
		return nil
	}
	defer func() { _ = at.Close() }()
	dir, err := os.Open(held(at))
	if err != nil {
		return nil
	}
	defer func() { _ = dir.Close() }()
	entries, _ := dir.ReadDir(most)
	return entries
}

// has says whether there is such a file now, and no link leads to it: git knows it by its
// path, and a directory on the way may have become a link to anywhere.
func (t *tree) has(name string) bool {
	names, err := below(name)
	if err != nil {
		return false
	}
	last := len(names) - 1
	dir, err := t.enter(names[:last])
	if err != nil {
		return false
	}
	defer func() { _ = dir.Close() }()
	info, err := os.Lstat(held(dir) + "/" + names[last])
	return err == nil && info.Mode().IsRegular()
}

// matching are the paths with the words in them, the best first: what somebody types is
// most often how the name of a file begins.
func matching(names []string, words string) []string {
	type match struct {
		name string
		rank int
	}
	words = strings.ToLower(words)
	var all []match
	for _, name := range names {
		whole := strings.ToLower(name)
		last := path.Base(whole)
		switch {
		case strings.HasPrefix(last, words):
			all = append(all, match{name, 0})
		case strings.Contains(last, words):
			all = append(all, match{name, 1})
		case strings.Contains(whole, words):
			all = append(all, match{name, 2})
		}
	}
	slices.SortFunc(all, func(a, b match) int {
		return cmp.Or(a.rank-b.rank, len(a.name)-len(b.name), strings.Compare(a.name, b.name))
	})
	out := make([]string, len(all))
	for i, one := range all {
		out[i] = one.name
	}
	return slices.Compact(out)
}
