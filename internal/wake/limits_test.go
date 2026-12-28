package wake

import (
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

// The smallest model that may be connected holds all that an agent always has
// before it, with a full list written in Chinese, and then as much of the
// conversation as one of its summaries leaves. When this fails, the instructions have
// grown: raise models.SmallestContext, or shorten them.
func TestTheSmallestContextHoldsAnAgent(t *testing.T) {
	t.Parallel()
	for _, language := range prompt.Languages {
		for _, of := range []struct{ room, sees bool }{{}, {room: true}, {sees: true}, {room: true, sees: true}} {
			room := of.room
			w := &wake{agent: agents.Agent{Room: room}, voice: prompt.Voice{
				KnowsCoding: true, SeesAgentless: of.sees,
				Language: language, Name: "Ferney", User: "Kim", Address: "Captain", Bio: strings.Repeat("记", agents.MaxBio), HomeZone: "Asia/Shanghai", About: strings.Repeat("Dry wit. ", 50), InRoom: room, Coders: true, MeetsOthers: true, MeetsCoders: true, Search: true, Speaks: true, Draws: true, MaxFile: 1 << 30,
				Others: []rooms.Person{{Name: "Ada", About: "Paints."}, {Name: "Voltaire", About: "Writes letters."}},
				Spaces: []spacetools.Place{{Name: "Laptop", Default: true}, {Name: "Atelier", Own: true}},
			}, model: llm.Target{Context: models.SmallestContext}}
			fixed := w.voice.Fixed(timeline.Context{System: w.voice.Say("system"), Memory: strings.Repeat("记", memory.MaxList), Tools: w.definitions()})
			most, keep := w.limits()
			// Beside what is kept there are summaries, half as long together.
			if begins := fixed + keep + keep/2; begins > most {
				t.Errorf("%s, room %v: a context begins with %d tokens, and is too long with %d", language, room, begins, most)
			}
			if most+w.model.Reply() > models.SmallestContext*9/10 {
				t.Errorf("no room for what is longer than it was taken for: %d and %d", most, w.model.Reply())
			}
			t.Logf("%s, room %v, sees rooms without an agent %v: %d fixed, and %d left", language, room, of.sees, fixed, most-fixed-keep-keep/2)
		}
	}
}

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
