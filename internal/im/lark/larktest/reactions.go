package larktest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Reaction is a picture that somebody has on a message: a person by their id for all apps
// to be seen by, or an app.
type Reaction struct {
	ID, Message, Type string
	By                string
	app               bool
}

// Calm takes away the permission to put reactions on messages, as an app has none that was
// made before that was asked for.
func (a *App) Calm() { a.change(func() { a.calm = true }) }

// On is what apps have on a message, in the order in which it was put there.
func (s *Server) On(message string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, r := range s.put {
		if r.Message == message && r.app {
			out = append(out, r.Type)
		}
	}
	return strings.Join(out, " ")
}

// React has somebody, by the id they have for the app, put a picture on a message or take
// it back, and tells the app. kind is user, or app for one of the platform's bots.
func (a *App) React(message, kind, who, sign string, on bool) {
	var at int64
	a.change(func() { a.s.number++; at = a.s.now().UnixMilli() + int64(a.s.number) })
	event := map[string]any{"message_id": message, "reaction_type": map[string]string{"emoji_type": sign}, "operator_type": kind, "action_time": strconv.FormatInt(at, 10)}
	if kind == "app" {
		event["app_id"] = who
	} else {
		event["user_id"] = map[string]string{"open_id": who, "union_id": Union(who), "user_id": ""}
	}
	what := "im.message.reaction.created_v1"
	if !on {
		what = "im.message.reaction.deleted_v1"
	}
	id := fmt.Sprintf("e_react_%d", at)
	raw, _ := json.Marshal(map[string]any{"schema": "2.0", "header": map[string]string{"event_id": id, "event_type": what, "app_id": a.ID}, "event": event})
	a.Raw(id, raw, 1)
}

// reacts answers what is asked about reactions. It reports false for anything else. Its
// caller holds the server.
func (s *Server) reacts(a *App, yes func(map[string]any), no func(int, int, string), method, path string, q url.Values, body map[string]any) bool {
	message, one, ok := strings.Cut(strings.TrimPrefix(path, "/open-apis/im/v1/messages/"), "/reactions")
	if !ok {
		return false
	}
	one = strings.TrimPrefix(one, "/")
	shown := func(r *Reaction) map[string]any {
		kind := "user"
		if r.app {
			kind = "app"
		}
		return map[string]any{"reaction_id": r.ID, "operator": map[string]string{"operator_id": r.By, "operator_type": kind}, "reaction_type": map[string]string{"emoji_type": r.Type}}
	}
	there := slices.ContainsFunc(a.written, func(m Message) bool { return m.ID == message && !m.Deleted }) ||
		slices.ContainsFunc(s.groups, func(g *Group) bool { m := g.find(message); return m != nil && !m.Deleted })
	i := slices.IndexFunc(s.put, func(r *Reaction) bool { return r.ID == one })
	switch {
	case a.calm && method != http.MethodGet:
		no(400, 99991672, "Access denied. One of the following scopes is required: [im:message, im:message.reactions:write_only].")
	case !there:
		no(400, 231003, "The message is not found, or has been recalled.")
	case method == http.MethodPost:
		sign, _ := body["reaction_type"].(map[string]any)
		name, _ := sign["emoji_type"].(string)
		if name == "" || a.Brand == Lark && name == "Partying" {
			no(400, 231001, "reaction type is invalid.")
			return true
		}
		s.number++
		s.put = append(s.put, &Reaction{ID: "r_" + strconv.Itoa(s.number), Message: message, Type: name, By: a.ID, app: true})
		yes(map[string]any{"data": shown(s.put[len(s.put)-1])})
	case method == http.MethodGet:
		items := []any{}
		for _, r := range s.put {
			if r.Message == message && r.Type == q.Get("reaction_type") {
				items = append(items, shown(r))
			}
		}
		yes(map[string]any{"data": map[string]any{"items": items, "has_more": false}})
	case i < 0:
		no(400, 231010, "The reaction is not on this message.")
	case s.put[i].By != a.ID:
		no(400, 231007, "No permission to delete the reaction.")
	default:
		gone := s.put[i]
		s.put = slices.Delete(s.put, i, i+1)
		yes(map[string]any{"data": shown(gone)})
	}
	return true
}
