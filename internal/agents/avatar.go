package agents

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
)

// ErrNoAvatar means that there is no such version of an avatar, or that it has no
// picture.
var ErrNoAvatar = errors.New("there is no such avatar")

// TheUser stands for the user where an avatar may be an agent's or theirs.
var TheUser = uuid.Nil

// Avatar is one version of the picture that stands for somebody.
type Avatar struct {
	Version int
	// File is nil when they had none from then on.
	File *uuid.UUID
	// BySelf says that an agent changed it itself, and not the user.
	BySelf bool
	// RestoredFrom is the version that it brought back; 0 when it was a new one.
	RestoredFrom int
	At           time.Time
}

// Avatars returns all avatars that an agent or TheUser has had, the newest first,
// which is the one in use. An agent that does not exist has none.
func (s *Store) Avatars(ctx context.Context, whose uuid.UUID) ([]Avatar, error) {
	q := dbq.New(s.pool)
	if whose == TheUser {
		var err error
		if whose, err = q.UserID(ctx); errors.Is(err, pgx.ErrNoRows) {
			return nil, nil // nobody has written to an agent yet
		} else if err != nil {
			return nil, fmt.Errorf("who the user is: %w", err)
		}
	}
	rows, err := q.Avatars(ctx, whose)
	if err != nil {
		return nil, fmt.Errorf("read the avatars of %s: %w", whose, err)
	}
	out := make([]Avatar, len(rows))
	for i, r := range rows {
		out[i] = avatar(r)
	}
	return out, nil
}

func avatar(r dbq.Avatar) Avatar {
	a := Avatar{Version: int(r.Version), File: r.FileID, BySelf: r.BySelf, At: r.CreatedAt}
	if r.RestoredFrom != nil {
		a.RestoredFrom = int(*r.RestoredFrom)
	}
	return a
}

// SetAvatar gives an agent or TheUser another avatar: a file that files.Store.Avatar
// has made and nothing else has. Without one the user has none from then on; an agent
// always keeps one. What the user changes the agents are told, of their own only the one
// it is, with the picture; nobody wakes for it.
func (s *Store) SetAvatar(ctx context.Context, whose uuid.UUID, file *uuid.UUID) (Avatar, error) {
	if file == nil && whose != TheUser {
		return Avatar{}, ErrInvalid
	}
	return s.addAvatar(ctx, whose, another(ctx, file))
}

// RestoreAvatar brings back an avatar that an agent or TheUser had in some version.
// That is a change like any other.
func (s *Store) RestoreAvatar(ctx context.Context, whose uuid.UUID, version int) (Avatar, error) {
	return s.addAvatar(ctx, whose, earlier(version))
}

// ChangeAvatar is SetAvatar for an agent that gives itself a file, or RestoreAvatar where it
// gives a version, as part of what else the transaction writes down.
func ChangeAvatar(ctx context.Context, tx pgx.Tx, agent uuid.UUID, file *uuid.UUID, version int, now time.Time) (Avatar, error) {
	next := earlier(version)
	if file != nil {
		next = another(ctx, file)
	}
	return addAvatar(ctx, tx, agent, true, now, next)
}

// nextAvatar is what comes after those that somebody had.
type nextAvatar func(q *dbq.Queries, have []dbq.Avatar) (Avatar, error)

func another(ctx context.Context, file *uuid.UUID) nextAvatar {
	return func(q *dbq.Queries, _ []dbq.Avatar) (Avatar, error) {
		if file == nil {
			return Avatar{}, nil
		}
		n, err := q.KeepFiles(ctx, dbq.KeepFilesParams{Ids: []uuid.UUID{*file}})
		if err == nil && n == 0 {
			err = rooms.ErrFiles // it was cleared away
		}
		return Avatar{File: file}, err
	}
}

func earlier(version int) nextAvatar {
	return func(_ *dbq.Queries, have []dbq.Avatar) (Avatar, error) {
		i := slices.IndexFunc(have, func(a dbq.Avatar) bool { return int(a.Version) == version && a.FileID != nil })
		if i < 0 {
			return Avatar{}, ErrNoAvatar
		}
		return Avatar{File: have[i].FileID, RestoredFrom: version}, nil
	}
}

// addAvatar is what the user does.
func (s *Store) addAvatar(ctx context.Context, whose uuid.UUID, next nextAvatar) (Avatar, error) {
	var a Avatar
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		a, err = addAvatar(ctx, tx, whose, false, s.clock.Now(), next)
		return err
	})
	if err == nil {
		s.bell.Ring()
	}
	return a, err
}

func addAvatar(ctx context.Context, tx pgx.Tx, whose uuid.UUID, bySelf bool, now time.Time, next nextAvatar) (Avatar, error) {
	var a Avatar
	err := func() error {
		q, theUsers, tell := dbq.New(tx), whose == TheUser, []uuid.UUID{whose}
		// The agent comes before the installation, as when it does something itself.
		if !theUsers {
			if err := q.LockAgent(ctx, whose); err != nil {
				return err
			}
		}
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		all, err := list(ctx, tx)
		if err != nil {
			return err
		}
		all = slices.DeleteFunc(all, func(a Agent) bool { return !a.Awake })
		if theUsers {
			if whose, err = q.PutUser(ctx, dbq.PutUserParams{ID: uuid.New(), Now: now}); err != nil {
				return err
			}
			tell = nil
			for _, one := range all {
				tell = append(tell, one.ID)
			}
		} else if !slices.ContainsFunc(all, func(a Agent) bool { return a.ID == whose }) {
			return ErrNobody // until it wakes, its letter can be written again
		}
		have, err := q.Avatars(ctx, whose)
		if err != nil {
			return err
		}
		if a, err = next(q, have); err != nil {
			return err
		}
		a.Version, a.BySelf, a.At = 1, bySelf, now
		if len(have) > 0 {
			a.Version = int(have[0].Version) + 1
		}
		n := dbq.AddAvatarParams{PersonID: whose, Version: int32(a.Version), FileID: a.File, BySelf: bySelf, Now: now} //nolint:gosec // counted in 32 bits
		if a.RestoredFrom > 0 {
			from := int32(a.RestoredFrom) //nolint:gosec // one of those there
			n.RestoredFrom = &from
		}
		if err := q.AddAvatar(ctx, n); err != nil || bySelf {
			return err
		}
		told := events.Avatar{OfUser: theUsers, Version: a.Version, RestoredFrom: a.RestoredFrom}
		if a.File != nil {
			f, err := q.GetFile(ctx, *a.File)
			if err != nil {
				return err
			}
			shown := events.FileOf(f)
			told.File = &shown
		}
		for _, agent := range tell {
			if err := rooms.AvatarChanged(ctx, tx, agent, fmt.Sprintf("%s:%d", whose, a.Version), told, now); err != nil {
				return err
			}
		}
		return nil
	}()
	if errors.Is(err, ErrNobody) || errors.Is(err, ErrNoAvatar) || errors.Is(err, rooms.ErrFiles) {
		return Avatar{}, err
	}
	if err != nil {
		return Avatar{}, fmt.Errorf("change an avatar: %w", err)
	}
	return a, nil
}
