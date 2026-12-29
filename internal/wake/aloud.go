package wake

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/timeline"
	"github.com/letterati/letterati/internal/voices"
)

// errUnspoken means that a call of say can be carried out but for the speech, which has yet
// to be made: whoever returns it has not done anything.
type errUnspoken struct{ words string }

func (*errUnspoken) Error() string { return "what is said aloud has yet to be spoken" }

// answerAloud is answer for a call that may say something aloud. To make speech takes its
// time and costs money, so all of work is done first as if it was there, to see whether
// anything is in the way, and taken back. Then the speech is made without a transaction, and
// the work done with it, which asks everything anew. When the core stops in between,
// closeCalls says that nothing was done: it may have been paid for, but nobody has heard it,
// and to say it once more is the agent's to decide. When no speech comes of it nothing is
// said at all: the words are never sent as text in its place.
func (w *wake) answerAloud(c llm.ToolCall, work func(tx pgx.Tx, t *timeline.Writer) (string, bool, error)) error {
	w.speech = nil
	err := w.answer(c, work)
	yet, is := errors.AsType[*errUnspoken](err)
	if !is {
		return err
	}
	speech, problem, err := w.r.Voices.Speak(w.ctx, w.agent.ID, yet.words)
	if err != nil {
		return err
	}
	if problem != "" {
		return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return w.voice.Unspoken(problem), false, nil })
	}
	w.speech = &speech
	defer func() { w.speech = nil }()
	return w.answer(c, work)
}

// spoken is what a recording is as a part of its message, once there is one.
func (w *wake) spoken(tx pgx.Tx) ([]events.File, error) {
	if w.speech == nil {
		return nil, nil
	}
	f, err := w.taken(tx, w.speech.File)
	if err != nil {
		return nil, err
	}
	f[0].Voice, f[0].Length = events.VoiceSaid, w.speech.Length.Milliseconds()
	return f, nil
}

// unspeakable is why some texts cannot be said aloud together, or empty.
func (w *wake) unspeakable(all []saying) string {
	text := aloud(all)
	switch {
	case !w.voice.Speaks:
		return voices.ProblemNone
	case slices.ContainsFunc(all[1:], func(one saying) bool { return one.quote != 0 }):
		return prompt.UnspokenQuotes
	case strings.Contains(text, "<emoji"):
		return prompt.UnspokenEmoji
	case voices.Unreadable(text):
		return prompt.UnspokenRich
	case utf8.RuneCountInString(text) > voices.MaxWords:
		return prompt.UnspokenWords
	}
	return ""
}

// aloud are texts as they are said in one voice message.
func aloud(all []saying) string {
	var out []string
	for _, one := range all {
		out = append(out, one.text)
	}
	return strings.Join(out, "\n")
}
