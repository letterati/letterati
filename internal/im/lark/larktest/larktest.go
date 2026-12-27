// Package larktest is a Lark of its own for a test: both hosts, the phone that
// scans a code, the apps, their chats and their sockets. Nothing of it leaves the
// machine. It is written from the documentation and not from internal/im/lark.
package larktest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/encoding/protowire"
)

// The hosts of both brands.
const (
	Feishu = "feishu"
	Lark   = "lark"
)

// Server is that Lark. Its address stands in for all hosts: the name of the one
// that is asked comes first in the path.
type Server struct {
	URL string

	mu     sync.Mutex
	now    func() time.Time
	codes  []*code
	apps   map[string]*App
	groups []*Group
	put    []*Reaction
	next   map[string][]http.HandlerFunc
	asked  map[string]int
	number int
	close  func()
}

type code struct {
	device, brand, state string
	app                  *App
	user                 string
}

// App is one that was made here, with its chat with the user.
type App struct {
	ID, Secret, Brand, Name, User string

	s       *Server
	status  int
	full    bool
	muted   bool
	ping    int
	tokens  map[string]time.Time
	latest  string
	written []Message
	sent    []Sent
	keys    map[string]int
	// files are those of its chat, by their keys, and uploads those it gave.
	files   map[string]string
	uploads map[string]Upload
	bare    bool
	// calm says that it may not put reactions on messages.
	calm  bool
	lines []*line
	// opening is held while a socket is being accepted.
	opening sync.RWMutex
	acked   []string
	// external are the people who wrote to it besides the user, and what they are called.
	external map[string]string
	// knows says that the app may ask for names, which none may as it is made.
	knows bool
	// scopes are the permissions it has for groups.
	scopes []string
	// draft is what it is to be called once that is published. Outside means that it
	// was not made where the API can change it, and reviews that somebody has yet to
	// allow what was published.
	draft            string
	outside, reviews bool
	// avatar is what is in the picture that everybody sees. avatars are those it handed
	// in, by their address, and drawn is that of the one to be published.
	avatar, drawn string
	avatars       map[string]string
}

// Message is one in the chat.
type Message struct {
	ID, Type, Content string
	At                time.Time
	// From is who wrote it; the user where it is empty. Chat is where; the one with the
	// user where it is empty.
	From, Chat string
	// Parent is the one that it is a reply to.
	Parent   string
	Deleted  bool
	Mentions []Mention
}

// Mention is somebody named in a message.
type Mention struct{ Key, ID, Name string }

// Sent is what an app has sent.
type Sent struct {
	To, Type, Content, Key, ReplyTo string
	// InTopic says that it went to a topic of a group.
	InTopic bool
}

// Upload is a file that an app gave. Kind is image or file.
type Upload struct {
	Kind, Name, Content string
	// Length is that of something said aloud, in milliseconds.
	Length string
}

// Text is the words of it.
func (s Sent) Text() string {
	var c struct {
		Text string `json:"text"`
		Post struct {
			Title   string `json:"title"`
			Content [][]struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"zh_cn"`
	}
	_ = json.Unmarshal([]byte(s.Content), &c)
	out := c.Text
	if c.Post.Title != "" {
		out = c.Post.Title + ": "
	}
	for _, line := range c.Post.Content {
		for _, piece := range line {
			out += piece.Text
		}
	}
	return out
}

type line struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

// New starts one whose time is now's. Close ends it.
func New(now func() time.Time) *Server {
	s := &Server{now: now, apps: map[string]*App{}, next: map[string][]http.HandlerFunc{}, asked: map[string]int{}}
	h := httptest.NewServer(s)
	s.URL = h.URL
	s.close = func() { s.drop(); h.CloseClientConnections(); h.Close() }
	return s
}

// On is one that is served by somebody else, at an address.
func On(address string, now func() time.Time) *Server {
	return &Server{URL: address, now: now, apps: map[string]*App{}, next: map[string][]http.HandlerFunc{}, asked: map[string]int{}, close: func() {}}
}

// Close ends it.
func (s *Server) Close() { s.close() }

func (s *Server) drop() {
	s.mu.Lock()
	all := slices.Collect(maps.Values(s.apps))
	s.mu.Unlock()
	for _, a := range all {
		a.Drop()
	}
}

// Next is what the next question to a path is answered with, instead of what it
// would be. Several are for several questions. A path with a method before it, as
// in "POST /x", is for that one only.
func (s *Server) Next(path string, h ...http.HandlerFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next[path] = append(s.next[path], h...)
}

// Refuse answers with an error of the API's.
func Refuse(status, code int, msg string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": code, "msg": msg})
	}
}

// HangUp ends the connection without an answer.
func HangUp(w http.ResponseWriter, _ *http.Request) {
	conn, _, err := w.(http.Hijacker).Hijack()
	if err == nil {
		_ = conn.Close()
	}
}

// Lose does what is asked, and ends the connection without an answer.
func (s *Server) Lose(w http.ResponseWriter, r *http.Request) {
	// Not by ServeHTTP: what Next has is for the questions after this one.
	s.answer(httptest.NewRecorder(), r)
	HangUp(w, r)
}

// Asked is how often a path was asked for.
func (s *Server) Asked(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asked[path]
}

// Add makes an app without a scan.
func (s *Server) Add(brand, name string) *App {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.add(brand, name, "ou_kim"+strconv.Itoa(len(s.apps)+1))
}

func (s *Server) add(brand, name, user string) *App {
	n := len(s.apps) + 1
	a := &App{
		ID: "cli_" + strconv.Itoa(n), Secret: fmt.Sprintf("made+up/secret=%d", n), Brand: brand, Name: name, User: user,
		s: s, status: 2, ping: 120, tokens: map[string]time.Time{}, keys: map[string]int{}, files: map[string]string{}, uploads: map[string]Upload{}, external: map[string]string{},
		scopes: []string{HearsAll, HearsAt, SeesChats, Leaves},
	}
	s.apps[a.ID] = a
	return a
}

// Agree has the user scan the latest code and agree, in an organisation of a
// brand. asked is what they would have been shown.
func (s *Server) Agree(brand string) *App {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.codes[len(s.codes)-1]
	c.app = s.add(brand, "Made by a scan", "ou_kim"+strconv.Itoa(len(s.apps)+1))
	c.brand, c.user, c.state = brand, c.app.User, "agreed"
	return c.app
}

// Give has the latest code end with an app that is there already; of nobody, when
// user is empty.
func (s *Server) Give(a *App, user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.codes[len(s.codes)-1]
	c.app, c.brand, c.user, c.state = a, a.Brand, user, "agreed"
}

// Say is the error that is said about the latest code from now on, such as
// access_denied.
func (s *Server) Say(state string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.codes[len(s.codes)-1].state = state
}

// App is one by its id; nil when there is none.
func (s *Server) App(id string) *App {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.apps[id]
}

// Status sets how the app stands, as bot/v3/info tells it: 2 is well.
func (a *App) Status(n int) { a.change(func() { a.status = n }) }

// Full says that the app has as many sockets as it may.
func (a *App) Full(is bool) { a.change(func() { a.full = is }) }

// Mute has its sockets stay open, and nothing come over them any more.
func (a *App) Mute(is bool) { a.change(func() { a.muted = is }) }

// Ping is how often it wants to hear of a socket, in seconds.
func (a *App) Ping(seconds int) { a.change(func() { a.ping = seconds }) }

// Bare takes away the permission to upload files, as an app has none that was made
// before that was asked for.
func (a *App) Bare() { a.change(func() { a.bare = true }) }

// Put has a file ready in the chat, by its key.
func (a *App) Put(key, content string) { a.change(func() { a.files[key] = content }) }

// Uploaded is what a message that was sent shows; nothing when it is no file, or
// was not sent as what it was given as.
func (a *App) Uploaded(m Sent) Upload {
	var c map[string]string
	_ = json.Unmarshal([]byte(m.Content), &c)
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	return a.uploads[cmp.Or(c["image_key"], c["file_key"])]
}

// Forget makes every token there is worth nothing.
func (a *App) Forget() { a.change(func() { a.tokens = map[string]time.Time{} }) }

// Renew gives the app another secret.
func (a *App) Renew() { a.change(func() { a.Secret += "0" }) }

func (a *App) change(fn func()) {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	fn()
}

// Chat is the id of the chat with the user.
func (a *App) Chat() string { return "oc_" + a.ID }

// ChatWith is the id of the chat with somebody else.
func (a *App) ChatWith(user string) string { return a.Chat() + "_" + user }

// Union is the id that somebody has for every app.
func Union(user string) string { return "on_" + strings.TrimPrefix(user, "ou_") }

// Knows gives the app the permission to ask what people are called.
func (a *App) Knows() { a.change(func() { a.knows = true }) }

// Outside says that the app was made where its API cannot change it.
func (a *App) Outside() { a.change(func() { a.outside = true }) }

// Reviews has what the app publishes wait for somebody.
func (a *App) Reviews(is bool) { a.change(func() { a.reviews = is }) }

// Called is what everybody sees it is called.
func (a *App) Called() (name string) {
	a.change(func() { name = a.Name })
	return name
}

// Avatar is what is in the picture that everybody sees.
func (a *App) Avatar() (content string) {
	a.change(func() { content = a.avatar })
	return content
}

// KeepOf puts words of somebody who is not the user into their chat, and WriteAs has
// them write these.
func (a *App) KeepOf(user, name, text string) Message {
	a.change(func() { a.external[user] = name })
	content, _ := json.Marshal(map[string]string{"text": text})
	return a.Keep(Message{Type: "text", Content: string(content), From: user, Chat: a.ChatWith(user)})
}

func (a *App) WriteAs(user, name, text string) Message {
	m := a.KeepOf(user, name, text)
	a.Push(m, "p2p", 1)
	return m
}

// Sent is all it has sent.
func (a *App) Sent() []Sent {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	return slices.Clone(a.sent)
}

// Acked are the messages whose events were answered.
func (a *App) Acked() []string {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	return slices.Clone(a.acked)
}

// Lines is how many sockets it has.
func (a *App) Lines() int {
	a.opened()
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	return len(a.lines)
}

// opened waits for the sockets that the adapter may know of already, while they
// are not among the lines yet.
func (a *App) opened() {
	a.opening.Lock()
	defer a.opening.Unlock()
}

// Drop closes its sockets.
func (a *App) Drop() {
	a.opened()
	a.s.mu.Lock()
	all := a.lines
	a.lines = nil
	a.s.mu.Unlock()
	for _, l := range all {
		_ = l.conn.CloseNow()
	}
}

// Keep puts a message into the chat without telling anybody, as when no socket is
// there. It returns it as it is there.
func (a *App) Keep(m Message) Message {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	a.s.number++
	if m.ID == "" {
		m.ID = "om_" + strconv.Itoa(a.s.number)
	}
	if m.At.IsZero() {
		m.At = a.s.now()
	}
	if m.From == "" {
		m.From = a.User
	}
	if m.Chat == "" {
		m.Chat = a.Chat()
	}
	a.written = append(a.written, m)
	return m
}

// Write has the user write some words.
func (a *App) Write(text string) Message {
	content, _ := json.Marshal(map[string]string{"text": text})
	m := a.Keep(Message{Type: "text", Content: string(content)})
	a.Push(m, "p2p", 1)
	return m
}

// Push sends the event of a message, in so many frames.
func (a *App) Push(m Message, chat string, frames int) {
	mentions := []any{}
	for _, w := range m.Mentions {
		mentions = append(mentions, map[string]any{"key": w.Key, "name": w.Name, "id": map[string]string{"open_id": w.ID}})
	}
	raw, _ := json.Marshal(map[string]any{
		"schema": "2.0",
		"header": map[string]string{"event_id": "e_" + m.ID, "event_type": "im.message.receive_v1", "app_id": a.ID},
		"event": map[string]any{
			"sender": map[string]any{"sender_id": map[string]string{"open_id": m.From, "union_id": Union(m.From)}, "sender_type": "user"},
			"message": map[string]any{
				"message_id": m.ID, "create_time": strconv.FormatInt(m.At.UnixMilli(), 10), "chat_id": m.Chat, "chat_type": chat,
				"message_type": m.Type, "content": m.Content, "mentions": mentions, "parent_id": m.Parent,
			},
		},
	})
	a.Raw(m.ID, raw, frames)
}

// Raw sends an event as it is given.
func (a *App) Raw(id string, raw []byte, frames int) {
	a.opened()
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if len(a.lines) == 0 || a.muted {
		return
	}
	// Only one of them gets it.
	l := a.lines[len(a.lines)-1]
	for i := range frames {
		part := raw[i*len(raw)/frames : (i+1)*len(raw)/frames]
		l.send(1, map[string]string{"type": "event", "message_id": id, "sum": strconv.Itoa(frames), "seq": strconv.Itoa(i), "trace_id": "t"}, part)
	}
}

func (l *line) send(method uint64, headers map[string]string, payload []byte) {
	var b []byte
	for num, v := range map[protowire.Number]uint64{1: 7, 2: 9, 3: 5, 4: method} {
		b = protowire.AppendVarint(protowire.AppendTag(b, num, protowire.VarintType), v)
	}
	for k, v := range headers {
		var h []byte
		h = protowire.AppendString(protowire.AppendTag(h, 1, protowire.BytesType), k)
		h = protowire.AppendString(protowire.AppendTag(h, 2, protowire.BytesType), v)
		b = protowire.AppendBytes(protowire.AppendTag(b, 5, protowire.BytesType), h)
	}
	b = protowire.AppendBytes(protowire.AppendTag(b, 8, protowire.BytesType), payload)
	l.mu.Lock()
	defer l.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = l.conn.Write(ctx, websocket.MessageBinary, b)
}

// ServeHTTP answers for all hosts.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, path := where(r)
	s.mu.Lock()
	s.asked[path]++
	for _, of := range []string{r.Method + " " + path, path} {
		if q := s.next[of]; len(q) > 0 {
			s.next[of] = q[1:]
			s.mu.Unlock()
			q[0](w, r)
			return
		}
	}
	s.mu.Unlock()
	s.answer(w, r)
}

// where is which host is asked, and for what.
func where(r *http.Request) (host, path string) {
	host, path, _ = strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	return host, "/" + path
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request) {
	host, path := where(r)
	_ = r.ParseForm()
	switch host {
	case "accounts.feishu.cn", "accounts.larksuite.com":
		s.register(w, r, brandOf(host))
	case "open.feishu.cn", "open.larksuite.com":
		if path == "/socket" {
			s.socket(w, r)
			return
		}
		s.open(w, r, brandOf(host), path)
	default:
		http.NotFound(w, r)
	}
}

func brandOf(host string) string {
	if strings.HasSuffix(host, "larksuite.com") {
		return Lark
	}
	return Feishu
}

func (s *Server) register(w http.ResponseWriter, r *http.Request, brand string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	answer := func(status int, v map[string]any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	if r.Form.Get("action") == "begin" {
		if r.Form.Get("archetype") != "PersonalAgent" || r.Form.Get("auth_method") != "client_secret" || r.Form.Get("request_user_info") != "open_id" {
			answer(400, map[string]any{"error": "invalid_request"})
			return
		}
		c := &code{device: fmt.Sprintf("device-code-%d", len(s.codes)+1), state: "authorization_pending"}
		s.codes = append(s.codes, c)
		answer(200, map[string]any{
			"device_code": c.device, "interval": 5, "expire_in": 600, "user_code": "ABCD",
			"verification_uri": "https://open.feishu.cn/page/launcher", "verification_uri_complete": "https://open.feishu.cn/page/launcher?user_code=ABCD",
		})
		return
	}
	i := slices.IndexFunc(s.codes, func(c *code) bool { return c.device == r.Form.Get("device_code") })
	if r.Form.Get("action") != "poll" || i < 0 {
		answer(400, map[string]any{"error": "invalid_request"})
		return
	}
	switch c := s.codes[i]; {
	case c.state != "agreed":
		answer(400, map[string]any{"error": c.state, "error_description": "about " + c.device})
	case c.brand != brand:
		// The first host only knows where they belong.
		answer(200, map[string]any{"user_info": map[string]string{"tenant_brand": c.brand}, "error": "authorization_pending"})
	default:
		answer(200, map[string]any{
			"client_id": c.app.ID, "client_secret": c.app.Secret, "user_info": map[string]string{"open_id": c.user, "tenant_brand": c.brand},
		})
	}
}

func (s *Server) open(w http.ResponseWriter, r *http.Request, brand, path string) {
	var body map[string]string
	var all map[string]any
	var list []string
	var file Upload
	var base struct {
		All []struct {
			Key  string `json:"i18n_key"`
			Name string `json:"name"`
		} `json:"i18ns"`
		Avatar string `json:"avatar_url"`
	}
	if parts, err := r.MultipartReader(); err == nil {
		// Of a part of it nothing comes, however little is missing.
		body = map[string]string{}
		for {
			part, err := parts.NextPart()
			if errors.Is(err, io.EOF) {
				if _, err := io.Copy(io.Discard, r.Body); err != nil {
					return
				}
				break
			}
			content := []byte(nil)
			if err == nil {
				content, err = io.ReadAll(part)
			}
			if err != nil {
				return
			}
			if part.FileName() == "" {
				body[part.FormName()] = string(content)
			} else {
				file = Upload{Kind: part.FormName(), Name: part.FileName(), Content: string(content)}
			}
		}
	} else if r.Method == http.MethodPatch {
		_ = json.NewDecoder(r.Body).Decode(&base)
	} else if r.Method == http.MethodPost {
		_ = json.NewDecoder(r.Body).Decode(&all)
		body = map[string]string{}
		for k, v := range all {
			body[k] = fmt.Sprint(v)
		}
	} else if r.Method == http.MethodDelete {
		var ids struct {
			List []string `json:"id_list"`
		}
		_ = json.NewDecoder(r.Body).Decode(&ids)
		list = ids.List
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	no := func(status, code int, msg string) { Refuse(status, code, msg)(w, r) }
	yes := func(v map[string]any) {
		v["code"], v["msg"] = 0, "ok"
		_ = json.NewEncoder(w).Encode(v)
	}
	known := func(id, secret string) *App {
		if a := s.apps[id]; a != nil && a.Brand == brand && a.Secret == secret {
			return a
		}
		return nil
	}
	switch path {
	case "/open-apis/auth/v3/tenant_access_token/internal":
		a := known(body["app_id"], body["app_secret"])
		if a == nil {
			no(200, 10015, "app secret invalid")
			return
		}
		// The same one while it is good for long enough.
		if left := a.tokens[a.latest].Sub(s.now()); left < 30*time.Minute {
			s.number++
			a.latest = fmt.Sprintf("t-made-up-%d", s.number)
			a.tokens[a.latest] = s.now().Add(2 * time.Hour)
		}
		yes(map[string]any{"tenant_access_token": a.latest, "expire": int(a.tokens[a.latest].Sub(s.now()) / time.Second)})
		return
	case "/callback/ws/endpoint":
		a := known(body["AppID"], body["AppSecret"])
		switch {
		case a == nil:
			no(200, 1000040344, "app_id or app_secret is invalid")
		case a.full:
			no(200, 1000040350, "the number of connections exceeded the limit")
		default:
			q := url.Values{"device_id": {"1"}, "service_id": {"5"}, "app": {a.ID}, "ticket": {"ticket-of-" + a.ID}}
			yes(map[string]any{"data": map[string]any{
				"URL":          "ws" + strings.TrimPrefix(s.URL, "http") + "/open.feishu.cn/socket?" + q.Encode(),
				"ClientConfig": map[string]int{"ReconnectCount": -1, "ReconnectInterval": 120, "ReconnectNonce": 30, "PingInterval": a.ping},
			}})
		}
		return
	}
	if brand == Lark && strings.HasPrefix(path, "/open-apis/application/v7/") {
		http.Error(w, "404 page not found", http.StatusNotFound) // there is no such thing yet
		return
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	var a *App
	for _, one := range s.apps {
		if one.Brand == brand && token != "" && one.tokens[token].After(s.now()) {
			a = one
		}
	}
	switch {
	case a == nil:
		no(400, 99991663, "Invalid access token for authorization. Please make a request with token attached.")
	case path == "/open-apis/bot/v3/info":
		yes(map[string]any{"bot": map[string]any{"activate_status": a.status, "app_name": a.Name, "open_id": a.self()}})
	case path == "/open-apis/application/v7/applications/"+a.ID+"/base" && r.Method == http.MethodPatch:
		switch {
		case a.outside:
			no(403, 210021, "The specified application is not created via developer platform, can not modify by this API")
		case a.reviews && (a.draft != "" || a.drawn != ""):
			no(400, 210010, "Unable to update configurations, as the app is currently under review.")
		case base.Avatar != "" && a.avatars[base.Avatar] != "":
			a.drawn = base.Avatar
			yes(map[string]any{"data": map[string]any{}})
		case len(base.All) != 1 || base.All[0].Name == "" || base.All[0].Key != "zh_cn":
			no(400, 210011, "Param is invalid")
		default:
			a.draft = base.All[0].Name
			yes(map[string]any{"data": map[string]any{}})
		}
	case path == "/open-apis/application/v7/app_avatar/upload":
		if file.Kind != "avatar" || !strings.HasPrefix(file.Content, "\xff\xd8") || len(file.Content) > 2<<20 {
			no(400, 210011, "Param is invalid")
			return
		}
		if a.avatars == nil {
			a.avatars = map[string]string{}
		}
		at := fmt.Sprintf("https://example.org/avatars/%d", len(a.avatars)+1)
		a.avatars[at] = file.Content
		yes(map[string]any{"data": map[string]any{"url": at}})
	case path == "/open-apis/application/v7/applications/"+a.ID+"/publish" && r.Method == http.MethodPost:
		if body["mobile_default_ability"] != "bot" || body["pc_default_ability"] != "bot" || body["remark"] == "" || body["changelog"] == "" {
			no(400, 210304, "Missing required fields")
			return
		}
		if !a.reviews {
			if a.draft != "" {
				a.Name, a.draft = a.draft, ""
			}
			if a.drawn != "" {
				a.avatar, a.drawn = a.avatars[a.drawn], ""
			}
		}
		yes(map[string]any{"data": map[string]any{"version_id": "oav_1", "version": "1.0.1"}})
	case a.status != 2:
		no(400, 230013, "Bot has NO availability to this user.")
	case s.reacts(a, yes, no, r.Method, path, r.URL.Query(), all):
	case s.grouped(a, yes, no, r.Method, path, r.URL.Query(), body, list):
	case path == "/open-apis/im/v1/images", path == "/open-apis/im/v1/files":
		a.take(yes, no, strings.TrimSuffix(strings.TrimPrefix(path, "/open-apis/im/v1/"), "s"), body, file)
	case strings.HasPrefix(path, "/open-apis/im/v1/messages/") && r.Method == http.MethodPost:
		id, _ := strings.CutSuffix(strings.TrimPrefix(path, "/open-apis/im/v1/messages/"), "/reply")
		at := slices.IndexFunc(a.written, func(m Message) bool { return m.ID == id })
		switch {
		case at < 0:
			no(400, 230001, "Your request contains an invalid request parameter.")
		case a.written[at].Deleted:
			no(400, 230011, "The message was recalled.")
		default:
			body["receive_id"] = a.User
			for user := range a.external {
				if a.ChatWith(user) == a.written[at].Chat {
					body["receive_id"] = user
				}
			}
			a.receive(yes, no, "open_id", body, id)
		}
	case strings.HasPrefix(path, "/open-apis/im/v1/messages/"):
		id, key, _ := strings.Cut(strings.TrimPrefix(path, "/open-apis/im/v1/messages/"), "/resources/")
		at := slices.IndexFunc(a.written, func(m Message) bool { return m.ID == id })
		content, there := a.files[key]
		switch {
		case at >= 0 && a.written[at].Deleted:
			no(400, 230110, "Action unavailable as the message has been deleted.")
		case at < 0 || !there || !strings.Contains(a.written[at].Content, key):
			no(400, 234003, "File not in message.")
		case r.URL.Query().Get("type") != "image" && r.URL.Query().Get("type") != "file":
			no(400, 234001, "Invalid request param.")
		default:
			w.Header().Set("Content-Type", http.DetectContentType([]byte(content)))
			_, _ = io.WriteString(w, content)
		}
	case path == "/open-apis/im/v1/messages" && r.Method == http.MethodPost:
		a.receive(yes, no, r.URL.Query().Get("receive_id_type"), body, "")
	case strings.HasPrefix(path, "/open-apis/contact/v3/users/"):
		name, there := a.external[strings.TrimPrefix(path, "/open-apis/contact/v3/users/")]
		switch {
		case !a.knows:
			no(400, 99991672, "Access denied. One of the following scopes is required: [contact:contact.base:readonly].")
		case !there || r.URL.Query().Get("user_id_type") != "open_id":
			no(400, 41012, "user id invalid error.")
		default:
			yes(map[string]any{"data": map[string]any{"user": map[string]string{"name": name}}})
		}
	case path == "/open-apis/im/v1/messages":
		a.list(yes, no, r.URL.Query())
	default:
		no(404, 99991404, "not found")
	}
}

// take is an upload.
func (a *App) take(yes func(map[string]any), no func(int, int, string), kind string, body map[string]string, file Upload) {
	switch {
	case a.bare:
		no(400, 99991672, "Access denied. One of the following scopes is required: [im:resource:upload, im:resource].")
	case file.Kind != kind, kind == "image" && body["image_type"] != "message", kind == "file" && (body["file_type"] != "stream" && body["file_type"] != "opus" || body["file_name"] != file.Name):
		no(400, 234001, "Invalid request param.")
	case file.Content == "":
		no(400, 234010, "File's size can't be 0.")
	default:
		a.s.number++
		key := fmt.Sprintf("%s_%d", kind, a.s.number)
		if body["file_type"] == "opus" {
			// It can be sent as nothing else, and is as long as was said.
			file.Kind, file.Length = "audio", body["duration"]
		}
		a.uploads[key] = file
		yes(map[string]any{"data": map[string]any{kind + "_key": key}})
	}
}

func (a *App) receive(yes func(map[string]any), no func(int, int, string), kind string, body map[string]string, parent string) {
	chat := a.Chat()
	if _, external := a.external[body["receive_id"]]; external {
		chat = a.ChatWith(body["receive_id"])
	} else if body["receive_id"] != a.User {
		chat = ""
	}
	if kind != "open_id" || chat == "" {
		no(400, 230034, "The receive_id is invalid.")
		return
	}
	if len(body["uuid"]) > 50 || !json.Valid([]byte(body["content"])) {
		no(400, 230001, "Your request contains an invalid request parameter.")
		return
	}
	if kind := body["msg_type"]; kind == "image" || kind == "file" || kind == "audio" {
		var c map[string]string
		_ = json.Unmarshal([]byte(body["content"]), &c)
		if a.uploads[cmp.Or(c["image_key"], c["file_key"])].Kind != kind {
			no(400, 230055, "The type of file upload does not match the type of message being sent.")
			return
		}
	}
	at, there := a.keys[body["uuid"]]
	if !there {
		a.sent = append(a.sent, Sent{To: body["receive_id"], Type: body["msg_type"], Content: body["content"], Key: body["uuid"], ReplyTo: parent})
		at = len(a.sent)
		a.written = append(a.written, Message{ID: "om_sent_" + strconv.Itoa(at), Type: body["msg_type"], Content: body["content"], From: a.ID, Chat: chat, Parent: parent, At: a.s.now()})
		if body["uuid"] != "" {
			a.keys[body["uuid"]] = at
		}
	}
	yes(map[string]any{"data": map[string]any{"message_id": "om_sent_" + strconv.Itoa(at), "chat_id": chat, "msg_type": body["msg_type"]}})
}

func (a *App) list(yes func(map[string]any), no func(int, int, string), q url.Values) {
	if !strings.HasPrefix(q.Get("container_id"), a.Chat()) || q.Get("container_id_type") != "chat" || q.Get("sort_type") != "ByCreateTimeAsc" {
		no(400, 230001, "Your request contains an invalid request parameter.")
		return
	}
	from, _ := strconv.ParseInt(q.Get("start_time"), 10, 64)
	var all []Message
	for _, m := range a.written {
		if m.Chat == q.Get("container_id") && m.At.Unix() >= from {
			all = append(all, m)
		}
	}
	slices.SortStableFunc(all, func(x, y Message) int { return x.At.Compare(y.At) })
	begin, _ := strconv.Atoi(strings.TrimPrefix(q.Get("page_token"), "page-"))
	size, _ := strconv.Atoi(q.Get("page_size"))
	end := min(begin+size, len(all))
	items := []any{}
	for _, m := range all[begin:end] {
		mentions := []any{}
		for _, w := range m.Mentions {
			mentions = append(mentions, map[string]string{"key": w.Key, "id": w.ID, "id_type": "open_id", "name": w.Name})
		}
		kind, idType := "user", "open_id"
		if m.From == a.ID {
			kind, idType = "app", "app_id"
		}
		items = append(items, map[string]any{
			"message_id": m.ID, "msg_type": m.Type, "create_time": strconv.FormatInt(m.At.UnixMilli(), 10), "chat_id": m.Chat, "deleted": m.Deleted, "parent_id": m.Parent,
			"sender": map[string]string{"id": m.From, "id_type": idType, "sender_type": kind}, "body": map[string]string{"content": m.Content}, "mentions": mentions,
		})
	}
	data := map[string]any{"has_more": end < len(all), "items": items}
	if end < len(all) {
		data["page_token"] = "page-" + strconv.Itoa(end)
	}
	yes(map[string]any{"data": data})
}

func (s *Server) socket(w http.ResponseWriter, r *http.Request) {
	a := s.App(r.URL.Query().Get("app"))
	if a == nil || r.URL.Query().Get("ticket") != "ticket-of-"+a.ID {
		w.Header().Set("Handshake-Status", "403")
		w.Header().Set("Handshake-Msg", "not known: "+r.URL.RawQuery)
		w.WriteHeader(http.StatusForbidden)
		return
	}
	a.opening.RLock()
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		a.opening.RUnlock()
		return
	}
	l := &line{conn: conn}
	a.change(func() { a.lines = append(a.lines, l) })
	a.opening.RUnlock()
	defer a.change(func() { a.lines = slices.DeleteFunc(a.lines, func(o *line) bool { return o == l }) })
	for {
		_, raw, err := conn.Read(context.Background())
		if err != nil {
			return
		}
		method, headers, payload := read(raw)
		s.mu.Lock()
		muted, ping := a.muted, a.ping
		s.mu.Unlock()
		switch {
		case muted:
		case method == 0 && headers["type"] == "ping":
			l.send(0, map[string]string{"type": "pong"}, fmt.Appendf(nil, `{"PingInterval":%d}`, ping))
		case method == 1 && strings.Contains(payload, `"code":200`) && headers["biz_rt"] != "":
			a.change(func() { a.acked = append(a.acked, headers["message_id"]) })
		}
	}
}

func read(raw []byte) (method uint64, headers map[string]string, payload string) {
	headers = map[string]string{}
	each(raw, func(num protowire.Number, b []byte, n uint64) {
		switch num {
		case 4:
			method = n
		case 5:
			var k, v string
			each(b, func(num protowire.Number, b []byte, _ uint64) {
				if num == 1 {
					k = string(b)
				} else {
					v = string(b)
				}
			})
			headers[k] = v
		case 8:
			payload = string(b)
		}
	})
	return method, headers, payload
}

func each(raw []byte, fn func(protowire.Number, []byte, uint64)) {
	for len(raw) > 0 {
		num, kind, n := protowire.ConsumeTag(raw)
		if n < 0 {
			return
		}
		raw = raw[n:]
		switch kind {
		case protowire.VarintType:
			v, n := protowire.ConsumeVarint(raw)
			if n < 0 {
				return
			}
			fn(num, nil, v)
			raw = raw[n:]
		case protowire.BytesType:
			b, n := protowire.ConsumeBytes(raw)
			if n < 0 {
				return
			}
			fn(num, b, 0)
			raw = raw[n:]
		default:
			return
		}
	}
}
