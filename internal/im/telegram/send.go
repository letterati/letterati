package telegram

import (
	"context"
	"errors"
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
	plain := map[string]any{"chat_id": m.To, "text": m.Text}
	if m.System {
		plain["text"] = "<b>⚙️ System</b>\n<blockquote>" + html.EscapeString(m.Text) + "</blockquote>"
		plain["parse_mode"] = "HTML"
		// Telegram makes links of file names such as notes.md, and would show
		// whatever site there is.
		plain["link_preview_options"] = map[string]any{"is_disabled": true}
		return t.send(ctx, c, "sendMessage", plain)
	}
	answer := t.send(ctx, c, "sendRichMessage", map[string]any{"chat_id": m.To, "rich_message": map[string]any{"markdown": im.Paragraphs(m.Text)}})
	if answer.Outcome == im.Refused && answer.Reason == im.ReasonRejected {
		answer = t.send(ctx, c, "sendMessage", plain)
	}
	return answer
}

func (t *Telegram) send(ctx context.Context, c im.Connection, method string, params map[string]any) im.Answer {
	var sent struct {
		ID int64 `json:"message_id"`
	}
	err := t.call(ctx, string(c.Credential), method, params, &sent)
	if err == nil {
		return im.Answer{Outcome: im.Sent, ID: strconv.FormatInt(sent.ID, 10)}
	}
	r, ok := errors.AsType[*refusal](err)
	if !ok {
		if _, never := errors.AsType[wire.Unheard](err); never {
			return im.Answer{Outcome: im.NotNow}
		}
		return im.Answer{Outcome: im.Unknown}
	}
	no := im.Answer{Outcome: im.Refused, Reason: im.ReasonRejected, Detail: r.Description}
	switch {
	case r.Code == http.StatusForbidden, r.Code == http.StatusBadRequest && strings.Contains(r.Description, "chat not found"):
		no.Reason = im.ReasonBlocked
	case r.Code == http.StatusTooManyRequests, r.Code >= 500, r.Code == http.StatusUnauthorized:
		return im.Answer{Outcome: im.NotNow, After: time.Duration(r.Parameters.RetryAfter) * time.Second}
	case r.Code == http.StatusNotFound && method == "sendMessage":
		// Every bot can do this, so it is the token that is not known. A Bot API
		// server that is not new may not know the other.
		return im.Answer{Outcome: im.NotNow}
	}
	return no
}
