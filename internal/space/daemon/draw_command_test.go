package daemon_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/letterati/letterati/internal/space/daemon"
)

// TestDrawCommand: what it asks the core for, wherever it is called. What it does not ask
// for is in the tests of internal/command.
func TestDrawCommand(t *testing.T) {
	s := newSpace(t)
	c, _ := s.start(0)
	t.Setenv("HOME", s.home)
	t.Setenv("LETTERATI_AGENT", "Ada")
	t.Setenv("LETTERATI_LANGUAGE", "")
	t.Chdir(s.home)
	calls, stop := core(t, c)
	defer func() { stop() }()
	r := letterati("draw", "A quiet", "cat.", "--ref", "a/../me.png", "--ref=/tmp/b.png", "--aspect", "3:4", "--out", "out/new.png", "--model", "m-1")
	one := next(t, calls)
	var got daemon.DrawCall
	want := daemon.DrawCall{Prompt: "A quiet cat.", References: []string{s.home + "/me.png", "/tmp/b.png"}, Aspect: "3:4", Out: s.home + "/out/new.png", Directory: s.home, Model: "m-1"}
	if err := json.Unmarshal(one.GetArguments(), &got); err != nil || one.GetCommand() != "draw" || !reflect.DeepEqual(got, want) || !got.Valid() {
		t.Errorf("asked %+v, %v", got, err)
	}
	// Whoever is left without an answer has to know that it may have cost something.
	stop()
	if got := ended(t, r); got.code != 2 {
		t.Errorf("ended as %+v", got)
	}
}
