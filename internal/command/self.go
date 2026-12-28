package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/daemon"
	"github.com/letterati/letterati/internal/timeline"
)

// Selves is what Self needs.
type Selves struct {
	Pool   *pgxpool.Pool
	Agents *agents.Store
	Spaces *space.Manager
	Files  *files.Store
	IM     *im.Service
}

// Self answers `letterati self`: the agent looks up how it stands, changes its avatar, with
// a picture in the Space that was called from, or looks at those there were. As with every
// subcommand, another agent there can say that it is this one, and so change its avatar;
// each change is a version, and none of them is ever lost. For the same reason the words on
// who it is are not told here: the agent has them before it anyway.
func Self(s Selves) Handler {
	return func(ctx context.Context, by Caller, arguments json.RawMessage) (space.Answer, error) {
		var call daemon.SelfCall
		if err := json.Unmarshal(arguments, &call); err != nil {
			call.Action = "" // which is none
		}
		if call.Action == daemon.SelfShow {
			text, err := s.profile(ctx, by)
			if err != nil {
				return space.Answer{}, fmt.Errorf("letterati self: %w", err)
			}
			return space.Answer{Text: text}, nil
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

// profile is what the agent can look up about itself.
func (s Selves) profile(ctx context.Context, by Caller) (string, error) {
	a, err := s.Agents.OfMember(ctx, by.Member)
	if err != nil {
		return "", err
	}
	versions, err := s.Agents.Versions(ctx, by.Agent)
	if err != nil {
		return "", err
	}
	avatars, err := s.Agents.Avatars(ctx, by.Agent)
	if err != nil {
		return "", err
	}
	on, err := s.IM.Of(ctx, by.Agent)
	if err != nil {
		return "", err
	}
	zone, err := dbq.New(s.Pool).UserZone(ctx)
	if err != nil {
		return "", fmt.Errorf("read the user's time zone: %w", err)
	}
	voice, now := prompt.Voice{Language: by.Language, Name: a.Name}, versions[0] // the first letter brought one
	out := prompt.Self{
		Handle: a.Handle, Calls: a.Calls(), Unsaid: a.UserName == "", Hue: a.Hue,
		Version: prompt.Version{Number: now.Version, When: voice.Time(now.At, zone), BySelf: now.BySelf, Restored: now.Restored},
	}
	if out.Runs, out.Instead, err = s.model(ctx, by); err != nil {
		return "", fmt.Errorf("the model of agent %s: %w", by.Agent, err)
	}
	if len(avatars) > 0 && avatars[0].File != nil {
		out.Avatar = version(avatars[0])
	}
	for _, p := range on {
		if p.Account == nil {
			continue
		}
		bot := prompt.SelfBot{Called: p.Account.Bot(), Name: prompt.AvatarBot{
			Platform: p.Name, Has: p.Account.Name == a.Name, Refused: p.Account.Misnamed, Detail: p.Account.NameDetail,
		}, Reviewed: reviewed(p)}
		if out.Avatar.Version > 0 {
			has := avatarOn(p, avatars[0])
			has.Reviewed = false // which is said of both together
			bot.Avatar = &has
		}
		out.Bots = append(out.Bots, bot)
	}
	return voice.Self(out), nil
}

// model is what the agent runs on where it called from: the model of its newest step there,
// which is the one that runs this command when the agent does so itself. Where it has not
// thought yet, it is that of its main conversation. When another model answers for the one
// it was to be, instead is that one.
func (s Selves) model(ctx context.Context, by Caller) (runs, instead prompt.SelfModel, err error) {
	q := dbq.New(s.Pool)
	body, err := q.LatestStepOf(ctx, by.started)
	if errors.Is(err, pgx.ErrNoRows) {
		var main uuid.UUID
		if main, err = q.MainMember(ctx, by.Agent); err == nil {
			body, err = q.LatestStepOf(ctx, main)
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return runs, instead, nil
	}
	var step timeline.Step
	if err == nil {
		err = json.Unmarshal(body, &step)
	}
	if err != nil {
		return runs, instead, err
	}
	runs = prompt.SelfModel{Model: step.Model, Provider: step.Provider}
	if step.For != nil {
		instead = prompt.SelfModel{Model: step.For.Model, Provider: step.For.Provider}
	}
	for _, m := range []*prompt.SelfModel{&runs, &instead} {
		if llm.IsCompatible(m.Provider) {
			p, err := q.GetProvider(ctx, m.Provider)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return runs, instead, err
			}
			m.Named = p.Name // nothing when it is not connected any more
		}
	}
	return runs, instead, nil
}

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
		if p.Account != nil {
			bots = append(bots, avatarOn(p, now))
		}
	}
	return bots, nil
}

// avatarOn says how far the account on one is.
func avatarOn(p im.Platform, now agents.Avatar) prompt.AvatarBot {
	a := p.Account
	return prompt.AvatarBot{
		Platform: p.Name, Has: now.File != nil && a.AvatarGiven == *now.File, Refused: a.AvatarBehind, Detail: a.AvatarDetail,
		Reviewed: reviewed(p),
	}
}

// reviewed reports whether an organisation there may have a say in what an account shows.
func reviewed(p im.Platform) bool { return p.Name == "Feishu" }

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
