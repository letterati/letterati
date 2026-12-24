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

// The user and an agent can part for a time. It is dormant until they meet again:
// what it was doing ends where it is, nothing wakes it, and no model is asked for
// it. All that comes for it is written down as ever and waits, as it does while no
// core runs. Nothing else of it changes, and nobody but the user can do either.
//
// That nothing wakes it is seen to in one place, where wakes begin (ListWakes),
// and that nothing it still does has an effect in another (rooms.Standing).

// Part parts the user from an agent for a time. When they have parted already it
// changes nothing.
func (s *Store) Part(ctx context.Context, agent uuid.UUID) error {
	return s.between(ctx, agent, func(tx pgx.Tx, since *time.Time, now time.Time) error {
		if since != nil {
			return nil
		}
		q := dbq.New(tx)
		if err := q.SetDormant(ctx, dbq.SetDormantParams{PersonID: agent, Since: &now}); err != nil {
			return err
		}
		// What was in its way may be gone when it is back: then it tries at once.
		if err := q.HurryWakesOf(ctx, dbq.HurryWakesOfParams{PersonID: agent, Now: now}); err != nil {
			return err
		}
		if err := q.ClearProblemsOfAgent(ctx, agent); err != nil {
			return err
		}
		if err := q.StopProcessesOf(ctx, agent); err != nil {
			return err
		}
		_, _, err := rooms.Wherever(ctx, tx, agent, false, events.KindParted, events.Parted{Agent: agent}, now)
		return err
	})
}

// Meet has the user meet an agent again, which wakes for that in its main
// conversation, and wherever something has waited for it.
func (s *Store) Meet(ctx context.Context, agent uuid.UUID) error {
	return s.between(ctx, agent, func(tx pgx.Tx, since *time.Time, now time.Time) error {
		if since == nil {
			return nil
		}
		if err := dbq.New(tx).SetDormant(ctx, dbq.SetDormantParams{PersonID: agent}); err != nil {
			return err
		}
		return rooms.Met(ctx, tx, events.Met{Agent: agent, Since: *since}, now)
	})
}

// between does something about the user and an agent that has woken before. since
// is when they have parted, if they have.
func (s *Store) between(ctx context.Context, agent uuid.UUID, do func(tx pgx.Tx, since *time.Time, now time.Time) error) error {
	var spaces []dbq.ListSpacesOfRow
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// The agent comes before the installation, as when it does something
		// itself. No command of it is written down meanwhile either.
		if err := q.LockAgent(ctx, agent); err != nil {
			return err
		}
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		a, err := q.GetAgent(ctx, agent)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && a.AwakeAt == nil {
			return ErrNobody
		}
		if err != nil {
			return err
		}
		if spaces, err = q.ListSpacesOf(ctx, agent); err != nil {
			return err
		}
		return do(tx, a.DormantSince, s.clock.Now())
	})
	if errors.Is(err, ErrNobody) {
		return err
	}
	if err != nil {
		return fmt.Errorf("part from agent %s, or meet it again: %w", agent, err)
	}
	s.bell.Ring()
	if s.Machines != nil {
		s.Machines.Follow(spaces)
	}
	return nil
}
