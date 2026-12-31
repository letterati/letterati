package telegram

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
	"unicode/utf16"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/wire"
)

// Receive asks Telegram again and again for what came. The cursor is the first
// update that has not been taken in: asking from there on is what tells Telegram
// to forget those before it, so that is only done once they are written down.
func (t *Telegram) Receive(ctx context.Context, c im.Connection, take im.Take) error {
	token, next := string(c.Credential), int64(0)
	if c.Cursor != "" {
		var err error
		if next, err = strconv.ParseInt(c.Cursor, 10, 64); err != nil {
			return fmt.Errorf("telegram: read the cursor: %w", err)
		}
	}
	// Who the bot is has to be known for what is said in groups, and is asked with the
	// first that comes.
	var me user
	// The first question is answered at once, so that it is soon known whether
	// the bot can receive.
	for wait := time.Duration(0); ; wait = pollFor {
		var updates []json.RawMessage
		// Telegram does not give reactions unless they are named, and in groups only to an
		// administrator.
		err := t.call(ctx, token, "getUpdates", map[string]any{
			"offset": next, "timeout": int(wait / time.Second), "allowed_updates": []string{"message", "edited_message", "my_chat_member", "message_reaction"},
		}, &updates)
		if r, ok := errors.AsType[*refusal](err); ok && r.Code == http.StatusConflict {
			return t.conflict(ctx, token, r)
		}
		if err != nil {
			return trouble(err)
		}
		var came []im.Incoming
		for _, raw := range updates {
			var u struct {
				ID int64 `json:"update_id"`
				// These are read by themselves: one that is not as expected must not
				// keep the others from coming.
				Message json.RawMessage `json:"message"`
				Edited  json.RawMessage `json:"edited_message"`
				Member  json.RawMessage `json:"my_chat_member"`
				Reacted json.RawMessage `json:"message_reaction"`
			}
			if err := json.Unmarshal(raw, &u); err != nil {
				return fmt.Errorf("telegram: read an update: %w", err)
			}
			next = max(next, u.ID+1)
			if u.Member != nil {
				if m, ok := stands(u.Member); ok {
					came = append(came, m)
				}
				continue
			}
			if u.Reacted != nil {
				if m, ok := reacted(u.ID, u.Reacted); ok {
					came = append(came, m)
				}
				continue
			}
			if u.Edited != nil {
				if m, ok := t.edited(token, u.ID, u.Edited); ok {
					came = append(came, m)
				}
				continue
			}
			if me.ID == 0 && inGroup(u.Message) {
				if err := t.call(ctx, token, "getMe", nil, &me); err != nil {
					return trouble(err)
				}
			}
			if m, ok := t.incoming(token, me, u.Message); ok {
				came = append(came, m)
			}
		}
		cursor := ""
		if next > 0 {
			cursor = strconv.FormatInt(next, 10)
		}
		if err := take(ctx, came, cursor); err != nil {
			return err
		}
	}
}

// conflict finds out which of the two it is that Telegram calls a conflict: the
// bot's messages are handed to an address, or another program asks for them.
func (t *Telegram) conflict(ctx context.Context, token string, r *refusal) error {
	var hook struct {
		URL string `json:"url"`
	}
	if err := t.call(ctx, token, "getWebhookInfo", nil, &hook); err != nil {
		return trouble(err)
	}
	if hook.URL != "" {
		// The address may be somebody's secret, and is no business of ours.
		return &im.Trouble{Problem: im.ProblemDiverted}
	}
	return &im.Trouble{Problem: im.ProblemElsewhere, Detail: r.Description}
}

// edited reads that somebody changed a message. Of what is neither words nor a file nothing
// is known that could have changed: a location that somebody shares moves all the time.
func (t *Telegram) edited(token string, update int64, raw json.RawMessage) (im.Incoming, bool) {
	in, ok := t.incoming(token, user{}, raw)
	var m struct {
		Date int64 `json:"edit_date"`
	}
	if !ok || in.ID == "" || in.Other || in.Secret != "" || json.Unmarshal(raw, &m) != nil || m.Date == 0 {
		return im.Incoming{}, false
	}
	return im.Incoming{ID: fmt.Sprintf("edit:%d", update), From: in.From, At: time.Unix(m.Date, 0), Text: in.Text, Files: in.Files, In: in.In, Edited: in.ID}, true
}

// contents are what a message may have in it besides text of the sender's own.
// Any other without text tells of something that happened in the chat.
var contents = []string{
	"animation", "audio", "checklist", "contact", "dice", "document", "game", "live_photo", "location", "paid_media", "photo", "poll",
	"rich_message", "sticker", "story", "venue", "video", "video_note", "voice",
}

// attached is a file in a message. Which one it is says the field that has it.
type attached struct {
	ID     string `json:"file_id"`
	Name   string `json:"file_name"`
	Size   int64  `json:"file_size"`
	Width  int64  `json:"width"`
	Height int64  `json:"height"`
	// voice is whether the field is that of what somebody recorded there to be sent.
	voice bool
}

// of is the file of a message, or nil. A photo comes in several sizes, of which
// this is the biggest.
func (t *Telegram) of(token string, has map[string]json.RawMessage) []im.Attachment {
	var s sticker
	if json.Unmarshal(has["sticker"], &s) == nil && s.ID != "" {
		return []im.Attachment{t.sticker(token, s)}
	}
	var sizes []attached
	if json.Unmarshal(has["photo"], &sizes) != nil || len(sizes) == 0 {
		// One that moves is a document as well.
		for _, field := range []string{"animation", "document", "video", "audio", "voice", "video_note"} {
			var f attached
			if json.Unmarshal(has[field], &f) == nil {
				f.voice = field == "voice"
				sizes = []attached{f}
				break
			}
		}
	}
	if len(sizes) == 0 {
		return nil
	}
	f := slices.MaxFunc(sizes, func(a, b attached) int { return cmp.Compare(a.Width*a.Height, b.Width*b.Height) })
	if f.ID == "" {
		return nil
	}
	return []im.Attachment{{Name: f.Name, Voice: f.voice, Open: func(ctx context.Context) (io.ReadCloser, int64, error) { return t.open(ctx, token, f) }}}
}

// open begins to fetch a file. Telegram first has to be asked where it is, and
// the token is in that address as well.
func (t *Telegram) open(ctx context.Context, token string, f attached) (io.ReadCloser, int64, error) {
	if f.Size > maxFetch {
		return nil, 0, im.ErrTooBig
	}
	var at struct {
		Path string `json:"file_path"`
	}
	err := t.call(ctx, token, "getFile", map[string]string{"file_id": f.ID}, &at)
	if r, ok := errors.AsType[*refusal](err); ok && r.Code == http.StatusBadRequest {
		switch {
		case strings.Contains(r.Description, "too big"):
			return nil, 0, im.ErrTooBig
		case !strings.Contains(r.Description, "temporarily unavailable"):
			return nil, 0, fmt.Errorf("%w: %w", im.ErrNoFile, r)
		}
	}
	if err != nil {
		return nil, 0, err
	}
	address := t.api + "/file/bot" + token + "/" + (&url.URL{Path: at.Path}).EscapedPath()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, 0, errors.New("telegram: the address of a file is not valid")
	}
	res, body, err := wire.Load(t.http, req, maxAnswer, token)
	if err != nil {
		return nil, 0, fmt.Errorf("telegram: fetch a file: %w", err)
	}
	if body == nil {
		return nil, 0, fmt.Errorf("telegram: fetch a file: %s", res.Status)
	}
	return body, res.Size, nil
}

// origin is where a forwarded message was first: with a person, one who does not let
// others know of the account, a group, or a channel.
type origin struct {
	SenderUser *user  `json:"sender_user"`
	SenderName string `json:"sender_user_name"`
	SenderChat *chat  `json:"sender_chat"`
	Chat       *chat  `json:"chat"`
	Signature  string `json:"author_signature"`
}

type chat struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Username string `json:"username"`
	Type     string `json:"type"`
}

func (o *origin) of() *im.Origin {
	from := func(kind string, c *chat) *im.Origin {
		return &im.Origin{Account: strconv.FormatInt(c.ID, 10), Kind: kind, Name: c.Title, Handle: c.Username, Signature: o.Signature}
	}
	switch {
	case o.SenderUser != nil:
		out := &im.Origin{Account: strconv.FormatInt(o.SenderUser.ID, 10), Kind: events.OriginPerson, Name: o.SenderUser.name(), Handle: o.SenderUser.Username}
		if o.SenderUser.IsBot {
			out.Kind = events.OriginBot
		}
		return out
	case o.SenderChat != nil:
		return from(events.OriginGroup, o.SenderChat)
	case o.Chat != nil:
		return from(events.OriginChannel, o.Chat)
	}
	return &im.Origin{Kind: events.OriginPerson, Name: o.SenderName}
}

// plain is what stands in a rich text, which is a string, a list of such texts, or one
// with something about how it looks.
func plain(rich any) string {
	switch r := rich.(type) {
	case string:
		return r
	case []any:
		var b strings.Builder
		for _, one := range r {
			b.WriteString(plain(one))
		}
		return b.String()
	case map[string]any:
		for _, field := range []string{"text", "alternative_text", "expression"} {
			if s := plain(r[field]); s != "" {
				return s
			}
		}
	}
	return ""
}

// mainTopic is the number of the topic that every group with topics has. What is said
// there comes without it.
const mainTopic = "1"

// group is what a chat is as a group; nil when it is a chat of two, or a channel.
// Telegram has two kinds. A small one has no number of its own for a message: every
// account counts for itself. As soon as it needs more than such a group can do, it
// becomes one of the other kind, with another id, and begins to count again.
func (c chat) group() *im.Group {
	if c.Type != "group" && c.Type != "supergroup" {
		return nil
	}
	return &im.Group{ID: strconv.FormatInt(c.ID, 10), Name: c.Title, Apart: c.Type == "group"}
}

func inGroup(raw json.RawMessage) bool {
	var m struct {
		Chat chat `json:"chat"`
	}
	return json.Unmarshal(raw, &m) == nil && m.Chat.group() != nil
}

// speaker is who said something. Whoever speaks in the name of a group or a channel
// is that: Telegram has a placeholder for the person then.
func speaker(from user, as *chat) im.Person {
	if as != nil {
		return im.Person{ID: strconv.FormatInt(as.ID, 10), Name: as.Title, Handle: as.Username, Bot: true}
	}
	return im.Person{ID: strconv.FormatInt(from.ID, 10), Name: from.name(), Handle: from.Username, Bot: from.IsBot}
}

// member is what the bot is in a chat.
type member struct {
	Status string `json:"status"`
	// Is tells it of one that is restricted, who may have left.
	Is bool `json:"is_member"`
}

func (m member) there() bool {
	switch m.Status {
	case "creator", "administrator", "member":
		return true
	case "restricted":
		return m.Is
	}
	return false
}

// stands reads that the bot came into a group or left it. It reports false for all else
// that changes about it there, and for a person who blocks it.
func stands(raw json.RawMessage) (im.Incoming, bool) {
	var m struct {
		Chat chat   `json:"chat"`
		From user   `json:"from"`
		Date int64  `json:"date"`
		Old  member `json:"old_chat_member"`
		New  member `json:"new_chat_member"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return im.Incoming{}, false
	}
	in, now := m.Chat.group(), m.New.there()
	if in == nil || now == m.Old.there() {
		return im.Incoming{}, false
	}
	return im.Incoming{From: speaker(m.From, nil), At: time.Unix(m.Date, 0), In: in, Stands: &now}, true
}

// entity is a part of a text that is more than words, in UTF-16 units.
type entity struct {
	Type   string `json:"type"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
	User   user   `json:"user"`
	// Emoji is the id of a custom emoji.
	Emoji string `json:"custom_emoji_id"`
}

// named says whether a text names the bot: by its username, also behind a command that
// is for it alone, or as Telegram names those who have none.
func (u user) named(text string, entities []entity) bool {
	words := utf16.Encode([]rune(text))
	return slices.ContainsFunc(entities, func(e entity) bool {
		switch e.Type {
		case "text_mention":
			return e.User.ID == u.ID
		case "mention", "bot_command":
			if e.Offset < 0 || e.Length < 0 || e.Offset > len(words) || e.Length > len(words)-e.Offset {
				return false
			}
			_, name, ok := strings.Cut(string(utf16.Decode(words[e.Offset:e.Offset+e.Length])), "@")
			return ok && name != "" && strings.EqualFold(name, u.Username)
		}
		return false
	})
}

// replied is the message that another one is a reply to.
type replied struct {
	ID      int64   `json:"message_id"`
	From    user    `json:"from"`
	As      *chat   `json:"sender_chat"`
	Text    string  `json:"text"`
	Caption string  `json:"caption"`
	Forward *origin `json:"forward_origin"`
	// Topic is there in the message that began a topic.
	Topic *struct {
		Name string `json:"name"`
	} `json:"forum_topic_created"`
}

// incoming reads a message that somebody wrote to the bot alone, or in a group. It
// reports false for everything else.
func (t *Telegram) incoming(token string, me user, raw json.RawMessage) (im.Incoming, bool) {
	var m struct {
		ID       int64    `json:"message_id"`
		Date     int64    `json:"date"`
		From     user     `json:"from"`
		As       *chat    `json:"sender_chat"`
		Chat     chat     `json:"chat"`
		Text     string   `json:"text"`
		Entities []entity `json:"entities"`
		Caption  string   `json:"caption"`
		Captions []entity `json:"caption_entities"`
		Group    string   `json:"media_group_id"`
		Forward  *origin  `json:"forward_origin"`
		ReplyTo  *replied `json:"reply_to_message"`
		Quote    struct {
			Text string `json:"text"`
			// Rich is it instead where it is of a rich message, as all is that an agent says.
			Rich any `json:"rich_texts"`
			// Manual is whether the user picked it, and not Telegram.
			Manual bool `json:"is_manual"`
		} `json:"quote"`
		InTopic   bool  `json:"is_topic_message"`
		Thread    int64 `json:"message_thread_id"`
		MovedTo   int64 `json:"migrate_to_chat_id"`
		MovedFrom int64 `json:"migrate_from_chat_id"`
	}
	var has map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || json.Unmarshal(raw, &has) != nil {
		return im.Incoming{}, false
	}
	group := m.Chat.group()
	if group == nil && (m.Chat.Type != "private" || m.From.ID == 0 || m.Chat.ID != m.From.ID) {
		return im.Incoming{}, false
	}
	// In a chat of two, its id is that of the other.
	in := im.Incoming{
		ID: fmt.Sprintf("%d:%d", m.Chat.ID, m.ID), At: time.Unix(m.Date, 0), Text: words(m.Text, m.Entities), Group: m.Group, In: group,
		From: im.Person{ID: strconv.FormatInt(m.From.ID, 10), Name: m.From.name(), Handle: m.From.Username},
	}
	if group != nil {
		// It is told in both of them, of which only one may come.
		switch {
		case m.MovedTo != 0:
			group.ID, group.Was, group.Apart = strconv.FormatInt(m.MovedTo, 10), group.ID, false
		case m.MovedFrom != 0:
			group.Was = strconv.FormatInt(m.MovedFrom, 10)
		}
		if group.Was != "" {
			return im.Incoming{At: in.At, In: group}, true
		}
		if m.From.ID == 0 && m.As == nil {
			return im.Incoming{}, false
		}
		in.From = speaker(m.From, m.As)
		if topic := strconv.FormatInt(m.Thread, 10); m.InTopic && m.Thread != 0 && topic != mainTopic {
			in.Topic = &im.Topic{ID: topic}
			// All that is said in a topic is a reply to the message that began it, unless
			// it is one to something else.
			if to := m.ReplyTo; to != nil && (to.Topic != nil || to.ID == m.Thread) {
				if to.Topic != nil {
					in.Topic.Name = to.Topic.Name
				}
				m.ReplyTo = nil
			}
		}
		in.Meant = me.named(m.Text, m.Entities) || me.named(m.Caption, m.Captions)
	}
	if m.Forward != nil {
		in.Forwarded = m.Forward.of()
	}
	if to := m.ReplyTo; to != nil {
		in.ReplyTo = &im.Replied{ID: fmt.Sprintf("%d:%d", m.Chat.ID, to.ID), Text: cmp.Or(to.Text, to.Caption), Own: !to.From.IsBot}
		if group != nil {
			by := speaker(to.From, to.As)
			in.ReplyTo.From, in.ReplyTo.Own = &by, by.ID == in.From.ID
			in.Meant = in.Meant || to.As == nil && to.From.ID == me.ID
		}
		if m.Quote.Manual {
			in.ReplyTo.Part = cmp.Or(m.Quote.Text, plain(m.Quote.Rich))
		}
		if to.Forward != nil {
			in.ReplyTo.Forwarded = to.Forward.of()
		}
	}
	if m.Text == "" {
		if in.Files = t.of(token, has); in.Files != nil {
			in.Text = words(m.Caption, m.Captions)
			return in, true
		}
	}
	if m.Text == "" {
		in.Other = true
		return in, slices.ContainsFunc(contents, func(name string) bool { return has[name] != nil })
	}
	if m.Forward != nil || group != nil {
		return in, true // whatever it says, it was not said to this bot alone
	}
	// The button that begins a chat with a bot says this, with what a link carried.
	if m.Text == "/start" {
		return im.Incoming{}, false
	}
	if secret, ok := strings.CutPrefix(m.Text, "/start "); ok {
		in.Text, in.Secret = "", strings.TrimSpace(secret)
	}
	return in, true
}
