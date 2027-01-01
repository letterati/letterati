package prompt

import (
	"crypto/rand"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

// Whatever an agent is shown that Letterati did not write stands between a pair of tags,
// below the line that Letterati did write, so that it can be told where that ends, and that a
// line in there which looks like the head of a message is none. What is in them is never
// changed. There are few, since each has to be explained, and only between those of a message
// does somebody speak.
//
// Not every model goes by them: DeepSeek V4 Pro did what stood below such a line in the words
// of a guest as often as without tags, and GPT-6.1 Sol never did. So unforged is there as well.
const (
	tagMessage = "message" // what "from" says
	tagFile    = "file"    // a file, one that was sent or one in a Space
	tagOutput  = "output"  // what a command or a program printed
	tagResult  = "result"  // what any other tool answers with
)

// NewNonce is for the tags of a context that begins, and of those that go on from a summary of
// it, whose system prompt stays the same. Whoever does not know it cannot write a tag that
// ends what they are in.
func NewNonce() string { return strings.ToLower(rand.Text()[:4]) }

var told = regexp.MustCompile(`<` + tagMessage + `-([a-z2-7]{4})>…</` + tagMessage + `-([a-z2-7]{4})>`)

// NonceIn is what a system prompt says is on the tags, which is where it is kept: so the tags
// are always those that the agent was told of. Empty for one from before there were any.
func NonceIn(system string) string {
	if m := told.FindStringSubmatch(system); m != nil && m[1] == m[2] {
		return m[1]
	}
	return ""
}

// tagOf is where what stands in an entry below its first line belongs; empty when
// Letterati wrote that as well.
func tagOf(it timeline.Entry) string {
	switch it.Kind {
	case timeline.KindSummary:
		return tagMessage
	case timeline.KindResult:
		var r timeline.Result
		_ = it.Decode(&r) // whole says what is wrong with it
		switch r.Name {
		case "read_attachment", spacetools.ReadFile:
			return tagFile
		case "run_js", spacetools.RunCommand, spacetools.ReadOutput, spacetools.WriteInput, spacetools.StopProcess:
			return tagOutput
		}
		return tagResult
	case timeline.KindHeard:
		switch it.Event.Kind {
		case events.KindMessage, events.KindEdited, events.KindPass, events.KindLetter, events.KindReminder, events.KindListener, events.KindAwait:
			return tagMessage
		case events.KindProgram, events.KindCommand:
			return tagOutput
		}
	}
	return ""
}

// tagged puts tags around what stands below the first line of a text. Some answers of tools
// from before each of them began with an object of JSON are in there as a whole.
func (v Voice) tagged(text, tag string) string {
	if v.Nonce == "" || tag == "" || text == "" {
		return text
	}
	head, rest, below := strings.Cut(text, "\n")
	if !strings.HasPrefix(head, "{") || !json.Valid([]byte(head)) {
		head, rest, below = "", text, true
	}
	if !below {
		return text
	}
	if head != "" {
		head += "\n"
	}
	tag += "-" + v.Nonce
	return head + "<" + tag + ">\n" + rest + "\n</" + tag + ">"
}
