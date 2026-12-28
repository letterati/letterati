package llm_test

import (
	"math"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/llm"
)

// What a call cost goes by the prices of its day, and nobody makes one up for a model that is
// not known.
func TestCost(t *testing.T) {
	t.Parallel()
	const unknown = -1
	used := llm.Usage{Input: 10_000, Cached: 4_000, Written: 2_000, Output: 1_000, Reasoning: 600}
	long := used
	long.Input = 272_001
	newYear := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		provider, model string
		used            llm.Usage
		at              time.Time
		want            float64
	}{
		// Of the input 4,000 are neither read from the cache nor written to it.
		{llm.ProviderOpenAI, "gpt-6.2-sol", used, newYear, 0.008 + 0.0004 + 0.005 + 0.01},
		{llm.ProviderOpenAI, "gpt-6.2-sol-2026-11-05", used, newYear, 0.008 + 0.0004 + 0.005 + 0.01},
		{llm.ProviderOpenAI, "gpt-6.2-sol-max", used, newYear, unknown},
		{llm.ProviderOpenAI, "gpt-6.2-sol", long, newYear, unknown},
		{llm.ProviderChatGPT, "gpt-6.2-sol", used, newYear, unknown},
		// Where writing has no price of its own, it is input like any other.
		{llm.ProviderGemini, "gemini-3.8-flash", used, newYear.Add(-time.Second), 0.0045 + 0.0003 + 0.00375},
		{llm.ProviderGemini, "gemini-3.8-flash", used, newYear, 0.009 + 0.0006 + 0.0075},
		{llm.ProviderGemini, "gemini-3.8-flash", llm.Usage{}, newYear, unknown},
	} {
		got, known := llm.Target{Provider: c.provider, Model: c.model}.Cost(c.used, c.at)
		if known != (c.want != unknown) || known && math.Abs(got-c.want) > 1e-12 {
			t.Errorf("%s:%s with %d in on %s: %v %v, not %v", c.provider, c.model, c.used.Input, c.at, got, known, c.want)
		}
	}
}
