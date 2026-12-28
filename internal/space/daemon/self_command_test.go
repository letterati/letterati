package daemon_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/space/daemon"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

// TestSelfCommand: what it asks the core for, and what it does not ask at all.
func TestSelfCommand(t *testing.T) {
	s := newSpace(t)
	c, _ := s.start(0)
	t.Setenv("HOME", s.home)
	t.Setenv("LETTERATI_AGENT", "Ada")
	t.Setenv("LETTERATI_LANGUAGE", "")
	t.Chdir(s.home)
	calls, stop := core(t, c)
	defer func() { stop() }()
	for line, want := range map[string]daemon.SelfCall{
		"":                               {Action: daemon.SelfShow},
		"avatar set a/../me.png":         {Action: daemon.AvatarSet, Path: s.home + "/me.png"},
		"avatar list":                    {Action: daemon.AvatarList},
		"avatar restore 2":               {Action: daemon.AvatarRestore, Version: 2},
		"avatar show":                    {Action: daemon.AvatarShow, Path: s.home + "/"},
		"avatar show 3 --to /tmp/me.jpg": {Action: daemon.AvatarShow, Version: 3, Path: "/tmp/me.jpg"},
		"avatar show user":               {Action: daemon.AvatarShow, OfUser: true, Path: s.home + "/"},
	} {
		r := letterati(append([]string{"self"}, strings.Fields(line)...)...)
		one := next(t, calls)
		var got daemon.SelfCall
		if err := json.Unmarshal(one.GetArguments(), &got); err != nil || one.GetCommand() != "self" || one.GetAgent() != "Ada" || got != want {
			t.Errorf("%s: asked %+v, %v", line, one, err)
		}
		answered(t, c, &spacev1.AnswerCallRequest{Ref: one.GetRef(), Text: "Here."})
		if got := ended(t, r); got != (ran{0, "Here.\n", ""}) {
			t.Errorf("%s: ended as %+v", line, got)
		}
	}
	for line, want := range map[string]string{
		"--to me.png":              "say avatar set <picture>",
		"avatar":                   "say avatar set <picture>",
		"avatar set":               "say avatar set <picture>",
		"avatar set a.png --to b":  "say avatar set <picture>",
		"name set Bea":             "say avatar set <picture>",
		"avatar restore first":     "is no version",
		"avatar show -- -1":        "is no version",
		"avatar set a.png --force": "-force",
	} {
		if r := ended(t, letterati(append([]string{"self"}, strings.Fields(line)...)...)); r.code != 1 || r.out != "" || !strings.Contains(r.err, want) {
			t.Errorf("%q: %+v", line, r)
		}
	}
}
