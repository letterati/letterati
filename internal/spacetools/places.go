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

// place finds what a call names, a Space or the Drive. field is the parameter that does.
func (t *Tools) place(ctx context.Context, c Call, name, field string) (where, error) {
	if strings.EqualFold(rooms.Plain(name, maxShown), drive.Name) {
		return &shelf{t: t, of: drive.Of{Agent: c.Agent}}, nil
	}
	h, err := t.at(ctx, c, name)
	if r, ok := errors.AsType[refusal](err); ok {
		switch r.Say {
		case "space_none":
			r.Say, r.Space = "space_unknown", rooms.Plain(name, 60)
			if r.Space == "" {
				r.Say = "space_which"
			}
			fallthrough
		case "space_which", "space_unknown":
			r.Field, r.Names = field, append(r.Names, drive.Name)
		}
		return nil, r
	}
	if err != nil {
		return nil, err
	}
	return &h, nil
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
	of drive.Of
	// last is the file that was opened last.
	last uuid.UUID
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
	f, err := drive.Get(ctx, s.t.Pool, s.of, name)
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
	all, err := drive.List(ctx, s.t.Pool, s.of, name)
	if err != nil {
		return space.File{}, nil, false, driven(err)
	}
	out := make([]space.File, len(all))
	for i, f := range all {
		out[i] = onShelf(f)
	}
	return space.File{Path: "/" + drive.Clean(name), Dir: true}, out, false, nil
}

func (s *shelf) put(ctx context.Context, _ Call, name string, data io.Reader, how manner) (space.File, settling, error) {
	name = drive.Clean(name)
	// Before all of it is taken in, and again when it is put there.
	if _, err := drive.May(ctx, s.t.Pool, s.of, name, how != fresh); err != nil {
		return space.File{}, nil, driven(err)
	}
	kept, err := s.t.Files.Take(ctx, path.Base(name), -1, data)
	if err != nil {
		return space.File{}, nil, err
	}
	var was *uuid.UUID
	if how == opened {
		was = &s.last
	}
	return space.File{Path: "/" + name, Size: kept.Size}, s.settling(name, name, func(ctx context.Context, tx pgx.Tx) error {
		_, err := drive.Put(ctx, tx, s.of, name, kept.ID, was, how == anything, s.t.Clock.Now())
		return err
	}), nil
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
	if strings.TrimSpace(a.FromPath) == "" {
		return Result{}, no(Result{Say: "file_no_path", Field: "from_path"})
	}
	if strings.TrimSpace(a.ToPath) == "" {
		return Result{}, no(Result{Say: "file_no_path", Field: "to_path"})
	}
	from, err := t.place(ctx, c, a.FromSpace, "from_space")
	if err != nil {
		return Result{}, err
	}
	to, err := t.place(ctx, c, a.ToSpace, "to_space")
	if err != nil {
		return Result{}, err
	}
	target := a.ToPath
	if strings.HasSuffix(strings.TrimSpace(target), "/") { // into that directory
		target = strings.TrimSpace(target) + path.Base(strings.TrimRight(a.FromPath, "/"))
	}
	ctx, through, stop := space.Moving(ctx, moveWithin, errNoAnswer)
	defer stop()
	f, body, err := from.open(ctx, a.FromPath)
	if errors.Is(err, space.ErrMissing) {
		return Result{}, no(Result{Say: "file_missing", Space: from.called(), File: File{Path: cut(space.Clean(a.FromPath), 300)}})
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
	return Result{Say: "file_copied", Space: to.called(), File: File{Path: made.Path, Size: max(f.Size, made.Size)}, later: later}, nil
}

// kept finds the Drive that a call names, to move or delete a file in it. In a Space a
// command does that.
func (t *Tools) kept(c Call, a args) (*shelf, error) {
	name := rooms.Plain(a.Space, 60)
	switch {
	case name == "":
		return nil, no(Result{Say: "space_which", Field: "space", Names: []string{drive.Name}})
	case !strings.EqualFold(name, drive.Name):
		return nil, no(Result{Say: "file_by_command", Space: name})
	case strings.TrimSpace(a.Path) == "":
		return nil, no(Result{Say: "file_no_path", Field: "path"})
	}
	return &shelf{t: t, of: drive.Of{Agent: c.Agent}}, nil
}

func (t *Tools) move(c Call, a args) (Result, error) {
	s, err := t.kept(c, a)
	if err != nil {
		return Result{}, err
	}
	if strings.TrimSpace(a.NewPath) == "" {
		return Result{}, no(Result{Say: "file_no_path", Field: "new_path"})
	}
	from, to := drive.Clean(a.Path), drive.Clean(a.NewPath)
	return Result{Say: "file_moved", Space: drive.Name, File: File{Path: "/" + to}, later: s.settling(from, to, func(ctx context.Context, tx pgx.Tx) error {
		_, err := drive.Move(ctx, tx, s.of, from, to, a.Replace)
		return err
	})}, nil
}

func (t *Tools) remove(c Call, a args) (Result, error) {
	s, err := t.kept(c, a)
	if err != nil {
		return Result{}, err
	}
	at := drive.Clean(a.Path)
	return Result{Say: "file_deleted", Space: drive.Name, File: File{Path: "/" + at}, later: s.settling(at, at, func(ctx context.Context, tx pgx.Tx) error {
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
}

// entries is how many of a directory a result has, and entriesCode how many a program is
// given.
const (
	entries     = 200
	entriesCode = 5000
)

// directory lists one, from the entry start on, or as many as count says.
func directory(ctx context.Context, h where, c Call, a args) (Result, error) {
	in, all, more, err := h.list(ctx, a.Path)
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
	for _, one := range all[first-1 : min(len(all), first-1+most)] {
		res.Listed = append(res.Listed, Listed{Name: path.Base(one.Path), Dir: one.Dir, Link: one.Link, Size: one.Size, Modified: one.ModifiedAt})
	}
	if f.Last = first - 1 + len(res.Listed); f.Last < len(all) {
		f.Next = f.Last + 1
	}
	res.File = f
	return res, nil
}
