package spacetools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/space"
)

const (
	// maxOutput is how much of an output a result holds, in characters, and
	// lastOutput how much of its end the agent is told when a command in the
	// background has ended.
	maxOutput  = 5_000
	lastOutput = 2_000
	// maxCommand is how much of a command the agent is told, to know it again,
	// and maxListed how much in a list.
	maxCommand = 200
	maxListed  = 100
	// maxInput is how much a call writes, in bytes.
	maxInput = 1 << 20
	// longest is the longest a command may be given.
	longest = 365 * 24 * time.Hour
	// How many commands of each Space a list has.
	maxRunning = 20
	maxEnded   = 10
)

func (t *Tools) run(ctx context.Context, c Call, a args) (Result, error) {
	switch {
	case strings.TrimSpace(a.Command) == "":
		return Result{}, no(Result{Say: "command_empty"})
	case len(a.Input) > maxInput:
		return Result{}, no(Result{Say: "input_too_long"})
	case a.Timeout < 0 || a.Wait != nil && *a.Wait < 0:
		return Result{}, no(Result{Say: "bad_arguments"})
	}
	h, err := t.at(ctx, c, a.Space)
	if err != nil {
		return Result{}, err
	}
	by, err := t.caller(ctx, c)
	if err != nil {
		return Result{}, err
	}
	id := processID(c.ID)
	on := &command{id, h.id, h.name, line(a.Command, maxCommand), c.Member}

	starting, started := within(ctx, answerWithin)
	defer started()
	err = h.start(starting, c, a, space.Command{
		ID: id, Command: a.Command, Directory: h.under(a.Directory), InitialInput: []byte(a.Input), KeepInput: a.KeepInput, Caller: by,
		Timeout: time.Duration(min(a.Timeout, int64(longest/time.Second))) * time.Second,
	})
	if errors.Is(err, space.ErrUncertain) && ctx.Err() == nil {
		// Whoever looks after the background finds out.
		state, err := h.state(ctx)
		return Result{Say: "command_uncertain", Refused: true, Space: h.name, State: state, Command: events.Command{ID: id}, begun: on}, err
	}
	if err != nil {
		return Result{}, h.refused(starting, err, "space_away")
	}

	wait := DefaultWait
	if a.Wait != nil {
		wait = time.Duration(min(*a.Wait, int64(MaxWait/time.Second))) * time.Second
	}
	waiting, waited := context.WithTimeout(ctx, wait)
	defer waited()
	p, err := h.Wait(waiting, h.id, id)
	switch {
	case err == nil:
		return h.ended(ctx, p)
	case ctx.Err() != nil:
		return Result{}, ctx.Err()
	case errors.Is(err, space.ErrMissing):
		return Result{Say: "command_state", Refused: true, Command: events.Command{ID: id, Space: h.name, State: events.CommandUnknown}}, nil
	case errors.Is(err, space.ErrNotFound):
		return Result{}, no(Result{Say: "space_gone", Space: h.name})
	case waiting.Err() == nil && !errors.Is(err, space.ErrNotConnected):
		return Result{}, err
	}

	// It takes longer, or the connection broke: the command goes on.
	res := Result{Say: "command_background", Space: h.name, Command: events.Command{ID: id}, begun: on}
	looking, looked := within(ctx, answerWithin)
	defer looked()
	p, err = h.Process(looking, h.id, id)
	switch {
	case err == nil && p.Ended():
		return h.ended(ctx, p)
	case err == nil:
		res.Command, res.End = h.tell(looking, p)
	case ctx.Err() != nil:
		return Result{}, ctx.Err()
	default:
		if res.State, err = h.state(ctx); err != nil {
			return Result{}, err
		}
	}
	return res, ctx.Err()
}

// caller is what the command finds in its environment, and with it `letterati`.
func (t *Tools) caller(ctx context.Context, c Call) (*space.Caller, error) {
	one, err := dbq.New(t.Pool).GetAgentOfMember(ctx, c.Member)
	if err != nil {
		return nil, fmt.Errorf("for whom a command runs: %w", err)
	}
	by := &space.Caller{Agent: one.Person.Name, Conversation: one.ConversationID, Language: one.Agent.Language}
	if one.Agent.Handle != nil {
		by.Agent = *one.Agent.Handle
	}
	return by, nil
}

// ended is the result of a command that is over.
func (h here) ended(ctx context.Context, p space.Process) (Result, error) {
	reading, read := within(ctx, answerWithin)
	defer read()
	res := Result{Say: "command_state", Refused: p.State == space.ProcessFailed || p.State == space.ProcessLost, Space: h.name}
	res.Command, res.End = h.tell(reading, p)
	return res, ctx.Err()
}

// about is what there is to say of a command, but for its output.
func (h here) about(p space.Process, most int) events.Command {
	c := events.Command{
		ID: p.ID, Space: h.name, Command: line(p.Command, most), State: string(p.State),
		ExitCode: p.ExitCode, Reason: p.Error, Size: p.OutputBytes, Path: p.OutputPath,
	}
	end := p.EndedAt
	if !p.Ended() {
		end = h.t.Clock.Now()
	}
	c.TookMS = max(0, end.Sub(p.StartedAt).Milliseconds())
	return c
}

// tell is a command with its output: all of it, or the beginning and the end.
// What cannot be read is left out.
func (h here) tell(ctx context.Context, p space.Process) (events.Command, string) {
	c := h.about(p, maxCommand)
	const most = maxOutput * utf8.UTFMax
	head, err := h.Output(ctx, h.id, p.ID, 0, most)
	if err != nil {
		return c, ""
	}
	c.Size = max(c.Size, int64(len(head)))
	begins := []rune(text(head))
	if len(head) < most && len(begins) <= maxOutput {
		c.Output = trimmed(string(begins))
		return c, ""
	}
	tail, err := h.Output(ctx, h.id, p.ID, -most, most)
	if err != nil {
		return c, ""
	}
	ends := []rune(text(tail))
	c.Cut, c.Output = true, string(begins[:min(len(begins), maxOutput/2)])
	return c, trimmed(string(ends[max(0, len(ends)-maxOutput/2):]))
}

// end is a command with the end of its output, from the beginning of a line
// where that is near.
func (h here) end(ctx context.Context, p space.Process) (events.Command, error) {
	c := h.about(p, maxCommand)
	const most = lastOutput * utf8.UTFMax
	tail, err := h.Output(ctx, h.id, p.ID, -most, most)
	if _, bad := errors.AsType[*space.InvalidError](err); bad {
		return c, nil // the file is gone; the size says that there was something
	}
	if err != nil {
		return c, err
	}
	ends := []rune(text(tail))
	c.Cut = c.Size > int64(len(tail)) || len(ends) > lastOutput
	c.Output = string(ends[max(0, len(ends)-lastOutput):])
	if _, rest, ok := strings.Cut(c.Output, "\n"); ok && c.Cut && len(rest) > len(c.Output)/2 {
		c.Output = rest
	}
	c.Output = trimmed(c.Output)
	return c, nil
}

// text reads what a command printed, which may begin inside a character.
func text(b []byte) string {
	for range utf8.UTFMax - 1 {
		if len(b) == 0 || utf8.RuneStart(b[0]) {
			break
		}
		b = b[1:]
	}
	return space.Clean(string(b))
}

// trimmed is an output without the line breaks at its end, unless it has
// nothing else: that is not the same as none.
func trimmed(s string) string {
	if t := strings.TrimRight(s, "\r\n"); t != "" {
		return t
	}
	return s
}

// line is the beginning of a command on one line.
func line(command string, most int) string {
	return cut(strings.Join(strings.Fields(space.Clean(command)), " "), most)
}

func cut(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return string(r[:most]) + "…"
	}
	return s
}

// List is the commands of one Space.
type List struct {
	Space string
	// State says why it could not be reached; empty when it was.
	State          space.State
	Running, Ended []events.Command
	// More is how many are left out.
	More int
}

func (t *Tools) process(ctx context.Context, c Call, a args) (Result, error) {
	id := strings.ToLower(strings.TrimSpace(a.ID))
	switch {
	case !slices.Contains(Actions, a.Action):
		return Result{}, no(Result{Say: "bad_arguments"})
	case a.Action == actionList:
		return t.list(ctx, c)
	case a.Action == actionInput && a.Text == "" && !a.EndInput:
		return Result{}, no(Result{Say: "input_empty"})
	case len(a.Text) > maxInput:
		return Result{}, no(Result{Say: "input_too_long"})
	}
	h, err := t.holding(ctx, c, id)
	if err != nil {
		return Result{}, err
	}
	limited, over := within(ctx, answerWithin)
	defer over()
	switch a.Action {
	case actionOutput:
		p, err := h.Process(limited, h.id, id)
		if err != nil {
			return Result{}, h.refused(limited, err, "space_away")
		}
		res := Result{Say: "command_state", Space: h.name}
		res.Command, res.End = h.tell(limited, p)
		return res, ctx.Err()
	case actionInput:
		// A command that does not read takes no more than its pipe holds.
		writing, wrote := within(ctx, DefaultWait)
		defer wrote()
		if err := h.WriteInput(writing, h.id, id, []byte(a.Text), a.EndInput); err != nil {
			if errors.Is(context.Cause(writing), errNoAnswer) {
				return Result{}, no(Result{Say: "input_partly", Space: h.name, Command: events.Command{ID: id}})
			}
			return Result{}, h.refused(writing, err, "process_uncertain")
		}
		say := "input_written"
		if a.EndInput {
			say = "input_ended"
		}
		return Result{Say: say}, nil
	}
	p, err := h.Stop(limited, h.id, id)
	if err != nil {
		return Result{}, h.refused(limited, err, "process_uncertain")
	}
	res, err := h.ended(ctx, p)
	res.Refused, res.over = false, &command{id: id, space: h.id}
	return res, err
}

// list goes over all Spaces of the agent. One that cannot be reached does not
// hide the others.
func (t *Tools) list(ctx context.Context, c Call) (Result, error) {
	all, err := t.Spaces.As(c.Agent).Spaces(ctx)
	if err != nil {
		return Result{}, err
	}
	if len(all) == 0 {
		return Result{}, no(Result{Say: "space_none"})
	}
	res := Result{Say: "process_listed"}
	for _, s := range all {
		l, err := t.listIn(ctx, c, s)
		if r, ok := errors.AsType[refusal](err); ok {
			if r.Say == "space_gone" {
				continue
			}
			l = List{Space: Called(s), State: r.State}
		} else if err != nil {
			return Result{}, err
		}
		res.Lists = append(res.Lists, l)
	}
	return res, nil
}

func (t *Tools) listIn(ctx context.Context, c Call, s space.Granted) (List, error) {
	h, err := t.in(c, s)
	if err != nil {
		return List{}, err
	}
	limited, over := within(ctx, answerWithin)
	defer over()
	ps, err := h.Processes(limited, h.id)
	if err != nil {
		return List{}, h.refused(limited, err, "space_away")
	}
	l := List{Space: h.name}
	for _, p := range ps {
		to, most := &l.Running, maxRunning
		if p.Ended() {
			to, most = &l.Ended, maxEnded
		}
		if len(*to) == most {
			l.More++
			continue
		}
		*to = append(*to, h.about(p, maxListed))
	}
	return l, nil
}
