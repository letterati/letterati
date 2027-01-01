package wake

import (
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/notation"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

// readAttachment reads a text that somebody sent, where the agent is or, but for outside,
// in any of its conversations. The storage may take its time, so that comes first, without a
// transaction.
func (w *wake) readAttachment(c llm.ToolCall) error {
	var args struct {
		File  notation.Number `json:"file"`
		Start int             `json:"start_line"`
		Lines int             `json:"lines"`
	}
	if json.Unmarshal(c.Args, &args) != nil {
		return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return w.voice.Say("bad_arguments"), false, nil })
	}
	// What it thought of before it was stopped has no effect.
	if err := w.stands(w.r.Pool); err != nil {
		return err
	}
	f, err := w.attachment(int64(args.File))
	if errors.Is(err, files.ErrNone) {
		return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) {
			return w.voice.File("file_unknown", f), false, nil
		})
	}
	if err != nil {
		return err
	}
	res, err := spacetools.ReadAttachment(w.ctx, w.r.Files, f, args.Start, args.Lines, w.in != nil)
	if err != nil {
		return err
	}
	if w.in != nil {
		w.in.reads()
	}
	return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) {
		return w.voice.Space(res), !res.Refused, nil
	})
}

// attachment is a file by its number that the agent may have where it is: outside, what was
// sent in this conversation alone.
func (w *wake) attachment(number int64) (events.File, error) {
	if w.outside() {
		return w.r.Files.In(w.ctx, w.r.Pool, w.agent.Conversation, w.agent.ID, number)
	}
	return w.r.Files.For(w.ctx, w.r.Pool, w.agent.ID, number)
}
