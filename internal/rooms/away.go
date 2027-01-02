package rooms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
)

// AwayFor is how long something waits for the user before an agent is told. Whoever is
// away only for a moment sees it by themselves.
const AwayFor = 2 * time.Minute

// waitsForUser writes down that something in a room waits for the user from now on.
// request is what a coding agent asks them to approve, and secret what to enter; both are nil
// for the end of a turn.
func waitsForUser(ctx context.Context, tx pgx.Tx, room uuid.UUID, request, secret *uuid.UUID, w events.Waits, now time.Time) error {
	body, err := json.Marshal(w)
	if err != nil {
		return err
	}
	if err := dbq.New(tx).AddWaitForUser(ctx, dbq.AddWaitForUserParams{ConversationID: room, RequestID: request, SecretID: secret, Body: body, Since: now}); err != nil {
		return fmt.Errorf("something waits for the user in %s: %w", room, err)
	}
	return nil
}

// Asks writes down that a coding agent asks the user to approve something: request is the
// id of that.
func Asks(ctx context.Context, tx pgx.Tx, room, request uuid.UUID, w events.Waits, now time.Time) error {
	return waitsForUser(ctx, tx, room, &request, nil, w, now)
}

// WaitForUser is something that waits for the user.
type WaitForUser = dbq.WaitsForUserRow

// WaitsForUser returns what waits for the user, the first first.
func WaitsForUser(ctx context.Context, q dbq.DBTX) ([]WaitForUser, error) {
	return dbq.New(q).WaitsForUser(ctx)
}

// TellAway takes some of what waits for the user, by their ids, and tells the agents that
// are to tell them: each once, of all that is for it. What the user was at a page for, as
// seen says, is dropped, and so is what no agent is there for.
func TellAway(ctx context.Context, tx pgx.Tx, ids []int64, seen func(since time.Time) bool, now time.Time) error {
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return err
	}
	rows, err := q.TakeWaitsForUser(ctx, ids)
	if err != nil {
		return fmt.Errorf("take what waits for the user: %w", err)
	}
	type telling struct {
		agent uuid.UUID
		first int64
		events.Away
	}
	var all []telling
	for _, r := range rows {
		if seen(r.Since) {
			continue
		}
		p, err := enter(ctx, tx, r.ConversationID)
		if err != nil {
			return err
		}
		agent, err := p.teller(ctx, tx)
		if err != nil {
			return err
		}
		if agent == uuid.Nil {
			continue
		}
		var w events.Waits
		if err := json.Unmarshal(r.Body, &w); err != nil {
			return fmt.Errorf("read what waits for the user in %s: %w", p.ID, err)
		}
		w.Room, w.Topic, w.Since = p.ID, p.Topic, r.Since
		i := slices.IndexFunc(all, func(t telling) bool { return t.agent == agent })
		if i < 0 {
			i, all = len(all), append(all, telling{agent: agent, first: r.ID})
		}
		all[i].Waits = append(all[i].Waits, w)
	}
	for _, t := range all {
		member, err := q.MainMember(ctx, t.agent)
		if err != nil {
			return fmt.Errorf("the main conversation of agent %s: %w", t.agent, err)
		}
		if err := alone(ctx, tx, member, events.OnAway, now, func(uuid.UUID, string) events.New {
			return events.New{RequestID: fmt.Sprintf("away:%d", t.first), Kind: events.KindAway, Payload: t.Away, At: now}
		}); err != nil {
			return err
		}
	}
	return nil
}

// teller is the agent that tells the user what waits for them in a room with a coding
// agent, where there is one agent at most: that one, or, where there is none, one of those
// that may see such rooms. It is Nil when there is nobody.
func (p place) teller(ctx context.Context, tx pgx.Tx) (uuid.UUID, error) {
	if i := slices.IndexFunc(p.members, func(m dbq.MembersOfRow) bool { return m.Present && m.Kind == kindAgent }); i >= 0 {
		if !p.members[i].Awake {
			return uuid.Nil, nil // it is saying goodbye
		}
		return p.members[i].Who, nil
	}
	agent, err := dbq.New(tx).TellsOfAgentless(ctx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, fmt.Errorf("who tells of the rooms without an agent: %w", err)
	}
	return agent, nil
}
