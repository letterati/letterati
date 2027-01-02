package wake

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/notation"
	"github.com/letterati/letterati/internal/notices"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

// An agent waits for what it calls, whatever that is and however long it takes: most of it is
// done in a moment, and to think once more in between would only cost time. But what it would
// wake for if it was at rest does not wait along, above all whoever speaks to it. The call goes
// on in the background then, as a command in a Space does, the agent is told so and sees what
// has come, and how the call ended reaches it as an event once it has.
//
// That is so for every tool and is done here alone. What a call does and what it is answered
// with is written down in one transaction, by answer, and only where the answer goes differs:
// to the call while the agent waits, and into an event after that. Such a call has a row in
// background_calls until then, and whoever deletes that row tells the agent, in the same
// transaction.
//
// Two kinds of calls are different. Those by which an agent speaks never go on behind its
// back: its words were thought of before it knew what has been said since, so they are taken
// back, and it is for the agent to say them again. And a command in a Space goes on by itself
// on that machine (internal/spacetools), so its call has only to stop waiting for it. It is
// also the only one that may never end, as a server does not, so the agent says how long it
// waits for that at most.
//
// A call in the background has an effect only as long as the agent's work in that
// conversation goes on: once the user stops that, or pauses the agent, or it is there no more,
// the call ends, too. It is in the memory of the core, so one that is killed ends it. The next
// core does none of it again: it tells the agent what is known of it.

const (
	// maxAway is how many calls an agent may have in the background: a program takes
	// script.MaxMemory at most. It waits for any other until one of them has ended.
	maxAway = 5
	// maxGist is how much the agent is told of what a call was given, to know it again, in
	// characters.
	maxGist = 200
	// tellAgain comes before telling once more how one ended when that failed.
	tellAgain = 5 * time.Second

	// defaultGrace is how long a call has at least. Somebody may have spoken while the agent
	// was still thinking, and what is done in a moment is not worth a step more.
	defaultGrace = 2 * time.Second
	// fullAgain is how long it waits before it looks again whether there are still maxAway.
	fullAgain = time.Second
)

var (
	// errEnded means that the agent has ended a call in the background itself. Whatever that
	// was at stops as when the user stops the agent.
	errEnded = fmt.Errorf("the agent ended its call: %w", errHalted)
	// errTaken means that words were taken back before anybody saw them.
	errTaken = errors.New("somebody spoke before the agent did")
)

// doing is a call of the agent's own that is at work.
type doing struct {
	step  int64
	place int
	call  llm.ToolCall
	// id is what it is known by once it is in the background.
	id    string
	began time.Time
	// at is the wake as the call found it, which nobody changes. In of the call changes what
	// it has to, which counts for the agent if that waits for the end. That is the call's
	// alone until over closes, which is when it has ended, with err where that was not as it
	// should.
	at   wake
	of   *wake
	ctx  context.Context
	halt context.CancelCauseFunc
	over chan struct{}
	err  error
	// hurry closes when the call is not to wait any longer for what goes on without it.
	hurry chan struct{}
	// program is what it runs, for run_js.
	program atomic.Pointer[program]
	// away says that it is in the background.
	away atomic.Bool
	// space and does are what it is at, as the pages say it (Work). The runner's mu guards
	// both.
	space string
	does  Doing

	// mu is held while its answer is written, and by whoever decides where that goes.
	// answered says that there is one, and shut that there shall be none any more.
	mu             sync.Mutex
	answered, shut bool
	// ending is how many calls are about to end it in the background. The runner's mu guards
	// it.
	ending int
}

// perform makes one call of a step, and waits for its end unless the agent is called away
// before. left says that it is not done then, and that the calls behind it are not to begin:
// they were thought of as if it was.
func (w *wake) perform(step int64, i int, c llm.ToolCall) (left bool, err error) {
	of := *w
	d := &doing{
		step: step, place: i, call: c, id: spacetools.ProcessID(w.call(step, i).ID), began: w.r.Clock.Now(),
		at: *w, of: &of, over: make(chan struct{}), hurry: make(chan struct{}),
	}
	// It is the core's, and not of this wake, which may end before it. While the wake waits
	// for it, it ends with that.
	d.ctx, d.halt = context.WithCancelCause(w.r.life)
	of.ctx, of.doing = d.ctx, d
	d.does = d.usual()
	w.r.waitsFor(w.agent.Member, d)
	w.r.wg.Go(func() {
		defer close(d.over)
		defer func() {
			if p := recover(); p != nil {
				d.err = notices.Recovered(p)
			}
		}()
		d.err = of.act(step, i, c)
	})

	speaks := slices.Contains(spoken, c.Name)
	listening, heard := context.WithCancel(w.ctx)
	defer heard()
	var called <-chan struct{}
	if !speaks || !w.held { // what was kept back once goes out then
		called = w.called(listening, speaks)
	}
	var now <-chan struct{} // when it is called away and has only to wait for something
	for {
		select {
		case <-d.over:
			err := w.resumes(d)
			return left && w.still, err
		case <-w.ctx.Done():
			d.halt(context.Cause(w.ctx))
			<-d.over
			return false, w.resumes(d)
		case <-called:
			called, left = nil, true
			if speaks {
				return w.takesBack(d)
			}
			if c.Name == spacetools.RunCommand {
				close(d.hurry)
				now = after(listening, w.r.Grace)
				continue
			}
		case <-now:
		}
		if w.ctx.Err() != nil {
			continue
		}
		if len(w.r.away(w.agent.ID)) >= maxAway {
			now = after(listening, fullAgain)
			continue
		}
		if away, err := w.leaves(d); away || err != nil {
			return true, err
		}
		now = nil // it was answered this very moment
	}
}

// after returns a channel that closes after a while, or when ctx ends.
func after(ctx context.Context, long time.Duration) <-chan struct{} {
	while, over := context.WithTimeout(ctx, long)
	context.AfterFunc(while, over)
	return while.Done()
}

// resumes has the agent go on after a call that it waited for, with what that changed.
func (w *wake) resumes(d *doing) error {
	ctx := w.ctx
	*w = *d.of
	w.ctx, w.doing = ctx, nil
	w.r.waitsFor(w.agent.Member, nil)
	return d.err
}

// takesBack ends a call by which the agent was to speak, and has it look first. It reports
// false when the words are out already.
func (w *wake) takesBack(d *doing) (bool, error) {
	d.mu.Lock()
	out := d.answered
	d.shut = !out
	d.mu.Unlock()
	if !out {
		d.halt(errTaken)
	}
	<-d.over
	if err := w.resumes(d); out || w.ctx.Err() != nil {
		return false, err
	}
	if d.call.Name != toolSay {
		return true, w.notBegun(d.call)
	}
	w.spoke, w.held = d.step, true
	return true, w.answer(d.call, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return w.voice.Say("say_held"), false, nil })
}

// notBegun answers a call that is not made, since one before it is not done or somebody spoke.
func (w *wake) notBegun(c llm.ToolCall) error {
	return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return w.voice.Say("not_started"), false, nil })
}

// called returns a channel that closes once something has come here that the agent would wake
// for now, or, with said, once somebody has spoken to it, but not before the grace is over
// that every call has. What other agents say comes at intervals as a rule, and then does not
// count: agents that talk with each other would keep each other from all work. It listens
// until ctx ends.
func (w *wake) called(ctx context.Context, said bool) <-chan struct{} {
	// w goes on changing when the call has ended, so this has its own.
	out, of := make(chan struct{}), *w
	of.ctx = ctx
	w.r.wg.Go(func() {
		<-after(ctx, of.r.Grace)
		for ctx.Err() == nil {
			ring := of.r.Bell.Next()
			wait, err := of.nextCall(said)
			if err != nil && ctx.Err() == nil {
				of.r.Log.Error("look whether an agent is called away", "err", err)
			}
			if err == nil && wait == 0 {
				close(out)
				return
			}
			select {
			case <-ctx.Done():
			case <-ring:
			case <-of.r.Clock.After(wait):
			}
		}
	})
	return out
}

// nextCall is how long it is until something calls the agent away, or until that is to be
// looked for again; 0 when something does now.
func (w *wake) nextCall(said bool) (time.Duration, error) {
	due, err := dbq.New(w.r.Pool).NextCall(w.ctx, dbq.NextCallParams{MemberID: w.agent.Member, Said: said})
	if errors.Is(err, pgx.ErrNoRows) {
		return longestSleep, nil
	}
	now := w.r.Clock.Now()
	if wait := due.Sub(now); err != nil || wait > 0 {
		return min(max(wait, time.Second), longestSleep), err
	}
	wait := longestSleep
	err = pgx.BeginFunc(w.ctx, w.r.Pool, func(tx pgx.Tx) error {
		// Only what it is shown next: it would stop for nothing, again and again.
		inbox, err := dbq.New(tx).Inbox(w.ctx, dbq.InboxParams{MemberID: w.agent.Member, Now: now})
		if err == nil {
			inbox, err = w.known(inbox)
		}
		if err == nil {
			inbox, _, err = w.admit(tx, inbox, false)
		}
		if slices.ContainsFunc(inbox, func(d dbq.InboxRow) bool {
			return d.Calls && (!said || d.Event.Kind == events.KindMessage || d.Event.Kind == events.KindNudge)
		}) {
			wait = 0
		}
		return err
	})
	return wait, err
}

// leaves lets a call go on in the background, and answers it. It reports false when the call
// has just been answered by itself.
func (w *wake) leaves(d *doing) (bool, error) {
	d.mu.Lock()
	if d.answered {
		d.mu.Unlock()
		return false, nil
	}
	w.r.mu.Lock()
	w.r.calls[d.id] = d
	w.r.mu.Unlock()
	d.away.Store(true)
	w.r.waitsFor(w.agent.Member, nil)
	err := w.answer(d.call, func(tx pgx.Tx, _ *timeline.Writer) (string, bool, error) {
		err := dbq.New(tx).PutCallInBackground(w.ctx, dbq.PutCallInBackgroundParams{
			ProcessID: d.id, MemberID: w.agent.Member, Step: d.step, Place: int32(d.place), StartedAt: d.began, //nolint:gosec // one of a few
		})
		return d.stands(), true, err
	})
	d.shut = err != nil
	d.mu.Unlock()
	if err != nil {
		d.halt(err)
		<-d.over
		w.r.mu.Lock()
		delete(w.r.calls, d.id)
		// Nobody knows whether that was written down.
		w.r.orphaned = true
		w.r.mu.Unlock()
		return false, err
	}
	r := w.r // w goes on changing
	r.wg.Go(func() { r.sees(d) })
	return true, nil
}

// usual is what the pages say that a call is at, where it says nothing else itself.
func (d *doing) usual() Doing {
	if d.call.Name == toolRunJS {
		return Running
	}
	return Writing
}

// gist is the beginning of what a call was given, on one line, by which the agent knows it
// again.
func gist(c llm.ToolCall) string {
	var args map[string]any
	_ = json.Unmarshal(c.Args, &args) // what cannot be read is told as it is
	text, _ := args[map[string]string{toolRunJS: "code", toolWebSearch: "question", toolDrawPicture: "prompt", spacetools.RunCommand: "command"}[c.Name]].(string)
	if text == "" {
		text = string(c.Args)
	}
	short, _ := cut(strings.Join(strings.Fields(text), " "), maxGist)
	return short
}

// stands says how the call stands now.
func (d *doing) stands() string {
	p := d.program.Load()
	if p == nil {
		return d.at.voice.Goes(d.id, d.took())
	}
	p.mu.Lock()
	told := prompt.Ran{Calls: p.calls, Strangers: p.strangers}
	p.mu.Unlock()
	told.Printed = p.running.Printed()
	return d.at.voice.Runs(d.id, d.took(), told)
}

func (d *doing) took() time.Duration { return d.at.r.Clock.Now().Sub(d.began) }

// pictures are those that its program shows the agent.
func (d *doing) pictures() []events.File {
	p := d.program.Load()
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.pictures)
}

// why is why a call came to no end that it told of itself.
func (d *doing) why() error {
	if why := context.Cause(d.ctx); why != nil {
		return why
	}
	return d.err
}

// sees waits for the end of a call in the background. That tells the agent of itself as it
// answers. Where it does not, the agent is told here, unless it is told that where it ended
// the call.
func (r *Runner) sees(d *doing) {
	<-d.over
	r.mu.Lock()
	left := d.ending == 0
	r.mu.Unlock()
	if !left {
		return // stopCall calls this again if nothing came of that
	}
	d.mu.Lock()
	told := d.answered
	d.mu.Unlock()
	if why := d.why(); !told && !errors.Is(why, errHalted) && r.life.Err() == nil {
		r.broke(d, why)
	}
	for !told && r.life.Err() == nil {
		err := d.tell(r.life)
		if err == nil {
			break
		}
		if r.life.Err() == nil {
			r.Log.Error("tell how a call ended", "id", d.id, "err", err)
			_ = clock.Sleep(r.life, r.Clock, tellAgain)
		}
	}
	r.forget(d)
}

func (r *Runner) forget(d *doing) {
	d.halt(nil)
	r.mu.Lock()
	delete(r.calls, d.id)
	r.mu.Unlock()
	r.Bell.Ring()
}

// broke writes down for the user that a call ended by a fault of the core's own.
func (r *Runner) broke(d *doing, err error) {
	id := rand.Text()[:8]
	r.Log.Warn("a call in the background failed", "member", d.at.agent.Member, "tool", d.call.Name, "error_id", id, "err", err)
	n := notices.Notice{Kind: notices.Defect, Agent: d.at.agent.ID, Details: notices.Of(err)}
	n.Details.What, n.Details.Tool, n.Details.ErrorID = notices.Tool, d.call.Name, id
	if t, ok := errors.AsType[*toolError](err); ok {
		n.Details.Tool = t.tool
	}
	r.Notices.Post(r.life, n)
}

// tell tells the agent what is known of a call that came to no end of its own, unless somebody
// else did. One that was stopped is no reason to wake.
func (d *doing) tell(ctx context.Context) error {
	w := d.at
	w.ctx, w.pictures = ctx, d.pictures()
	return w.write(func(tx pgx.Tx, _ *timeline.Writer) error {
		mine, err := w.takes(tx, d.id)
		if err != nil || !mine {
			return err
		}
		why := d.why()
		told, err := w.brokenOff(tx, d.step, d.place, d.call, errors.Is(why, errEnded))
		if err != nil {
			return err
		}
		return w.ended(tx, d.id, d.call, d.took(), told, errors.Is(why, errHalted))
	})
}

// ended tells the agent how a call ended that it waits for no longer, with the pictures that
// it is shown.
func (w *wake) ended(tx pgx.Tx, id string, c llm.ToolCall, took time.Duration, told string, quiet bool) error {
	now, tool := w.r.Clock.Now(), c.Name
	if tool == toolRunJS {
		tool = "" // as it was before other tools had this
	}
	return rooms.Ended(w.ctx, tx, w.agent.Member, events.Command{
		ID: id, Command: gist(c), TookMS: took.Milliseconds(), Code: &events.Code{Tool: tool, Result: told, Pictures: w.pictures},
	}, quiet, now, now)
}

// takes reports whether it is for the caller to tell how a call ended.
func (w *wake) takes(tx pgx.Tx, id string) (bool, error) {
	q := dbq.New(tx)
	// Whoever tells of an end holds this first and then the row.
	if err := q.LockInstallation(w.ctx); err != nil {
		return false, err
	}
	n, err := q.TakeCallFromBackground(w.ctx, id)
	if err != nil {
		return false, fmt.Errorf("take call %s from the background: %w", id, err)
	}
	return n > 0, nil
}

// brokenOff is what is known of a call that has no answer, since the core or the agent was
// stopped in the middle of it, or the agent ended it itself. A call's work and its answer are
// written at once, so that means for most that they did nothing. Only those that work
// elsewhere are different: of what is done in a Space spacetools says what is known, and of a
// search or a picture nothing is. Speech may have been made for what was to be said aloud, but
// nobody has heard it. Of a program all that it did is known. It is part of the transaction
// that tells of it.
func (w *wake) brokenOff(tx pgx.Tx, step int64, place int, c llm.ToolCall, byItself bool) (string, error) {
	switch {
	case c.Name == toolRunJS:
		return w.unended(tx, step, place, byItself)
	case w.r.Spaces != nil && spacetools.Is(c.Name):
		known, err := w.r.Spaces.Interrupted(w.ctx, tx, w.spaceCall(step, place, c))
		if err != nil {
			return "", err
		}
		return w.voice.Space(known), nil
	case c.Name == toolWebSearch && !w.outside():
		return w.voice.CutOff("web_search_interrupted", byItself), nil
	case c.Name == toolDrawPicture && !w.outside():
		return w.voice.CutOff("draw_interrupted", byItself), nil
	}
	return w.voice.CutOff("interrupted", byItself), nil
}

// orphans tells the agents how those calls ended that were in the background when the last
// core stopped.
func (r *Runner) orphans(ctx context.Context) error {
	r.mu.Lock()
	look := r.orphaned
	r.orphaned = false
	r.mu.Unlock()
	if !look {
		return nil
	}
	rows, err := dbq.New(r.Pool).ListBackgroundCalls(ctx)
	for _, row := range rows {
		r.mu.Lock()
		runs := r.calls[row.ProcessID] != nil
		r.mu.Unlock()
		if !runs {
			err = errors.Join(err, r.orphan(ctx, row))
		}
	}
	if err != nil {
		r.mu.Lock()
		r.orphaned = true
		r.mu.Unlock()
	}
	return err
}

func (r *Runner) orphan(ctx context.Context, row dbq.BackgroundCall) error {
	a, err := r.Agents.OfMember(ctx, row.MemberID)
	if err != nil {
		return err
	}
	w := &wake{r: r, ctx: ctx, agent: a, voice: voice(a)}
	return w.write(func(tx pgx.Tx, _ *timeline.Writer) error {
		mine, err := w.takes(tx, row.ProcessID)
		if err != nil || !mine {
			return err
		}
		c, err := timeline.CallOf(ctx, tx, a.ID, row.Step, int(row.Place))
		if err != nil {
			return err
		}
		told, err := w.brokenOff(tx, row.Step, int(row.Place), c, false)
		if err != nil {
			return err
		}
		return w.ended(tx, row.ProcessID, c, r.Clock.Now().Sub(row.StartedAt), told, false)
	})
}

// away are the calls that an agent has in the background, those that run longest first.
func (r *Runner) away(agent uuid.UUID) []*doing {
	r.mu.Lock()
	defer r.mu.Unlock()
	var all []*doing
	for _, d := range r.calls {
		if d.at.agent.ID == agent {
			all = append(all, d)
		}
	}
	slices.SortFunc(all, func(a, b *doing) int { return a.began.Compare(b.began) })
	return all
}

// ofCalls are read_output and stop_process where they name a call in the background, and not a
// command in a Space. Without a Space, and where people from outside speak, there are no
// commands: an id of one is that of nothing. There an agent reaches none but the calls that it
// made there, too.
func (w *wake) ofCalls(c llm.ToolCall) (do func() error, is bool) {
	if c.Name != spacetools.ReadOutput && c.Name != spacetools.StopProcess || !w.offered(c.Name) || c.Raw != "" {
		return nil, false
	}
	var named struct {
		Process notation.Text `json:"process"`
	}
	_ = json.Unmarshal(c.Args, &named) // what cannot be read names none
	id := strings.ToLower(strings.TrimSpace(string(named.Process)))
	w.r.mu.Lock()
	d := w.r.calls[id]
	w.r.mu.Unlock()
	if d != nil && (d.at.agent.ID != w.agent.ID || w.outside() && d.at.agent.Member != w.agent.Member) {
		d = nil
	}
	switch {
	case d == nil && len(w.voice.Spaces) > 0:
		return nil, false
	case d == nil || d == w.doing: // a program cannot wait for its own end
		return func() error {
			return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) {
				return w.voice.Space(spacetools.Result{Say: "process_unknown", Command: events.Command{ID: rooms.Plain(id, 60)}}), false, nil
			})
		}, true
	case c.Name == spacetools.ReadOutput:
		return func() error {
			return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return d.stands(), true, nil })
		}, true
	}
	return func() error { return w.stopCall(c, d) }, true
}

// stopCall ends a call of the agent's in the background, and tells it here how far that came.
func (w *wake) stopCall(c llm.ToolCall, d *doing) error {
	if err := w.stands(w.r.Pool); err != nil {
		return err
	}
	ends := func(by int) {
		w.r.mu.Lock()
		d.ending += by
		w.r.mu.Unlock()
	}
	ends(1)
	d.halt(errEnded)
	select {
	case <-d.over:
	case <-w.ctx.Done():
	}
	err := context.Cause(w.ctx)
	if err == nil {
		err = w.answer(c, func(tx pgx.Tx, _ *timeline.Writer) (string, bool, error) {
			mine, err := w.takes(tx, d.id)
			if err != nil {
				return "", false, err
			}
			if !mine { // it was done before it could be stopped
				return w.voice.Space(spacetools.Result{Say: "process_told", Command: events.Command{ID: d.id}}), true, nil
			}
			w.pictures = d.pictures()
			of := d.at
			of.ctx = w.ctx
			told, err := of.brokenOff(tx, d.step, d.place, d.call, true)
			return told, true, err
		})
	}
	if err != nil {
		ends(-1)
		r := w.r // w goes on changing
		r.wg.Go(func() { r.sees(d) })
		return err
	}
	w.r.forget(d)
	return nil
}
