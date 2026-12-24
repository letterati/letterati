package im

import "strings"

// What the core itself says on a platform. No model reads these, so they are not
// in internal/prompt; they are in the language an agent is spoken to in, which is
// that of the Web UI.
const (
	sayPaired    = "paired"
	sayLinkOver  = "link_over"
	sayOnlyWords = "only_words"
	// sayTrouble is followed by the kind of a model's error.
	sayTrouble = "trouble_"
)

var said = map[string]map[string]string{
	"en": {
		sayPaired:    "Paired with {agent}. What you write here is part of your main conversation with {agent}, the same one as in Letterati on the web. Only text gets across.",
		sayLinkOver:  "This link has been used already, or is too old. A new one can be made in Letterati, under Administration → Messaging.",
		sayOnlyWords: "This was not passed on to {agent}. Only text you write yourself gets across for now, no pictures, files, voice messages or forwarded messages.",

		sayTrouble:                   "{agent} cannot answer: something went wrong. It tries again by itself. Letterati on the web shows more.",
		sayTrouble + "not_connected": "{agent} cannot answer: no model is chosen. One can be chosen in Letterati, under Administration → Models. {agent} answers after that.",
		sayTrouble + "auth":          "{agent} cannot answer: the model provider refuses the key or the login. It can be entered again in Letterati, under Administration → Models. {agent} answers after that.",
		sayTrouble + "limit":         "{agent} cannot answer: the allowance or the credit with the model provider is used up. It tries again by itself.",
		sayTrouble + "rate_limited":  "{agent} cannot answer yet: the model provider takes no more requests at the moment. It tries again by itself.",
		sayTrouble + "unavailable":   "{agent} cannot answer yet: the model provider cannot be reached. It tries again by itself.",
	},
	"zh-Hans": {
		sayPaired:    "已与 {agent} 配对。在这里写的话，和网页上你们的主对话是同一个对话。只能传文字。",
		sayLinkOver:  "这个链接已经用过，或者过期了。可以在 Letterati 的「管理后台 → IM」里重新生成。",
		sayOnlyWords: "这条没有传给 {agent}。目前只能传你自己写的文字，图片、文件、语音和转发的消息都不行。",

		sayTrouble:                   "{agent} 现在回答不了：出了问题。它会自己再试，网页上有详细情况。",
		sayTrouble + "not_connected": "{agent} 现在回答不了：还没有选模型。在 Letterati 的「管理后台 → 模型」里选好以后，它就会回答。",
		sayTrouble + "auth":          "{agent} 现在回答不了：模型服务不接受现在的密钥或登录。在 Letterati 的「管理后台 → 模型」里重新连接以后，它就会回答。",
		sayTrouble + "limit":         "{agent} 现在回答不了：模型服务的额度用完了。它会自己再试。",
		sayTrouble + "rate_limited":  "{agent} 暂时回答不了：模型服务现在不接受更多请求。它会自己再试。",
		sayTrouble + "unavailable":   "{agent} 暂时回答不了：连不上模型服务。它会自己再试。",
	},
}

func words(language, what, agent string) string {
	in := said[language]
	if in == nil {
		in = said["en"]
	}
	text := in[what]
	if text == "" {
		text = in[sayTrouble]
	}
	return strings.ReplaceAll(text, "{agent}", agent)
}
