package lark

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/letterati/letterati/internal/events"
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
	system = "Letterati"
	// How big a file and a picture may be, in bytes, and how long the sides of a
	// picture, and of one that moves.
	maxFile    = 30 << 20
	maxPicture = 10 << 20
	maxSide    = 12_000
	maxMoving  = 2_000
)

// Limits of a message.
func (l *Lark) Limits() im.Limits {
	return im.Limits{Text: maxText, Size: size, Repeat: repeat, Takes: func(f events.File) bool { return f.Size > 0 && f.Size <= maxFile }, Reacts: reacts, Stickers: func(string) bool { return false }}
}

// CustomEmoji knows of none: there are no such things on Lark that an app could tell of.
func (*Lark) CustomEmoji(context.Context, im.Connection, []string) ([]im.Attachment, error) {
	return nil, nil
}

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

// original says that what a message is a reply to is not there any more: it was taken
// back, cannot be seen, was deleted, or is about to be.
var original = []int{230011, 230050, 230110, 230111}

// Send sends what an agent says as a post in Markdown, with its lists, tables and
// code as they are. When Lark does not want it so, it is sent once more as plain
// text: nothing came of the first.
func (l *Lark) Send(ctx context.Context, c im.Connection, m im.Outgoing) im.Answer {
	a, err := l.app(c)
	if err != nil {
		return im.Answer{Outcome: im.NotNow}
	}
	send := l.words
	if m.File != nil {
		send = l.file
	}
	return l.unlessWaiting(ctx, a, send(ctx, a, m))
}

// unlessWaiting is an answer, unless it refuses something only for how the app stands: one
// that waits to be allowed, or is switched off, is refused in one way or another, and that
// is not the end of it.
func (l *Lark) unlessWaiting(ctx context.Context, a *app, answer im.Answer) im.Answer {
	if answer.Outcome == im.Refused {
		if _, err := l.stands(ctx, a); err != nil {
			if _, ok := errors.AsType[*im.Trouble](err); ok {
				return im.Answer{Outcome: im.NotNow}
			}
		}
	}
	return answer
}

func rejected(a im.Answer) bool { return a.Outcome == im.Refused && a.Reason == im.ReasonRejected }

func (l *Lark) words(ctx context.Context, a *app, m im.Outgoing) im.Answer {
	title, piece, plain := "", map[string]string{"tag": "md", "text": im.Paragraphs(m.Text)}, m.Text
	if m.System {
		title, piece, plain = system, map[string]string{"tag": "text", "text": m.Text}, system+"\n"+m.Text
	}
	post := map[string]any{"content": [][]any{{piece}}}
	if m.System && len(m.Doors) > 0 {
		piece["text"] = m.Without
		lines := [][]any{{piece}}
		for _, d := range m.Doors {
			lines = append(lines, []any{map[string]string{"tag": "a", "text": d.Label, "href": d.URL}})
		}
		post["content"] = lines
	}
	if title != "" {
		post["title"] = title
	}
	// The language is only a name here: there is one version, which everybody sees.
	answer := l.send(ctx, a, m, "post", map[string]any{"zh_cn": post})
	if rejected(answer) {
		// A text may call people as well.
		answer = l.send(ctx, a, m, "text", map[string]string{"text": strings.ReplaceAll(plain, "<at ", "< at ")})
	}
	return answer
}

// file sends a picture as one that is seen in the chat, a voice message as one, and anything
// else as a file; so too a picture that Lark does not want so.
func (l *Lark) file(ctx context.Context, a *app, m im.Outgoing) im.Answer {
	if m.File.Voice == events.VoiceSaid {
		return l.upload(ctx, a, m, "audio")
	}
	side := maxSide
	if m.File.Type == "image/gif" {
		side = maxMoving
	}
	if f := m.File; f.Width > 0 && int(max(f.Width, f.Height)) <= side && f.Size <= maxPicture {
		if answer := l.upload(ctx, a, m, "image"); !rejected(answer) {
			return answer
		}
	}
	return l.upload(ctx, a, m, "file")
}

// upload gives Lark a file, and sends what it is called there then, as a message of a kind:
// an image, a file, or audio, which is a file too but for its message.
func (l *Lark) upload(ctx context.Context, a *app, m im.Outgoing, kind string) im.Answer {
	form, as := wire.Form{File: "file", Name: m.File.Name, Size: m.File.Size, Open: m.File.Open}, "file"
	switch kind {
	case "image":
		form.File, as = "image", "image"
		form.Fields = map[string]string{"image_type": "message"}
	case "audio":
		// Without its length it is shown as one of no seconds.
		form.Fields = map[string]string{"file_type": "opus", "file_name": m.File.Name, "duration": strconv.FormatInt(m.File.Length, 10)}
	default:
		// Any other type would have to be sent as another kind of message.
		form.Fields = map[string]string{"file_type": "stream", "file_name": m.File.Name}
	}
	path := "/open-apis/im/v1/" + as + "s"
	if key := kind + " " + m.Key; a.sending != key {
		var got struct {
			Data struct {
				Image string `json:"image_key"`
				File  string `json:"file_key"`
			} `json:"data"`
		}
		if err := l.call(ctx, a, http.MethodPost, path, nil, form, &got); err != nil {
			if r, ok := errors.AsType[*refusal](err); ok && r.Code == unallowed {
				return im.Answer{Outcome: im.Refused, Reason: im.ReasonUnallowed}
			}
			answer := failed(err)
			if answer.Outcome == im.Unknown {
				// Lark may have the file, but the user does not.
				answer.Outcome = im.NotNow
			}
			return answer
		}
		a.sending, a.uploaded = key, cmp.Or(got.Data.Image, got.Data.File)
	}
	return l.send(ctx, a, m, kind, map[string]string{as + "_key": a.uploaded})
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
	path, params := "/open-apis/im/v1/messages", url.Values{"receive_id_type": {"open_id"}}
	if m.Group {
		params.Set("receive_id_type", "chat_id")
	}
	body := map[string]any{"receive_id": m.To, "msg_type": kind, "content": string(raw), "uuid": hex.EncodeToString(sum[:16])}
	if to := cmp.Or(m.ReplyTo, m.Topic); to != "" {
		// It goes to the chat that the other message is in, and to its topic. There is no
		// other way to one than a reply to what it began with.
		path, params = path+"/"+url.PathEscape(to)+"/reply", nil
		delete(body, "receive_id")
		if m.ReplyTo == "" {
			body["reply_in_thread"] = true
		}
	}
	err = l.call(ctx, a, http.MethodPost, path, params, body, &sent)
	if err == nil {
		answer := im.Answer{Outcome: im.Sent, ID: sent.Data.ID}
		if m.Group {
			a.say(sent.Data.ID)
		}
		if m.To == a.User { // the chats with others are known from what they write
			a.know(sent.Data.Chat)
			answer.Cursor = places{place: place{chat: sent.Data.Chat}}.String()
		}
		return answer
	}
	answer := failed(err)
	if answer.Reason == im.ReasonOriginal && m.ReplyTo == "" {
		// The agent has replied to nothing: it is the topic that is not there any more.
		r, _ := errors.AsType[*refusal](err)
		answer.Reason, answer.Detail = im.ReasonRejected, r.detail()
	}
	return answer
}

// failed is what an error says about something that was to be sent.
func failed(err error) im.Answer {
	r, ok := errors.AsType[*refusal](err)
	_, never := errors.AsType[wire.Unheard](err)
	switch {
	case ok && r.Code == 230049:
		// It is just being sent, from an earlier try.
		return im.Answer{Outcome: im.Unknown}
	case ok && slices.Contains(blocked, r.Code):
		return im.Answer{Outcome: im.Refused, Reason: im.ReasonBlocked, Detail: r.detail()}
	case ok && slices.Contains(original, r.Code):
		return im.Answer{Outcome: im.Refused, Reason: im.ReasonOriginal}
	case never, ok && (r.passes() || r.ofApp()):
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
