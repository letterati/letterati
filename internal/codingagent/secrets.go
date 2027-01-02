package codingagent

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/secrets"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/spacetools"
)

// wanting are the arguments by which a coding agent asks the user for something that no model
// may see.
type wanting struct {
	Secrets   []secrets.Wanted `json:"secrets"`
	URL       string           `json:"url"`
	Replace   bool             `json:"replace"`
	Name      string           `json:"name"`
	Command   string           `json:"command"`
	Directory string           `json:"directory"`
}

// askForSecret has a coding agent ask the user for something, which goes into files of its
// machine or to a command there. Both may be anywhere on that, and not only in its project: the
// user sees the whole path or the whole command, and decides by entering it. That it can go
// there is found out first, without a transaction.
func (h *Host) askForSecret(ctx context.Context, c space.Call, call uuid.UUID, args wanting) (space.Answer, error) {
	var row dbq.GetCodingAgentRow
	holds := func(tx pgx.Tx) (err error) {
		row, err = caller(ctx, dbq.New(tx), c)
		return err
	}
	if err := db.InTx(ctx, h.Pool, holds); err != nil {
		return space.Answer{}, fmt.Errorf("who asks for a secret: %w", err)
	}
	v := prompt.Voice{Language: row.CodingAgent.Language}
	no := func(text string) (space.Answer, error) { return space.Answer{Text: text, Failed: true}, nil }
	if row.MemberID == uuid.Nil {
		return no(v.Say("coding_call_shut"))
	}
	asked := secrets.Asked{Secrets: args.Secrets, URL: args.URL, Replace: args.Replace}
	if c.Tool == toolSecretInput {
		if asked = (secrets.Asked{Secrets: []secrets.Wanted{{Name: args.Name}}, URL: args.URL, Command: strings.TrimSpace(events.Clean(args.Command))}); asked.Command == "" {
			return no(v.Say("command_empty"))
		}
		if asked.Directory = under(row.CodingAgent.Directory, args.Directory); asked.Directory == "" {
			asked.Directory = row.CodingAgent.Directory
		}
	}
	for i := range asked.Secrets {
		if s := &asked.Secrets[i]; c.Tool == toolSecretFile {
			if s.Path = strings.TrimSpace(s.Path); s.Path == "" {
				return no(v.Space(spacetools.Result{Say: "file_no_path"}))
			}
			s.Path = under(row.CodingAgent.Directory, s.Path)
		}
	}
	if wrong := asked.Clean(); wrong != "" {
		return no(v.Secret(prompt.Secret{Say: wrong}))
	}
	if why, err := h.holdsSecret(ctx, v, row.CodingAgent.ID, c.Space, asked); err != nil || why != "" {
		return space.Answer{Text: why, Failed: true}, err
	}
	answer := space.Answer{Failed: true}
	err := db.InTx(ctx, h.Pool, func(tx pgx.Tx) error {
		if err := holds(tx); err != nil {
			return err
		}
		if row.MemberID == uuid.Nil {
			answer.Text = v.Say("coding_call_shut")
			return nil
		}
		in, err := dbq.New(tx).GetSpace(ctx, c.Space)
		if err != nil {
			return err
		}
		_, number, _, err := secrets.Ask(ctx, tx, secrets.Asking{
			ID: uuid.NewSHA1(row.CodingAgent.ID, []byte("secret:"+call.String())), Conversation: row.ConversationID, Member: row.MemberID, Space: c.Space, SpaceName: in.Name, Asked: asked,
		}, h.Clock.Now())
		answer = space.Answer{Text: v.Secret(prompt.Secret{Say: "coding_secret_asked", Number: number})}
		return err
	})
	if err != nil {
		return space.Answer{}, fmt.Errorf("a coding agent asks for a secret: %w", err)
	}
	if !answer.Failed {
		h.Bell.Ring()
	}
	return answer, nil
}

// under is a path as it is from a directory; empty for that itself where it is none.
func under(directory, name string) string {
	name = strings.TrimSpace(name)
	if name == "" || directory == "" || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "~") {
		return name
	}
	return path.Join(directory, name)
}

// holdsSecret says why what the user is to enter cannot go where it is to; empty when nothing
// is known against it.
func (h *Host) holdsSecret(ctx context.Context, v prompt.Voice, id, in uuid.UUID, asked secrets.Asked) (string, error) {
	as := h.Spaces.ForCoding(id)
	refused := func(say, at, reason string) (string, error) {
		return v.Space(spacetools.Result{Say: say, File: spacetools.File{Path: at}, Reason: reason}), nil
	}
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	look := func(at string, find func(context.Context, uuid.UUID, string) (space.File, error)) (space.File, bool, error) {
		f, err := find(ctx, in, at)
		if errors.Is(err, space.ErrMissing) {
			return f, false, nil
		}
		return f, err == nil, err
	}
	if asked.Command != "" {
		if asked.Directory == "" {
			return "", nil
		}
		f, there, err := look(asked.Directory, as.Stat)
		switch {
		case err != nil:
			return h.unreached(v, err)
		case !there:
			return refused("file_missing", asked.Directory, "")
		case !f.Dir:
			return refused("file_no_directory", f.Path, "")
		}
		return "", nil
	}
	for _, s := range asked.Secrets {
		f, there, err := look(s.Path, as.MayWrite)
		switch {
		case err != nil:
			return h.unreached(v, err)
		case there && f.Dir:
			return refused("file_is_directory", f.Path, "")
		case there && !asked.Replace:
			return refused("file_there", f.Path, "")
		}
	}
	return "", nil
}

// unreached is what a coding agent is told when its machine refuses something or does not
// answer.
func (h *Host) unreached(v prompt.Voice, err error) (string, error) {
	if bad, is := errors.AsType[*space.InvalidError](err); is {
		return v.Space(spacetools.Result{Say: "space_refused", Reason: bad.Reason}), nil
	}
	h.Log.Warn("look where a secret for a coding agent is to go", "err", err)
	return v.Say("interrupted"), nil
}
