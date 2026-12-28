package daemon

// CodingAgentCall is what `letterati coding-agent` asks the core for.
type CodingAgentCall struct {
	// Action is CodingAgentStatus.
	Action string `json:"action"`
}

// CodingAgentStatus tells how the programs of the coding agents stand in the Spaces of
// the agent.
const CodingAgentStatus = "status"

// codingAgent is `letterati coding-agent`.
func (c *cli) codingAgent(args []string) int {
	words, ok := c.words(c.set(), args)
	if !ok {
		return exitNotDone
	}
	if len(words) != 1 || words[0] != CodingAgentStatus {
		return c.refuse("coding_agent_how", "")
	}
	return c.ask(CodingAgentCall{Action: CodingAgentStatus})
}
