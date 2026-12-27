package larktest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Me is the user of every app, among the people of a group.
const Me = "kim"

// The permissions that an app has for groups, as one is made now.
const (
	HearsAll  = "im:message.group_msg"
	HearsAt   = "im:message.group_at_msg:readonly"
	SeesChats = "im:chat:readonly"
	Leaves    = "im:chat.members:write_only"
)

// Group is one that apps and people are in. A person is a word, such as mira: each app
// has another id for them, and there is one that is the same for all.
type Group struct {
	ID, Name string
	// Twisted has an app told over the socket that it was named itself, whichever app was.
	Twisted bool

	s      *Server
	people map[string]string
	apps   []*App
	said   []*Said
}

// Said is a message in a group.
type Said struct {
	ID, Type, Content string
	At                time.Time
	// By is a person, or the id of an app; Me where it is empty. Names are those who are
	// named, the first as @_user_1; all as @_all.
	By    string
	Names []string
	// Parent is the message it is a reply to, and Topic any message of the topic that it is
	// said in, or that one is to begin with. Root and Thread come of that.
	Parent, Topic string
	Root, Thread  string
	Deleted       bool
}

// Words is a message of nothing but words.
func Words(by, text string, names ...string) Said {
	raw, _ := json.Marshal(map[string]string{"text": text})
	return Said{By: by, Type: "text", Content: string(raw), Names: names}
}

// Group makes a group with the user and other people in it, by what they are called.
func (s *Server) Group(id, name string, people map[string]string) *Group {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := &Group{ID: id, Name: name, s: s, people: map[string]string{Me: "Kim"}}
	for who, name := range people {
		g.people[who] = name
	}
	s.groups = append(s.groups, g)
	return g
}

// GroupOf is a group by its id; nil when there is none.
func (s *Server) GroupOf(id string) *Group {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.group(id)
}

func (s *Server) group(id string) *Group {
	for _, g := range s.groups {
		if g.ID == id {
			return g
		}
	}
	return nil
}

// Joins has somebody else come into a group.
func (g *Group) Joins(who, name string) {
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	g.people[who] = name
}

// Granted sets what permissions the app has for groups. One that was made before there
// were any has none.
func (a *App) Granted(scopes ...string) { a.change(func() { a.scopes = scopes }) }

// Open is the id that a person, or an app, has for this app.
func (a *App) Open(who string) string {
	switch who {
	case Me:
		return a.User
	case a.ID:
		return a.self()
	}
	return "ou_" + who + "_" + a.ID
}

func (a *App) self() string { return "ou_bot_" + a.ID }

func union(who string) string { return "on_" + who }

// Bring has somebody bring an app into the group, and Take take it out. tell is whether
// the app is told, as far as a socket is there.
func (g *Group) Bring(a *App, by string, tell bool) { g.moved(a, by, true, tell) }

// Take takes it out.
func (g *Group) Take(a *App, by string, tell bool) { g.moved(a, by, false, tell) }

func (g *Group) moved(a *App, by string, in, tell bool) {
	g.s.mu.Lock()
	g.apps = slices.DeleteFunc(g.apps, func(o *App) bool { return o == a })
	kind := "im.chat.member.bot.deleted_v1"
	if in {
		g.apps = append(g.apps, a)
		kind = "im.chat.member.bot.added_v1"
	}
	g.s.number++
	id := "e_moved_" + strconv.Itoa(g.s.number)
	may := slices.Contains(a.scopes, SeesChats)
	raw, _ := json.Marshal(map[string]any{
		"schema": "2.0",
		"header": map[string]string{"event_id": id, "event_type": kind, "create_time": strconv.FormatInt(g.s.now().UnixMilli(), 10), "app_id": a.ID},
		"event": map[string]any{
			"chat_id": g.ID, "name": g.Name, "external": false, "operator_id": map[string]string{"open_id": a.Open(by), "union_id": union(by)},
		},
	})
	g.s.mu.Unlock()
	if tell && may {
		a.Raw(id, raw, 1)
	}
}

// Keep puts a message into the group without telling anybody. It returns it as it is
// there.
func (g *Group) Keep(m Said) Said {
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	return *g.keep(m)
}

func (g *Group) keep(m Said) *Said {
	g.s.number++
	if m.ID == "" {
		m.ID = "om_" + strconv.Itoa(g.s.number)
	}
	if m.At.IsZero() {
		m.At = g.s.now()
	}
	if m.By == "" {
		m.By = Me
	}
	if of := g.find(m.Topic); of != nil {
		if of.Thread == "" {
			of.Thread = "omt_" + of.ID
		}
		m.Thread, m.Root = of.Thread, of.ID
		if of.Root != "" {
			m.Root = of.Root
		}
		m.Parent = m.Root
	} else if to := g.find(m.Parent); to != nil {
		m.Root = to.ID
		if to.Root != "" {
			m.Root = to.Root
		}
	}
	g.said = append(g.said, &m)
	return &m
}

func (g *Group) find(id string) *Said {
	for _, m := range g.said {
		if id != "" && m.ID == id {
			return m
		}
	}
	return nil
}

// Say has a message said, and tells those apps in the group that may hear it.
func (g *Group) Say(m Said) Said {
	g.s.mu.Lock()
	kept := g.keep(m)
	type event struct {
		to  *App
		raw []byte
	}
	var all []event
	for _, a := range g.apps {
		if !slices.Contains(a.scopes, HearsAll) && (!slices.Contains(a.scopes, HearsAt) || !slices.Contains(kept.Names, a.ID)) {
			continue
		}
		mentions := []any{}
		for i, who := range kept.Names {
			one := g.mention(a, i, who, false)
			id := map[string]string{"open_id": one["id"], "union_id": ""}
			if one["mentioned_type"] == "user" {
				id["union_id"] = union(who)
			}
			mentions = append(mentions, map[string]any{"key": one["key"], "name": one["name"], "mentioned_type": one["mentioned_type"], "id": id})
		}
		message := map[string]any{
			"message_id": kept.ID, "create_time": strconv.FormatInt(kept.At.UnixMilli(), 10), "chat_id": g.ID, "chat_type": "group",
			"message_type": kept.Type, "content": kept.Content, "mentions": mentions,
		}
		for k, v := range map[string]string{"root_id": kept.Root, "parent_id": kept.Parent, "thread_id": kept.Thread} {
			if v != "" {
				message[k] = v
			}
		}
		raw, _ := json.Marshal(map[string]any{
			"schema": "2.0",
			"header": map[string]string{"event_id": "e_" + kept.ID, "event_type": "im.message.receive_v1", "app_id": a.ID},
			"event": map[string]any{
				"sender":  map[string]any{"sender_id": map[string]string{"open_id": a.Open(kept.By), "union_id": union(kept.By)}, "sender_type": "user"},
				"message": message,
			},
		})
		all = append(all, event{a, raw})
	}
	out := *kept
	g.s.mu.Unlock()
	for _, e := range all {
		e.to.Raw(out.ID, e.raw, 1)
	}
	return out
}

// mention is somebody named, as an app reads it: again says that it asks for ids that are
// the same for all.
func (g *Group) mention(a *App, i int, who string, again bool) map[string]string {
	key := "@_user_" + strconv.Itoa(i+1)
	if who == "all" {
		return map[string]string{"key": "@_all", "name": "Everybody", "id": ""}
	}
	if bot := g.s.apps[who]; bot != nil {
		out := map[string]string{"key": key, "name": bot.Name, "id": a.Open(who), "id_type": "open_id", "mentioned_type": "bot"}
		if g.Twisted {
			out["id"] = a.self()
		}
		if again {
			out["id"], out["id_type"] = who, "app_id"
		}
		return out
	}
	out := map[string]string{"key": key, "name": g.people[who], "id": a.Open(who), "id_type": "open_id", "mentioned_type": "user"}
	if again {
		out["id"], out["id_type"] = union(who), "union_id"
	}
	return out
}

func (g *Group) item(a *App, m *Said, as string) map[string]any {
	mentions := []any{}
	for i, who := range m.Names {
		one := g.mention(a, i, who, as == "union_id")
		if one["id_type"] == "open_id" {
			one["id"] = a.Open(who)
		}
		delete(one, "mentioned_type") // only events have it
		mentions = append(mentions, one)
	}
	sender := map[string]string{"id": a.Open(m.By), "id_type": "open_id", "sender_type": "user"}
	if g.s.apps[m.By] != nil {
		sender = map[string]string{"id": m.By, "id_type": "app_id", "sender_type": "app"}
	} else if as == "union_id" {
		sender["id"], sender["id_type"] = union(m.By), as
	}
	content := m.Content
	var sent map[string]json.RawMessage
	if m.Type == "post" && json.Unmarshal([]byte(content), &sent) == nil && sent["zh_cn"] != nil {
		content = string(sent["zh_cn"]) // it is read in one language
	}
	return map[string]any{
		"message_id": m.ID, "root_id": m.Root, "parent_id": m.Parent, "thread_id": m.Thread, "msg_type": m.Type, "chat_id": g.ID,
		"create_time": strconv.FormatInt(m.At.UnixMilli(), 10), "deleted": m.Deleted, "sender": sender,
		"body": map[string]string{"content": content}, "mentions": mentions,
	}
}

// grouped answers what is asked about groups. It reports false for anything else. Its
// caller holds the server.
func (s *Server) grouped(a *App, yes func(map[string]any), no func(int, int, string), method, path string, q url.Values, body map[string]string, list []string) bool {
	lacks := func(scope string) bool {
		if slices.Contains(a.scopes, scope) {
			return false
		}
		no(400, 99991672, "Access denied. One of the following scopes is required: ["+scope+"].")
		return true
	}
	in := func(g *Group) bool { return slices.Contains(g.apps, a) }
	if path == "/open-apis/application/v6/scopes" {
		scopes := []any{map[string]any{"scope_name": "im:message:readonly", "grant_status": 1}}
		for _, name := range []string{HearsAll, HearsAt, SeesChats, Leaves} {
			status := 2
			if slices.Contains(a.scopes, name) {
				status = 1
			}
			scopes = append(scopes, map[string]any{"scope_name": name, "grant_status": status})
		}
		yes(map[string]any{"data": map[string]any{"scopes": scopes}})
		return true
	}
	if rest, ok := strings.CutPrefix(path, "/open-apis/im/v1/chats/"); ok {
		id, what, _ := strings.Cut(rest, "/")
		g := s.group(id)
		switch {
		case g == nil:
			no(400, 232006, "Your request specifies a chat_id which is invalid.")
		case method == http.MethodDelete && what == "members":
			switch {
			case lacks(Leaves):
			case !in(g):
				no(400, 232011, "Operator can NOT be out of the chat.")
			case q.Get("member_id_type") != "app_id" || !slices.Equal(list, []string{a.ID}):
				no(400, 232001, "Your request contains an invalid request parameter.")
			default:
				g.apps = slices.DeleteFunc(g.apps, func(o *App) bool { return o == a })
				yes(map[string]any{"data": map[string]any{"invalid_id_list": []string{}}})
			}
		case lacks(SeesChats):
		case what == "":
			yes(map[string]any{"data": map[string]any{"name": g.Name, "chat_mode": "group"}})
		case !in(g):
			no(400, 232011, "Operator can NOT be out of the chat.")
		default:
			items := []any{}
			for who, name := range g.people {
				items = append(items, map[string]string{"member_id_type": "open_id", "member_id": a.Open(who), "name": name})
			}
			yes(map[string]any{"data": map[string]any{"items": items, "has_more": false}})
		}
		return true
	}
	if path == "/open-apis/im/v1/messages" && method == http.MethodGet {
		return s.history(a, yes, no, q, lacks, in)
	}
	if path == "/open-apis/im/v1/messages" && q.Get("receive_id_type") == "chat_id" {
		if g := s.group(body["receive_id"]); g == nil || !in(g) {
			no(400, 230002, "The bot can not be outside the group.")
		} else {
			a.post(yes, no, g, body, nil)
		}
		return true
	}
	id, what, _ := strings.Cut(strings.TrimPrefix(path, "/open-apis/im/v1/messages/"), "/")
	for _, g := range s.groups {
		m := g.find(id)
		if m == nil || what != "" && what != "reply" {
			continue
		}
		switch {
		case !in(g):
			no(400, 230002, "The bot can not be outside the group.")
		case what == "reply" && m.Deleted:
			no(400, 230011, "The message was recalled.")
		case what == "reply":
			a.post(yes, no, g, body, m)
		case !lacks(HearsAll):
			yes(map[string]any{"data": map[string]any{"items": []any{g.item(a, m, q.Get("user_id_type"))}}})
		}
		return true
	}
	return false
}

func (s *Server) history(a *App, yes func(map[string]any), no func(int, int, string), q url.Values, lacks func(string) bool, in func(*Group) bool) bool {
	kind, id := q.Get("container_id_type"), q.Get("container_id")
	var of *Group
	var all []*Said
	from, _ := strconv.ParseInt(q.Get("start_time"), 10, 64)
	for _, g := range s.groups {
		if kind == "chat" && g.ID == id {
			of = g
		}
		for _, m := range g.said {
			// The group itself has only what a topic began with.
			if kind == "chat" && g.ID == id && (m.Thread == "" || m.Root == "") && m.At.Unix() >= from {
				all = append(all, m)
			} else if kind == "thread" && m.Thread == id {
				of, all = g, append(all, m)
			}
		}
	}
	switch {
	case of == nil:
		return false
	case !in(of):
		no(400, 230002, "The bot can not be outside the group.")
		return true
	case lacks(HearsAll):
		return true
	case kind == "thread" && q.Has("start_time"):
		no(400, 230001, "Your request contains an invalid request parameter.")
		return true
	}
	slices.SortStableFunc(all, func(x, y *Said) int { return x.At.Compare(y.At) })
	if q.Get("sort_type") == "ByCreateTimeDesc" {
		slices.Reverse(all)
	}
	begin, _ := strconv.Atoi(strings.TrimPrefix(q.Get("page_token"), "page-"))
	size, _ := strconv.Atoi(q.Get("page_size"))
	end := min(begin+size, len(all))
	items := []any{}
	for _, m := range all[begin:end] {
		items = append(items, of.item(a, m, "open_id"))
	}
	data := map[string]any{"has_more": end < len(all), "items": items}
	if end < len(all) {
		data["page_token"] = "page-" + strconv.Itoa(end)
	}
	yes(map[string]any{"data": data})
	return true
}

// post is what an app sends to a group, maybe as a reply.
func (a *App) post(yes func(map[string]any), no func(int, int, string), g *Group, body map[string]string, to *Said) {
	if body["uuid"] == "" || len(body["uuid"]) > 50 || !json.Valid([]byte(body["content"])) {
		no(400, 230001, "Your request contains an invalid request parameter.")
		return
	}
	at, there := a.keys[body["uuid"]]
	if !there {
		m := Said{ID: fmt.Sprintf("om_sent_%s_%d", a.ID, len(a.sent)+1), By: a.ID, Type: body["msg_type"], Content: body["content"]}
		sent := Sent{To: g.ID, Type: m.Type, Content: m.Content, Key: body["uuid"]}
		if to != nil {
			sent.ReplyTo = to.ID
			if m.Parent = to.ID; to.Thread != "" || body["reply_in_thread"] == "true" {
				m.Topic, sent.InTopic = to.ID, true
			}
		}
		g.keep(m)
		a.sent = append(a.sent, sent)
		at = len(a.sent)
		a.keys[body["uuid"]] = at
	}
	yes(map[string]any{"data": map[string]any{"message_id": fmt.Sprintf("om_sent_%s_%d", a.ID, at), "chat_id": g.ID, "msg_type": body["msg_type"]}})
}
