package memory

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
)

// What an agent keeps for all of its conversations is one text, which stands before it
// also where people from outside speak. So it changes it in its main conversation alone:
// whoever could have it changed elsewhere would leave their words everywhere. The user
// can change it too, since it speaks for the agent to others.

// Public is that text; empty when there is none.
func Public(ctx context.Context, q dbq.DBTX, agent uuid.UUID) (string, error) {
	m, err := latestPublic(ctx, q, agent)
	return m.Text, err
}

func latestPublic(ctx context.Context, q dbq.DBTX, agent uuid.UUID) (dbq.PublicMemory, error) {
	m, err := dbq.New(q).LatestPublicMemory(ctx, agent)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return m, fmt.Errorf("read the public memory of agent %s: %w", agent, err)
	}
	return m, nil
}

// EditPublic changes it, as Edit does with a note. The change has no name.
func EditPublic(ctx context.Context, tx pgx.Tx, c Change) (Result, error) {
	was, err := latestPublic(ctx, tx, c.Agent)
	if err != nil {
		return Result{}, err
	}
	text, res := replace(was.Text, scrub(c.Old), scrub(c.New), Result{Public: true, Max: MaxPublic})
	if res.Refused {
		return res, nil
	}
	return res, writePublic(ctx, tx, c.Agent, int(was.Version)+1, text, &c.Step, c.At)
}

func writePublic(ctx context.Context, tx pgx.Tx, agent uuid.UUID, version int, text string, step *int64, at time.Time) error {
	if err := dbq.New(tx).InsertPublicMemory(ctx, dbq.InsertPublicMemoryParams{
		AgentID: agent, Version: int32(version), Text: text, Step: step, Now: at, //nolint:gosec // one more than there were
	}); err != nil {
		return fmt.Errorf("write the public memory of agent %s: %w", agent, err)
	}
	return nil
}

// SetPublic is SetGroup for this text.
func SetPublic(ctx context.Context, tx pgx.Tx, agent uuid.UUID, text string, seen int, at time.Time) (int, error) {
	was, err := latestPublic(ctx, tx, agent)
	if err != nil {
		return 0, err
	}
	text, version, err := set(was.Text, int(was.Version), text, seen, MaxPublic)
	if err != nil || version == 0 {
		return 0, err
	}
	return version, writePublic(ctx, tx, agent, version, text, nil, at)
}

// ReadPublic shows it, from a line on.
func ReadPublic(ctx context.Context, q dbq.DBTX, agent uuid.UUID, start int) (Result, error) {
	text, err := Public(ctx, q, agent)
	if err != nil {
		return Result{}, err
	}
	if text == "" {
		return Result{Say: "memory_public_empty"}, nil
	}
	res := read(text, "", max(start, 1))
	res.Public = true
	return res, nil
}

// PublicVersions are all there were, the newest first.
func PublicVersions(ctx context.Context, q dbq.DBTX, agent uuid.UUID) ([]Shared, error) {
	rows, err := dbq.New(q).PublicMemoryVersions(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("read the versions of the public memory of agent %s: %w", agent, err)
	}
	out := make([]Shared, len(rows))
	for i, r := range rows {
		out[i] = Shared{Version: int(r.Version), Text: r.Text, ByUser: r.Step == nil, At: r.CreatedAt}
	}
	return out, nil
}
