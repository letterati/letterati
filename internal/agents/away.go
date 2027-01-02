package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/reminders"
	"github.com/letterati/letterati/internal/rooms"
)

// The user can pause an agent. It is dormant until it goes on: what it was doing
// ends where it is, nothing wakes it, and no model is asked for it. All that comes
// for it is written down as ever and waits, as it does while no core runs.
//
// And the user can say goodbye to one, which nobody can delete: what they lived
// through together has happened. It wakes for that in its main conversation, to
// bring to an end what it has in hand and to answer, and nobody reaches it any
// more. Once it rests, the two have parted: it is dormant as well, but nothing is
// kept for it, it leaves its rooms and gives back what it shares. They can meet
// again, whenever the user wants to.
//
// That nothing wakes it is seen to in one place, where wakes begin (ListWakes),
// and that nothing it still does has an effect in another (rooms.Standing). Nobody
// but the user can do any of this. Each does nothing when it is not how the agent
// stands: a page may be behind.

// maxGoodbye is how long the words of a goodbye may be, in characters.
const maxGoodbye = 50_000

// Pause pauses an agent.
func (s *Store) Pause(ctx context.Context, agent uuid.UUID) error {
	return s.between(ctx, agent, func(tx pgx.Tx, a dbq.Agent, now time.Time) error {
		if a.DormantSince != nil || a.GoodbyeAt != nil {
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
		_, _, err := rooms.Wherever(ctx, tx, agent, false, events.KindPaused, events.Paused{Agent: agent}, now)
		return err
	})
}

// Resume has an agent that is paused go on. It wakes for that in its main
// conversation, and wherever something has waited for it.
func (s *Store) Resume(ctx context.Context, agent uuid.UUID) error {
	return s.between(ctx, agent, func(tx pgx.Tx, a dbq.Agent, now time.Time) error {
		if a.DormantSince == nil || a.GoodbyeAt != nil {
			return nil
		}
		if err := dbq.New(tx).SetDormant(ctx, dbq.SetDormantParams{PersonID: agent}); err != nil {
			return err
		}
		return rooms.Back(ctx, tx, agent, events.KindResumed, events.Resumed{Agent: agent, Since: *a.DormantSince}, now)
	})
}

// SayGoodbye has the user say goodbye to an agent, with some words or none, in a
// zone. One that is paused is not woken for it: then they have parted at once.
func (s *Store) SayGoodbye(ctx context.Context, agent uuid.UUID, text, tz string) error {
	if text = events.Clean(text); utf8.RuneCountInString(text) > maxGoodbye {
		return ErrInvalid
	}
	return s.between(ctx, agent, func(tx pgx.Tx, a dbq.Agent, now time.Time) error {
		if a.GoodbyeAt != nil {
			return nil
		}
		q := dbq.New(tx)
		if err := q.SetGoodbye(ctx, dbq.SetGoodbyeParams{PersonID: agent, At: &now}); err != nil {
			return err
		}
		if err := q.ClearProblemsOfAgent(ctx, agent); err != nil {
			return err
		}
		if err := rooms.Goodbye(ctx, tx, agent, text, events.Zone(tz), now); err != nil {
			return err
		}
		if a.DormantSince == nil {
			return nil
		}
		return part(ctx, tx, agent, now)
	})
}

// Over is why a goodbye may be over.
type Over int

const (
	// Rested means that the agent rests in its main conversation. That is the end,
	// unless it rests from something before the goodbye and has yet to read that.
	Rested Over = iota
	// Unable means that no model can be reached for it, and that this does not pass
	// by itself.
	Unable
	// Late means that it may have had its time (events.GoodbyeWithin).
	Late
)

// EndGoodbye has the user and an agent part, if it is saying goodbye and that is
// over. It is the end of the agent's wake as well, in the same transaction. It
// reports whether they have parted with it.
func (s *Store) EndGoodbye(ctx context.Context, agent uuid.UUID, why Over) (bool, error) {
	// Every wake asks this when it ends, and nearly always there is nothing to do.
	if a, err := dbq.New(s.pool).GetAgent(ctx, agent); errors.Is(err, pgx.ErrNoRows) || err == nil && a.GoodbyeAt == nil {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("whether agent %s is saying goodbye: %w", agent, err)
	}
	over := false
	err := s.between(ctx, agent, func(tx pgx.Tx, a dbq.Agent, now time.Time) error {
		if a.GoodbyeAt == nil || a.DormantSince != nil || why == Late && now.Sub(*a.GoodbyeAt) < events.GoodbyeWithin {
			return nil
		}
		if why == Rested {
			q := dbq.New(tx)
			self, err := q.MainMember(ctx, agent)
			if err != nil {
				return err
			}
			if _, err := q.GoodbyeWords(ctx, self); !errors.Is(err, pgx.ErrNoRows) {
				return err // it has yet to read it
			}
		}
		over = true
		return part(ctx, tx, agent, now)
	})
	return over && err == nil, err
}

// part is the end of a goodbye: all that becomes of the agent with it. No machine
// is asked for anything. What runs there ends as soon as the core gets to it.
func part(ctx context.Context, tx pgx.Tx, agent uuid.UUID, now time.Time) error {
	q := dbq.New(tx)
	var ended events.Ended
	self, err := q.MainMember(ctx, agent)
	if err != nil {
		return err
	}
	ended.Words, err = q.GoodbyeWords(ctx, self)
	if ended.Unaware = err == nil; err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if ended.Reminders, err = reminders.CancelAll(ctx, tx, agent, now); err != nil {
		return err
	}
	if ended.Listeners, err = q.EndListenersOf(ctx, agent); err != nil {
		return err
	}
	// Also those in the Spaces that stay its own.
	links, err := q.EndPortForwards(ctx, dbq.EndPortForwardsParams{AgentID: &agent})
	if err != nil {
		return fmt.Errorf("end the port forwards of agent %s: %w", agent, err)
	}
	for _, one := range links {
		ended.Forwards = append(ended.Forwards, one.Name)
	}
	shared, err := q.DeleteSharedGrants(ctx, agent)
	if err != nil {
		return fmt.Errorf("take back what agent %s shares: %w", agent, err)
	}
	for _, one := range shared {
		ended.Spaces = append(ended.Spaces, one.Name)
		if err := q.EndProcessesOf(ctx, dbq.EndProcessesOfParams{SpaceID: one.SpaceID, AgentID: agent}); err != nil {
			return err
		}
	}
	for _, step := range []func(context.Context, uuid.UUID) error{
		q.StopProcessesOf, q.ForgetBackgroundOf, q.ForgetProgramsOf, q.LeaveUnheard, q.DropWakesOfAgent, q.ClearProblemsOfAgent,
	} {
		if err := step(ctx, agent); err != nil {
			return err
		}
	}
	if err := rooms.Part(ctx, tx, agent, ended, now); err != nil {
		return err
	}
	return q.SetDormant(ctx, dbq.SetDormantParams{PersonID: agent, Since: &now})
}

// Meet has the user meet an agent again that they had parted from. It wakes for
// that in its main conversation, is told what came to an end when they parted, and
// begins from now: only what came every day from the start goes on.
func (s *Store) Meet(ctx context.Context, agent uuid.UUID) error {
	return s.between(ctx, agent, func(tx pgx.Tx, a dbq.Agent, now time.Time) error {
		if a.DormantSince == nil || a.GoodbyeAt == nil {
			return nil
		}
		q := dbq.New(tx)
		raw, err := q.LastParting(ctx, agent)
		if err != nil {
			return fmt.Errorf("how they parted: %w", err)
		}
		var parted events.Parted
		if err := json.Unmarshal(raw, &parted); err != nil {
			return fmt.Errorf("how they parted: %w", err)
		}
		if err := q.SetDormant(ctx, dbq.SetDormantParams{PersonID: agent}); err != nil {
			return err
		}
		if err := q.SetGoodbye(ctx, dbq.SetGoodbyeParams{PersonID: agent}); err != nil {
			return err
		}
		if err := reminders.SkipMissed(ctx, tx, agent, now); err != nil {
			return err
		}
		return rooms.Back(ctx, tx, agent, events.KindMet, events.Met{Agent: agent, Since: *a.GoodbyeAt, Ended: parted.Ended}, now)
	})
}

// between does something about the user and an agent that has woken before, which
// it is given as it stands.
func (s *Store) between(ctx context.Context, agent uuid.UUID, do func(tx pgx.Tx, a dbq.Agent, now time.Time) error) error {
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
		if err := do(tx, a, s.clock.Now()); err != nil {
			return err
		}
		// It may not hear any more, or hears again: the user speaks to somebody who
		// does.
		return rooms.Settle(ctx, tx, agent)
	})
	if errors.Is(err, ErrNobody) {
		return err
	}
	if err != nil {
		return fmt.Errorf("pause agent %s, part from it, or have it back: %w", agent, err)
	}
	s.bell.Ring()
	if s.Machines != nil {
		s.Machines.Follow(spaces)
	}
	return nil
}
