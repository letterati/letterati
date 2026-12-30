package command

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/daemon"
)

// CodingAgents is what CodingAgent needs.
type CodingAgents struct{ Host *codingagent.Host }

// CodingAgent answers `letterati coding-agent status`: how the programs of the coding agents
// stand in each Space of the agent, and how much of their quotas is used. It only looks, and
// names nobody's account. As with every subcommand, another agent there can say that it is
// this one, and so learn what the other Spaces of that one are called and how the programs
// stand there.
func CodingAgent(c CodingAgents) Handler {
	return func(ctx context.Context, by Caller, arguments json.RawMessage) (space.Answer, error) {
		var call daemon.CodingAgentCall
		if json.Unmarshal(arguments, &call) != nil || call.Action != daemon.CodingAgentStatus {
			return space.Answer{Text: prompt.Command.Asked("asked_what", "coding-agent "+call.Action), Failed: true}, nil
		}
		all, err := c.Host.Status(ctx, by.Agent)
		if err != nil {
			return space.Answer{}, fmt.Errorf("letterati coding-agent status: %w", err)
		}
		return space.Answer{Text: prompt.Command.CodingStatus(all)}, nil
	}
}
