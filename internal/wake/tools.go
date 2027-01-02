package wake

import (
	"encoding/json"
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
	toolSay            = "say"
	toolReact          = "react"
	toolChangeSelf     = "change_self"
	toolEditMemory     = "edit_memory"
	toolReadMemory     = "read_memory"
	toolSearchPast     = "search_past"
	toolOpenRoom       = "open_room"
	toolListRooms      = "list_rooms"
	toolRoomHistory    = "room_history"
	toolPassOn         = "pass_on"
	toolInvite         = "invite"
	toolArchiveRoom    = "archive_room"
	toolJoinRoom       = "join_room"
	toolRemoveCoding   = "remove_coding_agent"
	toolSetReminder    = "set_reminder"
	toolListen         = "add_event_listener"
	toolSetWakeRule    = "set_wake_rule"
	toolListWakes      = "list_wakes"
	toolCancelWake     = "cancel_wake"
	toolReadAttachment = "read_attachment"
	toolViewPicture    = "view_picture"
	toolFindStickers   = "find_stickers"
	toolCollectSticker = "collect_sticker"
	toolWebSearch      = "web_search"
	toolDrawPicture    = "draw_picture"

	maxSay = rooms.MaxSaid
)

// param is a parameter of a tool: its name and the type it has. Each has to
// be given, since some providers want that; what may be left out is null.
type param struct{ name, kind string }

const (
	typeText         = `"string"`
	typeTextOrNull   = `["string","null"]`
	typeNumberOrNull = `["integer","null"]`
	typeTexts        = `"array","items":{"type":"string"}`
	typeTextsOrNull  = `["array","null"],"items":{"type":"string"}`
	typeYesOrNull    = `["boolean","null"]`
)

// oneOf is a parameter that is one of some names, whatever those are.
func oneOf(names []string) string {
	all, _ := json.Marshal(names) // texts always encode
	return `"string","enum":` + string(all)
}

// oneOrNull is a parameter that is one of a few words, or null.
func oneOrNull(of []string) string {
	return `["string","null"],"enum":["` + strings.Join(of, `","`) + `",null]`
}

// typeModels is a list of models, each with an effort, or null.
func (w *wake) typeModels() string {
	effort, _ := json.Marshal(w.voice.Say(toolArrangeModels + "_effort")) // a string always encodes
	return `["array","null"],"items":{"type":"object","properties":{"model":{"type":"string"},"effort":{"type":["string","null"],"description":` + string(effort) +
		`}},"required":["model","effort"],"additionalProperties":false}`
}

// reminderTools are those by which an agent has itself woken at a time: all it needs in a
// private chat or a group, too.
func (w *wake) reminderTools() []llm.Tool {
	return []llm.Tool{
		w.tool(toolSetReminder, param{"time", typeText}, param{"text", typeText}, param{"repeat", typeTextOrNull}, param{"until", typeTextOrNull}),
		w.tool(toolListWakes),
		w.tool(toolCancelWake, param{"id", typeText}),
	}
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

// driveTools are those that reach the Drive, and the Spaces where the agent has some.
func (w *wake) driveTools() []llm.Tool {
	return []llm.Tool{
		w.tool(spacetools.ReadFile, param{"path", typeText}, param{"start_line", typeNumberOrNull}, param{"lines", typeNumberOrNull}),
		w.tool(spacetools.EditFile, param{"path", typeText}, param{"old_text", typeText}, param{"new_text", typeText}),
		w.tool(spacetools.SaveAttachment, param{"file", typeText}, param{"path", typeText}, param{"replace", typeYesOrNull}),
	}
}

// sayParams are the parameters that say has everywhere.
func (w *wake) sayParams() []param {
	out := []param{{"text", typeTexts}, {"sticker", typeTextOrNull}}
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
	say := w.sayParams()
	if w.agent.Room {
		say = append(say, param{"to", typeTextsOrNull})
	}
	var there []llm.Tool
	var spaces []string
	for _, p := range w.voice.Spaces {
		spaces = append(spaces, p.Name)
	}
	if len(spaces) > 0 {
		there = []llm.Tool{
			tool(spacetools.RunCommand, param{"space", oneOf(spaces)}, param{"command", typeText}, param{"directory", typeTextOrNull}, param{"input", typeTextOrNull},
				param{"keep_input", typeYesOrNull}, param{"timeout_seconds", typeNumberOrNull}, param{"wait_seconds", typeNumberOrNull}),
			tool(spacetools.ReadOutput, param{"process", typeText}),
			tool(spacetools.WriteInput, param{"process", typeText}, param{"text", typeTextOrNull}, param{"end_input", typeYesOrNull}),
			tool(spacetools.StopProcess, param{"process", typeText}),
		}
		there = append(there, w.secretTools(spaces)...)
	}
	if w.voice.Drive {
		say = append(say, param{"files", typeTextsOrNull})
		there = append(there, w.driveTools()...)
		there = append(there, tool(spacetools.CopyFile, param{"from_path", typeText}, param{"to_path", typeText}, param{"replace", typeYesOrNull}))
	}
	var listing []param
	if w.voice.Outside || w.voice.Grouped {
		listing = []param{{"refused", typeYesOrNull}}
	}
	read := tool(toolReadMemory, param{"memory", typeText}, param{"start_line", typeNumberOrNull})
	search := tool(toolSearchPast, param{"words", typeTextOrNull}, param{"from", typeTextOrNull}, param{"to", typeTextOrNull})
	wakes := append(w.reminderTools(), tool(toolSetWakeRule, param{"event", oneOrNull(append(w.voice.Ruled(), rooms.OnNap))}, param{"speaker", oneOrNull(w.voice.Speakers())}, param{"place", typeText},
		param{"wake", `"string","enum":["now","quiet","slow","never","default"]`}, param{"quiet", typeTextOrNull}, param{"gap", typeTextOrNull}, param{"max_gap", typeTextOrNull}))
	listened := events.Listened
	if !w.voice.KnowsCoding {
		listened = slices.DeleteFunc(slices.Clone(listened), func(on string) bool { return on == events.OnCoding })
	}
	wakes = append(wakes, tool(toolListen, param{"event", `"string","enum":["` + strings.Join(listened, `","`) + `"]`}, param{"place", typeText},
		param{"filter", typeTextOrNull}, param{"once", typeYesOrNull}, param{"text", typeText}))
	if w.r.Models != nil {
		wakes = append(wakes, tool(toolArrangeModels, param{"models", w.typeModels()}))
	}
	if w.voice.Draws {
		of := []param{{"prompt", typeText}, {"references", typeTextsOrNull}, {"aspect", typeTextOrNull}}
		if len(w.voice.Painters) > 0 {
			of = append(of, param{"model", typeTextOrNull})
		}
		there = append([]llm.Tool{tool(toolDrawPicture, append(of, param{"path", typeText})...)}, there...)
	}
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
	change := func() []llm.Tool {
		of := []llm.Tool{tool(toolArchiveRoom, param{"room", typeText})}
		if w.voice.KnowsCoding {
			of = append(of, tool(toolRemoveCoding, param{"room", typeText}))
		}
		if w.voice.SeesAgentless {
			of = append(of, tool(toolJoinRoom, param{"room", typeText}))
		}
		return of
	}
	if w.agent.Room {
		tools := slices.Concat([]llm.Tool{tool(toolSay, say...), w.reactTool(), read, search}, w.sentTools(), wakes)
		tools = append(tools, open, tool(toolListRooms, listing...), tool(toolRoomHistory, append([]param{{"room", typeText}}, history...)...),
			tool(toolPassOn, param{"room", typeText}, param{"text", typeText}))
		tools = append(tools, change()...)
		if len(w.voice.Others) > 0 || w.voice.Coders {
			tools = append(tools, tool(toolInvite, append([]param{{"name", typeText}}, coding...)...))
		}
		return slices.Concat(tools, there, w.programTools())
	}
	tools := []llm.Tool{
		tool(toolSay, say...), w.reactTool(),
		tool(toolChangeSelf, param{"name", typeTextOrNull}, param{"user_name", typeTextOrNull}, param{"hue", typeNumberOrNull}, param{"old_text", typeTextOrNull},
			param{"new_text", typeTextOrNull}, param{"restore", typeNumberOrNull}),
		tool(toolEditMemory, param{"memory", typeText}, param{"old_text", typeText}, param{"new_text", typeText}),
		read, search,
	}
	tools = append(slices.Concat(tools, w.sentTools(), wakes), open,
		tool(toolListRooms, listing...), tool(toolRoomHistory, append([]param{{"room", typeText}}, history...)...),
		tool(toolPassOn, param{"room", typeText}, param{"text", typeText}))
	return slices.Concat(tools, change(), there, w.programTools())
}

// act runs one call. Its work and its result are written in one transaction,
// so there is never a call that may or may not have run. Only what is done in a
// Space or the Drive, or fetched from there, is different (space.go), what has to be asked there
// (coding.go), what is searched on the web (search.go) or drawn (draw.go), how it thinks (models.go), what is said aloud (aloud.go),
// pictures and stickers (stickers.go), what was sent (attachment.go), what the user is to enter (secrets.go), and a program, whose calls come here one by one
// (script.go). What is called where
// people from outside speak goes no further than actOutside (outside.go).
func (w *wake) act(step int64, i int, c llm.ToolCall) error {
	if wrong, is := w.misused(c); is {
		return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return w.voice.Misused(wrong), false, nil })
	}
	if wrong, is := notation.Mistake(c.Args); is && w.offered(c.Name) {
		return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return w.voice.WrongID(wrong), false, nil })
	}
	if do, is := w.ofCalls(c); is {
		return do()
	}
	if w.outside() {
		return w.actOutside(step, i, c)
	}
	if spacetools.Is(c.Name) && w.offered(c.Name) && c.Raw == "" {
		return w.actInSpace(step, i, c)
	}
	if w.offered(c.Name) && c.Raw == "" {
		switch c.Name {
		case toolWebSearch:
			return w.searchWeb(c)
		case toolDrawPicture:
			return w.drawPicture(step, i, c)
		case toolRunJS:
			return w.runJS(step, i, c)
		case toolDescribe:
			return w.describe(c)
		case toolCodingStatus:
			return w.codingStatus(c)
		case toolProcesses:
			return w.listProcesses(c)
		case toolSetDirectory:
			return w.setRoomDirectory(step, i, c)
		case toolChangeAvatar:
			return w.changeAvatar(step, i, c)
		case toolSaveAvatar:
			return w.saveAvatar(step, i, c)
		case toolArrangeModels:
			return w.arrangeModels(step, c)
		case toolSecretFile, toolSecretInput:
			return w.askForSecret(step, i, c)
		}
	}
	if w.ofPictures(c) {
		return w.usePictures(step, c)
	}
	if c.Name == toolReadAttachment && w.offered(c.Name) && c.Raw == "" {
		return w.readAttachment(c)
	}
	if w.r.Coding != nil && w.offered(c.Name) && c.Raw == "" {
		switch c.Name {
		case toolOpenRoom, toolInvite:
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
// was asked to. Where the agent does not wait for the call any longer, it is told that as an
// event (background.go).
func (w *wake) answer(c llm.ToolCall, work func(tx pgx.Tx, t *timeline.Writer) (string, bool, error)) error {
	d := w.doing
	if w.in != nil {
		d = nil // it is the program that is answered
	}
	if d != nil {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.shut {
			return errTaken
		}
	}
	err := w.write(func(tx pgx.Tx, t *timeline.Writer) error {
		// Nobody stops the agent until this is written.
		if err := dbq.New(tx).LockInstallation(w.ctx); err != nil {
			return err
		}
		// Nor does the user part from the agent, whose timeline this holds.
		if err := w.stands(tx); err != nil {
			return err
		}
		away := d != nil && d.away.Load()
		if away {
			if mine, err := w.takes(tx, d.id); err != nil {
				return err
			} else if !mine {
				return errHalted
			}
		}
		w.pictures, w.still = nil, false
		answer, ok, err := work(tx, t)
		if err != nil {
			return fmt.Errorf("%s: %w", c.Name, err)
		}
		w.did = ok
		if w.in != nil {
			return w.settled(t, c, answer, ok)
		}
		if w.lastBut && (ok || c.Name == toolReact) {
			answer = w.voice.Last(answer)
		}
		if away {
			if w.still {
				return nil
			}
			return w.ended(tx, d.id, c, d.took(), answer, false)
		}
		_, err = t.Record(w.ctx, w.now.ID, timeline.KindResult, 0, timeline.Result{CallID: c.ID, Name: c.Name, Text: answer, Error: !ok, Pictures: w.pictures})
		return err
	})
	if d != nil && err == nil {
		d.answered = true
	}
	return err
}

// run returns what the call is answered with, and whether it did what it was
// asked to. An error is the core's own. What a call says goes by its step and
// its place in that: the id the provider gave it may be anything. sent are the
// files that go with what it says.
func (w *wake) run(tx pgx.Tx, t *timeline.Writer, step int64, i int, c llm.ToolCall, sent []uuid.UUID) (string, bool, error) {
	var args struct {
		// Text is one in all tools but say, which takes several.
		Text texts  `json:"text"`
		Name string `json:"name"`
		// Memory is which of them, or which note.
		Memory string `json:"memory"`
		Old    string `json:"old_text"`
		New    string `json:"new_text"`
		Start  int    `json:"start_line"`
		Words  string `json:"words"`
		From   string `json:"from"`
		// To is a time in one tool and names in another.
		To     json.RawMessage `json:"to"`
		Topic  string          `json:"topic"`
		With   texts           `json:"with"`
		Room   notation.Text   `json:"room"`
		Before int64           `json:"before"`
		Turn   notation.Text   `json:"turn"`
		Action string          `json:"action"`
		Time   string          `json:"time"`
		Repeat string          `json:"repeat"`
		Until  string          `json:"until"`
		File   notation.Number `json:"file"`
		ID     string          `json:"id"`
		// Of what wakes it.
		Event   string        `json:"event"`
		Speaker string        `json:"speaker"`
		Place   notation.Text `json:"place"`
		Wake    string        `json:"wake"`
		Quiet   string        `json:"quiet"`
		// Of what wakes it at intervals.
		Gap    string `json:"gap"`
		MaxGap string `json:"max_gap"`
		Once   bool   `json:"once"`
		// Filter is JavaScript.
		Filter string `json:"filter"`
		// Of what it puts on a message.
		Message json.RawMessage `json:"message"`
		Emoji   string          `json:"emoji"`
		// Refused are those whom the user does not let talk.
		Refused bool `json:"refused"`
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
		if saysNothing(c) {
			return w.voice.Say("say_nothing"), true, nil
		}
		if held, err := w.overtaken(tx, step); err != nil || held {
			return w.voice.Say("say_held"), false, err
		}
		var to texts
		if w.agent.Room && args.To != nil && json.Unmarshal(args.To, &to) != nil {
			return no("bad_arguments")
		}
		with, err := w.taken(tx, sent...)
		if err != nil {
			return "", false, err
		}
		all, refused, err := w.sayings(tx, args.Text, args.Voice, with, args.Sticker)
		if err != nil || refused != "" {
			return refused, false, err
		}
		if again, err := w.hasSaid(tx, all, false); err != nil {
			return "", false, err
		} else if again {
			return no("say_again")
		}
		if refused, err := w.quoted(tx, call, all, false); err != nil || refused != "" {
			return refused, false, err
		}
		// An agent that asked another only hears the answer when it is named,
		// and some models forget to. They are reminded once.
		if w.agent.Room && to == nil && len(rooms.Quoted(all)) == 0 && !w.reminded {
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
			if refused, err := w.elsewhere(tx, route, all); err != nil || refused != "" {
				return refused, false, err
			}
			if whys := w.carried(route, all); len(whys) > 0 {
				return w.unnamed(whys), false, nil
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
	case toolArchiveRoom:
		res, which, err := call.Archive(w.ctx, tx, string(args.Room))
		w.archived = which
		return told(res, err)
	case toolRemoveCoding:
		return told(call.Dismiss(w.ctx, tx, string(args.Room)))
	case toolJoinRoom:
		return told(call.Join(w.ctx, tx, string(args.Room)))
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
	case toolSetReminder:
		return w.remind(tx, reminders.New{Time: args.Time, Text: text, Repeat: args.Repeat, Until: args.Until})
	case toolListen:
		return told(call.Listen(w.ctx, tx, rooms.Listening{On: args.Event, Place: string(args.Place), Filter: args.Filter, Text: text, Once: args.Once}))
	case toolSetWakeRule:
		return told(call.Rule(w.ctx, tx, rooms.Ruling{On: args.Event, Speaker: args.Speaker, Place: string(args.Place), Wake: args.Wake, Quiet: args.Quiet, Gap: args.Gap, MaxGap: args.MaxGap}))
	case toolListWakes:
		return w.listWakes(tx, call)
	case toolChangeSticker:
		return w.changeSticker(tx, step, c.Args)
	case toolDeleteSticker:
		return w.deleteSticker(tx, step, args.Name)
	case toolCancelWake:
		return w.cancelWake(tx, call, args.ID)
	case toolChangeSelf:
		return w.changeSelf(tx, c.Args, call.Now)
	case toolEditMemory:
		which, is := memory.ReadWhich(args.Memory)
		change := memory.Change{Agent: w.agent.ID, Step: step, At: call.Now, Name: which.Note, Old: args.Old, New: args.New}
		switch {
		case which.Public && w.voice.Public:
			return remembered(memory.EditPublic(w.ctx, tx, change))
		case !is || which.Public:
			return no("memory_unknown_to_edit")
		case which.Room != "":
			return remembered(memory.Result{Say: "memory_elsewhere", Refused: true, Which: notation.ID(notation.Room, which.Room)}, nil)
		}
		return remembered(memory.Edit(w.ctx, tx, change))
	case toolReadMemory:
		which, is := memory.ReadWhich(args.Memory)
		switch {
		case which.Public && w.voice.Public:
			return remembered(memory.ReadPublic(w.ctx, tx, w.agent.ID, args.Start))
		case !is || which.Public:
			return no("memory_unknown")
		}
		res, found, err := w.readMemory(tx, which, args.Start)
		if err != nil {
			return "", false, err
		}
		if !found {
			return no("memory_unknown")
		}
		return remembered(res, w.sawMemory(t, step, res))
	case toolSearchPast:
		var to string
		if args.To != nil && json.Unmarshal(args.To, &to) != nil {
			return no("bad_arguments")
		}
		return w.search(tx, memory.Search{Agent: w.agent.ID, Here: w.agent.Conversation, Context: w.now.ID, Words: args.Words, From: args.From, To: to, Zone: w.zone, Code: w.in != nil})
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

// saying is one of the texts of a call of say, and the number of the message that it
// quotes; 0 when it quotes none. A quote with no text is for what comes after the texts, a
// file or a sticker.
type saying struct {
	text  string
	quote int64
}

// quoting takes the texts of a call of say apart into messages, of which each quotes one at
// most. why is what is wrong with a quote, if something is.
func quoting(all texts) (out []saying, why string) {
	var quote int64
	for _, text := range all {
		parts, ok := events.Quotes(text)
		if !ok {
			return nil, "quote_invalid"
		}
		for _, part := range parts {
			if part.Of != "" {
				n, ok := notation.ReadMessage(part.Of)
				if !ok || n == 0 {
					return nil, "quote_invalid"
				}
				if quote != 0 {
					return nil, "quote_alone"
				}
				quote = n
			}
			if text := events.Clean(part.Text); text != "" {
				out, quote = append(out, saying{text, quote}), 0
			}
		}
	}
	if quote != 0 {
		out = append(out, saying{quote: quote})
	}
	return out, ""
}

// sayings are the messages of one call of say: a text each, the files with the last one, and
// the sticker as one of its own after that. Said aloud, the texts are one message, and the
// files another. refused is what to answer when they cannot be said. What they quote has
// only its number yet (quoted).
func (w *wake) sayings(tx pgx.Tx, all texts, speaks bool, with []events.File, sticker string) (out []rooms.Saying, refused string, err error) {
	parts, why := quoting(all)
	if why != "" {
		return nil, w.voice.Say(why), nil
	}
	of := func(quote int64) *events.Reply {
		if quote == 0 {
			return nil
		}
		return &events.Reply{Event: quote}
	}
	var rest int64 // what the first after the texts quotes
	if n := len(parts); n > 0 && parts[n-1].text == "" {
		rest, parts = parts[n-1].quote, parts[:n-1]
	}
	speaks = speaks && len(parts) > 0
	if speaks {
		if why := w.unspeakable(parts); why != "" {
			return nil, w.voice.Unspoken(why), nil
		}
	}
	chosen, whys, err := w.pick(tx, parts, sticker)
	if err != nil {
		return nil, "", err
	}
	if len(whys) > 0 {
		return nil, w.unnamed(whys), nil
	}
	if speaks {
		recording, err := w.spoken(tx)
		if err != nil {
			return nil, "", err
		}
		out = append(out, rooms.Saying{Text: aloud(parts), Aloud: true, Files: recording, ReplyTo: of(parts[0].quote)})
	} else {
		size := 0
		for _, part := range parts {
			one := rooms.Saying{Text: part.text, ReplyTo: of(part.quote)}
			names, _ := events.EmojiNames(part.text)
			for _, name := range names {
				one.Emoji = append(one.Emoji, chosen.emoji[name])
			}
			out = append(out, one)
			size += utf8.RuneCountInString(part.text)
		}
		if size > maxSay {
			return nil, w.voice.Say("say_long"), nil
		}
	}
	if len(with) > 0 {
		if speaks || len(out) == 0 || rest != 0 {
			out, rest = append(out, rooms.Saying{ReplyTo: of(rest)}), 0
		}
		out[len(out)-1].Files = with
	}
	if len(chosen.sticker) > 0 {
		out, rest = append(out, rooms.Saying{Files: chosen.sticker, ReplyTo: of(rest)}), 0
	}
	switch {
	case rest != 0:
		return nil, w.voice.Say("quote_alone"), nil
	case len(out) == 0:
		return nil, w.voice.Say("say_empty"), nil
	}
	return out, "", nil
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

// quoted looks up what some messages quote. refused is what to answer when one of these is
// not there to be quoted.
func (w *wake) quoted(tx pgx.Tx, call rooms.Call, all []rooms.Saying, whisper bool) (refused string, err error) {
	for i, one := range all {
		if one.ReplyTo == nil {
			continue
		}
		to, res, err := call.Replied(w.ctx, tx, one.ReplyTo.Event, whisper)
		if err != nil {
			return "", err
		}
		if res != nil {
			return w.voice.Room(*res), nil
		}
		all[i].ReplyTo = to
	}
	return "", nil
}

// numberOf reads the id of a message as models write it, also as a number; 0 when they
// mean none.
func numberOf(raw json.RawMessage) (int64, bool) {
	text := strings.TrimSpace(string(raw))
	var s string
	if json.Unmarshal(raw, &s) == nil { // so it does for null
		text = strings.TrimSpace(s)
	}
	if text == "" {
		return 0, true
	}
	return notation.ReadMessage(text)
}

// elsewhere is what to answer when a message that some quote is not where they go; empty when
// all are.
func (w *wake) elsewhere(tx pgx.Tx, route im.Route, all []rooms.Saying) (refused string, err error) {
	if w.r.IM == nil {
		return "", nil
	}
	for _, to := range rooms.Quoted(all) {
		if there, err := w.r.IM.CanReply(w.ctx, tx, route, to.Event); err != nil {
			return "", err
		} else if !there {
			return w.voice.NotThere(route, to.Event), nil
		}
	}
	return "", nil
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
	return w.tool(toolReact, param{"message", typeText}, param{"emoji", typeTextOrNull})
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
