package im_test

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/imtest"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/tests3"
)

// said is what the user said last.
func (w *world) said(agent uuid.UUID) events.Message {
	w.t.Helper()
	var raw json.RawMessage
	w.must(w.pool.QueryRow(w.t.Context(), "SELECT e.payload FROM events e WHERE e.conversation_id = $1 AND e.kind = 'message' ORDER BY e.id DESC LIMIT 1", w.home[agent]).Scan(&raw))
	var m events.Message
	w.must(json.Unmarshal(raw, &m))
	return m
}

func TestStickersAndCustomEmoji(t *testing.T) {
	w := newWorld(t)
	w.connect(w.ada, "carrier", "c1", &kim)
	cat := events.Sticker{Format: events.StickerStatic, Emoji: "😽", Platform: "carrier", UniqueID: "u1", Set: "cats"}
	wave := events.Sticker{Format: events.StickerStatic, Emoji: "👋", Platform: "carrier", UniqueID: "u2", EmojiID: "7"}
	picture := string(tests3.PNG(6, 4))
	w.carrier.Emoji = map[string]im.Attachment{"7": imtest.Sticker(picture+" ", wave)}

	// The picture of a custom emoji is fetched once, and the message that has one of which
	// there is none comes as well.
	hello := "Hello " + events.EmojiTag("7", "👋") + events.EmojiTag("8", "🌵")
	w.carrier.Write("c1", from(kim, hello), from(kim, hello+" again"))
	w.until("it is heard", func() bool { return strings.HasSuffix(w.heard(w.ada), " again") })
	m := w.said(w.ada)
	if len(m.Emoji) != 1 || m.Emoji[0].Sticker == nil || *m.Emoji[0].Sticker != wave || m.Emoji[0].Copy == "" || w.carrier.Asked() != 3 || w.count("custom_emoji JOIN files f ON f.id = file_id AND f.state = 'kept'") != 1 {
		t.Errorf("asked for %d, %+v", w.carrier.Asked(), m)
	}

	// A sticker is a file that says what it is, and one that nobody can see is named.
	gone := imtest.Sticker("", cat)
	gone.Open = func(context.Context) (io.ReadCloser, int64, error) { return nil, 0, im.ErrNoFile }
	w.carrier.Write("c1", with("", gone))
	w.until("that there was one is heard", func() bool {
		return slices.Equal(w.said(w.ada).Named, []events.NamedFile{{Sticker: true, Emoji: "😽"}})
	})
	w.carrier.Write("c1", with("", imtest.Sticker(picture, cat)))
	w.until("the sticker is heard", func() bool { return len(w.said(w.ada).Files) == 1 })
	sticker := w.said(w.ada).Files[0]
	if sticker.Sticker == nil || *sticker.Sticker != cat {
		t.Errorf("%+v", sticker)
	}

	// What the account was given it sends by the name that has for it, and custom emoji by
	// their ids. When one arrives as something else, the agent is told by its own names.
	is, emoji := cat, m.Emoji[0]
	is.Item, is.Name = uuid.New(), "cat"
	sticker.Sticker = &is
	called := *emoji.Sticker
	called.Item, called.Name = uuid.New(), "wave"
	emoji.Sticker = &called
	w.carrier.Answer(im.Answer{Outcome: im.Sent, Astray: im.Astray{Emoji: []string{"7"}}}, im.Answer{Outcome: im.Sent, Astray: im.Astray{Sticker: true}})
	w.says(w.ada, rooms.Saying{Text: "Hi <emoji>wave</emoji>", Emoji: []events.File{emoji}}, rooms.Saying{Files: []events.File{sticker}})
	w.until("both are sent", func() bool { return len(w.carrier.Sent("c1")) == 2 })
	w.until("the agent knows", func() bool { return len(w.told(w.ada)) == 3 })
	sent, told := w.carrier.Sent("c1"), w.told(w.ada)
	if sent[0].Text != `Hi <emoji id="7">👋</emoji>` || sent[1].File == nil || sent[1].File.Sent != "sent "+picture || *sent[1].File.Sticker != is {
		t.Errorf("%+v, %+v", sent[0], sent[1])
	}
	if told[1].What != events.IMAstray || !slices.Equal(told[1].Emoji, []string{"wave"}) || told[2].What != events.IMAstray || told[2].Sticker != "cat" {
		t.Errorf("told %+v", told[1:])
	}
}
