package command

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"path"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/jobs"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/daemon"
)

// Drawings is what Draw needs.
type Drawings struct {
	Pool   *pgxpool.Pool
	Clock  clock.Clock
	Log    *slog.Logger
	Files  *files.Store
	Spaces *space.Manager
	// Client asks the models, and Models are those that may draw for an agent, the one
	// that does it by default first.
	Client *llm.Client
	Models func(ctx context.Context, agent uuid.UUID) ([]llm.Target, error)
	// Dir is where a picture lies until it is in the Space; empty for the machine's own
	// directory for such files, which not every container has.
	Dir string
}

const (
	// maxReference is the biggest file that is taken for a picture to go by, in bytes.
	maxReference = 20 << 20
	// bringWithin is how long all of these may take on their way here, so that there is
	// time left to put the picture into the Space.
	bringWithin = time.Minute
	// maxDrawingNames is how many names are tried for a picture that was given none.
	maxDrawingNames = 20
	// maxSaid is how much is passed on of what a provider says, in characters.
	maxSaid = 500
)

// unfit is a reason why there is no picture, by the name of the text that says it.
type unfit string

func (u unfit) Error() string { return string(u) }

// Draw answers `letterati draw`: a model draws a picture, which is put into the Space that
// was called from. What can go wrong without costing anything is looked at first. The model
// is asked once: when that fails the agent is told which others there are, and none of them
// is asked by itself; and when the core is stopped meanwhile, nothing of it is left that
// could be done again, and the command says that nobody knows what became of it.
//
// As with every subcommand, another agent there can say that it is this one, and so draw
// with its models.
func Draw(d Drawings) Handler {
	return func(ctx context.Context, by Caller, arguments json.RawMessage) (space.Answer, error) {
		var call daemon.DrawCall
		told := prompt.Drawing{MaxReference: maxReference}
		err := error(unfit("draw_what"))
		if json.Unmarshal(arguments, &call) == nil && call.Valid() {
			err = d.draw(ctx, by, call, &told)
		}
		voice := prompt.Voice{Language: by.Language}
		if err == nil {
			return space.Answer{Text: voice.Drawing("drawn", told)}, nil
		}
		name := ""
		if why, ok := errors.AsType[unfit](err); ok {
			name = string(why)
		} else if said, ok := errors.AsType[*space.InvalidError](err); ok {
			told.Reason, name = said.Reason, "draw_unreadable"
		}
		for why, is := range map[error]string{
			files.ErrTooBig:       "draw_shut",
			files.ErrStorage:      "draw_storage",
			files.ErrNone:         "draw_storage", // somebody took it out of there
			space.ErrMissing:      "draw_missing",
			space.ErrFileExists:   "draw_there",
			space.ErrNotConnected: "draw_away",
			space.ErrNotFound:     "draw_no_space",
		} {
			if errors.Is(err, why) {
				name = is
			}
		}
		if name == "" || told.Model != "" && name == "draw_away" {
			// Whether a picture that was drawn is in the Space is not known.
			return space.Answer{}, fmt.Errorf("letterati draw: %w", err)
		}
		return space.Answer{Text: voice.Drawing(name, told), Failed: true}, nil
	}
}

func (d Drawings) draw(ctx context.Context, by Caller, call daemon.DrawCall, told *prompt.Drawing) error {
	if by.parting || by.dormant {
		return unfit("draw_asleep")
	}
	list, err := d.Models(ctx, by.Agent)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return unfit("draw_nobody")
	}
	called := make([]string, len(list))
	for i, t := range list {
		called[i] = t.String()
	}
	// The name of the model alone will do.
	i := slices.IndexFunc(list, func(t llm.Target) bool { return call.Model == "" || call.Model == t.String() || call.Model == t.Model })
	if i < 0 {
		told.Wanted, told.Others = call.Model, called
		return unfit("draw_unknown")
	}
	in := d.Spaces.As(by.Agent)
	dir, out := call.Directory, call.Out
	if out != "" {
		told.Path = out
		switch at, err := in.Stat(ctx, by.Space, out); {
		case err == nil && at.Dir:
			dir, out = out, ""
		case err == nil:
			return space.ErrFileExists
		case !errors.Is(err, space.ErrMissing):
			return err
		}
	}
	want := llm.Drawing{Prompt: call.Prompt, Aspect: call.Aspect}
	if want.References, err = d.references(ctx, by, call.References, told); err != nil {
		return err
	}

	began, log := d.Clock.Now(), d.Log.With("agent", by.Agent, "model", called[i])
	picture, err := jobs.Do(ctx, jobs.Store{Pool: d.Pool, Clock: d.Clock, Log: d.Log}, jobs.Job{Agent: by.Agent, Purpose: jobs.Draw, Model: list[i]},
		func() (*llm.Drawn, jobs.Outcome, error) {
			picture, err := d.Client.Draw(ctx, list[i], want, d.Dir)
			if err != nil {
				return nil, jobs.Outcome{}, err
			}
			return picture, jobs.Outcome{Usage: picture.Usage, Cost: picture.Cost, Priced: picture.Priced}, nil
		})
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		told.Model = called[i]
		told.Others = slices.Delete(called, i, i+1)
		return d.failed(log, err, told)
	}
	defer picture.Close()
	told.Model, told.Type = called[i], picture.Type
	told.Cost, told.Priced, told.Estimated = picture.Cost, picture.Priced, picture.Estimated
	log.Info("drew a picture for an agent", "cost", picture.Cost, "known", picture.Priced, "took", d.Clock.Now().Sub(began))
	if err := d.write(ctx, by, dir, out, began, picture, told); err != nil {
		if refused, ok := errors.AsType[*space.InvalidError](err); ok {
			if told.Reason = refused.Reason; !errors.Is(err, space.ErrFileExists) {
				return unfit("draw_unsaved")
			}
		}
		switch {
		case errors.Is(err, space.ErrFileExists):
			return unfit("draw_taken")
		case errors.Is(err, space.ErrNotFound):
			return unfit("draw_lost")
		}
		return err
	}
	return nil
}

// references brings the pictures to go by here. Each is kept for a while as what is sent
// is, since that makes the small copy of it that every model takes.
func (d Drawings) references(ctx context.Context, by Caller, paths []string, told *prompt.Drawing) ([]llm.Picture, error) {
	out := make([]llm.Picture, 0, len(paths))
	ctx, cancel := context.WithTimeoutCause(ctx, bringWithin, space.ErrNotConnected)
	defer cancel()
	for _, p := range paths {
		told.Path = p
		one, err := d.reference(ctx, by, p)
		if err != nil {
			if ctx.Err() != nil {
				err = context.Cause(ctx)
			}
			return nil, err
		}
		out = append(out, one)
	}
	return out, nil
}

func (d Drawings) reference(ctx context.Context, by Caller, at string) (llm.Picture, error) {
	f, from, err := d.Spaces.As(by.Agent).OpenFile(ctx, by.Space, at, 0, maxReference+1)
	if err != nil {
		return llm.Picture{}, err
	}
	defer func() { _ = from.Close() }()
	if f.Size > maxReference {
		return llm.Picture{}, unfit("draw_shut")
	}
	taken, err := d.Files.Take(ctx, "reference", -1, io.LimitReader(from, maxReference+1))
	if err != nil {
		return llm.Picture{}, err
	}
	if !files.Picture(taken.Type) {
		return llm.Picture{}, unfit("draw_kind")
	}
	if taken.Copy == "" || taken.Size > maxReference {
		return llm.Picture{}, unfit("draw_shut")
	}
	small, err := d.Files.Copy(ctx, taken.ID)
	return llm.Picture{Type: taken.Copy, Size: len(small), Data: small}, err
}

// failed says why a model drew nothing. The provider's words may have something of what was
// to be drawn in them, so they go to the agent and not into the log.
func (d Drawings) failed(log *slog.Logger, err error, told *prompt.Drawing) error {
	if errors.Is(err, context.DeadlineExceeded) {
		told.Problem, told.Minutes, told.Unsure = "late", int(llm.DrawWithin/time.Minute), true
		log.Warn("a model did not draw in time")
		return unfit("draw_failed")
	}
	e, ok := errors.AsType[*llm.Error](err)
	if !ok {
		return err
	}
	log.Warn("a model did not draw", "kind", e.Kind, "status", e.Status, "request", e.RequestID)
	told.Problem = string(e.Kind)
	if errors.Is(err, llm.ErrNoPicture) {
		told.Problem = "empty"
	} else if e.Err != nil && (e.Status != 0 || e.Kind == llm.KindBadRequest) {
		told.Detail = events.Clean(e.Err.Error())
		if utf8.RuneCountInString(told.Detail) > maxSaid {
			told.Detail = string([]rune(told.Detail)[:maxSaid]) + "…"
		}
	}
	// What never got there costs nothing.
	op, ok := errors.AsType[*net.OpError](err)
	told.Unsure = e.Status == 0 && e.Kind != llm.KindNotConnected && (!ok || op.Op != "dial")
	return unfit("draw_failed")
}

// endings are those of the files that a picture goes into.
var endings = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif", "image/svg+xml": ".svg"}

// write puts a picture into the Space, and never over a file that is there. Without a name
// for it there is one made of the time, which is that where the user is.
func (d Drawings) write(ctx context.Context, by Caller, dir, out string, at time.Time, picture *llm.Drawn, told *prompt.Drawing) error {
	in := d.Spaces.As(by.Agent)
	if out != "" {
		told.Path = out
		_, err := in.WriteFile(ctx, by.Space, out, picture.Open(), 0, true)
		return err
	}
	if tz, err := dbq.New(d.Pool).UserZone(ctx); err == nil {
		if zone, err := time.LoadLocation(tz); err == nil {
			at = at.In(zone)
		}
	}
	stem, end := "draw-"+at.Format("20060102-150405"), cmp.Or(endings[picture.Type], ".img")
	for n := 1; ; n++ {
		told.Path = path.Join(dir, stem+end)
		if n > 1 {
			told.Path = path.Join(dir, fmt.Sprintf("%s-%d%s", stem, n, end))
		}
		_, err := in.WriteFile(ctx, by.Space, told.Path, picture.Open(), 0, true)
		if !errors.Is(err, space.ErrFileExists) || n == maxDrawingNames {
			return err
		}
	}
}
