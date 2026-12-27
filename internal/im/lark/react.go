package lark

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
)

// A reaction is one of Lark's own pictures there, by its name (emoji_type). signs are those
// of its list that show what an emoji shows
// (https://open.feishu.cn/document/server-docs/im-v1/message-reaction/emojis-introduce),
// as far as one can tell by looking at them: the names mislead at times. Some emoji are
// there twice; then the first is the one that is put on a message.
var signs = strings.Fields("OK=👌 THUMBSUP=👍 THANKS=🙏 MUSCLE=💪 FINGERHEART=🫰 APPLAUSE=👏 FISTBUMP=👊 SMILE=🙂 BLUSH=😁 LAUGH=😆 SMIRK=😏 LOL=😂 FACEPALM=🤦 LOVE=🥰 " +
	"WINK=😜 PROUD=😎 THINKING=🤔 SOB=😭 CRY=😢 HAUGHTY=😠 JOYFUL=😄 WOW=🤩 YEAH=✌\ufe0f EMBARRASSED=😅 KISS=😚 SMOOCH=😘 DROOL=😍 MONEY=🤑 XBLUSH=😳 " +
	"SILENT=🤐 WAVE=👋 WHAT=❓ SHY=😊 DIZZY=😵\u200d💫 CHUCKLE=🤭 WAIL=😭 WHIMPER=🥺 HUG=🤗 BLUBBER=😢 HUSKY=🙄 SHHH=🤫 SMUG=😒 ANGRY=😡 SHOCKED=😲 " +
	"TERROR=😱 SKULL=💀 SWEAT=😓 SLEEP=😴 DROWSY=😪 YAWN=🥱 SICK=😷 PUKE=🤮 HEADSET=🎧 MeMeMe=🙋 Sigh=😮\u200d💨 Lemon=🍋 SHAKE=🤝 UPPERLEFT=👆 " +
	"ThumbsDown=👎 EYESCLOSED=🙈 CALF=🐮 BEAR=🐻 BULL=🐂 RAINBOWPUKE=🌈 ROSE=🌹 HEART=❤\ufe0f PARTY=🎉 LIPS=👄 BEER=🍺 CAKE=🎂 GIFT=🎁 CUCUMBER=🥒 " +
	"Drumstick=🍗 Pepper=🌶\ufe0f BubbleTea=🧋 Coffee=☕ CheckMark=✅ CrossMark=❌ Hundred=💯 AWESOMEN=🆒 Pin=📌 Alarm=⏰ Loudspeaker=📢 Trophy=🏆 " +
	"Fire=🔥 BOMB=💣 Music=🎵 XmasTree=🎄 Snowman=⛄ FIREWORKS=🎆 REDPACKET=🧧 FIRECRACKER=🧨 HEARTBROKEN=💔 POOP=💩 " +
	"StatusFlashOfInspiration=💡 18X=🔞 CLEAVER=🔪 Soccer=⚽ Basketball=🏀 GeneralDoNotDisturb=🔕 Status_PrivateMessage=💬 " +
	"GeneralInMeetingBusy=📅 StatusReading=📖 StatusInFlight=✈\ufe0f GeneralBusinessTrip=🧳 GeneralWorkFromHome=🏠 StatusEnjoyLife=🏖\ufe0f " +
	"GeneralTravellingCar=🚗 StatusBus=🚌 GeneralSun=🌞 GeneralMoonRest=🌙 Mooncake=🥮 JubilantRabbit=🐰 TV=📺 Movie=🎬 Pumpkin=🎃 " +
	"BeamingFace=😄 Delighted=😊 ColdSweat=😰 FullMoonFace=🌝 Partying=🥳 ThanksFace=🙏 SaluteFace=🫡 Shrug=🤷 ClownFace=🤡 HappyDragon=🐲")

// typed is the emoji that a picture stands for, and types the picture for an emoji without
// U+FE0F.
var typed, types = func() (map[string]string, map[string]string) {
	typed, types := map[string]string{}, map[string]string{}
	for _, s := range signs {
		name, emoji, _ := strings.Cut(s, "=")
		typed[name] = emoji
		if bare := events.BareEmoji(emoji); types[bare] == "" {
			types[bare] = name
		}
	}
	return typed, types
}()

func reacts(emoji string) bool { return types[events.BareEmoji(emoji)] != "" }

// The events of reactions.
const (
	reactionPut  = "im.message.reaction.created_v1"
	reactionGone = "im.message.reaction.deleted_v1"
)

const (
	// noSign says that there is no such picture, which may be so on Lark where Feishu has it,
	// and putting that the same is just being done, from an earlier try.
	noSign  = 231001
	putting = 231015
	// perPage is how many reactions are read at once, and maxPages how often for one message.
	perPage  = 50
	maxPages = 20
)

// These say of a reaction that the message it is on is not there any more, that it is not
// there itself or not the app's to take away, and that the app is not where the message is.
var (
	noMessage = []int{230110, 231003, 231005}
	noneThere = []int{231001, 231007, 231010, 231011}
	notInside = []int{231002, 231004, 231008}
)

// reaction is one as Lark gives it: each picture that somebody has on a message is one of
// its own.
type reaction struct {
	ID       string `json:"reaction_id"`
	Operator struct {
		ID   string `json:"operator_id"`
		Type string `json:"operator_type"`
	} `json:"operator"`
}

// React puts one on a message, and takes the one away that was there before. In this order
// the message is at no time without one, and what became of the new one is known first.
func (l *Lark) React(ctx context.Context, c im.Connection, r im.Reaction) im.Answer {
	a, err := l.app(c)
	if err != nil {
		return im.Answer{Outcome: im.NotNow}
	}
	return l.unlessWaiting(ctx, a, l.react(ctx, a, r))
}

func (l *Lark) react(ctx context.Context, a *app, r im.Reaction) im.Answer {
	path := "/open-apis/im/v1/messages/" + url.PathEscape(r.Message) + "/reactions"
	is := ""
	if r.Emoji != "" {
		sign := types[events.BareEmoji(r.Emoji)]
		if sign == "" {
			return im.Answer{Outcome: im.Refused, Reason: im.ReasonEmoji}
		}
		var err error
		if r.Again {
			// Nowhere does it say what comes of the same one twice.
			if is, err = l.own(ctx, a, path, sign); err != nil {
				return notReacted(err)
			}
		}
		if is == "" {
			var put struct {
				Data reaction `json:"data"`
			}
			body := map[string]any{"reaction_type": map[string]string{"emoji_type": sign}}
			if err := l.call(ctx, a, http.MethodPost, path, nil, body, &put); err != nil {
				return notReacted(err)
			}
			is = put.Data.ID
		}
	}
	if r.Had == "" || r.Had == is {
		return im.Answer{Outcome: im.Sent, ID: is}
	}
	var gone struct{}
	err := l.call(ctx, a, http.MethodDelete, path+"/"+url.PathEscape(r.Had), nil, nil, &gone)
	if no, ok := errors.AsType[*refusal](err); err == nil || ok && (slices.Contains(noneThere, no.Code) || slices.Contains(noMessage, no.Code)) {
		return im.Answer{Outcome: im.Sent, ID: is}
	}
	answer := notReacted(err)
	switch {
	case is == "":
	case answer.Outcome == im.Refused:
		// The new one is there, and both are seen.
		return im.Answer{Outcome: im.Sent, ID: is}
	default:
		answer.Outcome = im.Unknown // it must not be put there once more
	}
	return answer
}

// own finds a picture of the app's own on a message; empty when there is none.
func (l *Lark) own(ctx context.Context, a *app, path, sign string) (string, error) {
	params := url.Values{"reaction_type": {sign}, "page_size": {strconv.Itoa(perPage)}}
	for range maxPages {
		var got struct {
			Data struct {
				Items []reaction `json:"items"`
				More  bool       `json:"has_more"`
				Token string     `json:"page_token"`
			} `json:"data"`
		}
		if err := l.call(ctx, a, http.MethodGet, path, params, nil, &got); err != nil {
			return "", err
		}
		for _, one := range got.Data.Items {
			if one.Operator.Type == "app" && one.Operator.ID == a.id {
				return one.ID, nil
			}
		}
		if !got.Data.More || got.Data.Token == "" {
			break
		}
		params.Set("page_token", got.Data.Token)
	}
	return "", nil
}

// notReacted is what an error says about a reaction.
func notReacted(err error) im.Answer {
	if r, ok := errors.AsType[*refusal](err); ok {
		switch {
		case r.Code == unallowed:
			// An app that was made before that was asked for has no such permission.
			return im.Answer{Outcome: im.Refused, Reason: im.ReasonUnallowed}
		case r.Code == noSign:
			return im.Answer{Outcome: im.Refused, Reason: im.ReasonEmoji}
		case slices.Contains(noMessage, r.Code):
			return im.Answer{Outcome: im.Refused, Reason: im.ReasonOriginal}
		case slices.Contains(notInside, r.Code):
			return im.Answer{Outcome: im.Refused, Reason: im.ReasonBlocked, Detail: r.detail()}
		case r.Code == putting:
			return im.Answer{Outcome: im.Unknown}
		}
	}
	return failed(err)
}

// reacted is what the event of a reaction tells: one picture that somebody put on a message or
// took back. It does not tell in which chat that is, nor whether it is a group, so internal/im
// finds the conversation by the message. What an app does is not taken in: Letterati knows of
// that of its agents itself, and hears no other bots.
type reacted struct {
	Message string `json:"message_id"`
	Sign    struct {
		Type string `json:"emoji_type"`
	} `json:"reaction_type"`
	By   string `json:"operator_type"`
	User ids    `json:"user_id"`
	At   string `json:"action_time"`
}

func (r *receiver) reacted(ctx context.Context, id string, e reacted, removed bool) error {
	if e.By != "user" || e.User.Open == "" || e.Message == "" || e.Sign.Type == "" {
		return nil
	}
	at, err := strconv.ParseInt(e.At, 10, 64)
	if err != nil {
		return nil // it cannot be told what came first
	}
	from := im.Person{ID: e.User.Open}
	if e.User.Open != r.app.User {
		known := r.people[e.User.Open]
		from.Key, from.Name = cmp.Or(e.User.Union, known.union, r.app.id+":"+e.User.Open), known.name
	}
	// A picture that no emoji shows is written as in a text (content.go).
	emoji := cmp.Or(typed[e.Sign.Type], "["+e.Sign.Type+"]")
	return r.take(ctx, []im.Incoming{{
		ID: "react:" + id, At: time.UnixMilli(at), From: from,
		Reacted: &im.Reacted{Message: e.Message, All: []string{emoji}, Changed: true, Removed: removed},
	}}, r.at.String())
}
