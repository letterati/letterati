package spacetools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/space"
)

const (
	// maxOutput is how much of an output a result holds, in characters, and
	// lastOutput how much of its end the agent is told when a command in the
	// background has ended. Much of an output is of no use to the agent, and
	// what it is shown stays before it until it sums up; the whole is in a file.
	maxOutput  = 10_000
	lastOutput = 2_000
	// codeText is how much of an output or of a file a program of the agent's is given: it
	// goes into its memory and not before the agent.
	codeText = 200_000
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
	case a.Timeout < 0:
		return Result{}, no(Result{Say: "negative", Field: "timeout_seconds"})
	case a.Wait != nil && *a.Wait < 0:
		return Result{}, no(Result{Say: "negative", Field: "wait_seconds"})
	}
	h, err := t.at(ctx, c, a.Space)
	if err != nil {
		return Result{}, err
	}
	by, err := t.caller(ctx, c)
	if err != nil {
		return Result{}, err
	}
	id := ProcessID(c.ID)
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
	by := &space.Caller{Agent: one.Person.Name, Conversation: one.ConversationID}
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
	c, shown := h.about(p, maxCommand), maxOutput
	if h.code {
		shown = codeText
	}
	most := shown * utf8.UTFMax
	head, err := h.Output(ctx, h.id, p.ID, 0, most)
	if err != nil {
		return c, ""
	}
	c.Size = max(c.Size, int64(len(head)))
	begins := []rune(h.printed(head))
	if len(head) < most && len(begins) <= shown {
		c.Output = trimmed(string(begins))
		return c, ""
	}
	tail, err := h.Output(ctx, h.id, p.ID, -int64(most), most)
	if err != nil {
		return c, ""
	}
	ends := []rune(h.printed(tail))
	c.Cut, c.Output = true, string(begins[:min(len(begins), shown/2)])
	return c, trimmed(string(ends[max(0, len(ends)-shown/2):]))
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
	ends := []rune(h.printed(tail))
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

// printed is what a command printed, as a terminal would show it in the end: of a line that
// was written over, such as a progress bar, the last that stood there. The file has all of
// it, and so has a program, which may go by what is between.
func (h here) printed(b []byte) string {
	all := text(b)
	if h.code || !strings.Contains(all, "\r") {
		return all
	}
	lines := strings.Split(all, "\n")
	for i, l := range lines {
		shown := strings.TrimRight(l, "\r")
		if at := strings.LastIndexByte(shown, '\r'); at >= 0 {
			lines[i] = l[at+1:]
		}
	}
	return strings.Join(lines, "\n")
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

// output shows what a command has said so far, or all of it.
func (t *Tools) output(ctx context.Context, c Call, a args) (Result, error) {
	h, id, err := t.holding(ctx, c, a)
	if err != nil {
		return Result{}, err
	}
	limited, over := within(ctx, answerWithin)
	defer over()
	p, err := h.Process(limited, h.id, id)
	if err != nil {
		return Result{}, h.refused(limited, err, "space_away")
	}
	res := Result{Say: "command_state", Space: h.name}
	res.Command, res.End = h.tell(limited, p)
	return res, ctx.Err()
}

func (t *Tools) write(ctx context.Context, c Call, a args) (Result, error) {
	if a.Text == "" && !a.EndInput {
		return Result{}, no(Result{Say: "input_empty"})
	}
	if len(a.Text) > maxInput {
		return Result{}, no(Result{Say: "input_too_long"})
	}
	h, id, err := t.holding(ctx, c, a)
	if err != nil {
		return Result{}, err
	}
	// A command that does not read takes no more than its pipe holds.
	writing, over := within(ctx, DefaultWait)
	defer over()
	if err := h.WriteInput(writing, h.id, id, []byte(a.Text), a.EndInput); err != nil {
		if errors.Is(context.Cause(writing), errNoAnswer) {
			return Result{}, no(Result{Say: "input_partly", Space: h.name, Command: events.Command{ID: id}})
		}
		return Result{}, h.refused(writing, err, "process_uncertain")
	}
	if a.EndInput {
		return Result{Say: "input_ended"}, nil
	}
	return Result{Say: "input_written"}, nil
}

func (t *Tools) stop(ctx context.Context, c Call, a args) (Result, error) {
	h, id, err := t.holding(ctx, c, a)
	if err != nil {
		return Result{}, err
	}
	limited, over := within(ctx, answerWithin)
	defer over()
	p, err := h.Stop(limited, h.id, id)
	if err != nil {
		return Result{}, h.refused(limited, err, "process_uncertain")
	}
	res, err := h.ended(ctx, p)
	res.Refused, res.over = false, &command{id: id, space: h.id}
	return res, err
}

// Commands are those that an agent ran in a Space: the ones that run, and the last that
// ended. More is how many are left out. The error is one of the package space.
func (t *Tools) Commands(ctx context.Context, agent, in uuid.UUID) (running, ended []events.Command, more int, err error) {
	limited, over := within(ctx, answerWithin)
	defer over()
	as := t.Spaces.As(agent)
	ps, err := as.Processes(limited, in)
	if err != nil {
		if errors.Is(context.Cause(limited), errNoAnswer) {
			err = space.ErrNotConnected
		}
		return nil, nil, 0, err
	}
	h := here{Agent: as, t: t, id: in}
	for _, p := range ps {
		to, most := &running, maxRunning
		if p.Ended() {
			to, most = &ended, maxEnded
		}
		if len(*to) == most {
			more++
			continue
		}
		*to = append(*to, h.about(p, maxListed))
	}
	return running, ended, more, nil
}
