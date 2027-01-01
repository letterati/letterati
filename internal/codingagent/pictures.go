package codingagent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/space"
)

const (
	// maxPictures is how many pictures of one step are kept.
	maxPictures = 20
	// picturesWithin is how long what a coding agent did waits to be written down for
	// the pictures that are in it, all of them together.
	picturesWithin = time.Minute
)

// errNoPicture means that what was looked at is none that a page can show.
var errNoPicture = errors.New("it is no picture that can be shown")

// keepPictures keeps the pictures that the model was shown, before the steps that have them are
// written down: a file may lie anywhere on the machine and be gone in a minute, and what
// the program printed is read only once. What cannot be kept is counted, and holds nothing
// up. A core that is killed after this does it again, and what it had is cleared away as
// files that nobody sent are.
func (w *worker) keepPictures(ctx context.Context, ch change) {
	within, cancel := context.WithTimeout(ctx, picturesWithin)
	defer cancel()
	broken := false
	for i := range ch.what {
		one := &ch.what[i]
		did, ok := one.Happening.(driver.Did)
		if !ok || did.Step.State == driver.Running {
			continue
		}
		for n, p := range did.Step.Pictures {
			if n == maxPictures || broken {
				one.unkept += len(did.Step.Pictures) - n
				break
			}
			f, err := w.picture(within, did.Step, p)
			if err != nil {
				w.Log.Warn("keep a picture that a coding agent looked at", "coding_agent", w.id, "err", err)
				one.unkept++
				broken = errors.Is(err, files.ErrStorage)
				continue
			}
			one.pictures = append(one.pictures, f)
		}
	}
}

func (w *worker) picture(ctx context.Context, s driver.Step, p driver.Picture) (events.File, error) {
	if len(p.Data) > 0 {
		kind := http.DetectContentType(p.Data)
		if !files.Picture(kind) {
			return events.File{}, errNoPicture
		}
		return w.Files.Take(ctx, pictureName(s, kind), int64(len(p.Data)), bytes.NewReader(p.Data))
	}
	c := w.row.CodingAgent
	if p.Path == "" || c.SpaceID == nil {
		return events.File{}, errNoPicture
	}
	// Only what it may send the user, too, and without waking a machine for it.
	_, body, err := w.as.Quietly().OpenInProject(ctx, *c.SpaceID, c.Directory, p.Path, 0, 0)
	if err != nil {
		return events.File{}, err
	}
	defer func() { _ = body.Close() }()
	head := make([]byte, 512) // as many as http.DetectContentType looks at
	n, err := io.ReadFull(body, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return events.File{}, err
	}
	if !files.Picture(http.DetectContentType(head[:n])) {
		return events.File{}, errNoPicture
	}
	return w.Files.Take(ctx, path.Base(space.Clean(p.Path)), -1, io.MultiReader(bytes.NewReader(head[:n]), body))
}

// pictureName is what a picture is called that came without a name: as the file that was
// looked at, or else as the tool that showed it.
func pictureName(s driver.Step, kind string) string {
	if s.Kind == driver.Look && path.Ext(s.Detail) != "" {
		return path.Base(space.Clean(s.Detail))
	}
	name := s.Name
	if s.Kind != driver.Tool || name == "" {
		name = "picture"
	}
	return space.Clean(strings.ReplaceAll(name, "/", "-")) + "." + strings.TrimPrefix(kind, "image/")
}
