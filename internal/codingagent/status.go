package codingagent

import (
	"context"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/spacetools"
)

// Status is what Accounts finds out, as an agent is told of it now.
func (h *Host) Status(ctx context.Context, agent uuid.UUID) ([]prompt.CodingSpace, error) {
	all, err := h.Accounts(ctx, agent)
	if err != nil {
		return nil, err
	}
	now, out := h.Clock.Now(), make([]prompt.CodingSpace, len(all))
	for i, in := range all {
		one := prompt.CodingSpace{Name: spacetools.Called(in.Space), Own: in.Space.Mode == space.Exclusive}
		if in.Space.State != space.StateConnected {
			one.State = in.Space.State
		}
		for _, a := range in.Found {
			told := prompt.CodingAccount{Account: a.Account, Name: rooms.CodingNames[a.Vendor], Windows: windows(a.Windows, now)}
			if ago := now.Sub(a.At); ago >= time.Minute {
				told.Ago = ago
			}
			one.Programs = append(one.Programs, told)
		}
		out[i] = one
	}
	return out, nil
}

// windows are those of a quota as the agent is told of them now, which may be a while after
// they were asked for.
func windows(all []driver.Window, now time.Time) []prompt.CodingWindow {
	var out []prompt.CodingWindow
	for _, w := range all {
		one := prompt.CodingWindow{Group: w.Group, Used: int(math.Round(w.Used)), Long: time.Duration(w.Minutes) * time.Minute}
		if !w.Resets.IsZero() {
			one.In, one.Over = w.Resets.Sub(now), !w.Resets.After(now)
		}
		out = append(out, one)
	}
	return out
}
