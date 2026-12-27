package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/telegram/telegramtest"
)

// content is what is read of a file.
func content(t *testing.T, open func(context.Context) (io.ReadCloser, int64, error)) string {
	t.Helper()
	if open == nil {
		return ""
	}
	r, _, err := open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestStickersAndCustomEmoji(t *testing.T) {
	s, tg, c := served(t)
	for _, id := range []string{"f1", "f2", "f3", "t2", "t3"} {
		s.Put(id, "of "+id)
	}
	still := map[string]any{"file_id": "f1", "file_unique_id": "u1", "emoji": "😽", "set_name": "cats", "thumbnail": map[string]any{"file_id": "t1"}}
	animated := map[string]any{"file_id": "f2", "file_unique_id": "u2", "is_animated": true, "thumbnail": map[string]any{"file_id": "t2"}}
	video := map[string]any{"file_id": "f3", "file_unique_id": "u3", "is_video": true, "custom_emoji_id": "77", "emoji": "👋", "thumbnail": map[string]any{"file_id": "t3"}}
	of := func(with map[string]any) im.Incoming {
		t.Helper()
		raw, err := json.Marshal(telegramtest.Private(1, 7, with))
		if err != nil {
			t.Fatal(err)
		}
		m, ok := tg.incoming(token, user{}, raw)
		if !ok {
			t.Fatalf("%v says nothing", with)
		}
		return m
	}
	for _, one := range []struct {
		sent map[string]any
		want string
	}{
		{still, "{static 😽 telegram u1  cats} sticker.webp f1: of f1, "},
		{animated, "{animated  telegram u2  } sticker.tgs f2: of f2, of t2"},
		{video, "{video 👋 telegram u3 77 } sticker.webm f3: of f3, of t3"},
	} {
		m := of(map[string]any{"sticker": one.sent})
		if len(m.Files) != 1 || m.Files[0].Sticker == nil || m.Other {
			t.Fatalf("%+v", m)
		}
		f := m.Files[0]
		is := *f.Sticker
		if got := fmt.Sprintf("{%s %s %s %s %s %s} %s %s: %s, %s", is.Format, is.Emoji, is.Platform, is.UniqueID, is.EmojiID, is.Set, f.Name, f.Sent, content(t, f.Open), content(t, f.Still)); got != one.want {
			t.Errorf("%s, not %s", got, one.want)
		}
	}

	// Where custom emoji stand is counted in UTF-16, and only those that Telegram tells of
	// are any.
	text := `😀 a👋b <emoji id="5">x</emoji>` + "\U0001F468\u200d\U0001F469"
	at := func(offset, length int, id string) map[string]any {
		return map[string]any{"type": "custom_emoji", "offset": offset, "length": length, "custom_emoji_id": id}
	}
	for _, field := range []string{"text", "caption"} {
		entities := map[string]string{"text": "entities", "caption": "caption_entities"}[field]
		with := map[string]any{field: text, entities: []any{at(31, 5, "88"), map[string]any{"type": "bold", "offset": 0, "length": 3}, at(4, 2, "77"), at(5, 1, "9"), at(200, 2, "9"), at(0, 2, "no id")}}
		if field == "caption" {
			with["sticker"] = still
		}
		m := of(with)
		if want := `😀 a<emoji id="77">👋</emoji>b < emoji id="5">x</emoji><emoji id="88">` + "\U0001F468\u200d\U0001F469</emoji>"; m.Text != want {
			t.Errorf("%s: %q, not %q", field, m.Text, want)
		}
	}

	// Of a reaction Telegram tells the id alone.
	s.React(token, map[string]any{"id": 7, "type": "private"}, 90, 7, "❤", "77")
	done := errors.New("enough")
	if err := tg.Receive(t.Context(), c, func(_ context.Context, came []im.Incoming, _ string) error {
		if len(came) != 1 || came[0].Reacted == nil || came[0].Reacted.Message != "7:90" || !slices.Equal(came[0].Reacted.All, []string{"❤", `<emoji id="77"></emoji>`}) {
			t.Errorf("%+v", came)
		}
		return done
	}); !errors.Is(err, done) {
		t.Error(err)
	}

	s.Next("getCustomEmojiStickers", telegramtest.Answer([]any{still, video}))
	if all, err := tg.CustomEmoji(t.Context(), c, []string{"77", "88"}); err != nil || len(all) != 1 || all[0].Sticker.EmojiID != "77" {
		t.Errorf("%+v, %v", all, err)
	}
}

func TestSendStickersAndCustomEmoji(t *testing.T) {
	s, tg, c := served(t)
	last := func() telegramtest.Call { all := s.Sent(token); return all[len(all)-1] }
	s.Put("f1", "a cat")
	sticker := func(sent string) *im.Upload {
		return &im.Upload{
			File: events.File{Name: "cat", Type: "image/webp", Size: 5, Sticker: &events.Sticker{Format: events.StickerStatic}}, Sent: sent,
			Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("a cat")), nil },
		}
	}
	for _, one := range []struct {
		sent, file string
		want       im.Answer
	}{
		{"f1", "", im.Answer{Outcome: im.Sent, ID: "7:1001", Sent: "f1"}},
		{"", "a cat", im.Answer{Outcome: im.Sent, ID: "7:1002", Sent: "new"}},
		{"gone", "a cat", im.Answer{Outcome: im.Sent, ID: "7:1003", Sent: "new"}}, // it is not known by that any more
	} {
		if a := tg.Send(t.Context(), c, im.Outgoing{To: "7", ReplyTo: "7:90", File: sticker(one.sent)}); !reflect.DeepEqual(a, one.want) || last().Method != "sendSticker" || last().File != one.file || last().Params["reply_parameters"] == nil {
			t.Errorf("%q: %+v, %+v", one.sent, a, last())
		}
	}
	// What Telegram does not take for a sticker arrives as a file, and it says so by nothing else.
	message := map[string]any{"message_id": 5, "chat": map[string]any{"id": 7}, "document": map[string]any{"file_id": "d"}}
	s.Next("sendSticker", telegramtest.Answer(message))
	if a := tg.Send(t.Context(), c, im.Outgoing{To: "7", File: sticker("")}); a.Outcome != im.Sent || !a.Astray.Sticker {
		t.Errorf("%+v", a)
	}

	if a := tg.React(t.Context(), c, im.Reaction{To: "7", Message: "7:90", Emoji: `<emoji id="77">👋</emoji>`}); a.Outcome != im.Sent || fmt.Sprint(last().Params["reaction"]) != "[map[custom_emoji_id:77 type:custom_emoji]]" {
		t.Errorf("%+v, %+v", a, last())
	}

	text := im.Outgoing{To: "7", Text: `**Hi** <emoji id="77">👋</emoji>|<emoji id="88">🌵</emoji>`}
	if a := tg.Send(t.Context(), c, text); a.Outcome != im.Sent || len(a.Astray.Emoji) > 0 || last().Text() != "**Hi** ![👋](tg://emoji?id=77)|![🌵](tg://emoji?id=88)" {
		t.Errorf("%+v, %s", a, last().Text())
	}
	delete(message, "document")
	message["rich_message"] = map[string]any{"blocks": []any{map[string]any{"text": []any{"Hi 👋|", map[string]any{"custom_emoji_id": "88"}}}}}
	s.Next("sendRichMessage", telegramtest.Answer(message))
	if a := tg.Send(t.Context(), c, text); a.Outcome != im.Sent || !reflect.DeepEqual(a.Astray.Emoji, []string{"77"}) {
		t.Errorf("%+v", a)
	}
	s.Next("sendRichMessage", telegramtest.Refuse(400, "Bad Request: DOCUMENT_INVALID", 0))
	if a := tg.Send(t.Context(), c, text); a.Outcome != im.Sent || !reflect.DeepEqual(a.Astray.Emoji, []string{"77", "88"}) || last().Text() != "**Hi** 👋|🌵" {
		t.Errorf("%+v, %s", a, last().Text())
	}
}
