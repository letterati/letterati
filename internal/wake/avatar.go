package wake

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

// Whose avatar a program wants.
const (
	avatarOwn   = "you"
	avatarUsers = "user"
)

// changeAvatar gives the agent another avatar, made of a picture of its own or one that it had
// before, or says which it has had.
func (w *wake) changeAvatar(step int64, i int, c llm.ToolCall) error {
	var args struct {
		Path string `json:"path"`
		// Restore is the version to go back to, and 0 to see which there are.
		Restore *int `json:"restore"`
	}
	refused := ""
	switch {
	case json.Unmarshal(c.Args, &args) != nil:
		refused = w.voice.Say("bad_arguments")
	case args.Path == "" && args.Restore == nil:
		refused = w.voice.Say("avatar_nothing")
	case args.Path != "" && args.Restore != nil:
		refused = w.voice.Say("avatar_both")
	}
	if refused == "" && args.Restore != nil && *args.Restore == 0 {
		all, err := w.r.Agents.Avatars(w.ctx, w.agent.ID)
		if err != nil {
			return err
		}
		told := make([]prompt.Version, len(all))
		for i, a := range all {
			told[i] = w.avatar(a)
		}
		return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return w.voice.Avatars(told), true, nil })
	}
	var file *uuid.UUID
	version := 0
	if refused == "" && args.Restore != nil {
		version = *args.Restore
	} else if refused == "" {
		// What it thought of before it was stopped has no effect.
		if err := w.stands(w.r.Pool); err != nil {
			return err
		}
		made, no, err := w.avatarOf(w.spaceCall(step, i, c), args.Path)
		w.goesTo("")
		if err != nil {
			return err
		}
		if no != nil {
			refused = w.voice.Space(*no)
		}
		file = &made
	}
	return w.answer(c, func(tx pgx.Tx, _ *timeline.Writer) (string, bool, error) {
		if refused != "" {
			return refused, false, nil
		}
		a, err := agents.ChangeAvatar(w.ctx, tx, w.agent.ID, file, version, w.r.Clock.Now())
		if errors.Is(err, agents.ErrNoAvatar) {
			return w.voice.NoAvatar(version), false, nil
		}
		return w.voice.AvatarChanged(w.avatar(a)), true, err
	})
}

// avatar is one version of an avatar as the agent is told of it.
func (w *wake) avatar(a agents.Avatar) prompt.Version {
	return prompt.Version{Number: a.Version, When: w.voice.Time(a.At, w.zone), BySelf: a.BySelf, Restored: a.RestoredFrom}
}

// avatarOf makes an avatar of a picture. What the file is called does not count, only what is
// in it. no says why none can be made of it.
func (w *wake) avatarOf(c spacetools.Call, at string) (id uuid.UUID, no *spacetools.Result, err error) {
	taken, res, err := w.r.Spaces.Take(w.ctx, c, at, "path", files.MaxAvatar)
	if err != nil {
		return id, nil, err
	}
	if res.Refused {
		return id, &res, nil
	}
	made, err := w.r.Files.Avatar(w.ctx, taken.ID)
	if err == nil {
		return made.ID, nil, nil
	}
	if w.ctx.Err() != nil {
		return id, nil, w.ctx.Err()
	}
	res.Refused = true
	switch {
	case errors.Is(err, files.ErrKind):
		res.Say = "avatar_kind"
	case errors.Is(err, files.ErrShut):
		res.Say = "file_picture_shut"
	case errors.Is(err, files.ErrStorage), errors.Is(err, files.ErrNone): // or somebody took it out of there
		w.r.Log.Error("the file storage does not work", "err", err)
		res.Say = "file_storage"
	default:
		return id, nil, fmt.Errorf("make an avatar: %w", err)
	}
	return id, &res, nil
}

// saveAvatar puts an avatar into a file of a Space or the Drive, over nothing. Of the user's
// there is only the one that they have: what they took down is not for the agent to dig up.
func (w *wake) saveAvatar(step int64, i int, c llm.ToolCall) error {
	// What it thought of before it was stopped has no effect.
	if err := w.stands(w.r.Pool); err != nil {
		return err
	}
	var args struct {
		Whose   string `json:"whose"`
		Version int    `json:"version"`
		Path    string `json:"path"`
	}
	refuse := func(text string) error {
		return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return text, false, nil })
	}
	if json.Unmarshal(c.Args, &args) != nil {
		return refuse(w.voice.Say("bad_arguments"))
	}
	whose, stem := w.agent.ID, ""
	if args.Whose == avatarUsers {
		if args.Version != 0 {
			return refuse(w.voice.Say("avatar_of_user"))
		}
		whose, stem = agents.TheUser, "user"
	}
	all, err := w.r.Agents.Avatars(w.ctx, whose)
	if err != nil {
		return err
	}
	var one agents.Avatar
	for _, a := range all {
		if args.Version == 0 || a.Version == args.Version {
			one = a // the newest comes first
			break
		}
	}
	if one.File == nil {
		return refuse(w.voice.NoAvatar(args.Version))
	}
	if stem == "" {
		stem = fmt.Sprintf("avatar-%d", one.Version)
	}
	res, err := w.putAvatar(w.spaceCall(step, i, c), *one.File, stem, args.Path)
	w.goesTo("")
	if err != nil {
		return err
	}
	return w.answer(c, func(tx pgx.Tx, t *timeline.Writer) (string, bool, error) {
		res, err := w.r.Spaces.Settle(w.ctx, tx, res)
		if err != nil {
			return "", false, err
		}
		return w.voice.Space(res), !res.Refused, w.sawFiles(t, step, res.Seen)
	})
}

func (w *wake) putAvatar(c spacetools.Call, file uuid.UUID, stem, at string) (spacetools.Result, error) {
	spot, no, err := w.r.Spaces.Spot(w.ctx, c, at, "path")
	if err != nil || no.Refused {
		return no, err
	}
	from, err := w.r.Files.Open(w.ctx, file)
	if err != nil {
		if w.ctx.Err() != nil {
			return no, w.ctx.Err()
		}
		w.r.Log.Error("the file storage does not work", "err", err)
		return spacetools.Result{Say: "file_storage", Refused: true}, nil
	}
	defer func() { _ = from.Close() }()
	return spot.Put(w.ctx, func(n int) string {
		if n == 1 {
			return stem + ".jpg"
		}
		return fmt.Sprintf("%s-%d.jpg", stem, n)
	}, func() io.Reader {
		// What cannot go back to its beginning fails as it is read.
		_, _ = from.Seek(0, io.SeekStart)
		return from
	})
}
