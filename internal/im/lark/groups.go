package lark

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/letterati/letterati/internal/im"
)

// What an app is given of a group depends on its permissions. With one it is only what
// names the app; with another all that people say there, and only then may it read
// messages again, which is how it finds what it missed and who is meant. All apps have
// the same id for a message and for a group, but each has other ids for people
// (open_id): what is the same for all of them is the union_id.

const (
	// maxGroups is in how many groups an app keeps its place, and maxThreads in how many
	// topics of each: after a break every one of them is read with a question of its own.
	maxGroups  = 50
	maxThreads = 5
	// anew is after how long it is asked again what a group and its members are called,
	// and maxMembers how many hundreds of these are asked for.
	anew       = 30 * time.Minute
	maxMembers = 10
	// maxSaid is how many messages an app remembers to have sent to groups, and maxKnown
	// how many people, and messages that others replied to, a receiver does.
	maxSaid  = 500
	maxKnown = 5000
)

// These permissions let an app hear all that is said in its groups; the second is what
// the first was called before, and with the last it hears other bots too.
const (
	hearsAll  = "im:message.group_msg"
	heardAll  = "im:message.group_msg:readonly"
	hearsBots = "im:message.group_msg.include_bot:read"
)

// outside says that the app is not in a group, or that there is no such group any more.
var outside = []int{230002, 232009, 232011}

// final says that Lark said no to a question for good, and that this is not about the
// app as such.
func final(err error) bool {
	r, ok := errors.AsType[*refusal](err)
	return ok && !r.passes() && !r.ofApp()
}

// group is the place in a group, which is the latest now. The one where nobody spoke for
// longest is forgotten when there are too many.
func (p *places) group(chat string, now int64) (at *place, known bool) {
	i := slices.IndexFunc(p.groups, func(o *place) bool { return o.chat == chat })
	if known = i >= 0; known {
		at = p.groups[i]
		p.groups = slices.Delete(p.groups, i, i+1)
	} else {
		at = &place{chat: chat, time: now, since: now}
	}
	p.groups = append(p.groups, at)
	if len(p.groups) > maxGroups {
		p.groups = slices.Delete(p.groups, 0, len(p.groups)-maxGroups)
	}
	return at, known
}

// in notes that something was said in a topic.
func (p *place) in(thread string) {
	p.threads = append(slices.DeleteFunc(p.threads, func(t string) bool { return t == thread }), thread)
	if len(p.threads) > maxThreads {
		p.threads = slices.Delete(p.threads, 0, len(p.threads)-maxThreads)
	}
}

// person is what is known of somebody in a group.
type person struct{ name, union string }

// room is what is known of a group: what it is called and when that was asked, and when
// its members were, unless the app may not.
type room struct {
	name          string
	asked, listed time.Time
	shut          bool
}

// parent is a message that somebody replied to.
type parent struct {
	from, text string
	bot        bool
}

// groups is what a receiver knows of the groups it hears. It is asked again after each
// break, since names change.
type groups struct {
	rooms   map[string]*room
	people  map[string]person // by open_id
	parents map[string]parent
	// all and bots are what the app hears, once that was asked.
	all, bots, asked bool
}

func keep[V any](in *map[string]V, key string, v V) {
	if *in == nil || len(*in) >= maxKnown {
		*in = map[string]V{}
	}
	(*in)[key] = v
}

func (r *receiver) room(chat string) *room {
	g := r.rooms[chat]
	if g == nil {
		g = &room{}
		keep(&r.rooms, chat, g)
	}
	return g
}

// granted asks which permissions the app has for groups. That needs none itself.
func (l *Lark) granted(ctx context.Context, a *app) (all, bots bool, err error) {
	var got struct {
		Data struct {
			Scopes []struct {
				Name   string `json:"scope_name"`
				Status int    `json:"grant_status"`
			} `json:"scopes"`
		} `json:"data"`
	}
	if err := l.call(ctx, a, http.MethodGet, "/open-apis/application/v6/scopes", nil, nil, &got); err != nil {
		return false, false, err
	}
	for _, s := range got.Data.Scopes {
		if s.Status == 1 {
			bots = bots || s.Name == hearsBots
			all = all || s.Name == hearsAll || s.Name == heardAll || s.Name == hearsBots
		}
	}
	return all, bots, nil
}

// HearsGroups asks whether the app has the permission for all that is said in groups. One
// that was made before that was asked for does not, and is only given what names it.
func (l *Lark) HearsGroups(ctx context.Context, c im.Connection) (bool, error) {
	a, err := l.app(c)
	if err != nil {
		return false, err
	}
	all, _, err := l.granted(ctx, a)
	if err != nil {
		return false, trouble(err)
	}
	return all, nil
}

// hears finds out what the app hears. While that cannot be asked it counts as all: then
// something is asked for in vain at most.
func (r *receiver) hears(ctx context.Context) {
	if !r.asked {
		all, bots, err := r.l.granted(ctx, r.app)
		r.all, r.bots, r.asked = all || err != nil, bots, err == nil
	}
}

// Leave takes the app out of a group, which it may at any time.
func (l *Lark) Leave(ctx context.Context, c im.Connection, group string) im.Answer {
	a, err := l.app(c)
	if err != nil {
		return im.Answer{Outcome: im.NotNow}
	}
	var done struct{}
	err = l.call(ctx, a, http.MethodDelete, "/open-apis/im/v1/chats/"+url.PathEscape(group)+"/members",
		url.Values{"member_id_type": {"app_id"}}, map[string][]string{"id_list": {a.id}}, &done)
	if r, ok := errors.AsType[*refusal](err); err == nil || ok && slices.Contains(outside, r.Code) {
		return im.Answer{Outcome: im.Sent}
	}
	return l.unlessWaiting(ctx, a, failed(err))
}

// item is a message as it is read again.
type item struct {
	message
	Deleted bool `json:"deleted"`
	Sender  struct {
		ID   string `json:"id"`
		Kind string `json:"id_type"`
	} `json:"sender"`
	Body struct {
		Content string `json:"content"`
	} `json:"body"`
}

// look reads one message. It reports false where the app may not, or it is not there any
// more. People are named by the kind of id that as says; an app has its app_id as who
// wrote a message, and with union_id also where it is mentioned.
func (l *Lark) look(ctx context.Context, a *app, id, as string) (item, bool, error) {
	var got struct {
		Data struct {
			Items []item `json:"items"`
		} `json:"data"`
	}
	err := l.call(ctx, a, http.MethodGet, "/open-apis/im/v1/messages/"+url.PathEscape(id), url.Values{"user_id_type": {as}}, nil, &got)
	if final(err) || err == nil && len(got.Data.Items) == 0 {
		return item{}, false, nil
	}
	if err != nil {
		return item{}, false, err
	}
	one := got.Data.Items[0]
	one.Content = one.Body.Content
	return one, true, nil
}

// called is what a group is called; empty where the app may not know, or it has no name.
func (r *receiver) called(ctx context.Context, chat string) string {
	g, now := r.room(chat), r.l.clock.Now()
	if g.asked.IsZero() || now.Sub(g.asked) >= anew {
		g.asked = now
		var got struct {
			Data struct {
				Name string `json:"name"`
			} `json:"data"`
		}
		switch err := r.l.call(ctx, r.app, http.MethodGet, "/open-apis/im/v1/chats/"+url.PathEscape(chat), nil, nil, &got); {
		case err == nil:
			g.name = got.Data.Name
		case !final(err):
			g.asked = now.Add(time.Minute - anew)
		}
	}
	return g.name
}

// members asks what the people in a group are called.
func (r *receiver) members(ctx context.Context, chat string) {
	g := r.room(chat)
	g.listed = r.l.clock.Now()
	params := url.Values{"member_id_type": {"open_id"}, "page_size": {"100"}}
	for range maxMembers {
		var got struct {
			Data struct {
				More  bool   `json:"has_more"`
				Token string `json:"page_token"`
				Items []struct {
					ID   string `json:"member_id"`
					Name string `json:"name"`
				} `json:"items"`
			} `json:"data"`
		}
		err := r.l.call(ctx, r.app, http.MethodGet, "/open-apis/im/v1/chats/"+url.PathEscape(chat)+"/members", params, nil, &got)
		g.shut = final(err)
		if err != nil {
			return
		}
		for _, m := range got.Data.Items {
			if m.ID != "" {
				keep(&r.people, m.ID, person{name: m.Name, union: r.people[m.ID].union})
			}
		}
		if !got.Data.More || got.Data.Token == "" {
			return
		}
		params.Set("page_token", got.Data.Token)
	}
}

// who is somebody who does something in a group. union is empty where Lark did not tell
// it, and message what they wrote, which is where it can be read then.
func (r *receiver) who(ctx context.Context, chat, open, union, message string) (im.Person, error) {
	if open == "" {
		return im.Person{}, nil
	}
	known := r.people[open]
	if known.union = cmp.Or(union, known.union); known.union == "" && message != "" {
		m, ok, err := r.l.look(ctx, r.app, message, "union_id")
		if err != nil {
			return im.Person{}, err
		}
		if ok && m.Sender.Kind == "union_id" {
			known.union = m.Sender.ID
		}
	}
	keep(&r.people, open, known)
	// Somebody new is not among those who were there when it was last asked.
	g, now := r.room(chat), r.l.clock.Now()
	if past := now.Sub(g.listed); g.listed.IsZero() || past >= anew || known.name == "" && !g.shut && past >= time.Minute {
		r.members(ctx, chat)
	}
	return im.Person{ID: open, Name: r.people[open].name, Key: cmp.Or(known.union, r.app.id+":"+open)}, nil
}

// named says whether a message names the app. Over the socket the id in a mention cannot
// be relied on: apps have been seen to get their own where another one was named, and
// another where they were. So it is read once more, with ids that are the same for all.
func (r *receiver) named(ctx context.Context, m message, live bool) (bool, error) {
	open, name := r.app.self()
	own, maybe, alike := false, false, false
	for _, w := range m.Mentions {
		if w.Type == "user" || w.Key == everybody {
			continue
		}
		own = own || w.ID != "" && w.ID == open
		alike = alike || w.Name != "" && w.Name == name
		maybe = true
	}
	switch {
	case !live:
		return own, nil
	case !maybe || !r.all:
		// Unless it hears all, nothing comes but what names it.
		return maybe, nil
	}
	again, ok, err := r.l.look(ctx, r.app, m.ID, "union_id")
	if err != nil || !ok || !slices.ContainsFunc(again.Mentions, func(w mention) bool { return w.Kind == "app_id" || w.ID == r.app.id }) {
		// It is better to be woken in vain than not to be.
		return own || alike, err
	}
	return slices.ContainsFunc(again.Mentions, func(w mention) bool { return w.ID == r.app.id }), nil
}

// replied is what a message is a reply to, and whether the app said that. In a topic Lark
// has every message be a reply to the one that the topic began with: so all that is said
// in a topic that the app began counts as said to it.
func (r *receiver) replied(ctx context.Context, m message) (to *im.Replied, own bool, err error) {
	if m.Parent == "" {
		return nil, false, nil
	}
	to = &im.Replied{ID: m.Parent}
	if r.app.said(m.Parent) {
		to.From = &im.Person{ID: r.app.id, Key: r.app.id, Bot: true}
		return to, true, nil
	}
	p, known := r.parents[m.Parent]
	if !known {
		if !r.all {
			return to, false, nil
		}
		was, ok, err := r.l.look(ctx, r.app, m.Parent, "open_id")
		if err != nil {
			return to, false, err
		}
		if ok {
			p = parent{from: was.Sender.ID, bot: was.Sender.Kind == "app_id"}
			if in, ok := was.read(func(string, string, string) {}); ok && !was.Deleted {
				p.text = in.Text
			}
		}
		keep(&r.parents, m.Parent, p)
	}
	switch who := r.people[p.from]; {
	case p.bot:
		to.From = &im.Person{ID: p.from, Key: p.from, Bot: true}
	case who.union != "":
		to.From = &im.Person{ID: p.from, Name: who.name, Key: who.union}
	}
	if own = p.bot && p.from == r.app.id; !own {
		to.Text, to.Own = p.text, p.from != "" && p.from == m.From
	}
	return to, own, nil
}

// hearGroup hands on messages of a group, and moves its place to the latest. Those that
// come over the socket are live: Lark waits for the answer, so that whatever cannot be
// found out in time is left out. Any others can be read again later.
func (r *receiver) hearGroup(ctx context.Context, p *place, all []message, live bool) error {
	var came []im.Incoming
	for _, m := range all {
		in, ok, err := r.inGroup(ctx, p, m, live)
		if err != nil {
			return trouble(err)
		}
		if ok {
			came = append(came, in)
		}
	}
	return r.take(ctx, came, r.at.String())
}

func (r *receiver) inGroup(ctx context.Context, p *place, m message, live bool) (im.Incoming, bool, error) {
	if live {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, maxAsking)
		defer cancel()
	}
	p.time = max(p.time, m.created())
	if m.Thread != "" {
		p.in(m.Thread)
	}
	in, ok := r.incoming(m)
	if !ok {
		return in, false, nil
	}
	r.hears(ctx)
	// Something that names nobody shows that the app has got the permission meanwhile.
	r.all = r.all || live && len(m.Mentions) == 0 && !m.toAll()
	named, err := r.named(ctx, m, live)
	if err != nil && !live {
		return in, false, err
	}
	to, own, err := r.replied(ctx, m)
	if err != nil && !live {
		return in, false, err
	}
	in.ReplyTo, in.Meant, in.ToAll = to, named || own, m.toAll()
	in.In = &im.Group{ID: p.chat, Name: r.called(ctx, p.chat)}
	switch {
	case m.Bot && live:
		// Here it has an id that only this app knows it by. It may be the account of
		// another agent, and that has to be known: what they say is there already.
		again, ok, err := r.l.look(ctx, r.app, m.ID, "union_id")
		if err != nil || !ok || again.Sender.Kind != "app_id" {
			return in, false, nil
		}
		m.From = again.Sender.ID
		fallthrough
	case m.Bot:
		in.From = im.Person{ID: m.From, Key: m.From, Bot: true}
	case m.From == "":
		in.From = im.Person{ID: "anonymous", Key: "anonymous", Bot: true}
	default:
		if in.From, err = r.who(ctx, p.chat, m.From, m.Union, m.ID); err != nil {
			if !live {
				return in, false, err
			}
			in.From = im.Person{ID: m.From, Key: r.app.id + ":" + m.From}
		}
	}
	if m.Thread != "" {
		// Something is sent to a topic as a reply to what it began with, so that is its id.
		in.Topic = &im.Topic{ID: cmp.Or(m.Root, m.ID)}
	}
	return in, true, nil
}

// stood tells that the app came into a group or left it, at some time.
func (r *receiver) stood(ctx context.Context, id string, at int64, chat, name string, by ids, there bool) error {
	if at <= 0 {
		at = r.l.clock.Now().UnixMilli()
	}
	i := slices.IndexFunc(r.at.groups, func(o *place) bool { return o.chat == chat })
	if !there && i >= 0 {
		if r.at.groups[i].since > at {
			return nil // it was brought back since
		}
		r.at.groups = slices.Delete(r.at.groups, i, i+1)
	}
	asking, cancel := context.WithTimeout(ctx, maxAsking)
	defer cancel()
	// Who is out of a group may not ask who is in it.
	g := r.room(chat)
	g.name, g.asked, g.shut = name, r.l.clock.Now(), !there
	if !there {
		g.listed = r.l.clock.Now()
	}
	from, _ := r.who(asking, chat, by.Open, by.Union, "")
	in := im.Incoming{ID: id, From: from, At: time.UnixMilli(at), In: &im.Group{ID: chat, Name: name}, Stands: &there}
	if !there {
		return r.take(ctx, []im.Incoming{in}, cmp.Or(r.at.String(), nowhere))
	}
	p, _ := r.at.group(chat, at)
	again := i >= 0 && p.since == at
	if !again {
		// Where something of the group was heard before this, it is read from here on all
		// the same: there may have been more.
		p.time, p.since = at, at
	}
	if err := r.take(ctx, []im.Incoming{in}, r.at.String()); err != nil || again {
		return err
	}
	// This may be long after, if no socket was open.
	return r.catchUpGroup(ctx, p)
}

// catchUpGroup takes in what a group has since a little before its place, but nothing
// from before the app was there. Of a topic the group itself has only the first message,
// and the rest is to be asked for by its own id: that is done for those that began
// meanwhile, and those where something was said last. All is handed on in the order in
// which it was said.
func (r *receiver) catchUpGroup(ctx context.Context, p *place) error {
	if r.hears(ctx); !r.all {
		// Nothing can be read. Were that allowed one day, it would be from then on.
		now := r.l.clock.Now().UnixMilli()
		p.time, p.since = max(p.time, now), max(p.since, now)
		return nil
	}
	from := max(p.time-again.Milliseconds(), p.since)
	var waiting []item
	seen, threads := map[string]bool{}, map[string]bool{}
	topic := func(id string) error {
		if id == "" || threads[id] {
			return nil
		}
		threads[id] = true
		// It cannot be asked for from some time on, so the latest come first.
		params := url.Values{"container_id_type": {"thread"}, "container_id": {id}, "sort_type": {"ByCreateTimeDesc"}, "page_size": {"50"}}
		for {
			all, next, err := r.page(ctx, params)
			if final(err) {
				return nil
			}
			if err != nil {
				return trouble(err)
			}
			for _, m := range all {
				if m.created() < from {
					return nil
				}
				waiting = append(waiting, m)
			}
			if next == "" {
				return nil
			}
			params.Set("page_token", next)
		}
	}
	params := url.Values{"container_id_type": {"chat"}, "container_id": {p.chat}, "sort_type": {"ByCreateTimeAsc"}, "page_size": {"50"}}
	params.Set("start_time", strconv.FormatInt(from/1000, 10))
	recent := slices.Clone(p.threads)
	for {
		all, next, err := r.page(ctx, params)
		if r2, ok := errors.AsType[*refusal](err); ok && slices.Contains(outside, r2.Code) {
			// It has left, and that was not told, or comes later.
			r.at.groups = slices.DeleteFunc(r.at.groups, func(o *place) bool { return o == p })
			gone := im.Incoming{
				ID: "out:" + p.chat + ":" + strconv.FormatInt(p.since, 10), At: r.l.clock.Now(),
				In: &im.Group{ID: p.chat, Name: r.called(ctx, p.chat)}, Stands: new(bool),
			}
			return r.take(ctx, []im.Incoming{gone}, cmp.Or(r.at.String(), nowhere))
		}
		if final(err) {
			return nil
		}
		if err != nil {
			return trouble(err)
		}
		for _, id := range recent {
			if err := topic(id); err != nil {
				return err
			}
		}
		recent = nil
		for _, m := range all {
			if err := topic(m.Thread); err != nil {
				return err
			}
		}
		waiting = append(waiting, all...)
		slices.SortStableFunc(waiting, func(a, b item) int { return cmp.Compare(a.created(), b.created()) })
		n := len(waiting)
		if next != "" && len(all) > 0 {
			// Whatever is later may come after something on the next page.
			until := all[len(all)-1].created()
			n = slices.IndexFunc(waiting, func(m item) bool { return m.created() > until })
			if n < 0 {
				n = len(waiting)
			}
		}
		var said []message
		for _, m := range waiting[:n] {
			m.Bot = m.Sender.Kind == "app_id"
			if seen[m.ID] || m.Deleted || m.created() < from || m.Sender.ID == r.app.id || m.Bot && !r.bots {
				continue
			}
			seen[m.ID] = true
			m.From, m.Content = m.Sender.ID, m.Body.Content
			said = append(said, m.message)
		}
		waiting = slices.Clone(waiting[n:])
		if err := r.hearGroup(ctx, p, said, false); err != nil {
			return err
		}
		if next == "" {
			return nil
		}
		params.Set("page_token", next)
	}
}
