package memory

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
)

// What an agent keeps about a group on a messaging platform is one text for each, as
// about a person (notes.go). Each agent there has its own, and none sees another's. The
// user can change it too.

var (
	// ErrChanged means that there is a newer version than the one the user saw.
	ErrChanged = errors.New("it has changed since")
	// ErrLong means that a text has more than MaxDocument characters.
	ErrLong = errors.New("it is too long")
)

// Group is what an agent keeps about a group after one change.
type Group struct {
	Version int
	Text    string
	// ByUser says that the user wrote it, and not the agent.
	ByUser bool
	At     time.Time
}

// OnGroup is what an agent keeps about a group; empty when that is nothing.
func OnGroup(ctx context.Context, q dbq.DBTX, agent, group uuid.UUID) (string, error) {
	n, err := latestOnGroup(ctx, q, agent, group)
	return n.Text, err
}

func latestOnGroup(ctx context.Context, q dbq.DBTX, agent, group uuid.UUID) (dbq.GroupMemory, error) {
	n, err := dbq.New(q).LatestGroupMemory(ctx, dbq.LatestGroupMemoryParams{AgentID: agent, ConversationID: group})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return n, fmt.Errorf("read what is kept about group %s: %w", group, err)
	}
	return n, nil
}

// EditGroup is EditNotes about a group. Name in the change is what that is called.
func EditGroup(ctx context.Context, tx pgx.Tx, group uuid.UUID, c Change) (Result, error) {
	was, err := latestOnGroup(ctx, tx, c.Agent, group)
	if err != nil {
		return Result{}, err
	}
	text, res := replace(was.Text, scrub(c.Old), scrub(c.New), Result{About: c.Name, Max: MaxDocument})
	if res.Refused {
		return res, nil
	}
	return res, writeGroup(ctx, tx, c.Agent, group, int(was.Version)+1, text, &c.Step, c.At)
}

func writeGroup(ctx context.Context, tx pgx.Tx, agent, group uuid.UUID, version int, text string, step *int64, at time.Time) error {
	if err := dbq.New(tx).InsertGroupMemory(ctx, dbq.InsertGroupMemoryParams{
		AgentID: agent, ConversationID: group, Version: int32(version), Text: text, Step: step, Now: at, //nolint:gosec // one more than there were
	}); err != nil {
		return fmt.Errorf("write what is kept about group %s: %w", group, err)
	}
	return nil
}

// SetGroup writes a text of the user's in the place of what an agent keeps about a group,
// if that is still the version they saw; 0 when there was none. It returns the version it
// is, which is 0 when the text is what there is already. Whoever calls this holds the
// agent's timeline.
func SetGroup(ctx context.Context, tx pgx.Tx, agent, group uuid.UUID, text string, seen int, at time.Time) (int, error) {
	if text = scrub(text); utf8.RuneCountInString(text) > MaxDocument {
		return 0, ErrLong
	}
	was, err := latestOnGroup(ctx, tx, agent, group)
	if err != nil {
		return 0, err
	}
	if int(was.Version) != seen {
		return 0, ErrChanged
	}
	if was.Text == text {
		return 0, nil
	}
	return seen + 1, writeGroup(ctx, tx, agent, group, seen+1, text, nil, at)
}

// ReadGroup is ReadNotes about a group.
func ReadGroup(ctx context.Context, q dbq.DBTX, agent, group uuid.UUID, name string, start int) (Result, error) {
	text, err := OnGroup(ctx, q, agent, group)
	if err != nil {
		return Result{}, err
	}
	if text == "" {
		return Result{Say: "group_notes_none", About: name}, nil
	}
	res := read(text, "", max(start, 1))
	res.About = name
	return res, nil
}

// GroupVersions are all there were about a group, the newest first.
func GroupVersions(ctx context.Context, q dbq.DBTX, agent, group uuid.UUID) ([]Group, error) {
	rows, err := dbq.New(q).GroupMemoryVersions(ctx, dbq.GroupMemoryVersionsParams{AgentID: agent, ConversationID: group})
	if err != nil {
		return nil, fmt.Errorf("read the versions of what is kept about group %s: %w", group, err)
	}
	out := make([]Group, len(rows))
	for i, r := range rows {
		out[i] = Group{Version: int(r.Version), Text: r.Text, ByUser: r.Step == nil, At: r.CreatedAt}
	}
	return out, nil
}
