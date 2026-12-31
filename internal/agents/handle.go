package agents

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/rooms"
)

// ErrReserved means that a word is no agent's handle, since it says something else.
var ErrReserved = errors.New("the word is reserved")

var handlePattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// reserved are the words that are in the addresses of the pages, or that name somebody
// else where one is mentioned.
var reserved = []string{"new", "letterati", "agent", "agents", "user", "you", "me", "all", "everyone", "everybody", "guest", "program", "command"}

func isReserved(handle string) bool {
	if slices.Contains(reserved, handle) {
		return true
	}
	for vendor, name := range rooms.CodingNames {
		if handle == vendor || handle == strings.ReplaceAll(strings.ToLower(name), " ", "-") {
			return true
		}
	}
	return false
}

// taken says whether another agent is called so already, letter case aside. A name and
// a handle do not meet either: in a mention, and where a program says for whom it
// calls, nobody could tell them apart. Those the user has parted from count, since
// they may meet again. It holds as long as the installation is locked.
func taken(all []Agent, agent uuid.UUID, name string) bool {
	return slices.ContainsFunc(all, func(a Agent) bool {
		return a.ID != agent && (strings.EqualFold(strings.TrimSpace(a.Name), name) || strings.EqualFold(a.Handle, name))
	})
}

// asHandle is a handle as it is kept, whatever way the user wrote it. It may be empty.
func asHandle(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch {
	case s != "" && !handlePattern.MatchString(s):
		return "", ErrInvalid
	case isReserved(s):
		return "", ErrReserved
	}
	return s, nil
}
