package space

import (
	"context"
	"errors"
	"io"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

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
	c, err := a.connection(ctx, space, "")
	if err != nil {
		return nil, false, err
	}
	res, err := c.client.ListDirectory(ctx, connect.NewRequest(&spacev1.ListDirectoryRequest{Path: path}))
	if err != nil {
		return nil, false, c.failed(err)
	}
	for _, f := range res.Msg.GetFiles() {
		files = append(files, file(f))
	}
	return files, res.Msg.GetTruncated(), nil
}

// Stat looks at what is at a path, through links (ErrMissing).
func (a Agent) Stat(ctx context.Context, space uuid.UUID, path string) (File, error) {
	c, err := a.connection(ctx, space, "")
	if err != nil {
		return File{}, err
	}
	res, err := c.client.StatFile(ctx, connect.NewRequest(&spacev1.StatFileRequest{Path: path}))
	if err != nil {
		return File{}, c.failed(err)
	}
	return file(res.Msg.GetFile()), nil
}

// OpenFile opens a file to read from offset on, at most limit bytes; a limit
// of 0 reads to the end. The caller bounds how much it reads, whatever the
// file's size is said to be, and closes the reader.
func (a Agent) OpenFile(ctx context.Context, space uuid.UUID, path string, offset, limit int64) (File, io.ReadCloser, error) {
	c, err := a.connection(ctx, space, "")
	if err != nil {
		return File{}, nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	stream, err := c.client.ReadFile(ctx, connect.NewRequest(&spacev1.ReadFileRequest{Path: path, Offset: offset, Limit: limit}))
	if err != nil {
		cancel()
		return File{}, nil, c.failed(err)
	}
	r := &fileReader{c: c, stream: stream, cancel: cancel}
	if !stream.Receive() {
		err := stream.Err()
		if err == nil {
			err = errCutOff
		}
		_ = r.Close()
		return File{}, nil, c.failed(err)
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
// there yet (ErrFileExists).
func (a Agent) WriteFile(ctx context.Context, space uuid.UUID, path string, data []byte, mode uint32, create bool) (File, error) {
	c, err := a.connection(ctx, space, "")
	if err != nil {
		return File{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream := c.client.WriteFile(ctx)
	err = stream.Send(&spacev1.WriteFileRequest{Path: path, Mode: mode & 0o777, Create: create})
	for err == nil && len(data) > 0 {
		n := min(len(data), 256<<10)
		err = stream.Send(&spacev1.WriteFileRequest{Data: data[:n]})
		data = data[n:]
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
