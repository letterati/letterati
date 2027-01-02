package wake

import (
	"encoding/json"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/rooms"
)

// call is what the agent does with one call of a tool, by the step and its
// place in that.
func (w *wake) call(step int64, i int) rooms.Call {
	id := fmt.Sprintf("%s:%d:%d", w.agent.ID, step, i)
	if w.in != nil { // each call of a program counts by itself
		id += fmt.Sprintf(":%d", w.in.number)
	}
	return rooms.Call{
		Agent: w.agent.ID, Member: w.agent.Member, Conversation: w.agent.Conversation,
		ID: id, Now: w.r.Clock.Now(), Code: w.in != nil, Apart: w.outside(),
		User: w.voice.Say("user"), Self: w.voice.Say("you"), Address: w.voice.Address, Coding: w.voice.Coders,
		Rooms: w.voice.RoomsAt,
	}
}

// meet finds out whom the agent can bring together, and where the room works that it
// is in. A coding agent it can bring when it has a Space for it, and into the room it is
// in when that takes one.
func (w *wake) meet() error {
	call := w.call(0, 0)
	if w.outside() {
		return w.enter(w.r.Pool)
	}
	others, err := call.Others(w.ctx, w.r.Pool)
	if err != nil {
		return err
	}
	w.voice.Others = others
	w.voice.MeetsCoders = w.r.Coding != nil && len(w.voice.Spaces) > 0
	all, err := rooms.People(w.ctx, w.r.Pool, "", "")
	if err != nil {
		return err
	}
	w.voice.MeetsOthers = slices.ContainsFunc(all, func(p rooms.Person) bool { return !p.User && !p.Dormant && p.ID != w.agent.ID })
	if w.agent.Room {
		if w.voice.Works, err = call.Works(w.ctx, w.r.Pool); err != nil {
			return err
		}
		if w.voice.Beside, err = call.Beside(w.ctx, w.r.Pool); err != nil {
			return err
		}
		if w.voice.MeetsCoders {
			no, err := call.NoCoding(w.ctx, w.r.Pool)
			if err != nil {
				return err
			}
			w.voice.Coders = no == nil
		}
	} else {
		w.voice.Coders = w.voice.MeetsCoders
	}
	if w.voice.Outside, w.voice.Grouped, err = call.Outside(w.ctx, w.r.Pool); err != nil {
		return err
	}
	public, err := memory.Public(w.ctx, w.r.Pool, w.agent.ID)
	if err != nil {
		return err
	}
	w.voice.Public = w.voice.Outside || w.voice.Grouped || public != ""
	listed, err := call.List(w.ctx, w.r.Pool, false)
	w.voice.KnowsCoding = w.voice.MeetsCoders || w.voice.SeesAgentless || slices.ContainsFunc(listed.Listed, func(l rooms.Listed) bool { return l.Coding })
	return err
}

// enter reads who or what the conversation is that people from outside speak in.
func (w *wake) enter(q dbq.DBTX) error {
	switch w.agent.Outside {
	case events.OutsidePrivate:
		chat, err := rooms.PrivateHere(w.ctx, q, w.agent.Conversation)
		w.voice.Private = &chat
		return err
	case events.OutsideGroup:
		here, err := w.call(0, 0).Group(w.ctx, q)
		w.voice.Group = &here
		return err
	}
	return fmt.Errorf("nothing is known of conversations that are %q", w.agent.Outside)
}

// stands returns errHalted when the member's work in its conversation is over.
func (w *wake) stands(tx dbq.DBTX) error {
	all, err := rooms.Stand(w.ctx, tx, w.agent.Member)
	if err != nil {
		return err
	}
	s := all[w.agent.Member]
	if w.mark < 0 {
		w.mark = s.Halted
		w.r.began(w.agent.Member, w.mark)
		// The user may have stopped it since it was found to be due.
		if due, err := dbq.New(tx).HasWake(w.ctx, w.agent.Member); err != nil {
			return err
		} else if !due {
			return errHalted
		}
	}
	if w.over(s) {
		return errHalted
	}
	return nil
}

// over reports whether how the member stands ends what was begun in this wake.
func (w *wake) over(s rooms.Standing) bool { return s.Out || s.Dormant || s.Halted != w.mark }

// catchUp is what an agent that was brought into a room is told of what was
// said there before; empty when somebody else was, or nothing was said.
func (w *wake) catchUp(tx pgx.Tx, e events.Event) (string, error) {
	var joined events.Member
	if err := e.Decode(&joined); err != nil || joined.Member != w.agent.Member {
		return "", err
	}
	res, err := w.call(0, 0).Before(w.ctx, tx, e.ID)
	if err != nil || len(res.Page.Lines) == 0 {
		return "", err
	}
	return w.lines(tx, res)
}

// How much of what others said to each other an agent is shown at once, in
// messages and in characters.
const (
	maxAside     = 50
	maxAsideText = 30_000
)

// pile is what an agent is not shown of its inbox, by the events, and what it is
// told of that.
type pile struct {
	out  []int64
	note rooms.Result
	// stale are reactions that it is told nothing of.
	stale []int64
}

// piled leaves out the oldest of what was said in the room and was not for the
// agent, when much of it has come together since it last woke. What was said to
// it is always shown, and so is all that is neither a message nor an edit of one. In a
// private chat everything is said to it.
//
// Of what somebody has on one message only the last is shown, since that is all they have
// there, and no more than so many altogether: people put emoji and take them back as often
// as they like.
func (w *wake) piled(inbox []dbq.InboxRow) (pile, error) {
	var p pile
	type on struct {
		by      uuid.UUID
		message int64
	}
	told := map[on]bool{}
	for _, d := range slices.Backward(inbox) {
		if d.Event.Kind != events.KindReaction || d.Event.AuthorID == nil {
			continue
		}
		var r events.Reaction
		if err := events.FromRow(d.Event, nil).Decode(&r); err != nil {
			return pile{}, err
		}
		if this := (on{*d.Event.AuthorID, r.Of.Event}); told[this] || len(told) == maxAside {
			p.stale = append(p.stale, d.Event.ID)
		} else {
			told[this] = true
		}
	}
	if w.agent.Outside == events.OutsidePrivate {
		return p, nil
	}
	count, size, first := 0, 0, int64(0)
	for _, d := range slices.Backward(inbox) {
		if d.Wakes || d.Event.Kind != events.KindMessage && d.Event.Kind != events.KindEdited || d.Event.AuthorID != nil && *d.Event.AuthorID == w.agent.Member {
			continue
		}
		var m events.Message // an edit has its text by the same name
		if err := events.FromRow(d.Event, nil).Decode(&m); err != nil {
			return pile{}, err
		}
		if m.All || slices.Contains(m.To, w.agent.Member) {
			continue // it was, until the user stopped the agent
		}
		// The latest is shown however long it is.
		count, size = count+1, size+utf8.RuneCountInString(m.Text)
		if len(p.out) == 0 && (count == 1 || count <= maxAside && size <= maxAsideText) {
			first = d.Event.ID
			continue
		}
		p.out = append(p.out, d.Event.ID)
	}
	slices.Reverse(p.out)
	p.note = rooms.Result{Say: "room_piled", Size: len(p.out), Page: rooms.Page{Before: first}}
	return p, nil
}

// texts is a list of texts, such as names or messages. Some models give a single one
// without the list.
type texts []string

func (n *texts) UnmarshalJSON(raw []byte) error {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		*n = nil
		if one != "" {
			*n = texts{one}
		}
		return nil
	}
	return json.Unmarshal(raw, (*[]string)(n))
}
