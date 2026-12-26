package codingagent

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/space"
)

// Terminals are the user's in a room, on the machine where its coding agent works, and
// for as long as that one may work there.
func (h *Host) Terminals(ctx context.Context, room uuid.UUID) (space.Terminals, error) {
	w, err := h.workplace(ctx, room)
	if err != nil {
		return space.Terminals{}, err
	}
	return h.Spaces.ForCoding(w.ID).Terminals(w.in, room), nil
}

// OpenTerminal starts one in a directory, or in the worktree that the coding agent
// worked in last. Unlike a look at the workplace this starts the machine.
func (h *Host) OpenTerminal(ctx context.Context, room uuid.UUID, directory string, columns, rows uint32) (space.Terminal, error) {
	w, err := h.workplace(ctx, room)
	if err != nil {
		return space.Terminal{}, err
	}
	as := h.Spaces.ForCoding(w.ID)
	if directory == "" {
		if err := as.Ready(ctx, w.in); err != nil {
			return space.Terminal{}, err
		}
		at, err := h.Workplace(ctx, room)
		if err != nil {
			// It still begins where the coding agent does.
			h.Log.Warn("where a coding agent worked last", "coding_agent", w.ID, "err", err)
		}
		directory = at.Recent
	}
	return as.Terminals(w.in, room).Open(ctx, []string{directory, w.Directory}, columns, rows)
}

// RestartTerminal begins one again that is over.
func (h *Host) RestartTerminal(ctx context.Context, room, id uuid.UUID, columns, rows uint32) error {
	w, err := h.workplace(ctx, room)
	if err != nil {
		return err
	}
	return h.Spaces.ForCoding(w.ID).Terminals(w.in, room).Restart(ctx, id, []string{w.Directory}, columns, rows)
}

// Archived ends what the user had there in a room that was just archived. What does not
// end now is tried again for as long as the machine is connected.
func (h *Host) Archived(ctx context.Context, room uuid.UUID) error {
	w, err := h.workplace(ctx, room)
	if errors.Is(err, ErrNone) || errors.Is(err, space.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	h.Spaces.TidySoon(w.in)
	return nil
}
