package space

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/space/daemon"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

// File is a file or directory in a Space.
type File struct {
	// Path is absolute.
	Path string
	Size int64
	Dir  bool
	// Link is a symbolic link itself, which only List shows: a link to a
	// directory has Link and not Dir.
	Link bool
	// Mode holds the permission bits, such as 0o755.
	Mode       uint32
	ModifiedAt time.Time
}

func file(f *spacev1.File) File {
	out := File{
		Path: say(f.GetPath(), maxPath), Size: max(f.GetSize(), 0),
		Dir:  f.GetKind() == spacev1.FileKind_FILE_KIND_DIRECTORY,
		Link: f.GetKind() == spacev1.FileKind_FILE_KIND_LINK,
		Mode: f.GetMode() & 0o777,
	}
	if t := f.GetModifiedAt(); t != nil {
		out.ModifiedAt = t.AsTime()
	}
	return out
}

// List lists a directory by name, without following the links in it
// (ErrMissing). Of a very long one it returns the beginning, and more.
func (a Agent) List(ctx context.Context, space uuid.UUID, path string) (files []File, more bool, err error) {
	c, used, err := a.connection(ctx, space, "")
	if err != nil {
		return nil, false, err
	}
	defer used()
	res, err := c.client.ListDirectory(ctx, connect.NewRequest(&spacev1.ListDirectoryRequest{Path: path}))
	if err != nil {
		return nil, false, c.failed(err)
	}
	for _, f := range res.Msg.GetFiles() {
		files = append(files, file(f))
	}
	return files, res.Msg.GetTruncated(), nil
}

// Directory is one that lies in another.
type Directory struct {
	Name string
	// Repository says that it is the top of a git repository, or of a worktree.
	Repository bool
}

// Directories lists the directories in one, and the links to some, and returns its
// absolute path with them (ErrMissing). With a prefix it is only those whose names begin
// with that, in any case. Those that begin with a dot come last, and more says that there
// are others than the most that were asked for.
func (a Agent) Directories(ctx context.Context, space uuid.UUID, path, prefix string, most int) (at string, in []Directory, more bool, err error) {
	c, used, err := a.connection(ctx, space, "")
	if err != nil {
		return "", nil, false, err
	}
	defer used()
	res, err := c.client.ListDirectories(ctx, connect.NewRequest(&spacev1.ListDirectoriesRequest{Path: path, Prefix: prefix, Most: int32(most)})) //nolint:gosec // some hundreds
	if err != nil {
		return "", nil, false, c.failed(err)
	}
	for _, d := range res.Msg.GetDirectories() {
		// One whose name is not for a page to show cannot be chosen there either.
		if name := d.GetName(); len(in) < most && name != "" && name == say(name, maxPath) && !strings.Contains(name, "/") {
			in = append(in, Directory{Name: name, Repository: d.GetRepository()})
		}
	}
	return say(res.Msg.GetPath(), maxPath), in, res.Msg.GetMore(), nil
}

// MakeDirectory makes a directory in one that is there (ErrMissing), and returns its
// absolute path. One that is there already is as good.
func (a Agent) MakeDirectory(ctx context.Context, space uuid.UUID, path string) (string, error) {
	c, used, err := a.connection(ctx, space, "")
	if err != nil {
		return "", err
	}
	defer used()
	res, err := c.client.MakeDirectory(ctx, connect.NewRequest(&spacev1.MakeDirectoryRequest{Path: path}))
	if err != nil {
		return "", c.failed(err)
	}
	return say(res.Msg.GetPath(), maxPath), nil
}

// Stat looks at what is at a path, through links (ErrMissing).
func (a Agent) Stat(ctx context.Context, space uuid.UUID, path string) (File, error) {
	return a.stat(ctx, space, &spacev1.StatFileRequest{Path: path})
}

// MayWrite is Stat for a path where a file is to be put, or into the directory that is
// there: an *InvalidError that is not ErrMissing says that nothing can be written there.
// Nobody knows that for certain before it is, but what it finds out costs nothing.
func (a Agent) MayWrite(ctx context.Context, space uuid.UUID, path string) (File, error) {
	return a.stat(ctx, space, &spacev1.StatFileRequest{Path: path, ForWriting: true})
}

func (a Agent) stat(ctx context.Context, space uuid.UUID, what *spacev1.StatFileRequest) (File, error) {
	c, used, err := a.connection(ctx, space, "")
	if err != nil {
		return File{}, err
	}
	defer used()
	res, err := c.client.StatFile(ctx, connect.NewRequest(what))
	if err != nil {
		return File{}, c.failed(err)
	}
	return file(res.Msg.GetFile()), nil
}

// OpenFile opens a file to read from offset on, at most limit bytes; a limit
// of 0 reads to the end. The caller bounds how much it reads, whatever the
// file's size is said to be, and closes the reader.
func (a Agent) OpenFile(ctx context.Context, space uuid.UUID, path string, offset, limit int64) (File, io.ReadCloser, error) {
	return a.open(ctx, space, &spacev1.ReadFileRequest{Path: path, Offset: offset, Limit: limit})
}

// OpenInProject opens a file for whoever is at work in a project directory and is
// to get at no more than that: the file has to be there, in another worktree of
// the same repository, or among the machine's temporary files (ErrOutside). Where
// it really is counts, whatever links lead to it. A path is relative to the
// directory, and offset and limit are as with OpenFile.
func (a Agent) OpenInProject(ctx context.Context, space uuid.UUID, project, path string, offset, limit int64) (File, io.ReadCloser, error) {
	if project == "" {
		return File{}, nil, errors.New("no project directory")
	}
	return a.open(ctx, space, &spacev1.ReadFileRequest{Path: path, Project: project, Offset: offset, Limit: limit})
}

func (a Agent) open(ctx context.Context, space uuid.UUID, req *spacev1.ReadFileRequest) (File, io.ReadCloser, error) {
	c, used, err := a.connection(ctx, space, "")
	if err != nil {
		return File{}, nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	stream, err := c.client.ReadFile(ctx, connect.NewRequest(req))
	if err != nil {
		cancel()
		used()
		return File{}, nil, c.failed(err)
	}
	r := &fileReader{c: c, stream: stream, cancel: func() { cancel(); used() }}
	if !stream.Receive() {
		err := stream.Err()
		if err == nil {
			err = errCutOff
		}
		_ = r.Close()
		return File{}, nil, c.failed(err)
	}
	if req.GetProject() != "" && !stream.Msg().GetInProject() {
		_ = r.Close()
		return File{}, nil, &InvalidError{Reason: "the daemon there is of an earlier version"}
	}
	r.rest = stream.Msg().GetData()
	return file(stream.Msg().GetFile()), r, nil
}

type fileReader struct {
	c      *connection
	stream *connect.ServerStreamForClient[spacev1.ReadFileResponse]
	cancel context.CancelFunc
	rest   []byte
}

func (r *fileReader) Read(p []byte) (int, error) {
	for len(r.rest) == 0 {
		if !r.stream.Receive() {
			if err := r.stream.Err(); err != nil {
				return 0, r.c.failed(err)
			}
			return 0, io.EOF
		}
		r.rest = r.stream.Msg().GetData()
	}
	n := copy(p, r.rest)
	r.rest = r.rest[n:]
	return n, nil
}

func (r *fileReader) Close() error {
	r.cancel()
	_ = r.stream.Close()
	return nil
}

// WriteFile writes a file whole or not at all, making missing directories.
// Mode 0 keeps the mode of one that is there, and gives a new one 0o644; any
// other is given exactly, whatever the umask. With create it must not be
// there yet (ErrFileExists). When data cannot be read to its end, nothing is
// written, and that error is returned.
func (a Agent) WriteFile(ctx context.Context, space uuid.UUID, path string, data io.Reader, mode uint32, create bool) (File, error) {
	c, used, err := a.connection(ctx, space, "")
	if err != nil {
		return File{}, err
	}
	defer used()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream := c.client.WriteFile(ctx)
	err = stream.Send(&spacev1.WriteFileRequest{Path: path, Mode: mode & 0o777, Create: create})
	for part := make([]byte, 256<<10); err == nil; {
		n, broken := data.Read(part)
		if n > 0 {
			err = stream.Send(&spacev1.WriteFileRequest{Data: part[:n]})
		}
		if errors.Is(broken, io.EOF) {
			break
		}
		if broken != nil {
			cancel() // without the last word, the daemon throws away what it has
			_, _ = stream.CloseAndReceive()
			return File{}, broken
		}
	}
	if err == nil {
		err = stream.Send(&spacev1.WriteFileRequest{Done: true})
	}
	// A send fails with EOF when the daemon has answered already: why is in
	// its answer.
	res, answer := stream.CloseAndReceive()
	if answer != nil {
		return File{}, c.failed(answer)
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return File{}, c.failed(err)
	}
	return file(res.Msg.GetFile()), nil
}

// ForCodingAgent is the absolute path under which a file lies in a Space that was
// sent to a coding agent: in a directory of the daemon's, which nobody but the
// user there can look into, and never in a project. of names whose it is and tells
// it from others; the last is its name. The daemon removes it after
// daemon.KeepGiven.
func (a Agent) ForCodingAgent(space uuid.UUID, of ...string) (string, error) {
	a.m.mu.Lock()
	defer a.m.mu.Unlock()
	if mc := a.m.machines[space]; mc != nil && mc.live.info != nil {
		return daemon.Given(mc.live.info.Home, of...), nil
	}
	return "", ErrNotConnected
}

// Moving is for a file of any size on its way to or from a Space: it may take as
// long as it takes, but not go without a byte for longer than within. Then the
// context ends, with cause. Every reader that through returns counts as movement.
func Moving(ctx context.Context, within time.Duration, cause error) (moving context.Context, through func(io.Reader) io.Reader, stop func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	late := time.AfterFunc(within, func() { cancel(cause) }) //nolint:forbidigo // a network timeout
	return ctx, func(r io.Reader) io.Reader { return movingReader{r, late, within} }, func() { late.Stop(); cancel(nil) }
}

type movingReader struct {
	io.Reader
	late   *time.Timer
	within time.Duration
}

func (m movingReader) Read(p []byte) (int, error) {
	n, err := m.Reader.Read(p)
	if n > 0 {
		m.late.Reset(m.within)
	}
	return n, err
}
