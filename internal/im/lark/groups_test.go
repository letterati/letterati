package lark

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/lark/larktest"
)

// inWords is what an adapter hands on of a group, in one line.
func inWords(m im.Incoming) string {
	out := m.In.Name + ": " + m.From.Name + " " + m.From.Key
	if m.From.Bot {
		out += " (bot)"
	}
	if m.Stands != nil {
		return out + fmt.Sprintf(" there=%t", *m.Stands)
	}
	if out += " says " + m.Text; m.Meant {
		out += " (meant)"
	}
	if m.ToAll {
		out += " (to all)"
	}
	if m.Topic != nil {
		out += " in " + m.Topic.ID
	}
	if to := m.ReplyTo; to != nil {
		out += " to " + to.ID
		if to.From != nil {
			out += " of " + to.From.Key
		}
		if to.Own {
			out += ", their own"
		}
		if to.Text != "" {
			out += ": " + to.Text
		}
	}
	return out
}

func (e *ear) told() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []string{}
	for _, m := range e.all {
		out = append(out, inWords(m))
	}
	return out
}

func same(t *testing.T, e *ear, want ...string) {
	t.Helper()
	until(t, "all is heard", func() bool { return len(e.told()) >= len(want) })
	if got := e.told(); !slices.Equal(got, want) {
		t.Errorf("heard\n%s\nand not\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Each of two apps in one group hears all that people say there and who is meant, also
// when the socket has both believe that it is them.
func TestGroups(t *testing.T) {
	for _, twisted := range []bool{false, true} {
		t.Run(fmt.Sprint(twisted), func(t *testing.T) {
			s, l, _ := served(t)
			a, b := s.Add(larktest.Feishu, "Ferney"), s.Add(larktest.Feishu, "Ada")
			g := s.Group("oc_walk", "Walks", map[string]string{"mira": "Mira"})
			g.Twisted = twisted
			first, second := listen(t, l, connection(a), nil), listen(t, l, connection(b), nil)
			ready(t, a, first)
			ready(t, b, second)
			g.Bring(a, larktest.Me, true)
			g.Bring(b, "mira", true)
			until(t, "both are there", func() bool { return len(first.told()) == 1 && len(second.told()) == 1 })
			say := func(m larktest.Said) string {
				t.Helper()
				id := g.Say(m).ID
				until(t, "both have heard it", func() bool { return slices.Contains(a.Acked(), id) && slices.Contains(b.Acked(), id) })
				return id
			}
			hello := say(larktest.Words("mira", "Hello."))
			say(larktest.Words("", "@_user_1 and @_user_2, come?", "mira", a.ID))
			say(larktest.Words("mira", "@_all: now!"))
			reply := larktest.Words("mira", "Said I.")
			reply.Parent = hello
			say(reply)
			sent := l.Send(t.Context(), connection(a), im.Outgoing{Group: true, To: g.ID, Key: "k", Text: "Yes."})
			reply = larktest.Words("", "Good.")
			reply.Parent = sent.ID
			say(reply)
			topic := larktest.Words("mira", "Where to?")
			topic.Topic = hello
			say(topic)
			topic.Topic = sent.ID
			say(topic)
			line := func(who, rest string) string { return "Walks: " + who + rest }
			heard := func(byWhom, asked, good, there string) []string {
				return []string{
					line(byWhom, " there=true"),
					line("Mira on_mira", " says Hello."),
					line("Kim on_kim", " says @Mira and @Ferney, come?"+asked),
					line("Mira on_mira", " says @all: now! (to all)"),
					line("Mira on_mira", " says Said I. to "+hello+" of on_mira, their own: Hello."),
					line("Kim on_kim", " says Good."+good),
					line("Mira on_mira", " says Where to? in "+hello+" to "+hello+" of on_mira, their own: Hello."),
					line("Mira on_mira", " says Where to?"+there),
				}
			}
			of := " to " + sent.ID + " of " + a.ID
			same(t, first, heard("Kim on_kim", " (meant)", " (meant)"+of, " (meant) in "+sent.ID+of)...)
			same(t, second, heard("Mira on_mira", "", of+": Yes.", " in "+sent.ID+of+": Yes.")...)
			g.Take(a, "mira", true)
			until(t, "it is out", func() bool { all := first.told(); return all[len(all)-1] == "Walks: Mira on_mira there=false" })
			if strings.Contains(first.at(), g.ID) {
				t.Errorf("it is still at %s", first.at())
			}
		})
	}
}

// What was said in a group while nobody was connected is read there, topics too, in the
// order in which it was said; but nothing from before the app came.
func TestWhatWasMissedInGroups(t *testing.T) {
	s, l, c := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	g := s.Group("oc_walk", "Walks", map[string]string{"mira": "Mira"})
	at := connection(a)
	old := g.Keep(larktest.Words("mira", "Before."))
	c.Advance(time.Minute)
	e := listen(t, l, at, nil)
	ready(t, a, e)
	g.Bring(a, larktest.Me, true)
	c.Advance(time.Second)
	begun := g.Say(larktest.Words("mira", "A topic."))
	inTopic := func(of, text string, names ...string) larktest.Said {
		m := larktest.Words("mira", text, names...)
		m.Topic = of
		return m
	}
	c.Advance(time.Second)
	g.Say(inTopic(begun.ID, "One."))
	until(t, "these are heard", func() bool { return len(e.told()) == 3 })
	e.stop()
	if err := <-e.done; !errors.Is(err, context.Canceled) {
		t.Errorf("it ended with %v", err)
	}
	at.Cursor = e.at()
	if p, err := readPlaces(at.Cursor); err != nil || p.String() != at.Cursor || len(p.groups) != 1 {
		t.Fatalf("%v, at %s", err, at.Cursor)
	}

	c.Advance(time.Hour)
	want := []string{"A topic.", "One."} // a little of what it had is asked for again
	next := func(m larktest.Said, text string) string {
		c.Advance(time.Second)
		want = append(want, text)
		return g.Keep(m).ID
	}
	for n := range 60 {
		next(larktest.Words("mira", fmt.Sprint(n)), fmt.Sprint(n))
		if n%20 == 7 {
			next(inTopic(begun.ID, fmt.Sprint("Still there ", n)), fmt.Sprint("Still there ", n))
		}
	}
	other := next(larktest.Words("mira", "Another topic."), "Another topic.")
	next(inTopic(other, "@_user_1, what do you say?", a.ID), "@Ferney, what do you say?")
	next(larktest.Words("mira", "And @_user_1?", "mira"), "And @Mira?")
	g.Keep(larktest.Words(s.Add(larktest.Feishu, "Ada").ID, "Said by another app."))
	l = New(s.URL, c) // it knows nobody any more
	e = listen(t, l, at, nil)
	until(t, "it has read all", func() bool { return strings.HasSuffix(e.heard(), "And @Mira?") })
	if got := e.heard(); got != strings.Join(want, "|") {
		t.Errorf("heard %s", got)
	}
	for _, m := range e.told() {
		if strings.Contains(m, old.ID) || !strings.HasPrefix(m, "Walks: Mira on_mira says ") || strings.Contains(m, "(meant)") != strings.Contains(m, "@Ferney") {
			t.Error(m)
		}
	}
	e.stop()
	if err := <-e.done; !errors.Is(err, context.Canceled) {
		t.Errorf("it ended with %v", err)
	}

	// Taken out while nobody was connected, and never told so.
	at.Cursor = e.at()
	g.Take(a, larktest.Me, false)
	e = listen(t, l, at, nil)
	same(t, e, "Walks:   there=false")
	until(t, "it is forgotten", func() bool { return e.at() != at.Cursor && !strings.Contains(e.at(), g.ID) })
}

// An app that was made before there were groups goes on in its private chat, and hears in
// a group what names it, once it may.
func TestGroupsWithoutPermissions(t *testing.T) {
	s, l, _ := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	a.Granted()
	g := s.Group("oc_walk", "Walks", nil)
	g.Bring(a, larktest.Me, true)
	hears := func(want bool) {
		t.Helper()
		if got, err := l.HearsGroups(t.Context(), connection(a)); got != want || err != nil {
			t.Errorf("%t, %v", got, err)
		}
	}
	hears(false)
	if got := l.Leave(t.Context(), connection(a), g.ID); got.Outcome != im.Refused || !strings.Contains(got.Detail, "99991672") {
		t.Errorf("%+v", got)
	}
	at := connection(a)
	at.Cursor = a.Chat() + " 0,group oc_walk 0 0 -"
	a.Keep(larktest.Message{Type: "text", Content: `{"text":"Hello."}`})
	g.Keep(larktest.Words("", "Not for it."))
	e := listen(t, l, at, nil)
	until(t, "the user is heard", func() bool { return e.heard() == "Hello." })
	a.Granted(larktest.HearsAt)
	hears(false)
	g.Say(larktest.Words("", "Not for it either."))
	g.Say(larktest.Words("", "@_user_1?", a.ID))
	until(t, "it is heard", func() bool { return e.heard() == "Hello.|@Ferney?" })
	e.mu.Lock()
	m := e.all[1]
	e.mu.Unlock()
	if got := inWords(m); got != ":  on_kim says @Ferney? (meant)" || m.From.ID != a.User {
		t.Error(got)
	}
	a.Granted(larktest.HearsAll)
	hears(true)
}

func TestSendToGroups(t *testing.T) {
	s, l, _ := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	g := s.Group("oc_walk", "Walks", nil)
	g.Bring(a, larktest.Me, false)
	plain := g.Keep(larktest.Words("", "Hello.")).ID
	begun := g.Keep(larktest.Words("", "A topic.")).ID
	within := larktest.Words("", "In it.")
	within.Topic = begun
	inner := g.Keep(within).ID
	gone := larktest.Words("", "Gone.")
	gone.Deleted = true
	lost := g.Keep(gone).ID
	for i, c := range []struct {
		m    im.Outgoing
		want larktest.Sent
		no   string
	}{
		{m: im.Outgoing{}, want: larktest.Sent{}},
		{m: im.Outgoing{ReplyTo: plain}, want: larktest.Sent{ReplyTo: plain}},
		{m: im.Outgoing{Topic: begun}, want: larktest.Sent{ReplyTo: begun, InTopic: true}},
		{m: im.Outgoing{Topic: begun, ReplyTo: inner}, want: larktest.Sent{ReplyTo: inner, InTopic: true}},
		{m: im.Outgoing{ReplyTo: lost}, no: im.ReasonOriginal},
		{m: im.Outgoing{Topic: lost}, no: im.ReasonRejected},
	} {
		c.m.To, c.m.Group, c.m.Key, c.m.Text = g.ID, true, fmt.Sprint(i), `Hello <at user_id="all"></at>`
		before := len(a.Sent())
		got := l.Send(t.Context(), connection(a), c.m)
		all := a.Sent()
		if c.no != "" {
			if got.Outcome != im.Refused || got.Reason != c.no || len(all) != before {
				t.Errorf("%d: %+v", i, got)
			}
			continue
		}
		if got.Outcome != im.Sent || got.ID == "" || got.Cursor != "" || len(all) != before+1 {
			t.Fatalf("%d: %+v", i, got)
		}
		last := all[before]
		if last.To != g.ID || last.ReplyTo != c.want.ReplyTo || last.InTopic != c.want.InTopic || !strings.Contains(last.Content, `\\<at user_id`) {
			t.Errorf("%d: %+v", i, last)
		}
	}
	members := "/open-apis/im/v1/chats/" + g.ID + "/members"
	s.Next(http.MethodDelete+" "+members, larktest.Refuse(400, 232019, "The request is rate limited."))
	for i, want := range []im.Outcome{im.NotNow, im.Sent, im.Sent} { // the last when it is out already
		if got := l.Leave(t.Context(), connection(a), g.ID); got.Outcome != want {
			t.Errorf("%d: %+v", i, got)
		}
	}
	if got := l.Send(t.Context(), connection(a), im.Outgoing{Group: true, To: g.ID, Key: "late", Text: "Hello?"}); got.Outcome != im.Refused || got.Reason != im.ReasonBlocked {
		t.Errorf("%+v", got)
	}
}
