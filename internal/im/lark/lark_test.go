package lark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/lark/larktest"
)

var start = time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)

const (
	tokens   = "/open-apis/auth/v3/tenant_access_token/internal" //nolint:gosec // a path
	info     = "/open-apis/bot/v3/info"
	messages = "/open-apis/im/v1/messages"
	endpoint = "/callback/ws/endpoint"
)

func served(t *testing.T) (*larktest.Server, *Lark, *clock.Fake) {
	t.Helper()
	t.Parallel()
	c := clock.NewFake(start)
	s := larktest.New(c.Now)
	t.Cleanup(s.Close)
	return s, New(s.URL+"/", c), c
}

func connection(a *larktest.App) im.Connection {
	raw, err := json.Marshal(credential{Secret: a.Secret, Brand: brand(a.Brand), User: a.User}) //nolint:gosec // made up
	if err != nil {
		panic(err)
	}
	return im.Connection{Account: a.ID, Credential: raw}
}

func until(t *testing.T, what string, true func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !true(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
	}
}

// ear is somebody who takes in what one Receive hands on, each message once.
type ear struct {
	mu     sync.Mutex
	seen   []string
	came   []string
	people map[string]im.Person // by what they said
	all    []im.Incoming
	cursor string
	fail   error
	takes  int
	done   chan error
	stop   func()
}

func (e *ear) heard() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return strings.Join(e.came, "|")
}

func (e *ear) at() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cursor
}

func listen(t *testing.T, l *Lark, c im.Connection, fail error) *ear {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	t.Cleanup(stop)
	e := &ear{people: map[string]im.Person{}, cursor: c.Cursor, fail: fail, done: make(chan error, 1), stop: stop}
	go func() {
		e.done <- l.Receive(ctx, c, func(_ context.Context, came []im.Incoming, cursor string) error {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.takes++
			if len(came) > 0 && e.fail != nil {
				return e.fail
			}
			for _, m := range came {
				if slices.Contains(e.seen, m.ID) {
					continue
				}
				e.seen, e.all = append(e.seen, m.ID), append(e.all, m)
				e.came, e.people[m.Text] = append(e.came, m.Text), m.From
			}
			if cursor != "" {
				e.cursor = cursor
			}
			return nil
		})
	}()
	return e
}

func ready(t *testing.T, a *larktest.App, e *ear) {
	t.Helper()
	until(t, "it receives", func() bool {
		select {
		case err := <-e.done:
			t.Fatal(err)
		default:
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		return a.Lines() > 0 && e.takes > 0
	})
}

func problem(err error) string {
	if t, ok := errors.AsType[*im.Trouble](err); ok {
		return t.Problem
	}
	return fmt.Sprint(err)
}

func TestReceive(t *testing.T) {
	s, l, c := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	a.Write("Before anybody listened.") // nobody knows of the chat yet
	e := listen(t, l, connection(a), nil)
	ready(t, a, e)
	c.Advance(time.Minute)
	first := a.Write("Hello.")
	until(t, "both are heard in order, and answered", func() bool {
		return e.heard() == "Before anybody listened.|Hello." && slices.Equal(a.Acked(), []string{first.ID})
	})
	if want := fmt.Sprintf("%s %d", a.Chat(), start.Add(time.Minute).UnixMilli()); e.at() != want {
		t.Errorf("it is at %q", e.at())
	}
	// Those that are not for it are answered too, or they would come again. In the chat
	// with the user only the user is heard.
	elsewhere := a.Keep(larktest.Message{ID: "om_elsewhere", Type: "text", Content: `{"text":"To all."}`})
	a.Push(elsewhere, "something new", 1)
	stranger := a.Keep(larktest.Message{ID: "om_stranger", Type: "text", Content: `{"text":"Who is this?"}`, From: "ou_other"})
	a.Push(stranger, "p2p", 1)
	a.Raw("e_1", []byte(`{"header":{"event_type":"im.message.reaction.created_v1"}}`), 1)
	a.Raw("e_2", []byte(`not JSON`), 1)
	split := a.Keep(larktest.Message{Type: "text", Content: `{"text":"In three frames."}`})
	a.Push(split, "p2p", 3)
	until(t, "all are answered", func() bool { return len(a.Acked()) == 6 })
	if got := e.heard(); got != "Before anybody listened.|Hello.|In three frames." {
		t.Errorf("heard %s", got)
	}
	e.stop()
	if err := <-e.done; !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

// What came while nobody was connected is in the chat, in pages.
func TestWhatWasMissed(t *testing.T) {
	s, l, c := served(t)
	a := s.Add(larktest.Lark, "Ferney")
	at := connection(a)
	if got := l.Send(t.Context(), at, im.Outgoing{To: a.User, Key: "k", Text: "Hello."}); got.Cursor != a.Chat()+" 0" || got.ID != "om_sent_1" {
		t.Fatalf("%+v", got)
	}
	at.Cursor = a.Chat() + " 0"
	var want []string
	for n := range 60 {
		c.Advance(time.Minute)
		a.Write(fmt.Sprint(n))
		want = append(want, fmt.Sprint(n))
	}
	a.Keep(larktest.Message{Type: "text", Content: `{"text":"This message was recalled"}`, Deleted: true})
	a.Keep(larktest.Message{Type: "system", Content: `{"template":"x"}`})
	a.Keep(larktest.Message{Type: "text", Content: `{"text":"From somebody."}`, From: "ou_other"})
	e := listen(t, l, at, nil)
	until(t, "all are heard", func() bool { return e.heard() == strings.Join(want, "|") })
	// The history was asked for before the event of a new message is handed on,
	// though that came first.
	a.Drop()
	if err := <-e.done; err == nil || problem(err) != err.Error() {
		t.Errorf("a line that broke: %v", err)
	}
	c.Advance(time.Hour)
	a.Write("missed")
	at.Cursor = e.at()
	held, let := make(chan struct{}), make(chan struct{})
	s.Next(messages, func(w http.ResponseWriter, r *http.Request) {
		close(held)
		<-let
		s.ServeHTTP(w, r)
	})
	e = listen(t, l, at, nil)
	<-held
	c.Advance(time.Second)
	a.Write("new")
	close(let)
	// It asks again for a little of what it had, since Lark promises no order.
	until(t, "both are heard", func() bool { return len(a.Acked()) == 1 })
	if got := e.heard(); got != strings.Join(want[49:], "|")+"|missed|new" {
		t.Errorf("heard %s", got)
	}
}

// The chat becomes known when the first message was sent there, also while a
// socket is waiting already.
func TestTheChatIsFound(t *testing.T) {
	s, l, _ := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	a.Write("Before the line was there.")
	e := listen(t, l, connection(a), nil)
	ready(t, a, e)
	if got := l.Send(t.Context(), connection(a), im.Outgoing{To: a.User, Key: "k", Text: "Paired."}); got.Outcome != im.Sent {
		t.Fatalf("%+v", got)
	}
	until(t, "it is read", func() bool { return e.heard() == "Before the line was there." })
}

func TestAnEventThatIsNotWrittenDownIsNotAnswered(t *testing.T) {
	s, l, _ := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	fail := errors.New("no database")
	e := listen(t, l, connection(a), fail)
	ready(t, a, e)
	a.Write("Hello.")
	if err := <-e.done; !errors.Is(err, fail) {
		t.Error(err)
	}
	if got := a.Acked(); len(got) != 0 {
		t.Errorf("answered %v", got)
	}
}

func TestASocketThatDiesSilently(t *testing.T) {
	s, l, c := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	a.Ping(60)
	e := listen(t, l, connection(a), nil)
	ready(t, a, e)
	step := func() bool {
		c.Advance(time.Second)
		time.Sleep(time.Millisecond)
		select {
		case err := <-e.done:
			if err == nil || !strings.Contains(err.Error(), "silent") {
				t.Errorf("%v", err)
			}
			return true
		default:
			return false
		}
	}
	for range 600 {
		if step() {
			t.Fatal("it lives, but counts as dead")
		}
	}
	a.Mute(true)
	began := c.Now()
	until(t, "it is noticed", step)
	if took := c.Now().Sub(began); took < 50*time.Second || took > 3*time.Minute {
		t.Errorf("after %s", took)
	}
}

func TestWhatIsInTheWay(t *testing.T) {
	s, l, _ := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	look := func(c im.Connection, want string) {
		t.Helper()
		err := l.Receive(t.Context(), c, func(context.Context, []im.Incoming, string) error { return errors.New("it receives") })
		if got := problem(err); got != want {
			t.Errorf("%s, not %s", got, want)
		}
	}
	for status, want := range map[int]string{0: im.ProblemUnapproved, 1: im.ProblemDisabled, 2: "it receives", 3: im.ProblemUnapproved, 4: "it receives", 5: im.ProblemDisabled, 6: im.ProblemDisabled, 99: "it receives"} {
		a.Status(status)
		look(connection(a), want)
	}
	a.Status(2)
	a.Full(true)
	look(connection(a), im.ProblemElsewhere)
	a.Full(false)
	for _, c := range []struct {
		path string
		code int
		msg  string
		want string
	}{
		{info, 99991662, "app disabled", im.ProblemDisabled},
		{info, 11205, "app do not have bot", im.ProblemUnapproved},
		{messages, 99991672, "Access denied. One of the following scopes is required", im.ProblemRefused},
	} {
		s.Next(c.path, larktest.Refuse(400, c.code, c.msg))
		with := connection(a)
		with.Cursor = a.Chat() + " 0"
		look(with, c.want)
	}
	s.Next(endpoint, larktest.Refuse(200, 1, "system busy"))
	look(connection(a), "lark: 1 system busy")
	was := connection(a)
	a.Renew()
	a.Forget()
	look(was, im.ProblemRefused)
	s.Next(tokens, larktest.Refuse(200, 10014, "app is not available"))
	look(connection(a), im.ProblemDisabled)
	look(im.Connection{Account: "x", Credential: []byte("no JSON")}, im.ProblemRefused)
	with := connection(a)
	with.Cursor = "no place"
	look(with, "lark: the cursor is not valid")
}

func TestATokenThatIsOver(t *testing.T) {
	s, l, c := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	send := func(n int) {
		t.Helper()
		if got := l.Send(t.Context(), connection(a), im.Outgoing{To: a.User, Key: fmt.Sprint(n), Text: "Hello."}); got.Outcome != im.Sent || len(a.Sent()) != n {
			t.Errorf("%d: %+v", n, got)
		}
	}
	send(1)
	send(2)
	if n := s.Asked(tokens); n != 1 {
		t.Errorf("asked %d times", n)
	}
	a.Forget() // earlier than it said
	send(3)
	if n := s.Asked(tokens); n != 2 {
		t.Errorf("asked %d times", n)
	}
	c.Advance(2 * time.Hour)
	before := s.Asked(messages)
	send(4)
	if s.Asked(tokens) != 3 || s.Asked(messages) != before+1 {
		t.Error("it was used after its end")
	}
	// One that is not taken either is no reason to go on for ever.
	s.Next(messages, slices.Repeat([]http.HandlerFunc{larktest.Refuse(400, 99991663, "token invalid")}, 2)...)
	if got := l.Send(t.Context(), connection(a), im.Outgoing{To: a.User, Key: "5", Text: "Hello."}); got.Outcome != im.NotNow {
		t.Errorf("%+v", got)
	}
}

func TestSend(t *testing.T) {
	s, l, _ := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	n := 0
	send := func(m im.Outgoing) im.Answer {
		n++
		if m.To = a.User; m.Key == "" {
			m.Key = fmt.Sprint(n)
		}
		return l.Send(t.Context(), connection(a), m)
	}
	last := func() larktest.Sent { all := a.Sent(); return all[len(all)-1] }

	if got := send(im.Outgoing{Text: "**Hello** <b>.\nHow \"are\" you? <at user_id=\"all\"></at>"}); got.Outcome != im.Sent {
		t.Errorf("%+v", got)
	}
	if m := last(); m.Type != "post" || m.Content != `{"zh_cn":{"content":[[{"tag":"md","text":"**Hello** <b>.\n\nHow \"are\" you? \\<at user_id=\"all\"></at>"}]]}}` || len(m.Key) != 32 {
		t.Errorf("%+v", m)
	}
	if got := send(im.Outgoing{Text: "Not **this**.", System: true}); got.Outcome != im.Sent {
		t.Errorf("%+v", got)
	}
	if m := last(); m.Content != `{"zh_cn":{"content":[[{"tag":"text","text":"Not **this**."}]],"title":"Letterati"}}` {
		t.Errorf("%+v", m)
	}
	s.Next(messages, larktest.Refuse(400, 230001, "invalid request parameter"))
	if got := send(im.Outgoing{Text: "a\nb <at user_id=\"all\"></at>"}); got.Outcome != im.Sent {
		t.Errorf("%+v", got)
	}
	if m := last(); m.Type != "text" || m.Content != `{"text":"a\nb < at user_id=\"all\"></at>"}` {
		t.Errorf("%+v", m)
	}

	before := len(a.Sent())
	for _, c := range []struct {
		answer http.HandlerFunc
		want   im.Answer
	}{
		{func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("x-ogw-ratelimit-reset", "7")
			larktest.Refuse(429, 99991400, "request trigger frequency limit")(w, r)
		}, im.Answer{Outcome: im.NotNow, After: 7 * time.Second}},
		{larktest.Refuse(400, 230020, "This operation triggers the frequency limit."), im.Answer{Outcome: im.NotNow}},
		{larktest.Refuse(429, 99991403, "This month's API call quota has been exceeded"), im.Answer{Outcome: im.NotNow}},
		{larktest.Refuse(500, 1500, "internal error"), im.Answer{Outcome: im.NotNow}},
		{func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }, im.Answer{Outcome: im.NotNow}},
		{func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }, im.Answer{}},
		{larktest.HangUp, im.Answer{}},
		{larktest.Refuse(400, 230049, "The message is being sent."), im.Answer{}},
		{larktest.Refuse(400, 230053, "The user has stopped the bot from sending messages."), im.Answer{Outcome: im.Refused, Reason: im.ReasonBlocked, Detail: "The user has stopped the bot from sending messages (230053)"}},
	} {
		s.Next(messages, c.answer)
		if got := send(im.Outgoing{Text: "Hello."}); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v, not %+v", got, c.want)
		}
	}
	s.Next(messages, slices.Repeat([]http.HandlerFunc{larktest.Refuse(400, 230028, "The messages do NOT pass the audit.")}, 2)...)
	if got := send(im.Outgoing{Text: "Hello."}); !reflect.DeepEqual(got, im.Answer{Outcome: im.Refused, Reason: im.ReasonRejected, Detail: "The messages do NOT pass the audit (230028)"}) {
		t.Errorf("%+v", got)
	}
	// Whoever has not been allowed yet is not refused for good.
	a.Status(0)
	if got := send(im.Outgoing{Text: "Hello."}); !reflect.DeepEqual(got, im.Answer{Outcome: im.NotNow}) {
		t.Errorf("%+v", got)
	}
	a.Status(2)
	if n := len(a.Sent()); n != before {
		t.Errorf("%d arrived", n-before)
	}
	// The same key, the same message; and one key for all kinds of it.
	for range 2 {
		if got := send(im.Outgoing{Key: "same", Text: "Once."}); got.ID != fmt.Sprintf("om_sent_%d", before+1) {
			t.Errorf("%+v", got)
		}
	}
	s.Close()
	l.http.CloseIdleConnections()
	if got := send(im.Outgoing{Text: "Hello."}); got.Outcome != im.NotNow {
		t.Errorf("nobody there: %+v", got)
	}
}

// However it is written, what im.Split lets through is no longer than Lark takes.
func TestSize(t *testing.T) {
	s, l, _ := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	most := 0
	for _, piece := range []string{"a", "长", "\"", "\\", "\n", "a\n", "- a\n", "| a | b |\n", "![", "<at user_id", "<b>&", "\u2028", "\x01", "\t", "🙂", "`", "```\n\"\n```\n"} {
		text := strings.Repeat(piece, 200_000/len(piece))
		for _, part := range im.Split("x"+text, l.Limits())[:1] {
			s.Next(messages, func(w http.ResponseWriter, r *http.Request) {
				if r.ContentLength > 30_000 {
					t.Errorf("%q: %d bytes", piece, r.ContentLength)
				}
				most = max(most, int(r.ContentLength))
				s.ServeHTTP(w, r)
			})
			if got := l.Send(t.Context(), connection(a), im.Outgoing{To: a.User, Key: piece, Text: part}); got.Outcome != im.Sent {
				t.Errorf("%q: %+v", piece, got)
			}
		}
	}
	if most < 29_000 {
		t.Errorf("%d bytes at most", most)
	}
}

func TestContent(t *testing.T) {
	kim, bo := larktest.Mention{Key: "@_user_1", ID: "ou_1", Name: "Kim"}, larktest.Mention{Key: "@_user_10", ID: "ou_10", Name: "Bo"}
	for _, c := range []struct{ kind, content, want string }{
		{"text", `{"text":"@_user_10 and @_user_1, hello"}`, "@Bo and @Kim, hello"},
		{"text", `{"text":"@_all, @_user_1"}`, "@all, @Kim"},
		{"text", `{"text":"  "}`, "(other)"},
		{"text", `broken`, "(other)"},
		{"text", `{"text":"a","image_key":"x"}`, "a"},
		{"image", `{"image_key":"img_1"}`, "(image img_1)"},
		{"file", `{"file_key":"file_1","file_name":"plan.pdf"}`, "(file file_1 plan.pdf)"},
		{"audio", `{"file_key":"file_1","duration":2000}`, "(file file_1)"},
		{"media", `{"file_key":"file_1","image_key":"img_1","file_name":"cat.mp4","duration":2000}`, "(file file_1 cat.mp4)"},
		{"image", `{}`, "(other)"},
		{"file", `broken`, "(other)"},
		{"folder", `{"file_key":"file_1","file_name":"plans"}`, "(other)"},
		{"sticker", `{"file_key":"x"}`, "(sticker x)"},
		{"merge_forward", `Merged and Forwarded Message`, "(other)"},
		{"interactive", `{"title":"x"}`, "(other)"},
		{"something_new", `{}`, "(other)"},
		{"system", `{"template":"x"}`, "(nothing)"},
		{"post", `{"title":"Plan","content":[[{"tag":"text","text":"First ","style":["bold"]},{"tag":"text","text":"this","style":["bold","italic","underline"]}],[],[{"tag":"a","text":"here","href":"https://example.org"},{"tag":"text","text":" "},{"tag":"a","text":"https://example.org","href":"https://example.org"},{"tag":"text","text":" gone","style":["lineThrough"]}]]}`,
			"**Plan**\n\n**First** ***this***\n\n[here](https://example.org) https://example.org ~~gone~~"},
		{"post", `{"title":"","content":[[{"tag":"at","user_id":"@_user_1","user_name":""},{"tag":"emotion","emoji_type":"SMILE"}],[{"tag":"hr"}],[{"tag":"code_block","language":"GO","text":"x := 1\n"}]]}`,
			"@Kim[SMILE]\n\n---\n```go\nx := 1\n```"},
		{"post", `{"content":[[{"tag":"text","text":"- one"}]],"content_v2":[[{"tag":"md","text":"- **one** <at user_id=\"ou_1\"></at>\n- two @_user_10"}]]}`, "- **one** @Kim\n- two @Bo"},
		{"post", `{"content":[[{"tag":"text","text":"Look:"}],[{"tag":"img","image_key":"img_1"}],[{"tag":"text","text":"And:"},{"tag":"media","file_key":"file_1","image_key":"img_2"}]]}`, "Look:\nAnd:(image img_1)(file file_1)"},
		{"post", `{"content":[[{"tag":"text","text":"Look:"}]],"content_v2":[[{"tag":"md","text":"Look:\n\n![img](img_1)\n\n- and ![](https://example.org/a.png)"}]]}`, "Look:\n\n- and ![](https://example.org/a.png)(image img_1)"},
		{"post", `{"content":[[{"tag":"at","user_id":"@_all"},{"tag":"text","text":" come"}]]}`, "@all come"},
		{"post", `{"content":[[{"tag":"img","image_key":"img_1"}]]}`, "(image img_1)"},
		{"post", `{"content":[[{"tag":"img","image_key":"img_1"}],[{"tag":"something_new"}]]}`, "(other)"},
		{"post", `{"content":[[]]}`, "(other)"},
	} {
		m := message{Type: c.kind, Content: c.content, Mentions: []mention{{Key: kim.Key, ID: kim.ID, Name: kim.Name}, {Key: bo.Key, ID: bo.ID, Name: bo.Name}}}
		files := ""
		in, ok := m.read(func(kind, key, name string) { files += "(" + strings.TrimSpace(kind+" "+key+" "+name) + ")" })
		got := in.Text
		if !in.Other {
			got += files
		}
		if in.Other {
			got += "(other)"
		}
		if !ok {
			got = "(nothing)"
		}
		if got != c.want {
			t.Errorf("%s %s\n%q, not\n%q", c.kind, c.content, got, c.want)
		}
	}
}

// Everything that lets somebody in, or was said, stays in here whatever goes
// wrong.
func TestNoErrorTellsASecret(t *testing.T) {
	s, l, c := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	with := connection(a)
	with.Cursor = a.Chat() + " 0"
	hidden := []string{a.Secret, "made%2Bup", "made+up", "t-made-up", "ticket", "device-code", "words of theirs"}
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
	take := func(context.Context, []im.Incoming, string) error { return errors.New("taken") }
	gone := httptest.NewServer(nil)
	gone.Close()
	for _, at := range []string{gone.URL, "http://127.0.0.1:1/ x", "nothing://here", "://"} {
		other := New(at, c)
		see(other.Receive(t.Context(), with, take))
		see(other.begin(t.Context(), &attempt{brand: feishu}, "en"))
		_, err := other.poll(t.Context(), &attempt{brand: feishu, device: "device-code-1"})
		see(err)
		_, _, err = other.open(t.Context(), &app{credential: credential{Secret: a.Secret}, token: "t-made-up-9", until: c.Now().Add(time.Hour)}, "om_1", "file", "file_1") //nolint:gosec // made up
		see(err)
		see(other.ask(t.Context(), http.MethodPost, "open.feishu.cn", "/callback/ws/endpoint?x="+"1", "t-made-up-9", nil, nil, a.Secret, "t-made-up-9"))
	}
	at, err := l.app(with)
	if err != nil {
		t.Fatal(err)
	}
	const resource = messages + "/om_1/resources/file_1"
	echo := func(r *http.Request) string { return "app " + a.Secret + " with " + r.Header.Get("Authorization") }
	for _, path := range []string{tokens, info, endpoint, messages} {
		for _, answer := range []http.HandlerFunc{
			larktest.HangUp,
			func(w http.ResponseWriter, r *http.Request) { larktest.Refuse(400, 4242, echo(r))(w, r) },
			func(w http.ResponseWriter, r *http.Request) { larktest.Refuse(500, 4242, echo(r))(w, r) },
			func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", "http://127.0.0.1:1/"+a.Secret)
				w.WriteHeader(http.StatusFound)
			},
			func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, echo(r)) },
			func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"code":0,"data":%q,"bot":%q}`, echo(r), echo(r))
			},
			func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", "100")
				fmt.Fprint(w, "{")
			},
		} {
			s.Next(resource, answer)
			if body, _, err := l.open(t.Context(), at, "om_1", "file", "file_1"); err != nil {
				see(err)
			} else if _, err := io.ReadAll(body); err != nil {
				see(err) // what came may be a file, for all that can be known
			}
			a.Forget()
			fresh := New(s.URL, c)
			s.Next(path, answer)
			see(fresh.Receive(t.Context(), with, take))
		}
	}
	// The address of a socket has a ticket in it.
	for _, url := range []string{
		"ws" + strings.TrimPrefix(gone.URL, "http") + "/socket?service_id=5&ticket=ticket-of-somebody",
		"ws" + strings.TrimPrefix(s.URL, "http") + "/open.feishu.cn/socket?service_id=5&ticket=ticket-of-somebody",
		"ws" + strings.TrimPrefix(s.URL, "http") + "/nowhere?service_id=5&ticket=ticket-of-somebody",
		"nothing://ticket-of-somebody", "://ticket-of-somebody", "ws://127.0.0.1:1/ x?ticket=ticket-of-somebody",
	} {
		s.Next(endpoint, func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]string{"URL": url}})
		})
		see(l.Receive(t.Context(), with, take))
	}
	// A line that breaks in the middle, and a frame longer than any may be.
	for _, breaks := range []func(){a.Drop, func() { a.Raw("e", []byte(strings.Repeat("words of theirs ", maxFrame/8)), 1) }} {
		e := listen(t, l, connection(a), nil)
		ready(t, a, e)
		breaks()
		see(<-e.done)
	}
	for _, err := range all {
		for _, text := range []string{fmt.Sprintf("%v %+v", err, err), fmt.Sprintf("%#v", err)} {
			for _, h := range hidden {
				if strings.Contains(text, h) {
					t.Errorf("%T has %q in it: %s", err, h, text)
				}
			}
		}
	}
}

func TestHosts(t *testing.T) {
	l := New("", clock.NewFake(start))
	if got := l.at(feishu.open()) + l.at(larks.open()) + l.at(feishu.accounts()) + l.at(larks.accounts()); got != "https://open.feishu.cnhttps://open.larksuite.comhttps://accounts.feishu.cnhttps://accounts.larksuite.com" {
		t.Error(got)
	}
	if tr, ok := l.http.Transport.(*http.Transport); !ok || tr.Proxy == nil {
		t.Error("the proxy of the environment is not used")
	}
}

// Whoever is not the user is heard as somebody else, each in a chat of their own. They
// are told apart by an id that is the same for all apps, which the history of a chat
// does not have.
func TestPeopleFromOutsideWrite(t *testing.T) {
	for _, brand := range []string{larktest.Feishu, larktest.Lark} {
		t.Run(brand, func(t *testing.T) {
			s, l, c := served(t)
			a := s.Add(brand, "Ferney")
			at := connection(a)
			// They wrote while no socket was open, which is found once they write again; but
			// not what is long ago.
			a.KeepOf("ou_mira", "Mira", "Long ago.")
			c.Advance(48 * time.Hour)
			a.KeepOf("ou_mira", "Mira", "Is anybody there?")
			c.Advance(time.Hour)
			e := listen(t, l, at, nil)
			ready(t, a, e)
			a.WriteAs("ou_mira", "Mira", "Hello?")
			until(t, "she is heard", func() bool { return e.heard() == "Is anybody there?|Hello?" })
			e.mu.Lock()
			if want := (im.Person{ID: "ou_mira", Key: "on_mira"}); e.people["Hello?"] != want || e.people["Is anybody there?"] != want {
				t.Errorf("by %+v", e.people)
			}
			e.mu.Unlock()
			// What the agent says to her does not become the chat with the user.
			if got := l.Send(t.Context(), at, im.Outgoing{To: "ou_mira", Key: "k", Text: "Yes."}); got.Outcome != im.Sent || got.Cursor != "" {
				t.Errorf("%+v", got)
			}
			c.Advance(time.Minute)
			a.Write("It is me.")
			until(t, "the user is heard", func() bool { return strings.HasSuffix(e.heard(), "|It is me.") })
			e.mu.Lock()
			if e.people["It is me."] != (im.Person{ID: a.User}) {
				t.Errorf("by %+v", e.people["It is me."])
			}
			e.mu.Unlock()
			e.stop()
			if err := <-e.done; !errors.Is(err, context.Canceled) {
				t.Errorf("it ended with %v", err)
			}

			// Both chats are read after a break, and by then the app may know names.
			at.Cursor = e.at()
			c.Advance(time.Hour)
			a.Knows()
			a.KeepOf("ou_mira", "Mira", "Later.")
			a.Keep(larktest.Message{Type: "text", Content: `{"text":"I too."}`})
			e = listen(t, l, at, nil)
			until(t, "what was missed is heard", func() bool { return e.heard() == "It is me.|I too.|Hello?|Later." }) // with a little of what it had
			e.mu.Lock()
			if want := (im.Person{ID: "ou_mira", Name: "Mira", Key: "on_mira"}); e.people["Later."] != want {
				t.Errorf("by %+v", e.people["Later."])
			}
			e.mu.Unlock()
		})
	}
}

// A chat with somebody else that cannot be read is not in the user's way, and however
// many of them there are, the user's own is always read.
func TestManyFromOutsideWrite(t *testing.T) {
	s, l, c := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	at := connection(a)
	e := listen(t, l, at, nil)
	ready(t, a, e)
	a.Write("Hello.")
	for n := range maxExternal + 5 {
		c.Advance(time.Second)
		a.WriteAs(fmt.Sprintf("ou_%d", n), "", fmt.Sprintf("From %d.", n))
	}
	until(t, "all are heard", func() bool { return strings.HasSuffix(e.heard(), fmt.Sprintf("|From %d.", maxExternal+4)) })
	e.stop()
	if err := <-e.done; !errors.Is(err, context.Canceled) {
		t.Errorf("it ended with %v", err)
	}
	at.Cursor = e.at()
	p, err := readPlaces(at.Cursor)
	if err != nil || p.String() != at.Cursor || p.chat != a.Chat() || len(p.external) != maxExternal || p.external[0].open != "ou_5" {
		t.Fatalf("%v, at %s", err, at.Cursor)
	}
	c.Advance(time.Minute)
	a.Keep(larktest.Message{Type: "text", Content: `{"text":"Still me."}`})
	a.KeepOf("ou_6", "", "Still here.")
	asked := s.Asked(messages)
	s.Next(messages, func(w http.ResponseWriter, r *http.Request) { // the user's comes first
		s.ServeHTTP(w, r)
		s.Next(messages, larktest.Refuse(400, 230002, "The bot can not be outside the group."))
	})
	e = listen(t, l, at, nil)
	until(t, "the rest is heard", func() bool {
		return strings.Contains(e.heard(), "Still me.|") && strings.Contains(e.heard(), "|Still here.")
	})
	until(t, "each is asked for once", func() bool { return s.Asked(messages) == asked+maxExternal+2 }) // one of them twice, by this test
	for _, bad := range []string{"no place", "oc_1", "oc_1 1,oc_2 2", "oc_1 1,oc_2 x ou_1 on_1", "oc_1 1 ou_1 on_1", "oc_1 1,group oc_2 1 2", "oc_1 1,group oc_2 1 x -", "group oc_2 1 2 -"} {
		if _, err := readPlaces(bad); err == nil {
			t.Errorf("%q is a place", bad)
		}
	}
}
