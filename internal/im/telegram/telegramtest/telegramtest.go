// Package telegramtest is a Bot API server for tests. It answers as Telegram
// does, as far as this repository asks it.
package telegramtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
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
	groups map[int64]*Group
	loads  int
}

// Bot is one of them.
type Bot struct {
	ID         int64
	Name, User string
	// Hears is whether its privacy mode is off. It changes nothing about what a test
	// has said in a group.
	Hears bool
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
	Message any   `json:"message,omitempty"`
	Edited  any   `json:"edited_message,omitempty"`
	Member  any   `json:"my_chat_member,omitempty"`
	Reacted any   `json:"message_reaction,omitempty"`
}

// Group is a group on the platform. A small one that is not Super counts messages for
// each bot by itself, as Telegram does.
type Group struct {
	ID    int64
	Title string
	Super bool
	// counts are the last number of a message, by the token of each bot that is in it, and
	// movedTo the group that this one has become.
	counts  map[string]int64
	movedTo int64
	// invited is how often a bot was brought in.
	invited int64
}

func (g *Group) chat() map[string]any {
	kind := "group"
	if g.Super {
		kind = "supergroup"
	}
	return map[string]any{"id": g.ID, "title": g.Title, "type": kind}
}

// next is the number that a bot has for a new message, which the others in a big group
// have as well.
func (g *Group) next(token string) int64 {
	if !g.Super {
		g.counts[token]++
		return g.counts[token]
	}
	last := int64(0)
	for _, n := range g.counts {
		last = max(last, n)
	}
	for one := range g.counts {
		g.counts[one] = last + 1
	}
	return last + 1
}

// refuses is what a bot is told that wants something of a group; nil when it may.
func (g *Group) refuses(token string) func(http.ResponseWriter) {
	_, in := g.counts[token]
	switch {
	case g.movedTo != 0:
		return func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": false, "error_code": http.StatusBadRequest, "description": "Bad Request: group chat was upgraded to a supergroup chat",
				"parameters": map[string]any{"migrate_to_chat_id": g.movedTo},
			})
		}
	case !in && g.Super:
		return Refuse(http.StatusForbidden, "Forbidden: bot is not a member of the supergroup chat", 0)
	case !in:
		return Refuse(http.StatusForbidden, "Forbidden: bot was kicked from the group chat", 0)
	}
	return nil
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
	s := &Server{bots: map[string]*Bot{}, ring: make(chan struct{}), answer: map[string][]func(http.ResponseWriter){}, files: map[string]string{}, groups: map[int64]*Group{}}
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
		for _, m := range messages {
			s.bots[token].comes(update{Message: m})
		}
	})
}

// Edit tells a bot that somebody changed a message, which is given as with Write.
func (s *Server) Edit(token string, message map[string]any) {
	s.change(func() { s.bots[token].comes(update{Edited: message}) })
}

// WriteMember tells a bot that what it is in a chat has changed; it is an object as Member
// makes one.
func (s *Server) WriteMember(token string, member map[string]any) {
	s.change(func() { s.bots[token].comes(update{Member: member}) })
}

// React tells a bot that somebody has these reactions on a message in a chat from now on.
// Each is an emoji, or by its number one of somebody's own.
func (s *Server) React(token string, chat map[string]any, message, from int64, is ...string) {
	all := []map[string]string{}
	for _, one := range is {
		if _, err := strconv.ParseInt(one, 10, 64); err == nil {
			all = append(all, map[string]string{"type": "custom_emoji", "custom_emoji_id": one})
		} else {
			all = append(all, map[string]string{"type": "emoji", "emoji": one})
		}
	}
	s.change(func() {
		m := map[string]any{"chat": chat, "message_id": message, "date": at.Unix(), "old_reaction": []any{}, "new_reaction": all}
		if from == anonymous {
			m["actor_chat"] = chat
		} else {
			m["user"] = person(from)
		}
		s.bots[token].comes(update{Reacted: m})
	})
}

func (b *Bot) comes(u update) {
	b.last++
	u.ID = b.last
	b.updates = append(b.updates, u)
}

// Invite has somebody bring a bot into a group, which there is from then on.
func (s *Server) Invite(token string, g Group, by int64) {
	s.change(func() {
		if s.groups[g.ID] == nil {
			g.counts = map[string]int64{}
			s.groups[g.ID] = &g
		}
		// Each begins to count somewhere else, so that no number comes twice.
		in := s.groups[g.ID]
		in.counts[token] = 100 * in.invited
		in.invited++
		s.bots[token].comes(update{Member: Member(in.chat(), by, "left", "member")})
	})
}

// Remove has somebody take a bot out of a group.
func (s *Server) Remove(token string, group, by int64) {
	s.change(func() {
		g := s.groups[group]
		delete(g.counts, token)
		s.bots[token].comes(update{Member: Member(g.chat(), by, "member", "kicked")})
	})
}

// Say has somebody say something in a group: every bot in it is given that. With is as
// for Private.
func (s *Server) Say(group, from int64, with map[string]any) {
	s.change(func() {
		g := s.groups[group]
		shared := int64(0)
		for token := range g.counts {
			id := shared
			if id == 0 {
				id = g.next(token)
			}
			if g.Super {
				shared = id
			}
			s.bots[token].comes(update{Message: InGroup(g.chat(), id, from, with)})
		}
	})
}

// Upgrade makes a small group a big one with another id, and tells its bots of it in
// the order in which Telegram does.
func (s *Server) Upgrade(group, to int64) {
	s.change(func() {
		old := s.groups[group]
		now := &Group{ID: to, Title: old.Title, Super: true, counts: map[string]int64{}}
		s.groups[to], old.movedTo = now, to
		for token := range old.counts {
			now.counts[token] = 1
			b := s.bots[token]
			b.comes(update{Member: Member(now.chat(), anonymous, "left", "member")})
			b.comes(update{Message: InGroup(now.chat(), 1, anonymous, map[string]any{"migrate_from_chat_id": group, "sender_chat": now.chat()})})
			b.comes(update{Message: InGroup(old.chat(), old.next(token), anonymous, map[string]any{"migrate_to_chat_id": to, "sender_chat": old.chat()})})
		}
	})
}

// anonymous is the account that stands for whoever speaks as the group.
const anonymous = 1087968824

func person(id int64) map[string]any {
	if id == anonymous {
		return map[string]any{"id": id, "is_bot": true, "first_name": "Group", "username": "GroupAnonymousBot"}
	}
	return map[string]any{"id": id, "is_bot": false, "first_name": "Kim", "username": fmt.Sprintf("kim_%d", id)}
}

// Member is that somebody changed what a bot is in a chat, from one status to another.
func Member(chat map[string]any, by int64, was, is string) map[string]any {
	return map[string]any{"chat": chat, "from": person(by), "date": at.Unix(), "old_chat_member": map[string]any{"status": was}, "new_chat_member": map[string]any{"status": is}}
}

// InGroup is a message from somebody in a group.
func InGroup(chat map[string]any, id, from int64, with map[string]any) map[string]any {
	m := map[string]any{"message_id": id, "date": at.Unix(), "from": person(from), "chat": chat}
	maps.Copy(m, with)
	return m
}

// at is when everything is said.
var at = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

// Private is a message from somebody to a bot alone.
func Private(id, from int64, with map[string]any) map[string]any {
	return InGroup(map[string]any{"id": from, "type": "private"}, id, from, with)
}

// customEmoji is one as the Markdown of a rich message has it.
var customEmoji = regexp.MustCompile(`\(tg://emoji\?id=(\d+)\)`)

// Answer is a result, instead of what a method would give.
func Answer(result any) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}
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
		ok(map[string]any{"id": b.ID, "is_bot": true, "first_name": b.Name, "username": b.User, "can_read_all_group_messages": b.Hears})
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
			found := []update{}
			for _, u := range b.updates {
				// What a bot does not ask for it is never told of.
				asked := fmt.Sprint(params["allowed_updates"])
				if (u.Member == nil || strings.Contains(asked, "my_chat_member")) && (u.Reacted == nil || strings.Contains(asked, "message_reaction")) && (u.Edited == nil || strings.Contains(asked, "edited_message")) {
					found = append(found, u)
				}
			}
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
	case "sendMessage", "sendRichMessage", "sendPhoto", "sendAnimation", "sendDocument", "sendSticker", "sendVoice":
		field := map[string]string{"sendPhoto": "photo", "sendAnimation": "animation", "sendDocument": "document", "sendVoice": "voice"}[method]
		if field != "" && (params[field] == nil || call.File == "") {
			Refuse(http.StatusBadRequest, "Bad Request: file must be non-empty", 0)(w)
			return
		}
		result := map[string]any{}
		if method == "sendSticker" {
			// By what the bot calls it, or as a file, which is called something then.
			id, named := params["sticker"].(string)
			s.mu.Lock()
			_, there := s.files[id]
			s.mu.Unlock()
			if named && !there || !named && call.File == "" {
				Refuse(http.StatusBadRequest, "Bad Request: wrong file identifier/HTTP URL specified", 0)(w)
				return
			}
			if !named {
				id = "new"
			}
			result["sticker"] = map[string]any{"file_id": id}
		}
		if method == "sendRichMessage" {
			var emoji []any
			for _, m := range customEmoji.FindAllStringSubmatch(call.Text(), -1) {
				emoji = append(emoji, map[string]any{"type": "custom_emoji", "custom_emoji_id": m[1]})
			}
			result["rich_message"] = map[string]any{"blocks": []any{map[string]any{"text": emoji}}}
		}
		// Of a form it is a string.
		chat, _ := strconv.ParseInt(fmt.Sprint(params["chat_id"]), 10, 64)
		in := map[string]any{"id": chat, "type": "private"}
		s.mu.Lock()
		g := s.groups[chat]
		if g != nil {
			no := g.refuses(token)
			if no == nil && fmt.Sprint(params["message_thread_id"]) == "1" {
				no = Refuse(http.StatusBadRequest, "Bad Request: message thread not found", 0)
			}
			if no != nil {
				s.mu.Unlock()
				no(w)
				return
			}
			in = g.chat()
		}
		b.Sent = append(b.Sent, call)
		id := int64(1000 + len(b.Sent))
		if g != nil {
			id = g.next(token)
		}
		s.mu.Unlock()
		result["message_id"], result["chat"] = id, in
		ok(result)
	case "setMessageReaction":
		all, _ := params["reaction"].([]any)
		for _, one := range all {
			if e, _ := one.(map[string]any); e["type"] == "custom_emoji" && e["custom_emoji_id"] != "" {
				continue
			} else if e["type"] != "emoji" || strings.ContainsAny(fmt.Sprint(e["emoji"]), "🏻🏼🏽🏾🏿") {
				Refuse(http.StatusBadRequest, "Bad Request: REACTION_INVALID", 0)(w)
				return
			}
		}
		if len(all) > 1 {
			Refuse(http.StatusBadRequest, "Bad Request: REACTIONS_TOO_MANY", 0)(w)
			return
		}
		s.mu.Lock()
		b.Sent = append(b.Sent, call)
		s.mu.Unlock()
		ok(true)
	case "leaveChat":
		chat, _ := strconv.ParseInt(fmt.Sprint(params["chat_id"]), 10, 64)
		s.mu.Lock()
		g, no := s.groups[chat], Refuse(http.StatusBadRequest, "Bad Request: chat not found", 0)
		if g != nil {
			no = g.refuses(token)
		}
		if no == nil {
			delete(g.counts, token)
			b.comes(update{Member: Member(g.chat(), b.ID, "member", "left")})
			close(s.ring)
			s.ring = make(chan struct{})
		}
		s.mu.Unlock()
		if no != nil {
			no(w)
			return
		}
		ok(true)
	default:
		Refuse(http.StatusNotFound, "Not Found: method not found", 0)(w)
	}
}
