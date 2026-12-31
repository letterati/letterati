// Package imtest is a messaging platform for tests: it keeps what is written to
// its bots, hands it on as often as a real one might, and takes what they send.
package imtest

import (
	"context"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
)

// Platform is an adapter with the platform behind it. Its fields are set before
// it is used.
type Platform struct {
	Called string
	Limit  im.Limits
	// Pushes says that it hands on what nobody has taken yet, and once more after
	// Again; otherwise it is asked for what follows a cursor.
	Pushes bool
	// Hold is called before a file is read that is sent, and may take its time.
	Hold func(ctx context.Context)
	// Sending is called while a message is on its way here.
	Sending func(m im.Outgoing)
	// Renames says that bots can be given another name. Otherwise that is for later,
	// and nothing is said about it.
	Renames bool
	// Pictures says the same of another avatar.
	Pictures bool
	// Hears says that bots are given all that is said in groups.
	Hears bool
	// Emoji are the custom emoji that there are, by their ids.
	Emoji map[string]im.Attachment

	mu      sync.Mutex
	bots    map[string]*bot
	trouble error
	answers []im.Answer
	stays   []im.Answer // to those that leave a group
	refuses string
	dislike string
	tried   int
	asked   int
	ring    chan struct{}
}

type bot struct {
	came  []im.Incoming
	taken int
	sent  []im.Outgoing
	files map[string]string // what was in those sent, by key
	used  []string          // the credentials it received with
	names []string          // those it was given
	faces []string          // what was in the avatars it was given
	left  []string          // the groups it has left
	put   []im.Reaction     // its reactions, in order
}

// Name is what it is called.
func (p *Platform) Name([]byte) string { return p.Called }

// Limits are those it was given.
func (p *Platform) Limits() im.Limits { return p.Limit }

// of needs the lock.
func (p *Platform) of(account string) *bot {
	if p.bots == nil {
		p.bots = map[string]*bot{}
	}
	if p.bots[account] == nil {
		p.bots[account] = &bot{}
	}
	return p.bots[account]
}

// rings needs the lock.
func (p *Platform) rings() <-chan struct{} {
	if p.ring == nil {
		p.ring = make(chan struct{})
	}
	return p.ring
}

func (p *Platform) change(fn func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fn()
	if p.ring != nil {
		close(p.ring)
		p.ring = nil
	}
}

// Receive hands on what came.
func (p *Platform) Receive(ctx context.Context, c im.Connection, take im.Take) error {
	p.change(func() { b := p.of(c.Account); b.used = append(b.used, string(c.Credential)) })
	at, _ := strconv.Atoi(c.Cursor)
	for {
		p.mu.Lock()
		b, err, ring := p.of(c.Account), p.trouble, p.rings()
		if p.Pushes {
			at = b.taken
		}
		came := append([]im.Incoming(nil), b.came[at:]...)
		p.mu.Unlock()
		if err != nil {
			return err
		}
		at += len(came)
		cursor := ""
		if !p.Pushes && at > 0 {
			cursor = strconv.Itoa(at)
		}
		if err := take(ctx, came, cursor); err != nil {
			return err
		}
		if len(came) > 0 {
			p.mu.Lock()
			b.taken = at
			p.mu.Unlock()
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ring:
		}
	}
}

// File is one that somebody sends along, with what is in it. Its size is only
// known once all of it has come.
func File(name, content string) im.Attachment {
	return im.Attachment{Name: name, Open: func(context.Context) (io.ReadCloser, int64, error) {
		return io.NopCloser(strings.NewReader(content)), -1, nil
	}}
}

// Send takes a message, unless it was told to answer otherwise. A file that cannot
// be read has not arrived.
func (p *Platform) Send(ctx context.Context, c im.Connection, m im.Outgoing) im.Answer {
	if p.Sending != nil {
		p.Sending(m)
	}
	content := ""
	if m.File != nil {
		if p.Hold != nil {
			p.Hold(ctx)
		}
		body, err := m.File.Open(ctx)
		if err == nil {
			var raw []byte
			raw, err = io.ReadAll(body)
			_ = body.Close()
			content = string(raw)
		}
		if err != nil || ctx.Err() != nil {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.tried++
			return im.Answer{Outcome: im.NotNow}
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tried++
	a := im.Answer{Outcome: im.Sent}
	if len(p.answers) > 0 {
		a, p.answers = p.answers[0], p.answers[1:]
	}
	b := p.of(c.Account)
	if a.Outcome != im.Sent && a.Outcome != im.Unknown {
		return a
	}
	if p.Limit.Repeat > 0 {
		for i, before := range b.sent {
			if before.Key == m.Key {
				a.ID = called(c, m, i)
				return a
			}
		}
	}
	b.sent = append(b.sent, m)
	if m.File != nil {
		if b.files == nil {
			b.files = map[string]string{}
		}
		b.files[m.Key] = content
	}
	a.ID = called(c, m, len(b.sent)-1)
	return a
}

// React puts a reaction on a message, unless it was told to answer otherwise.
func (p *Platform) React(_ context.Context, c im.Connection, r im.Reaction) im.Answer {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tried++
	a := im.Answer{Outcome: im.Sent}
	if len(p.answers) > 0 {
		a, p.answers = p.answers[0], p.answers[1:]
	}
	b := p.of(c.Account)
	if a.Outcome == im.Sent || a.Outcome == im.Unknown {
		b.put = append(b.put, r)
	}
	if a.Outcome == im.Sent && r.Emoji != "" {
		a.ID = "reaction-" + strconv.Itoa(len(b.put)-1)
	}
	return a
}

// Reactions are those a bot has put on messages or taken back, in order.
func (p *Platform) Reactions(account string) []im.Reaction {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]im.Reaction(nil), p.of(account).put...)
}

// called is the id of what a bot has sent. In a group no other bot has the same one for
// something else.
func called(c im.Connection, m im.Outgoing, nth int) string {
	if m.Group {
		return c.Account + "-" + strconv.Itoa(nth)
	}
	return strconv.Itoa(nth)
}

// Rename gives a bot another name, if it can have one.
func (p *Platform) Rename(_ context.Context, c im.Connection, name string) im.Answer {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case !p.Renames:
		return im.Answer{Outcome: im.NotNow}
	case p.refuses != "":
		return im.Answer{Outcome: im.Refused, Reason: im.ReasonRejected, Detail: p.refuses}
	}
	b := p.of(c.Account)
	b.names = append(b.names, name)
	return im.Answer{Outcome: im.Sent}
}

// RefuseNames has it want no other name for a bot, for what it says; nothing ends
// that.
func (p *Platform) RefuseNames(why string) { p.change(func() { p.refuses = why }) }

// Names are those a bot was given, in order.
func (p *Platform) Names(account string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.of(account).names...)
}

// SetAvatar gives a bot another picture, if it can have one.
func (p *Platform) SetAvatar(ctx context.Context, c im.Connection, f im.Upload) im.Answer {
	if !p.Pictures {
		return im.Answer{Outcome: im.NotNow}
	}
	body, err := f.Open(ctx)
	if err != nil {
		return im.Answer{Outcome: im.NotNow}
	}
	raw, err := io.ReadAll(body)
	if _ = body.Close(); err != nil {
		return im.Answer{Outcome: im.NotNow}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.dislike != "" {
		return im.Answer{Outcome: im.Refused, Reason: im.ReasonRejected, Detail: p.dislike}
	}
	b := p.of(c.Account)
	b.faces = append(b.faces, string(raw))
	return im.Answer{Outcome: im.Sent}
}

// RefuseAvatars is to avatars what RefuseNames is to names.
func (p *Platform) RefuseAvatars(why string) { p.change(func() { p.dislike = why }) }

// Avatars is what was in those a bot was given, in order.
func (p *Platform) Avatars(account string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.of(account).faces...)
}

// Write has somebody write to a bot. An id is made where there is none.
func (p *Platform) Write(account string, m ...im.Incoming) {
	p.change(func() {
		b := p.of(account)
		for _, one := range m {
			if one.ID == "" && one.Reacted != nil {
				one.ID = "react:" + strconv.Itoa(len(b.came))
			}
			if one.ID == "" && one.Edited != "" {
				one.ID = "edit:" + strconv.Itoa(len(b.came))
			}
			if one.ID == "" && one.Stands == nil && (one.In == nil || one.In.Was == "") {
				one.ID = "m" + strconv.Itoa(len(b.came))
			}
			b.came = append(b.came, one)
		}
	})
}

// Again has it hand on once more all that was written to a bot.
func (p *Platform) Again(account string) { p.change(func() { p.of(account).taken = 0 }) }

// Fail keeps every bot from receiving, until it is given nil.
func (p *Platform) Fail(err error) { p.change(func() { p.trouble = err }) }

// Answer is what it says to the next messages it is sent. It takes one that it
// answers with Unknown.
func (p *Platform) Answer(a ...im.Answer) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.answers = append(p.answers, a...)
}

// Tried is how often a message was sent.
func (p *Platform) Tried() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tried
}

// Sent is what a bot has sent.
func (p *Platform) Sent(account string) []im.Outgoing {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]im.Outgoing(nil), p.of(account).sent...)
}

// Content is what was in a file that a bot has sent.
func (p *Platform) Content(account string, m im.Outgoing) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.of(account).files[m.Key]
}

// Greeted reports whether somebody whom it was known to be from the start was
// told that they are paired, and forgets that it was sent: most tests are about
// what comes after.
func (p *Platform) Greeted(account string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.of(account)
	i := slices.IndexFunc(b.sent, func(m im.Outgoing) bool { return strings.HasPrefix(m.Key, "im:paired:") })
	if i < 0 {
		return false
	}
	b.sent = slices.Delete(b.sent, i, i+1)
	p.tried--
	return true
}

// Used are the credentials a bot received with, in order.
func (p *Platform) Used(account string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.of(account).used...)
}

// Two are platforms that differ in all they may: one that is asked and cannot
// tell a message that is sent again, but takes stickers and custom emoji, and one that
// pushes and can, but takes neither. No file of more than a hundred bytes gets to them, nor
// any emoji on a message but a few.
func Two() (carrier, pigeon *Platform) {
	small := func(f events.File) bool { return f.Size <= 100 }
	reacts := func(e string) bool { return events.HasEmoji([]string{"👍", "❤", "🎉"}, e) }
	all, none := func(string) bool { return true }, func(string) bool { return false }
	return &Platform{Called: "Carrier", Limit: im.Limits{Text: 40, Size: func(s string) int { return len([]rune(s)) }, Takes: small, Reacts: reacts, Stickers: all, Emoji: true}},
		&Platform{Called: "Pigeon", Pushes: true, Limit: im.Limits{Text: 200, Size: func(s string) int { return len(s) }, Takes: small, Reacts: reacts, Stickers: none, Repeat: time.Hour}}
}

// Leave has a bot leave a group, unless it was told to answer otherwise.
func (p *Platform) Leave(_ context.Context, c im.Connection, group string) im.Answer {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.stays) > 0 {
		var a im.Answer
		a, p.stays = p.stays[0], p.stays[1:]
		return a
	}
	b := p.of(c.Account)
	b.left = append(b.left, group)
	return im.Answer{Outcome: im.Sent}
}

// Stay is what it says to the next bots that leave a group.
func (p *Platform) Stay(a ...im.Answer) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stays = append(p.stays, a...)
}

// Left are the groups a bot has left, in order.
func (p *Platform) Left(account string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.of(account).left...)
}

// CustomEmoji are those of Emoji.
func (p *Platform) CustomEmoji(_ context.Context, _ im.Connection, ids []string) ([]im.Attachment, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked += len(ids)
	var out []im.Attachment
	for _, id := range ids {
		if a, ok := p.Emoji[id]; ok {
			out = append(out, a)
		}
	}
	return out, nil
}

// Asked is for how many custom emoji it was asked.
func (p *Platform) Asked() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asked
}

// Sticker is one that somebody sends, or a custom emoji, with what is in it. The platform
// calls it "sent" and its unique id.
func Sticker(content string, is events.Sticker) im.Attachment {
	out := File("sticker.webp", content)
	out.Sticker, out.Sent = &is, "sent "+is.UniqueID
	return out
}

// HearsGroups is what Hears says.
func (p *Platform) HearsGroups(context.Context, im.Connection) (bool, error) { return p.Hears, nil }

// Stands is that somebody has brought a bot into a group, or taken it out.
func Stands(g im.Group, by im.Person, in bool, at time.Time) im.Incoming {
	return im.Incoming{From: by, At: at, In: &g, Stands: &in}
}
