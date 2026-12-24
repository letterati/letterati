package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/letterati/letterati/internal/im"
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
			if m, ok := incoming(u.Message); ok {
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

// incoming reads a message that somebody wrote to the bot alone. It reports false
// for everything else.
func incoming(raw json.RawMessage) (im.Incoming, bool) {
	var m struct {
		ID   int64 `json:"message_id"`
		Date int64 `json:"date"`
		From user  `json:"from"`
		Chat struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
		Text    string          `json:"text"`
		Group   string          `json:"media_group_id"`
		Forward json.RawMessage `json:"forward_origin"`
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
	if m.Forward != nil || m.Text == "" {
		in.Text, in.Other = "", true
		return in, m.Forward != nil || slices.ContainsFunc(contents, func(name string) bool { return has[name] != nil })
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
