package wake

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/reminders"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/timeline"
)

// In a private chat (internal/rooms) an agent talks with somebody who is not the user.
// What it knows of the user is neither before it there nor to be found: it has tools of
// its own, each of which goes no further than that chat and that person. They are a
// list of their own and run here, not among those of other conversations, so that a
// tool that is made for those is not in this one unless somebody puts it there.

func (w *wake) privateTools() []llm.Tool {
	return []llm.Tool{
		w.tool(toolSay, param{"text", typeTexts}, param{"reply_to", typeNumberOrNull}, param{"whisper", typeYesOrNull}),
		w.tool(toolReadMemory, param{"start_line", typeNumberOrNull}),
		w.tool(toolEditMemory, param{"old_text", typeText}, param{"new_text", typeText}),
		w.tool(toolSearchPast, param{"words", typeTextOrNull}, param{"from", typeTextOrNull}, param{"to", typeTextOrNull}),
		w.tool(toolReminder, reminderParams...),
		w.tool(toolViewPicture, param{"number", typeNumber}),
		w.tool(toolRoomHistory, param{"before", typeNumberOrNull}),
		w.tool(toolPassOn, param{"text", typeText}),
	}
}

// actPrivate is act there. Whatever the model calls, also by what an earlier context
// had, only these are run.
func (w *wake) actPrivate(step int64, i int, c llm.ToolCall) error {
	var args struct {
		Text    texts           `json:"text"`
		Whisper bool            `json:"whisper"`
		ReplyTo json.RawMessage `json:"reply_to"`
		Old     string          `json:"old_text"`
		New     string          `json:"new_text"`
		Start   int             `json:"start_line"`
		Words   string          `json:"words"`
		From    string          `json:"from"`
		To      string          `json:"to"`
		Before  int64           `json:"before"`
		Action  string          `json:"action"`
		Time    string          `json:"time"`
		Repeat  string          `json:"repeat"`
		Until   string          `json:"until"`
		Zone    string          `json:"time_zone"`
		Number  int64           `json:"number"`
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
	return w.answer(c, func(tx pgx.Tx, t *timeline.Writer) (string, bool, error) {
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
			all, ok := sayings(args.Text, nil)
			if !ok {
				return no(unsaid(args.Text))
			}
			if refused, bad, err := w.reply(tx, call, all, args.ReplyTo, args.Whisper); err != nil || bad {
				return refused, false, err
			}
			return w.sayPrivate(tx, t, call, all, args.Whisper, present)
		case toolReadMemory:
			return remembered(memory.ReadNotes(w.ctx, tx, w.agent.ID, w.voice.Private.Person, w.voice.Private.Name, args.Start))
		case toolEditMemory:
			return remembered(memory.EditNotes(w.ctx, tx, w.voice.Private.Person, memory.Change{
				Agent: w.agent.ID, Step: step, At: call.Now, Name: w.voice.Private.Name, Old: args.Old, New: args.New,
			}))
		case toolSearchPast:
			return remembered(memory.Search{
				Agent: w.agent.ID, Only: w.agent.Member, Here: w.agent.Conversation, Context: w.now.ID, Words: args.Words, From: args.From, To: args.To, Zone: w.zone,
			}.Past(w.ctx, tx))
		case toolReminder:
			res, err := w.remind(tx, args.Action, int32(min(args.Number, math.MaxInt32)), //nolint:gosec // see there
				reminders.New{Time: args.Time, Text: text, Repeat: args.Repeat, Until: args.Until, Zone: args.Zone})
			if err != nil {
				return "", false, err
			}
			return w.voice.Reminder(res), !res.Refused, nil
		case toolViewPicture:
			return w.picture(w.r.Files.In(w.ctx, tx, w.agent.Conversation, args.Number))
		case toolRoomHistory:
			return told(call.History(w.ctx, tx, "", args.Before))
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
	return w.voice.Sent(route, res.Events, nil), true, nil
}

// watch looks whether the user has the private chat open. Coming and going wakes nobody:
// the agent is told how it is when it wakes, and before its next step when that is another.
func (w *wake) watch() (err error) {
	if w.agent.Private && w.r.IM != nil {
		w.watched, err = w.r.IM.Watched(w.ctx, w.agent.Conversation)
	}
	return err
}

// admit is what of an inbox the agent looks at in a private chat. It turns to what the
// external person said only as often as the user lets it, and what is left waits until it may
// again. Where something else wakes it, it sees what waits along with that, and it does
// not count. last says how it stands when this was the last time for now.
func (w *wake) admit(tx pgx.Tx, inbox []dbq.InboxRow) (_ []dbq.InboxRow, last rooms.Wakes, _ error) {
	if !w.agent.Private || !slices.ContainsFunc(inbox, func(d dbq.InboxRow) bool { return d.ByExternal }) ||
		slices.ContainsFunc(inbox, func(d dbq.InboxRow) bool { return d.Wakes && !d.ByExternal }) {
		return inbox, rooms.Wakes{}, nil
	}
	may, left, err := rooms.TakeWake(w.ctx, tx, w.agent.Conversation, w.r.Clock.Now())
	if err != nil {
		return nil, rooms.Wakes{}, err
	}
	if !may {
		return slices.DeleteFunc(inbox, func(d dbq.InboxRow) bool { return d.ByExternal }), rooms.Wakes{}, nil
	}
	return inbox, left, nil
}
