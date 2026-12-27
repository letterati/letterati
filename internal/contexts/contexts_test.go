package contexts

import (
	"slices"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/timeline"
)

// Whoever looks for what an agent used so much for goes by this.
func TestHowTheCacheWasUsed(t *testing.T) {
	told := func(input, read, written int64) llm.Usage {
		return llm.Usage{Input: input, Cached: read, Written: written, WrittenReported: true}
	}
	reads := func(input, read int64) llm.Usage { return llm.Usage{Input: input, Cached: read} }
	silent := llm.Usage{Input: 8000, CachedUnreported: true}
	put := func(digest, before string) *timeline.Sent { return &timeline.Sent{Digest: digest, Before: before} }
	const claude, gpt = llm.ProviderAnthropic, llm.ProviderOpenAI
	for _, c := range []struct {
		name        string
		before, now Call
		after       time.Duration
		state, why  string
		expected    int64
	}{
		{"all of it", Call{Target: llm.Target{Provider: gpt, Model: "m"}, Usage: told(8000, 5000, 2000)}, Call{Target: llm.Target{Provider: gpt, Model: "m"}, Usage: told(8800, 6500, 500)}, time.Minute, CacheHit, "", 7000},
		{"some", Call{Usage: told(8000, 5000, 2000)}, Call{Usage: told(8800, 6200, 500)}, time.Minute, CachePartial, WhyProvider, 7000},
		{"nothing", Call{Usage: told(8000, 5000, 2000)}, Call{Usage: told(8800, 0, 8000)}, time.Minute, CacheMiss, WhyProvider, 7000},
		// Without the writes it is an estimate.
		{"writes that nobody tells", Call{Usage: reads(8000, 5000)}, Call{Usage: reads(8800, 7100)}, time.Minute, CachePartial, WhyProvider, 8000},
		{"reads that nobody tells", Call{Usage: told(8000, 5000, 2000)}, Call{Usage: silent}, time.Minute, CacheUnknown, WhyUnreported, 7000},
		{"nothing was counted", Call{Usage: told(8000, 5000, 2000)}, Call{}, time.Minute, CacheUnknown, WhyUnreported, 7000},
		{"nothing was counted before", Call{}, Call{Usage: reads(8000, 0)}, time.Minute, CacheUnknown, WhyNotCounted, 0},
		{"too short to be kept", Call{Usage: told(900, 0, 0)}, Call{Usage: told(1000, 0, 0)}, time.Minute, CacheUnknown, WhyNotCached, 0},
		{"another model", Call{Target: llm.Target{Provider: claude, Model: "a"}, Usage: told(8000, 0, 8000)}, Call{Target: llm.Target{Provider: claude, Model: "b"}, Usage: told(8800, 0, 8800)}, time.Hour, CacheMiss, WhyModel, 8000},
		{"too late", Call{Target: llm.Target{Provider: claude}, Usage: told(8000, 0, 8000)}, Call{Target: llm.Target{Provider: claude}, Usage: told(8800, 3000, 5800)}, 6 * time.Minute, CachePartial, WhyExpired, 8000},
		{"late where nobody says how long", Call{Target: llm.Target{Provider: gpt}, Usage: told(8000, 0, 8000)}, Call{Target: llm.Target{Provider: gpt}, Usage: told(8800, 0, 8800)}, 6 * time.Hour, CacheMiss, WhyProvider, 8000},
		{"in other words", Call{Sent: put("a", ""), Usage: told(8000, 0, 8000)}, Call{Sent: put("c", "b"), Usage: told(8800, 3000, 5000)}, time.Minute, CachePartial, WhyChanged, 8000},
		{"in the same words", Call{Sent: put("a", ""), Usage: told(8000, 0, 8000)}, Call{Sent: put("c", "a"), Usage: told(8800, 3000, 5000)}, time.Minute, CachePartial, WhyProvider, 8000},
		{"a summary", Call{Target: llm.Target{Provider: claude}, Usage: told(8000, 0, 8000)}, Call{Kind: timeline.KindSummary, Target: llm.Target{Provider: claude}, Usage: told(8800, 3000, 5000)}, time.Minute, CachePartial, WhyNoTools, 8000},
	} {
		c.now.At = c.before.At.Add(c.after)
		if got := Judge(&c.before, c.now); got.State != c.state || got.Why != c.why || got.Expected != c.expected {
			t.Errorf("%s: %+v, want %s %s %d", c.name, got, c.state, c.why, c.expected)
		}
	}
	if got := Judge(nil, Call{Usage: reads(8000, 0)}); got.State != CacheFirst {
		t.Errorf("the first: %+v", got)
	}
}

func TestSizesAddUp(t *testing.T) {
	for _, c := range []struct {
		in    []int64
		total int64
		want  []int64
	}{
		{[]int64{100, 300}, 800, []int64{200, 600}},
		{[]int64{1, 1, 1}, 10, []int64{4, 3, 3}},
		{[]int64{7, 3, 2}, 100, []int64{58, 25, 17}},
		{[]int64{5, 6}, 0, []int64{5, 6}},
	} {
		var parts []Size
		for _, n := range c.in {
			parts = append(parts, Size{Tokens: n})
		}
		var got []int64
		for _, p := range scale(parts, c.total) {
			got = append(got, p.Tokens)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%v as %d: %v, want %v", c.in, c.total, got, c.want)
		}
	}
}
