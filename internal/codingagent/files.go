package codingagent

import (
	"context"
	"errors"
	"io"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/spacetools"
)

// movesWithin is how long a file may go without moving on its way.
const movesWithin = 2 * time.Minute

var errStalled = errors.New("the file did not move any more")

// put is a file on its way to the machine of a coding agent. When done is closed,
// at says where it is, or why it is not there; again means that it has to be
// tried once more.
type put struct {
	done  chan struct{}
	at    prompt.Put
	again bool
}

// filesOf are those of a message that are brought to the machine: a sticker is told of in
// words, since a coding agent has no use for its file, and what an agent said aloud is there
// in words too.
func filesOf(e events.Event) ([]events.File, error) {
	var m events.Message
	if e.Kind != events.KindMessage {
		return nil, nil
	}
	err := e.Decode(&m)
	return slices.DeleteFunc(m.Files, func(f events.File) bool { return f.Sticker != nil || f.Voice == events.VoiceSaid }), err
}

// brought is as much of the inbox as the machine has all files of. The next one
// is on its way then, and rings when it is there. Nothing waits for that: there may
// be a gigabyte of it, and meanwhile the program goes on and the user may stop it.
// A core that is killed finds what is there already.
func (w *worker) brought(ctx context.Context, in uuid.UUID, inbox []dbq.CodingInboxRow) ([]dbq.CodingInboxRow, error) {
	for i, m := range inbox {
		list, err := filesOf(events.FromRow(m.Event, m.Author))
		if err != nil {
			return nil, err
		}
		for _, f := range list {
			p := w.puts[f.ID]
			if p == nil {
				p = &put{done: make(chan struct{})}
				if w.puts == nil {
					w.puts = map[uuid.UUID]*put{}
				}
				w.puts[f.ID] = p
				w.moving.Go(func() {
					p.at, p.again = w.bring(ctx, in, f)
					close(p.done)
					w.Bell.Ring()
				})
			}
			select {
			case <-p.done:
				if !p.again {
					continue
				}
				delete(w.puts, f.ID)
			default:
			}
			return inbox[:i], nil
		}
	}
	return inbox, nil
}

// bring puts a file where nobody but the user of the machine can look, outside of
// any project. It tells of the file by its path, which goes by nothing but the
// message, so that an input that is given again is the same.
func (w *worker) bring(ctx context.Context, in uuid.UUID, f events.File) (at prompt.Put, again bool) {
	path, err := w.as.ForCodingAgent(in, w.id.String(), rooms.Short(f.ID), f.Name)
	if err == nil {
		err = w.bringTo(ctx, in, path, f)
	}
	bad, refused := errors.AsType[*space.InvalidError](err)
	switch {
	case err == nil:
		return prompt.Put{Path: path}, false
	case errors.Is(err, space.ErrNotConnected), errors.Is(err, space.ErrExclusive), errors.Is(err, space.ErrNotFound), ctx.Err() != nil:
		return prompt.Put{}, true
	case refused:
		return prompt.Put{Reason: bad.Reason}, false
	}
	w.Log.Error("a file for a coding agent cannot be put on its machine", "coding_agent", w.id, "file", f.ID, "err", err)
	return prompt.Put{}, false
}

func (w *worker) bringTo(ctx context.Context, in uuid.UUID, path string, f events.File) error {
	if there, err := w.stat(ctx, in, path); err == nil && !there.Dir && there.Size == f.Size {
		return nil
	}
	ctx, through, stop := space.Moving(ctx, movesWithin, errStalled)
	defer stop()
	body, err := w.Files.Open(ctx, f.ID)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	_, err = w.as.WriteFile(ctx, in, path, through(body), 0o600, false)
	return err
}

// sent are the files of a message as the coding agent is told of them: where
// they are, for those that were brought to it.
func (w *worker) sent(list []events.File) []prompt.Sent {
	list = slices.DeleteFunc(slices.Clone(list), func(f events.File) bool { return f.Voice == events.VoiceSaid })
	out := make([]prompt.Sent, len(list))
	for i, f := range list {
		out[i].File = f
		if p := w.puts[f.ID]; p != nil {
			select {
			case <-p.done:
				out[i].Put = &p.at
			default:
			}
		}
	}
	return out
}

// pictures are the paths of those that its model can be shown.
func pictures(sent []prompt.Sent) []string {
	var out []string
	for _, s := range sent {
		if s.Copy != "" && s.Put != nil && s.Path != "" {
			out = append(out, s.Path)
		}
	}
	return out
}

// fetch keeps the files that a coding agent sends along with a message, before
// that is said. When one of them cannot be had, it says why, and nothing is to be
// said. A coding agent is to get at no more than its project this way, whatever
// the user of its machine may read.
func (h *Host) fetch(ctx context.Context, c space.Call, id string, paths []string) (ids []uuid.UUID, why string, err error) {
	var row dbq.GetCodingAgentRow
	said := false
	err = db.InTx(ctx, h.Pool, func(tx pgx.Tx) (err error) {
		if row, err = caller(ctx, dbq.New(tx), c); err != nil || row.MemberID == uuid.Nil {
			return err
		}
		said, err = rooms.CodingCall{Coding: row.CodingAgent.ID, ID: id}.Known(ctx, tx)
		return err
	})
	if err != nil || row.MemberID == uuid.Nil || said {
		return nil, "", err // call says what becomes of it
	}
	v := prompt.Voice{Language: row.CodingAgent.Language}
	unsent := func(res spacetools.Result) string { return v.Say("say_unsent") + " " + v.Space(res) }
	if len(paths) > events.MaxFiles {
		return nil, unsent(spacetools.Result{Say: "files_many"}), nil
	}
	for _, path := range paths {
		f, res, err := h.fetchOne(ctx, row.CodingAgent, c.Space, path)
		if err != nil {
			return nil, "", err
		}
		if res.Refused {
			return nil, unsent(res), nil
		}
		ids = append(ids, f.ID)
	}
	return ids, "", nil
}

func (h *Host) fetchOne(ctx context.Context, c dbq.CodingAgent, in uuid.UUID, path string) (events.File, spacetools.Result, error) {
	ctx, through, stop := space.Moving(ctx, movesWithin, errStalled)
	defer stop()
	return spacetools.Fetch(ctx, h.Files, path, func(ctx context.Context) (space.File, io.ReadCloser, error) {
		return h.Spaces.ForCoding(c.ID).OpenInProject(ctx, in, c.Directory, path)
	}, through)
}
