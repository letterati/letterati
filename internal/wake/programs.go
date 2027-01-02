package wake

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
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

// A program that takes longer than the call waits for it goes on in the background, as a
// command in a Space does, so that the agent can talk meanwhile or rest. It has a row in
// background_programs until the agent was told how it ended, and whoever deletes that row
// tells it.
//
// Its calls are checked and written down as before, and have an effect only as long as the
// agent's work in that conversation goes on: once the user stops that, or pauses the agent, or
// it is there no more, the program ends, too. The program itself is in the memory of the core,
// so one that is killed ends it. The next core does not run it again: it tells the agent how
// far the program came.

const (
	// maxPrograms is how many programs an agent may have in the background: each takes
	// script.MaxMemory at most.
	maxPrograms = 5
	// maxCode is how much of a program the agent is told, to know it again, in characters.
	maxCode = 200
	// tellAgain comes before telling once more how one ended when that failed.
	tellAgain = 5 * time.Second
)

// errEnded means that the agent has ended its program itself. Whatever the program was at
// stops as when the user stops the agent.
var errEnded = fmt.Errorf("the agent ended its program: %w", errHalted)

// leaves lets a program go on that has not ended within the call, and answers the call. Once it
// has returned, without an error, the program is the runner's.
func (w *wake) leaves(c llm.ToolCall, p *program) error {
	p.id = spacetools.ProcessID(w.call(p.step, p.place).ID)
	p.away.Store(true)
	w.r.mu.Lock()
	w.r.programs[p.id] = p
	w.r.mu.Unlock()
	// Whatever it is at now, the agent is not.
	w.r.goesTo(w.agent.Member, "")
	w.r.searches(w.agent.Member, false)
	err := w.answer(c, func(tx pgx.Tx, _ *timeline.Writer) (string, bool, error) {
		err := dbq.New(tx).PutProgramInBackground(w.ctx, dbq.PutProgramInBackgroundParams{
			ProcessID: p.id, MemberID: w.agent.Member, Step: p.step, Place: int32(p.place), Code: p.begins(), StartedAt: p.began, //nolint:gosec // one of a few
		})
		return p.stands(), true, err
	})
	if err != nil {
		p.halt(err)
		<-p.running.Ended()
		w.r.mu.Lock()
		delete(w.r.programs, p.id)
		// Nobody knows whether that was written down.
		w.r.orphaned = true
		w.r.mu.Unlock()
		return err
	}
	w.r.wg.Go(func() { w.r.sees(p) })
	return nil
}

// begins is how the program begins, on one line.
func (p *program) begins() string {
	short, _ := cut(strings.Join(strings.Fields(p.code), " "), maxCode)
	return short
}

// stands says how the program stands now.
func (p *program) stands() string {
	p.mu.Lock()
	told := prompt.Ran{Calls: p.calls, Strangers: p.strangers}
	p.mu.Unlock()
	told.Printed = p.running.Printed()
	return p.of.voice.Runs(p.id, p.took(), told)
}

func (p *program) took() time.Duration { return p.of.r.Clock.Now().Sub(p.began) }

// sees waits for the end of a program in the background and tells the agent of it, unless it is
// told that where it ended the program.
func (r *Runner) sees(p *program) {
	<-p.running.Ended()
	r.mu.Lock()
	left := p.ending == 0
	r.mu.Unlock()
	if !left {
		return // stopProgram calls this again if nothing came of that
	}
	if _, err := p.result(); err != nil && !errors.Is(err, errHalted) && r.life.Err() == nil {
		r.broke(p, err)
	}
	for r.life.Err() == nil {
		err := p.tell(r.life)
		if err == nil {
			break
		}
		if r.life.Err() == nil {
			r.Log.Error("tell how a program ended", "id", p.id, "err", err)
			_ = clock.Sleep(r.life, r.Clock, tellAgain)
		}
	}
	r.forget(p)
}

func (r *Runner) forget(p *program) {
	p.halt(nil)
	r.mu.Lock()
	delete(r.programs, p.id)
	r.mu.Unlock()
	r.Bell.Ring()
}

// broke writes down for the user that a program ended by a fault of the core's own.
func (r *Runner) broke(p *program, err error) {
	id := rand.Text()[:8]
	r.Log.Warn("a program in the background failed", "member", p.of.agent.Member, "error_id", id, "err", err)
	n := notices.Notice{Kind: notices.Defect, Agent: p.of.agent.ID, Details: notices.Of(err)}
	n.Details.What, n.Details.Tool, n.Details.ErrorID = notices.Tool, toolRunJS, id
	if t, ok := errors.AsType[*toolError](err); ok {
		n.Details.Tool = t.tool
	}
	r.Notices.Post(r.life, n)
}

// tell tells the agent how its program ended, unless somebody else did. One that was stopped
// is no reason to wake.
func (p *program) tell(ctx context.Context) error {
	w := p.of
	w.ctx = ctx
	return w.write(func(tx pgx.Tx, _ *timeline.Writer) error {
		mine, err := w.takes(tx, p.id)
		if err != nil || !mine {
			return err
		}
		told, _, err := p.ended(ctx, tx)
		if err != nil {
			return err
		}
		_, why := p.result()
		now := w.r.Clock.Now()
		return rooms.Ended(ctx, tx, w.agent.Member, events.Command{
			ID: p.id, Command: p.begins(), TookMS: p.took().Milliseconds(), Code: &events.Code{Result: told, Pictures: p.pictures},
		}, errors.Is(why, errHalted), now, now)
	})
}

// takes reports whether it is for the caller to tell how a program ended.
func (w *wake) takes(tx pgx.Tx, id string) (bool, error) {
	q := dbq.New(tx)
	// Whoever tells of an end holds this first and then the row.
	if err := q.LockInstallation(w.ctx); err != nil {
		return false, err
	}
	n, err := q.TakeProgramFromBackground(w.ctx, id)
	if err != nil {
		return false, fmt.Errorf("take program %s from the background: %w", id, err)
	}
	return n > 0, nil
}

// ended is what came of a program that has ended, and whether it came to its end as it should.
// One that was stopped is told of by what is written down.
func (p *program) ended(ctx context.Context, tx pgx.Tx) (string, bool, error) {
	w := p.of
	w.ctx, w.voice.InCode = ctx, false
	res, err := p.result()
	if err != nil {
		told, err := w.unended(tx, p.step, p.place, errors.Is(err, errEnded))
		return told, false, err
	}
	told := prompt.Ran{Result: res, Calls: p.calls, Made: p.made, Functions: p.names, Strangers: p.strangers}
	for _, f := range p.pictures {
		told.Pictures = append(told.Pictures, f.Number)
	}
	return w.voice.Ran(told), res.Problem == nil, nil
}

// orphans tells the agents how those programs ended that were in the background when the last
// core stopped.
func (r *Runner) orphans(ctx context.Context) error {
	r.mu.Lock()
	look := r.orphaned
	r.orphaned = false
	r.mu.Unlock()
	if !look {
		return nil
	}
	rows, err := dbq.New(r.Pool).ListBackgroundPrograms(ctx)
	for _, row := range rows {
		r.mu.Lock()
		runs := r.programs[row.ProcessID] != nil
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

func (r *Runner) orphan(ctx context.Context, row dbq.BackgroundProgram) error {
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
		told, err := w.unended(tx, row.Step, int(row.Place), false)
		if err != nil {
			return err
		}
		now := r.Clock.Now()
		return rooms.Ended(ctx, tx, row.MemberID, events.Command{
			ID: row.ProcessID, Command: row.Code, TookMS: now.Sub(row.StartedAt).Milliseconds(), Code: &events.Code{Result: told},
		}, false, now, now)
	})
}

// running are the ids of the programs that an agent has in the background, those that run
// longest first.
func (r *Runner) running(agent uuid.UUID) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var all []*program
	for _, p := range r.programs {
		if p.of.agent.ID == agent {
			all = append(all, p)
		}
	}
	slices.SortFunc(all, func(a, b *program) int { return a.began.Compare(b.began) })
	out := make([]string, len(all))
	for i, p := range all {
		out[i] = p.id
	}
	return out
}

// ofProgram finds the program in the background that a call names. Where people from outside
// speak, an agent reaches none but those from there.
func (w *wake) ofProgram(args json.RawMessage) (p *program, id string) {
	var named struct {
		Process notation.Text `json:"process"`
	}
	_ = json.Unmarshal(args, &named) // what cannot be read names none
	id = strings.ToLower(strings.TrimSpace(string(named.Process)))
	w.r.mu.Lock()
	defer w.r.mu.Unlock()
	if p = w.r.programs[id]; p == nil || p.of.agent.ID != w.agent.ID || w.outside() && p.of.agent.Member != w.agent.Member {
		return nil, id
	}
	return p, id
}

// ofPrograms are read_output and stop_process where they name a program, and not a command in
// a Space. Without a Space, and where people from outside speak, there are no commands: an id
// of one is that of nothing.
func (w *wake) ofPrograms(c llm.ToolCall) (do func() error, is bool) {
	if c.Name != spacetools.ReadOutput && c.Name != spacetools.StopProcess || !w.offered(c.Name) || c.Raw != "" {
		return nil, false
	}
	p, id := w.ofProgram(c.Args)
	switch {
	case p == nil && len(w.voice.Spaces) > 0:
		return nil, false
	case p == nil || w.in != nil && w.in.program == p: // it cannot wait for its own end
		return func() error {
			return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) {
				return w.voice.Space(spacetools.Result{Say: "process_unknown", Command: events.Command{ID: rooms.Plain(id, 60)}}), false, nil
			})
		}, true
	case c.Name == spacetools.ReadOutput:
		return func() error {
			return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return p.stands(), true, nil })
		}, true
	}
	return func() error { return w.stopProgram(c, p) }, true
}

// stopProgram ends a program of the agent's, and tells it here how far that came.
func (w *wake) stopProgram(c llm.ToolCall, p *program) error {
	if err := w.stands(w.r.Pool); err != nil {
		return err
	}
	ends := func(by int) {
		w.r.mu.Lock()
		p.ending += by
		w.r.mu.Unlock()
	}
	ends(1)
	p.halt(errEnded)
	select {
	case <-p.running.Ended():
	case <-w.ctx.Done():
	}
	err := context.Cause(w.ctx)
	if err == nil {
		err = w.answer(c, func(tx pgx.Tx, _ *timeline.Writer) (string, bool, error) {
			mine, err := w.takes(tx, p.id)
			if err != nil {
				return "", false, err
			}
			if !mine {
				return w.voice.Space(spacetools.Result{Say: "process_told", Command: events.Command{ID: p.id}}), true, nil
			}
			w.pictures = p.pictures
			told, _, err := p.ended(w.ctx, tx)
			return told, true, err
		})
	}
	if err != nil {
		ends(-1)
		w.r.wg.Go(func() { w.r.sees(p) })
		return err
	}
	w.r.forget(p)
	return nil
}
