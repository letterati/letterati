package wake_test

import (
	"strings"
	"testing"
)

// Some models now and then write an answer and do not say it, and nobody would know.
func TestAnAgentIsToldOnceThatNobodyGotItsAnswer(t *testing.T) {
	w := meet(t, writes("At nine."), calls(say("At nine.")), writes("Answered."), writes("No need to answer."), rests,
		calls(say("I will have a look."), call("run_command", map[string]any{"space": "Test", "command": "backup"})), writes("The backup failed."), rests)
	const told = "What you wrote in your last step was not sent"
	w.message("When do we leave?")
	w.answered(5)
	w.rested()
	if !strings.Contains(last(w.asked[3]), told) || w.said() != "Hello.|At nine." {
		t.Errorf("heard %q, said %q", last(w.asked[3]), w.said())
	}
	w.message("Fine.")
	w.answered(7)
	w.rested()
	if !strings.Contains(last(w.asked[6]), told) || len(w.asked) != 7 {
		t.Errorf("heard %q, asked %d times", last(w.asked[6]), len(w.asked))
	}
	w.message("Back it up.")
	w.answered(10)
	w.rested()
	if !strings.Contains(last(w.asked[9]), told) {
		t.Errorf("after some work it heard %q", last(w.asked[9]))
	}
}
