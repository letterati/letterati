package agents

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
)

// ErrZone means that there is no time zone of that name.
var ErrZone = errors.New("no such time zone")

// Profile is what the user says of themselves. It is one for all agents: they read it, and
// only the user changes it.
type Profile struct {
	// Name may be empty.
	Name string
	// TimeZone is the IANA name of the zone they live in; empty until they say it.
	TimeZone string
}

// Profile returns what the user says of themselves.
func (s *Store) Profile(ctx context.Context) (Profile, error) { return profile(ctx, s.pool) }

func profile(ctx context.Context, db dbq.DBTX) (Profile, error) {
	r, err := dbq.New(db).GetProfile(ctx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, fmt.Errorf("read the user's profile: %w", err)
	}
	return Profile{Name: r.Name, TimeZone: r.HomeTimeZone}, nil
}

// ChangeProfile changes what the user says of themselves; nil stays. Every agent that is
// awake is told, and none wakes for it. A zone cannot be taken back, only be another one.
func (s *Store) ChangeProfile(ctx context.Context, name, zone *string) error {
	if name != nil {
		clean := events.Clean(*name)
		if name = &clean; !isName(clean) {
			return ErrInvalid
		}
	}
	if zone != nil {
		// These two are the machine's, and nobody's home.
		if _, err := time.LoadLocation(*zone); err != nil || *zone == "" || *zone == time.Local.String() {
			return ErrZone
		}
	}
	now := s.clock.Now()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		// There is no user before the first letter.
		if _, err := q.PutUser(ctx, dbq.PutUserParams{ID: uuid.New(), Now: now}); err != nil {
			return err
		}
		to, err := profile(ctx, tx)
		if err != nil {
			return err
		}
		var told events.Profile
		if name != nil && *name != to.Name {
			told.Name, to.Name = &events.Edit{Was: to.Name, Now: *name}, *name
		}
		if zone != nil && *zone != to.TimeZone {
			told.TimeZone, to.TimeZone = &events.Edit{Was: to.TimeZone, Now: *zone}, *zone
		}
		if told == (events.Profile{}) {
			return nil
		}
		if err := q.PutProfile(ctx, dbq.PutProfileParams{Name: to.Name, HomeTimeZone: to.TimeZone}); err != nil {
			return err
		}
		all, err := list(ctx, tx)
		if err != nil {
			return err
		}
		change := uuid.NewString()
		for _, a := range all {
			if !a.Awake {
				continue // it reads of it when it does
			}
			if err := rooms.ToldOfUser(ctx, tx, a.ID, change, told, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("change the user's profile: %w", err)
	}
	s.bell.Ring()
	return nil
}
