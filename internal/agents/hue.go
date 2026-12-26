package agents

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
)

// ErrRed means that a hue is red, which is what waits for a person: nobody has it for
// their own.
var ErrRed = errors.New("red is nobody's colour")

const (
	redFrom = 10
	redTo   = 45
	lastHue = 359
)

// Recolour gives an agent the colour the user wants for it, or takes it away with nil. The
// agent is told, but does not wake.
func (s *Store) Recolour(ctx context.Context, agent uuid.UUID, hue *int) error {
	return s.change(ctx, agent, func(tx pgx.Tx) error {
		was, err := dbq.New(tx).GetAgent(ctx, agent)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && was.AwakeAt == nil {
			return ErrNobody
		}
		if err != nil {
			return err
		}
		var from *int
		if was.Hue != nil {
			old := int(*was.Hue)
			from = &old
		}
		if (from == nil) == (hue == nil) && (hue == nil || *from == *hue) {
			return nil
		}
		if err := SetHue(ctx, tx, agent, hue); err != nil {
			return err
		}
		return rooms.Changed(ctx, tx, agent, "hue:"+uuid.NewString(), events.Changed{Hue: &events.Recoloured{From: from, To: hue}}, s.clock.Now())
	})
}

// SetHue gives an agent a colour, or none with nil. It fails with ErrInvalid and ErrRed.
func SetHue(ctx context.Context, tx pgx.Tx, agent uuid.UUID, hue *int) error {
	var kept *int16
	if hue != nil {
		if *hue < 0 || *hue > lastHue {
			return ErrInvalid
		}
		if *hue >= redFrom && *hue <= redTo {
			return ErrRed
		}
		small := int16(*hue)
		kept = &small
	}
	if err := dbq.New(tx).SetHue(ctx, dbq.SetHueParams{PersonID: agent, Hue: kept}); err != nil {
		return fmt.Errorf("set the colour of agent %s: %w", agent, err)
	}
	return nil
}
