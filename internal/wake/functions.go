package wake

import (
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

// Some of the functions that are there for a program alone (functions in script.go).

// listProcesses says what the agent has going, in the background and in its Spaces. The
// machines are asked without a transaction.
func (w *wake) listProcesses(c llm.ToolCall) error {
	if err := w.stands(w.r.Pool); err != nil {
		return err
	}
	var all prompt.Processes
	for _, d := range w.r.away(w.agent.ID) {
		if d != w.doing {
			all.Calls = append(all.Calls, events.Command{ID: d.id, Command: gist(d.call), State: string(space.ProcessRunning), TookMS: d.took().Milliseconds(), Code: &events.Code{Tool: d.call.Name}})
		}
	}
	if len(w.voice.Spaces) > 0 {
		var err error
		if all.Commands, all.Unreachable, err = w.r.Spaces.Processes(w.ctx, w.agent.ID); err != nil {
			return err
		}
	}
	return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) {
		return w.voice.Processes(all), true, nil
	})
}

// setRoomDirectory says where the room works that the agent is in, for good. The machine is
// asked for the directory without a transaction, and nothing is changed there.
func (w *wake) setRoomDirectory(step int64, i int, c llm.ToolCall) error {
	// What it thought of before it was stopped has no effect.
	if err := w.stands(w.r.Pool); err != nil {
		return err
	}
	var args struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(c.Args, &args) != nil {
		return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return w.voice.Say("bad_arguments"), false, nil })
	}
	in, directory, no, err := w.r.Spaces.Divide(w.ctx, w.spaceCall(step, i, c), args.Path, "path")
	if err != nil {
		return err
	}
	at := workplace{}
	if no.Refused {
		at.refused = w.voice.Space(no)
	} else if at, err = w.workplace("", in, directory, rooms.Place{}); err != nil {
		return err
	}
	return w.answer(c, func(tx pgx.Tx, _ *timeline.Writer) (string, bool, error) {
		if at.refused != "" {
			return at.refused, false, nil
		}
		if _, gone, err := w.holds(tx, at); err != nil || gone != "" {
			return gone, false, err
		}
		res, err := w.call(step, i).SetPlace(w.ctx, tx, at.Place)
		if err != nil || res.Refused {
			return w.voice.Room(res), false, err
		}
		return w.voice.Space(spacetools.Result{Say: res.Say, Space: at.Name, File: spacetools.File{Path: spacetools.Full(at.Name, res.Directory)}}), true, nil
	})
}
