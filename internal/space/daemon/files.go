package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"connectrpc.com/connect"
	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/types/known/timestamppb"

	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

// maxFiles is how many files of a directory one answer holds: it has to stay
// one message.
const maxFiles = 5000

// Unfinished begins the name of a file that WriteFile has not written to its end.
const Unfinished = ".letterati-"

// fileError gives a file error the code the core tells them apart by.
func fileError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, fs.ErrPermission):
		return connect.NewError(connect.CodePermissionDenied, err)
	}
	return connect.NewError(connect.CodeFailedPrecondition, err)
}

func file(path string, info fs.FileInfo) *spacev1.File {
	kind := spacev1.FileKind_FILE_KIND_OTHER
	switch mode := info.Mode(); {
	case mode.IsRegular():
		kind = spacev1.FileKind_FILE_KIND_FILE
	case mode.IsDir():
		kind = spacev1.FileKind_FILE_KIND_DIRECTORY
	case mode&fs.ModeSymlink != 0:
		kind = spacev1.FileKind_FILE_KIND_LINK
	}
	return &spacev1.File{Path: path, Kind: kind, Size: info.Size(), Mode: uint32(info.Mode().Perm()), ModifiedAt: timestamppb.New(info.ModTime())}
}

func (s *service) StatFile(_ context.Context, req *connect.Request[spacev1.StatFileRequest]) (*connect.Response[spacev1.StatFileResponse], error) {
	path := s.path(req.Msg.GetPath())
	info, err := os.Stat(path)
	if req.Msg.GetForWriting() {
		if no := writable(path, info); no != nil {
			return nil, fileError(no)
		}
	}
	if err != nil {
		return nil, fileError(err)
	}
	return connect.NewResponse(&spacev1.StatFileResponse{File: file(path, info)}), nil
}

// writable finds out whether a file can be put at a path, or into the directory that is
// there, whose own are still to be made where there are none. What is there is nil where
// nothing is, and otherwise, if it is a file, it is not for writing anyway.
func writable(path string, there fs.FileInfo) error {
	if there != nil && !there.IsDir() {
		return nil
	}
	dir := path
	for there == nil && dir != filepath.Dir(dir) {
		dir = filepath.Dir(dir)
		info, err := os.Stat(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err == nil {
			there = info
		}
	}
	if there != nil && !there.IsDir() {
		return &fs.PathError{Op: "write", Path: dir, Err: syscall.ENOTDIR}
	}
	if err := unix.Access(dir, unix.W_OK|unix.X_OK); err != nil {
		return &fs.PathError{Op: "write", Path: dir, Err: err}
	}
	return nil
}

func (s *service) ListDirectory(_ context.Context, req *connect.Request[spacev1.ListDirectoryRequest]) (*connect.Response[spacev1.ListDirectoryResponse], error) {
	path := s.path(req.Msg.GetPath())
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, fileError(err)
	}
	res := &spacev1.ListDirectoryResponse{}
	if len(entries) > maxFiles {
		entries, res.Truncated = entries[:maxFiles], true
	}
	for _, e := range entries {
		// A file removed since the listing is simply not there any more.
		if info, err := e.Info(); err == nil {
			res.Files = append(res.Files, file(filepath.Join(path, e.Name()), info))
		}
	}
	return connect.NewResponse(res), nil
}

// maxDirectories is how many directories one answer holds.
const maxDirectories = 1000

func (s *service) ListDirectories(_ context.Context, req *connect.Request[spacev1.ListDirectoriesRequest]) (*connect.Response[spacev1.ListDirectoriesResponse], error) {
	path := s.path(req.Msg.GetPath())
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, fileError(err)
	}
	prefix, most := strings.ToLower(req.Msg.GetPrefix()), int(req.Msg.GetMost())
	if most <= 0 || most > maxDirectories {
		most = maxDirectories
	}
	hidden := func(e fs.DirEntry) int {
		if strings.HasPrefix(e.Name(), ".") {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(entries, func(a, b fs.DirEntry) int { return hidden(a) - hidden(b) })
	res := &spacev1.ListDirectoriesResponse{Path: path}
	for _, e := range entries {
		at := filepath.Join(path, e.Name())
		if !strings.HasPrefix(strings.ToLower(e.Name()), prefix) || !utf8.ValidString(e.Name()) || !isDirectory(at, e) {
			continue
		}
		if len(res.Directories) == most {
			res.More = true
			break
		}
		_, err := os.Lstat(filepath.Join(at, ".git"))
		res.Directories = append(res.Directories, &spacev1.Directory{Name: e.Name(), Repository: err == nil})
	}
	return connect.NewResponse(res), nil
}

// isDirectory says whether what is in a directory is one itself, or a link to one.
func isDirectory(path string, e fs.DirEntry) bool {
	if e.Type()&fs.ModeSymlink == 0 {
		return e.IsDir()
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (s *service) MakeDirectory(_ context.Context, req *connect.Request[spacev1.MakeDirectoryRequest]) (*connect.Response[spacev1.MakeDirectoryResponse], error) {
	path := s.path(req.Msg.GetPath())
	if err := os.Mkdir(path, 0o777); err != nil { //nolint:gosec // as mkdir does, with the umask of the user
		if info, no := os.Stat(path); no != nil || !info.IsDir() {
			return nil, fileError(err)
		}
	}
	return connect.NewResponse(&spacev1.MakeDirectoryResponse{Path: path}), nil
}

func notRegular(path string) error { return fmt.Errorf("%s is not a regular file", path) }

// openRegular opens a file, and nothing that is none.
func openRegular(path string) (*os.File, fs.FileInfo, error) {
	return openIf(path, fs.FileMode.IsRegular)
}

// openIf opens what is at a path if it is of the right kind. What it says of it is
// of the very one it has opened.
func openIf(path string, right func(fs.FileMode) bool) (*os.File, fs.FileInfo, error) {
	// Before it is opened, since that alone may have an effect with a device. A
	// pipe that took its place since is opened without waiting for its writer.
	info, err := os.Stat(path) //nolint:gosec // any file the user can read
	if err != nil {
		return nil, nil, err
	}
	if !right(info.Mode()) {
		return nil, nil, notRegular(path)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) //nolint:gosec // any file the user can read
	if err != nil {
		return nil, nil, err
	}
	if info, err = f.Stat(); err == nil && !right(info.Mode()) {
		err = notRegular(path)
	}
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

func (s *service) ReadFile(_ context.Context, req *connect.Request[spacev1.ReadFileRequest], stream *connect.ServerStream[spacev1.ReadFileResponse]) error {
	if req.Msg.GetOffset() < 0 || req.Msg.GetLimit() < 0 {
		return invalid("offset and limit must not be negative")
	}
	path, project := s.path(req.Msg.GetPath()), req.Msg.GetProject()
	if named := req.Msg.GetPath(); project != "" && !filepath.IsAbs(named) && named != "~" && !strings.HasPrefix(named, "~/") {
		path = filepath.Join(project, named)
	}
	f, info, err := openRegular(path)
	if err != nil {
		return fileError(err)
	}
	defer func() { _ = f.Close() }()
	if project != "" && !s.inProject(f, project) {
		return connect.NewError(connect.CodeOutOfRange, fmt.Errorf("%s is outside the project", path))
	}
	if err := stream.Send(&spacev1.ReadFileResponse{File: file(path, info), InProject: project != ""}); err != nil {
		return err
	}
	if _, err := f.Seek(req.Msg.GetOffset(), io.SeekStart); err != nil {
		return fileError(err)
	}
	var r io.Reader = f
	if n := req.Msg.GetLimit(); n > 0 {
		r = io.LimitReader(f, n)
	}
	buf := make([]byte, chunk)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if err := stream.Send(&spacev1.ReadFileResponse{Data: buf[:n]}); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fileError(err)
		}
	}
}

func exists(path string) error {
	return connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("%s is there already", path))
}

func (s *service) WriteFile(_ context.Context, stream *connect.ClientStream[spacev1.WriteFileRequest]) (*connect.Response[spacev1.WriteFileResponse], error) {
	if !stream.Receive() {
		return nil, errors.Join(invalid("the first message names the file"), stream.Err())
	}
	first := stream.Msg()
	create := first.GetCreate()
	if first.GetPath() == "" {
		return nil, invalid("the path is empty")
	}
	path := s.path(first.GetPath())
	mode := fs.FileMode(first.GetMode()).Perm()
	// Through a link, the file it points at is replaced, not the link.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	switch info, err := os.Stat(path); {
	case err == nil && create:
		return nil, exists(path)
	case err == nil && !info.Mode().IsRegular():
		return nil, fileError(notRegular(path))
	case err == nil && mode == 0:
		mode = info.Mode().Perm()
	case mode == 0:
		mode = 0o644
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // an ordinary directory of the user's
		return nil, fileError(err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), Unfinished+"*")
	if err != nil {
		return nil, fileError(err)
	}
	kept := false
	defer func() {
		_ = tmp.Close()
		if !kept {
			_ = os.Remove(tmp.Name())
		}
	}()
	for done := false; ; {
		if _, err := tmp.Write(stream.Msg().GetData()); err != nil {
			return nil, fileError(err)
		}
		done = done || stream.Msg().GetDone()
		if !stream.Receive() {
			if err := stream.Err(); err != nil {
				return nil, err
			}
			if !done {
				return nil, connect.NewError(connect.CodeAborted, errors.New("not all of the file came"))
			}
			break
		}
	}
	if err := errors.Join(tmp.Chmod(mode), tmp.Close()); err != nil {
		return nil, fileError(err)
	}
	linked := false
	if create {
		// Unlike a rename, a link never replaces a file that came in the
		// meantime. Some file systems have no links.
		err := os.Link(tmp.Name(), path)
		if errors.Is(err, fs.ErrExist) {
			return nil, exists(path)
		}
		linked = err == nil
	}
	if !linked {
		if err := os.Rename(tmp.Name(), path); err != nil {
			return nil, fileError(err)
		}
		kept = true
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fileError(err)
	}
	return connect.NewResponse(&spacev1.WriteFileResponse{File: file(path, info)}), nil
}
