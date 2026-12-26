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
	// The first question is answered at once, so that it is soon known whether
	// the bot can receive.
	for wait := time.Duration(0); ; wait = pollFor {
		var updates []json.RawMessage
		err := t.call(ctx, token, "getUpdates", map[string]any{
			"offset": next, "timeout": int(wait / time.Second), "allowed_updates": []string{"message"},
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
				// Message is read by itself: one that is not as expected must not
				// keep the others from coming.
				Message json.RawMessage `json:"message"`
			}
			if err := json.Unmarshal(raw, &u); err != nil {
				return fmt.Errorf("telegram: read an update: %w", err)
			}
			next = max(next, u.ID+1)
			if m, ok := t.incoming(token, u.Message); ok {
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

// incoming reads a message that somebody wrote to the bot alone. It reports false
// for everything else.
func (t *Telegram) incoming(token string, raw json.RawMessage) (im.Incoming, bool) {
	var m struct {
		ID   int64 `json:"message_id"`
		Date int64 `json:"date"`
		From user  `json:"from"`
		Chat struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
		Text    string  `json:"text"`
		Caption string  `json:"caption"`
		Group   string  `json:"media_group_id"`
		Forward *origin `json:"forward_origin"`
		ReplyTo *struct {
			ID      int64   `json:"message_id"`
			From    user    `json:"from"`
			Text    string  `json:"text"`
			Caption string  `json:"caption"`
			Forward *origin `json:"forward_origin"`
		} `json:"reply_to_message"`
		Quote struct {
			Text string `json:"text"`
			// Rich is it instead where it is of a rich message, as all is that an agent says.
			Rich any `json:"rich_texts"`
			// Manual is whether the user picked it, and not Telegram.
			Manual bool `json:"is_manual"`
		} `json:"quote"`
	}
	var has map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || json.Unmarshal(raw, &has) != nil || m.Chat.Type != "private" || m.From.ID == 0 || m.Chat.ID != m.From.ID {
		return im.Incoming{}, false
	}
	// In a chat of two, its id is that of the other.
	in := im.Incoming{
		ID: fmt.Sprintf("%d:%d", m.Chat.ID, m.ID), At: time.Unix(m.Date, 0), Text: m.Text, Group: m.Group,
		From: im.Person{ID: strconv.FormatInt(m.From.ID, 10), Name: m.From.name(), Handle: m.From.Username},
	}
	if m.Forward != nil {
		in.Forwarded = m.Forward.of()
	}
	if to := m.ReplyTo; to != nil {
		in.ReplyTo = &im.Replied{ID: fmt.Sprintf("%d:%d", m.Chat.ID, to.ID), Text: cmp.Or(to.Text, to.Caption), Own: !to.From.IsBot}
		if m.Quote.Manual {
			in.ReplyTo.Part = cmp.Or(m.Quote.Text, plain(m.Quote.Rich))
		}
		if to.Forward != nil {
			in.ReplyTo.Forwarded = to.Forward.of()
		}
	}
	if m.Text == "" {
		if in.Files = t.of(token, has); in.Files != nil {
			in.Text = m.Caption
			return in, true
		}
	}
	if m.Text == "" {
		in.Other = true
		return in, slices.ContainsFunc(contents, func(name string) bool { return has[name] != nil })
	}
	if m.Forward != nil {
		return in, true // whatever it says, it was not said to this bot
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
