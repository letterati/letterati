package telegram

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/wire"
)

// sticker is one in a message, or the one that a custom emoji is.
type sticker struct {
	attached
	UniqueID  string    `json:"file_unique_id"`
	Emoji     string    `json:"emoji"`
	Set       string    `json:"set_name"`
	EmojiID   string    `json:"custom_emoji_id"`
	Animated  bool      `json:"is_animated"`
	Video     bool      `json:"is_video"`
	Thumbnail *attached `json:"thumbnail"`
}

// sticker is one as a file. Telegram tells what one is by its flags, and has a still
// picture of most that move.
func (t *Telegram) sticker(token string, s sticker) im.Attachment {
	is := events.Sticker{Format: events.StickerStatic, Emoji: s.Emoji, Platform: Platform, UniqueID: s.UniqueID, Set: s.Set}
	if events.IsEmojiID(s.EmojiID) {
		is.EmojiID = s.EmojiID
	}
	switch {
	case s.Animated:
		is.Format = events.StickerAnimated
	case s.Video:
		is.Format = events.StickerVideo
	}
	out := im.Attachment{Name: "sticker" + endings[is.Format], Sticker: &is, Sent: s.ID, Open: func(ctx context.Context) (io.ReadCloser, int64, error) {
		return t.open(ctx, token, s.attached)
	}}
	if still := s.Thumbnail; is.Format != events.StickerStatic && still != nil && still.ID != "" {
		out.Still = func(ctx context.Context) (io.ReadCloser, int64, error) { return t.open(ctx, token, *still) }
	}
	return out
}

// endings are those by which Telegram knows the formats that it takes.
var endings = map[string]string{events.StickerStatic: ".webp", events.StickerAnimated: ".tgs", events.StickerVideo: ".webm"}

// maxAsked is how many custom emoji may be asked for at once.
const maxAsked = 200

// CustomEmoji asks for the stickers that custom emoji are. Telegram tells nothing of an id
// that it does not know, and of the others in no certain order.
func (t *Telegram) CustomEmoji(ctx context.Context, c im.Connection, ids []string) ([]im.Attachment, error) {
	var out []im.Attachment
	for some := range slices.Chunk(ids, maxAsked) {
		var all []sticker
		if err := t.call(ctx, string(c.Credential), "getCustomEmojiStickers", map[string]any{"custom_emoji_ids": some}, &all); err != nil {
			return nil, trouble(err)
		}
		for _, s := range all {
			if s.ID != "" && slices.Contains(some, s.EmojiID) {
				out = append(out, t.sticker(string(c.Credential), s))
			}
		}
	}
	return out, nil
}

// words is a text as a message has it: with a tag for each custom emoji that Telegram
// says there is, and whatever else looks like one broken up.
func words(text string, entities []entity) string {
	units, at := utf16.Encode([]rune(text)), 0
	entities = slices.DeleteFunc(slices.Clone(entities), func(e entity) bool { return e.Type != "custom_emoji" || !events.IsEmojiID(e.Emoji) })
	slices.SortStableFunc(entities, func(a, b entity) int { return cmp.Compare(a.Offset, b.Offset) })
	var b strings.Builder
	for _, e := range entities {
		if e.Offset < at || e.Length <= 0 || e.Offset > len(units) || e.Length > len(units)-e.Offset {
			continue
		}
		b.WriteString(events.Untagged(string(utf16.Decode(units[at:e.Offset]))))
		at = e.Offset + e.Length
		b.WriteString(events.EmojiTag(e.Emoji, string(utf16.Decode(units[e.Offset:at]))))
	}
	b.WriteString(events.Untagged(string(utf16.Decode(units[at:]))))
	return b.String()
}

// rich is a text as Telegram reads it in the Markdown of a rich message. What is in it as a
// picture is escaped before that, and so is nothing but this one.
func rich(text string) string {
	return events.EachEmoji(im.Paragraphs(text), func(id, emoji string) string {
		return "![" + emoji + "](tg://emoji?id=" + id + ")"
	})
}

// astray are the custom emoji of a text that are not in the message that came of it. The
// Premium of the bot's owner decides whether they are, and Telegram says nothing when it
// makes plain ones of them. blocks is what the message has instead of the text.
func astray(text string, blocks json.RawMessage) []string {
	var there []string
	for _, m := range arrived.FindAllSubmatch(blocks, -1) {
		there = append(there, string(m[1]))
	}
	return slices.DeleteFunc(events.EmojiIDs(text), func(id string) bool { return slices.Contains(there, id) })
}

// arrived finds the custom emoji in the blocks of a rich message, which nest in many ways.
var arrived = regexp.MustCompile(`"custom_emoji_id"\s*:\s*"([^"]*)"`)

// stick sends a sticker, by what the bot calls the file, or else by uploading it: that takes
// no set. When Telegram does not want what it is called, nothing was sent. What it does not
// take for a sticker goes out as a file without a word about it.
func (t *Telegram) stick(ctx context.Context, c im.Connection, f *im.Upload, fields map[string]string) im.Answer {
	answer := im.Answer{Outcome: im.Refused, Reason: im.ReasonRejected}
	if f.Sent != "" {
		by := map[string]any{"sticker": f.Sent}
		for name, value := range fields {
			by[name] = value
		}
		if reply, ok := by["reply_parameters"].(string); ok {
			by["reply_parameters"] = json.RawMessage(reply)
		}
		answer = t.send(ctx, c, "sendSticker", by)
	}
	if rejected(answer) {
		answer = t.send(ctx, c, "sendSticker", wire.Form{Fields: fields, File: "sticker", Name: "sticker" + ending(f), Size: f.Size, Open: f.Open})
	}
	answer.Astray.Sticker = answer.Outcome == im.Sent && answer.Sent == ""
	return answer
}

// ending is that of a sticker's file. A picture may also be one of the other kinds that
// Telegram takes for a sticker.
func ending(f *im.Upload) string {
	if f.Type == "image/png" {
		return ".png"
	}
	return endings[f.Sticker.Format]
}
