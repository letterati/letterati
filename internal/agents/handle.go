package agents

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
)

// ErrReserved means that a word is no agent's handle, since it says something else.
var ErrReserved = errors.New("the word is reserved")

var handlePattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// reserved are the words that are in the addresses of the pages, or that name somebody
// else where one is mentioned.
var reserved = []string{"new", "letterati", "agent", "agents", "user", "you", "me", "all", "everyone", "everybody"}

func isReserved(handle string) bool {
	if slices.Contains(reserved, handle) {
		return true
	}
	for vendor, name := range rooms.CodingNames {
		if handle == vendor || handle == strings.ReplaceAll(strings.ToLower(name), " ", "-") {
			return true
		}
	}
	return false
}

// taken says whether another agent is called so already, letter case aside. A name and
// a handle do not meet either: in a mention, and where a program says for whom it
// calls, nobody could tell them apart. Those the user has parted from count, since
// they may meet again. It holds as long as the installation is locked.
func taken(all []Agent, agent uuid.UUID, name string) bool {
	return slices.ContainsFunc(all, func(a Agent) bool {
		return a.ID != agent && (strings.EqualFold(strings.TrimSpace(a.Name), name) || strings.EqualFold(a.Handle, name))
	})
}

// SetHandle gives an agent the handle that the user wants, or none when it is empty.
// The agent is told, but does not wake for it.
func (s *Store) SetHandle(ctx context.Context, agent uuid.UUID, handle string) error {
	handle = strings.ToLower(strings.TrimSpace(handle))
	switch {
	case handle != "" && !handlePattern.MatchString(handle):
		return ErrInvalid
	case isReserved(handle):
		return ErrReserved
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// In the order of Change.
		if err := q.LockAgent(ctx, agent); err != nil {
			return err
		}
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		all, err := list(ctx, tx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(all, func(a Agent) bool { return a.ID == agent })
		if i < 0 || !all[i].Awake {
			return ErrNobody
		}
		was := all[i].Handle
		if handle == was {
			return nil
		}
		told := events.Changed{Handle: &handle, OldHandle: was}
		var set *string
		if handle != "" {
			if taken(all, agent, handle) {
				return ErrTaken
			}
			set = &handle
		}
		if err := q.SetHandle(ctx, dbq.SetHandleParams{PersonID: agent, Handle: set}); err != nil {
			return err
		}
		// Programs that go by the name can go on with it.
		if was != "" {
			if told.Stale, err = q.HasSpace(ctx, agent); err != nil {
				return err
			}
		}
		return rooms.Changed(ctx, tx, agent, "handle:"+uuid.NewString(), told, s.clock.Now())
	})
	if errors.Is(err, ErrTaken) || errors.Is(err, ErrNobody) {
		return err
	}
	if err != nil {
		return fmt.Errorf("set the handle of agent %s: %w", agent, err)
	}
	s.bell.Ring()
	return nil
}
