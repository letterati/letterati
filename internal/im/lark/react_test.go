package lark

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/lark/larktest"
)

// An app has one picture on a message at a time, whatever becomes of the answers.
func TestReact(t *testing.T) {
	s, l, _ := served(t)
	a := s.Add(larktest.Lark, "Ada")
	m := a.Write("Which colour?")
	c := connection(a)
	path := messages + "/" + m.ID + "/reactions"
	had := ""
	for _, step := range []struct {
		name, emoji string
		again       bool
		before      func()
		want        im.Answer
		on          string
	}{
		{name: "put", emoji: "👍", want: im.Answer{Outcome: im.Sent}, on: "THUMBSUP"},
		{name: "another", emoji: "❤️", want: im.Answer{Outcome: im.Sent}, on: "HEART"},
		{name: "the answer is lost", emoji: "🎉", before: func() { s.Next("POST "+path, s.Lose) }, want: im.Answer{Outcome: im.Unknown}, on: "HEART PARTY"},
		{name: "asked again", emoji: "🎉", again: true, want: im.Answer{Outcome: im.Sent}, on: "PARTY"},
		{name: "the old one stays for now", emoji: "🔥", before: func() {
			s.Next("DELETE "+path+"/"+had, larktest.Refuse(429, 99991400, "request trigger frequency limit"))
		},
			want: im.Answer{Outcome: im.Unknown}, on: "PARTY Fire"},
		{name: "and goes then", emoji: "🔥", again: true, want: im.Answer{Outcome: im.Sent}, on: "Fire"},
		{name: "not on Lark", emoji: "🥳", want: im.Answer{Outcome: im.Refused, Reason: im.ReasonEmoji}, on: "Fire"},
		{name: "none for that", emoji: "🚀", want: im.Answer{Outcome: im.Refused, Reason: im.ReasonEmoji}, on: "Fire"},
		{name: "not allowed there", emoji: "👍", before: func() { s.Next("POST "+path, larktest.Refuse(400, 231019, "The author does not want that.")) },
			want: im.Answer{Outcome: im.Refused, Reason: im.ReasonRejected, Detail: "The author does not want that (231019)"}, on: "Fire"},
		{name: "taken back", want: im.Answer{Outcome: im.Sent}},
		{name: "once more", want: im.Answer{Outcome: im.Sent}},
		{name: "without the permission", emoji: "👍", before: a.Calm, want: im.Answer{Outcome: im.Refused, Reason: im.ReasonUnallowed}},
	} {
		if step.before != nil {
			step.before()
		}
		got := l.React(t.Context(), c, im.Reaction{To: a.User, Message: m.ID, Emoji: step.emoji, Had: had, Again: step.again})
		id := got.ID
		if got.ID, got.After = "", 0; !reflect.DeepEqual(got, step.want) || s.On(m.ID) != step.on {
			t.Errorf("%s: %+v, and there is %q", step.name, got, s.On(m.ID))
		}
		if got.Outcome == im.Sent && step.name != "taken back" {
			had = id
		}
	}
	if got := l.React(t.Context(), c, im.Reaction{To: a.User, Message: "om_none", Emoji: "👍"}); got.Reason != im.ReasonUnallowed {
		t.Errorf("%+v", got)
	}
	for _, sign := range signs {
		if _, emoji, _ := strings.Cut(sign, "="); !reacts(emoji) {
			t.Errorf("%s cannot be put there", emoji)
		} else if _, ok := events.OneEmoji(emoji); !ok {
			t.Errorf("%s is no emoji", emoji)
		}
	}
}

// What people do is told one picture at a time. What bots do is not taken in.
func TestReactionsOfPeople(t *testing.T) {
	s, l, _ := served(t)
	a := s.Add(larktest.Feishu, "Ada")
	e := listen(t, l, connection(a), nil)
	ready(t, a, e)
	m := a.Write("Which colour?")
	a.React(m.ID, "user", a.User, "THUMBSUP", true)
	a.React(m.ID, "app", a.ID, "Fire", true)
	a.React(m.ID, "user", "ou_mira", "LGTM", true)
	a.React(m.ID, "user", a.User, "THUMBSUP", false)
	until(t, "all came", func() bool { return len(a.Acked()) == 5 })
	var got []string
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, one := range e.all[1:] {
		if one.Reacted == nil || one.Reacted.Message != m.ID || !one.Reacted.Changed || one.At.Before(start) {
			t.Fatalf("%+v", one)
		}
		got = append(got, fmt.Sprintf("%s %s %v %v", one.From.ID, one.From.Key, one.Reacted.All, one.Reacted.Removed))
	}
	want := a.User + "  [👍] false|ou_mira on_mira [[LGTM]] false|" + a.User + "  [👍] true"
	if strings.Join(got, "|") != want {
		t.Errorf("%s\nand not\n%s", strings.Join(got, "|"), want)
	}
}
