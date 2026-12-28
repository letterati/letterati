package daemon

import (
	"path/filepath"
	"strconv"
	"strings"
)

// SelfCall is what `letterati self` asks the core for.
type SelfCall struct {
	// Action is one of the constants below.
	Action string `json:"action"`
	// Path is absolute: the picture for AvatarSet, and where to put it for AvatarShow.
	// There it ends with a separator when it is a directory, and the core names the file.
	Path string `json:"path,omitempty"`
	// Version is one of the agent's avatars; 0 is the one it has.
	Version int `json:"version,omitempty"`
	// OfUser says that the user's avatar is meant, and not the agent's.
	OfUser bool `json:"of_user,omitempty"`
}

// SelfShow tells the agent about itself. AvatarSet gives it another avatar,
// AvatarRestore one that it had, and AvatarShow puts one into a file.
const (
	SelfShow      = "show"
	AvatarSet     = "avatar_set"
	AvatarList    = "avatar_list"
	AvatarRestore = "avatar_restore"
	AvatarShow    = "avatar_show"
)

// self is `letterati self`: what an agent can look up about itself, and its avatar. Of
// what it changes about itself only that needs a file, and so a Space.
func (c *cli) self(args []string) int {
	var call SelfCall
	var to string
	fs := c.set()
	fs.StringVar(&to, "to", "", "")
	words, ok := c.words(fs, args)
	if !ok {
		return exitNotDone
	}
	if len(words) == 0 && to == "" {
		return c.ask(SelfCall{Action: SelfShow})
	}
	if len(words) < 2 || words[0] != "avatar" {
		return c.refuse("self_how", "")
	}
	action, words := words[1], words[2:]
	version := func(word string) bool {
		n, err := strconv.Atoi(word)
		call.Version = n
		return err == nil && n > 0
	}
	switch {
	case action == "set" && len(words) == 1 && to == "":
		call.Action, call.Path = AvatarSet, words[0]
	case action == "list" && len(words) == 0 && to == "":
		call.Action = AvatarList
	case action == "restore" && len(words) == 1 && to == "":
		call.Action = AvatarRestore
		if !version(words[0]) {
			return c.refuse("self_version", words[0])
		}
	case action == "show" && len(words) <= 1:
		call.Action, call.Path = AvatarShow, to
		if len(words) == 1 {
			if call.OfUser = words[0] == "user"; !call.OfUser && !version(words[0]) {
				return c.refuse("self_version", words[0])
			}
		}
	default:
		return c.refuse("self_how", "")
	}
	if call.Path != "" || call.Action == AvatarShow {
		at, err := filepath.Abs(call.Path) // of nothing it is where the command runs
		if err != nil {
			return c.refuse("not_asked", err.Error())
		}
		if call.Path == "" {
			at = strings.TrimSuffix(at, "/") + "/"
		}
		call.Path = at
	}
	return c.ask(call)
}
