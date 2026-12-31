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
// about a person (people.go). Each agent there has its own, and none sees another's. The
// user can change it too.

var (
	// ErrChanged means that there is a newer version than the one the user saw.
	ErrChanged = errors.New("it has changed since")
	// ErrLong means that a text has more characters than it may.
	ErrLong = errors.New("it is too long")
)

// Shared is after one change what both an agent and the user write: what it keeps about a
// group, or for all of its conversations.
type Shared struct {
	Version int
	Text    string
	// ByUser says that the user wrote it, and not the agent, and Step is otherwise the one
	// in which that did.
	ByUser bool
	Step   int64
	At     time.Time
}

func sharedOf(version int32, text string, step *int64, at time.Time) Shared {
	s := Shared{Version: int(version), Text: text, ByUser: step == nil, At: at}
	if step != nil {
		s.Step = *step
	}
	return s
}

// Group is what an agent keeps about one group now. Name is what that is called, if it has
// a name, and Platform where it is.
type Group struct {
	Group          uuid.UUID
	Name, Platform string
	Shared
}

// Groups are what an agent keeps about each group now, also where that is nothing any
// more: what was changed last comes first.
func Groups(ctx context.Context, q dbq.DBTX, agent uuid.UUID) ([]Group, error) {
	rows, err := dbq.New(q).CurrentGroupMemories(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("read what agent %s keeps about groups: %w", agent, err)
	}
	out := make([]Group, len(rows))
	for i, r := range rows {
		out[i] = Group{r.ConversationID, r.Topic, r.PlatformName, sharedOf(r.Version, r.Text, r.Step, r.CreatedAt)}
	}
	return out, nil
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

// EditGroup is EditPerson about a group. Name in the change is what that is called.
func EditGroup(ctx context.Context, tx pgx.Tx, group uuid.UUID, c Change) (Result, error) {
	was, err := latestOnGroup(ctx, tx, c.Agent, group)
	if err != nil {
		return Result{}, err
	}
	text, res := replace(was.Text, scrub(c.Old), scrub(c.New), Result{About: c.Name, Max: MaxNote})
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
// is, which is 0 when the text is what there is already. The words of a text that is too
// long, or of one that was changed meanwhile, are not written: that is ErrLong or
// ErrChanged. Whoever calls this holds the agent's timeline.
func SetGroup(ctx context.Context, tx pgx.Tx, agent, group uuid.UUID, text string, seen int, at time.Time) (int, error) {
	was, err := latestOnGroup(ctx, tx, agent, group)
	if err != nil {
		return 0, err
	}
	text, version, err := set(was.Text, int(was.Version), text, seen, MaxNote)
	if err != nil || version == 0 {
		return 0, err
	}
	return version, writeGroup(ctx, tx, agent, group, version, text, nil, at)
}

// set is what to write of a text of the user's and which version it is, or 0 when there is
// nothing to write.
func set(was string, version int, text string, seen, most int) (string, int, error) {
	switch text = scrub(text); {
	case utf8.RuneCountInString(text) > most:
		return "", 0, ErrLong
	case version != seen:
		return "", 0, ErrChanged
	case was == text:
		return "", 0, nil
	}
	return text, version + 1, nil
}

// ReadGroup is ReadPerson about a group.
func ReadGroup(ctx context.Context, q dbq.DBTX, agent, group uuid.UUID, name string, start int) (Result, error) {
	text, err := OnGroup(ctx, q, agent, group)
	if err != nil {
		return Result{}, err
	}
	if text == "" {
		return Result{Say: "group_none", About: name}, nil
	}
	res := read(text, "", max(start, 1))
	res.About = name
	return res, nil
}

// GroupVersions are all there were about a group, the newest first.
func GroupVersions(ctx context.Context, q dbq.DBTX, agent, group uuid.UUID) ([]Shared, error) {
	rows, err := dbq.New(q).GroupMemoryVersions(ctx, dbq.GroupMemoryVersionsParams{AgentID: agent, ConversationID: group})
	if err != nil {
		return nil, fmt.Errorf("read the versions of what is kept about group %s: %w", group, err)
	}
	out := make([]Shared, len(rows))
	for i, r := range rows {
		out[i] = sharedOf(r.Version, r.Text, r.Step, r.CreatedAt)
	}
	return out, nil
}
