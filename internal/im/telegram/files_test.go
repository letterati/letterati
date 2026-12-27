package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/telegram/telegramtest"
)

func TestFilesOfMessages(t *testing.T) {
	s, tg, _ := served(t)
	tg.http.Transport.(*http.Transport).DisableKeepAlives = true // over an old connection it would be asked again
	file := func(id, name string) map[string]any {
		return map[string]any{"file_id": id, "file_name": name, "file_size": 5}
	}
	sized := func(id string, w, h int) map[string]any {
		return map[string]any{"file_id": id, "width": w, "height": h}
	}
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
	for _, c := range []struct {
		with map[string]any
		want string
	}{
		{map[string]any{"photo": []any{sized("small", 90, 60), sized("big", 900, 600), sized("middle", 300, 200)}, "caption": "Look."}, "Look.  of big"},
		{map[string]any{"document": file("d", "plan.pdf")}, " plan.pdf of d"},
		{map[string]any{"video": file("v", "cat.mp4"), "caption": "Look."}, "Look. cat.mp4 of v"},
		{map[string]any{"audio": file("a", "song.mp3")}, " song.mp3 of a"},
		{map[string]any{"voice": map[string]any{"file_id": "vo"}}, "  of vo"},
		{map[string]any{"video_note": map[string]any{"file_id": "n"}}, "  of n"},
		// These have the same twice, for those who do not know them.
		{map[string]any{"animation": file("gif", "cat.mp4"), "document": file("gif", "cat.mp4")}, " cat.mp4 of gif"},
		{map[string]any{"live_photo": file("live", ""), "photo": []any{sized("still", 9, 9)}}, "  of still"},
	} {
		m := of(c.with)
		if _, voice := c.with["voice"]; len(m.Files) == 1 && m.Files[0].Voice != voice {
			t.Errorf("%v is a voice message: %v", c.with, !voice)
		}
		if m.Other || len(m.Files) != 1 {
			t.Errorf("%+v", m)
			continue
		}
		_, id, _ := strings.Cut(c.want, " of ")
		s.Put(id, "of "+id)
		r, size, err := m.Files[0].Open(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(r)
		if _ = r.Close(); err != nil || size != int64(len(content)) {
			t.Errorf("%d of %d, %v", len(content), size, err)
		}
		if got := fmt.Sprintf("%s %s %s", m.Text, m.Files[0].Name, content); got != c.want {
			t.Errorf("%q, not %q", got, c.want)
		}
	}
	// Known to be too big, nobody asks for it.
	before := s.Loads()
	if _, _, err := of(map[string]any{"document": map[string]any{"file_id": "d", "file_size": 20<<20 + 1}}).Files[0].Open(t.Context()); !errors.Is(err, im.ErrTooBig) || s.Loads() != before {
		t.Error(err)
	}
	d := of(map[string]any{"document": map[string]any{"file_id": "d"}}).Files[0]
	for _, c := range []struct {
		at     string
		answer func(http.ResponseWriter)
		want   error // nil is one that passes
	}{
		{"getFile", telegramtest.Refuse(400, "Bad Request: file is too big", 0), im.ErrTooBig},
		{"getFile", telegramtest.Refuse(400, "Bad Request: wrong file_id or the file is temporarily unavailable", 0), nil},
		{"getFile", telegramtest.Refuse(400, "Bad Request: invalid file_id", 0), im.ErrNoFile},
		{"getFile", telegramtest.Refuse(429, "Too Many Requests: retry after 7", 7), nil},
		{"getFile", telegramtest.HangUp, nil},
		{"file", telegramtest.Refuse(404, "Not Found", 0), nil}, // its address holds for an hour
		{"file", telegramtest.HangUp, nil},
	} {
		s.Next(c.at, c.answer)
		_, _, err := d.Open(t.Context())
		if err == nil || !errors.Is(told(err), c.want) {
			t.Errorf("%v, not %v", err, c.want)
		}
	}
}

func TestSendFiles(t *testing.T) {
	s, tg, c := served(t)
	upload := func(kind string, w, h int32) *im.Upload {
		return &im.Upload{File: events.File{Name: "计划 \"1\"", Type: kind, Width: w, Height: h, Size: 4}, Open: func(context.Context) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("meow")), nil
		}}
	}
	send := func(f *im.Upload) im.Answer {
		return tg.Send(t.Context(), c, im.Outgoing{To: "7", Key: "k", File: f})
	}
	big := upload("image/png", 6, 4)
	big.Size = maxPhoto + 1
	big.Open = func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(strings.Repeat("a", maxPhoto+1))), nil
	}
	for _, c := range []struct {
		file    *im.Upload
		want    string
		refused string
	}{
		{upload("image/png", 6, 4), "sendPhoto photo", ""},
		{upload("image/jpeg", 100, 5), "sendPhoto photo", ""},
		{upload("image/webp", 6, 4), "sendPhoto photo", ""},
		{upload("image/gif", 6, 4), "sendAnimation animation", ""},
		{upload("image/png", 2100, 100), "sendDocument document", ""},
		{upload("image/png", 9000, 1001), "sendDocument document", ""},
		{upload("application/pdf", 0, 0), "sendDocument document", ""},
		{big, "sendDocument document", ""},
		{upload("image/png", 6, 4), "sendDocument document", "sendPhoto"},
		{upload("image/gif", 6, 4), "sendDocument document", "sendAnimation"},
	} {
		if c.refused != "" {
			s.Next(c.refused, telegramtest.Refuse(400, "Bad Request: IMAGE_PROCESS_FAILED", 0))
		}
		if a := send(c.file); a.Outcome != im.Sent {
			t.Errorf("%+v", a)
		}
		all := s.Sent(token)
		m := all[len(all)-1]
		method, field, _ := strings.Cut(c.want, " ")
		if m.Method != method || m.Params[field] != true || m.Params["chat_id"] != "7" || m.Name != "计划 \"1\"" || len(m.File) != int(c.file.Size) {
			t.Errorf("%s %v %s of %d, not %s", m.Method, m.Params, m.Name, len(m.File), c.want)
		}
	}

	// A voice message is sent as one or not at all: it is not made a file, nor put in words.
	spoken := upload("audio/ogg", 0, 0)
	spoken.Voice, spoken.Length = events.VoiceSaid, 2100
	if a := send(spoken); a.Outcome != im.Sent {
		t.Errorf("%+v", a)
	}
	all := s.Sent(token)
	if m := all[len(all)-1]; m.Method != "sendVoice" || m.Params["voice"] != true || m.Params["duration"] != "3" || m.File != "meow" {
		t.Errorf("%s %v", m.Method, m.Params)
	}

	before := len(s.Sent(token))
	s.Next("sendVoice", telegramtest.Refuse(400, "Bad Request: VOICE_MESSAGES_FORBIDDEN", 0))
	if a := send(spoken); !reflect.DeepEqual(a, im.Answer{Outcome: im.Refused, Reason: im.ReasonNoVoice}) {
		t.Errorf("%+v", a)
	}
	for _, c := range []struct {
		method string
		answer func(http.ResponseWriter)
		want   im.Answer
	}{
		{"sendPhoto", telegramtest.HangUp, im.Answer{Outcome: im.Unknown}},
		{"sendPhoto", telegramtest.Refuse(429, "Too Many Requests: retry after 7", 7), im.Answer{Outcome: im.NotNow, After: 7e9}},
		{"sendPhoto", telegramtest.Refuse(403, "Forbidden: bot was blocked by the user", 0), im.Answer{Outcome: im.Refused, Reason: im.ReasonBlocked, Detail: "Forbidden: bot was blocked by the user"}},
		{"sendPhoto", telegramtest.Refuse(404, "Not Found", 0), im.Answer{Outcome: im.NotNow}},
	} {
		s.Next(c.method, c.answer)
		if a := send(upload("image/png", 6, 4)); !reflect.DeepEqual(a, c.want) {
			t.Errorf("%+v, not %+v", a, c.want)
		}
	}
	// It has more than fits into what is on its way, so Telegram did not get all of
	// it, and does nothing with a part.
	long := upload("application/pdf", 0, 0)
	long.Size = 40 << 20
	long.Open = func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(io.LimitReader(zeros{}, 40<<20)), nil
	}
	s.Next("before sendDocument", telegramtest.HangUp)
	if a := send(long); !reflect.DeepEqual(a, im.Answer{Outcome: im.NotNow}) {
		t.Errorf("%+v", a)
	}
	s.Next("before sendDocument", telegramtest.Refuse(413, "Request Entity Too Large", 0))
	if a := send(long); a.Outcome == im.Unknown || a.Outcome == im.Sent {
		t.Errorf("%+v", a)
	}
	gone := upload("application/pdf", 0, 0)
	gone.Open = func(context.Context) (io.ReadCloser, error) { return nil, errors.New("no storage") }
	short := upload("application/pdf", 0, 0)
	short.Size = 5
	for _, f := range []*im.Upload{gone, short} {
		if a := send(f); !reflect.DeepEqual(a, im.Answer{Outcome: im.NotNow}) {
			t.Errorf("%+v", a)
		}
	}
	if n := len(s.Sent(token)); n != before {
		t.Errorf("%d arrived", n-before)
	}
	takes := tg.Limits().Takes
	if !takes(events.File{Size: 50_000_000}) || takes(events.File{Size: 50<<20 + 1}) || takes(events.File{}) {
		t.Error("the limits are not Telegram's")
	}
}

// told is what an error says about the file; nil when it may still come.
func told(err error) error {
	for _, one := range []error{im.ErrTooBig, im.ErrNoFile} {
		if errors.Is(err, one) {
			return one
		}
	}
	return nil
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }
