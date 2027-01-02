package wake

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/notation"
	"github.com/letterati/letterati/internal/reminders"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

// In a private chat and in a group on a messaging platform (internal/rooms) an agent talks
// with people who are not the user. What it knows of the user is neither before it there
// nor to be found: it has tools of its own, each of which goes no further than that
// conversation and whoever is in it. They are a list of their own and run here, not among
// those of other conversations, so that a tool that is made for those is not in these
// unless somebody puts it there.

// outside reports whether the agent is in such a conversation.
func (w *wake) outside() bool { return w.agent.Outside != "" }

func (w *wake) outsideTools() []llm.Tool {
	say := w.sayParams()
	if w.voice.Group != nil && len(w.voice.Group.Agents) > 0 {
		say = append(say, param{"to", typeTextsOrNull})
	}
	var drive []llm.Tool
	if w.voice.Drive {
		say, drive = append(say, param{"files", typeTextsOrNull}), w.driveTools()
	}
	return slices.Concat([]llm.Tool{
		w.tool(toolSay, append(say, param{"whisper", typeYesOrNull})...),
		w.reactTool(),
		w.tool(toolReadMemory, param{"start_line", typeNumberOrNull}),
		w.tool(toolEditMemory, param{"old_text", typeText}, param{"new_text", typeText}),
		w.tool(toolSearchPast, param{"words", typeTextOrNull}, param{"from", typeTextOrNull}, param{"to", typeTextOrNull}),
	}, w.sentTools(), drive, []llm.Tool{
		w.tool(toolRoomHistory, param{"before", typeNumberOrNull}),
		w.tool(toolPassOn, param{"text", typeText}),
	}, w.reminderTools(), []llm.Tool{ // it listens to nothing but this conversation, where no coding agent is
		w.tool(toolListen, param{"event", `"string","enum":["` + events.OnMessage + `","` + events.OnReaction + `"]`}, param{"filter", typeTextOrNull},
			param{"once", typeYesOrNull}, param{"text", typeText}),
	}, w.programTools())
}

// actOutside is act there. Whatever the model calls, also by what an earlier context
// had, only these are run.
func (w *wake) actOutside(step int64, i int, c llm.ToolCall) error {
	if spacetools.Is(c.Name) && w.offered(c.Name) && c.Raw == "" {
		return w.actInSpace(step, i, c)
	}
	if w.ofPictures(c) {
		return w.usePictures(step, c)
	}
	if c.Name == toolReadAttachment && w.offered(c.Name) && c.Raw == "" {
		return w.readAttachment(c)
	}
	if c.Name == toolRunJS && w.offered(c.Name) && c.Raw == "" {
		return w.runJS(step, i, c)
	}
	if c.Name == toolDescribe && w.offered(c.Name) && c.Raw == "" {
		return w.describe(c)
	}
	var args struct {
		Text    texts  `json:"text"`
		Sticker string `json:"sticker"`
		Voice   bool   `json:"voice"`
		Whisper bool   `json:"whisper"`
		Old     string `json:"old_text"`
		New     string `json:"new_text"`
		Start   int    `json:"start_line"`
		Words   string `json:"words"`
		From    string `json:"from"`
		// To is a time in one tool and names in another.
		To     json.RawMessage `json:"to"`
		Before int64           `json:"before"`
		Time   string          `json:"time"`
		Repeat string          `json:"repeat"`
		Until  string          `json:"until"`
		ID     string          `json:"id"`
		Event  string          `json:"event"`
		Filter string          `json:"filter"`
		Once   bool            `json:"once"`
		File   notation.Number `json:"file"`
		// Of what it puts on a message.
		Message json.RawMessage `json:"message"`
		Emoji   string          `json:"emoji"`
	}
	refused := ""
	if !w.offered(c.Name) {
		refused = "unknown_tool"
	} else if c.Raw != "" || json.Unmarshal(c.Args, &args) != nil {
		refused = "bad_arguments"
	}
	text := events.Clean(strings.Join(args.Text, "\n"))
	wordless := text == "" || utf8.RuneCountInString(text) > maxSay
	present := w.watched
	if refused == "" && c.Name == toolSay && args.Whisper && w.r.IM != nil {
		var err error
		if present, err = w.r.IM.Watched(w.ctx, w.agent.Conversation); err != nil {
			return err
		}
	}
	ids, done, err := w.fetch(step, i, c)
	if done || err != nil {
		return err
	}
	return w.answerAloud(c, func(tx pgx.Tx, t *timeline.Writer) (string, bool, error) {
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
		if refused != "" {
			return no(refused)
		}
		call := w.call(step, i)
		switch c.Name {
		case toolSay:
			if saysNothing(c) {
				return w.voice.Say("say_nothing"), true, nil
			}
			if held, err := w.overtaken(tx, step); err != nil || held {
				return w.voice.Say("say_held"), false, err
			}
			with, err := w.taken(tx, ids...)
			if err != nil {
				return "", false, err
			}
			all, refused, err := w.sayings(tx, args.Text, args.Voice, with, args.Sticker)
			if err != nil || refused != "" {
				return refused, false, err
			}
			var to texts
			if w.voice.Group != nil && args.To != nil && json.Unmarshal(args.To, &to) != nil {
				return no("bad_arguments")
			}
			if refused, err := w.quoted(tx, call, all, args.Whisper); err != nil || refused != "" {
				return refused, false, err
			}
			if w.voice.Group != nil {
				return w.sayInGroup(tx, t, call, all, to, args.Whisper, present)
			}
			return w.sayPrivate(tx, t, call, all, args.Whisper, present)
		case toolReact:
			return w.react(tx, call, args.Message, args.Emoji)
		case toolReadMemory:
			if g := w.voice.Group; g != nil {
				return remembered(memory.ReadGroup(w.ctx, tx, w.agent.ID, g.ID, rooms.Directory(g.ID), args.Start))
			}
			return remembered(memory.ReadPerson(w.ctx, tx, w.agent.ID, w.voice.Private.Person, rooms.Directory(w.voice.Private.ID), args.Start))
		case toolEditMemory:
			change := memory.Change{Agent: w.agent.ID, Step: step, At: call.Now, Old: args.Old, New: args.New}
			if g := w.voice.Group; g != nil {
				change.Name = rooms.Directory(g.ID)
				return remembered(memory.EditGroup(w.ctx, tx, g.ID, change))
			}
			change.Name = rooms.Directory(w.voice.Private.ID)
			return remembered(memory.EditPerson(w.ctx, tx, w.voice.Private.Person, change))
		case toolSearchPast:
			var to string
			if args.To != nil && json.Unmarshal(args.To, &to) != nil {
				return no("bad_arguments")
			}
			return w.search(tx, memory.Search{
				Agent: w.agent.ID, Only: w.agent.Member, Here: w.agent.Conversation, Context: w.now.ID, Words: args.Words, From: args.From, To: to, Zone: w.zone, Code: w.in != nil,
			})
		case toolSetReminder:
			return w.remind(tx, reminders.New{Time: args.Time, Text: text, Repeat: args.Repeat, Until: args.Until})
		case toolListWakes:
			return w.listWakes(tx, call)
		case toolCancelWake:
			return w.cancelWake(tx, call, args.ID)
		case toolListen:
			return told(call.Listen(w.ctx, tx, rooms.Listening{On: args.Event, Filter: args.Filter, Text: text, Once: args.Once}))
		case toolRoomHistory:
			res, err := call.History(w.ctx, tx, "", args.Before)
			if err != nil {
				return "", false, err
			}
			text, err := w.lines(tx, res)
			return text, !res.Refused, err
		case toolPassOn:
			if wordless {
				return no("room_empty")
			}
			res, err := call.Pass(w.ctx, tx, "", text)
			if err == nil {
				w.passed(tx, res.Passed)
			}
			return told(res, err)
		}
		return no("unknown_tool")
	})
}

// sayPrivate says something to the external person through the agent's account, or to the user
// alone. Both the access and the account are asked in the transaction that writes it
// down, so nothing is said to somebody it cannot get to.
func (w *wake) sayPrivate(tx pgx.Tx, t *timeline.Writer, call rooms.Call, all []rooms.Saying, whisper, present bool) (string, bool, error) {
	again, err := w.hasSaid(tx, all, whisper)
	if err != nil {
		return "", false, err
	}
	if again {
		return w.voice.Say("say_again"), false, nil
	}
	var route im.Route
	if !whisper {
		chat, err := rooms.PrivateHere(w.ctx, tx, w.agent.Conversation)
		if err != nil {
			return "", false, err
		}
		if w.r.IM != nil {
			if route, err = w.r.IM.RoutePrivate(w.ctx, tx, chat); err != nil {
				return "", false, err
			}
		}
		if chat.Open && route.Via == nil {
			return w.voice.Say("private_unreachable"), false, nil
		}
		call.Via = route.Via
		if refused, err := w.elsewhere(tx, route, all); err != nil || refused != "" {
			return refused, false, err
		}
		if whys := w.carried(route, all); len(whys) > 0 {
			return w.unnamed(whys), false, nil
		}
	}
	res, err := call.SayPrivate(w.ctx, tx, all, whisper)
	if err != nil || res.Refused {
		return w.voice.Room(res), false, err
	}
	left, err := w.send(tx, t, route, res.Events, all)
	if err != nil {
		return "", false, err
	}
	if whisper {
		return w.voice.Whispered(res.Events, present), true, nil
	}
	return w.voice.Sent(route, res.Events, left, false), true, nil
}

// sayInGroup says something in the group through the agent's account, to all who are
// there and to some of the other agents by name, or to the user alone. As in a private
// chat it is asked in the same transaction whether that is possible.
func (w *wake) sayInGroup(tx pgx.Tx, t *timeline.Writer, call rooms.Call, all []rooms.Saying, to texts, whisper, present bool) (string, bool, error) {
	again, err := w.hasSaid(tx, all, whisper)
	if err != nil {
		return "", false, err
	}
	if again {
		return w.voice.Say("say_again"), false, nil
	}
	var route im.Route
	var members []uuid.UUID
	var topic *events.Topic
	if !whisper {
		here, err := call.Group(w.ctx, tx)
		if err != nil {
			return "", false, err
		}
		if len(here.Agents) > 0 && to == nil && len(rooms.Quoted(all)) == 0 && !w.reminded { // as in a room
			res, err := call.Waiting(w.ctx, tx)
			if err != nil {
				return "", false, err
			}
			if len(res.Names) > 0 {
				w.reminded = true
				return w.voice.Room(res), false, nil
			}
		}
		named, agents, bad, err := call.Named(w.ctx, tx, to, rooms.Quoted(all))
		if err != nil {
			return "", false, err
		}
		if bad != nil {
			return w.voice.Room(*bad), false, nil
		}
		if topic, bad, err = call.TopicFor(w.ctx, tx, rooms.Quoted(all)); err != nil {
			return "", false, err
		}
		if bad != nil {
			return w.voice.Room(*bad), false, nil
		}
		if w.r.IM != nil {
			if route, err = w.r.IM.RouteGroup(w.ctx, tx, w.agent.ID, here, topic, agents); err != nil {
				return "", false, err
			}
		}
		if route.Via == nil {
			return w.voice.Say("group_unreachable"), false, nil
		}
		call.Via = route.Via
		if refused, err := w.elsewhere(tx, route, all); err != nil || refused != "" {
			return refused, false, err
		}
		if whys := w.carried(route, all); len(whys) > 0 {
			return w.unnamed(whys), false, nil
		}
		members = named
	}
	res, err := call.SayInGroup(w.ctx, tx, all, members, topic, whisper)
	if err != nil || res.Refused {
		return w.voice.Room(res), false, err
	}
	left, err := w.send(tx, t, route, res.Events, all)
	if err != nil {
		return "", false, err
	}
	if whisper {
		return w.voice.Whispered(res.Events, present), true, nil
	}
	return w.voice.SentToGroup(route, res, left), true, nil
}

// watch looks whether the user has the conversation open. Coming and going wakes nobody:
// the agent is told how it is when it wakes, and before its next step when that is another.
func (w *wake) watch() (err error) {
	if w.outside() && w.r.IM != nil {
		w.watched, err = w.r.IM.Watched(w.ctx, w.agent.Conversation)
	}
	return err
}

// tellWatched writes that down for the agent, where it stands until the context after this
// one.
func (w *wake) tellWatched(t *timeline.Writer) error {
	w.heard = w.now.ID
	_, err := t.Record(w.ctx, w.now.ID, timeline.KindNote, 0, timeline.Note{Text: w.voice.Watched(w.watched), About: "watched", Once: true})
	return err
}

// admit is what of an inbox the agent looks at. It turns to what somebody from outside is
// behind only as often as the user lets it, whether they said it here or it listens for it
// from here, and what is left waits until it may again. Where something else wakes it, it
// sees what waits along with that, and it does not count; nor does what is said in a group
// and does not wake it, or a reaction or an edit that does not. last says how it stands here when this
// was the last time for now. Unless it counts, that is only asked.
func (w *wake) admit(tx pgx.Tx, inbox []dbq.InboxRow, counts bool) (_ []dbq.InboxRow, last rooms.Wakes, _ error) {
	turn := rooms.MayWake
	if counts {
		turn = rooms.TakeWake
	}
	private := w.outside() && w.voice.Group == nil
	if slices.ContainsFunc(inbox, func(d dbq.InboxRow) bool { return d.Wakes && d.CountedFor == uuid.Nil }) {
		return inbox, last, nil
	}
	may := map[uuid.UUID]bool{} // for each conversation that they are in
	for _, d := range inbox {
		if _, known := may[d.CountedFor]; known || d.CountedFor == uuid.Nil || !d.Wakes && (!private || d.Event.Kind == events.KindReaction || d.Event.Kind == events.KindEdited) {
			continue
		}
		ok, left, err := turn(w.ctx, tx, d.CountedFor, w.r.Clock.Now())
		if err != nil {
			return nil, last, err
		}
		if may[d.CountedFor] = ok; ok && d.CountedFor == w.agent.Member {
			last = left
		}
	}
	return slices.DeleteFunc(inbox, func(d dbq.InboxRow) bool {
		ok, known := may[d.CountedFor]
		return known && !ok
	}), last, nil
}
