package contexts

import (
	"time"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/timeline"
)

// How a call used the provider's cache.
const (
	CacheFirst   = "first" // the first in its context, which there is nothing to judge by
	CacheHit     = "hit"
	CachePartial = "partial" // it read some of what it should have
	CacheMiss    = "miss"    // it read nothing of that
	CacheUnknown = "unknown"
)

// Why it is unknown.
const (
	WhyUnreported = "unreported" // the provider did not say what was read
	WhyNotCached  = "not_cached" // the call before left nothing there to read
	WhyNotCounted = "not_counted"
)

// Why it read less than it should have: the first of these that holds.
const (
	WhyModel    = "model"    // another model was asked, or another provider
	WhyExpired  = "expired"  // it is longer ago than the provider is known to keep it
	WhyChanged  = "changed"  // what was sent before was put in other words, or without a picture
	WhyNoTools  = "no_tools" // a summary was asked for, without tools
	WhyProvider = "provider" // none of them
)

// hitShare is how much of what a call should have read it has to read for a hit, in
// tenths. The providers keep whole blocks, so the last piece is always missing.
const hitShare = 9

// How long Anthropic keeps what internal/llm marks for it: the entries of a context for
// five minutes, and its system prompt for an hour. Nobody else says it, so nothing is
// taken for expired there.
const (
	entriesKept = 5 * time.Minute
	systemKept  = time.Hour
)

// Use is how a call used the cache.
type Use struct {
	State string
	// Why is empty for a hit and for the first.
	Why string
	// Expected is how much it should have read: what the call before read there and
	// wrote there. Where the provider does not say what was written, it is an estimate:
	// all of the input but the note at its end.
	Expected int64
	// Before is the model that the call before asked, for WhyModel, and Kept how long
	// the cache lasts, for WhyExpired.
	Before llm.Target
	Kept   time.Duration
}

// Judge tells how a call used the cache, by the one before it in its context; nil for the
// first. A context only grows, so what was sent before is sent again. It is the only
// judge there is: the timeline and the page of the contexts both ask it.
func Judge(before *Call, call Call) Use {
	if before == nil {
		return Use{State: CacheFirst}
	}
	is, was := call.Usage, before.Usage
	told := was.WrittenReported && !was.CachedUnreported
	var u Use
	if told {
		u.Expected = was.Cached + was.Written
	}
	changed := !call.Target.Same(before.Target)
	switch {
	case is.Input == 0 || is.CachedUnreported:
		u.State, u.Why = CacheUnknown, WhyUnreported
	case was.Input == 0:
		u.State, u.Why = CacheUnknown, WhyNotCounted
	case told && u.Expected == 0 && !changed && is.Cached == 0:
		u.State, u.Why = CacheUnknown, WhyNotCached // too short to be kept, for one
	}
	if u.State != "" {
		return u
	}
	if u.Expected == 0 {
		u.Expected = max(was.Input-int64(prompt.NoteTokens(before.Now)), 0)
	}
	switch {
	case is.Cached*10 >= u.Expected*hitShare:
		u.State = CacheHit
		return u
	case is.Cached > 0:
		u.State = CachePartial
	default:
		u.State = CacheMiss
	}
	since := call.At.Sub(before.At)
	claude := call.Target.Provider == llm.ProviderAnthropic
	switch {
	case changed:
		u.Why, u.Before = WhyModel, before.Target
	case claude && since > entriesKept:
		u.Why, u.Kept = WhyExpired, entriesKept
		if since > systemKept {
			u.Kept = systemKept
		}
	case call.Sent != nil && before.Sent != nil && call.Sent.Before != before.Sent.Digest:
		u.Why = WhyChanged
	case claude && call.Kind == timeline.KindSummary:
		// With another choice of tools it reads no more than the system prompt.
		u.Why = WhyNoTools
	default:
		u.Why = WhyProvider
	}
	return u
}
