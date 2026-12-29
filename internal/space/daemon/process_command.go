package daemon

// ProcessCall is what `letterati process` asks the core for.
type ProcessCall struct {
	// Action is ProcessList.
	Action string `json:"action"`
}

// ProcessList tells which commands the agent ran in this Space.
const ProcessList = "list"

// process is `letterati process`.
func (c *cli) process(args []string) int {
	words, ok := c.words(c.set(), args)
	if !ok {
		return exitNotDone
	}
	if len(words) != 1 || words[0] != ProcessList {
		return c.refuse("process_how", "")
	}
	return c.ask(ProcessCall{Action: ProcessList})
}
