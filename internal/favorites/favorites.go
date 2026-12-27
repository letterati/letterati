// Package favorites keeps what the user wants to find again: exchanges with an agent, whole
// and not single messages. Each belongs to one agent and is a stretch of its timeline, which
// internal/timeline tells apart; only where it begins is written down here.
//
// The agent is never told. Nothing here makes an event, and nothing that tells an agent
// anything asks this package.
package favorites

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/timeline"
)

// ErrNone means that no agent said such a message there, or that the user keeps no such
// exchange.
var ErrNone = errors.New("there is no such message of an agent, or the exchange is not kept")

// Store keeps them in the database.
type Store struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
}

// Set keeps the exchange that a message of an agent belongs to, or keeps it no longer, and
// returns it. Doing the same twice changes nothing.
func (s Store) Set(ctx context.Context, conversation uuid.UUID, message int64, on bool) (timeline.Exchange, error) {
	q := dbq.New(s.Pool)
	at, err := q.SaidAt(ctx, dbq.SaidAtParams{EventID: message, ConversationID: conversation})
	if errors.Is(err, pgx.ErrNoRows) {
		return timeline.Exchange{}, ErrNone
	}
	if err != nil {
		return timeline.Exchange{}, fmt.Errorf("where message %d was said: %w", message, err)
	}
	x, err := timeline.ExchangeAt(ctx, s.Pool, at.AgentID, at.Seq)
	if err != nil {
		return x, fmt.Errorf("the exchange of message %d: %w", message, err)
	}
	if on {
		err = q.KeepFavorite(ctx, dbq.KeepFavoriteParams{AgentID: x.Agent, FirstEntry: x.First, Now: s.Clock.Now()})
	} else {
		err = q.DropFavorite(ctx, dbq.DropFavoriteParams{AgentID: x.Agent, FirstEntry: x.First})
	}
	if err != nil {
		return x, fmt.Errorf("keep the exchange of message %d: %w", message, err)
	}
	return x, nil
}

// List returns those of an agent that began before one of its entries, the latest first,
// and whether there are more.
func (s Store) List(ctx context.Context, agent uuid.UUID, before int64, most int) ([]timeline.Exchange, bool, error) {
	first, err := dbq.New(s.Pool).FavoritesBefore(ctx, dbq.FavoritesBeforeParams{AgentID: agent, Before: before, Most: int32(most) + 1}) //nolint:gosec // a page
	if err != nil {
		return nil, false, fmt.Errorf("the favorites of agent %s: %w", agent, err)
	}
	more := len(first) > most
	var out []timeline.Exchange
	for _, seq := range first[:min(len(first), most)] {
		x, err := timeline.ExchangeAt(ctx, s.Pool, agent, seq)
		if err != nil {
			return nil, false, fmt.Errorf("the favorite %d of agent %s: %w", seq, agent, err)
		}
		out = append(out, x)
	}
	return out, more, nil
}

// In returns those of all agents in a conversation.
func (s Store) In(ctx context.Context, conversation uuid.UUID) ([]timeline.Exchange, error) {
	rows, err := dbq.New(s.Pool).FavoritesIn(ctx, conversation)
	if err != nil {
		return nil, fmt.Errorf("the favorites in conversation %s: %w", conversation, err)
	}
	var out []timeline.Exchange
	for _, r := range rows {
		x, err := timeline.ExchangeAt(ctx, s.Pool, r.AgentID, r.FirstEntry)
		if err != nil {
			return nil, fmt.Errorf("the favorite %d of agent %s: %w", r.FirstEntry, r.AgentID, err)
		}
		out = append(out, x)
	}
	return out, nil
}

// Count is how many the user keeps of an agent.
func (s Store) Count(ctx context.Context, agent uuid.UUID) (int, error) {
	n, err := dbq.New(s.Pool).CountFavorites(ctx, agent)
	if err != nil {
		return 0, fmt.Errorf("count the favorites of agent %s: %w", agent, err)
	}
	return int(n), nil
}

// Steps returns all that an agent went through in an exchange that the user keeps, the
// newest first.
func (s Store) Steps(ctx context.Context, agent uuid.UUID, first int64) (timeline.Page, error) {
	kept, err := dbq.New(s.Pool).IsFavorite(ctx, dbq.IsFavoriteParams{AgentID: agent, FirstEntry: first})
	if err == nil && !kept {
		return timeline.Page{}, ErrNone
	}
	if err != nil {
		return timeline.Page{}, fmt.Errorf("the favorite %d of agent %s: %w", first, agent, err)
	}
	p, err := timeline.ReadExchange(ctx, s.Pool, agent, first, s.Clock.Now())
	if err != nil {
		return p, fmt.Errorf("the steps of favorite %d of agent %s: %w", first, agent, err)
	}
	return p, nil
}
