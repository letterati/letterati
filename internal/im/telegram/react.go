package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
)

// reactions are the emoji that can be put on a message, as the Bot API lists them
// (https://core.telegram.org/bots/api#reactiontypeemoji): without U+FE0F, which may be
// there. U+200D may not be missing.
var reactions = strings.Fields("❤ 👍 👎 🔥 🥰 👏 😁 🤔 🤯 😱 🤬 😢 🎉 🤩 🤮 💩 🙏 👌 🕊 🤡 🥱 🥴 😍 🐳 ❤\u200d🔥 🌚 🌭 💯 🤣 ⚡ 🍌 🏆 💔 🤨 😐 🍓 🍾 💋 🖕 😈 😴 " +
	"😭 🤓 👻 👨\u200d💻 👀 🎃 🙈 😇 😨 🤝 ✍ 🤗 🫡 🎅 🎄 ☃ 💅 🤪 🗿 🆒 💘 🙉 🦄 😘 💊 🙊 😎 👾 🤷\u200d♂ 🤷 🤷\u200d♀ 😡")

func reacts(emoji string) bool { return events.HasEmoji(reactions, emoji) }

// React sets the one reaction that a bot can have on a message. Telegram takes the same
// one again, and that none is there to be taken back, for done.
func (t *Telegram) React(ctx context.Context, c im.Connection, r im.Reaction) im.Answer {
	chat, id, _ := strings.Cut(r.Message, ":")
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || chat != r.To {
		return im.Answer{Outcome: im.Refused, Reason: im.ReasonOriginal}
	}
	is := []map[string]string{}
	if r.Emoji != "" {
		one := map[string]string{"type": "emoji", "emoji": events.BareEmoji(r.Emoji)}
		if id, _, ok := events.CustomEmoji(r.Emoji); ok {
			one = map[string]string{"type": "custom_emoji", "custom_emoji_id": id}
		}
		is = append(is, one)
	}
	var done bool
	err = t.call(ctx, string(c.Credential), "setMessageReaction", map[string]any{"chat_id": r.To, "message_id": n, "reaction": is}, &done)
	if err == nil {
		return im.Answer{Outcome: im.Sent}
	}
	if no, ok := errors.AsType[*refusal](err); ok && no.Code == http.StatusBadRequest {
		switch {
		case strings.Contains(no.Description, "to react not found"):
			return im.Answer{Outcome: im.Refused, Reason: im.ReasonOriginal}
		case strings.Contains(no.Description, "REACTION_INVALID"): // also where a group allows only some
			return im.Answer{Outcome: im.Refused, Reason: im.ReasonEmoji}
		}
	}
	return failed(err, "setMessageReaction")
}

// reacted reads that somebody changed what they have on a message. Telegram tells all that
// they have there then, in no order. It reports false when none of it is an emoji, such as a
// star that somebody has paid for. Of a custom emoji it tells the id alone.
func reacted(update int64, raw json.RawMessage) (im.Incoming, bool) {
	var m struct {
		Chat chat  `json:"chat"`
		ID   int64 `json:"message_id"`
		User user  `json:"user"`
		As   *chat `json:"actor_chat"`
		Date int64 `json:"date"`
		New  []struct {
			Type  string `json:"type"`
			Emoji string `json:"emoji"`
			ID    string `json:"custom_emoji_id"`
		} `json:"new_reaction"`
	}
	if json.Unmarshal(raw, &m) != nil || m.User.ID == 0 && m.As == nil {
		return im.Incoming{}, false
	}
	in := im.Incoming{
		ID: fmt.Sprintf("react:%d", update), At: time.Unix(m.Date, 0), In: m.Chat.group(), From: speaker(m.User, m.As),
		Reacted: &im.Reacted{Message: fmt.Sprintf("%d:%d", m.Chat.ID, m.ID)},
	}
	if in.In == nil && (m.Chat.Type != "private" || m.Chat.ID != m.User.ID) {
		return im.Incoming{}, false
	}
	for _, one := range m.New {
		switch {
		case one.Type == "emoji":
			in.Reacted.All = append(in.Reacted.All, one.Emoji)
		case one.Type == "custom_emoji" && events.IsEmojiID(one.ID):
			in.Reacted.All = append(in.Reacted.All, events.EmojiTag(one.ID, ""))
		}
	}
	return in, len(in.Reacted.All) > 0 || len(m.New) == 0
}
