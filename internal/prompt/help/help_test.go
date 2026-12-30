package help

import (
	"strings"
	"testing"
)

// TestEveryText: each of them can be written, since one that cannot ends the command.
func TestEveryText(t *testing.T) {
	about := struct {
		Path, Agent, Name, Detail string
		MaxEvent, MaxWaiting      int
		MaxDrawPrompt             int
		MaxReferences             int
		MaxSkillName, MaxSkillMB  int
		MaxSkillDescription       int
		MaxSkillEntries           int
		File                      File
	}{Path: "/bin/letterati", Name: "event", Detail: "x"}
	for _, one := range texts.Templates() {
		if one.Name() == texts.Name() {
			continue
		}
		for _, about.Agent = range []string{"", "Ada"} {
			if s := Say(one.Name(), about); strings.TrimSpace(s) == "" || strings.Contains(s, "<no value>") {
				t.Errorf("%s is %q", one.Name(), s)
			}
		}
	}
}
