package daemon_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/space/daemon"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

// TestForwardCommand: what it asks the core for, and what it does not ask at all.
func TestForwardCommand(t *testing.T) {
	s := newSpace(t)
	c, _ := s.start(0)
	t.Setenv("HOME", s.home)
	t.Setenv("LETTERATI_AGENT", "Ada")
	t.Setenv("LETTERATI_LANGUAGE", "")
	t.Chdir(s.home)
	calls, stop := core(t, c)
	defer func() { stop() }()
	for line, want := range map[string]daemon.ForwardCall{
		"open 3000":                        {Action: "open", Port: 3000},
		"open 3000 --name app":             {Action: "open", Port: 3000, Name: "app"},
		"--name=app --agent Ada open 3000": {Action: "open", Port: 3000, Name: "app"},
		"serve a/../site":                  {Action: "serve", Path: s.home + "/site"},
		"serve --name x /etc":              {Action: "serve", Path: "/etc", Name: "x"},
		"list":                             {Action: "list"},
		"close app":                        {Action: "close", Name: "app"},
	} {
		r := letterati(append([]string{"forward"}, strings.Fields(line)...)...)
		one := next(t, calls)
		var got daemon.ForwardCall
		if err := json.Unmarshal(one.GetArguments(), &got); err != nil || one.GetCommand() != "forward" || one.GetAgent() != "Ada" || got != want {
			t.Errorf("%s: asked %+v, %v", line, one, err)
		}
		answered(t, c, &spacev1.AnswerCallRequest{Ref: one.GetRef(), Text: "Here."})
		if got := ended(t, r); got != (ran{0, "Here.\n", ""}) {
			t.Errorf("%s: ended as %+v", line, got)
		}
	}
	for line, want := range map[string]string{
		"":                  "say open <port>",
		"open":              "say open <port>",
		"open 1 2":          "say open <port>",
		"list all":          "say open <port>",
		"close a --name b":  "say open <port>",
		"publish app":       "say open <port>",
		"open ./index.html": "letterati forward serve",
		"open 1 --public":   "-public",
	} {
		if r := ended(t, letterati(append([]string{"forward"}, strings.Fields(line)...)...)); r.code != 1 || r.out != "" || !strings.Contains(r.err, want) {
			t.Errorf("%q: %+v", line, r)
		}
	}
	if r := ended(t, letterati("forward", "help")); r.code != 0 || !strings.Contains(r.out, "send it to the user yourself") {
		t.Errorf("help: %+v", r)
	}
}
