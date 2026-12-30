package llm

import (
	"cmp"
	"slices"
	"time"
)

// rate is what the tokens of a model cost from some day on, in dollars each. What is read
// from the cache or written to it has a price in place of that of other input, or costs as
// much where it has none.
type rate struct {
	from                 time.Time
	in, read, write, out float64
}

// What Google has announced: the day on which some of its models become dearer, and the one
// from which writing to the cache of others does. It names no time zone, and its answers do
// not count what was written.
var (
	dearer = time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)
	writes = time.Date(2027, time.January, 12, 0, 0, 0, 0, time.UTC)
)

// rates are those of the models that an agent can search the web with and that are asked
// directly, of the one that speaks and of the one that listens, each in the order of its days:
// the standard prices on developers.openai.com/api/docs/pricing and on
// aistudio.google.com/docs/pricing as of 2026-12-28, and for the last one as of 2026-12-30. A
// model is known by the whole of its name and not by how that begins, since a newer one may
// cost something else. Older ones are left out, and those whose price goes by more than their
// tokens, or by the minute, as that of gpt-transcribe does.
var rates = map[string][]rate{
	"gpt-6.3-astra": {{in: 8e-6, read: 0.4e-6, write: 10e-6, out: 40e-6}},
	"gpt-6.2-astra": {{in: 8e-6, read: 0.4e-6, write: 10e-6, out: 40e-6}},
	"gpt-6.2-sol":   {{in: 2e-6, read: 0.1e-6, write: 2.5e-6, out: 10e-6}},
	"gpt-6.1-sol":   {{in: 2e-6, read: 0.1e-6, write: 2.5e-6, out: 10e-6}},
	"gpt-6.1-terra": {{in: 1e-6, read: 0.05e-6, write: 1.25e-6, out: 5e-6}},
	"gpt-6-astra":   {{in: 10e-6, read: 1e-6, write: 12.5e-6, out: 50e-6}},
	"gpt-6-sol":     {{in: 2e-6, read: 0.2e-6, write: 2.5e-6, out: 10e-6}},
	"gpt-6-luna":    {{in: 0.1e-6, read: 0.01e-6, write: 0.125e-6, out: 0.5e-6}},
	"gpt-5.6-sol":   {{in: 5e-6, read: 0.5e-6, write: 6.25e-6, out: 30e-6}},
	"gpt-5.6-terra": {{in: 2e-6, read: 0.2e-6, write: 2.5e-6, out: 12e-6}},
	"gpt-5.6-luna":  {{in: 0.2e-6, read: 0.02e-6, write: 0.25e-6, out: 1.2e-6}},
	"gpt-5.5":       {{in: 5e-6, read: 0.5e-6, out: 30e-6}},
	"gpt-5.5-pro":   {{in: 30e-6, out: 180e-6}},
	"gpt-5.4":       {{in: 2.5e-6, read: 0.25e-6, out: 15e-6}},
	"gpt-5.4-pro":   {{in: 30e-6, out: 180e-6}},
	"gpt-5.4-mini":  {{in: 0.75e-6, read: 0.075e-6, out: 4.5e-6}},
	"gpt-5.4-nano":  {{in: 0.2e-6, read: 0.02e-6, out: 1.25e-6}},
	"gpt-5.2":       {{in: 1.75e-6, read: 0.175e-6, out: 14e-6}},
	"gpt-5.2-pro":   {{in: 21e-6, out: 168e-6}},

	"gemini-4-carbon":       {{in: 4e-6, read: 0.2e-6, out: 20e-6}, {from: writes, in: 4e-6, read: 0.2e-6, write: 5e-6, out: 20e-6}},
	"gemini-4-neon":         {{in: 3e-6, read: 0.15e-6, out: 15e-6}, {from: writes, in: 3e-6, read: 0.15e-6, write: 3.75e-6, out: 15e-6}},
	"gemini-4-hydrogen":     {{in: 1.5e-6, read: 0.075e-6, out: 7.5e-6}, {from: writes, in: 1.5e-6, read: 0.075e-6, write: 1.875e-6, out: 7.5e-6}},
	"gemini-helium":         {{in: 1.5e-6, read: 0.075e-6, out: 7.5e-6}, {from: writes, in: 1.5e-6, read: 0.075e-6, write: 1.875e-6, out: 7.5e-6}},
	"gemini-3.8-flash":      {{in: 0.75e-6, read: 0.075e-6, out: 3.75e-6}, {from: dearer, in: 1.5e-6, read: 0.15e-6, out: 7.5e-6}},
	"gemini-3.6-flash":      {{in: 0.75e-6, read: 0.075e-6, out: 3.75e-6}, {from: dearer, in: 1.5e-6, read: 0.15e-6, out: 7.5e-6}},
	"gemini-3.5-flash-lite": {{in: 0.3e-6, read: 0.03e-6, out: 2.5e-6}},
	"gemini-3.1-flash-lite": {{in: 0.25e-6, read: 0.025e-6, out: 1.5e-6}},
	"gemini-3-flash":        {{in: 0.5e-6, read: 0.05e-6, out: 3e-6}},
	"gemini-2.5-flash-lite": {{in: 0.1e-6, read: 0.01e-6, out: 0.4e-6}},

	"gemini-transcribe-1": {{in: 1.25e-6, out: 7.5e-6}},

	geminiSpeaker: {{in: 0.5e-6, out: 9e-6}, {from: dearer, in: 1e-6, out: 18e-6}},
}

// longInput is how many tokens a request to OpenAI may have before all of it costs more.
const longInput = 272_000

// Cost is what a call cost by the public prices of its time, in dollars, and whether that is
// known. It is not with a subscription, at OpenRouter, where it goes by who has the model, with
// a compatible provider, for a model that is not in rates, and without a count of both the
// input and the output, since there is always some of either.
func (t Target) Cost(u Usage, at time.Time) (dollars float64, known bool) {
	switch {
	case t.Provider != ProviderOpenAI && t.Provider != ProviderGemini,
		t.Provider == ProviderOpenAI && u.Input > longInput,
		u.Input <= 0, u.Output <= 0:
		return 0, false
	}
	for _, r := range slices.Backward(rates[dated.ReplaceAllString(t.Model, "")]) {
		if !at.Before(r.from) {
			return float64(u.Input-u.Cached-u.Written)*r.in + float64(u.Cached)*cmp.Or(r.read, r.in) +
				float64(u.Written)*cmp.Or(r.write, r.in) + float64(u.Output)*r.out, true
		}
	}
	return 0, false
}
