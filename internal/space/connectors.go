package space

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/db/dbq"
)

// ErrConnectors means that there is no such choice, or that the coding agents of this
// vendor have nothing of the kind.
var ErrConnectors = errors.New("no such choice of connectors")

// SetConnectors chooses whether a vendor's coding agents have in a Space what is
// connected to the account they are signed in with. It holds in each room from the
// next time on that somebody speaks to the one there.
func (m *Manager) SetConnectors(ctx context.Context, space uuid.UUID, vendor string, c driver.Connectors) error {
	if vendor != "codex" && vendor != "claude" || c != driver.ConnectorsConfigured && c != driver.ConnectorsOn && c != driver.ConnectorsOff {
		return ErrConnectors
	}
	n, err := dbq.New(m.o.Pool).SetConnectors(ctx, dbq.SetConnectorsParams{ID: space, Vendor: vendor, Connectors: string(c)})
	if err != nil {
		return fmt.Errorf("choose the connectors in Space %s: %w", space, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	m.o.Log.Info("connectors of coding agents chosen", "space", space, "vendor", vendor, "connectors", c)
	m.Notify()
	return nil
}
