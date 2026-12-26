package daemon

// Run is the command `letterati`, within the test.
var Run = command

// Try is a subcommand that asks the core for nothing but an answer to its
// arguments.
const Try = "try"

func init() {
	subcommands = append(subcommands, subcommand{Try, func(c *cli, args []string) int {
		args, ok := c.flags(c.set(), args)
		if !ok {
			return exitNotDone
		}
		return c.ask(args)
	}})
}
