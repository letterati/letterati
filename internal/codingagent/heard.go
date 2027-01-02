package codingagent

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
)

// background is how many of the last events of a room are looked at for one
// that has lost its session, or has just come.
const background = 30

// isFor says that something was said to the coding agent, and not just where it
// is.
func isFor(m dbq.CodingInboxRow) bool { return m.Wakes }

// inputID is what a message is called as an input: what the page called it that
// the user wrote it on or nudged on, which no other has, or that of what they entered, or else
// a name of its own.
// A stop finds by this what a process was given (ShelveDeliveriesIn).
func (w *worker) inputID(m dbq.CodingInboxRow) string {
	for _, by := range []string{rooms.UserRequest, rooms.NudgeRequest} {
		if id, ok := strings.CutPrefix(m.Event.RequestID, by); ok {
			return id
		}
	}
	if id, ok := strings.CutPrefix(m.Event.RequestID, rooms.SecretRequest); ok {
		id, _, _ = strings.Cut(id, ":")
		return id
	}
	return uuid.NewSHA1(w.id, []byte("heard:"+m.Event.RequestID)).String()
}

// inputs are what the program is told of what it has not taken. Whatever is for
// it becomes one input, with what was said before that and was not: an agent was
// there then, and so it is written who says what to whom. Alone with the user it
// is told their very words, and all of them; some were for it until they stopped
// the room.
//
// before is what was said earlier, for one that does not have it in mind: it has
// lost its session, or w.came says that it was not there yet. The text
// goes by what was said and nothing else, so that an input that is given again
// is the same.
func (w *worker) inputs(ctx context.Context, inbox []dbq.CodingInboxRow, before []events.Event) ([]driver.Input, error) {
	shared := func(m dbq.CodingInboxRow) bool { return m.Shared }
	remembered := slices.ContainsFunc(before, func(e events.Event) bool { return !e.ByUser && e.Author != w.id }) // by an agent
	user, self := prompt.CodingNames(w.row.CodingAgent.Language)
	called, err := rooms.Names(ctx, w.Pool, w.row.ConversationID, w.id, user, self, "")
	if err != nil {
		return nil, err
	}
	give := func(m dbq.CodingInboxRow, text string, sent []prompt.Sent) driver.Input {
		return driver.Input{ID: w.inputID(m), Text: text, Pictures: pictures(sent)}
	}
	var out []driver.Input
	var along []dbq.CodingInboxRow
	for _, m := range inbox {
		along = append(along, m)
		if !isFor(m) {
			continue
		}
		if remembered || slices.ContainsFunc(along, shared) {
			var lines []rooms.Line
			for _, e := range before {
				l, err := heardLine(e, called)
				if err != nil {
					return nil, err
				}
				lines = append(lines, l)
			}
			for _, a := range along {
				l, err := heardLine(events.FromRow(a.Event, a.Author), called)
				if err != nil {
					return nil, err
				}
				lines = append(lines, l)
			}
			last := len(lines) - 1
			sent := make([][]prompt.Sent, len(lines))
			for i, l := range lines {
				sent[i] = w.sent(l.Files)
			}
			out = append(out, give(m, prompt.CodingHeard(w.row.CodingAgent.Language, lines[:last], lines[last], sent, w.recalls(before)), slices.Concat(sent...)))
			before, remembered = nil, false
		} else {
			for _, a := range along {
				var sent []prompt.Sent
				text := prompt.CodingNudge(w.row.CodingAgent.Language)
				switch e := events.FromRow(a.Event, a.Author); e.Kind {
				case events.KindNudge:
				case events.KindSecretSettled:
					var s events.SecretSettled
					if err := e.Decode(&s); err != nil {
						return nil, err
					}
					text = prompt.CodingSecret(w.row.CodingAgent.Language, s)
				default:
					var said events.Message
					if err := e.Decode(&said); err != nil {
						return nil, err
					}
					sent = w.sent(said.Files)
					text = prompt.CodingSaid(w.row.CodingAgent.Language, lineOf(said, called), sent)
				}
				if len(before) > 0 {
					if text, err = w.reminded(before, called, text); err != nil {
						return nil, err
					}
					before = nil
				}
				out = append(out, give(a, text, sent))
			}
		}
		along = nil
	}
	return out, nil
}

// recalls says why it is told what was said before, if it is.
func (w *worker) recalls(before []events.Event) prompt.Recalls {
	switch {
	case len(before) == 0:
		return prompt.RecallsAll
	case w.came:
		return prompt.RecallsCame
	}
	return prompt.RecallsLost
}

// reminded is what the user says to one that does not have in mind what was said
// in the room before, with that.
func (w *worker) reminded(before []events.Event, called map[uuid.UUID]rooms.Called, text string) (string, error) {
	var lines []rooms.Line
	for _, e := range before {
		var m events.Message
		if err := e.Decode(&m); err != nil {
			return "", err
		}
		l := lineOf(m, called)
		if e.ByUser {
			l.By = "user"
		}
		lines = append(lines, l)
	}
	return prompt.CodingBackground(w.row.CodingAgent.Language, lines, text, w.recalls(before)), nil
}

// heardLine is what somebody said in a room, for the coding agent there. It is told no
// more of a custom emoji than the one that it stands for.
func heardLine(e events.Event, called map[uuid.UUID]rooms.Called) (rooms.Line, error) {
	l, err := rooms.LineOf(e, called)
	l.Text = events.WithoutTags(l.Text, nil)
	return l, err
}

// lineOf is a message where the coding agent is alone with the user, in their very words.
func lineOf(m events.Message, called map[uuid.UUID]rooms.Called) rooms.Line {
	l := rooms.Line{Text: events.WithoutTags(m.Text, m.Emoji), Files: m.Files, Quote: m.Quote, ReplyTo: m.ReplyTo}
	if m.ReplyTo != nil {
		l.ReplyBy = called[m.ReplyTo.By].Name
	}
	return l
}

// takenWith are the messages that an input told of, as far as they are pending
// still: its own, and those that went along with it. given are the inputs the
// program has not taken.
func (w *worker) takenWith(inbox []dbq.CodingInboxRow, input string, given []string) []dbq.CodingInboxRow {
	at := slices.IndexFunc(inbox, func(m dbq.CodingInboxRow) bool { return w.inputID(m) == input })
	if at < 0 {
		return nil
	}
	var out []dbq.CodingInboxRow
	for _, m := range slices.Backward(inbox[:at]) {
		if isFor(m) || slices.Contains(given, w.inputID(m)) {
			break
		}
		out = append(out, m)
	}
	return append(out, inbox[at])
}
