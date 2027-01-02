package wake

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/notices"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/reminders"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
	"github.com/letterati/letterati/internal/voices"
)

const (
	// maxCuts is how many steps in a row may be cut off before the agent
	// rests.
	maxCuts = 3
)

// errHalted means that a member's work is over: the user stopped it, or the
// member is there no more, or the user has paused the agent or said goodbye to it.
// Nothing failed.
var errHalted = errors.New("it has nothing more to do here")

// wake is one waking of an agent. What it has to do next is read from what
// is stored, never kept here, so another one can go on in its place.
type wake struct {
	r     *Runner
	ctx   context.Context
	agent agents.Agent
	voice prompt.Voice
	tools []llm.Tool

	// now is the context in use, and items what it shows.
	now   timeline.Context
	items []timeline.Entry
	// zone is the user's, as far as anybody knows.
	zone string
	// mark is the last event that ended the member's work in its conversation
	// before this wake. One after it ends this.
	mark int64
	// model is the one it thinks with now, and first that of its list: serve sees to
	// both. served is the one that answered last in this wake, and absent why that was
	// not the first.
	model, first, served llm.Target
	absent               *llm.Error
	// tried says that a summary was asked for in vain; once in a wake is
	// enough.
	tried bool
	// reminded says that the agent was told once in this wake that somebody
	// waits for its answer.
	reminded bool
	// told says that it was told once that what it only writes reaches nobody.
	told bool
	// spoke is the last step that was to say something, and held whether that was kept back
	// (overtaken).
	spoke int64
	held  bool
	// speech is the recording for the call that is at work now, once it was made (aloud.go).
	speech *voices.Speech
	// lastBut says that after the call that is at work now the agent may only say
	// something or put an emoji on a message once more by itself, and did whether the
	// last call that was answered did what it was asked to.
	lastBut, did bool
	// looked says that the core has looked after the agent's Skills in this wake, or
	// tried to on a machine that was there.
	looked bool
	// watched says that the user has the conversation open that this wake is in, where
	// people from outside speak, as it was before the step that comes, and heard is the
	// context in which the agent was told so in this wake.
	watched bool
	heard   uuid.UUID
	// texts is what was read of the texts that the user sent, by the event and then by the
	// file (texts.go).
	texts map[int64]map[int64]timeline.FileText
	// in is the program that the call at work now is made in; nil for one of the agent's own.
	in *within
	// pictures are those that the call being answered shows, and archived is the room
	// that it archived.
	pictures []events.File
	archived uuid.UUID
}

func (r *Runner) wake(ctx context.Context, member uuid.UUID) error {
	a, err := r.Agents.OfMember(ctx, member)
	if err != nil {
		return err
	}
	all, err := r.Agents.List(ctx)
	if err != nil {
		return err
	}
	w := &wake{r: r, ctx: ctx, agent: a, voice: voice(a), mark: -1}
	w.voice.RoomsAt = r.RoomsAt()
	w.voice.Taken, w.voice.MaxFile = taken(all, a), r.Files.Max
	if r.Spaces != nil && a.Outside == "" {
		if w.voice.Spaces, err = r.Spaces.Places(ctx, a.ID); err != nil {
			return err
		}
	}
	w.voice.Drive = r.Spaces != nil
	w.voice.AsksSecrets = len(w.voice.Spaces) > 0
	if r.Searchers != nil && a.Outside == "" {
		list, _, err := r.Searchers(ctx, a.ID)
		if err != nil {
			return err
		}
		w.voice.Search, w.voice.Searchers = len(list) > 0, named(list)
	}
	if r.Voices != nil {
		if w.voice.Speaks, err = r.Voices.Speaks(ctx, a.ID); err != nil {
			return err
		}
	}
	if r.Painters != nil && a.Outside == "" {
		list, err := r.Painters(ctx, a.ID)
		if err != nil {
			return err
		}
		// What is drawn goes into the Drive or a Space.
		w.voice.Draws, w.voice.Painters = len(list) > 0 && w.voice.Drive, named(list)
	}
	if err := w.meet(); err != nil {
		return err
	}
	w.tools = w.definitions()

	// What it has to do may be no more than to come to its end.
	line, err := r.Line(ctx, a.ID, usage(a))
	if err != nil {
		return err
	}
	if len(line) > 0 {
		w.model = line[0]
	}
	w.syncSkills()
	if err := w.look(); err != nil {
		return err
	}
	cuts := 0
	// However many steps that takes: only the user ends it before.
	for unanswered(w.items) {
		if w.nap() < 0 { // nobody waits for the end of one
			r.working(member)
		}
		var step int64
		var s timeline.Step
		err := w.serve(func() error {
			if err := w.fit(); err != nil {
				return err
			}
			var err error
			step, s, err = w.think(cuts)
			return err
		})
		if err != nil {
			return err
		}
		if cuts++; !s.Cut {
			cuts = 0
		}
		if cuts == maxCuts {
			w.r.Notices.Post(w.ctx, notices.Notice{Kind: notices.Defect, Agent: w.agent.ID, Details: notices.Details{What: notices.Cut, Provider: s.Provider}})
		}
		said := onlySaid(w.items)
		for i, c := range s.Calls {
			w.lastBut, w.did = saysOnly(s) && !s.Silent && said+1 == mostSaid-1, false
			if err := w.act(step, i, c); err != nil {
				return w.toolFailed(c.Name, err)
			}
			if c.Name == toolReact || c.Name == toolSay && w.did {
				said++
			}
		}
		if err := w.look(); err != nil {
			return err
		}
	}
	// Before the end is written down: a core that is killed meanwhile does it again,
	// and what comes after a nap or a goodbye finds all of it kept.
	w.syncSkills()
	return w.rest()
}

// toolError is what a wake failed for while a tool was at work.
type toolError struct {
	tool string
	error
}

func (e *toolError) Unwrap() error { return e.error }

// toolFailed names the tool. A model may call one that there is not by any words.
func (w *wake) toolFailed(name string, err error) error {
	if !w.offered(name) {
		return err
	}
	return &toolError{name, err}
}

// passed writes down for the user that the agent passes on between two conversations again
// and again, with the pass that is one too many. It is not held up.
func (w *wake) passed(tx pgx.Tx, p rooms.Passed) {
	if p.Often <= rooms.MostPasses {
		return
	}
	n := notices.Notice{Kind: notices.Passing, Agent: w.agent.ID, Between: [2]uuid.UUID{p.From, p.To}, Details: notices.Details{Passes: p.Often}}
	if w.r.IM != nil {
		n.Remind = func(ctx context.Context, tx pgx.Tx, since time.Time) (notices.Sent, error) {
			return w.r.IM.KeepsPassing(ctx, tx, w.agent.ID, n.Between, since)
		}
	}
	w.r.Notices.PostIn(w.ctx, tx, n)
}

// usage is what the agent's model is for.
func usage(a agents.Agent) string {
	if a.Outside != "" {
		return models.Outside
	}
	return models.Chat
}

func voice(a agents.Agent) prompt.Voice {
	return prompt.Voice{Language: a.Language, Name: a.Name, About: a.About, User: a.UserCalled(), Address: a.Address(), Bio: a.User.Bio, HomeZone: a.User.TimeZone, InRoom: a.Room, SeesAgentless: a.SeesAgentless && a.Outside == ""}
}

func taken(all []agents.Agent, but agents.Agent) string {
	var hues []string
	for _, a := range all {
		if a.ID != but.ID && a.Hue != nil {
			hues = append(hues, strconv.Itoa(*a.Hue))
		}
	}
	return strings.Join(hues, ", ")
}

// write runs fn in a transaction that holds the agent's timeline, and rings.
func (w *wake) write(fn func(tx pgx.Tx, t *timeline.Writer) error) error {
	err := pgx.BeginFunc(w.ctx, w.r.Pool, func(tx pgx.Tx) error {
		t, err := timeline.Write(w.ctx, tx, w.agent.ID, w.agent.Member, w.r.Clock.Now())
		if err != nil {
			return err
		}
		return fn(tx, t)
	})
	if err == nil {
		w.r.Bell.Ring()
	}
	return err
}

// look takes up what waits in the inbox, and reads what the agent has before
// it now.
func (w *wake) look() error {
	was := w.watched
	if err := w.watch(); err != nil {
		return err
	}
	if err := w.readTexts(); err != nil {
		return err
	}
	return w.write(func(tx pgx.Tx, t *timeline.Writer) (err error) {
		// Whoever is stopped sees nothing any more: it waits for the next wake.
		if err := w.stands(tx); err != nil {
			return err
		}
		q := dbq.New(tx)
		if w.zone, err = q.UserZone(w.ctx); err != nil {
			return err
		}
		if w.voice.Names, err = rooms.Names(w.ctx, tx, w.agent.Conversation, w.agent.ID, w.voice.Say("user"), w.voice.Say("you"), w.voice.Address); err != nil {
			return err
		}
		if err := w.open(tx, t); err != nil {
			return err
		}
		if err := w.closeCalls(tx, t); err != nil {
			return err
		}
		inbox, err := q.Inbox(w.ctx, dbq.InboxParams{MemberID: w.agent.Member, Now: w.r.Clock.Now()})
		if err != nil {
			return err
		}
		if inbox, err = w.untilUnread(tx, inbox); err != nil {
			return err
		}
		if onlySaid(w.items) > 0 && !w.held || !unanswered(w.items) {
			inbox = withoutLater(inbox)
		}
		// What the user has changed about it since this wake began counts from the
		// next one, and is told then.
		if inbox, err = w.known(inbox); err != nil {
			return err
		}
		inbox, last, err := w.admit(tx, inbox, true)
		if err != nil {
			return err
		}
		if !unanswered(w.items) && !slices.ContainsFunc(inbox, func(d dbq.InboxRow) bool { return d.Wakes }) {
			return nil
		}
		told, err := w.tellSkills(tx, t)
		if err != nil {
			return err
		}
		changed, err := w.tellChanged(tx, t)
		if err != nil {
			return err
		}
		// It stays before the agent for the rest of the wake, which the note that a request
		// ends with does not (ask): asked for its next step, an agent would otherwise find no
		// ground for what it has just said, and take it back.
		watched := w.outside() && (w.heard != w.now.ID || w.watched != was)
		moved, err := w.moved(inbox)
		if err != nil {
			return err
		}
		if len(inbox) == 0 && !told && !changed && !watched && !moved.is {
			return nil
		}
		if moved.is {
			// Before what was said since, whose times go by it.
			if _, err := t.Record(w.ctx, w.now.ID, timeline.KindNote, 0, timeline.Note{Text: w.voice.ZoneChanged(moved.from, w.zone), About: "zone_changed", Zone: w.zone}); err != nil {
				return err
			}
		}
		aside, err := w.piled(inbox)
		if err != nil {
			return err
		}
		ids := make([]int64, len(inbox))
		for i, d := range inbox {
			ids[i] = d.Event.ID
			if slices.Contains(aside.stale, d.Event.ID) {
				continue
			}
			// What is left out counts as seen: the agent knows that there is more,
			// and where.
			if slices.Contains(aside.out, d.Event.ID) {
				if d.Event.ID == aside.out[0] {
					if _, err := t.Record(w.ctx, w.now.ID, timeline.KindNote, 0, timeline.Note{Text: w.voice.Room(aside.note), About: "left_out"}); err != nil {
						return err
					}
				}
				continue
			}
			as, err := w.heardAs(tx, events.FromRow(d.Event, nil))
			if err != nil {
				return err
			}
			if _, err := t.Record(w.ctx, w.now.ID, timeline.KindHeard, d.Event.ID, as); err != nil {
				return err
			}
			note, about := "", ""
			switch d.Event.Kind {
			case events.KindLetter:
				note, about = w.voice.Say("first"), "first_meeting"
			case events.KindJoined:
				about = "caught_up"
				if note, err = w.catchUp(tx, events.FromRow(d.Event, nil)); err != nil {
					return err
				}
			}
			if note != "" {
				if _, err := t.Record(w.ctx, w.now.ID, timeline.KindNote, 0, timeline.Note{Text: note, About: about}); err != nil {
					return err
				}
			}
		}
		if watched {
			if err := w.tellWatched(t); err != nil {
				return err
			}
		}
		if !last.Next.IsZero() {
			note := timeline.Note{Text: w.voice.LastWake(last.Most, last.Next, w.zone), About: "last_wake", Once: true}
			if _, err := t.Record(w.ctx, w.now.ID, timeline.KindNote, 0, note); err != nil {
				return err
			}
		}
		if err := q.MarkSeen(w.ctx, dbq.MarkSeenParams{MemberID: w.agent.Member, EventIds: ids}); err != nil {
			return err
		}
		w.items, err = timeline.Items(w.ctx, tx, w.now.ID)
		return err
	})
}

// withoutLater leaves out what an agent is to wake for later, by a rule for intervals, unless
// something else keeps it awake: that keeps it awake no longer once it has spoken or is done.
// Agents that are awake at the same time would answer each other on and on otherwise, at no
// interval at all. While it is at work it sees that, too.
func withoutLater(inbox []dbq.InboxRow) []dbq.InboxRow {
	if slices.ContainsFunc(inbox, func(d dbq.InboxRow) bool { return d.Wakes && !d.Later }) {
		return inbox
	}
	return slices.DeleteFunc(inbox, func(d dbq.InboxRow) bool { return d.Later })
}

// overtaken reports whether what a step says is to be kept back, since somebody has said
// something here that the agent had not seen when it thought of its words. It sees that next
// and says what it has to say then: agents took back what others had just put right
// otherwise, and answered what was no longer asked. Whoever has spoken counts the same.
//
// What comes after that goes out whatever was said again: to think anew takes several
// seconds, and an agent among others that talk fast would never get to say anything. All that one
// step says goes out or is kept back together. Whoever asks holds the installation, so
// nothing is said between this and the words themselves.
func (w *wake) overtaken(tx pgx.Tx, step int64) (bool, error) {
	if w.spoke == step {
		return w.held, nil
	}
	was := w.held
	w.spoke, w.held = step, false
	if was {
		return false, nil
	}
	inbox, err := dbq.New(tx).Inbox(w.ctx, dbq.InboxParams{MemberID: w.agent.Member, Now: w.r.Clock.Now()})
	if err != nil {
		return false, err
	}
	// Only what it is shown next: it would look for the rest in vain.
	if onlySaid(w.items) > 0 {
		inbox = withoutLater(inbox)
	}
	inbox, _, err = w.admit(tx, inbox, false)
	w.held = slices.ContainsFunc(inbox, func(d dbq.InboxRow) bool { return d.Event.Kind == events.KindMessage })
	return w.held, err
}

// moves says whether times are told to the agent in another zone from now on, and in which
// they were.
type moves struct {
	is   bool
	from string
}

// moved compares the zone the user is in with the one that times were last told in. While
// they have not said where they live, that is where they last were, and nothing else tells
// the agent that it is another now. Where they changed what they say of it, that does.
func (w *wake) moved(inbox []dbq.InboxRow) (moves, error) {
	says := func(e events.Event) (bool, error) {
		if e.Kind != events.KindProfile {
			return false, nil
		}
		var p events.Profile
		err := e.Decode(&p)
		return p.TimeZone != nil, err
	}
	for _, d := range inbox {
		if told, err := says(events.FromRow(d.Event, nil)); told || err != nil {
			return moves{}, err
		}
	}
	for _, it := range slices.Backward(w.items) {
		var last string
		switch it.Kind {
		case timeline.KindHeard:
			if it.Event == nil {
				continue
			}
			if told, err := says(*it.Event); told || err != nil {
				return moves{}, err
			}
		case timeline.KindStep:
			var s timeline.Step
			if err := it.Decode(&s); err != nil {
				return moves{}, err
			}
			last = s.Zone
		case timeline.KindNote:
			var n timeline.Note
			if err := it.Decode(&n); err != nil {
				return moves{}, err
			}
			last = n.Zone
		case timeline.KindSummary:
			var s timeline.Summary
			if err := it.Decode(&s); err != nil {
				return moves{}, err
			}
			last = s.TZ
		}
		if last != "" {
			return moves{is: last != w.zone && w.zone != "", from: last}, nil
		}
	}
	return moves{}, nil
}

// open reads the context in use. When there is none, or it has other
// instructions than those of now, another begins that shows the same.
func (w *wake) open(tx pgx.Tx, t *timeline.Writer) error {
	system := w.voice.Say("system")
	c, found, err := timeline.Open(w.ctx, tx, w.agent.Member)
	if err != nil {
		return err
	}
	var seqs []int64
	if found {
		if w.items, err = timeline.Items(w.ctx, tx, c.ID); err != nil {
			return err
		}
		same := c.System == system && sameTools(c.Tools, w.tools)
		if same && w.outside() {
			// To add what changed would leave before it, among strangers, the line that was
			// taken back. Elsewhere it is told (tellChanged), or made the change itself.
			public, err := memory.Public(w.ctx, tx, w.agent.ID)
			if err != nil {
				return err
			}
			same = c.Public == public
		}
		if same {
			w.now = c
			return nil
		}
		for _, it := range w.items {
			if old, err := headed(it); err != nil {
				return err
			} else if !old {
				seqs = append(seqs, it.Seq)
			}
		}
	}
	return w.begin(tx, t, system, w.tools, seqs)
}

// begin opens a context that shows some entries. In a room it tells of that as
// it is now, and in a main conversation of where else the user can speak there, and whether
// a device of theirs tells them of what they have not read.
// What changes of these is told as it does, so that the context stays the same.
//
// The agent's memory list stands in all of them but where people from outside speak: there
// it is what the agent keeps about them.
func (w *wake) begin(tx pgx.Tx, t *timeline.Writer, system string, tools []llm.Tool, seqs []int64) error {
	var room, remembered string
	var err error
	switch {
	case w.outside():
		if err := w.enter(tx); err != nil {
			return err
		}
		room = w.voice.Say("room")
	case w.agent.Room:
		here, err := w.call(0, 0).Here(w.ctx, tx, w.agent.Name)
		if err != nil {
			return err
		}
		room = w.voice.Room(here)
	default:
		var there []im.Platform
		reminds := false
		if w.r.IM != nil {
			if there, err = w.r.IM.Standing(w.ctx, tx, w.agent.ID); err != nil {
				return err
			}
		}
		if w.r.Push != nil {
			if reminds, err = w.r.Push.Receives(w.ctx, tx); err != nil {
				return err
			}
		}
		if len(there) > 0 || reminds {
			room = w.voice.Messaging(there, reminds)
		}
	}

	switch {
	case w.voice.Private != nil:
		remembered, err = memory.OnPerson(w.ctx, tx, w.agent.ID, w.voice.Private.Person)
	case w.voice.Group != nil:
		remembered, err = memory.OnGroup(w.ctx, tx, w.agent.ID, w.voice.Group.ID)
	case w.outside():
		err = fmt.Errorf("nothing is kept about conversations that are %q", w.agent.Outside)
	default:
		remembered, err = memory.Private(w.ctx, tx, w.agent.ID)
	}
	if err != nil {
		return err
	}
	public, err := memory.Public(w.ctx, tx, w.agent.ID)
	if err != nil {
		return err
	}
	standing, err := w.standing(tx)
	if err != nil {
		return err
	}
	w.now, err = t.Begin(w.ctx, system, room, w.voice.Skills(standing.Skills), public, remembered, standing, tools, seqs)
	return err
}

func sameTools(a, b []llm.Tool) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && bytes.Equal(x, y)
}

// closeCalls answers the calls a core that stopped left without a result.
// They did not run, since a call's work and its result are written at once; but
// for those that work in a Space, of which spacetools says what is known, and for a
// search or a picture, of which nothing is. Speech may have been made for one that was to say something
// aloud, but nobody has heard it: it was not said. Of a program all that it did is known.
func (w *wake) closeCalls(tx pgx.Tx, t *timeline.Writer) error {
	type call struct {
		llm.ToolCall
		step  int64
		place int
	}
	var open []call
	for _, it := range w.items {
		switch it.Kind {
		case timeline.KindStep:
			var s timeline.Step
			if err := it.Decode(&s); err != nil {
				return err
			}
			open = nil
			for i, c := range s.Calls {
				open = append(open, call{c, it.Seq, i})
			}
		case timeline.KindResult:
			var res timeline.Result
			if err := it.Decode(&res); err != nil {
				return err
			}
			open = slices.DeleteFunc(open, func(c call) bool { return c.ID == res.CallID })
		}
	}
	for _, c := range open {
		res := timeline.Result{CallID: c.ID, Name: c.Name, Text: w.voice.Say("interrupted"), Error: true}
		if w.r.Spaces != nil && spacetools.Is(c.Name) {
			known, err := w.r.Spaces.Interrupted(w.ctx, tx, w.spaceCall(c.step, c.place, c.ToolCall))
			if err != nil {
				return err
			}
			res.Text = w.voice.Space(known)
		}
		if c.Name == toolWebSearch && !w.outside() {
			res.Text = w.voice.Say("web_search_interrupted")
		}
		if c.Name == toolDrawPicture && !w.outside() {
			res.Text = w.voice.Say("draw_interrupted")
		}
		if c.Name == toolRunJS {
			var err error
			if res.Text, err = w.unended(tx, c.step, c.place, false); err != nil {
				return err
			}
		}
		if _, err := t.Record(w.ctx, w.now.ID, timeline.KindResult, 0, res); err != nil {
			return err
		}
	}
	items, err := timeline.Items(w.ctx, tx, w.now.ID)
	w.items = items
	return err
}

// unanswered reports whether something came after the last step, which the
// model has not seen. What came of a call that ended the wake is nothing to it.
func unanswered(items []timeline.Entry) bool {
	return len(items) > 0 && items[len(items)-1].Kind != timeline.KindStep && !over(items)
}

// over reports whether the last call among these entries ended the wake: the last of
// mostSaid, or one to say nothing. Some models mean to end with that. While it was refused,
// they looked into what was said again and again instead, and never came to rest.
func over(items []timeline.Entry) bool {
	for _, it := range slices.Backward(items) {
		if it.Kind == timeline.KindResult {
			continue
		}
		var s timeline.Step
		if it.Kind == timeline.KindStep && it.Decode(&s) == nil && s.Silent {
			return true
		}
		break
	}
	return onlySaid(items) >= mostSaid
}

// unsaid reports whether the agent ends with words that nobody gets, although somebody
// spoke to it and has had no answer since, or none since it went to work on it: often it
// said only that it will have a look. Models that are used to plain answers write one now
// and then, and once they did they go on like that. It is told so once in a wake: one that
// meant to keep silent then does.
func (w *wake) unsaid(s timeline.Step) bool {
	if w.told || s.Cut || len(s.Calls) > 0 || strings.TrimSpace(s.Text) == "" {
		return false
	}
	worked := false
	for _, it := range slices.Backward(w.items) {
		switch it.Kind {
		case timeline.KindSummary:
			return false
		case timeline.KindResult:
			var r timeline.Result
			if it.Decode(&r) != nil {
				continue
			}
			if spacetools.Is(r.Name) || r.Name == toolWebSearch || r.Name == toolDrawPicture || r.Name == toolRunJS {
				worked = true
			} else if !r.Error && (r.Name == toolSay || r.Name == toolReact) {
				return worked
			}
		case timeline.KindHeard:
			if it.Event != nil && it.Event.Kind != events.KindEdited {
				return it.Event.Kind == events.KindMessage
			}
		}
	}
	return false
}

// mostSaid is how often in a row an agent may call say or react and do nothing else, with
// nothing new having come. Some models say the same over and over in other words, or try
// one emoji after the other, though they are told to end. The last call is carried out like
// any other, and the wake is over then. What an agent does besides has no limit.
const mostSaid = 3

// onlySaid is how often in a row that was. One call is one, however many messages it
// says. A call of say that was refused does not count, since it is to be made again, unless
// it had no words or those of one before. One of react always does: nothing is lost when
// no emoji gets there.
func onlySaid(items []timeline.Entry) (n int) {
	from := len(items)
	for from > 0 {
		it := items[from-1]
		if it.Kind != timeline.KindResult && it.Kind != timeline.KindSaid && (it.Kind != timeline.KindStep || !onlySays(it)) {
			break
		}
		from--
	}
	var said []string
	var step timeline.Step
	for _, it := range items[from:] {
		switch it.Kind {
		case timeline.KindStep:
			step = timeline.Step{}
			_ = it.Decode(&step) // onlySays has done so
		case timeline.KindResult:
			var r timeline.Result
			i := -1
			if it.Decode(&r) == nil {
				i = slices.IndexFunc(step.Calls, func(c llm.ToolCall) bool { return c.ID == r.CallID })
			}
			if i < 0 {
				continue
			}
			c := step.Calls[i]
			if c.Name == toolReact {
				n++
				continue
			}
			words := sayWords(c)
			if !r.Error || words == "" || slices.Contains(said, words) {
				said = append(said, words)
				n++
			}
		}
	}
	return n
}

// thisWake are the entries of the wake that goes on: what follows the last step that called
// no tool, or a call that ended it. One that the user stopped has no such end, and counts
// as a part of the next.
func thisWake(items []timeline.Entry) []timeline.Entry {
	from := 0
	for i, it := range items {
		switch it.Kind {
		case timeline.KindResult, timeline.KindSaid: // these only follow
		case timeline.KindStep:
			var s timeline.Step
			if it.Decode(&s) == nil && len(s.Calls) == 0 && !s.Cut {
				from = i + 1
			}
		default:
			if over(items[from:i]) {
				from = i
			}
		}
	}
	return items[from:]
}

// reacted reports whether an agent has put an emoji on a message among these entries,
// also when it has taken that back since.
func reacted(items []timeline.Entry, message int64) bool {
	var step timeline.Step
	for _, it := range items {
		switch it.Kind {
		case timeline.KindStep:
			step = timeline.Step{}
			_ = it.Decode(&step) // then it has no calls
		case timeline.KindResult:
			var r timeline.Result
			if it.Decode(&r) != nil || r.Error || r.Name != toolReact {
				continue
			}
			for _, c := range step.Calls {
				var args struct {
					Message json.RawMessage `json:"message"`
					Emoji   string          `json:"emoji"`
				}
				if c.ID != r.CallID || json.Unmarshal(c.Args, &args) != nil || strings.TrimSpace(args.Emoji) == "" {
					continue
				}
				if n, ok := numberOf(args.Message); ok && n == message {
					return true
				}
			}
		}
	}
	return false
}

// onlySays reports whether a step did nothing but to call say or react.
func onlySays(it timeline.Entry) bool {
	var s timeline.Step
	return it.Decode(&s) == nil && saysOnly(s)
}

func saysOnly(s timeline.Step) bool {
	return len(s.Calls) > 0 && !slices.ContainsFunc(s.Calls, func(c llm.ToolCall) bool { return c.Name != toolSay && c.Name != toolReact })
}

// saysNothing reports whether a call is one of say with nothing to say, which is told apart
// from one that puts its words where nobody looks for them.
func saysNothing(c llm.ToolCall) bool {
	var args struct {
		Text json.RawMessage `json:"text"`
	}
	return c.Name == toolSay && sayWords(c) == "" && json.Unmarshal(c.Args, &args) == nil && args.Text != nil
}

// sayWords is what a call of say was to say, with its files and its sticker; empty for nothing at all.
func sayWords(c llm.ToolCall) string {
	var args struct {
		Text    texts  `json:"text"`
		Files   texts  `json:"files"`
		Sticker string `json:"sticker"`
	}
	if c.Raw != "" || json.Unmarshal(c.Args, &args) != nil {
		return "\x00" // nobody can tell
	}
	return strings.TrimSpace(events.Clean(strings.Join(args.Text, "\n")) + "\n" + strings.Join(args.Files, "\n") + "\n" + args.Sticker)
}

// answer is what a model said, and how it was asked.
type answer struct {
	llm.Result
	target llm.Target
	// note is what the request ended with, if anything, and sent how the rest of it was
	// put into words.
	note string
	sent *timeline.Sent
	took time.Duration
}

// generate is where every call to a model is made for an agent, whatever it is for.
// None is for one whose work is over.
func (w *wake) generate(ctx context.Context, t llm.Target, req llm.Request) (llm.Result, error) {
	if err := w.stands(w.r.Pool); err != nil {
		return llm.Result{}, err
	}
	res, err := w.r.Model.Generate(ctx, t, req)
	if err != nil && w.ctx.Err() != nil {
		err = context.Cause(w.ctx) // and no failure of the provider's
	}
	return res, err
}

// ask makes one model call that shows items. It writes nothing down.
func (w *wake) ask(items []timeline.Entry, noTools bool) (answer, error) {
	target := w.model
	w.use(target) // the context may be another one since
	began := w.r.Clock.Now()
	// Only for something new. After the result of a call the agent takes the
	// note for something said to it, and speaks again.
	var note string
	if len(items) == 0 || items[len(items)-1].Kind != timeline.KindResult {
		note = w.voice.Now(began, w.zone)
	}
	var sent *timeline.Sent
	tight := false
	generate := func() (llm.Result, bool, error) {
		req, v, shows, err := w.request(items, note, tight)
		if err != nil {
			return llm.Result{}, shows, err
		}
		if sent, err = w.sent(v, items); err != nil {
			return llm.Result{}, shows, err
		}
		req.NoTools = noTools
		res, err := w.generate(w.ctx, target, req)
		if e, ok := errors.AsType[*llm.Error](err); ok && e.Kind == llm.KindUnavailable {
			// Most of these are over the moment they happen.
			w.r.Log.Warn("a model call failed; once more", "model", target.String(), "err", err)
			res, err = w.generate(w.ctx, target, req)
		}
		return res, shows, err
	}
	res, shows, err := generate()
	if e, ok := errors.AsType[*llm.Error](err); ok && (e.Kind == llm.KindBadRequest || e.Kind == llm.KindUnknown || llm.IsCompatible(e.Provider) && e.Status >= 500) && w.longest(w.voice, items) > 0 {
		// Much came at once, before it could be summed up, and the model may take no more
		// than any has to. One that takes more has been shown all of it.
		w.r.Log.Warn("a model refused a long request; once more with less", "model", target.String(), "err", err)
		tight = true
		if again, _, e := generate(); e == nil {
			res, err = again, nil
		}
		tight = false
	}
	if e, ok := errors.AsType[*llm.Error](err); ok && shows && (e.Kind == llm.KindBadRequest || llm.IsCompatible(e.Provider) && e.Status >= 500) {
		// It may be the pictures that it does not take. Not every provider says
		// so in a way that could be told from other reasons, and to some
		// compatible ones it is a failure of their own.
		w.r.Log.Warn("a model refused a request with pictures; once more without them", "model", target.String(), "err", err)
		w.voice.Blind = true
		if again, _, e := generate(); e == nil {
			w.r.blinded(w.now.ID, target)
			res, err = again, nil
		}
	}
	return answer{Result: res, target: target, note: note, sent: sent, took: w.r.Clock.Now().Sub(began)}, err
}

// sent is how a voice puts a request with these entries, for it to be told again.
func (w *wake) sent(v prompt.Voice, items []timeline.Entry) (*timeline.Sent, error) {
	// What the last step in this context was sent is what it came after.
	before := 0
	for i, it := range slices.Backward(items) {
		if it.Kind == timeline.KindStep && it.Context == w.now.ID {
			before = i
			break
		}
	}
	s, err := v.Put(w.now, items, before)
	s.Most = w.r.MaxContext
	return &s, err
}

// use has the agent think with a model from now on. The voice learns whether that sees
// pictures in the context in use.
func (w *wake) use(t llm.Target) {
	w.model = t
	w.r.mu.Lock()
	w.voice.Blind = w.r.blind[blindness{w.now.ID, t.String()}]
	w.r.mu.Unlock()
	if !w.voice.Blind && w.r.Sees != nil {
		w.voice.Blind = !w.r.Sees(w.ctx, t)
	}
}

func (r *Runner) blinded(context uuid.UUID, t llm.Target) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.blind[blindness{context, t.String()}] = true
}

// Every request holds all the pictures in sight. The providers take a hundred of
// them, or 20 MB as they are written in a request, so nobody is sent more than
// maxPictures or maxPictureBytes; beyond manyPictures or manyPictureBytes, the
// agent sums the context up, as it does when that is too long.
const (
	manyPictures, manyPictureBytes = 60, 11 << 20
	maxPictures, maxPictureBytes   = 90, 14 << 20
)

// request puts the next request together, with what is in its pictures, and
// reports in whose voice, and whether it has any. Those that cannot be had are left out, and the
// agent is told that it does not see them.
//
// With tight it fits into a model that takes no more than any has to: what is too long for
// that is shortened, each entry by itself, the longest first.
func (w *wake) request(items []timeline.Entry, note string, tight bool) (llm.Request, prompt.Voice, bool, error) {
	v := w.voice
	v.Hidden = map[uuid.UUID]bool{}
	most := maxPictures
	if tight {
		most = llm.SmallestContext / tokensPerPicture
	}
	for {
		req, err := v.Request(w.now, items, note)
		if err != nil {
			return llm.Request{}, v, false, err
		}
		var pictures []*llm.Picture
		for _, m := range req.Messages {
			for i := range m.Pictures {
				pictures = append(pictures, &m.Pictures[i])
			}
		}
		count, size, whole := 0, 0, true
		for _, p := range slices.Backward(pictures) { // the latest matter most
			id, err := uuid.Parse(p.ID)
			if err != nil {
				return llm.Request{}, v, false, err
			}
			count, size = count+1, size+p.Size
			if whole && count <= most && size <= maxPictureBytes {
				if p.OnWhite {
					p.Data, p.Type, err = w.r.Files.CopyOnWhite(w.ctx, id, p.Type)
				} else {
					p.Data, err = w.r.Files.Copy(w.ctx, id)
				}
				if err == nil {
					continue
				}
				if w.ctx.Err() != nil {
					return llm.Request{}, v, false, w.ctx.Err()
				}
				w.r.Log.Error("a picture cannot be shown to an agent", "file", id, "err", err)
				// What does not work now does not for the others either, and
				// each would take its time to fail.
				whole = errors.Is(err, files.ErrNone)
			}
			v.Hidden[id] = true
		}
		if slices.ContainsFunc(pictures, func(p *llm.Picture) bool { return p.Data == nil }) {
			continue
		}
		if tight {
			v.Longest = w.longest(v, items)
		}
		if v.Longest > 0 {
			if req, err = v.Request(w.now, items, note); err != nil {
				return llm.Request{}, v, false, err
			}
			i := 0
			for _, m := range req.Messages {
				for j := range m.Pictures {
					m.Pictures[j].Data, m.Pictures[j].Type = pictures[i].Data, pictures[i].Type
					i++
				}
			}
		}
		return req, v, len(pictures) > 0, nil
	}
}

// tokensPerPicture is of how much a model takes for each picture it is shown. The
// largest have about 5,000 tokens, so all of them together have a third at most.
const tokensPerPicture = 16_000

// longest is how many characters of each entry fit into the least that a model takes, with
// room for the reply; 0 when all do.
func (w *wake) longest(v prompt.Voice, items []timeline.Entry) int {
	room := llm.SmallestContext - llm.MaxReply - v.Fixed(w.now)
	if v.Tokens(items) <= room {
		return 0
	}
	const least = 100 // with less, nobody could tell what it was
	for v.Longest = room; v.Longest > least; v.Longest /= 2 {
		if v.Tokens(items) <= room {
			return v.Longest
		}
	}
	return least
}

// think makes one model call and writes down the step. The first one is the
// moment the agent wakes for the first time.
func (w *wake) think(cuts int) (int64, timeline.Step, error) {
	res, err := w.ask(w.items, false)
	if err != nil {
		return 0, timeline.Step{}, err
	}
	s := timeline.Step{
		Provider: res.target.Provider, Model: res.target.Model, Effort: res.target.Effort, For: w.insteadOf(), Text: res.Text, Reasoning: res.Reasoning, Calls: res.ToolCalls,
		Cut: res.Truncated, Now: res.note, Sent: res.sent, Usage: res.Usage, TookMS: res.took.Milliseconds(),
	}
	if s.Now != "" {
		s.Zone = w.zone
	}
	s.Silent = len(s.Calls) > 0 && !s.Cut && !slices.ContainsFunc(s.Calls, func(c llm.ToolCall) bool { return !saysNothing(c) })
	if s.Cut {
		// Reasoning that led to calls goes back only along with them.
		s.Calls, s.Reasoning = nil, nil
	}
	for i, c := range s.Calls {
		// A result goes by its call's id, and not every provider gives one.
		if c.ID == "" || slices.ContainsFunc(s.Calls[:i], func(o llm.ToolCall) bool { return o.ID == c.ID }) {
			s.Calls[i].ID = "call_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		}
	}
	var seq int64
	err = w.write(func(tx pgx.Tx, t *timeline.Writer) (err error) {
		if seq, err = t.Record(w.ctx, w.now.ID, timeline.KindStep, 0, s); err != nil {
			return err
		}
		if s.Cut && cuts+1 < maxCuts {
			if _, err := t.Record(w.ctx, w.now.ID, timeline.KindNote, 0, timeline.Note{Text: w.voice.Say("cut"), About: "cut", Once: true}); err != nil {
				return err
			}
		}
		if w.unsaid(s) {
			w.told = true
			if _, err := t.Record(w.ctx, w.now.ID, timeline.KindNote, 0, timeline.Note{Text: w.voice.Say("unsaid"), About: "unsaid", Once: true}); err != nil {
				return err
			}
		}
		now := w.r.Clock.Now()
		if !w.outside() { // that it is awake at all, the user learns from what it says to them
			woke, err := dbq.New(tx).SetAwake(w.ctx, dbq.SetAwakeParams{PersonID: w.agent.ID, Now: &now})
			if err != nil {
				return err
			}
			if woke > 0 {
				if err := reminders.Preset(w.ctx, tx, w.agent.ID, w.agent.Member, now, now); err != nil {
					return err
				}
			}
		}
		if err := w.tellReplaced(tx, seq); err != nil {
			return err
		}
		_, err = dbq.New(tx).ClearProblem(w.ctx, w.agent.Member)
		return err
	})
	return seq, s, err
}
