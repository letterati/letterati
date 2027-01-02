package im

import (
	"strings"

	"github.com/letterati/letterati/internal/events"
)

// What the core itself says on a platform. No model reads these, so they are not
// in internal/prompt; they are in the language of the agent's instructions, whatever
// that of the Web UI is.
const (
	sayPaired   = "paired"
	sayLinkOver = "link_over"
	// What did not get to the agent: something that is neither words nor a file, or
	// a file that is too big for the platform, too big for the core, or could not be
	// fetched.
	sayOther      = "other"
	sayTooBig     = "too_big"
	sayTooBigHere = "too_big_here"
	sayLost       = "lost"
	// sayPaused answers the user for an agent they have paused, and sayParted for
	// one they have said goodbye to.
	sayPaused = "paused"
	sayParted = "parted"
	// sayToAndFro is of an agent that keeps passing on between two of its conversations.
	sayToAndFro = "to_and_fro"
	// sayInvited is of an agent that the user has brought into a group.
	sayInvited = "invited"
	// sayKeyAdded and sayKeyDeleted are of a passkey, with which one logs in.
	sayKeyAdded   = "passkey_added"
	sayKeyDeleted = "passkey_deleted"
	// sayOpen is on a button that opens a room.
	sayOpen = "open"
	// sayToEnter is of something that an agent asks the user to enter, and sayEnter on the
	// button that opens the page for it. Without an address to open it is sayToEnterWeb.
	sayToEnter    = "to_enter"
	sayToEnterWeb = "to_enter_web"
	sayEnter      = "enter"
	// sayFiles is followed by the names of the files, with sayAnd between them.
	sayFiles = "files"
	sayAnd   = "and"
	// sayTrouble is followed by the kind of a model's error.
	sayTrouble = "trouble_"
)

var said = map[string]map[string]string{
	"en": {
		sayPaired:     "Paired with {agent}. What you write here is part of your main conversation with {agent}, the same one as in Letterati on the web.",
		sayLinkOver:   "This link has been used already, or is too old. A new one can be made in Letterati, under Administration → {agent} → Messaging.",
		sayOther:      "This was not passed on to {agent}. Only text, pictures, stickers, files and voice messages get across, no bundles of forwarded messages and the like.",
		sayTooBig:     "This was not passed on to {agent}: it is too big to come from here. You can send it in Letterati on the web.",
		sayTooBigHere: "This was not passed on to {agent}: the file is bigger than Letterati takes.",
		sayLost:       "This was not passed on to {agent}: the file could not be fetched. Please send it again.",
		sayPaused:     "This is Letterati, not {agent}, who is paused. What you write here is kept, and {agent} sees it once you press Resume in Letterati on the web.",
		sayParted:     "This is Letterati, not {agent}: the two of you have said goodbye. What you write here does not reach {agent} and is not kept. You can meet again in Letterati on the web, under Administration → {agent}.",
		sayToAndFro:   "{agent} has been passing messages on between two of its conversations for over half an hour, and has not stopped. Letterati does not stop it by itself. Letterati on the web shows more, under Administration → System messages.",
		sayInvited:    "This is Letterati, not {agent}. {agent} is now in the group “{group}”, and is told nothing of what is said there until you allow it: in Letterati on the web, under {agent} → Contacts.",
		sayKeyAdded:   "This is Letterati, not {agent}. The passkey “{passkey}” was added, and Letterati on the web can be opened with it. If that was not you, delete it there under Settings.",
		sayKeyDeleted: "This is Letterati, not {agent}. The passkey “{passkey}” was deleted, and Letterati on the web cannot be opened with it any more.",
		sayOpen:       "Open “{room}”",
		sayToEnter:    "{agent} asks you to enter: {asked}. Do that on the web, not here: what is written here, {agent} can read.",
		sayToEnterWeb: "{agent} asks you to enter: {asked}. Do that in Letterati on the web, not here: what is written here, {agent} can read.",
		sayEnter:      "Enter it",
		sayFiles:      "Sent by {agent}, to be seen in Letterati on the web: ",
		sayAnd:        ", ",

		sayTrouble:                   "{agent} cannot answer: something went wrong. It tries again by itself. Letterati on the web shows more.",
		sayTrouble + "not_connected": "{agent} cannot answer: no model is chosen. One can be chosen in Letterati, under Administration → Models and uses. {agent} answers after that.",
		sayTrouble + "auth":          "{agent} cannot answer: the model provider refuses the key or the login. It can be entered again in Letterati, under Administration → Providers. {agent} answers after that.",
		sayTrouble + "limit":         "{agent} cannot answer: the allowance or the credit with the model provider is used up. It tries again by itself.",
		sayTrouble + "rate_limited":  "{agent} cannot answer yet: the model provider takes no more requests at the moment. It tries again by itself.",
		sayTrouble + "unavailable":   "{agent} cannot answer yet: the model provider cannot be reached. It tries again by itself.",
	},
	"zh-Hans": {
		sayPaired:     "已与 {agent} 配对。在这里写的话，和网页上你们的主对话是同一个对话。",
		sayLinkOver:   "这个链接已经用过，或者过期了。可以在 Letterati 的「管理后台 → {agent} → IM」里重新生成。",
		sayOther:      "这条没有传给 {agent}。只能传文字、图片、贴纸、文件和语音，合并转发的聊天记录这类不行。",
		sayTooBig:     "这条没有传给 {agent}：太大了，从这里传不过去。请到 Letterati 的网页上发。",
		sayTooBigHere: "这条没有传给 {agent}：文件超过了 Letterati 能收的大小。",
		sayLost:       "这条没有传给 {agent}：文件没能取到，请再发一次。",
		sayPaused:     "这是 Letterati，不是 {agent}：{agent} 正在休眠。你在这里写的都会留着，在 Letterati 的网页上结束休眠以后，它会看到。",
		sayParted:     "这是 Letterati，不是 {agent}：你们已经道别了。你在这里写的不会传给它，也不会留着。想重逢，请到 Letterati 网页的「管理后台 → {agent}」。",
		sayToAndFro:   "{agent} 在自己的两个对话之间来回传话，已经超过半小时，还没有停。Letterati 不会自动拦下它。详细情况在 Letterati 网页的「管理后台 → 系统消息」里。",
		sayInvited:    "这是 Letterati，不是 {agent}。{agent} 已经进了群聊“{group}”，在你允许之前，它看不到群里说的话，也不会发言。请到 Letterati 网页的「{agent} → 联系人」里决定。",
		sayKeyAdded:   "这是 Letterati，不是 {agent}。已添加 Passkey“{passkey}”，可以用它登录 Letterati 的网页。如果不是你本人操作，请在网页的「设置」里删除。",
		sayKeyDeleted: "这是 Letterati，不是 {agent}。已删除 Passkey“{passkey}”，不能再用它登录 Letterati 的网页。",
		sayOpen:       "打开“{room}”",
		sayToEnter:    "{agent} 需要你填写：{asked}。请在网页上填写，不要发在这里：发在这里的内容 {agent} 看得到。",
		sayToEnterWeb: "{agent} 需要你填写：{asked}。请到 Letterati 的网页上填写，不要发在这里：发在这里的内容 {agent} 看得到。",
		sayEnter:      "去填写",
		sayFiles:      "{agent} 发了文件，在 Letterati 的网页上看：",
		sayAnd:        "、",

		sayTrouble:                   "{agent} 现在回答不了：出了问题。它会自己再试，网页上有详细情况。",
		sayTrouble + "not_connected": "{agent} 现在回答不了：还没有选模型。在 Letterati 的「管理后台 → 模型与用途」里选好以后，它就会回答。",
		sayTrouble + "auth":          "{agent} 现在回答不了：模型服务不接受现在的密钥或登录。在 Letterati 的「管理后台 → 服务商」里重新连接以后，它就会回答。",
		sayTrouble + "limit":         "{agent} 现在回答不了：模型服务的额度用完了。它会自己再试。",
		sayTrouble + "rate_limited":  "{agent} 暂时回答不了：模型服务现在不接受更多请求。它会自己再试。",
		sayTrouble + "unavailable":   "{agent} 暂时回答不了：连不上模型服务。它会自己再试。",
	},
}

// words fills in what the text names: a group, a passkey, a room or what is asked for, by its name.
func words(language, what, agent, named string) string {
	in := said[language]
	if in == nil {
		in = said["en"]
	}
	text := in[what]
	if text == "" {
		text = in[sayTrouble]
	}
	// At once, so that nothing is put in what a name has in it.
	return strings.NewReplacer("{agent}", agent, "{group}", named, "{passkey}", named, "{room}", named, "{asked}", named).Replace(text)
}

// maxFileName is how many characters of a file's name are shown on a platform.
const maxFileName = 60

// filesLine names files that are only on the web, since the platform does not take
// them. All of them are named, so the names become shorter when the platform would
// not take the line otherwise. At their shortest it is little more than a hundred
// characters long, which every platform takes.
func filesLine(language, agent string, files []events.File, l Limits) string {
	for most := maxFileName; ; most /= 2 {
		names := make([]string, len(files))
		for i, f := range files {
			names[i] = shorter(f.Name, most)
		}
		line := words(language, sayFiles, agent, "") + strings.Join(names, words(language, sayAnd, agent, ""))
		if most <= 4 || l.Size(line) <= l.Text {
			return line
		}
	}
}

// shorter takes characters out of the middle of a name, since its ending says
// what it is.
func shorter(name string, most int) string {
	r := []rune(name)
	if len(r) <= most {
		return name
	}
	return string(r[:most/2]) + "…" + string(r[len(r)-(most-most/2-1):])
}
