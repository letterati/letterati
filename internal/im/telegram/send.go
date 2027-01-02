package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/wire"
)

// Send sends what an agent says as a rich message, which takes the Markdown that
// models write, with its lists, tables and code, as it is. When Telegram does not
// want it so, it is sent once more as plain text: nothing came of the first.
func (t *Telegram) Send(ctx context.Context, c im.Connection, m im.Outgoing) im.Answer {
	reply, there := replyTo(m)
	if !there {
		return im.Answer{Outcome: im.Refused, Reason: im.ReasonOriginal}
	}
	if m.File != nil {
		return t.file(ctx, c, m, reply)
	}
	bare := events.WithoutTags(m.Text, nil)
	plain, full := map[string]any{"chat_id": m.To, "text": bare}, map[string]any{"chat_id": m.To}
	if reply != nil {
		plain["reply_parameters"], full["reply_parameters"] = reply, reply
	}
	if topic := topicOf(m); topic != "" {
		plain["message_thread_id"], full["message_thread_id"] = topic, topic
	}
	if m.System {
		plain["text"] = official(m.Text)
		plain["parse_mode"] = "HTML"
		// Telegram makes links of file names such as notes.md, and would show
		// whatever site there is.
		plain["link_preview_options"] = map[string]any{"is_disabled": true}
		if len(m.Doors) > 0 {
			whole := plain["text"]
			plain["text"], plain["reply_markup"] = official(m.Without), buttons(m.Doors)
			if answer := t.send(ctx, c, "sendMessage", plain); !rejected(answer) {
				return answer
			}
			delete(plain, "reply_markup") // as below
			plain["text"] = whole
		}
		return t.send(ctx, c, "sendMessage", plain)
	}
	if len(m.Doors) > 0 {
		full["rich_message"], full["reply_markup"] = map[string]any{"markdown": rich(m.Without)}, buttons(m.Doors)
		answer, is := t.post(ctx, c, "sendRichMessage", full)
		if !rejected(answer) {
			if is.Rich != nil {
				answer.Astray.Emoji = astray(m.Without, is.Rich)
			}
			return answer
		}
		// It takes no button to an address such as that of this computer itself.
		delete(full, "reply_markup")
	}
	full["rich_message"] = map[string]any{"markdown": rich(m.Text)}
	answer, is := t.post(ctx, c, "sendRichMessage", full)
	if answer.Outcome == im.Sent {
		if is.Rich != nil {
			answer.Astray.Emoji = astray(m.Text, is.Rich)
		}
		return answer
	}
	if rejected(answer) && bare != m.Text { // it may be the custom emoji that it does not want
		full["rich_message"] = map[string]any{"markdown": rich(bare)}
		answer = t.send(ctx, c, "sendRichMessage", full)
	}
	if rejected(answer) {
		answer = t.send(ctx, c, "sendMessage", plain)
	}
	if answer.Outcome == im.Sent {
		answer.Astray.Emoji = events.EmojiIDs(m.Text)
	}
	return answer
}

// official is what the core says, as HTML.
func official(text string) string {
	return "<b>Letterati</b>\n<blockquote>" + html.EscapeString(text) + "</blockquote>"
}

// buttons are what a message leads to, one below the other.
func buttons(doors []im.Door) map[string]any {
	rows := make([][]map[string]string, len(doors))
	for i, d := range doors {
		rows[i] = []map[string]string{{"text": d.Label, "url": d.URL}}
	}
	return map[string]any{"inline_keyboard": rows}
}

// replyTo names the message that one is a reply to, or is nil. Without more, Telegram
// refuses what is to be sent when that message is not there any more. It reports false
// when the message is in the chat with somebody else, who was paired before.
func replyTo(m im.Outgoing) (map[string]int64, bool) {
	if m.ReplyTo == "" {
		return nil, true
	}
	chat, id, _ := strings.Cut(m.ReplyTo, ":")
	n, err := strconv.ParseInt(id, 10, 64)
	return map[string]int64{"message_id": n}, err == nil && chat == m.To
}

// topicOf is the topic of a group that a message has to name, or empty. Telegram puts a
// reply where the other message is. The main topic has a number too, but Telegram
// refuses what names it.
func topicOf(m im.Outgoing) string {
	if !m.Group || m.ReplyTo != "" || m.Topic == mainTopic {
		return ""
	}
	return m.Topic
}

func rejected(a im.Answer) bool { return a.Outcome == im.Refused && a.Reason == im.ReasonRejected }

// file sends a picture as one that is seen in the chat, or that moves there, a voice message
// as one, and anything else as a file; so too a picture that Telegram does not want so.
func (t *Telegram) file(ctx context.Context, c im.Connection, m im.Outgoing, reply map[string]int64) im.Answer {
	f, fields := m.File, map[string]string{"chat_id": m.To}
	if reply != nil {
		raw, _ := json.Marshal(reply) // numbers always encode
		fields["reply_parameters"] = string(raw)
	}
	if topic := topicOf(m); topic != "" {
		fields["message_thread_id"] = topic
	}
	if f.Sticker != nil {
		return t.stick(ctx, c, f, fields)
	}
	as := func(method, field string) im.Answer {
		return t.send(ctx, c, method, wire.Form{Fields: fields, File: field, Name: f.Name, Size: f.Size, Open: f.Open})
	}
	if f.Voice == events.VoiceSaid {
		fields["duration"] = strconv.FormatInt((f.Length+999)/1000, 10)
		return as("sendVoice", "voice")
	}
	answer := im.Answer{Outcome: im.Refused, Reason: im.ReasonRejected}
	long, short := max(f.Width, f.Height), min(f.Width, f.Height)
	switch f.Type {
	case "image/gif":
		answer = as("sendAnimation", "animation")
	case "image/jpeg", "image/png", "image/webp":
		if f.Size <= maxPhoto && short > 0 && long+short <= maxSides && long/maxRatio <= short {
			answer = as("sendPhoto", "photo")
		}
	}
	if rejected(answer) {
		answer = as("sendDocument", "document")
	}
	return answer
}

// message is one that was sent, as far as it matters.
type message struct {
	ID   int64 `json:"message_id"`
	Chat struct {
		ID int64 `json:"id"`
	} `json:"chat"`
	Sticker *sticker `json:"sticker"`
	// Rich is what became of a rich message.
	Rich json.RawMessage `json:"rich_message"`
}

func (t *Telegram) send(ctx context.Context, c im.Connection, method string, params any) im.Answer {
	answer, _ := t.post(ctx, c, method, params)
	return answer
}

// post is send, and returns the message as well.
func (t *Telegram) post(ctx context.Context, c im.Connection, method string, params any) (im.Answer, message) {
	var is message
	if err := t.call(ctx, string(c.Credential), method, params, &is); err != nil {
		return failed(err, method), message{}
	}
	answer := im.Answer{Outcome: im.Sent, ID: fmt.Sprintf("%d:%d", is.Chat.ID, is.ID)}
	if is.Sticker != nil {
		answer.Sent = is.Sticker.ID
	}
	return answer, is
}

// Rename changes the name that everybody sees. One for a language of its own, if the
// user has set any, stays.
func (t *Telegram) Rename(ctx context.Context, c im.Connection, name string) im.Answer {
	var is struct {
		Name string `json:"name"`
	}
	// It is asked first: how often a bot may be renamed is limited, and not told.
	err := t.call(ctx, string(c.Credential), "getMyName", nil, &is)
	if err != nil {
		return failed(err, "getMyName")
	}
	if is.Name == name {
		return im.Answer{Outcome: im.Sent}
	}
	var done bool
	if err := t.call(ctx, string(c.Credential), "setMyName", map[string]string{"name": name}, &done); err != nil {
		answer := failed(err, "setMyName")
		if r, ok := errors.AsType[*refusal](err); ok && answer.After > time.Minute {
			answer.Detail = r.Description // it was renamed too often, and may be for hours
		}
		return answer
	}
	return im.Answer{Outcome: im.Sent}
}

// SetAvatar changes the picture that everybody sees. Telegram makes smaller ones of it
// itself, and wants a JPEG.
func (t *Telegram) SetAvatar(ctx context.Context, c im.Connection, f im.Upload) im.Answer {
	photo := wire.Form{Fields: map[string]string{"photo": `{"type":"static","photo":"attach://avatar"}`}, File: "avatar", Name: f.Name, Size: f.Size, Open: f.Open}
	var done bool
	if err := t.call(ctx, string(c.Credential), "setMyProfilePhoto", photo, &done); err != nil {
		answer := failed(err, "setMyProfilePhoto")
		if r, ok := errors.AsType[*refusal](err); ok && answer.After > time.Minute {
			answer.Detail = r.Description // as with the name
		}
		return answer
	}
	return im.Answer{Outcome: im.Sent}
}

// failed is what an error says about something that was to be done.
func failed(err error, method string) im.Answer {
	r, ok := errors.AsType[*refusal](err)
	if !ok {
		if _, never := errors.AsType[wire.Unheard](err); never {
			return im.Answer{Outcome: im.NotNow}
		}
		return im.Answer{Outcome: im.Unknown}
	}
	no := im.Answer{Outcome: im.Refused, Reason: im.ReasonRejected, Detail: r.Description}
	switch {
	case r.Code < 500 && strings.Contains(r.Description, "VOICE_MESSAGES_FORBIDDEN"), r.Code < 500 && strings.Contains(r.Description, "not enough rights to send voice"):
		// Somebody with Telegram Premium lets nobody send them any, or a group does not. It
		// comes before what a 403 means otherwise.
		no.Reason, no.Detail = im.ReasonNoVoice, ""
	case r.Parameters.MovedTo != 0:
		return im.Answer{Outcome: im.NotNow, Moved: strconv.FormatInt(r.Parameters.MovedTo, 10)}
	case r.Code == http.StatusForbidden, r.Code == http.StatusBadRequest && strings.Contains(r.Description, "chat not found"):
		no.Reason = im.ReasonBlocked
	case r.Code == http.StatusBadRequest && (strings.Contains(r.Description, "to be replied not found") || strings.Contains(r.Description, "replied message not found")):
		return im.Answer{Outcome: im.Refused, Reason: im.ReasonOriginal}
	case r.Code == http.StatusTooManyRequests, r.Code >= 500, r.Code == http.StatusUnauthorized:
		return im.Answer{Outcome: im.NotNow, After: time.Duration(r.Parameters.RetryAfter) * time.Second}
	case r.Code == http.StatusNotFound && method != "sendRichMessage":
		// Every bot can do the others, so it is the token that is not known. A Bot API
		// server that is not new may not know this one.
		return im.Answer{Outcome: im.NotNow}
	}
	return no
}

// Leave has the bot leave a group. Telegram refuses that as it refuses a message when
// the bot is not there any more, or the group is not.
func (t *Telegram) Leave(ctx context.Context, c im.Connection, group string) im.Answer {
	var done bool
	if err := t.call(ctx, string(c.Credential), "leaveChat", map[string]string{"chat_id": group}, &done); err != nil {
		if answer := failed(err, "leaveChat"); answer.Reason != im.ReasonBlocked {
			return answer
		}
	}
	return im.Answer{Outcome: im.Sent}
}

// HearsGroups asks whether the privacy mode of the bot is off. A bot that is an
// administrator of a group is given all of that one in any case, of which this says
// nothing.
func (t *Telegram) HearsGroups(ctx context.Context, c im.Connection) (bool, error) {
	var me user
	if err := t.call(ctx, string(c.Credential), "getMe", nil, &me); err != nil {
		return false, trouble(err)
	}
	return me.Hears, nil
}
