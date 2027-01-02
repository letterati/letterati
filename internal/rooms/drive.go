package rooms

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/notation"
)

// Directory is what the directory is called, at the top of an agent's Drive, that belongs to a
// private chat or a group with people from outside, and is all that the agent has there.
func Directory(conversation uuid.UUID) string { return notation.ID(notation.Room, Short(conversation)) }

// Directories is whom or what these directories are for, by what they are called: the name of
// the other in a private chat, or that of a group. Those where the agent is no more are among
// them, since what it kept stays.
func Directories(ctx context.Context, q dbq.DBTX, agent uuid.UUID) (map[string]string, error) {
	rows, err := dbq.New(q).PlacesOutside(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("where agent %s talks to others: %w", agent, err)
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[Directory(r.ID)] = Plain(r.Topic, maxShown)
	}
	return out, nil
}
