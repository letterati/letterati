package command_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/codingagent/codingtest"
	"github.com/letterati/letterati/internal/command"
	"github.com/letterati/letterati/internal/space"
)

// TestCodingAgentStatus: an agent is told of the programs in each Space that it has, be it
// the user's or its own, and hears nothing of any other.
func TestCodingAgentStatus(t *testing.T) {
	b := newBench(t)
	ada, eve := b.somebody("Ada", "ada"), b.somebody("Eve", "eve")
	b.Attach()
	codingtest.Install(t, b.Fixture)
	own, _ := b.AttachAnother("Atelier")
	others, _ := b.AttachAnother("Attic")
	b.Give(b.ID, ada.ID, space.Authorized)
	b.Give(own.ID, ada.ID, space.Exclusive)
	b.Give(others.ID, eve.ID, space.Exclusive)
	host := codingagent.New(codingagent.Options{Pool: b.Pool, Clock: clock.Real{}, Bell: b.Bell, Spaces: b.Manager, Drivers: codingtest.Vendors})
	b.commands.Handle("coding-agent", command.CodingAgent(command.CodingAgents{Clock: clock.Real{}, Host: host}))

	c := b.runs(ada, ada.Member, "letterati --agent ada coding-agent status")
	if c.ExitCode != 0 || strings.Contains(c.Output, "Attic") {
		t.Errorf("it says %d %q", c.ExitCode, c.Output)
	}
	said := regexp.MustCompile(` {2,}`).ReplaceAllString(c.Output, "|")
	for _, rows := range []string{
		"“Test” (the user’s machine)\nProgram|Status|Quota|Models|Used|Resets\nCodex|subscription (pro)|5 h|all|13%|in ",
		"\nClaude Code|subscription (max)|5 h|all|13%|in ",
		"“Atelier” (your own)\nProgram|Status\nCodex|not installed\nClaude Code|not installed\nAntigravity|not installed\nPi|not installed",
	} {
		if !strings.Contains(said, rows) {
			t.Errorf("it does not say %q, but %q", rows, said)
		}
	}
}
