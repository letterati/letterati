package lark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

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
)

// place is how far an app has received: its chat with the user, and when the
// latest message in it was written, in milliseconds. Nobody can write before the
// chat is there, so all of it is new when it becomes known.
type place struct {
	chat string
	time int64
}

func (p place) String() string {
	if p.chat == "" {
		return ""
	}
	return p.chat + " " + strconv.FormatInt(p.time, 10)
}

func readPlace(cursor string) (p place, err error) {
	if cursor == "" {
		return p, nil
	}
	chat, at, _ := strings.Cut(cursor, " ")
	if p.time, err = strconv.ParseInt(at, 10, 64); err != nil || chat == "" {
		return place{}, errors.New("lark: the cursor is not valid")
	}
	p.chat = chat
	return p, nil
}

// Receive holds a socket open and takes in what comes over it. What came while
// there was none is not sent again, or only much later, so the chat is read
// first: from then on the socket has everything.
func (l *Lark) Receive(ctx context.Context, c im.Connection, take im.Take) error {
	a, err := l.app(c)
	if err != nil {
		return err
	}
	at, err := readPlace(c.Cursor)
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

	r := receiver{l: l, app: a, socket: s, take: take, place: at}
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
		begin(r.catchUp)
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
			if r.place.chat == "" {
				r.place.chat = a.chat
				begin(r.catchUp)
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

// receiver is an app at one socket.
type receiver struct {
	l      *Lark
	app    *app
	socket *socket
	take   im.Take
	place  place
	parts  parts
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
			Type string `json:"event_type"`
		} `json:"header"`
		Event struct {
			Sender struct {
				ID struct {
					Open string `json:"open_id"`
				} `json:"sender_id"`
			} `json:"sender"`
			Message struct {
				ID       string `json:"message_id"`
				Created  string `json:"create_time"`
				Chat     string `json:"chat_id"`
				ChatType string `json:"chat_type"`
				Type     string `json:"message_type"`
				Content  string `json:"content"`
				Mentions []struct {
					Key  string `json:"key"`
					Name string `json:"name"`
					ID   struct {
						Open string `json:"open_id"`
					} `json:"id"`
				} `json:"mentions"`
			} `json:"message"`
		} `json:"event"`
	}
	if json.Unmarshal(raw, &e) != nil || e.Header.Type != "im.message.receive_v1" {
		return nil
	}
	m := e.Event.Message
	if m.ChatType != "p2p" || m.Chat == "" || e.Event.Sender.ID.Open != r.app.User {
		return nil
	}
	if m.Chat != r.place.chat {
		// What was written before this comes first.
		r.place = place{chat: m.Chat}
		if err := r.catchUp(ctx); err != nil {
			return err
		}
	}
	msg := message{ID: m.ID, Created: m.Created, Type: m.Type, Content: m.Content}
	for _, who := range m.Mentions {
		msg.Mentions = append(msg.Mentions, mention{Key: who.Key, ID: who.ID.Open, Name: who.Name})
	}
	return r.hear(ctx, []message{msg})
}

// hear hands messages of the user's on, and moves the place to the latest.
func (r *receiver) hear(ctx context.Context, all []message) error {
	var came []im.Incoming
	for _, m := range all {
		at, _ := strconv.ParseInt(m.Created, 10, 64)
		r.place.time = max(r.place.time, at)
		var files []im.Attachment
		in, ok := m.read(func(kind, key, name string) {
			files = append(files, im.Attachment{Name: name, Voice: m.Type == "audio", Open: func(ctx context.Context) (io.ReadCloser, int64, error) {
				return r.l.open(ctx, r.app, m.ID, kind, key)
			}})
		})
		if !ok || m.ID == "" {
			continue
		}
		if !in.Other {
			in.Files = files
		}
		in.ID, in.At, in.From = m.ID, r.l.clock.Now(), im.Person{ID: r.app.User}
		if at > 0 {
			in.At = time.UnixMilli(at)
		}
		came = append(came, in)
	}
	return r.take(ctx, came, r.place.String())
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

// catchUp takes in what the chat has since a little before the place.
func (r *receiver) catchUp(ctx context.Context) error {
	params := url.Values{
		"container_id_type": {"chat"}, "container_id": {r.place.chat}, "sort_type": {"ByCreateTimeAsc"}, "page_size": {"50"},
	}
	if from := time.UnixMilli(r.place.time).Add(-again).Unix(); from > 0 {
		params.Set("start_time", strconv.FormatInt(from, 10))
	}
	for {
		var got struct {
			Data struct {
				More  bool   `json:"has_more"`
				Token string `json:"page_token"`
				Items []struct {
					message
					Deleted bool `json:"deleted"`
					Sender  struct {
						ID string `json:"id"`
					} `json:"sender"`
					Body struct {
						Content string `json:"content"`
					} `json:"body"`
				} `json:"items"`
			} `json:"data"`
		}
		if err := r.l.call(ctx, r.app, http.MethodGet, "/open-apis/im/v1/messages", params, nil, &got); err != nil {
			return trouble(fmt.Errorf("read the chat: %w", err))
		}
		var theirs []message
		for _, m := range got.Data.Items {
			// The rest are the app's own, and what Lark says itself.
			if m.Sender.ID == r.app.User && !m.Deleted {
				m.Content = m.Body.Content
				theirs = append(theirs, m.message)
			}
		}
		if err := r.hear(ctx, theirs); err != nil {
			return err
		}
		if !got.Data.More || got.Data.Token == "" {
			return nil
		}
		params.Set("page_token", got.Data.Token)
	}
}
