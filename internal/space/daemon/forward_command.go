package daemon

import (
	"path/filepath"
	"strconv"
)

// ForwardCall is what `letterati forward` asks the core for.
type ForwardCall struct {
	// Action is one of the constants below.
	Action string `json:"action"`
	Port   int    `json:"port,omitempty"`
	// Path is absolute.
	Path string `json:"path,omitempty"`
	Name string `json:"name,omitempty"`
}

// ForwardOpen opens a link to a port and ForwardServe one to a file or directory.
const (
	ForwardOpen  = "open"
	ForwardServe = "serve"
	ForwardList  = "list"
	ForwardClose = "close"
)

// forward is `letterati forward`. What is wrong with a port or a name the core says.
func (c *cli) forward(args []string) int {
	call := ForwardCall{}
	fs := c.set()
	fs.StringVar(&call.Name, "name", "", "")
	words, ok := c.words(fs, args)
	if !ok {
		return exitNotDone
	}
	if len(words) == 0 {
		return c.refuse("forward_how", "")
	}
	call.Action, words = words[0], words[1:]
	switch {
	case call.Action == ForwardList && len(words) == 0:
	case call.Action == ForwardClose && len(words) == 1 && call.Name == "":
		call.Name = words[0]
	case call.Action == ForwardOpen && len(words) == 1:
		var err error
		if call.Port, err = strconv.Atoi(words[0]); err != nil {
			return c.refuse("forward_port", words[0])
		}
	case call.Action == ForwardServe && len(words) == 1:
		var err error
		if call.Path, err = filepath.Abs(words[0]); err != nil {
			return c.refuse("not_asked", err.Error())
		}
	default:
		return c.refuse("forward_how", "")
	}
	return c.ask(call)
}
