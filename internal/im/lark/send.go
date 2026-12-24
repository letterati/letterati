package lark

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/wire"
)

const (
	// maxText is how long a text may be as size counts it. Lark takes 30 KB for the
	// whole request, and the rest is for what is around the text.
	maxText = 29_000
	// repeat is for how long Lark knows a key: an hour from when it got it, so that
	// an answer that took its time is no matter.
	repeat = 59 * time.Minute
	system = "⚙️ System"
)

// Limits of a message.
func (l *Lark) Limits() im.Limits { return im.Limits{Text: maxText, Size: size, Repeat: repeat} }

// size is how many bytes a text is at most in the request: as JSON within JSON,
// after im.Paragraphs.
func size(s string) int {
	n := 0
	for _, r := range s {
		switch {
		case r == '"', r == '\\':
			n += 4 // \\\"
		case r == '\n':
			n += 6 // \\n, and perhaps another
		case r == '!', r == '<':
			n += 5 // with \\\\ in the way of what it could begin
		case r < ' ', r == '\u2028', r == '\u2029', r == utf8.RuneError:
			n += 7 // \\u0007
		default:
			n += utf8.RuneLen(r)
		}
	}
	return n
}

// blocked says that the user cannot be written to: they stopped the bot, are not
// in the organisation any more, or the app is not for them.
var blocked = []int{230002, 230013, 230029, 230034, 230035, 230038, 230053, 232009, 99992351, 99992361}

// Send sends what an agent says as a post in Markdown, with its lists, tables and
// code as they are. When Lark does not want it so, it is sent once more as plain
// text: nothing came of the first.
func (l *Lark) Send(ctx context.Context, c im.Connection, m im.Outgoing) im.Answer {
	a, err := l.app(c)
	if err != nil {
		return im.Answer{Outcome: im.NotNow}
	}
	title, piece, plain := "", map[string]string{"tag": "md", "text": im.Paragraphs(m.Text)}, m.Text
	if m.System {
		title, piece, plain = system, map[string]string{"tag": "text", "text": m.Text}, system+"\n"+m.Text
	}
	post := map[string]any{"content": [][]any{{piece}}}
	if title != "" {
		post["title"] = title
	}
	// The language is only a name here: there is one version, which everybody sees.
	answer := l.send(ctx, a, m, "post", map[string]any{"zh_cn": post})
	if answer.Outcome == im.Refused && answer.Reason == im.ReasonRejected {
		// A text may call people as well.
		answer = l.send(ctx, a, m, "text", map[string]string{"text": strings.ReplaceAll(plain, "<at ", "< at ")})
	}
	if answer.Outcome == im.Refused {
		// An app that waits to be allowed, or is switched off, is refused in one way
		// or another. That is not the end of it.
		if _, err := l.stands(ctx, a); err != nil {
			if _, ok := errors.AsType[*im.Trouble](err); ok {
				return im.Answer{Outcome: im.NotNow}
			}
		}
	}
	return answer
}

func (l *Lark) send(ctx context.Context, a *app, m im.Outgoing, kind string, content any) im.Answer {
	raw, err := encode(content)
	if err != nil {
		return im.Answer{Outcome: im.Refused, Reason: im.ReasonRejected}
	}
	// A key may have fifty characters, and must not come with another content.
	sum := sha256.Sum256([]byte(kind + " " + a.id + " " + m.Key))
	var sent struct {
		Data struct {
			ID   string `json:"message_id"`
			Chat string `json:"chat_id"`
		} `json:"data"`
	}
	err = l.call(ctx, a, http.MethodPost, "/open-apis/im/v1/messages", url.Values{"receive_id_type": {"open_id"}}, map[string]string{
		"receive_id": m.To, "msg_type": kind, "content": string(raw), "uuid": hex.EncodeToString(sum[:16]),
	}, &sent)
	if err == nil {
		a.know(sent.Data.Chat)
		return im.Answer{Outcome: im.Sent, ID: sent.Data.ID, Cursor: place{chat: sent.Data.Chat}.String()}
	}
	r, ok := errors.AsType[*refusal](err)
	_, never := errors.AsType[wire.Unheard](err)
	switch {
	case ok && r.Code == 230049:
		// It is just being sent, from an earlier try.
		return im.Answer{Outcome: im.Unknown}
	case ok && slices.Contains(blocked, r.Code):
		return im.Answer{Outcome: im.Refused, Reason: im.ReasonBlocked, Detail: r.detail()}
	case never, ok && (r.passes() || slices.Contains(credentials, r.Code) || slices.Contains(disabled, r.Code) || slices.Contains(unready, r.Code)):
		answer := im.Answer{Outcome: im.NotNow}
		if ok {
			answer.After = r.After
		}
		return answer
	case !ok:
		return im.Answer{Outcome: im.Unknown}
	}
	return im.Answer{Outcome: im.Refused, Reason: im.ReasonRejected, Detail: r.detail()}
}
