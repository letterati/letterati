package prompt

import (
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/spacetools"
)

// What the functions are answered with that are there for an agent's programs alone.

// Settles says that the agent can say where the room works that it is in: nobody has yet.
func (v Voice) Settles() bool { return v.InRoom && v.MeetsCoders && v.Works.Directory == "" }

// Processes are what an agent has going: its calls in the background, each with the tool and,
// in place of a command, the beginning of what it was given, and its commands in its Spaces,
// with those that ended lately. Unreachable are the Spaces that could not be asked, each with how it stands.
type Processes struct {
	Calls       []events.Command
	Commands    []events.Command
	Unreachable []spacetools.Result
}

// Processes tells a program of them.
func (v Voice) Processes(p Processes) string { return v.write("processes", words{Processes: p}) }

// Running speaks of one command among them.
func (w words) Running(c events.Command) words {
	w.Command = c
	return w
}

// Avatars tells a program which avatars the agent has had, the newest first, which is the
// one it has.
func (v Voice) Avatars(all []Version) string { return v.write("avatars", words{Versions: all}) }

// AvatarChanged tells it that the agent has another one now.
func (v Voice) AvatarChanged(to Version) string {
	return v.write("avatar_changed", words{Versions: []Version{to}})
}

// NoAvatar tells it that there is none of this version, or, with 0, none at all.
func (v Voice) NoAvatar(version int) string { return v.write("avatar_none", words{Most: version}) }
