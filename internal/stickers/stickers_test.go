package stickers_test

import (
	"bytes"
	"compress/gzip"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/space/spacetest"
	"github.com/letterati/letterati/internal/stickers"
	"github.com/letterati/letterati/internal/testpg"
	"github.com/letterati/letterati/internal/tests3"
)

func TestALibraryHasNothingTwiceAndLosesNothing(t *testing.T) {
	t.Parallel()
	ctx, pool, c := t.Context(), testpg.Pool(t), clock.NewFake(time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC))
	store, _ := tests3.Files(t, pool, c, 1<<20)
	f := &spacetest.Fixture{T: t, Pool: pool}
	lib, mina, ferney := &stickers.Library{Clock: c}, f.NewAgent(), f.NewAgent()
	file := func(side int) uuid.UUID {
		t.Helper()
		f, err := store.Take(ctx, "sticker.png", -1, bytes.NewReader(tests3.PNG(side, side)))
		if err != nil {
			t.Fatal(err)
		}
		return f.ID
	}
	still := events.Sticker{Format: events.StickerStatic, Emoji: "😽"}
	cat := still
	cat.Platform, cat.UniqueID = "telegram", "AgAD1"
	wink := cat
	wink.EmojiID = "5368324170671202286"
	first := file(100)
	for _, one := range []struct {
		agent uuid.UUID
		name  string
		file  uuid.UUID
		is    events.Sticker
		want  error
	}{
		{mina, "cat", first, cat, nil},
		{mina, "cat", file(101), still, stickers.ErrName},
		{mina, "kitten", file(102), cat, stickers.ErrHas},
		{mina, "kitten", file(100), still, stickers.ErrHas}, // the same picture under another id
		{mina, "wink", file(100), wink, nil},                // as a custom emoji it is another
		{mina, "wink 2", file(103), wink, stickers.ErrHas},
		{mina, "a<b", file(104), still, stickers.NameMarks},
		{mina, "gone", uuid.New(), still, stickers.ErrFile},
		{ferney, "cat", first, cat, nil},
	} {
		if _, err := lib.Add(ctx, pool, one.agent, stickers.New{Name: one.name, File: one.file, Is: one.is}, 0); !errors.Is(err, one.want) {
			t.Errorf("%s: %v, not %v", one.name, err, one.want)
		}
	}

	if err := lib.Rename(ctx, pool, mina, "wink", "cat", 0); !errors.Is(err, stickers.ErrName) {
		t.Errorf("another has the name: %v", err)
	}
	if err := lib.Rename(ctx, pool, mina, "cat", "sleepy cat", 0); err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{true, false} {
		if did, err := lib.Favor(ctx, pool, mina, "sleepy cat", true, 0); err != nil || did != want {
			t.Errorf("a favorite: %v %v", did, err)
		}
	}
	if err := lib.Delete(ctx, pool, mina, "sleepy cat", 0); err != nil {
		t.Fatal(err)
	}
	if err := lib.Delete(ctx, pool, mina, "sleepy cat", 0); !errors.Is(err, stickers.ErrNone) {
		t.Errorf("it is deleted already: %v", err)
	}
	if all, err := stickers.All(ctx, pool, ferney); err != nil || len(all) != 1 || all[0].Name != "cat" {
		t.Errorf("another agent has %+v %v", all, err)
	}
	ever, err := stickers.Ever(ctx, pool, mina)
	if err != nil || len(ever) != 2 {
		t.Fatalf("%+v %v", ever, err)
	}
	var did []string
	for _, e := range ever {
		if e.Deleted == nil {
			continue
		}
		history, err := stickers.History(ctx, pool, e.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range history {
			did = append(did, h.What+" "+h.Name)
		}
	}
	if got := strings.Join(did, ", "); got != "deleted sleepy cat, favored sleepy cat, renamed sleepy cat, added cat" {
		t.Error(got)
	}

	// What nobody took is cleared away, and the files of the library are not.
	c.Advance(48 * time.Hour)
	if err := store.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Copy(ctx, first); err != nil {
		t.Errorf("its file is gone: %v", err)
	}
}

func TestWhatIsASticker(t *testing.T) {
	t.Parallel()
	lottie := func(s string) []byte {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		_, _ = z.Write([]byte(s))
		_ = z.Close()
		return b.Bytes()
	}
	webm := func(rest string) []byte { return []byte("\x1a\x45\xdf\xa3\x42\x82\x84webm" + rest) }
	for name, one := range map[string]struct {
		file      []byte
		platforms bool
		want, why string
	}{
		"a picture":           {tests3.PNG(512, 300), false, events.StickerStatic, ""},
		"too wide":            {tests3.PNG(513, 300), true, "", stickers.FileSide},
		"a GIF":               {[]byte("GIF89a"), false, "", stickers.FilePhoto},
		"a video":             {webm("V_VP9"), false, events.StickerVideo, ""},
		"of another codec":    {webm("V_VP8"), false, "", stickers.FileCodec},
		"too big a video":     {webm("V_VP9" + strings.Repeat("a", stickers.MaxVideo)), false, "", stickers.FileBig},
		"a platform's own":    {webm("V_VP9" + strings.Repeat("a", stickers.MaxVideo)), true, events.StickerVideo, ""},
		"animated":            {lottie(`{"tgs":1,"w":512,"h":512,"fr":60,"ip":0,"op":180,"layers":[]}`), false, events.StickerAnimated, ""},
		"without the mark":    {lottie(`{"w":512,"h":512,"fr":60,"ip":0,"op":180,"layers":[]}`), false, "", stickers.FileMark},
		"too long":            {lottie(`{"tgs":1,"w":512,"h":512,"fr":60,"ip":0,"op":181,"layers":[]}`), false, "", stickers.FileLong},
		"it goes nowhere":     {lottie(`{"tgs":1,"w":512,"h":512,"fr":0,"ip":0,"op":181,"layers":[]}`), false, "", stickers.FileRate},
		"another archive":     {lottie("words"), true, "", stickers.FileBroken},
		"something else":      {[]byte("words"), false, "", stickers.FileKind},
		"it is much unpacked": {lottie(strings.Repeat(" ", 3<<20)), true, "", stickers.FileBroken},
	} {
		got, err := stickers.Check(bytes.NewReader(one.file), one.platforms)
		why := ""
		if e, ok := errors.AsType[*stickers.FileError](err); ok {
			why, got = e.Why, ""
		}
		if got != one.want || why != one.why {
			t.Errorf("%s: %q %q %v, not %q %q", name, got, why, err, one.want, one.why)
		}
	}
}
