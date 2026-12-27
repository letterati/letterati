package lark

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/wire"
)

const (
	// grace is for the answer to a ping: when the next one is due, and nothing has
	// come since a little before the last, the line is dead.
	grace = 5 * time.Second
	// again is how much of what was received is asked for once more after a break:
	// Lark says in what order messages came, but not that they can be read in it
	// at once.
	again = 10 * time.Minute
	// ahead is how many frames may wait while earlier ones are taken in.
	ahead = 256
	// maxExternal is how many chats with people who are not the user are read after a
	// break, each with a question of its own, and lately how far back one is read that
	// was not known.
	maxExternal = 20
	lately      = 24 * time.Hour
	// maxAsking is how long it may take to ask for somebody's name: Lark waits for the
	// answer to their message meanwhile.
	maxAsking = 2 * time.Second
)

// place is how far an app has received in one chat: when the latest message in it was
// written, in milliseconds.
type place struct {
	chat string
	time int64
	// open and union are who the chat is with, by the id they have for this app alone
	// and by the one they have for all; empty for the user. The history of a chat has
	// only the former.
	open, union string
	// name is what they are called, once that was asked.
	name  string
	named bool
	// since is from when on a group is read: when the app came into it, as far as is
	// known. threads are its topics where something was said last, the latest last.
	since   int64
	threads []string
}

// places are how far an app has received. The user's chat stands apart, so that it is
// kept however many others there are. Nobody can write before a chat is there, so all
// of the user's is new when it becomes known.
type places struct {
	place
	// external are those with somebody else, the latest last.
	external []*place
	// groups are those the app is in, the latest last.
	groups []*place
}

// none stands in a cursor for what is not known, and grouped before what is about a group.
// nowhere is a cursor once the only place is gone: an empty one would leave it as it was.
const (
	none    = "-"
	grouped = "group"
	nowhere = none + " 0"
)

func (p places) String() string {
	if p.chat == "" && len(p.external) == 0 && len(p.groups) == 0 {
		return ""
	}
	out := cmp.Or(p.chat, none) + " " + strconv.FormatInt(p.time, 10)
	for _, o := range p.external {
		out += "," + o.chat + " " + strconv.FormatInt(o.time, 10) + " " + o.open + " " + cmp.Or(o.union, none)
	}
	for _, o := range p.groups {
		out += fmt.Sprintf(",%s %s %d %d %s", grouped, o.chat, o.time, o.since, cmp.Or(strings.Join(o.threads, "+"), none))
	}
	return out
}

func readPlaces(cursor string) (p places, err error) {
	if cursor == "" {
		return p, nil
	}
	known := func(s string) string {
		if s == none {
			return ""
		}
		return s
	}
	for i, one := range strings.Split(cursor, ",") {
		f := strings.Split(one, " ")
		if i > 0 && len(f) == 5 && f[0] == grouped {
			o := &place{chat: f[1]}
			var bad [2]error
			o.time, bad[0] = strconv.ParseInt(f[2], 10, 64)
			o.since, bad[1] = strconv.ParseInt(f[3], 10, 64)
			if o.chat == "" || bad[0] != nil || bad[1] != nil {
				return places{}, errors.New("lark: the cursor is not valid")
			}
			if f[4] != none {
				o.threads = strings.Split(f[4], "+")
			}
			p.groups = append(p.groups, o)
			continue
		}
		if want := min(2+2*i, 4); len(f) != want || f[0] == "" {
			return places{}, errors.New("lark: the cursor is not valid")
		}
		at, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			return places{}, errors.New("lark: the cursor is not valid")
		}
		if i == 0 {
			p.chat, p.time = known(f[0]), at
			continue
		}
		p.external = append(p.external, &place{chat: f[0], time: at, open: f[2], union: known(f[3])})
	}
	return p, nil
}

// with is the place in the chat with somebody else, which is the latest now. The one
// where nobody wrote for longest is forgotten when there are too many: what is written
// there while no socket is open is then not found until they write again.
func (p *places) with(chat, open, union string) (at *place, known bool) {
	i := slices.IndexFunc(p.external, func(o *place) bool { return o.chat == chat })
	if known = i >= 0; known {
		at = p.external[i]
		p.external = slices.Delete(p.external, i, i+1)
	} else {
		at = &place{chat: chat, open: open}
	}
	at.union = cmp.Or(union, at.union)
	p.external = append(p.external, at)
	if len(p.external) > maxExternal {
		p.external = slices.Delete(p.external, 0, len(p.external)-maxExternal)
	}
	return at, known
}

// Receive holds a socket open and takes in what comes over it. What came while
// there was none is not sent again, or only much later, so the chat is read
// first: from then on the socket has everything.
func (l *Lark) Receive(ctx context.Context, c im.Connection, take im.Take) error {
	a, err := l.app(c)
	if err != nil {
		return err
	}
	at, err := readPlaces(c.Cursor)
	if err != nil {
		return err
	}
	if _, err := l.stands(ctx, a); err != nil {
		return err
	}
	s, err := l.dial(ctx, a)
	if err != nil {
		return err
	}
	defer func() { _ = s.conn.CloseNow() }()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	came, broken := make(chan frame, ahead), make(chan error, 1)
	go func() {
		for {
			f, err := s.read(ctx)
			if err != nil {
				broken <- err
				return
			}
			select {
			case came <- f:
			case <-ctx.Done():
				return
			}
		}
	}()

	r := receiver{l: l, app: a, socket: s, take: take, at: at}
	if err := s.ping(ctx); err != nil {
		return err
	}
	// Only one thing is taken in at a time, beside this loop: with a file it may be
	// long, and Lark has to hear of us meanwhile.
	var busy chan error
	begin := func(what func(context.Context) error) {
		done := make(chan error, 1)
		busy = done
		go func() { done <- what(ctx) }()
	}
	defer func() {
		cancel()
		if busy != nil {
			<-busy //nolint:errcheck // what ended all this is known already
		}
	}()
	heard, next := l.clock.Now(), l.clock.After(s.every)
	found := a.found
	if at.chat != "" {
		found = nil
	}
	if at.String() != "" {
		begin(r.catchUpAll)
	} else {
		begin(func(ctx context.Context) error { return take(ctx, nil, "") })
	}
	var waiting []frame
	for {
		if busy == nil && len(waiting) > 0 {
			f := waiting[0]
			waiting = waiting[1:]
			begin(func(ctx context.Context) error { return r.frame(ctx, f) })
		}
		// No more come in than can wait, and the chat is looked for in between.
		from, known := came, found
		if len(waiting) == ahead {
			from = nil
		}
		if busy != nil {
			known = nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-broken:
			return err
		case err := <-busy:
			if busy = nil; err != nil {
				return err
			}
		case <-next:
			// Frames that wait here have come.
			if len(came) == 0 && l.clock.Now().Sub(heard) >= s.every+grace {
				return errors.New("lark: the socket is silent")
			}
			if err := s.ping(ctx); err != nil {
				return err
			}
			next = l.clock.After(s.every)
		case <-known:
			// The first message was sent there, which is how its id became known.
			found = nil
			if r.at.chat == "" {
				r.at.chat = a.chat
				begin(func(ctx context.Context) error { return r.catchUp(ctx, &r.at.place) })
			}
		case f := <-from:
			heard = l.clock.Now()
			if f.method == control {
				if every, ok := tuned(f.payload); ok && f.headers["type"] == "pong" {
					s.every = every
				}
				continue
			}
			waiting = append(waiting, f)
		}
	}
}

// The events that an app is given.
const (
	received  = "im.message.receive_v1"
	broughtIn = "im.chat.member.bot.added_v1"
	takenOut  = "im.chat.member.bot.deleted_v1"
	disbanded = "im.chat.disbanded_v1"
)

// ids are what somebody is known by: to this app alone, and to all of the same maker.
type ids struct {
	Open  string `json:"open_id"`
	Union string `json:"union_id"`
}

// receiver is an app at one socket.
type receiver struct {
	l      *Lark
	app    *app
	socket *socket
	take   im.Take
	at     places
	parts  parts
	groups
}

// frame takes in an event, and answers it once it is written down: one that was
// not is sent again. Lark waits three seconds for that.
func (r *receiver) frame(ctx context.Context, f frame) error {
	raw, whole := r.parts.add(f)
	if !whole {
		return nil
	}
	if f.headers["type"] == "event" {
		if err := r.event(ctx, raw); err != nil {
			return err
		}
	}
	return r.socket.answer(ctx, f)
}

func (r *receiver) event(ctx context.Context, raw []byte) error {
	var e struct {
		Header struct {
			ID      string `json:"event_id"`
			Type    string `json:"event_type"`
			Created string `json:"create_time"`
		} `json:"header"`
		Event struct {
			// These are of what happened to a group.
			Group string `json:"chat_id"`
			Name  string `json:"name"`
			By    ids    `json:"operator_id"`
			// These are of a reaction.
			reacted

			Sender struct {
				ID   ids    `json:"sender_id"`
				Type string `json:"sender_type"`
			} `json:"sender"`
			Message struct {
				ID       string `json:"message_id"`
				Root     string `json:"root_id"`
				Thread   string `json:"thread_id"`
				Parent   string `json:"parent_id"`
				Created  string `json:"create_time"`
				Chat     string `json:"chat_id"`
				ChatType string `json:"chat_type"`
				Type     string `json:"message_type"`
				Content  string `json:"content"`
				Mentions []struct {
					Key  string `json:"key"`
					Name string `json:"name"`
					Type string `json:"mentioned_type"`
					ID   ids    `json:"id"`
				} `json:"mentions"`
			} `json:"message"`
		} `json:"event"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return nil
	}
	switch e.Header.Type {
	case received:
	case broughtIn, takenOut, disbanded:
		if e.Event.Group == "" || e.Header.ID == "" {
			return nil
		}
		at, _ := strconv.ParseInt(e.Header.Created, 10, 64)
		return r.stood(ctx, e.Header.ID, at, e.Event.Group, e.Event.Name, e.Event.By, e.Header.Type == broughtIn)
	case reactionPut, reactionGone:
		if e.Header.ID == "" {
			return nil
		}
		return r.reacted(ctx, e.Header.ID, e.Event.reacted, e.Header.Type == reactionGone)
	default:
		return nil
	}
	m, from := e.Event.Message, e.Event.Sender.ID
	msg := message{ID: m.ID, Root: m.Root, Parent: m.Parent, Thread: m.Thread, Created: m.Created, Type: m.Type, Content: m.Content}
	for _, who := range m.Mentions {
		msg.Mentions = append(msg.Mentions, mention{Key: who.Key, ID: who.ID.Open, Name: who.Name, Type: who.Type})
	}
	if m.ChatType == "group" && m.Chat != "" {
		msg.From, msg.Union, msg.Bot = from.Open, from.Union, e.Event.Sender.Type == "bot"
		at, _ := r.at.group(m.Chat, cmp.Or(msg.created(), r.l.clock.Now().UnixMilli()))
		return r.hearGroup(ctx, at, []message{msg}, true)
	}
	if m.ChatType != "p2p" || m.Chat == "" || from.Open == "" {
		return nil
	}
	at, known := &r.at.place, m.Chat == r.at.chat
	if from.Open != r.app.User {
		if known {
			return nil
		}
		at, known = r.at.with(m.Chat, from.Open, from.Union)
		if !known {
			at.time = max(msg.created()-lately.Milliseconds(), 0)
		}
	} else if !known {
		*at = place{chat: m.Chat}
	}
	if !known {
		// What was written before this comes first.
		if err := r.catchUp(ctx, at); err != nil {
			return err
		}
	}
	return r.hear(ctx, at, []message{msg})
}

// hear hands on messages of whoever the chat is with, and moves its place to the latest.
func (r *receiver) hear(ctx context.Context, p *place, all []message) error {
	from := im.Person{ID: r.app.User}
	if p.open != "" {
		if len(all) > 0 && !p.named {
			p.name, p.named = r.l.called(ctx, r.app, p.open), true
		}
		from = im.Person{ID: p.open, Name: p.name, Key: cmp.Or(p.union, r.app.id+":"+p.open)}
	}
	var came []im.Incoming
	for _, m := range all {
		p.time = max(p.time, m.created())
		in, ok := r.incoming(m)
		if !ok {
			continue
		}
		in.From = from
		if m.Parent != "" {
			in.ReplyTo = &im.Replied{ID: m.Parent}
		}
		came = append(came, in)
	}
	return r.take(ctx, came, r.at.String())
}

// incoming is what a message says, with its files and its time. It reports false for one
// that nobody wrote.
func (r *receiver) incoming(m message) (im.Incoming, bool) {
	var files []im.Attachment
	in, ok := m.read(func(kind, key, name string) {
		if kind == "sticker" {
			// Lark gives out neither the picture of one nor the emoji that it stands for.
			files = append(files, im.Attachment{Sticker: &events.Sticker{}, Open: func(context.Context) (io.ReadCloser, int64, error) { return nil, 0, im.ErrNoFile }})
			return
		}
		files = append(files, im.Attachment{Name: name, Voice: m.Type == "audio", Open: func(ctx context.Context) (io.ReadCloser, int64, error) {
			return r.l.open(ctx, r.app, m.ID, kind, key)
		}})
	})
	if !ok || m.ID == "" {
		return im.Incoming{}, false
	}
	if !in.Other {
		in.Files = files
	}
	in.ID, in.At = m.ID, r.l.clock.Now()
	if at := m.created(); at > 0 {
		in.At = time.UnixMilli(at)
	}
	return in, true
}

// open begins to fetch a file of a message.
func (l *Lark) open(ctx context.Context, a *app, message, kind, key string) (body io.ReadCloser, size int64, err error) {
	address := l.at(a.Brand.open()) + "/open-apis/im/v1/messages/" + url.PathEscape(message) + "/resources/" + url.PathEscape(key) + "?type=" + kind
	err = l.as(ctx, a, func(token string) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return errors.New("the address is not valid")
		}
		req.Header.Set("Authorization", "Bearer "+token)
		res, file, err := wire.Load(l.http, req, maxAnswer, a.Secret, token)
		switch {
		case err != nil:
			return err
		case file == nil:
			if err := refused(res, a.Secret, token); err != nil {
				return err
			}
			return errors.New("it came with " + res.Status)
		}
		body, size = file, res.Size
		return nil
	})
	if err == nil {
		return body, size, nil
	}
	r, ok := errors.AsType[*refusal](err)
	switch {
	case ok && r.Code == tooBig:
		return nil, 0, im.ErrTooBig
	case ok && !r.passes() && !r.ofApp():
		return nil, 0, fmt.Errorf("%w: %w", im.ErrNoFile, r)
	}
	return nil, 0, fmt.Errorf("lark: fetch a file: %w", err)
}

// called is what somebody is called; empty where the app may not know. That takes a
// permission which it is not made with, and may not be given.
func (l *Lark) called(ctx context.Context, a *app, open string) string {
	ctx, cancel := context.WithTimeout(ctx, maxAsking)
	defer cancel()
	var got struct {
		Data struct {
			User struct {
				Name string `json:"name"`
			} `json:"user"`
		} `json:"data"`
	}
	if l.call(ctx, a, http.MethodGet, "/open-apis/contact/v3/users/"+url.PathEscape(open), url.Values{"user_id_type": {"open_id"}}, nil, &got) != nil {
		return ""
	}
	return got.Data.User.Name
}

// catchUpAll takes in what all known chats have, the user's first and the groups last.
func (r *receiver) catchUpAll(ctx context.Context) error {
	if r.at.chat != "" {
		if err := r.catchUp(ctx, &r.at.place); err != nil {
			return err
		}
	}
	for _, p := range slices.Clone(r.at.external) {
		if err := r.catchUp(ctx, p); err != nil {
			return err
		}
	}
	for _, p := range slices.Clone(r.at.groups) {
		if err := r.catchUpGroup(ctx, p); err != nil {
			return err
		}
	}
	return r.take(ctx, nil, r.at.String())
}

// page asks for some messages, and for what to ask with for the next ones; empty when
// there are none.
func (r *receiver) page(ctx context.Context, params url.Values) ([]item, string, error) {
	var got struct {
		Data struct {
			More  bool   `json:"has_more"`
			Token string `json:"page_token"`
			Items []item `json:"items"`
		} `json:"data"`
	}
	if err := r.l.call(ctx, r.app, http.MethodGet, "/open-apis/im/v1/messages", params, nil, &got); err != nil {
		return nil, "", fmt.Errorf("read the chat: %w", err)
	}
	if !got.Data.More {
		got.Data.Token = ""
	}
	return got.Data.Items, got.Data.Token, nil
}

// catchUp takes in what a chat has since a little before its place. One with somebody
// else that cannot be read is passed over: it must not keep the user from being heard.
func (r *receiver) catchUp(ctx context.Context, p *place) error {
	params := url.Values{
		"container_id_type": {"chat"}, "container_id": {p.chat}, "sort_type": {"ByCreateTimeAsc"}, "page_size": {"50"},
	}
	if from := time.UnixMilli(p.time).Add(-again).Unix(); from > 0 {
		params.Set("start_time", strconv.FormatInt(from, 10))
	}
	for {
		all, next, err := r.page(ctx, params)
		if err != nil {
			if p.open != "" && final(err) {
				return nil
			}
			return trouble(err)
		}
		var theirs []message
		for _, m := range all {
			// The rest are the app's own, and what Lark says itself.
			if m.Sender.ID == cmp.Or(p.open, r.app.User) && !m.Deleted {
				m.Content = m.Body.Content
				theirs = append(theirs, m.message)
			}
		}
		if err := r.hear(ctx, p, theirs); err != nil {
			return err
		}
		if next == "" {
			return nil
		}
		params.Set("page_token", next)
	}
}
