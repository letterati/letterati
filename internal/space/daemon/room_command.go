package daemon

import "path/filepath"

// RoomCall is what `letterati room` asks the core for.
type RoomCall struct {
	// Action is RoomPlace.
	Action string `json:"action"`
	// Path is absolute.
	Path string `json:"path"`
}

// RoomPlace says in which directory the room works that this is called from.
const RoomPlace = "place"

// room is `letterati room`.
func (c *cli) room(args []string) int {
	words, ok := c.words(c.set(), args)
	if !ok {
		return exitNotDone
	}
	if len(words) == 0 || len(words) > 2 || words[0] != RoomPlace {
		return c.refuse("room_how", "")
	}
	at := "."
	if len(words) == 2 {
		at = words[1]
	}
	at, err := filepath.Abs(at)
	if err != nil {
		return c.refuse("not_asked", err.Error())
	}
	return c.ask(RoomCall{Action: RoomPlace, Path: at})
}
