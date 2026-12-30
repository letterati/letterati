package daemon

// The limits of a Skill, which internal/skills holds it to. They stand here for the help to
// say: the core has more in it than the daemon can take along.
const (
	// MaxSkillName and MaxSkillDescription are the format's, in characters.
	MaxSkillName        = 64
	MaxSkillDescription = 1024
	// MaxSkillBytes and MaxSkillEntries are of one Skill: it is a way of doing something,
	// and not what came of that.
	MaxSkillBytes   = 10 << 20
	MaxSkillEntries = 1000
)

// skill is `letterati skill`, of which there is only the help: Skills are files, and an
// agent writes them as it does any other. So how they are written is read when one is,
// and does not stand before every agent all the time.
func (c *cli) skill([]string) int { return c.refuse("skill_how", "") }
