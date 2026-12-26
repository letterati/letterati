// Package telegramtest is a Bot API server for tests. It answers as Telegram
// does, as far as this repository asks it.
package telegramtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Server has the bots of a test. Tokens and accounts are made up.
type Server struct {
	*httptest.Server
	mu     sync.Mutex
	bots   map[string]*Bot
	ring   chan struct{}
	answer map[string][]func(http.ResponseWriter)
	files  map[string]string
	loads  int
}

// Bot is one of them.
type Bot struct {
	ID         int64
	Name, User string
	// Webhook is where its messages are handed to, if anywhere.
	Webhook string
	updates []update
	last    int64
	Sent    []Call
	// Photo is what is in the picture that it was given.
	Photo string
}

type update struct {
	ID      int64 `json:"update_id"`
	Message any   `json:"message"`
}

// Call is what a method was called with.
type Call struct {
	Method string
	Params map[string]any
	// Name and File are what a file was called that was sent along, and what was in
	// it.
	Name, File string
}

// Text is what a call says, whichever way.
func (c Call) Text() string {
	if rich, ok := c.Params["rich_message"].(map[string]any); ok {
		return fmt.Sprint(rich["markdown"])
	}
	return fmt.Sprint(c.Params["text"])
}

// New starts a server.
func New(t testing.TB) *Server {
	s := &Server{bots: map[string]*Bot{}, ring: make(chan struct{}), answer: map[string][]func(http.ResponseWriter){}, files: map[string]string{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(func() {
		s.CloseClientConnections()
		s.Close()
	})
	return s
}

// Add makes a bot with a token.
func (s *Server) Add(token string, b Bot) {
	s.change(func() { s.bots[token] = &b })
}

// Change changes a bot; it is gone when fn is nil.
func (s *Server) Change(token string, fn func(*Bot)) {
	s.change(func() {
		if fn == nil {
			delete(s.bots, token)
			return
		}
		fn(s.bots[token])
	})
}

// Put has a file ready to be fetched, by its id.
func (s *Server) Put(id, content string) { s.change(func() { s.files[id] = content }) }

// Loads is how often a file was asked for.
func (s *Server) Loads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loads
}

// Next has a method answered otherwise, once. "file" stands for fetching one, and
// with "before " in front of a method the answer comes before the question has
// been read.
func (s *Server) Next(method string, answer func(http.ResponseWriter)) {
	s.change(func() { s.answer[method] = append(s.answer[method], answer) })
}

// Refuse is an answer of the Bot API's that says no.
func Refuse(code int, description string, retryAfter int) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": code, "description": description, "parameters": map[string]any{"retry_after": retryAfter}})
	}
}

// HangUp takes the question and never answers.
func HangUp(w http.ResponseWriter) {
	c, _, err := http.NewResponseController(w).Hijack()
	if err == nil {
		_ = c.Close()
	}
}

// Write hands messages to a bot; each is the message object's fields.
func (s *Server) Write(token string, messages ...map[string]any) {
	s.change(func() {
		b := s.bots[token]
		for _, m := range messages {
			b.last++
			b.updates = append(b.updates, update{b.last, m})
		}
	})
}

// Private is a message from somebody to a bot alone.
func Private(id, from int64, with map[string]any) map[string]any {
	m := map[string]any{
		"message_id": id, "date": time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC).Unix(),
		"from": map[string]any{"id": from, "is_bot": false, "first_name": "Kim", "username": fmt.Sprintf("kim_%d", from)}, "chat": map[string]any{"id": from, "type": "private"},
	}
	for k, v := range with {
		m[k] = v
	}
	return m
}

// Sent is what a bot was told to send.
func (s *Server) Sent(token string) []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Call(nil), s.bots[token].Sent...)
}

func (s *Server) change(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn()
	close(s.ring)
	s.ring = make(chan struct{})
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	path, file := strings.CutPrefix(r.URL.Path, "/file")
	token, method, _ := strings.Cut(strings.TrimPrefix(path, "/bot"), "/")
	next := func(method string) func(http.ResponseWriter) {
		s.mu.Lock()
		defer s.mu.Unlock()
		list := s.answer[method]
		if len(list) == 0 {
			return nil
		}
		s.answer[method] = list[1:]
		return list[0]
	}
	if early := next("before " + method); early != nil {
		early(w)
		return
	}
	call := Call{Method: method, Params: map[string]any{}}
	if parts, err := r.MultipartReader(); err == nil {
		// Of a part of it nothing comes, however little is missing.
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
				call.Params[part.FormName()] = string(content)
			} else {
				call.Params[part.FormName()], call.Name, call.File = true, part.FileName(), string(content)
			}
		}
	} else {
		_ = json.NewDecoder(r.Body).Decode(&call.Params)
	}
	params := call.Params
	s.mu.Lock()
	b := s.bots[token]
	s.mu.Unlock()
	if file {
		id := strings.TrimPrefix(method, "documents/")
		s.mu.Lock()
		content, there := s.files[id]
		s.loads++
		s.mu.Unlock()
		other := next("file")
		switch {
		case b == nil || !there:
			http.NotFound(w, r)
		case other != nil:
			other(w)
		default:
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			_, _ = io.WriteString(w, content)
		}
		return
	}
	other := next(method)
	switch {
	case other != nil:
		other(w)
		return
	case b == nil:
		Refuse(http.StatusUnauthorized, "Unauthorized", 0)(w)
		return
	}
	ok := func(result any) { _ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result}) }
	switch method {
	case "getMe":
		ok(map[string]any{"id": b.ID, "is_bot": true, "first_name": b.Name, "username": b.User})
	case "getMyName":
		s.mu.Lock()
		name := b.Name
		s.mu.Unlock()
		ok(map[string]any{"name": name})
	case "setMyName":
		name, _ := params["name"].(string)
		if len([]rune(name)) > 64 {
			Refuse(http.StatusBadRequest, "Bad Request: name is too long", 0)(w)
			return
		}
		s.mu.Lock()
		b.Name = name
		s.mu.Unlock()
		ok(true)
	case "setMyProfilePhoto":
		var photo struct{ Type, Photo string }
		field, _ := params["photo"].(string)
		_ = json.Unmarshal([]byte(field), &photo)
		if at, ok := strings.CutPrefix(photo.Photo, "attach://"); !ok || photo.Type != "static" || params[at] != true || !strings.HasPrefix(call.File, "\xff\xd8") {
			Refuse(http.StatusBadRequest, "Bad Request: photo must be a JPEG image", 0)(w)
			return
		}
		s.mu.Lock()
		b.Photo = call.File
		s.mu.Unlock()
		ok(true)
	case "getWebhookInfo":
		ok(map[string]any{"url": b.Webhook})
	case "getUpdates":
		offset, _ := params["offset"].(float64)
		wait, _ := params["timeout"].(float64)
		// Nobody waits for half a minute in a test.
		for deadline := time.After(time.Duration(min(wait, 1)) * 200 * time.Millisecond); ; { //nolint:forbidigo // a network timeout
			s.mu.Lock()
			ring, hook := s.ring, b.Webhook
			for len(b.updates) > 0 && b.updates[0].ID < int64(offset) {
				b.updates = b.updates[1:]
			}
			found := append([]update{}, b.updates...)
			s.mu.Unlock()
			if hook != "" {
				Refuse(http.StatusConflict, "Conflict: can't use getUpdates method while webhook is active; use deleteWebhook to delete the webhook first", 0)(w)
				return
			}
			if len(found) > 0 || wait == 0 {
				ok(found)
				return
			}
			select {
			case <-r.Context().Done():
				return
			case <-deadline:
				ok(found)
				return
			case <-ring:
			}
		}
	case "getFile":
		id, _ := params["file_id"].(string)
		s.mu.Lock()
		content, there := s.files[id]
		s.mu.Unlock()
		switch {
		case !there:
			Refuse(http.StatusBadRequest, "Bad Request: invalid file_id", 0)(w)
		case len(content) > 20<<20:
			Refuse(http.StatusBadRequest, "Bad Request: file is too big", 0)(w)
		default:
			ok(map[string]any{"file_id": id, "file_size": len(content), "file_path": "documents/" + id})
		}
	case "sendMessage", "sendRichMessage", "sendPhoto", "sendAnimation", "sendDocument":
		field := map[string]string{"sendPhoto": "photo", "sendAnimation": "animation", "sendDocument": "document"}[method]
		if field != "" && (params[field] == nil || call.File == "") {
			Refuse(http.StatusBadRequest, "Bad Request: file must be non-empty", 0)(w)
			return
		}
		s.mu.Lock()
		b.Sent = append(b.Sent, call)
		n := len(b.Sent)
		s.mu.Unlock()
		// Of a form it is a string.
		chat, _ := strconv.ParseInt(fmt.Sprint(params["chat_id"]), 10, 64)
		ok(map[string]any{"message_id": 1000 + n, "chat": map[string]any{"id": chat, "type": "private"}})
	default:
		Refuse(http.StatusNotFound, "Not Found: method not found", 0)(w)
	}
}
