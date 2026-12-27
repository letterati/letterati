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
	plain := map[string]any{"chat_id": m.To, "text": m.Text}
	rich := map[string]any{"chat_id": m.To, "rich_message": map[string]any{"markdown": im.Paragraphs(m.Text)}}
	if reply != nil {
		plain["reply_parameters"], rich["reply_parameters"] = reply, reply
	}
	if topic := topicOf(m); topic != "" {
		plain["message_thread_id"], rich["message_thread_id"] = topic, topic
	}
	if m.System {
		plain["text"] = "<b>Letterati</b>\n<blockquote>" + html.EscapeString(m.Text) + "</blockquote>"
		plain["parse_mode"] = "HTML"
		// Telegram makes links of file names such as notes.md, and would show
		// whatever site there is.
		plain["link_preview_options"] = map[string]any{"is_disabled": true}
		return t.send(ctx, c, "sendMessage", plain)
	}
	answer := t.send(ctx, c, "sendRichMessage", rich)
	if rejected(answer) {
		answer = t.send(ctx, c, "sendMessage", plain)
	}
	return answer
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

// file sends a picture as one that is seen in the chat, or that moves there, and
// anything else as a file; so too a picture that Telegram does not want so.
func (t *Telegram) file(ctx context.Context, c im.Connection, m im.Outgoing, reply map[string]int64) im.Answer {
	f, fields := m.File, map[string]string{"chat_id": m.To}
	if reply != nil {
		raw, _ := json.Marshal(reply) // numbers always encode
		fields["reply_parameters"] = string(raw)
	}
	if topic := topicOf(m); topic != "" {
		fields["message_thread_id"] = topic
	}
	as := func(method, field string) im.Answer {
		return t.send(ctx, c, method, wire.Form{Fields: fields, File: field, Name: f.Name, Size: f.Size, Open: f.Open})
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

func (t *Telegram) send(ctx context.Context, c im.Connection, method string, params any) im.Answer {
	var sent struct {
		ID   int64 `json:"message_id"`
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
	}
	if err := t.call(ctx, string(c.Credential), method, params, &sent); err != nil {
		return failed(err, method)
	}
	return im.Answer{Outcome: im.Sent, ID: fmt.Sprintf("%d:%d", sent.Chat.ID, sent.ID)}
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
