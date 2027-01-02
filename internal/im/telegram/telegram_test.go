package telegram

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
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
	s.Write(token,
		telegramtest.Private(1, 7, map[string]any{"text": "Hello.", "reply_to_message": map[string]any{"text": "Quoted."}}),
		telegramtest.Private(2, 7, map[string]any{"text": "/start secret_1"}),
		telegramtest.Private(3, 7, map[string]any{"text": "/start"}),
		telegramtest.Private(4, 7, photo), telegramtest.Private(5, 7, album), telegramtest.Private(6, 7, album),
		telegramtest.Private(7, 7, map[string]any{"text": "Somebody else’s.", "forward_origin": map[string]any{"type": "hidden_user", "sender_user_name": "Lee"}}),
		telegramtest.Private(8, 7, map[string]any{"photo": photo["photo"], "forward_origin": map[string]any{"type": "channel", "chat": map[string]any{"id": -9, "title": "News", "username": "news"}, "author_signature": "Lee"}}),
		telegramtest.Private(9, 7, map[string]any{"text": "/start secret_1", "forward_origin": map[string]any{"type": "user", "sender_user": map[string]any{"id": 4, "is_bot": true, "first_name": "Clock", "username": "clock_bot"}}}),
		telegramtest.Private(9, 7, map[string]any{"voice": map[string]any{"file_id": "x"}, "forward_origin": map[string]any{"type": "chat", "sender_chat": map[string]any{"id": -8, "title": "Friends"}}}),
		telegramtest.Private(8, 7, map[string]any{"poll": map[string]any{"id": "x"}, "caption": "No."}),
		telegramtest.Private(8, 7, map[string]any{"pinned_message": map[string]any{}}),
		map[string]any{"message_id": "not a number"},
		telegramtest.InGroup(map[string]any{"id": -6, "type": "channel"}, 9, 7, map[string]any{"text": "To all."}),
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

func TestReceiveFromGroups(t *testing.T) {
	s, tg, c := served(t)
	small, big := map[string]any{"id": -5, "type": "group", "title": "Friends"}, map[string]any{"id": -1005, "type": "supergroup", "title": "Friends", "username": "friends"}
	names := func(kind string, offset, length int) []any {
		return []any{map[string]any{"type": kind, "offset": offset, "length": length}}
	}
	in := func(chat map[string]any, id int64, with map[string]any) {
		s.Write(token, telegramtest.InGroup(chat, id, 7, with))
	}
	member := func(chat map[string]any, was, is map[string]any) {
		m := telegramtest.Member(chat, 7, "", "")
		m["old_chat_member"], m["new_chat_member"] = was, is
		s.WriteMember(token, m)
	}
	status := func(is string) map[string]any { return map[string]any{"status": is} }
	began := map[string]any{"message_id": 4, "from": map[string]any{"id": 8}, "forum_topic_created": map[string]any{"name": "Plans"}}
	topic := func(with map[string]any) map[string]any {
		m := map[string]any{"is_topic_message": true, "message_thread_id": 4, "text": "In it."}
		maps.Copy(m, with)
		return m
	}
	ours, others := map[string]any{"id": 4242, "is_bot": true, "username": "ferney_bot"}, map[string]any{"id": 8, "first_name": "Lee"}
	anonymous := map[string]any{"id": 1087968824, "is_bot": true, "first_name": "Group", "username": "GroupAnonymousBot"}

	member(small, status("left"), status("member"))
	member(small, status("member"), status("administrator"))
	member(small, status("administrator"), map[string]any{"status": "restricted", "is_member": true})
	member(small, map[string]any{"status": "restricted", "is_member": true}, map[string]any{"status": "restricted", "is_member": false})
	member(map[string]any{"id": 7, "type": "private"}, status("member"), status("kicked"))
	member(map[string]any{"id": -6, "type": "channel"}, status("left"), status("administrator"))
	in(small, 1, map[string]any{"text": "To all."})
	// Whom it names is counted in UTF-16, and is so in a caption too.
	in(big, 2, map[string]any{"text": "😽 @Ferney_Bot, hello.", "entities": names("mention", 3, 11)})
	in(big, 3, map[string]any{"text": "@ferney_bot_2 hello.", "entities": names("mention", 0, 13)})
	in(big, 4, map[string]any{"text": "It is ferney_bot.", "entities": names("mention", 90, 11)})
	in(big, 5, map[string]any{"text": "/start@ferney_bot x", "entities": names("bot_command", 0, 17)})
	in(big, 6, map[string]any{"text": "/start x", "entities": names("bot_command", 0, 6)})
	in(big, 7, map[string]any{"text": "Ferney?", "entities": []any{map[string]any{"type": "text_mention", "offset": 0, "length": 6, "user": ours}}})
	in(big, 8, map[string]any{"photo": []any{map[string]any{"file_id": "x"}}, "caption": "@ferney_bot", "caption_entities": names("mention", 0, 11)})
	in(big, 9, topic(map[string]any{"reply_to_message": began}))
	in(big, 10, topic(map[string]any{"reply_to_message": map[string]any{"message_id": 9, "from": ours, "text": "Shall I?"}}))
	in(big, 11, map[string]any{"text": "Yes.", "reply_to_message": map[string]any{"message_id": 9, "from": others, "text": "Tea?"}})
	in(big, 12, map[string]any{"text": "And.", "reply_to_message": map[string]any{"message_id": 9, "from": map[string]any{"id": 7}, "text": "Tea."}})
	// Who speaks as the group or as a channel is not known, and not the one before either.
	in(big, 13, map[string]any{"text": "Order!", "from": anonymous, "sender_chat": big, "reply_to_message": map[string]any{"message_id": 9, "from": anonymous, "sender_chat": map[string]any{"id": -9, "title": "News"}, "text": "New."}})
	in(big, 14, map[string]any{"text": "Beep.", "from": map[string]any{"id": 9, "is_bot": true, "first_name": "Clock"}})
	in(big, 15, map[string]any{"new_chat_title": "Friends"})
	in(big, 16, map[string]any{"new_chat_members": []any{others}})
	in(big, 1, map[string]any{"migrate_from_chat_id": -5, "from": anonymous, "sender_chat": big})
	in(small, 17, map[string]any{"migrate_to_chat_id": -1005, "from": anonymous, "sender_chat": small})

	var got []string
	done := errors.New("enough")
	receive := func() error {
		return tg.Receive(t.Context(), c, func(_ context.Context, came []im.Incoming, _ string) error {
			for _, m := range came {
				one := fmt.Sprintf("%s %+v", m.ID, *m.In)
				if m.Stands != nil {
					one += fmt.Sprintf(" stands %v by %s", *m.Stands, m.From.ID)
				} else if m.In.Was == "" {
					one += fmt.Sprintf(" %s %s bot %v: %q %d", m.From.ID, m.From.Name, m.From.Bot, m.Text+m.Secret, len(m.Files))
				}
				if m.Meant {
					one += " meant"
				}
				if m.Topic != nil {
					one += fmt.Sprintf(" topic %+v", *m.Topic)
				}
				if r := m.ReplyTo; r != nil {
					one += fmt.Sprintf(" to %s of %s, own %v", r.ID, r.From.ID, r.Own)
				}
				got = append(got, one)
			}
			return done
		})
	}
	// While it is not known who the bot is, nothing is taken as if it named nobody.
	s.Next("getMe", telegramtest.HangUp)
	if err := receive(); err == nil || errors.Is(err, done) {
		t.Errorf("without getMe: %v", err)
	}
	if err := receive(); !errors.Is(err, done) {
		t.Fatal(err)
	}
	const little, large = "{ID:-5 Name:Friends Was: Apart:true}", "{ID:-1005 Name:Friends Was: Apart:false}"
	want := []string{
		" " + little + " stands true by 7", " " + little + " stands false by 7",
		"-5:1 " + little + ` 7 Kim bot false: "To all." 0`,
		"-1005:2 " + large + ` 7 Kim bot false: "😽 @Ferney_Bot, hello." 0 meant`,
		"-1005:3 " + large + ` 7 Kim bot false: "@ferney_bot_2 hello." 0`,
		"-1005:4 " + large + ` 7 Kim bot false: "It is ferney_bot." 0`,
		"-1005:5 " + large + ` 7 Kim bot false: "/start@ferney_bot x" 0 meant`,
		"-1005:6 " + large + ` 7 Kim bot false: "/start x" 0`,
		"-1005:7 " + large + ` 7 Kim bot false: "Ferney?" 0 meant`,
		"-1005:8 " + large + ` 7 Kim bot false: "@ferney_bot" 1 meant`,
		"-1005:9 " + large + ` 7 Kim bot false: "In it." 0 topic {ID:4 Name:Plans}`,
		"-1005:10 " + large + ` 7 Kim bot false: "In it." 0 meant topic {ID:4 Name:} to -1005:9 of 4242, own false`,
		"-1005:11 " + large + ` 7 Kim bot false: "Yes." 0 to -1005:9 of 8, own false`,
		"-1005:12 " + large + ` 7 Kim bot false: "And." 0 to -1005:9 of 7, own true`,
		"-1005:13 " + large + ` -1005 Friends bot true: "Order!" 0 to -1005:9 of -9, own false`,
		"-1005:14 " + large + ` 9 Clock bot true: "Beep." 0`,
		" {ID:-1005 Name:Friends Was:-5 Apart:false}", " {ID:-1005 Name:Friends Was:-5 Apart:false}",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s", strings.Join(got, "\n"))
	}
}

// Sending to a group, being moved with it and leaving it, as the platform has it.
func TestGroups(t *testing.T) {
	s, tg, c := served(t)
	last := func() telegramtest.Call { all := s.Sent(token); return all[len(all)-1] }
	file := func() *im.Upload {
		return &im.Upload{Name: "a.txt", Size: 3, Open: func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("one")), nil }}
	}
	s.Invite(token, telegramtest.Group{ID: -5, Title: "Friends"}, 7)
	s.Invite(token, telegramtest.Group{ID: -1006, Title: "Plans", Super: true}, 7)
	for _, c := range []struct {
		m     im.Outgoing
		topic any
	}{
		{im.Outgoing{Topic: "4", Text: "Hello."}, "4"},
		{im.Outgoing{Topic: "4", Text: "Hello.", System: true}, "4"},
		{im.Outgoing{Topic: "4", File: file()}, "4"},
		{im.Outgoing{Text: "Hello."}, nil},
		{im.Outgoing{Topic: "1", Text: "Hello."}, nil},
		{im.Outgoing{Topic: "4", ReplyTo: "-1006:1", Text: "Hello."}, nil},
	} {
		c.m.To, c.m.Group = "-1006", true
		a := tg.Send(t.Context(), im.Connection{Account: "4242", Credential: []byte(token)}, c.m)
		if a.Outcome != im.Sent || !strings.HasPrefix(a.ID, "-1006:") || last().Params["message_thread_id"] != c.topic || c.m.ReplyTo != "" && last().Params["reply_parameters"] == nil {
			t.Errorf("%+v: %+v, %v", c.m, a, last().Params)
		}
	}

	s.Upgrade(-5, -1005)
	before := len(s.Sent(token))
	moved := im.Answer{Outcome: im.NotNow, Moved: "-1005"}
	for _, m := range []im.Outgoing{{Text: "Hello."}, {File: file()}} {
		m.To, m.Group = "-5", true
		if a := tg.Send(t.Context(), c, m); !reflect.DeepEqual(a, moved) {
			t.Errorf("%+v", a)
		}
	}
	if a := tg.Leave(t.Context(), c, "-5"); !reflect.DeepEqual(a, moved) {
		t.Errorf("%+v", a)
	}

	s.Next("leaveChat", telegramtest.Refuse(429, "Too Many Requests: retry after 7", 7))
	if a := tg.Leave(t.Context(), c, "-1005"); !reflect.DeepEqual(a, im.Answer{Outcome: im.NotNow, After: 7 * time.Second}) {
		t.Errorf("%+v", a)
	}
	// It is left, and then not there any more; of the last one nobody knows.
	for _, id := range []string{"-1005", "-1005", "-7"} {
		if a := tg.Leave(t.Context(), c, id); !reflect.DeepEqual(a, im.Answer{Outcome: im.Sent}) {
			t.Errorf("%s: %+v", id, a)
		}
	}
	if a := tg.Send(t.Context(), c, im.Outgoing{To: "-1005", Group: true, Text: "Hello."}); a.Outcome != im.Refused || a.Reason != im.ReasonBlocked {
		t.Errorf("%+v", a)
	}
	if n := len(s.Sent(token)); n != before {
		t.Errorf("%d arrived", n-before)
	}

	for _, hears := range []bool{false, true} {
		s.Change(token, func(b *telegramtest.Bot) { b.Hears = hears })
		if got, err := tg.HearsGroups(t.Context(), c); err != nil || got != hears {
			t.Errorf("%v, %v", got, err)
		}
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

	// Rooms are buttons, or links where Telegram takes no button to such an address.
	door := im.Outgoing{Text: "Done. [Look](http://localhost/rooms/1)", Without: "Done.", Doors: []im.Door{{Label: "Open", URL: "http://localhost/rooms/1"}}}
	if a := send(door); a.Outcome != im.Sent {
		t.Errorf("%+v", a)
	}
	if m := last(); m.Text() != "Done." || fmt.Sprint(m.Params["reply_markup"]) != "map[inline_keyboard:[[map[text:Open url:http://localhost/rooms/1]]]]" {
		t.Errorf("%+v", m)
	}
	s.Next("sendRichMessage", telegramtest.Refuse(400, "Bad Request: inline keyboard button URL is invalid", 0))
	if a := send(door); a.Outcome != im.Sent {
		t.Errorf("%+v", a)
	}
	if m := last(); m.Method != "sendRichMessage" || m.Text() != door.Text || m.Params["reply_markup"] != nil {
		t.Errorf("%+v", m)
	}

	// So is the page of a secret, which the core tells of.
	door.System = true
	if a := send(door); a.Outcome != im.Sent {
		t.Errorf("%+v", a)
	}
	if m := last(); m.Text() != "<b>Letterati</b>\n<blockquote>Done.</blockquote>" || fmt.Sprint(m.Params["reply_markup"]) != "map[inline_keyboard:[[map[text:Open url:http://localhost/rooms/1]]]]" {
		t.Errorf("%+v", m)
	}
	s.Next("sendMessage", telegramtest.Refuse(400, "Bad Request: inline keyboard button URL is invalid", 0))
	if a := send(door); a.Outcome != im.Sent {
		t.Errorf("%+v", a)
	}
	if m := last(); !strings.Contains(m.Text(), "http://localhost/rooms/1") || m.Params["reply_markup"] != nil {
		t.Errorf("%+v", m)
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
		if a := send(im.Outgoing{Text: "Hello."}); !reflect.DeepEqual(a, c.want) {
			t.Errorf("%+v, not %+v", a, c.want)
		}
	}
	s.Next("sendRichMessage", telegramtest.Refuse(400, "Bad Request: no", 0))
	s.Next("sendMessage", telegramtest.Refuse(400, "Bad Request: not that either", 0))
	if a := send(im.Outgoing{Text: "Hello."}); !reflect.DeepEqual(a, im.Answer{Outcome: im.Refused, Reason: im.ReasonRejected, Detail: "Bad Request: not that either"}) {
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
		if a := tg.Send(t.Context(), c, im.Outgoing{To: "7", ReplyTo: id, Text: "I will."}); !reflect.DeepEqual(a, gone) {
			t.Errorf("%s: %+v", id, a)
		}
	}
	if n := len(s.Sent(token)); n != before {
		t.Errorf("%d were sent", n-before)
	}
}

// An edit has all that the message has now, and is one of its own each time. Telegram also
// tells of a shared location whenever that moves.
func TestReceiveEdits(t *testing.T) {
	s, tg, c := served(t)
	message := telegramtest.Private(5, 7, map[string]any{"text": "At four.", "edit_date": 1_800_000_000})
	s.Edit(token, message)
	s.Edit(token, telegramtest.Private(6, 7, map[string]any{"location": map[string]any{"latitude": 1.5}, "edit_date": 1_800_000_000}))
	s.Edit(token, message)
	done := errors.New("enough")
	if err := tg.Receive(t.Context(), c, func(_ context.Context, came []im.Incoming, _ string) error {
		if len(came) != 2 || came[0].Edited != "7:5" || came[0].Text != "At four." || came[0].At.Unix() != 1_800_000_000 || came[0].From.ID != "7" || came[0].ID == came[1].ID {
			t.Errorf("%+v", came)
		}
		return done
	}); !errors.Is(err, done) {
		t.Error(err)
	}
}
