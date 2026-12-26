package telegram

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/telegram/telegramtest"
	"github.com/letterati/letterati/internal/im/wire"
)

const token = "4242:made-up-for-tests_abc"

func served(t *testing.T) (*telegramtest.Server, *Telegram, im.Connection) {
	t.Helper()
	t.Parallel()
	s := telegramtest.New(t)
	s.Add(token, telegramtest.Bot{ID: 4242, Name: "Ferney", User: "ferney_bot"})
	return s, New(s.URL + "/"), im.Connection{Account: "4242", Credential: []byte(token)}
}

func TestCheck(t *testing.T) {
	s, tg, _ := served(t)
	b, err := tg.Check(t.Context(), " "+token+"\n")
	if want := (im.Bot{Platform: "telegram", Account: "4242", Name: "Ferney", Handle: "ferney_bot", Credential: []byte(token)}); err != nil || !reflect.DeepEqual(b, want) {
		t.Errorf("%+v, %v", b, err)
	}
	s.Change(token, nil)
	for _, bad := range []string{token, "", "hello", "4242:made-up/../getMe?x=1"} {
		_, err := tg.Check(t.Context(), bad)
		if e, ok := errors.AsType[*im.Trouble](err); !ok || e.Problem != im.ProblemRefused {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// The token is in every address, and must not come out of here in any other way.
func TestNoErrorHoldsTheToken(t *testing.T) {
	s, tg, c := served(t)
	tg.http.Transport.(*http.Transport).DisableKeepAlives = true // over an old connection it would be asked again
	gone := httptest.NewServer(nil)
	gone.Close()
	var all []error
	see := func(err error) {
		t.Helper()
		if err == nil {
			t.Error("no error")
		}
		for ; err != nil; err = errors.Unwrap(err) {
			all = append(all, err)
		}
	}
	for _, one := range []*Telegram{New(gone.URL), New("http://127.0.0.1:1/ x"), New("nothing://here"), New("://"), New("http://user:" + token + "@127.0.0.1:1")} {
		see(one.call(t.Context(), token, "getMe", nil, nil))
		_, err := one.Check(t.Context(), token)
		see(err)
		see(one.Receive(t.Context(), c, nil))
		_, _, err = one.open(t.Context(), token, attached{ID: "x"})
		see(err)
		_, _, err = wire.Load(one.http, &http.Request{Method: http.MethodGet, URL: &url.URL{Scheme: "http", Host: "127.0.0.1:1", Path: "/file/bot" + token + "/x"}}, 100, token)
		see(err)
	}
	s.Put("x", "in it")
	for _, answer := range []func(http.ResponseWriter){
		telegramtest.HangUp,
		telegramtest.Refuse(400, "Bad Request: /bot"+token+"/getMe", 0),
		func(w http.ResponseWriter) {
			w.Header().Set("Location", "http://127.0.0.1:1/bot"+token)
			w.WriteHeader(http.StatusFound)
		},
		func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadGateway) },
		func(w http.ResponseWriter) { fmt.Fprint(w, `{"ok":true,"result":"`+token+`"}`) },
		func(w http.ResponseWriter) { w.Header().Set("Content-Length", "100"); fmt.Fprint(w, "{") },
	} {
		s.Next("getMe", answer)
		_, err := tg.Check(t.Context(), token)
		see(err)
		for _, at := range []string{"getFile", "file"} {
			s.Next(at, answer)
			body, _, err := tg.open(t.Context(), token, attached{ID: "x"})
			if err == nil {
				_, err = io.ReadAll(body)
				_ = body.Close()
			}
			if err != nil || at == "getFile" { // what comes with 200 may be a file
				see(err)
			}
		}
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	_, err := tg.Check(stopped, token)
	see(err)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	for _, err := range all {
		if text := fmt.Sprintf("%v %+v %#v", err, err, err); strings.Contains(text, token) || strings.Contains(text, "made-up") {
			t.Errorf("%T has the token", err)
		}
	}
}

func TestReceive(t *testing.T) {
	s, tg, c := served(t)
	photo := map[string]any{"photo": []any{map[string]any{"file_id": "x"}}, "caption": "Look."}
	album := map[string]any{"photo": []any{map[string]any{"file_id": "x"}}, "media_group_id": "g"}
	group := telegramtest.Private(9, 7, map[string]any{"text": "To all."})
	group["chat"] = map[string]any{"id": -5, "type": "group"}
	s.Write(token,
		telegramtest.Private(1, 7, map[string]any{"text": "Hello.", "reply_to_message": map[string]any{"text": "Quoted."}}),
		telegramtest.Private(2, 7, map[string]any{"text": "/start secret_1"}),
		telegramtest.Private(3, 7, map[string]any{"text": "/start"}),
		telegramtest.Private(4, 7, photo), telegramtest.Private(5, 7, album), telegramtest.Private(6, 7, album),
		telegramtest.Private(7, 7, map[string]any{"text": "Somebody else’s.", "forward_origin": map[string]any{"type": "hidden_user", "sender_user_name": "Lee"}}),
		telegramtest.Private(8, 7, map[string]any{"photo": photo["photo"], "forward_origin": map[string]any{"type": "channel", "chat": map[string]any{"id": -9, "title": "News", "username": "news"}, "author_signature": "Lee"}}),
		telegramtest.Private(9, 7, map[string]any{"text": "/start secret_1", "forward_origin": map[string]any{"type": "user", "sender_user": map[string]any{"id": 4, "is_bot": true, "first_name": "Clock", "username": "clock_bot"}}}),
		telegramtest.Private(9, 7, map[string]any{"voice": map[string]any{"file_id": "x"}, "forward_origin": map[string]any{"type": "chat", "sender_chat": map[string]any{"id": -8, "title": "Friends"}}}),
		telegramtest.Private(8, 7, map[string]any{"sticker": map[string]any{"file_id": "x"}, "caption": "No."}),
		telegramtest.Private(8, 7, map[string]any{"pinned_message": map[string]any{}}),
		map[string]any{"message_id": "not a number"},
		group,
		telegramtest.Private(10, 8, map[string]any{"text": "Who am I?"}),
	)
	var got []string
	var cursors []string
	done := errors.New("enough")
	receive := func(c im.Connection, until int) {
		t.Helper()
		err := tg.Receive(t.Context(), c, func(_ context.Context, came []im.Incoming, cursor string) error {
			for _, m := range came {
				one := fmt.Sprintf("%s %s %s %q %q %v %s%d", m.ID, m.From.Name, m.From.Handle, m.Text, m.Secret, m.Other, m.Group, len(m.Files))
				if m.Forwarded != nil {
					one += fmt.Sprintf(" %+v %v", *m.Forwarded, len(m.Files) > 0 && m.Files[0].Voice)
				}
				got = append(got, one)
			}
			if cursors = append(cursors, cursor); len(cursors) == until {
				return done
			}
			return nil
		})
		if !errors.Is(err, done) {
			t.Fatal(err)
		}
	}
	receive(c, 1)
	want := []string{
		`7:1 Kim kim_7 "Hello." "" false 0`, `7:2 Kim kim_7 "" "secret_1" false 0`, `7:4 Kim kim_7 "Look." "" false 1`, `7:5 Kim kim_7 "" "" false g1`, `7:6 Kim kim_7 "" "" false g1`,
		`7:7 Kim kim_7 "Somebody else’s." "" false 0 {Account: Kind:person Name:Lee Handle: Signature:} false`,
		`7:8 Kim kim_7 "" "" false 1 {Account:-9 Kind:channel Name:News Handle:news Signature:Lee} false`,
		`7:9 Kim kim_7 "/start secret_1" "" false 0 {Account:4 Kind:bot Name:Clock Handle:clock_bot Signature:} false`,
		`7:9 Kim kim_7 "" "" false 1 {Account:-8 Kind:group Name:Friends Handle: Signature:} true`, `7:8 Kim kim_7 "" "" true 0`, `8:10 Kim kim_8 "Who am I?" "" false 0`,
	}
	if !reflect.DeepEqual(got, want) || cursors[0] != "16" {
		t.Errorf("%s, up to %v", strings.Join(got, "\n"), cursors)
	}
	// It was not taken in, so it comes again; from the cursor on nothing does.
	got, cursors = nil, nil
	receive(c, 1)
	if len(got) != len(want) {
		t.Errorf("again: %v", got)
	}
	c.Cursor, got, cursors = "16", nil, nil
	receive(c, 2)
	if len(got) != 0 || cursors[1] != "16" {
		t.Errorf("then: %v, %v", got, cursors)
	}
}

func TestWhatIsInTheWayOfReceiving(t *testing.T) {
	s, tg, c := served(t)
	problem := func() string {
		err := tg.Receive(t.Context(), c, func(context.Context, []im.Incoming, string) error { return nil })
		if e, ok := errors.AsType[*im.Trouble](err); ok {
			return e.Problem
		}
		return fmt.Sprint(err)
	}
	s.Next("getUpdates", telegramtest.Refuse(409, "Conflict: terminated by other getUpdates request; make sure that only one bot instance is running", 0))
	if got := problem(); got != im.ProblemElsewhere {
		t.Error(got)
	}
	s.Change(token, func(b *telegramtest.Bot) { b.Webhook = "https://example.org/hook" })
	if got := problem(); got != im.ProblemDiverted {
		t.Error(got)
	}
	s.Change(token, nil)
	if got := problem(); got != im.ProblemRefused {
		t.Error(got)
	}
}

func TestSend(t *testing.T) {
	s, tg, c := served(t)
	send := func(m im.Outgoing) im.Answer { m.To = "7"; return tg.Send(t.Context(), c, m) }
	last := func() telegramtest.Call { all := s.Sent(token); return all[len(all)-1] }

	if a := send(im.Outgoing{Text: "**Hello.**\nHow are you?"}); a.Outcome != im.Sent || a.ID != "7:1001" {
		t.Errorf("%+v", a)
	}
	if m := last(); m.Method != "sendRichMessage" || m.Params["chat_id"] != "7" || m.Text() != "**Hello.**\n\nHow are you?" {
		t.Errorf("%+v", m)
	}
	if a := send(im.Outgoing{Text: "Not <this> & that.", System: true}); a.Outcome != im.Sent {
		t.Errorf("%+v", a)
	}
	if m := last(); m.Method != "sendMessage" || m.Params["parse_mode"] != "HTML" || fmt.Sprint(m.Params["link_preview_options"]) != "map[is_disabled:true]" || m.Text() != "<b>Letterati</b>\n<blockquote>Not &lt;this&gt; &amp; that.</blockquote>" {
		t.Errorf("%+v", m)
	}
	for _, code := range []int{400, 404} { // 404 from a server that does not know rich messages
		s.Next("sendRichMessage", telegramtest.Refuse(code, "Bad Request: can't parse", 0))
		if a := send(im.Outgoing{Text: "a\nb"}); a.Outcome != im.Sent {
			t.Errorf("%+v", a)
		}
		if m := last(); m.Method != "sendMessage" || m.Params["parse_mode"] != nil || m.Text() != "a\nb" {
			t.Errorf("%+v", m)
		}
	}

	before := len(s.Sent(token))
	for _, c := range []struct {
		answer func(http.ResponseWriter)
		want   im.Answer
	}{
		{telegramtest.Refuse(429, "Too Many Requests: retry after 7", 7), im.Answer{Outcome: im.NotNow, After: 7 * time.Second}},
		{telegramtest.Refuse(500, "Internal Server Error", 0), im.Answer{Outcome: im.NotNow}},
		{func(w http.ResponseWriter) { w.WriteHeader(http.StatusServiceUnavailable) }, im.Answer{Outcome: im.NotNow}},
		{func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadGateway) }, im.Answer{Outcome: im.Unknown}},
		{telegramtest.HangUp, im.Answer{Outcome: im.Unknown}},
		{telegramtest.Refuse(401, "Unauthorized", 0), im.Answer{Outcome: im.NotNow}},
		{telegramtest.Refuse(403, "Forbidden: bot was blocked by the user", 0), im.Answer{Outcome: im.Refused, Reason: im.ReasonBlocked, Detail: "Forbidden: bot was blocked by the user"}},
		{telegramtest.Refuse(400, "Bad Request: chat not found", 0), im.Answer{Outcome: im.Refused, Reason: im.ReasonBlocked, Detail: "Bad Request: chat not found"}},
	} {
		s.Next("sendRichMessage", c.answer)
		if a := send(im.Outgoing{Text: "Hello."}); a != c.want {
			t.Errorf("%+v, not %+v", a, c.want)
		}
	}
	s.Next("sendRichMessage", telegramtest.Refuse(400, "Bad Request: no", 0))
	s.Next("sendMessage", telegramtest.Refuse(400, "Bad Request: not that either", 0))
	if a := send(im.Outgoing{Text: "Hello."}); a != (im.Answer{Outcome: im.Refused, Reason: im.ReasonRejected, Detail: "Bad Request: not that either"}) {
		t.Errorf("%+v", a)
	}
	if n := len(s.Sent(token)); n != before {
		t.Errorf("%d arrived", n-before)
	}
	s.Close()
	// Written to an old connection before its end is noticed, it may have arrived.
	tg.http.CloseIdleConnections()
	if a := send(im.Outgoing{Text: "Hello."}); a.Outcome != im.NotNow {
		t.Errorf("nobody there: %+v", a)
	}
}

func TestLink(t *testing.T) {
	if got := Link("ferney_bot", "ABC234"); got != "https://t.me/ferney_bot?start=ABC234" {
		t.Error(got)
	}
	if tr, ok := New("https://example.org").http.Transport.(*http.Transport); !ok || tr.Proxy == nil {
		t.Error("the proxy of the environment is not used")
	}
}

func TestRename(t *testing.T) {
	s, tg, c := served(t)
	called := func() (name string) {
		s.Change(token, func(b *telegramtest.Bot) { name = b.Name })
		return name
	}
	if a := tg.Rename(t.Context(), c, "Voltaire"); a.Outcome != im.Sent || called() != "Voltaire" {
		t.Errorf("%+v, and it is called %s", a, called())
	}
	// Called so already, it is not renamed again, of which Telegram soon has enough.
	s.Next("setMyName", telegramtest.Refuse(429, "Too Many Requests: retry after 7200", 7200))
	if a := tg.Rename(t.Context(), c, "Voltaire"); a.Outcome != im.Sent {
		t.Errorf("%+v", a)
	}
	if a := tg.Rename(t.Context(), c, "Ada"); a.Outcome != im.NotNow || a.After != 2*time.Hour || a.Detail == "" {
		t.Errorf("too often: %+v", a)
	}
	if a := tg.Rename(t.Context(), c, strings.Repeat("a", 65)); a.Outcome != im.Refused || !strings.Contains(a.Detail, "too long") {
		t.Errorf("too long: %+v", a)
	}
	s.Change(token, nil)
	if a := tg.Rename(t.Context(), c, "Ada"); a.Outcome != im.NotNow || a.Detail != "" {
		t.Errorf("without a token: %+v", a)
	}
}

func TestSetAvatar(t *testing.T) {
	s, tg, c := served(t)
	give := func(content string) im.Answer {
		return tg.SetAvatar(t.Context(), c, im.Upload{File: events.File{Name: "avatar.jpg", Type: "image/jpeg", Size: int64(len(content))}, Open: func(context.Context) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(content)), nil
		}})
	}
	const jpeg = "\xff\xd8 a face"
	if a := give(jpeg); a.Outcome != im.Sent {
		t.Errorf("%+v", a)
	}
	s.Change(token, func(b *telegramtest.Bot) {
		if b.Photo != jpeg {
			t.Errorf("it has %q", b.Photo)
		}
	})
	if a := give("no JPEG"); a.Outcome != im.Refused || !strings.Contains(a.Detail, "must be a JPEG") {
		t.Errorf("one that it does not want: %+v", a)
	}
	s.Next("setMyProfilePhoto", telegramtest.Refuse(429, "Too Many Requests: retry after 7200", 7200))
	if a := give(jpeg); a.Outcome != im.NotNow || a.After != 2*time.Hour || a.Detail == "" {
		t.Errorf("too often: %+v", a)
	}
}

func TestReplies(t *testing.T) {
	s, tg, c := served(t)
	bot, user := map[string]any{"id": 1, "is_bot": true}, map[string]any{"id": 7, "is_bot": false}
	reply := func(id int64, to, with map[string]any) map[string]any {
		m := map[string]any{"text": "Yes.", "reply_to_message": to}
		for k, v := range with {
			m[k] = v
		}
		return telegramtest.Private(id, 7, m)
	}
	picked := map[string]any{"rich_texts": []any{"in ", map[string]any{"type": "bold", "text": []any{"part"}}}, "is_manual": true}
	s.Write(token,
		reply(1, map[string]any{"message_id": 90, "from": bot, "text": "Shall I?"}, nil),
		reply(2, map[string]any{"message_id": 91, "from": user, "caption": "Look."}, map[string]any{"quote": map[string]any{"text": "Look."}}),
		reply(3, map[string]any{"message_id": 90, "from": bot, "text": "Shall I?"}, map[string]any{"quote": map[string]any{"text": "Shall", "is_manual": true}}),
		// Of a rich message there is no text.
		reply(4, map[string]any{"message_id": 92, "from": bot, "rich_message": map[string]any{}}, map[string]any{"quote": picked}),
		reply(5, map[string]any{"message_id": 93, "from": user, "text": "News.", "forward_origin": map[string]any{"type": "hidden_user", "sender_user_name": "Lee"}}, nil),
	)
	var got []string
	done := errors.New("enough")
	if err := tg.Receive(t.Context(), c, func(_ context.Context, came []im.Incoming, _ string) error {
		for _, m := range came {
			r := *m.ReplyTo
			one := fmt.Sprintf("%s %q %q %v", r.ID, r.Text, r.Part, r.Own)
			if r.Forwarded != nil {
				one += " " + r.Forwarded.Name
			}
			got = append(got, one)
		}
		return done
	}); !errors.Is(err, done) {
		t.Fatal(err)
	}
	if want := []string{`7:90 "Shall I?" "" false`, `7:91 "Look." "" true`, `7:90 "Shall I?" "Shall" false`, `7:92 "" "in part" false`, `7:93 "News." "" true Lee`}; !reflect.DeepEqual(got, want) {
		t.Errorf("replies to %s", strings.Join(got, "\n"))
	}

	last := func() telegramtest.Call { all := s.Sent(token); return all[len(all)-1] }
	if a := tg.Send(t.Context(), c, im.Outgoing{To: "7", ReplyTo: "7:90", Text: "I will."}); a.Outcome != im.Sent || fmt.Sprint(last().Params["reply_parameters"]) != "map[message_id:90]" {
		t.Errorf("%+v %+v", a, last())
	}
	file := &im.Upload{Name: "a.txt", Size: 3, Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("one")), nil }}
	if a := tg.Send(t.Context(), c, im.Outgoing{To: "7", ReplyTo: "7:90", File: file}); a.Outcome != im.Sent || last().Params["reply_parameters"] != `{"message_id":90}` {
		t.Errorf("%+v %+v", a, last())
	}
	// It was deleted, or is in the chat with whoever was paired before.
	gone, before := im.Answer{Outcome: im.Refused, Reason: im.ReasonOriginal}, len(s.Sent(token))
	s.Next("sendRichMessage", telegramtest.Refuse(400, "Bad Request: message to be replied not found", 0))
	for _, id := range []string{"7:90", "8:90"} {
		if a := tg.Send(t.Context(), c, im.Outgoing{To: "7", ReplyTo: id, Text: "I will."}); a != gone {
			t.Errorf("%s: %+v", id, a)
		}
	}
	if n := len(s.Sent(token)); n != before {
		t.Errorf("%d were sent", n-before)
	}
}
