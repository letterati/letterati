package lark

import (
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/lark/larktest"
)

const register = "/oauth/v1/app/registration"

// people are the agents a scan is for, without a database.
type people struct {
	mu      sync.Mutex
	gone    error
	fail    []error
	bot     *im.Bot
	peer    *im.Person
	changed int
}

func (p *people) Called(context.Context, uuid.UUID) (string, string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return "Ada & Bo", "zh-Hans", p.gone
}

func (p *people) Connect(_ context.Context, _ uuid.UUID, b im.Bot, peer *im.Person) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.fail) > 0 {
		err := p.fail[0]
		p.fail = p.fail[1:]
		return err
	}
	p.bot, p.peer = &b, peer
	return nil
}

func (p *people) Changed() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.changed++
}

func (p *people) has() (*im.Bot, *im.Person, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.bot, p.peer, p.changed
}

type scanning struct {
	*Scans
	t      *testing.T
	server *larktest.Server
	clock  *clock.Fake
	people *people
	agent  uuid.UUID
	log    *strings.Builder
	stop   func()
}

func scan(t *testing.T) *scanning {
	t.Helper()
	s, l, c := served(t)
	w := &scanning{t: t, server: s, clock: c, people: &people{}, agent: uuid.New(), log: &strings.Builder{}}
	w.Scans = NewScans(l, w.people, slog.New(slog.NewTextHandler(w.log, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() { w.Run(ctx) })
	w.stop = sync.OnceFunc(func() { cancel(); running.Wait() })
	t.Cleanup(w.stop)
	if err := w.Begin(t.Context(), w.agent); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *scanning) polls(n int) {
	w.t.Helper()
	w.passes("it asks", func() bool { return w.server.Asked(register) >= 1+n })
}

func (w *scanning) passes(what string, so func() bool) {
	w.t.Helper()
	until(w.t, what, func() bool {
		if so() {
			return true
		}
		w.clock.Advance(500 * time.Millisecond)
		time.Sleep(2 * time.Millisecond)
		return so()
	})
}

func (w *scanning) ends(want State) {
	w.t.Helper()
	w.passes("its end", func() bool { now, ok := w.Of(w.agent); return ok && now.State != Waiting })
	if now, _ := w.Of(w.agent); now.State != want {
		w.t.Errorf("it ended with %d, not %d", now.State, want)
	}
	if bot, _, changed := w.people.has(); bot != nil || changed < 2 {
		w.t.Errorf("an account %v, told %d times", bot, changed)
	}
}

// An app is asked for that is called as the agent is, and may do as little as
// needed.
func TestTheCode(t *testing.T) {
	w := scan(t)
	now, ok := w.Of(w.agent)
	if !ok || now.State != Waiting || !now.Expires.Equal(start.Add(10*time.Minute)) {
		t.Fatalf("%+v", now)
	}
	at, err := url.Parse(now.URL)
	if err != nil {
		t.Fatal(err)
	}
	q := at.Query()
	addons := q.Get("addons")
	q.Del("addons")
	want := url.Values{"user_code": {"ABCD"}, "from": {"sdk"}, "tp": {"sdk"}, "source": {"letterati"}, "name": {"Ada & Bo"}, "desc": {"Letterati 里的 Agent"}, "createOnly": {"true"}}
	if at.Host != "open.feishu.cn" || at.Path != "/page/launcher" || !reflect.DeepEqual(q, want) {
		t.Errorf("%s", now.URL)
	}
	z, err := gzip.NewReader(base64.NewDecoder(base64.RawURLEncoding, strings.NewReader(addons)))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(z)
	if string(raw) != `{"events":{"items":{"tenant":["im.message.receive_v1","im.chat.member.bot.added_v1","im.chat.member.bot.deleted_v1","im.chat.disbanded_v1","im.message.reaction.created_v1","im.message.reaction.deleted_v1"]}},"preset":false,"scopes":{"tenant":["im:message:send_as_bot","im:resource","im:message.p2p_msg:readonly","im:message:readonly","application:application:patch","im:message.group_at_msg:readonly","im:message.group_msg","im:chat:readonly","im:chat.members:write_only","im:message.reactions:write_only"]}}` || err != nil {
		t.Errorf("%s, %v", raw, err)
	}
	// A second press of the button is the same attempt.
	if err := w.Begin(t.Context(), w.agent); err != nil || w.server.Asked(register) != 1 {
		t.Errorf("%v, asked %d times", err, w.server.Asked(register))
	}
	if _, ok := w.Of(uuid.New()); ok {
		t.Error("another agent has it as well")
	}
}

func TestAScanFromEitherBrand(t *testing.T) {
	for _, of := range []string{larktest.Feishu, larktest.Lark} {
		t.Run(of, func(t *testing.T) {
			w := scan(t)
			w.polls(2)
			a := w.server.Agree(of)
			var bot *im.Bot
			var peer *im.Person
			w.passes("it is connected", func() bool { bot, peer, _ = w.people.has(); return bot != nil })
			var with credential
			if err := json.Unmarshal(bot.Credential, &with); err != nil {
				t.Fatal(err)
			}
			if bot.Platform != "lark" || bot.Account != a.ID || bot.Name != a.Name || bot.Handle != "" || with != (credential{a.Secret, brand(of), a.User}) || *peer != (im.Person{ID: a.User}) {
				t.Errorf("%+v by %+v", bot, peer)
			}
			want := map[string]string{larktest.Feishu: "Feishu", larktest.Lark: "Lark"}[of]
			if name := new(Lark).Name(bot.Credential); name != want {
				t.Errorf("it is called %s, not %s", name, want)
			}
			until(t, "it is over", func() bool { _, ok := w.Of(w.agent); return !ok })
		})
	}
}

func TestLarkWantsToBeAskedLess(t *testing.T) {
	w := scan(t)
	w.server.Say("slow_down")
	w.polls(2)
	w.server.Say("authorization_pending")
	before, began := w.server.Asked(register), w.clock.Now()
	// The clock goes on while an answer is on its way: on a busy machine the three
	// take longer than their thirty seconds.
	w.passes("it asks", func() bool { return w.server.Asked(register) >= before+3 })
	if took := w.clock.Now().Sub(began); took < 30*time.Second || took > 2*time.Minute {
		t.Errorf("three times in %s", took)
	}
}

func TestDeclined(t *testing.T) {
	w := scan(t)
	w.server.Say("access_denied")
	w.ends(Declined)
	// It can be begun again at once, and is forgotten after a while.
	if err := w.Begin(t.Context(), w.agent); err != nil {
		t.Fatal(err)
	}
	if now, _ := w.Of(w.agent); now.State != Waiting {
		t.Errorf("%+v", now)
	}
	w.server.Say("access_denied")
	w.ends(Declined)
	w.clock.Advance(remembered)
	if _, ok := w.Of(w.agent); ok {
		t.Error("it is still told")
	}
}

func TestRunOut(t *testing.T) {
	w := scan(t)
	w.server.Say("expired_token")
	w.ends(Expired)
	if err := w.Begin(t.Context(), w.agent); err != nil {
		t.Fatal(err)
	}
	// Nor does it wait for ever for Lark to say so, and Lark being away for a while
	// changes nothing.
	began := w.clock.Now()
	w.server.Next(register, larktest.HangUp, func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusBadGateway) })
	w.ends(Expired)
	if took := w.clock.Now().Sub(began); took < 10*time.Minute || took > 11*time.Minute {
		t.Errorf("after %s", took)
	}
	w.stop()
	if log := w.log.String(); !strings.Contains(log, "could not be asked") || strings.Contains(log, "device-code") {
		t.Errorf("%s", log)
	}
}

func TestNoAccountComesOfIt(t *testing.T) {
	for name, c := range map[string]struct {
		do func(w *scanning)
	}{
		"nobody is named": {func(w *scanning) { w.server.Give(w.server.Add(larktest.Feishu, "x"), "") }},
		"the agent is gone": {func(w *scanning) {
			w.people.fail = []error{im.ErrNone}
			w.server.Agree(larktest.Feishu)
		}},
		"another agent has it": {func(w *scanning) {
			w.people.fail = []error{&im.TakenError{Agent: "Bea"}}
			w.server.Agree(larktest.Feishu)
		}},
		"no database": {func(w *scanning) {
			w.people.fail = slices.Repeat([]error{errors.New("no database")}, 100)
			w.server.Agree(larktest.Feishu)
		}},
		"something new": {func(w *scanning) { w.server.Say("out_of_order") }},
	} {
		t.Run(name, func(t *testing.T) {
			w := scan(t)
			c.do(w)
			w.ends(Failed)
			w.stop()
			if log := w.log.String(); strings.Contains(log, "made+up") || strings.Contains(log, "device-code") {
				t.Error(log)
			}
		})
	}
}

// Lark gives the secret away once, so a database that is away for a moment is not
// the end of it.
func TestTheDatabaseIsBack(t *testing.T) {
	w := scan(t)
	w.people.fail = []error{errors.New("no database"), errors.New("no database")}
	w.server.Agree(larktest.Feishu)
	w.passes("it is connected", func() bool { bot, _, _ := w.people.has(); return bot != nil })
}

func TestNothingToScan(t *testing.T) {
	w := scan(t)
	other := uuid.New()
	w.server.Next(register, larktest.HangUp, func(rw http.ResponseWriter, _ *http.Request) { _, _ = rw.Write([]byte(`{"error":"unsupported"}`)) })
	for range 2 {
		if err := w.Begin(t.Context(), other); err == nil {
			t.Error("it began")
		}
	}
	w.people.mu.Lock()
	w.people.gone = im.ErrNone
	w.people.mu.Unlock()
	if err := w.Begin(t.Context(), other); !errors.Is(err, im.ErrNone) {
		t.Errorf("%v", err)
	}
	if _, ok := w.Of(other); ok {
		t.Error("there is one")
	}
}
