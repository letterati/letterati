package spacetools

import (
	"context"
	"errors"
	"io"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/drive"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

// where is what has files that the tools reach: a Space, or the agent's Drive, which has
// nothing but files and takes no commands.
//
// A machine has changed its file by the time it answers, before anybody can write down that
// it did. In the Drive a change is made by what put returns, in the transaction that writes
// the result (Settle): a call without a result did nothing there.
type where interface {
	// called is what the agent calls it.
	called() string
	// open opens a file to read; space.ErrMissing says that there is none.
	open(ctx context.Context, name string) (space.File, io.ReadCloser, error)
	// list says what is in a directory. Of a very long one it is the beginning, and more.
	list(ctx context.Context, name string) (in space.File, all []space.File, more bool, err error)
	// free finds out whether a file can be put at a path, without putting one there, and
	// whether that is a directory; space.ErrFileExists says that there is a file.
	free(ctx context.Context, name string) (dir bool, err error)
	// put writes a file whole or not at all; space.ErrFileExists says that there is one.
	put(ctx context.Context, c Call, name string, data io.Reader, how manner) (space.File, settling, error)
	// refused turns an error of these into what the agent is told, as here.refused does.
	refused(ctx context.Context, err error, lost string) error
}

// manner is what may be at the path that a file is written to.
type manner int

const (
	fresh    manner = iota // nothing
	anything               // what is there is overwritten
	opened                 // the file that was opened last, and it has to be that still
)

func over(replace bool) manner {
	if replace {
		return anything
	}
	return fresh
}

// settling makes a change together with its result, and returns another result when it
// cannot be made any more.
type settling func(ctx context.Context, tx pgx.Tx) (*Result, error)

// Full is the whole path of a file, as an agent is told of it and gives it in a call: where
// the file is, a Space or the Drive, and its path there.
func Full(in, name string) string { return in + ":" + name }

// begins reports whether a path is one in this Space, or in the Drive, and what it is there.
func begins(full, in string) (string, bool) {
	if len(full) <= len(in) || full[len(in)] != ':' || !strings.EqualFold(full[:len(in)], in) {
		return "", false
	}
	return full[len(in)+1:], true
}

// place finds what a path that a call gives is in, a Space or the Drive, and what the path is
// there. field is the parameter that has it.
func (t *Tools) place(ctx context.Context, c Call, full, field string) (where, string, error) {
	full = strings.TrimSpace(full)
	if full == "" {
		return nil, "", no(Result{Say: "file_no_path", Field: field})
	}
	if name, is := begins(full, drive.Name); is {
		return t.shelf(c), name, nil
	}
	var all []space.Granted
	var names []string
	if c.Within == "" {
		var err error
		if all, names, err = t.spaces(ctx, c); err != nil {
			return nil, "", err
		}
	}
	found, name := divided(full, names)
	if found < 0 {
		return nil, "", nowhere(full, field, append(names, drive.Name))
	}
	h, err := t.there(ctx, c, all[found])
	if err != nil {
		return nil, "", err
	}
	return &h, name, nil
}

// divided finds the Space that a whole path is in, by its place among these names, and what the
// path is there; -1 when it is in none of them.
func divided(full string, names []string) (in int, name string) {
	in = -1
	for i, one := range names {
		// What a Space was called before its name could have no colon may begin like another.
		if rest, is := begins(full, one); is && (in < 0 || len(one) > len(names[in])) {
			in, name = i, rest
		}
	}
	return in, name
}

// nowhere refuses a path that is in none of these.
func nowhere(full, field string, names []string) error {
	refused := Result{Say: "file_nowhere", Field: field, File: File{Path: cut(space.Clean(full), 300)}, Names: names}
	if in, _, is := strings.Cut(full, ":"); is && !strings.Contains(in, "/") {
		refused.Say, refused.Space, refused.File = "file_unplaced", rooms.Plain(in, 60), File{}
	}
	return no(refused)
}

// Divide says which of its Spaces an agent means with the whole path of a directory, and what
// the path is there. It asks no machine. A Result that is Refused says that it is none of them,
// as for a directory of the Drive, where nothing can run. field is the parameter that has the
// path.
func (t *Tools) Divide(ctx context.Context, c Call, full, field string) (in, name string, refused Result, err error) {
	if full = strings.TrimSpace(full); full == "" {
		refused, err = answered(no(Result{Say: "file_no_path", Field: field}))
		return "", "", refused, err
	}
	_, names, err := t.spaces(ctx, c)
	if err != nil {
		return "", "", Result{}, err
	}
	i, name := divided(full, names)
	if i < 0 {
		refused, err = answered(nowhere(full, field, names))
		return "", "", refused, err
	}
	return names[i], name, Result{}, nil
}

// into is where a file goes that is called name, when a call gives this path: one that ends
// with a slash, or says no more than the Space, is a directory.
func into(at, name string) string {
	switch at = strings.TrimSpace(at); {
	case at == "":
		return "./" + name // whatever that begins with
	case strings.HasSuffix(at, "/"):
		return at + name
	}
	return at
}

// told is a result as the agent is given it, with the whole path of the file it speaks of.
func told(r Result) Result {
	if r.Space != "" && r.File.Path != "" {
		r.File.Path = Full(r.Space, r.File.Path)
	}
	return r
}

var errNoDirectory = errors.New("this is no directory")

func (h *here) called() string { return h.name }

func (h *here) open(ctx context.Context, name string) (space.File, io.ReadCloser, error) {
	return h.OpenFile(ctx, h.id, h.under(name), 0, 0)
}

func (h *here) list(ctx context.Context, name string) (space.File, []space.File, bool, error) {
	in, err := h.Stat(ctx, h.id, h.under(name))
	if err != nil {
		return in, nil, false, err
	}
	if !in.Dir {
		return in, nil, false, errNoDirectory
	}
	all, more, err := h.List(ctx, h.id, h.under(name))
	return in, all, more, err
}

func (h *here) put(ctx context.Context, c Call, name string, data io.Reader, how manner) (space.File, settling, error) {
	f, err := h.write(ctx, c, h.under(name), data, how == fresh)
	return f, nil, err
}

// shelf is an agent in its Drive.
type shelf struct {
	t  *Tools
	of uuid.UUID // whose it is
	// within is the directory that it has where the call is made, and sees nothing beside; empty
	// for all of the Drive.
	within string
	// last is the file that was opened last, and made the one that was put there last.
	last, made uuid.UUID
}

// seen says what the agent knows of a file after a call: what was opened, or with wrote what
// the call put there. Nothing is known like that of a Space, where programs write as well.
func seen(in where, name string, wrote bool) []Seen {
	s, is := in.(*shelf)
	switch {
	case !is:
		return nil
	case wrote:
		return []Seen{{Path: Full(drive.Name, name), File: s.made, Was: s.last}}
	}
	return []Seen{{Path: Full(drive.Name, name), File: s.last}}
}

func (t *Tools) shelf(c Call) *shelf {
	return &shelf{t: t, of: c.Agent, within: c.Within}
}

// at is the path of a file from the top of the Drive on, and whether the agent gets there. What
// does not begin with a slash begins at the directory that it has.
func (s *shelf) at(name string) (string, bool) {
	if s.within == "" {
		return drive.Clean(name), true
	}
	if name = strings.TrimSpace(name); !strings.HasPrefix(name, "/") {
		name = s.within + "/" + name
	}
	name = drive.Clean(name)
	return name, name == s.within || strings.HasPrefix(name, s.within+"/")
}

// beside refuses to write where the agent does not get.
func (s *shelf) beside(name string) error {
	return no(Result{Say: "file_beside", Space: drive.Name, File: File{Path: cut("/"+name, 300)}, Names: []string{Full(drive.Name, "/"+s.within+"/")}})
}

func (s *shelf) called() string { return drive.Name }

// driven says an error of the Drive as a Space would.
func driven(err error) error {
	switch {
	case errors.Is(err, drive.ErrNone):
		return space.ErrMissing
	case errors.Is(err, drive.ErrExists):
		return space.ErrFileExists
	}
	return err
}

func (s *shelf) open(ctx context.Context, name string) (space.File, io.ReadCloser, error) {
	at, mine := s.at(name)
	if at == "" || at == s.within {
		return space.File{}, nil, &drive.DirectoryError{Path: at}
	}
	if !mine {
		return space.File{}, nil, space.ErrMissing
	}
	f, err := drive.Get(ctx, s.t.Pool, s.of, at)
	if err != nil {
		return space.File{}, nil, driven(err)
	}
	body, err := s.t.Files.Open(ctx, f.ID)
	if err != nil {
		return space.File{}, nil, err
	}
	s.last = f.ID
	return onShelf(f), body, nil
}

// onShelf is a file as one of a Space is, whose path begins with a slash as well.
func onShelf(f drive.File) space.File {
	return space.File{Path: "/" + f.Path, Size: f.Size, Dir: f.Dir, ModifiedAt: f.Modified}
}

func (s *shelf) list(ctx context.Context, name string) (space.File, []space.File, bool, error) {
	at, mine := s.at(name)
	if !mine && at != "" {
		return space.File{}, nil, false, space.ErrMissing
	}
	all, err := drive.List(ctx, s.t.Pool, s.of, at)
	if errors.Is(err, drive.ErrNone) && at == s.within {
		err = nil // it is there, and nothing is in it yet
	}
	if err != nil {
		return space.File{}, nil, false, driven(err)
	}
	var out []space.File
	for _, f := range all {
		if mine || f.Path == s.within {
			out = append(out, onShelf(f))
		}
	}
	return space.File{Path: "/" + at, Dir: true}, out, false, nil
}

func (s *shelf) put(ctx context.Context, _ Call, name string, data io.Reader, how manner) (space.File, settling, error) {
	name, mine := s.at(name)
	if !mine {
		return space.File{}, nil, s.beside(name)
	}
	if name == s.within && name != "" {
		return space.File{}, nil, &drive.DirectoryError{Path: name} // also while nothing is in it
	}
	// Before all of it is taken in, and again when it is put there.
	if _, err := drive.May(ctx, s.t.Pool, s.of, name, how != fresh); err != nil {
		return space.File{}, nil, driven(err)
	}
	kept, err := s.t.Files.Take(ctx, path.Base(name), -1, data)
	if err != nil {
		return space.File{}, nil, err
	}
	s.made = kept.ID
	var was *uuid.UUID
	if how == opened {
		was = &s.last
	}
	return space.File{Path: "/" + name, Size: kept.Size}, s.keeps(name, was, how == anything), nil
}

// keeps puts the file that was taken in last at a path. With was, the one there has to be
// that still, and with replace it may be any.
func (s *shelf) keeps(name string, was *uuid.UUID, replace bool) settling {
	id := s.made
	return s.settling(name, name, func(ctx context.Context, tx pgx.Tx) error {
		_, err := drive.Put(ctx, tx, s.of, name, id, was, replace, s.t.Clock.Now())
		return err
	})
}

// settling makes a change of the Drive, and tells of what is against it: of is the file that
// has to be there, and to the one that may have to be new.
func (s *shelf) settling(of, to string, change func(context.Context, pgx.Tx) error) settling {
	return func(ctx context.Context, tx pgx.Tx) (*Result, error) {
		err := driven(change(ctx, tx))
		if err == nil {
			return nil, nil
		}
		switch {
		case errors.Is(err, space.ErrMissing):
			err = no(Result{Say: "file_missing", File: File{Path: cut("/"+of, 300)}})
		case errors.Is(err, space.ErrFileExists):
			err = no(Result{Say: "file_there", File: File{Path: cut("/"+to, 300)}})
		default:
			err = s.refused(ctx, err, "")
		}
		if r, ok := errors.AsType[refusal](err); ok {
			r.Refused, r.Space = true, drive.Name
			r.Result = told(r.Result)
			return &r.Result, nil
		}
		return nil, err
	}
}

func (s *shelf) refused(ctx context.Context, err error, _ string) error {
	silent := errors.Is(context.Cause(ctx), errNoAnswer)
	if ctx.Err() != nil && !silent {
		return ctx.Err()
	}
	if in, ok := errors.AsType[*drive.DirectoryError](err); ok {
		r := Result{Say: "file_is_directory", Space: drive.Name, File: File{Path: cut("/"+in.Path, 300)}}
		if in.File {
			r.Say = "file_no_directory"
		}
		return no(r)
	}
	switch {
	case errors.Is(err, drive.ErrChanged):
		return no(Result{Say: "file_changed", Space: drive.Name})
	case errors.Is(err, drive.ErrPath):
		return no(Result{Say: "file_path", Space: drive.Name})
	case errors.Is(err, files.ErrTooBig):
		return no(Result{Say: "file_too_big", Space: drive.Name, File: File{Size: s.t.Files.Max}})
	case silent, errors.Is(err, files.ErrStorage), errors.Is(err, files.ErrNone):
		return s.t.storage(err, "")
	}
	return err
}

// reading is what is copied from one place to another. An error of it is not one of the
// place that it is written to, where nothing was written then.
type reading struct{ io.Reader }

type readingError struct{ error }

func (e *readingError) Unwrap() error { return e.error }

func (r reading) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = &readingError{err}
	}
	return n, err
}

// copy copies a file, whole or not at all, from one place to another.
func (t *Tools) copy(ctx context.Context, c Call, a args) (Result, error) {
	from, source, err := t.place(ctx, c, a.FromPath, "from_path")
	if err != nil {
		return Result{}, err
	}
	to, target, err := t.place(ctx, c, a.ToPath, "to_path")
	if err != nil {
		return Result{}, err
	}
	target = into(target, path.Base(strings.TrimRight(source, "/")))
	ctx, through, stop := space.Moving(ctx, moveWithin, errNoAnswer)
	defer stop()
	f, body, err := from.open(ctx, source)
	if errors.Is(err, space.ErrMissing) {
		return Result{}, no(Result{Say: "file_missing", Space: from.called(), File: File{Path: cut(space.Clean(source), 300)}})
	}
	if err != nil {
		return Result{}, from.refused(ctx, err, "space_away")
	}
	defer func() { _ = body.Close() }()
	made, later, err := to.put(ctx, c, target, reading{through(body)}, over(a.Replace))
	if bad, ok := errors.AsType[*readingError](err); ok {
		return Result{}, from.refused(ctx, bad.error, "space_away")
	}
	if errors.Is(err, space.ErrFileExists) {
		return Result{}, no(Result{Say: "file_there", Space: to.called(), File: File{Path: cut(space.Clean(target), 300)}})
	}
	if err != nil {
		return Result{}, to.refused(ctx, err, "edit_uncertain")
	}
	return Result{Say: "file_copied", Space: to.called(), File: File{Path: made.Path, Size: max(f.Size, made.Size)}, Seen: seen(to, made.Path, true), later: later}, nil
}

// kept is the path in the Drive that a call gives, to move or delete a file there: that from
// its top on, and as the call has it. In a Space a command does that.
func (s *shelf) kept(full, field string) (at, given string, err error) {
	if full = strings.TrimSpace(full); full == "" {
		return "", "", no(Result{Say: "file_no_path", Field: field})
	}
	given, is := begins(full, drive.Name)
	if !is {
		return "", "", no(Result{Say: "file_by_command", Field: field, File: File{Path: cut(space.Clean(full), 300)}})
	}
	at, mine := s.at(given)
	if !mine {
		return "", "", s.beside(at)
	}
	return at, given, nil
}

func (t *Tools) move(ctx context.Context, c Call, a args) (Result, error) {
	s := t.shelf(c)
	from, _, err := s.kept(a.FromPath, "from_path")
	if err != nil {
		return Result{}, err
	}
	_, given, err := s.kept(a.ToPath, "to_path")
	if err != nil {
		return Result{}, err
	}
	to, _ := s.at(into(given, path.Base(from)))
	if to == s.within && to != "" {
		return Result{}, s.refused(ctx, &drive.DirectoryError{Path: to}, "")
	}
	return Result{Say: "file_moved", Space: drive.Name, File: File{Path: "/" + to}, Seen: []Seen{{Path: Full(drive.Name, "/"+to), From: Full(drive.Name, "/"+from)}}, later: s.settling(from, to, func(ctx context.Context, tx pgx.Tx) error {
		_, err := drive.Move(ctx, tx, s.of, from, to, a.Replace)
		return err
	})}, nil
}

func (t *Tools) remove(c Call, a args) (Result, error) {
	s := t.shelf(c)
	at, _, err := s.kept(a.Path, "path")
	if err != nil {
		return Result{}, err
	}
	return Result{Say: "file_deleted", Space: drive.Name, File: File{Path: "/" + at}, Seen: []Seen{{From: Full(drive.Name, "/"+at)}}, later: s.settling(at, at, func(ctx context.Context, tx pgx.Tx) error {
		_, err := drive.Delete(ctx, tx, s.of, at)
		return err
	})}, nil
}

// Listed is one of what is in a directory.
type Listed struct {
	Name string
	Dir  bool
	// Link says that it is a link, wherever that leads.
	Link     bool
	Size     int64
	Modified time.Time
	// Of is the private chat or the group that a directory of the Drive belongs to.
	Of string
}

// entries is how many of a directory a result has, and entriesCode how many a program is
// given.
const (
	entries     = 200
	entriesCode = 5000
)

// directory lists one, from the entry start on, or as many as count says.
func directory(ctx context.Context, h where, name string, c Call, a args) (Result, error) {
	in, all, more, err := h.list(ctx, name)
	if err != nil {
		return Result{}, err
	}
	first, most := max(a.StartLine, 1), entries
	if c.Code {
		most = entriesCode
	}
	if a.Lines > 0 {
		most = min(most, a.Lines)
	}
	f := File{Path: in.Path, Lines: len(all), First: first, Cut: more}
	if first > 1 && first > len(all) {
		return Result{}, no(Result{Say: "file_no_line", Space: h.called(), File: f})
	}
	res := Result{Say: "file_directory", Space: h.called(), Zone: c.Zone}
	var of map[string]string
	if s, is := h.(*shelf); is && in.Path == "/" {
		if of, err = rooms.Directories(ctx, s.t.Pool, s.of); err != nil {
			return Result{}, err
		}
	}
	for _, one := range all[first-1 : min(len(all), first-1+most)] {
		name := path.Base(one.Path)
		res.Listed = append(res.Listed, Listed{Name: name, Dir: one.Dir, Link: one.Link, Size: one.Size, Modified: one.ModifiedAt, Of: of[name]})
	}
	if f.Last = first - 1 + len(res.Listed); f.Last < len(all) {
		f.Next = f.Last + 1
	}
	res.File = f
	return res, nil
}
