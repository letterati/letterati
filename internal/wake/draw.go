package wake

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/calls"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/notation"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

// maxReference is the biggest file that is taken for a picture to go by, in bytes.
const maxReference = 20 << 20

// aspects are how a picture can be: how wide to how high.
var aspects = regexp.MustCompile(`^[1-9][0-9]?:[1-9][0-9]?$`)

// endings are those of the files that a picture goes into.
var endings = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif", "image/svg+xml": ".svg"}

// unsure are the texts for what a program had begun and nobody knows the end of, other than
// what it did by the tools of a Space.
var unsure = map[string]string{toolDrawPicture: "draw_interrupted", toolSaveAvatar: "edit_uncertain"}

// drawing is what a call wants drawn.
type drawing struct {
	llm.Drawing
	with        texts // the paths of the pictures to go by
	model, path string
}

// drawPicture has a model draw a picture, puts that where the agent wants it and shows it to
// the agent. Each costs money. So all that can go wrong without that is looked at first, and
// the model is asked once: when it fails the agent is told which others there are, and none of
// them is asked by itself. When the core is stopped meanwhile, or the agent, nothing is left of
// it that could be done again, and closeCalls says that nobody knows what became of it.
func (w *wake) drawPicture(step int64, i int, c llm.ToolCall) error {
	// What it thought of before it was stopped has no effect.
	if err := w.stands(w.r.Pool); err != nil {
		return err
	}
	var args struct {
		Prompt     string `json:"prompt"`
		References texts  `json:"references"`
		Aspect     string `json:"aspect"`
		Model      string `json:"model"`
		Path       string `json:"path"`
	}
	refuse := func(say string) error {
		return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return w.voice.Say(say), false, nil })
	}
	if json.Unmarshal(c.Args, &args) != nil {
		return refuse("bad_arguments")
	}
	want := drawing{Drawing: llm.Drawing{Prompt: events.Clean(args.Prompt), Aspect: strings.TrimSpace(args.Aspect)}, with: args.References, model: strings.TrimSpace(args.Model), path: args.Path}
	switch {
	case want.Prompt == "" || utf8.RuneCountInString(want.Prompt) > prompt.MaxDrawing:
		return refuse("draw_empty")
	case len(want.with) > prompt.MaxReferences:
		return refuse("draw_references_many")
	case want.Aspect != "" && !aspects.MatchString(want.Aspect):
		return refuse("draw_aspect_invalid")
	}
	w.turnsTo(Drawing)
	told, shown, err := w.draw(step, i, c, want)
	w.goesTo("")
	w.turnsBack()
	if err != nil {
		return err
	}
	return w.answer(c, func(tx pgx.Tx, t *timeline.Writer) (string, bool, error) {
		if told.Painted() {
			if err := w.hung(tx, t, step, &told, shown); err != nil {
				return "", false, err
			}
		}
		return w.voice.Drawing(told), told.Say == "drawn", nil
	})
}

// draw does all of it but for what is written down with the result. shown is the picture as
// the agent can be shown it, if it can. An error means that the agent is stopped, or is the
// core's own.
func (w *wake) draw(step int64, i int, c llm.ToolCall, want drawing) (told prompt.Drawing, shown *events.File, err error) {
	list, err := w.r.Painters(w.ctx, w.agent.ID)
	if err != nil {
		return told, nil, err
	}
	if len(list) == 0 {
		return prompt.Drawing{Say: "draw_nobody"}, nil, nil // it is so since the wake began
	}
	called := make([]string, len(list))
	for i, t := range list {
		called[i] = t.String()
	}
	// The name of the model alone will do.
	n := slices.IndexFunc(list, func(t llm.Target) bool { return want.model == "" || want.model == t.String() || want.model == t.Model })
	if n < 0 {
		given, _ := cut(events.Clean(want.model), maxTitle)
		return prompt.Drawing{Say: "draw_unknown_model", Given: given, Others: called}, nil, nil
	}
	target, call := list[n], w.spaceCall(step, i, c)
	spot, no, err := w.r.Spaces.Spot(w.ctx, call, want.path, "path")
	if err != nil || no.Refused {
		return prompt.Drawing{Say: no.Say, Put: no}, nil, err
	}
	for _, p := range want.with {
		one, no, err := w.goBy(call, p)
		if err != nil || no.Say != "" {
			return no, nil, err
		}
		want.References = append(want.References, one)
	}

	w.goesTo("") // where the pictures to go by were
	told.Model = called[n]
	told.Others = slices.Delete(called, n, n+1)
	began, log := w.r.Clock.Now(), w.r.Log.With("agent", w.agent.ID, "model", told.Model)
	picture, err := calls.Do(w.ctx, calls.Store{Pool: w.r.Pool, Clock: w.r.Clock, Log: w.r.Log}, calls.Call{Agent: w.agent.ID, Purpose: calls.Draw, Model: target},
		func() (*llm.Drawn, calls.Outcome, error) {
			// It may have been stopped while the pictures to go by were brought.
			if err := w.stands(w.r.Pool); err != nil {
				return nil, calls.Outcome{}, err
			}
			picture, err := w.r.Draw(w.ctx, target, want.Drawing)
			if err != nil {
				if w.ctx.Err() != nil {
					err = context.Cause(w.ctx) // and no failure of the provider's
				}
				return nil, calls.Outcome{}, err
			}
			return picture, calls.Outcome{Usage: picture.Usage, Cost: picture.Cost, Priced: picture.Priced}, nil
		})
	if err != nil {
		if w.ctx.Err() != nil || errors.Is(err, errHalted) || errors.Is(err, calls.ErrUnwritten) {
			return told, nil, errors.Join(err, w.ctx.Err())
		}
		if undrawn(&told, err) {
			// The provider's words may have something of what was to be drawn in them, so they
			// go to the agent and not into the log.
			log.Warn("a model did not draw", "problem", told.Problem)
		} else {
			log.Error("a model could not be asked to draw", "err", err)
		}
		return told, nil, nil
	}
	defer picture.Close()
	log.Info("drew a picture for an agent", "cost", picture.Cost, "known", picture.Priced, "took", w.r.Clock.Now().Sub(began))
	told.Type, told.Cost, told.Priced, told.Estimated = picture.Type, picture.Cost, picture.Priced, picture.Estimated
	// First of all, since this is what it was paid for.
	stem, ending := "draw-"+w.stamp(began), cmp.Or(endings[picture.Type], ".img")
	if told.Put, err = spot.Put(w.ctx, func(n int) string {
		if n == 1 {
			return stem + ending
		}
		return fmt.Sprintf("%s-%d%s", stem, n, ending)
	}, picture.Open); err != nil {
		return told, nil, err
	}
	kept, err := w.r.Files.Take(w.ctx, stem+ending, -1, picture.Open())
	switch {
	case w.ctx.Err() != nil:
		return told, nil, w.ctx.Err()
	case err != nil:
		log.Warn("a picture that was drawn cannot be shown", "err", err)
	case kept.Copy != "":
		shown = &kept
	}
	return told, shown, nil
}

// stamp is a time as it stands in the name of a file: that where the user is.
func (w *wake) stamp(at time.Time) string {
	if zone, _, err := notation.Zone(w.zone); err == nil {
		at = at.In(zone)
	}
	return at.Format("20060102-150405")
}

// goBy brings a picture here that one is to go by. It is kept for a while as what is sent is,
// since that makes the small copy of it that every model takes. no says why it cannot be had,
// where it has something to say.
func (w *wake) goBy(c spacetools.Call, at string) (one llm.Picture, no prompt.Drawing, err error) {
	taken, res, err := w.r.Spaces.Take(w.ctx, c, at, "references", maxReference)
	if err != nil || res.Refused {
		return one, prompt.Drawing{Say: res.Say, Put: res}, err
	}
	switch {
	case !files.Picture(taken.Type):
		return one, prompt.Drawing{Say: "draw_no_picture", Reference: res.File.Path}, nil
	case taken.Copy == "":
		return one, prompt.Drawing{Say: "file_picture_shut", Put: res}, nil
	}
	small, err := w.r.Files.Copy(w.ctx, taken.ID)
	if errors.Is(err, files.ErrStorage) && w.ctx.Err() == nil {
		w.r.Log.Error("the file storage does not work", "err", err)
		return one, prompt.Drawing{Say: "file_storage", Put: res}, nil
	}
	return llm.Picture{Type: taken.Copy, Size: len(small), Data: small}, no, err
}

// undrawn says why a model drew nothing. It reports false when the core could not ask it.
func undrawn(told *prompt.Drawing, err error) (asked bool) {
	told.Say, told.Problem = "draw_failed", string(llm.KindUnknown)
	if errors.Is(err, context.DeadlineExceeded) {
		told.Problem, told.Minutes, told.Unsure = "late", int(llm.DrawWithin/time.Minute), true
		return true
	}
	e, ok := errors.AsType[*llm.Error](err)
	if !ok {
		return false
	}
	told.Problem = string(e.Kind)
	if errors.Is(err, llm.ErrNoPicture) {
		told.Problem = "empty"
	} else if e.Err != nil && (e.Status != 0 || e.Kind == llm.KindBadRequest) {
		told.Detail, _ = cut(events.Clean(e.Err.Error()), maxDetail)
	}
	// What never got there costs nothing.
	op, ok := errors.AsType[*net.OpError](err)
	told.Unsure = e.Status == 0 && e.Kind != llm.KindNotConnected && (!ok || op.Op != "dial")
	return true
}

// hung writes down with its result where a picture is that was drawn, and that the agent was
// shown it.
func (w *wake) hung(tx pgx.Tx, t *timeline.Writer, step int64, told *prompt.Drawing, shown *events.File) error {
	var err error
	if !told.Put.Refused {
		if told.Put, err = w.r.Spaces.Settle(w.ctx, tx, told.Put); err != nil {
			return err
		}
	}
	if told.Say = "drawn"; told.Put.Refused {
		told.Say = "draw_unsaved"
	} else if err := w.sawFiles(t, step, told.Put.Seen); err != nil {
		return err
	}
	// A program may have shown as many as it can already. This one is there all the same.
	if shown == nil || w.in != nil && !w.in.shows([]events.File{*shown}) {
		return nil
	}
	n, err := dbq.New(tx).KeepFiles(w.ctx, dbq.KeepFilesParams{Ids: []uuid.UUID{shown.ID}})
	if err != nil || n == 0 {
		return err // it was cleared away
	}
	w.pictures, told.Width, told.Height = []events.File{*shown}, int(shown.Width), int(shown.Height)
	return nil
}
