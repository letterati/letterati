// Package drive is where agents keep files that are to last: each has one of its own, apart
// from any machine, and a private chat or a group with people from outside has one that is
// for that conversation alone. Only the agent puts something there, with its own tools, and
// no program in a Space gets to it.
//
// What is in a file lies in internal/files and never changes, so whoever reads one reads it
// as it was when they began. To change a file is to put another in its place, which takes a
// transaction and no more: the files are taken in before it, and whatever comes of it, they
// are all there or not at all.
package drive

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
)

// Name is what an agent calls it, where it says which Space it means: no Space is called that.
const Name = "drive"

// MaxPath is how long a path can be, in characters.
const MaxPath = 1000

var (
	// ErrNone means that there is no such file.
	ErrNone = errors.New("there is no such file in the drive")
	// ErrExists means that there is a file already where a new one was to go.
	ErrExists = errors.New("there is such a file in the drive")
	// ErrChanged means that the file is not any more what it was when it was read.
	ErrChanged = errors.New("the file in the drive was changed meanwhile")
	// ErrPath means that the path is empty or too long for a file.
	ErrPath = errors.New("no path for a file in the drive")
)

// DirectoryError means that there is a directory where a file was to be, or a file where a
// directory was to be: Path says where.
type DirectoryError struct {
	Path string
	File bool
}

func (e *DirectoryError) Error() string {
	if e.File {
		return "a file is where a directory has to be"
	}
	return "a directory is where a file has to be"
}

// Of says whose a drive is: an agent's own, or its one for a conversation with people from
// outside.
type Of struct {
	Agent        uuid.UUID
	Conversation uuid.UUID // uuid.Nil for its own
}

func (o Of) within() *uuid.UUID {
	if o.Conversation == uuid.Nil {
		return nil
	}
	return &o.Conversation
}

// File is a file, or a directory, which has no more than a path.
type File struct {
	// Path begins at the top, without a slash there. That of the top itself is empty.
	Path string
	Dir  bool
	// ID is what it is kept under in internal/files.
	ID       uuid.UUID
	Size     int64
	Type     string
	Modified time.Time
}

func file(d dbq.DriveFile, size int64, kind string) File {
	return File{Path: d.Path, ID: d.FileID, Size: size, Type: kind, Modified: d.ModifiedAt}
}

// Clean is how a path is written here, however somebody writes it: from the top on, with
// each part as it is when the file is sent. It is empty for the top.
func Clean(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	if p == "~" || strings.HasPrefix(p, "~/") {
		p = p[1:]
	}
	parts := strings.Split(strings.Trim(path.Clean("/"+p), "/"), "/")
	if parts[0] == "" {
		return ""
	}
	for i, one := range parts {
		parts[i] = events.FileName(one)
	}
	return strings.Join(parts, "/")
}

// Get returns a file. A *DirectoryError says that it is a directory.
func Get(ctx context.Context, db dbq.DBTX, of Of, at string) (File, error) {
	q, at := dbq.New(db), Clean(at)
	row, err := q.DriveFile(ctx, dbq.DriveFileParams{AgentID: of.Agent, ConversationID: of.within(), Path: at})
	if err == nil {
		return file(row.DriveFile, row.Size, row.Type), nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return File{}, fmt.Errorf("look for a file in the drive: %w", err)
	}
	if at == "" {
		return File{}, &DirectoryError{}
	}
	is, err := q.HasDriveFiles(ctx, dbq.HasDriveFilesParams{AgentID: of.Agent, ConversationID: of.within(), Below: at + "/"})
	if err != nil {
		return File{}, fmt.Errorf("look for a directory in the drive: %w", err)
	}
	if is {
		return File{}, &DirectoryError{Path: at}
	}
	return File{}, ErrNone
}

// All returns every file there is, by its path.
func All(ctx context.Context, db dbq.DBTX, of Of) ([]File, error) { return below(ctx, db, of, "") }

func below(ctx context.Context, db dbq.DBTX, of Of, top string) ([]File, error) {
	rows, err := dbq.New(db).DriveFiles(ctx, dbq.DriveFilesParams{AgentID: of.Agent, ConversationID: of.within(), Below: top})
	if err != nil {
		return nil, fmt.Errorf("list the files in the drive: %w", err)
	}
	out := make([]File, len(rows))
	for i, r := range rows {
		out[i] = file(r.DriveFile, r.Size, r.Type)
	}
	return out, nil
}

// List returns what is in a directory, by name. A directory there has the time of what was
// changed last in it. Of one that is not there ErrNone says so, but the top always is.
func List(ctx context.Context, db dbq.DBTX, of Of, at string) ([]File, error) {
	top := Clean(at)
	if top != "" {
		top += "/"
	}
	all, err := below(ctx, db, of, top)
	if err != nil {
		return nil, err
	}
	if len(all) == 0 && top != "" {
		return nil, ErrNone
	}
	var out []File
	for _, f := range all {
		name, _, deeper := strings.Cut(f.Path[len(top):], "/")
		if !deeper {
			out = append(out, f)
			continue
		}
		dir := File{Path: top + name, Dir: true, Modified: f.Modified}
		if last := len(out) - 1; last >= 0 && out[last].Path == dir.Path {
			if out[last].Modified.Before(f.Modified) {
				out[last].Modified = f.Modified
			}
			continue
		}
		out = append(out, dir)
	}
	return out, nil
}

// free looks whether a file can be at a path where there is none: no file is where one of its
// directories has to be.
func free(ctx context.Context, q *dbq.Queries, of Of, at string) error {
	var above []string
	for i, r := range at {
		if r == '/' {
			above = append(above, at[:i])
		}
	}
	in, err := q.DriveFileAmong(ctx, dbq.DriveFileAmongParams{AgentID: of.Agent, ConversationID: of.within(), Paths: above})
	if err == nil {
		return &DirectoryError{Path: in, File: true}
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("look for directories in the drive: %w", err)
	}
	return nil
}

// May says whether a file may be put at a path, and what is there now: the zero File when
// nothing is. With replace there may be one.
func May(ctx context.Context, db dbq.DBTX, of Of, at string, replace bool) (File, error) {
	at = Clean(at)
	if at == "" || utf8.RuneCountInString(at) > MaxPath {
		return File{}, ErrPath
	}
	was, err := Get(ctx, db, of, at)
	switch {
	case errors.Is(err, ErrNone):
		return File{}, free(ctx, dbq.New(db), of, at)
	case err != nil:
		return File{}, err
	case !replace:
		return was, ErrExists
	}
	return was, nil
}

// Put puts a file that was taken in at a path. With was, the file there has to be still that
// one (ErrChanged). The caller holds the installation, so that nothing changes meanwhile.
func Put(ctx context.Context, tx pgx.Tx, of Of, at string, id uuid.UUID, was *uuid.UUID, replace bool, now time.Time) (File, error) {
	q, at := dbq.New(tx), Clean(at)
	old, err := May(ctx, tx, of, at, replace || was != nil)
	if err != nil {
		return File{}, err
	}
	if was != nil && old.ID != *was {
		return File{}, ErrChanged
	}
	if old.ID != uuid.Nil {
		if err := q.DropDriveFile(ctx, old.ID); err != nil {
			return File{}, fmt.Errorf("take a file out of the drive: %w", err)
		}
	}
	n, err := q.KeepFiles(ctx, dbq.KeepFilesParams{Ids: []uuid.UUID{id}})
	if err == nil && n == 0 {
		err = files.ErrNone
	}
	if err == nil {
		err = q.PutDriveFile(ctx, dbq.PutDriveFileParams{AgentID: of.Agent, ConversationID: of.within(), Path: at, FileID: id, Now: now})
	}
	if err != nil {
		return File{}, fmt.Errorf("put a file into the drive: %w", err)
	}
	return Get(ctx, tx, of, at)
}

// Move gives a file another path. The caller holds the installation.
func Move(ctx context.Context, tx pgx.Tx, of Of, from, to string, replace bool) (File, error) {
	q, to := dbq.New(tx), Clean(to)
	f, err := Get(ctx, tx, of, from)
	if err != nil {
		return File{}, err
	}
	if f.Path == to {
		return f, nil
	}
	if strings.HasPrefix(to, f.Path+"/") { // it is that file itself that is in the way
		return File{}, &DirectoryError{Path: f.Path, File: true}
	}
	old, err := May(ctx, tx, of, to, replace)
	if err != nil {
		return File{}, err
	}
	if old.ID != uuid.Nil {
		if err := q.DropDriveFile(ctx, old.ID); err != nil {
			return File{}, fmt.Errorf("take a file out of the drive: %w", err)
		}
	}
	if err := q.MoveDriveFile(ctx, dbq.MoveDriveFileParams{FileID: f.ID, Path: to, Name: path.Base(to)}); err != nil {
		return File{}, fmt.Errorf("move a file in the drive: %w", err)
	}
	f.Path = to
	return f, nil
}

// Delete takes a file out for good. The caller holds the installation.
func Delete(ctx context.Context, tx pgx.Tx, of Of, at string) (File, error) {
	f, err := Get(ctx, tx, of, at)
	if err != nil {
		return File{}, err
	}
	if err := dbq.New(tx).DropDriveFile(ctx, f.ID); err != nil {
		return File{}, fmt.Errorf("take a file out of the drive: %w", err)
	}
	return f, nil
}
