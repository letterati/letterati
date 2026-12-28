package wake

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/notation"
	"github.com/letterati/letterati/internal/reminders"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

const (
	toolSay         = "say"
	toolReact       = "react"
	toolChangeSelf  = "change_self"
	toolEditMemory  = "edit_memory"
	toolReadMemory  = "read_memory"
	toolSearchPast  = "search_past"
	toolOpenRoom    = "open_room"
	toolListRooms   = "list_rooms"
	toolRoomHistory = "room_history"
	toolPassOn      = "pass_on"
	toolInvite      = "invite"
	toolChangeRoom  = "change_room"
	toolReminder    = "reminder"
	toolWakeRules   = "wake_rules"
	toolAwait       = "await"
	toolViewPicture = "view_picture"
	toolSticker     = "sticker"
	toolWebSearch   = "web_search"

	maxSay = 20_000
)

// What change_room does.
const (
	roomArchive = "archive"
	roomJoin    = "join"
	roomRemove  = "remove"
	roomPlace   = "place"
)

// param is a parameter of a tool: its name and the type it has. Each has to
// be given, since some providers want that; what may be left out is null.
type param struct{ name, kind string }

const (
	typeText         = `"string"`
	typeNumber       = `"integer"`
	typeTextOrNull   = `["string","null"]`
	typeNumberOrNull = `["integer","null"]`
	typeTexts        = `"array","items":{"type":"string"}`
	typeTextsOrNull  = `["array","null"],"items":{"type":"string"}`
	typeYesOrNull    = `["boolean","null"]`
)

var reminderParams = []param{
	{"action", `"string","enum":["set","list","cancel"]`}, {"time", typeTextOrNull}, {"text", typeTextOrNull},
	{"repeat", typeTextOrNull}, {"until", typeTextOrNull}, {"time_zone", typeTextOrNull}, {"reminder", typeTextOrNull},
}

// tool is one of the tools. The text with its name describes it, and the one with its
// name and a parameter's describes that.
func (w *wake) tool(name string, params ...param) llm.Tool {
	var props, names []string
	for _, p := range params {
		described, _ := json.Marshal(w.voice.Say(name + "_" + p.name)) // a string always encodes
		props = append(props, fmt.Sprintf(`%q:{"type":%s,"description":%s}`, p.name, p.kind, described))
		names = append(names, strconv.Quote(p.name))
	}
	return llm.Tool{Name: name, Description: w.voice.Say(name), Parameters: json.RawMessage(
		`{"type":"object","properties":{` + strings.Join(props, ",") + `},"required":[` + strings.Join(names, ",") + `],"additionalProperties":false}`)}
}

// sayParams are the parameters that say has everywhere.
func (w *wake) sayParams() []param {
	out := []param{{"text", typeTexts}, {"sticker", typeTextOrNull}, {"reply_to", typeNumberOrNull}}
	if w.voice.Speaks {
		out = append(out, param{"voice", typeYesOrNull})
	}
	return out
}

// definitions are the tools.
func (w *wake) definitions() []llm.Tool {
	if w.outside() {
		return w.outsideTools()
	}
	tool := w.tool
	inSpace := func(name string, params ...param) llm.Tool {
		return tool(name, append(params, param{"space", typeTextOrNull})...)
	}
	say := w.sayParams()
	if w.agent.Room {
		say = append(say, param{"to", typeTextsOrNull})
	}
	var there []llm.Tool
	if len(w.voice.Spaces) > 0 {
		say = append(say, param{"files", typeTextsOrNull}, param{"space", typeTextOrNull})
		there = []llm.Tool{
			inSpace(spacetools.RunCommand, param{"command", typeText}, param{"directory", typeTextOrNull}, param{"input", typeTextOrNull},
				param{"keep_input", typeYesOrNull}, param{"timeout", typeNumberOrNull}, param{"wait", typeNumberOrNull}),
			tool(spacetools.Process, param{"action", `"string","enum":["` + strings.Join(spacetools.Actions, `","`) + `"]`}, param{"process", typeTextOrNull},
				param{"text", typeTextOrNull}, param{"end_input", typeYesOrNull}),
			inSpace(spacetools.ReadFile, param{"path", typeText}, param{"start_line", typeNumberOrNull}, param{"lines", typeNumberOrNull}),
			inSpace(spacetools.EditFile, param{"path", typeText}, param{"old_text", typeText}, param{"new_text", typeText}),
			inSpace(spacetools.SaveFile, param{"file", typeText}, param{"path", typeTextOrNull}, param{"replace", typeYesOrNull}),
		}
	}
	view, library, react := tool(toolViewPicture, param{"file", typeText}), w.stickerTool(), w.reactTool()
	reading := []param{{"name", typeTextOrNull}, {"start_line", typeNumberOrNull}}
	var listing []param
	if w.voice.Outside || w.voice.Grouped {
		reading, listing = append(reading, param{"about", typeTextOrNull}), []param{{"refused", typeYesOrNull}}
	}
	read := tool(toolReadMemory, reading...)
	search := tool(toolSearchPast, param{"words", typeTextOrNull}, param{"from", typeTextOrNull}, param{"to", typeTextOrNull})
	remind := tool(toolReminder, reminderParams...)
	rules := tool(toolWakeRules, param{"action", `"string","enum":["list","set","delete","nap"]`}, param{"event", typeTextOrNull}, param{"place", typeTextOrNull},
		param{"wake", typeTextOrNull}, param{"quiet_seconds", typeNumberOrNull}, param{"minutes", typeNumberOrNull})
	await := tool(toolAwait, param{"action", `"string","enum":["set","list","cancel"]`}, param{"room", typeTextOrNull}, param{"condition", typeTextOrNull}, param{"quiet_minutes", typeNumberOrNull},
		param{"every", typeYesOrNull}, param{"max_minutes", typeNumberOrNull}, param{"text", typeTextOrNull}, param{"await", typeTextOrNull})
	if w.voice.Search {
		of := []param{{"question", typeText}}
		if len(w.voice.Searchers) > 0 {
			of = append(of, param{"model", typeTextOrNull})
		}
		there = append([]llm.Tool{tool(toolWebSearch, of...)}, there...)
	}
	history := []param{{"before", typeNumberOrNull}}
	if w.voice.KnowsCoding {
		history = append(history, param{"turn", typeTextOrNull})
	}
	var coding, works []param // where one goes to work, and where a room does
	where := []param{{"space", typeTextOrNull}, {"directory", typeTextOrNull}}
	if w.voice.Coders {
		coding = where
	}
	if w.voice.MeetsCoders {
		works = where
	}
	open := tool(toolOpenRoom, append([]param{{"topic", typeText}, {"with", typeTexts}, {"text", typeText}}, works...)...)
	change := func(which ...param) llm.Tool {
		does := []string{roomArchive}
		if w.voice.KnowsCoding {
			does = append(does, roomRemove)
		}
		if w.voice.MeetsCoders {
			does = append(does, roomPlace)
		}
		if w.voice.SeesAgentless {
			does = append(does, roomJoin)
		}
		return tool(toolChangeRoom, slices.Concat([]param{{"action", `"string","enum":["` + strings.Join(does, `","`) + `"]`}}, which, works)...)
	}
	if w.agent.Room {
		tools := []llm.Tool{
			tool(toolSay, say...), react, read, search, view, library, remind, rules, await,
			open, tool(toolListRooms, listing...), tool(toolRoomHistory, append([]param{{"room", typeTextOrNull}}, history...)...),
			tool(toolPassOn, param{"room", typeTextOrNull}, param{"text", typeText}), change(param{"room", typeTextOrNull}),
		}
		if len(w.voice.Others) > 0 || w.voice.Coders {
			tools = append(tools, tool(toolInvite, append([]param{{"name", typeText}}, coding...)...))
		}
		return append(tools, there...)
	}
	tools := []llm.Tool{
		tool(toolSay, say...), react,
		tool(toolChangeSelf, param{"name", typeTextOrNull}, param{"user_name", typeTextOrNull}, param{"hue", typeNumberOrNull}, param{"old_text", typeTextOrNull},
			param{"new_text", typeTextOrNull}, param{"restore", typeNumberOrNull}),
		tool(toolEditMemory, param{"name", typeTextOrNull}, param{"old_text", typeText}, param{"new_text", typeText}),
		read, search, view, library, remind, rules, await, open,
		tool(toolListRooms, listing...), tool(toolRoomHistory, append([]param{{"room", typeText}}, history...)...),
		tool(toolPassOn, param{"room", typeText}, param{"text", typeText}), change(param{"room", typeText}),
	}
	return append(tools, there...)
}

// act runs one call. Its work and its result are written in one transaction,
// so there is never a call that may or may not have run. Only what is done in a
// Space, or fetched from one, is different (space.go), what has to be asked there
// (coding.go), what is searched on the web (search.go), what is said aloud (aloud.go), and
// the picture of a sticker or a custom emoji (stickers.go). What is called where
// people from outside speak goes no further than actOutside (outside.go).
func (w *wake) act(step int64, i int, c llm.ToolCall) error {
	if wrong, is := notation.Mistake(c.Args); is && w.offered(c.Name) && c.Raw == "" {
		return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return w.voice.WrongID(wrong), false, nil })
	}
	if w.outside() {
		return w.actOutside(step, i, c)
	}
	if spacetools.Is(c.Name) && w.offered(c.Name) && c.Raw == "" {
		return w.actInSpace(step, i, c)
	}
	if c.Name == toolWebSearch && w.offered(c.Name) && c.Raw == "" {
		return w.searchWeb(c)
	}
	if c.Name == toolSticker && w.offered(c.Name) && c.Raw == "" {
		return w.useStickers(step, c)
	}
	if w.r.Coding != nil && w.offered(c.Name) && c.Raw == "" {
		switch c.Name {
		case toolOpenRoom, toolInvite, toolChangeRoom:
			if done, err := w.toWork(step, i, c); done || err != nil {
				return err
			}
		}
	}
	ids, done, err := w.fetch(step, i, c)
	if done || err != nil {
		return err
	}
	// Only now, since files may have taken long to fetch, and what counts is where
	// the user is when it is said.
	if c.Name == toolSay && w.r.IM != nil && !w.agent.Room {
		if err := w.r.IM.Settle(w.ctx, w.agent.ID, w.agent.Member); err != nil {
			return err
		}
	}
	w.archived = uuid.Nil
	if err := w.answerAloud(c, func(tx pgx.Tx, t *timeline.Writer) (string, bool, error) { return w.run(tx, t, step, i, c, ids) }); err != nil {
		return err
	}
	if w.archived != uuid.Nil && w.r.Coding != nil {
		// It is archived, whatever becomes of the user's terminals there now.
		if err := w.r.Coding.Archived(w.ctx, w.archived); err != nil {
			w.r.Log.Warn("end the terminals of a room", "conversation", w.archived, "err", err)
		}
	}
	return nil
}

func (w *wake) offered(tool string) bool {
	return slices.ContainsFunc(w.tools, func(t llm.Tool) bool { return t.Name == tool })
}

// answer writes the result of a call, and in the same transaction what work
// does. That returns what the call is answered with, and whether it did what it
// was asked to.
func (w *wake) answer(c llm.ToolCall, work func(tx pgx.Tx, t *timeline.Writer) (string, bool, error)) error {
	return w.write(func(tx pgx.Tx, t *timeline.Writer) error {
		// Nobody stops the agent until this is written.
		if err := dbq.New(tx).LockInstallation(w.ctx); err != nil {
			return err
		}
		// Nor does the user part from the agent, whose timeline this holds.
		if err := w.stands(tx); err != nil {
			return err
		}
		w.pictures = nil
		answer, ok, err := work(tx, t)
		if err != nil {
			return fmt.Errorf("%s: %w", c.Name, err)
		}
		w.did = ok
		if w.lastBut && (ok || c.Name == toolReact) {
			answer += "\n" + w.voice.Say("say_last")
		}
		_, err = t.Record(w.ctx, w.now.ID, timeline.KindResult, 0, timeline.Result{CallID: c.ID, Name: c.Name, Text: answer, Error: !ok, Pictures: w.pictures})
		return err
	})
}

// run returns what the call is answered with, and whether it did what it was
// asked to. An error is the core's own. What a call says goes by its step and
// its place in that: the id the provider gave it may be anything. sent are the
// files that go with what it says.
func (w *wake) run(tx pgx.Tx, t *timeline.Writer, step int64, i int, c llm.ToolCall, sent []uuid.UUID) (string, bool, error) {
	var args struct {
		// Text is one in all tools but say, which takes several.
		Text  texts  `json:"text"`
		Name  string `json:"name"`
		Old   string `json:"old_text"`
		New   string `json:"new_text"`
		Start int    `json:"start_line"`
		Words string `json:"words"`
		From  string `json:"from"`
		// To is a time in one tool and names in another.
		To       json.RawMessage `json:"to"`
		ReplyTo  json.RawMessage `json:"reply_to"`
		Topic    string          `json:"topic"`
		With     texts           `json:"with"`
		Room     notation.Text   `json:"room"`
		Before   int64           `json:"before"`
		Turn     notation.Text   `json:"turn"`
		Action   string          `json:"action"`
		Time     string          `json:"time"`
		Repeat   string          `json:"repeat"`
		Until    string          `json:"until"`
		Zone     string          `json:"time_zone"`
		Reminder notation.Number `json:"reminder"`
		File     notation.Number `json:"file"`
		Waited   notation.Number `json:"await"`
		// Of what wakes it, and what it waits for.
		Event     string        `json:"event"`
		Place     notation.Text `json:"place"`
		Wake      string        `json:"wake"`
		Seconds   int64         `json:"quiet_seconds"`
		Minutes   *int64        `json:"minutes"`
		Condition string        `json:"condition"`
		Quiet     *int64        `json:"quiet_minutes"`
		Within    *int64        `json:"max_minutes"`
		Every     bool          `json:"every"`
		// Of what it puts on a message.
		Message json.RawMessage `json:"message"`
		Emoji   string          `json:"emoji"`
		// Of what concerns private chats and groups.
		About   notation.Text `json:"about"`
		Refused bool          `json:"refused"`
		// Sticker is the one that goes out with what it says, and Voice says that this is
		// said aloud.
		Sticker string `json:"sticker"`
		Voice   bool   `json:"voice"`
	}
	no := func(why string) (string, bool, error) { return w.voice.Say(why), false, nil }
	remembered := func(r memory.Result, err error) (string, bool, error) {
		if err != nil {
			return "", false, err
		}
		return w.voice.Memory(r), !r.Refused, nil
	}
	told := func(r rooms.Result, err error) (string, bool, error) {
		if err != nil {
			return "", false, err
		}
		return w.voice.Room(r), !r.Refused, nil
	}
	if !w.offered(c.Name) {
		return no("unknown_tool")
	}
	if c.Raw != "" || json.Unmarshal(c.Args, &args) != nil {
		return no("bad_arguments")
	}
	call := w.call(step, i)
	text := events.Clean(strings.Join(args.Text, "\n"))
	wordless := text == "" || utf8.RuneCountInString(text) > maxSay
	switch c.Name {
	case toolSay:
		var to texts
		if w.agent.Room && args.To != nil && json.Unmarshal(args.To, &to) != nil {
			return no("bad_arguments")
		}
		with, err := w.taken(tx, sent...)
		if err != nil {
			return "", false, err
		}
		speaks := args.Voice && text != ""
		if speaks {
			if why := w.unspeakable(args.Text); why != "" {
				return w.voice.Unspoken(why), false, nil
			}
		}
		chosen, whys, err := w.pick(tx, args.Text, args.Sticker)
		if err != nil {
			return "", false, err
		}
		if len(whys) > 0 {
			return w.unnamed(whys)
		}
		all, ok, err := w.sayings(tx, args.Text, speaks, with, chosen)
		if err != nil {
			return "", false, err
		}
		if !ok {
			return no(unsaid(args.Text))
		}
		if again, err := w.hasSaid(tx, all, false); err != nil {
			return "", false, err
		} else if again {
			return no("say_again")
		}
		refused, bad, err := w.reply(tx, call, all, args.ReplyTo, false)
		if err != nil || bad {
			return refused, false, err
		}
		// An agent that asked another only hears the answer when it is named,
		// and some models forget to. They are reminded once.
		if w.agent.Room && to == nil && all[0].ReplyTo == nil && !w.reminded {
			res, err := call.Waiting(w.ctx, tx)
			if err != nil || len(res.Names) > 0 {
				w.reminded = true
				return told(res, err)
			}
		}
		var route im.Route
		if w.r.IM != nil && !w.agent.Room {
			if route, err = w.r.IM.Route(w.ctx, tx, w.agent.ID, w.agent.Member); err != nil {
				return "", false, err
			}
			call.Via = route.Via
			if there, err := w.canReply(tx, route, all); err != nil || !there {
				return w.notThere(route, all, err)
			}
			if whys := w.carried(route, all); len(whys) > 0 {
				return w.unnamed(whys)
			}
		}
		res, err := call.Say(w.ctx, tx, all, to)
		if err != nil || res.Refused {
			return told(res, err)
		}
		left, err := w.send(tx, t, route, res.Events, all)
		if err != nil {
			return "", false, err
		}
		reminds := route.Via == nil && !w.agent.Room && w.r.Push != nil && w.r.Push.Queue(w.ctx, tx, w.agent.ID, res.Events)
		if route.Via != nil || route.Why != "" {
			return w.voice.Sent(route, res.Events, left, reminds), true, nil
		}
		if reminds {
			return w.voice.Reminds(res), true, nil
		}
		return told(res, nil)
	case toolReact:
		return w.react(tx, call, args.Message, args.Emoji)
	case toolOpenRoom:
		if wordless {
			return no("room_empty")
		}
		call.Coding = w.voice.MeetsCoders
		return told(call.Open(w.ctx, tx, args.Topic, args.With, text, rooms.Place{}))
	case toolChangeRoom:
		switch args.Action {
		case roomArchive:
			res, which, err := call.Archive(w.ctx, tx, string(args.Room))
			w.archived = which
			return told(res, err)
		case roomRemove:
			return told(call.Dismiss(w.ctx, tx, string(args.Room)))
		case roomJoin:
			return told(call.Join(w.ctx, tx, string(args.Room)))
		}
		return no("bad_arguments") // place is a matter of the machine (coding.go)
	case toolPassOn:
		if wordless {
			return no("room_empty")
		}
		res, err := call.Pass(w.ctx, tx, string(args.Room), text)
		if err == nil {
			w.passed(tx, res.Passed)
		}
		return told(res, err)
	case toolListRooms:
		return told(call.List(w.ctx, tx, args.Refused))
	case toolRoomHistory:
		return w.history(tx, call, string(args.Room), string(args.Turn), args.Before)
	case toolInvite:
		return told(call.Invite(w.ctx, tx, args.Name))
	case toolReminder:
		res, err := w.remind(tx, args.Action, int32(args.Reminder), //nolint:gosec // notation reads no more
			reminders.New{Time: args.Time, Text: text, Repeat: args.Repeat, Until: args.Until, Zone: args.Zone})
		if err != nil {
			return "", false, err
		}
		return w.voice.Reminder(res), !res.Refused, nil
	case toolWakeRules:
		return told(call.Rule(w.ctx, tx, rooms.Ruling{Action: args.Action, On: args.Event, Place: string(args.Place), Wake: args.Wake, Seconds: args.Seconds, Minutes: args.Minutes}))
	case toolAwait:
		return told(call.Await(w.ctx, tx, rooms.Awaiting{
			Action: args.Action, Room: string(args.Room), Condition: args.Condition, Text: text, Quiet: args.Quiet, Within: args.Within, Every: args.Every, Number: int32(args.Waited), //nolint:gosec // notation reads no more
		}))
	case toolViewPicture:
		return w.picture(w.r.Files.For(w.ctx, tx, w.agent.ID, int64(args.File)))
	case toolChangeSelf:
		return w.changeSelf(tx, c.Args, call.Now)
	case toolEditMemory:
		return remembered(memory.Edit(w.ctx, tx, memory.Change{Agent: w.agent.ID, Step: step, At: call.Now, Name: args.Name, Old: args.Old, New: args.New}))
	case toolReadMemory:
		if (w.voice.Outside || w.voice.Grouped) && strings.TrimSpace(string(args.About)) != "" {
			on, res, err := rooms.FindPrivate(w.ctx, tx, w.agent.ID, string(args.About))
			if err != nil {
				return "", false, err
			}
			if res != nil {
				g, found, err := rooms.FindGroup(w.ctx, tx, w.agent.ID, string(args.About))
				if err != nil {
					return "", false, err
				}
				if found {
					return remembered(memory.ReadGroup(w.ctx, tx, w.agent.ID, g.Conversation.ID, g.Conversation.Topic, args.Start))
				}
				return told(*res, nil)
			}
			return remembered(memory.ReadNotes(w.ctx, tx, w.agent.ID, on.PersonID, on.Conversation.Topic, args.Start))
		}
		return remembered(memory.Read(w.ctx, tx, w.agent.ID, args.Name, args.Start))
	case toolSearchPast:
		var to string
		if args.To != nil && json.Unmarshal(args.To, &to) != nil {
			return no("bad_arguments")
		}
		return w.search(tx, memory.Search{Agent: w.agent.ID, Here: w.agent.Conversation, Context: w.now.ID, Words: args.Words, From: args.From, To: to, Zone: w.zone})
	}
	return no("unknown_tool")
}

// taken are files that go with a message, as it has them.
func (w *wake) taken(tx pgx.Tx, ids ...uuid.UUID) ([]events.File, error) {
	out, there, err := events.Take(w.ctx, tx, ids)
	if err == nil && !there {
		err = files.ErrNone // they were kept a moment ago
	}
	return out, err
}

// sayings are the messages of one call of say: a text each, the files with the last one, and
// the sticker as one of its own after that. Said aloud, the texts are one message, and the
// files another. It reports false when there are none, or they are too long together.
func (w *wake) sayings(tx pgx.Tx, all texts, speaks bool, with []events.File, chosen picked) (out []rooms.Saying, ok bool, err error) {
	if speaks {
		recording, err := w.spoken(tx)
		if err != nil {
			return nil, false, err
		}
		out = append(out, rooms.Saying{Text: aloud(all), Aloud: true, Files: recording})
		if len(with) > 0 {
			out = append(out, rooms.Saying{Files: with})
		}
		if len(chosen.sticker) > 0 {
			out = append(out, rooms.Saying{Files: chosen.sticker})
		}
		return out, true, nil
	}
	size := 0
	for _, text := range all {
		if text = events.Clean(text); text != "" {
			one := rooms.Saying{Text: text}
			names, _ := events.EmojiNames(text)
			for _, name := range names {
				one.Emoji = append(one.Emoji, chosen.emoji[name])
			}
			out = append(out, one)
			size += utf8.RuneCountInString(text)
		}
	}
	if len(with) > 0 {
		if len(out) == 0 {
			out = append(out, rooms.Saying{})
		}
		out[len(out)-1].Files = with
	}
	if len(chosen.sticker) > 0 {
		out = append(out, rooms.Saying{Files: chosen.sticker})
	}
	return out, len(out) > 0 && size <= maxSay, nil
}

// unsaid is why nothing came of some texts.
func unsaid(all texts) string {
	if events.Clean(strings.Join(all, "")) == "" {
		return "say_empty"
	}
	return "say_long"
}

// hasSaid reports whether the agent has just said all of this. Some models say a
// message once more after its result, whatever the result asks of them. What was said aloud
// is another matter than the same in writing: when a platform takes no voice messages, the
// agent may write it.
func (w *wake) hasSaid(tx pgx.Tx, all []rooms.Saying, whisper bool) (bool, error) {
	for _, one := range all {
		marks := [][2]any{}
		for _, f := range one.Files {
			marks = append(marks, [2]any{f.Name, f.Size})
		}
		same, err := json.Marshal(marks)
		if err != nil {
			return false, err
		}
		again, err := dbq.New(tx).HasSaid(w.ctx, dbq.HasSaidParams{AgentID: w.agent.ID, MemberID: w.agent.Member, Text: one.Text, Files: same, Whisper: whisper, Aloud: one.Aloud})
		if err != nil || !again {
			return false, err
		}
	}
	return true, nil
}

// reply makes the first of some messages a reply to the one with a number, if there is a
// number. bad means that there is no such message to reply to, and refused then says so.
func (w *wake) reply(tx pgx.Tx, call rooms.Call, all []rooms.Saying, raw json.RawMessage, whisper bool) (refused string, bad bool, err error) {
	n, ok := numberOf(raw)
	if !ok {
		return w.voice.Say("reply_invalid"), true, nil
	}
	if n == 0 {
		return "", false, nil
	}
	to, res, err := call.Replied(w.ctx, tx, n, whisper)
	if err != nil {
		return "", false, err
	}
	if res != nil {
		return w.voice.Room(*res), true, nil
	}
	all[0].ReplyTo = to
	return "", false, nil
}

// numberOf reads the number of a message as models write it: also as a string, with the
// sign before it, or 0 when they mean none.
func numberOf(raw json.RawMessage) (int64, bool) {
	text := strings.TrimSpace(string(raw))
	var s string
	if json.Unmarshal(raw, &s) == nil { // so it does for null
		text = strings.TrimPrefix(strings.TrimSpace(s), "#")
	}
	if text == "" {
		return 0, true
	}
	n, err := strconv.ParseInt(text, 10, 64)
	return n, err == nil && n >= 0
}

// number is that of the message which some are a reply to.
func number(all []rooms.Saying) int64 { return all[0].ReplyTo.Event }

// canReply reports whether the message that some are a reply to is where they go.
func (w *wake) canReply(tx pgx.Tx, route im.Route, all []rooms.Saying) (bool, error) {
	if w.r.IM == nil || all[0].ReplyTo == nil {
		return true, nil
	}
	return w.r.IM.CanReply(w.ctx, tx, route, number(all))
}

// notThere is what a call is answered with whose messages are a reply to one that is not
// where they go.
func (w *wake) notThere(route im.Route, all []rooms.Saying, err error) (string, bool, error) {
	if err != nil {
		return "", false, err
	}
	return w.voice.NotThere(route, number(all)), false, nil
}

// send writes down that the agent has said some messages, and what is to be sent of
// them where route says. It returns the files that do not go there. Everything that could be
// in the way has been asked by now, so it is here that a voice message without its recording
// is taken back.
func (w *wake) send(tx pgx.Tx, t *timeline.Writer, route im.Route, said []int64, all []rooms.Saying) ([]events.File, error) {
	if all[0].Aloud && w.speech == nil {
		return nil, &errUnspoken{all[0].Text}
	}
	for _, event := range said {
		if _, err := t.Append(w.ctx, w.now.ID, timeline.KindSaid, event, nil); err != nil {
			return nil, err
		}
	}
	if route.Via == nil {
		return nil, nil
	}
	return w.r.IM.Queue(w.ctx, tx, route, all, said)
}

func (w *wake) reactTool() llm.Tool {
	return w.tool(toolReact, param{"message", typeNumber}, param{"emoji", typeTextOrNull})
}

// react puts an emoji on a message, or takes back the one that the agent has there. It goes
// to the platform that the message is on, wherever what the agent says would go now.
//
// Told to end, some models look for another emoji instead, or for another message, down to
// what they have just said themselves. So an agent puts one on a message once in a wake,
// and none on its own.
func (w *wake) react(tx pgx.Tx, call rooms.Call, message json.RawMessage, emoji string) (string, bool, error) {
	n, ok := numberOf(message)
	if !ok || n == 0 {
		return w.voice.Say("react_invalid"), false, nil
	}
	to, none, err := call.Replied(w.ctx, tx, n, true)
	if err != nil {
		return "", false, err
	}
	if none != nil {
		return w.voice.NoReaction("react_unknown", n), false, nil
	}
	if strings.TrimSpace(emoji) != "" {
		if to.By == call.Member {
			return w.voice.NoReaction("react_own", n), false, nil
		}
		// Those read before this step do not have what it did itself.
		items, err := timeline.Items(w.ctx, tx, w.now.ID)
		if err != nil {
			return "", false, err
		}
		if reacted(thisWake(items), n) {
			return w.voice.NoReaction("react_again", n), false, nil
		}
	}
	found, err := events.Reactions(w.ctx, tx, n)
	if err != nil {
		return "", false, err
	}
	on, written := found[n], strings.TrimSpace(emoji)
	var pictures []events.File
	if emoji = ""; written != "" {
		var no string
		if emoji, pictures, no, err = w.reacting(tx, written, on); err != nil || no != "" {
			return no, false, err
		}
	}
	_, _, custom := events.CustomEmoji(emoji)
	var route im.Route
	aloud := !to.Whisper && (!w.agent.Room || w.outside()) // nobody on a platform sees anything else
	if w.r.IM != nil && aloud {
		if route, err = w.r.IM.RouteReaction(w.ctx, tx, w.agent.ID, w.agent.Conversation, n); err != nil {
			return "", false, err
		}
		if takes, others := w.r.IM.Reacts(route, emoji, on); !takes {
			if custom {
				return w.voice.CustomNotTaken(route, others), false, nil
			}
			return w.voice.NotTaken(route, emoji, others), false, nil
		}
	}
	call.Via = route.Via
	res, err := call.React(w.ctx, tx, to, emoji, pictures...)
	if err != nil {
		return "", false, err
	}
	if res.Refused {
		return w.voice.Room(res), false, nil
	}
	for _, id := range res.Events {
		if err := w.r.IM.QueueReaction(w.ctx, tx, route, id, n, emoji); err != nil {
			return "", false, err
		}
	}
	if _, named := events.NamedEmoji(written); named {
		res.Emoji = written // the agent knows it by that, and not by its id
	}
	return w.voice.Reacted(res, w.outside() && aloud && route.Via == nil), true, nil
}

// picture shows the agent a file that it asked for by its number.
func (w *wake) picture(f events.File, err error) (string, bool, error) {
	if errors.Is(err, files.ErrNone) {
		return w.voice.File("file_unknown", f), false, nil
	}
	if err != nil {
		return "", false, err
	}
	if f.Copy == "" {
		return w.voice.File("picture_none", f), false, nil
	}
	w.pictures = []events.File{f}
	return w.voice.File("picture_shown", f), true, nil
}
