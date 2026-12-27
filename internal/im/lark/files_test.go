package lark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/lark/larktest"
	"github.com/letterati/letterati/internal/tests3"
)

const (
	images  = "/open-apis/im/v1/images"
	uploads = "/open-apis/im/v1/files"
)

func TestFilesOfMessages(t *testing.T) {
	s, l, _ := served(t)
	l.http.Transport.(*http.Transport).DisableKeepAlives = true // over an old connection it would be asked again
	a := s.Add(larktest.Feishu, "Ferney")
	a.Put("img_1", "a picture")
	a.Put("file_1", "a plan")
	came, seen := make(chan im.Incoming, 10), ""
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go func() {
		_ = l.Receive(ctx, connection(a), func(_ context.Context, all []im.Incoming, _ string) error {
			for _, m := range all {
				if m.ID != seen { // the chat is read as well
					seen = m.ID
					came <- m
				}
			}
			return nil
		})
	}()
	until(t, "it receives", func() bool { return a.Lines() > 0 })
	for kind, voice := range map[string]bool{"audio": true, "media": false, "file": false} {
		a.Push(a.Keep(larktest.Message{ID: "om_" + kind, Type: kind, Content: `{"file_key":"file_1","file_name":"song.ogg"}`}), "p2p", 1)
		if m := <-came; m.ID != "om_"+kind || len(m.Files) != 1 || m.Files[0].Voice != voice {
			t.Errorf("%s: %+v", kind, m)
		}
	}
	a.Push(a.Keep(larktest.Message{ID: "om_1", Type: "post", Content: `{"content":[[{"tag":"text","text":"Look."}],[{"tag":"img","image_key":"img_1"},{"tag":"media","file_key":"file_1"}]]}`}), "p2p", 1)
	m := <-came
	if m.ID != "om_1" || m.Text != "Look." || m.Other || len(m.Files) != 2 {
		t.Fatalf("%+v", m)
	}
	for i, want := range []string{"a picture", "a plan"} {
		a.Forget() // the token
		r, size, err := m.Files[i].Open(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		if _ = r.Close(); string(got) != want || size != int64(len(want)) || err != nil {
			t.Errorf("%q of %d, %v", got, size, err)
		}
	}
	// A sticker in it, and nothing of the message is taken.
	a.Push(a.Keep(larktest.Message{Type: "post", Content: `{"content":[[{"tag":"img","image_key":"img_1"},{"tag":"something_new"}]]}`}), "p2p", 1)
	if m := <-came; !m.Other || m.Files != nil {
		t.Errorf("%+v", m)
	}
	const at = messages + "/om_1/resources/file_1"
	for _, c := range []struct {
		answer http.HandlerFunc
		want   error // nil is one that passes
	}{
		{larktest.Refuse(400, 234037, "Downloaded file size exceeds limit."), im.ErrTooBig},
		{larktest.Refuse(400, 230110, "Action unavailable as the message has been deleted."), im.ErrNoFile},
		{larktest.Refuse(400, 234003, "File not in message."), im.ErrNoFile},
		{larktest.Refuse(500, 234000, "internal error"), nil},
		{larktest.Refuse(400, 99991400, "request trigger frequency limit"), nil},
		{larktest.Refuse(400, 234007, "App does not enable bot feature."), nil},
		{func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }, nil},
		{larktest.HangUp, nil},
	} {
		s.Next(at, c.answer)
		_, _, err := m.Files[1].Open(t.Context())
		if err == nil || !errors.Is(told(err), c.want) {
			t.Errorf("%v, not %v", err, c.want)
		}
	}
}

// While something takes long to be taken in, Lark hears of us, and what comes
// waits for its turn.
func TestPingsWhileAFileIsFetched(t *testing.T) {
	s, l, c := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	a.Ping(60)
	begun, goOn, done := make(chan struct{}, 10), make(chan struct{}), make(chan error, 1)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var got []string // written and read by turns
	go func() {
		done <- l.Receive(ctx, connection(a), func(_ context.Context, all []im.Incoming, _ string) error {
			for _, m := range all {
				if m.Text == "one" {
					begun <- struct{}{}
					<-goOn
				}
				got = append(got, m.Text)
			}
			return nil
		})
	}()
	until(t, "it receives", func() bool { return a.Lines() > 0 })
	one := a.Write("one")
	<-begun
	a.Push(one, "p2p", 1)
	a.Write("two")
	for range 600 {
		c.Advance(time.Second)
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-done:
		t.Fatal(err)
	default:
	}
	if n := a.Acked(); len(n) != 0 {
		t.Errorf("%v are answered before they are written down", n)
	}
	close(goOn)
	until(t, "all are answered", func() bool { return len(a.Acked()) == 3 })
	// The chat is read first once it is known, with all that is in it.
	if got[0] != "one" || got[len(got)-1] != "two" || s.Asked(endpoint) != 1 {
		t.Errorf("heard %v at %d sockets", got, s.Asked(endpoint))
	}
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Error(err)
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

func upload(f events.File, content string) *im.Upload {
	f.Size = int64(len(content))
	return &im.Upload{File: f, Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(content)), nil }}
}

func TestSendFiles(t *testing.T) {
	s, l, _ := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	n := 0
	send := func(f *im.Upload) im.Answer {
		n++
		return l.Send(t.Context(), connection(a), im.Outgoing{To: a.User, Key: fmt.Sprint("k", n), File: f})
	}
	picture := func(kind string, w, h int32) *im.Upload {
		return upload(events.File{Name: "cat", Type: kind, Width: w, Height: h}, "meow")
	}
	last := func() string {
		all := a.Sent()
		m := all[len(all)-1]
		u := a.Uploaded(m)
		return m.Type + " " + u.Name + "=" + u.Content
	}
	for _, c := range []struct {
		file *im.Upload
		want string
		next map[string]http.HandlerFunc
	}{
		{picture("image/png", 6, 4), "image cat=meow", nil},
		{picture("image/gif", 2000, 4), "image cat=meow", nil},
		{picture("image/gif", 2001, 4), "file cat=meow", nil},
		{picture("image/png", 4, 12_001), "file cat=meow", nil},
		{upload(events.File{Name: "计划 \"1\".pdf", Type: "application/pdf"}, "a plan"), "file 计划 \"1\".pdf=a plan", nil},
		{picture("image/png", 6, 4), "file cat=meow", map[string]http.HandlerFunc{images: larktest.Refuse(400, 234011, "Can't recognize the image format.")}},
		{picture("image/png", 6, 4), "file cat=meow", map[string]http.HandlerFunc{messages: larktest.Refuse(400, 230055, "The type of file upload does not match.")}},
	} {
		for path, answer := range c.next {
			s.Next(path, answer)
		}
		if got := send(c.file); got.Outcome != im.Sent || last() != c.want {
			t.Errorf("%+v: %s, not %s", got, last(), c.want)
		}
	}

	// A voice message is sent as one or not at all.
	spoken := upload(events.File{Name: "voice.ogg", Type: "audio/ogg", Voice: events.VoiceSaid, Length: 2100}, "OggS")
	if got := send(spoken); got.Outcome != im.Sent || last() != "audio voice.ogg=OggS" || a.Uploaded(a.Sent()[len(a.Sent())-1]).Length != "2100" {
		t.Errorf("%+v: %s", got, last())
	}
	s.Next(uploads, larktest.Refuse(400, 234001, "Invalid request param."))
	if got := send(spoken); got.Outcome != im.Refused {
		t.Errorf("%+v: %s", got, last())
	}

	before := len(a.Sent())
	for _, c := range []struct {
		path   string
		answer http.HandlerFunc
		want   im.Answer
	}{
		{uploads, larktest.HangUp, im.Answer{Outcome: im.NotNow}}, // the user does not have it
		{uploads, larktest.Refuse(500, 234000, "internal error"), im.Answer{Outcome: im.NotNow}},
		{uploads, larktest.Refuse(400, 234006, "The file size exceed the max value."), im.Answer{Outcome: im.Refused, Reason: im.ReasonRejected, Detail: "The file size exceed the max value (234006)"}},
		{messages, larktest.HangUp, im.Answer{}},
		{messages, larktest.Refuse(400, 230053, "Stopped."), im.Answer{Outcome: im.Refused, Reason: im.ReasonBlocked, Detail: "Stopped (230053)"}},
	} {
		s.Next(c.path, c.answer)
		if got := send(upload(events.File{Name: "a"}, "a")); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v, not %+v", got, c.want)
		}
	}
	broken := upload(events.File{Name: "a"}, "a")
	broken.Open = func(context.Context) (io.ReadCloser, error) { return nil, errors.New("no storage") }
	if got := send(broken); got.Outcome != im.NotNow {
		t.Errorf("%+v", got)
	}
	short := upload(events.File{Name: "a"}, "a")
	short.Size = 5
	if got := send(short); got.Outcome != im.NotNow {
		t.Errorf("%+v", got)
	}
	a.Bare()
	for _, f := range []*im.Upload{picture("image/png", 6, 4), upload(events.File{Name: "a"}, "a")} {
		if got := send(f); !reflect.DeepEqual(got, im.Answer{Outcome: im.Refused, Reason: im.ReasonUnallowed}) {
			t.Errorf("%+v", got)
		}
	}
	if n := len(a.Sent()); n != before {
		t.Errorf("%d arrived", n-before)
	}
	takes := l.Limits().Takes
	if !takes(events.File{Size: 30 << 20}) || takes(events.File{Size: 30<<20 + 1}) || takes(events.File{}) {
		t.Error("the limits are not Lark's")
	}
}

func (h *house) keeps(name, content string) events.File {
	h.t.Helper()
	f, err := h.files.Take(h.t.Context(), name, -1, strings.NewReader(content))
	if err != nil {
		h.t.Fatal(err)
	}
	return f
}

// Lark sends an event again when it is not answered in three seconds, and brings
// it once more when a core that fetched a file was killed before it said so.
func TestAFileIsHeardOnce(t *testing.T) {
	h := newHouse(t)
	a := h.scan(h.ada, larktest.Feishu)
	a.Put("file_1", "a plan")
	content, err := json.Marshal(map[string]string{"file_key": "file_1", "file_name": "plan.txt"})
	if err != nil {
		t.Fatal(err)
	}
	m := a.Keep(larktest.Message{ID: "om_plan", Type: "file", Content: string(content)})
	path := messages + "/om_plan/resources/file_1"
	begun, goOn := make(chan struct{}), make(chan struct{})
	slow := func(w http.ResponseWriter, r *http.Request) {
		begun <- struct{}{}
		select {
		case <-goOn:
			_, _ = io.WriteString(w, "a plan")
		case <-r.Context().Done():
		}
	}
	files := func() (n int) {
		if err := h.pool.QueryRow(t.Context(), "SELECT count(*) FROM events WHERE payload #>> '{files,0,name}' = 'plan.txt'").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	h.server.Next(path, slow, slow)
	a.Push(m, "p2p", 1)
	<-begun
	h.stop() // in the middle of it
	if files() != 0 {
		t.Fatal("it is said before it is here")
	}
	h.run()
	h.passes("it is made up for", func() bool {
		select {
		case <-begun:
			return true
		default:
			return false
		}
	})
	a.Push(m, "p2p", 1)
	a.Push(m, "p2p", 1)
	goOn <- struct{}{}
	a.Write("Did you get it?")
	until(t, "all are answered", func() bool { return len(a.Acked()) == 3 })
	if files() != 1 || h.heard(h.ada) != "|Did you get it?" || h.server.Asked(path) != 2 {
		t.Errorf("%d times, asked for %d times, heard %s", files(), h.server.Asked(path), h.heard(h.ada))
	}
}

// A file whose answer is lost is there once, and one of an app that was made before
// it asked to send any is told of, with the words there.
func TestFilesFromAnAgent(t *testing.T) {
	h := newHouse(t)
	a := h.scan(h.ada, larktest.Feishu)
	kinds := func() (out []string) {
		for _, m := range a.Sent()[1:] {
			out = append(out, m.Type)
		}
		return out
	}
	h.server.Next("POST "+messages, h.server.Lose)
	h.say(h.ada, "", h.keeps("cat.png", string(tests3.PNG(6, 4))))
	h.passes("it is known", func() bool { return h.waits() == 0 })
	if got := kinds(); !slices.Equal(got, []string{"image"}) || h.server.Asked(images) != 1 {
		t.Errorf("sent %v after %d uploads", got, h.server.Asked(images))
	}
	a.Bare()
	h.say(h.ada, "Here.", h.keeps("cat.png", string(tests3.PNG(6, 4))), h.keeps("plan.txt", "a plan"))
	h.passes("all is tried", func() bool { return h.waits() == 0 })
	if got := kinds(); !slices.Equal(got, []string{"image", "post"}) {
		t.Errorf("sent %v", got)
	}
	bad, err := h.im.Undelivered(t.Context(), h.home[h.ada])
	if len(bad) != 2 || bad[0].File != "cat.png" || bad[1].File != "plan.txt" || bad[0].Reason != im.ReasonUnallowed || bad[1].Reason != im.ReasonUnallowed || err != nil {
		t.Errorf("%+v, %v", bad, err)
	}
	var told int
	if err := h.pool.QueryRow(t.Context(), "SELECT count(*) FROM events WHERE kind = 'im' AND payload->>'reason' = 'unallowed'").Scan(&told); err != nil || told != 2 {
		t.Errorf("told %d times, %v", told, err)
	}
}
