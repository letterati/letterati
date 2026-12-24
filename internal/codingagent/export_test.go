package codingagent

import (
	"context"

	"github.com/letterati/letterati/internal/space"
)

// Call is a call as it comes from a Space.
func (h *Host) Call(ctx context.Context, c space.Call) (space.Answer, error) { return h.call(ctx, c) }
