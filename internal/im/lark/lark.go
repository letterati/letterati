// Package lark is the adapter of internal/im for Lark, which is called Feishu in
// China: one platform at two addresses, with the same API. An agent's account
// there is an app of the user's own that is a bot. It is made by scanning a code
// (Scans), and what is written to it comes over a socket, so that nothing here
// has to be reachable from outside.
//
// The API is documented at https://open.larksuite.com/document and
// https://open.feishu.cn/document. How the code and the socket work is not; that
// is from the vendor's own library, github.com/larksuite/oapi-sdk-go.
//
// No error leaves this package with an app's secret, its token or the address of
// its socket in it (internal/im/wire).
package lark

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/wire"
)

// Platform is what Lark is called in the database.
const Platform = "lark"

const (
	// patience is how long any answer may take.
	patience = 20 * time.Second
	// early is how long before its end a token is not used any more.
	early = 5 * time.Minute
	// maxAnswer is how many bytes of an answer are read: fifty messages, each as
	// long as may be.
	maxAnswer = 32 << 20
)

// Lark speaks with Lark and Feishu.
type Lark struct {
	api   string
	clock clock.Clock
	http  *http.Client

	mu   sync.Mutex
	apps map[string]*app // by account
}

// New returns an adapter. api is empty, or the address of something that stands
// in for all the hosts there are: it is asked with the name of the host first in
// the path. The proxy settings of the environment apply.
func New(api string, c clock.Clock) *Lark {
	return &Lark{api: strings.TrimRight(api, "/"), clock: c, http: wire.Client(), apps: map[string]*app{}}
}

// Name is what users call it. The same code is scanned with either, so which of
// the two it is shows only afterwards.
func (l *Lark) Name(raw []byte) string {
	var with credential
	if json.Unmarshal(raw, &with) == nil {
		switch with.Brand {
		case feishu:
			return "Feishu"
		case larks:
			return "Lark"
		}
	}
	return "Lark / 飞书"
}

func (l *Lark) at(host string) string {
	if l.api == "" {
		return "https://" + host
	}
	return l.api + "/" + host
}

// brand is where somebody has their account: the two know nothing of each
// other's users and apps.
type brand string

const (
	feishu brand = "feishu"
	larks  brand = "lark"
)

func (b brand) open() string {
	if b == larks {
		return "open.larksuite.com"
	}
	return "open.feishu.cn"
}

func (b brand) accounts() string {
	if b == larks {
		return "accounts.larksuite.com"
	}
	return "accounts.feishu.cn"
}

// credential is what is kept of an app besides its id.
type credential struct {
	Secret string `json:"secret"`
	Brand  brand  `json:"brand"`
	// User is who made the app, by the id they have for it. Whoever else writes to it is
	// somebody from outside (internal/im).
	User string `json:"user"`
}

// app is one at work, with what need not be kept.
type app struct {
	id string
	credential

	mu    sync.Mutex
	token string
	until time.Time

	// chat is the one with the user, once something was sent there and found is
	// closed.
	chat  string
	knows sync.Once
	found chan struct{}

	// sending is the key of the latest file that was sent and uploaded what Lark
	// calls it: when nobody knows whether it arrived, the same has to be sent with
	// that key. Only Send uses them.
	sending, uploaded string

	// open and name are what the app is known by itself, and to groups the messages that
	// it sent there last; mu guards them.
	open, name string
	toGroups   []string

	// publishing is held while the settings of the app are changed.
	publishing sync.Mutex
}

func (a *app) know(chat string) {
	if chat != "" {
		a.knows.Do(func() { a.chat = chat; close(a.found) })
	}
}

// self is the id that the app has for itself in chats, and what it is called.
func (a *app) self() (open, name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.open, a.name
}

// say remembers a message to a group, and said reports whether it was one of the latest.
func (a *app) say(message string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.toGroups = append(a.toGroups, message); len(a.toGroups) > maxSaid {
		a.toGroups = slices.Delete(a.toGroups, 0, len(a.toGroups)-maxSaid)
	}
}

func (a *app) said(message string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Contains(a.toGroups, message)
}

func (l *Lark) app(c im.Connection) (*app, error) {
	var with credential
	if err := json.Unmarshal(c.Credential, &with); err != nil {
		return nil, &im.Trouble{Problem: im.ProblemRefused}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.apps[c.Account]
	if a == nil || a.credential != with {
		a = &app{id: c.Account, credential: with, found: make(chan struct{})}
		l.apps[c.Account] = a
	}
	return a, nil
}

// refusal is Lark saying no: it has done nothing of what it was asked.
type refusal struct {
	Status, Code int
	Msg          string
	// After is how long it wants not to be asked.
	After time.Duration
}

func (r *refusal) Error() string { return fmt.Sprintf("lark: %d %s", r.Code, r.Msg) }

// Detail is what it said, for the user to read or look up.
func (r *refusal) detail() string {
	return fmt.Sprintf("%s (%d)", strings.TrimRight(r.Msg, ". "), r.Code)
}

// The codes are those of
// https://open.feishu.cn/document/ukTMukTMukTM/ugjM14COyUjL4ITN and of the pages
// on each method.
var (
	// stale says that a token is not valid, or not any more.
	stale = []int{99991661, 99991663, 99991664, 99991665, 99991668, 99991671, 99991677}
	// passing says that it may be otherwise soon: too many calls, for a second or a
	// whole month, or trouble of Lark's own.
	passing = []int{1, 5000, 10012, 10013, 55001, 90217, 230020, 232019, 232096, 234044, 1000004, 1000005, 99991400, 99991403, socketTrouble}
	// disabled says that the app was switched off, or taken out of the user's
	// organisation.
	disabled = []int{10014, 20009, 99991662, 99991673}
	// unready says that the app is no bot. It was made as one, so what makes it one
	// has not been allowed yet.
	unready = []int{11205, 230006, 232025, 234007}
	// credentials says that the app or its secret is not known, or still not after a
	// new token.
	credentials = append([]int{10003, 10015}, stale...)
)

// These say that the app lacks a permission, and that a file has more than the
// 100 MB that Lark gives out in one piece.
const (
	unallowed = 99991672
	tooBig    = 234037
)

func (r *refusal) passes() bool {
	return r.Status >= 500 || r.Status == http.StatusTooManyRequests || slices.Contains(passing, r.Code)
}

// ofApp says that the refusal is about the app, whatever it asked for. It may be
// otherwise once somebody has done something about that.
func (r *refusal) ofApp() bool {
	return slices.Contains(credentials, r.Code) || slices.Contains(disabled, r.Code) || slices.Contains(unready, r.Code)
}

// trouble is what an error says about the app, where it does.
func trouble(err error) error {
	r, ok := errors.AsType[*refusal](err)
	switch {
	case !ok || r.passes():
		return err
	case r.Code == socketsFull:
		return &im.Trouble{Problem: im.ProblemElsewhere, Detail: r.detail()}
	case slices.Contains(unready, r.Code):
		return &im.Trouble{Problem: im.ProblemUnapproved, Detail: r.detail()}
	// A wrong secret has been seen to come with the code of an app that is off.
	case slices.Contains(disabled, r.Code) && !strings.Contains(strings.ToLower(r.Msg), "secret"):
		return &im.Trouble{Problem: im.ProblemDisabled, Detail: r.detail()}
	}
	return &im.Trouble{Problem: im.ProblemRefused, Detail: r.detail()}
}

// call asks the API one thing as an app; body may be a wire.Form, which takes the
// time it needs. It returns a *refusal when Lark says no, and wire.Unheard when it
// was not asked; after any other error it may have been.
func (l *Lark) call(ctx context.Context, a *app, method, path string, params url.Values, body, result any) error {
	return l.as(ctx, a, func(token string) error {
		return l.ask(ctx, method, a.Brand.open(), path+query(params), token, body, result, a.Secret, token)
	})
}

// as does something with a token of an app, and once more with another when that
// one is not good any more.
func (l *Lark) as(ctx context.Context, a *app, do func(token string) error) error {
	for again := false; ; again = true {
		token, err := l.token(ctx, a)
		if err != nil {
			// Without one the question itself was not asked, whatever became of that
			// about the token.
			if _, ok := errors.AsType[*refusal](err); ok {
				return err
			}
			return wire.Never(err)
		}
		err = do(token)
		if r, ok := errors.AsType[*refusal](err); !ok || again || !slices.Contains(stale, r.Code) {
			return err
		}
		a.mu.Lock()
		if a.token == token {
			a.token = ""
		}
		a.mu.Unlock()
	}
}

func query(params url.Values) string {
	if len(params) == 0 {
		return ""
	}
	return "?" + params.Encode()
}

// token is what the app shows with each call. It is good for two hours.
func (l *Lark) token(ctx context.Context, a *app) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.token != "" && l.clock.Now().Before(a.until) {
		return a.token, nil
	}
	var got struct {
		Token  string `json:"tenant_access_token"`
		Expire int    `json:"expire"`
	}
	began := l.clock.Now()
	err := l.ask(ctx, http.MethodPost, a.Brand.open(), "/open-apis/auth/v3/tenant_access_token/internal", "", map[string]string{"app_id": a.id, "app_secret": a.Secret}, &got, a.Secret)
	if err != nil {
		return "", err
	}
	if got.Token == "" {
		return "", errors.New("lark: no token came")
	}
	a.token, a.until = got.Token, began.Add(time.Duration(got.Expire)*time.Second-early)
	return a.token, nil
}

// ask sends one question to a host. Every answer has a code, which is 0 when it
// was done.
func (l *Lark) ask(ctx context.Context, method, host, path, token string, body, result any, secrets ...string) error {
	name, _, _ := strings.Cut(path, "?")
	fail := func(err error) error { return fmt.Errorf("lark: %s %s: %w", method, name, err) }
	req, stop, err := l.request(ctx, method, l.at(host)+path, token, body)
	defer stop()
	if err != nil {
		return wire.Never(fail(err))
	}
	res, err := wire.Ask(l.http, req, maxAnswer, secrets...)
	if err != nil {
		return fail(err)
	}
	if err := refused(res, secrets...); err != nil {
		if _, ok := errors.AsType[*refusal](err); ok {
			return err
		}
		return fail(err)
	}
	if err := json.Unmarshal(res.Body, result); err != nil {
		return fail(errors.New("the answer is not as expected"))
	}
	return nil
}

func (l *Lark) request(ctx context.Context, method, address, token string, body any) (req *http.Request, stop func(), err error) {
	stop = func() {}
	if form, ok := body.(wire.Form); ok {
		req, err = form.Post(ctx, address)
	} else {
		ctx, stop = context.WithTimeout(ctx, patience)
		raw := []byte(nil)
		if body != nil {
			if raw, err = encode(body); err != nil {
				return nil, stop, err
			}
		}
		if req, err = http.NewRequestWithContext(ctx, method, address, bytes.NewReader(raw)); err != nil {
			return nil, stop, errors.New("the address is not valid")
		}
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	if err == nil && token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req, stop, err
}

// refused is a *refusal when an answer says no, and another error when it is none
// of the API's.
func refused(res *wire.Answer, secrets ...string) error {
	var said struct {
		Code *int   `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(res.Body, &said); err != nil || said.Code == nil {
		// Something on the way answered instead.
		if res.Code == http.StatusServiceUnavailable || res.Code == http.StatusTooManyRequests {
			return &refusal{Status: res.Code, Msg: res.Status, After: after(res)}
		}
		return fmt.Errorf("no answer of the API's: %s", res.Status)
	}
	if *said.Code != 0 {
		return &refusal{Status: res.Code, Code: *said.Code, Msg: wire.Hide(said.Msg, secrets...), After: after(res)}
	}
	return nil
}

// after is how many seconds Lark wants to be left alone for.
func after(res *wire.Answer) time.Duration {
	n, err := strconv.Atoi(res.Header.Get("x-ogw-ratelimit-reset"))
	if err != nil || n < 0 || n > 24*60*60 {
		return 0
	}
	return time.Duration(n) * time.Second
}

// encode is JSON without signs written in another way than they have to be: Lark
// counts how long it is.
func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), err
}

// stands asks how an app stands, and what it is called.
func (l *Lark) stands(ctx context.Context, a *app) (name string, err error) {
	var got struct {
		Bot struct {
			Status int    `json:"activate_status"`
			Name   string `json:"app_name"`
			Open   string `json:"open_id"`
		} `json:"bot"`
	}
	got.Bot.Status = -1
	if err := l.call(ctx, a, http.MethodGet, "/open-apis/bot/v3/info", nil, nil, &got); err != nil {
		return "", trouble(err)
	}
	a.mu.Lock()
	a.open, a.name = got.Bot.Open, got.Bot.Name
	a.mu.Unlock()
	switch got.Bot.Status {
	case 0, 3: // nobody has installed it yet, or not switched it on after that
		err = &im.Trouble{Problem: im.ProblemUnapproved}
	case 1, 5, 6: // switched off, or the organisation's plan is over
		err = &im.Trouble{Problem: im.ProblemDisabled}
	}
	return got.Bot.Name, err
}
