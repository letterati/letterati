package spacetools

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/drive"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/space"
)

// maxSpots is how many names are tried for a file that goes into a directory.
const maxSpots = 20

// Spot is where a file is to go that is not there to be written yet, such as a picture that
// a model has still to draw. Whether it can go there is found out first, as far as anybody
// can tell, since to make it may cost money and it is lost with no place to put it.
type Spot struct {
	t  *Tools
	c  Call
	in where
	at string
	// dir says that it is a directory, where the file is given a name.
	dir bool
}

// answered is an error as the other tools have it: what is refused is a result.
func answered(err error) (Result, error) {
	if r, ok := errors.AsType[refusal](err); ok {
		r.Refused = true
		return told(r.Result), nil
	}
	return Result{}, err
}

// Spot finds where a call wants a file by its whole path, in a Space or the Drive. One that
// ends with a slash is a directory, as is one where a directory is. A Result that is Refused
// says why no file can go there; nothing is ever put in the place of another. field is the
// parameter that has the path.
func (t *Tools) Spot(ctx context.Context, c Call, full, field string) (*Spot, Result, error) {
	in, name, err := t.place(ctx, c, full, field)
	if err != nil {
		res, err := answered(err)
		return nil, res, err
	}
	ctx, done := within(ctx, answerWithin)
	defer done()
	dir, err := in.free(ctx, name)
	if errors.Is(err, space.ErrFileExists) {
		err = no(Result{Say: "file_there", Space: in.called(), File: File{Path: cut(space.Clean(name), 300)}})
	} else if err != nil {
		err = in.refused(ctx, err, "space_away")
	}
	if err != nil {
		res, err := answered(err)
		return nil, res, err
	}
	name = strings.TrimSpace(name)
	return &Spot{t: t, c: c, in: in, at: name, dir: dir || name == "" || strings.HasSuffix(name, "/")}, Result{}, nil
}

// Put puts the file there, and returns what Settle then needs. data gives it from its
// beginning, each time, and called a name for a directory: the first, and when there is a
// file of that name already the second and so on.
func (s *Spot) Put(ctx context.Context, called func(n int) string, data func() io.Reader) (Result, error) {
	ctx, through, stop := space.Moving(ctx, moveWithin, errNoAnswer)
	defer stop()
	for n := 1; ; n++ {
		made, later, err := s.in.put(ctx, s.c, s.named(n, called), through(data()), fresh)
		switch {
		case err == nil:
			if shelf, is := s.in.(*shelf); is && s.dir {
				later = s.settling(shelf, n, called, made)
			}
			return s.put(made, later), nil
		case errors.Is(err, space.ErrFileExists) && s.dir && n < maxSpots:
			continue
		case errors.Is(err, space.ErrFileExists):
			err = no(Result{Say: "file_there", Space: s.in.called(), File: File{Path: cut(space.Clean(s.named(n, called)), 300)}})
		case errors.Is(err, files.ErrStorage) && ctx.Err() == nil:
			err = s.t.storage(err, "")
		default:
			err = s.in.refused(ctx, err, "edit_uncertain")
		}
		return answered(err)
	}
}

// named is the path for the file, in a directory with the name that is the nth for it.
func (s *Spot) named(n int, called func(n int) string) string {
	if !s.dir || s.at == "" {
		return into(s.at, called(n))
	}
	return into(strings.TrimRight(s.at, "/")+"/", called(n))
}

func (s *Spot) put(made space.File, later settling) Result {
	return told(Result{Say: "file_put", Space: s.in.called(), File: File{Path: made.Path, Size: made.Size}, Seen: seen(s.in, made.Path, true), later: later})
}

// settling puts a file into a directory of the Drive, where that is done only now: another
// with the nth name may have come there since that was free, such as one of a call that
// was made at the same time. Then it gets the next one.
func (s *Spot) settling(in *shelf, n int, called func(n int) string, made space.File) settling {
	return func(ctx context.Context, tx pgx.Tx) (*Result, error) {
		for ; ; n++ {
			at, _ := in.at(s.named(n, called))
			other, err := in.keeps(at, nil, false)(ctx, tx)
			switch {
			case err != nil:
				return nil, err
			case other == nil:
				made.Path = "/" + at
				done := s.put(made, nil)
				return &done, nil
			case other.Say != "file_there" || n == maxSpots:
				return other, nil
			}
		}
	}
}

// Take keeps a file of a Space or the Drive as it is now, of at most so many bytes, for what
// a call does with it. A Result that is Refused says why it cannot be had. Nobody is shown
// it, so it is cleared away unless something keeps it.
func (t *Tools) Take(ctx context.Context, c Call, full, field string, most int64) (events.File, Result, error) {
	in, name, err := t.place(ctx, c, full, field)
	if err != nil {
		res, err := answered(err)
		return events.File{}, res, err
	}
	ctx, through, stop := space.Moving(ctx, moveWithin, errNoAnswer)
	defer stop()
	kept, res, err := Fetch(ctx, t.Files, name, func(ctx context.Context) (space.File, io.ReadCloser, error) {
		f, body, err := in.open(ctx, name)
		if err != nil {
			return f, nil, err
		}
		if f.Size > most {
			_ = body.Close()
			return f, nil, files.ErrTooBig
		}
		return f, struct {
			io.Reader
			io.Closer
		}{io.LimitReader(body, most+1), body}, nil
	}, through)
	if err != nil {
		res, err = answered(in.refused(ctx, err, "space_away"))
		return events.File{}, res, err
	}
	res.Space = in.called()
	switch {
	case res.Refused && res.Say == "file_too_big":
		res.File.Size = min(res.File.Size, most)
	case !res.Refused && kept.Size > most:
		res.Say, res.Refused, res.File = "file_too_big", true, File{Path: cut(space.Clean(name), 300), Size: most}
	case !res.Refused:
		res.File = File{Path: cut(space.Clean(name), 300), Size: kept.Size, Kind: kept.Type}
	}
	return kept, told(res), nil
}

func (h *here) free(ctx context.Context, name string) (bool, error) {
	f, err := h.MayWrite(ctx, h.id, h.under(name))
	switch {
	case errors.Is(err, space.ErrMissing):
		return false, nil
	case err != nil:
		return false, err
	case f.Dir:
		return true, nil
	}
	return false, space.ErrFileExists
}

func (s *shelf) free(ctx context.Context, name string) (bool, error) {
	at, mine := s.at(name)
	if !mine {
		return false, s.beside(at)
	}
	if at == s.within {
		return true, nil // also while nothing is in it
	}
	_, err := drive.May(ctx, s.t.Pool, s.of, at, false)
	if in, ok := errors.AsType[*drive.DirectoryError](err); ok && !in.File {
		return true, nil
	}
	return false, driven(err)
}
