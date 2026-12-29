package wake

import (
	"testing"

	"github.com/letterati/letterati/internal/llm"
)

// internal/models tells of a list's length only below four thirds of where a model
// is summed up of which nothing is known. That has to be the same place.
func TestTheLongestListedLengthIsSummedUpAsAnUnknownOne(t *testing.T) {
	t.Parallel()
	w := &wake{model: llm.Target{Context: llm.SumUpAt / 3 * 4}, r: New(Options{})}
	listed, _ := w.limits()
	w.model.Context = 0
	if unknown, _ := w.limits(); listed > unknown || listed < unknown-10 {
		t.Errorf("summed up at %d, and at %d where nothing is known", listed, unknown)
	}
}
