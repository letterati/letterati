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
	return []llm.Tool{
		w.tool(toolSay, append(say, param{"whisper", typeYesOrNull})...),
		w.reactTool(),
		w.tool(toolReadMemory, param{"start_line", typeNumberOrNull}),
		w.tool(toolEditMemory, param{"old_text", typeText}, param{"new_text", typeText}),
		w.tool(toolSearchPast, param{"words", typeTextOrNull}, param{"from", typeTextOrNull}, param{"to", typeTextOrNull}),
		w.tool(toolReminder, reminderParams...),
		w.tool(toolViewPicture, param{"file", typeText}),
		w.stickerTool(),
		w.tool(toolRoomHistory, param{"before", typeNumberOrNull}),
		w.tool(toolPassOn, param{"text", typeText}),
	}
}

// actOutside is act there. Whatever the model calls, also by what an earlier context
// had, only these are run.
func (w *wake) actOutside(step int64, i int, c llm.ToolCall) error {
	if c.Name == toolSticker && w.offered(c.Name) && c.Raw == "" {
		return w.useStickers(step, c)
	}
	var args struct {
		Text    texts           `json:"text"`
		Sticker string          `json:"sticker"`
		Voice   bool            `json:"voice"`
		Whisper bool            `json:"whisper"`
		ReplyTo json.RawMessage `json:"reply_to"`
		Old     string          `json:"old_text"`
		New     string          `json:"new_text"`
		Start   int             `json:"start_line"`
		Words   string          `json:"words"`
		From    string          `json:"from"`
		// To is a time in one tool and names in another.
		To       json.RawMessage `json:"to"`
		Before   int64           `json:"before"`
		Action   string          `json:"action"`
		Time     string          `json:"time"`
		Repeat   string          `json:"repeat"`
		Until    string          `json:"until"`
		Zone     string          `json:"time_zone"`
		Reminder notation.Number `json:"reminder"`
		File     notation.Number `json:"file"`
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
			all, ok, err := w.sayings(tx, args.Text, speaks, nil, chosen)
			if err != nil {
				return "", false, err
			}
			if !ok {
				return no(unsaid(args.Text))
			}
			var to texts
			if w.voice.Group != nil && args.To != nil && json.Unmarshal(args.To, &to) != nil {
				return no("bad_arguments")
			}
			if refused, bad, err := w.reply(tx, call, all, args.ReplyTo, args.Whisper); err != nil || bad {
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
				return remembered(memory.ReadGroup(w.ctx, tx, w.agent.ID, g.ID, g.Name, args.Start))
			}
			return remembered(memory.ReadNotes(w.ctx, tx, w.agent.ID, w.voice.Private.Person, w.voice.Private.Name, args.Start))
		case toolEditMemory:
			change := memory.Change{Agent: w.agent.ID, Step: step, At: call.Now, Old: args.Old, New: args.New}
			if g := w.voice.Group; g != nil {
				change.Name = g.Name
				return remembered(memory.EditGroup(w.ctx, tx, g.ID, change))
			}
			change.Name = w.voice.Private.Name
			return remembered(memory.EditNotes(w.ctx, tx, w.voice.Private.Person, change))
		case toolSearchPast:
			var to string
			if args.To != nil && json.Unmarshal(args.To, &to) != nil {
				return no("bad_arguments")
			}
			return w.search(tx, memory.Search{
				Agent: w.agent.ID, Only: w.agent.Member, Here: w.agent.Conversation, Context: w.now.ID, Words: args.Words, From: args.From, To: to, Zone: w.zone,
			})
		case toolReminder:
			res, err := w.remind(tx, args.Action, int32(args.Reminder), //nolint:gosec // notation reads no more
				reminders.New{Time: args.Time, Text: text, Repeat: args.Repeat, Until: args.Until, Zone: args.Zone})
			if err != nil {
				return "", false, err
			}
			return w.voice.Reminder(res), !res.Refused, nil
		case toolViewPicture:
			return w.picture(w.r.Files.In(w.ctx, tx, w.agent.Conversation, w.agent.ID, int64(args.File)))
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
		if there, err := w.canReply(tx, route, all); err != nil || !there {
			return w.notThere(route, all, err)
		}
		if whys := w.carried(route, all); len(whys) > 0 {
			return w.unnamed(whys)
		}
	}
	res, err := call.SayPrivate(w.ctx, tx, all, whisper)
	if err != nil || res.Refused {
		return w.voice.Room(res), false, err
	}
	if _, err := w.send(tx, t, route, res.Events, all); err != nil {
		return "", false, err
	}
	if whisper {
		return w.voice.Whispered(res.Events, present), true, nil
	}
	return w.voice.Sent(route, res.Events, nil, false), true, nil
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
		if len(here.Agents) > 0 && to == nil && all[0].ReplyTo == nil && !w.reminded { // as in a room
			res, err := call.Waiting(w.ctx, tx)
			if err != nil {
				return "", false, err
			}
			if len(res.Names) > 0 {
				w.reminded = true
				return w.voice.Room(res), false, nil
			}
		}
		named, agents, bad, err := call.Named(w.ctx, tx, to, all[0].ReplyTo)
		if err != nil {
			return "", false, err
		}
		if bad != nil {
			return w.voice.Room(*bad), false, nil
		}
		if topic, err = call.TopicFor(w.ctx, tx, all[0].ReplyTo); err != nil {
			return "", false, err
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
		if there, err := w.canReply(tx, route, all); err != nil || !there {
			return w.notThere(route, all, err)
		}
		if whys := w.carried(route, all); len(whys) > 0 {
			return w.unnamed(whys)
		}
		members = named
	}
	res, err := call.SayInGroup(w.ctx, tx, all, members, topic, whisper)
	if err != nil || res.Refused {
		return w.voice.Room(res), false, err
	}
	if _, err := w.send(tx, t, route, res.Events, all); err != nil {
		return "", false, err
	}
	if whisper {
		return w.voice.Whispered(res.Events, present), true, nil
	}
	return w.voice.SentToGroup(route, res), true, nil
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
	_, err := t.Record(w.ctx, w.now.ID, timeline.KindNote, 0, timeline.Note{Text: w.voice.Watched(w.watched), Once: true})
	return err
}

// admit is what of an inbox the agent looks at where people from outside speak. It turns
// to what they said only as often as the user lets it, and what is left waits until it may
// again. Where something else wakes it, it sees what waits along with that, and it does
// not count; nor does what is said in a group and does not wake it, or a reaction that does
// not. last says how it stands when this was the last time for now.
func (w *wake) admit(tx pgx.Tx, inbox []dbq.InboxRow) (_ []dbq.InboxRow, last rooms.Wakes, _ error) {
	counts := func(d dbq.InboxRow) bool {
		return d.ByExternal && (d.Wakes || w.voice.Group == nil && d.Event.Kind != events.KindReaction)
	}
	if !w.outside() || !slices.ContainsFunc(inbox, counts) ||
		slices.ContainsFunc(inbox, func(d dbq.InboxRow) bool { return d.Wakes && !d.ByExternal }) {
		return inbox, rooms.Wakes{}, nil
	}
	may, left, err := rooms.TakeWake(w.ctx, tx, w.agent.Member, w.r.Clock.Now())
	if err != nil {
		return nil, rooms.Wakes{}, err
	}
	if !may {
		return slices.DeleteFunc(inbox, func(d dbq.InboxRow) bool { return d.ByExternal }), rooms.Wakes{}, nil
	}
	return inbox, left, nil
}
