package llm

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// efforts are the levels of reasoning effort there are, the least first. A list may name
// others that are no levels of a model but ways in which some program works with it.
var efforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

// IsEffort reports whether it is one of them.
func IsEffort(effort string) bool { return slices.Contains(efforts, effort) }

// Efforts are the levels to offer for a provider's models where its list does not say
// which of them a model takes.
func Efforts(provider string) []string {
	if OnlySpeaks(provider) {
		return nil
	}
	if CompatibleAPI(provider) == APIAnthropic {
		provider = ProviderAnthropic
	}
	switch provider {
	case ProviderAnthropic, ProviderOpenAI:
		return []string{"low", "medium", "high", "xhigh", "max"}
	case ProviderGemini:
		return []string{"low", "medium", "high"}
	}
	if IsCompatible(provider) {
		// No such server says which it takes, and some models have the highest, Kimi's for one.
		// One that is refused is told of by its own kind of error.
		return []string{"none", "low", "medium", "high", "xhigh", "max"}
	}
	return []string{"none", "low", "medium", "high"}
}

// levels are those of a model as a list has them, by their names or as objects with one.
// What is neither counts as not said: nobody shall be without the whole list because of it.
type levels struct {
	// there means that the list has something for them, if only null.
	there bool
	// named is nil where it does not name any.
	named []string
}

func (l *levels) UnmarshalJSON(b []byte) error {
	l.there = true
	var names []string
	if json.Unmarshal(b, &names) != nil {
		var objects []struct {
			Effort string `json:"effort"`
		}
		if json.Unmarshal(b, &objects) != nil {
			return nil //nolint:nilerr // see above
		}
		names = []string{}
		for _, o := range objects {
			names = append(names, o.Effort)
		}
	}
	if names != nil {
		l.named = slices.DeleteFunc(slices.Clone(efforts), func(e string) bool { return !slices.Contains(names, e) })
	}
	return nil
}

// or returns what the list names, or else the others.
func (l levels) or(others []string) []string {
	if l.named == nil {
		return others
	}
	return l.named
}

// refusesEffort reports whether a refused request was refused for its effort. Every
// provider says that in its own way.
func refusesEffort(err *Error) bool {
	if we, ok := errors.AsType[*wireError](err); ok && strings.Contains(we.param, "effort") {
		return true
	}
	said := strings.ToLower(err.Error())
	return slices.ContainsFunc([]string{
		"effort", "thinking level", "thinking_level", "thinkinglevel", "support thinking", "support reasoning", "reasoning is mandatory",
		"invalid reasoning value", // Ollama's, from before it took the highest
	}, func(s string) bool { return strings.Contains(said, s) })
}
