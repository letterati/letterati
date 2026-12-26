package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/daemon"
)

// Selves is what Self needs.
type Selves struct {
	Agents *agents.Store
	Spaces *space.Manager
	Files  *files.Store
	IM     *im.Service
}

// Self answers `letterati self`: the agent changes its avatar, with a picture in the
// Space that was called from, or looks at those there were. As with every subcommand,
// another agent there can say that it is this one, and so change its avatar; each change
// is a version, and none of them is ever lost.
func Self(s Selves) Handler {
	return func(ctx context.Context, by Caller, arguments json.RawMessage) (space.Answer, error) {
		var call daemon.SelfCall
		if err := json.Unmarshal(arguments, &call); err != nil {
			call.Action = "" // which is none
		}
		told := prompt.Avatars{OfUser: call.OfUser, One: prompt.AvatarVersion{Version: call.Version}, Path: call.Path}
		var err error
		done := "avatar_set"
		switch call.Action {
		case daemon.AvatarSet:
			err = s.set(ctx, by, &told)
		case daemon.AvatarRestore:
			var a agents.Avatar
			if a, err = s.Agents.RestoreAvatar(ctx, by.Agent, call.Version, true); err == nil {
				told.One = version(a)
				told.Bots, err = s.bots(ctx, by, a)
			}
		case daemon.AvatarList:
			done = "avatar_list"
			err = s.list(ctx, by, &told)
		case daemon.AvatarShow:
			done = "avatar_shown"
			err = s.show(ctx, by, &told)
		default:
			done = "avatar_what"
			err = errUsage
		}
		voice := prompt.Voice{Language: by.Language}
		if err == nil {
			return space.Answer{Text: voice.Avatar(done, told)}, nil
		}
		for why, name := range map[error]string{
			errUsage:              "avatar_what",
			agents.ErrNoAvatar:    "avatar_none",
			files.ErrKind:         "avatar_kind",
			files.ErrShut:         "avatar_shut",
			files.ErrTooBig:       "avatar_shut",
			files.ErrStorage:      "avatar_storage",
			files.ErrNone:         "avatar_storage", // somebody took it out of there
			rooms.ErrFiles:        "avatar_storage",
			space.ErrMissing:      "avatar_missing",
			space.ErrFileExists:   "avatar_there",
			space.ErrNotConnected: "avatar_away",
			space.ErrNotFound:     "avatar_no_space",
		} {
			if errors.Is(err, why) {
				return space.Answer{Text: voice.Avatar(name, told), Failed: true}, nil
			}
		}
		if said, ok := errors.AsType[*space.InvalidError](err); ok {
			told.Reason = said.Reason
			return space.Answer{Text: voice.Avatar("avatar_unreadable", told), Failed: true}, nil
		}
		return space.Answer{}, fmt.Errorf("letterati self %s: %w", call.Action, err)
	}
}

var errUsage = errors.New("no such use")

func version(a agents.Avatar) prompt.AvatarVersion {
	return prompt.AvatarVersion{Version: a.Version, From: a.RestoredFrom, BySelf: a.BySelf}
}

// set makes an avatar of a picture in the Space. What the file is said to be there does
// not count, only what is in it.
func (s Selves) set(ctx context.Context, by Caller, told *prompt.Avatars) error {
	at, from, err := s.Spaces.As(by.Agent).OpenFile(ctx, by.Space, told.Path, 0, files.MaxAvatar+1)
	if err != nil {
		return err
	}
	defer func() { _ = from.Close() }()
	if at.Size > files.MaxAvatar {
		return files.ErrShut
	}
	sent, err := s.Files.Take(ctx, "avatar", -1, io.LimitReader(from, files.MaxAvatar+1))
	if err != nil {
		return err
	}
	made, err := s.Files.Avatar(ctx, sent.ID)
	if err != nil {
		return err
	}
	a, err := s.Agents.SetAvatar(ctx, by.Agent, &made.ID, true)
	if err != nil {
		return err
	}
	told.One = version(a)
	told.Bots, err = s.bots(ctx, by, a)
	return err
}

func (s Selves) list(ctx context.Context, by Caller, told *prompt.Avatars) error {
	all, err := s.Agents.Avatars(ctx, by.Agent)
	if err != nil || len(all) == 0 {
		return err
	}
	for _, a := range all {
		told.All = append(told.All, version(a))
	}
	told.Bots, err = s.bots(ctx, by, all[0])
	return err
}

// bots says how far the agent's accounts on messaging platforms are with an avatar.
func (s Selves) bots(ctx context.Context, by Caller, now agents.Avatar) ([]prompt.AvatarBot, error) {
	on, err := s.IM.Of(ctx, by.Agent)
	if err != nil {
		return nil, err
	}
	var bots []prompt.AvatarBot
	for _, p := range on {
		if a := p.Account; a != nil {
			bots = append(bots, prompt.AvatarBot{
				Platform: p.Name, Has: now.File != nil && a.AvatarGiven == *now.File, Refused: a.AvatarBehind, Detail: a.AvatarDetail,
				Reviewed: p.Name == "Feishu",
			})
		}
	}
	return bots, nil
}

// show puts an avatar into a file in the Space, which must not be there yet.
func (s Selves) show(ctx context.Context, by Caller, told *prompt.Avatars) error {
	whose := by.Agent
	if told.OfUser {
		whose = agents.TheUser
	}
	all, err := s.Agents.Avatars(ctx, whose)
	if err != nil {
		return err
	}
	var one agents.Avatar
	for _, a := range all {
		if told.One.Version == 0 || a.Version == told.One.Version {
			one = a // the newest comes first
			break
		}
	}
	if one.File == nil {
		return agents.ErrNoAvatar
	}
	if strings.HasSuffix(told.Path, "/") {
		name := "user.jpg"
		if !told.OfUser {
			name = fmt.Sprintf("avatar-%d.jpg", one.Version)
		}
		told.Path += name
	}
	from, err := s.Files.Open(ctx, *one.File)
	if err != nil {
		return err
	}
	defer func() { _ = from.Close() }()
	_, err = s.Spaces.As(by.Agent).WriteFile(ctx, by.Space, told.Path, from, 0, true)
	return err
}
