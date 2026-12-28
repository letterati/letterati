package command

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/daemon"
	"github.com/letterati/letterati/internal/spacetools"
)

// CodingAgents is what CodingAgent needs.
type CodingAgents struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
	Host  *codingagent.Host
}

// CodingAgent answers `letterati coding-agent status`: how the programs of the coding agents
// stand in each Space of the agent, and how much of their quotas is used. It only looks, and
// names nobody's account. As with every subcommand, another agent there can say that it is
// this one, and so learn what the other Spaces of that one are called and how the programs
// stand there.
func CodingAgent(c CodingAgents) Handler {
	return func(ctx context.Context, by Caller, arguments json.RawMessage) (space.Answer, error) {
		voice := prompt.Voice{Language: by.Language}
		var call daemon.CodingAgentCall
		if json.Unmarshal(arguments, &call) != nil || call.Action != daemon.CodingAgentStatus {
			return space.Answer{Text: voice.Asked("asked_what", "coding-agent "+call.Action), Failed: true}, nil
		}
		zone, err := dbq.New(c.Pool).UserZone(ctx)
		if err != nil {
			return space.Answer{}, fmt.Errorf("letterati coding-agent status: read the user's time zone: %w", err)
		}
		all, err := c.Host.Accounts(ctx, by.Agent)
		if err != nil {
			return space.Answer{}, fmt.Errorf("letterati coding-agent status: %w", err)
		}
		now, out := c.Clock.Now(), make([]prompt.CodingSpace, len(all))
		for i, in := range all {
			one := prompt.CodingSpace{Name: spacetools.Called(in.Space), Own: in.Space.Mode == space.Exclusive}
			if in.Space.State != space.StateConnected {
				one.State = in.Space.State
			}
			for _, a := range in.Found {
				told := prompt.CodingAccount{Account: a.Account, Name: rooms.CodingNames[a.Vendor], Windows: windows(a.Windows, now)}
				if a.SignedIn || one.State != "" { // whatever else there is was asked just now
					told.When = voice.Time(a.At, zone)
				}
				one.Programs = append(one.Programs, told)
			}
			out[i] = one
		}
		return space.Answer{Text: voice.CodingStatus(out)}, nil
	}
}

// windows are those of a quota as the agent is told of them now, which may be a while after
// they were asked for.
func windows(all []driver.Window, now time.Time) []prompt.CodingWindow {
	var out []prompt.CodingWindow
	group := ""
	for _, w := range all {
		one := prompt.CodingWindow{Used: int(math.Round(w.Used)), Long: time.Duration(w.Minutes) * time.Minute}
		if w.Group != group {
			one.Group, group = w.Group, w.Group
		}
		if !w.Resets.IsZero() {
			one.In, one.Over = w.Resets.Sub(now), !w.Resets.After(now)
		}
		out = append(out, one)
	}
	return out
}
