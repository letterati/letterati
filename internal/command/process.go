package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/daemon"
	"github.com/letterati/letterati/internal/spacetools"
)

// Process answers `letterati process list`: the commands that the agent ran in the Space
// that was called from. Those in its other Spaces are not told of: another agent here can
// say that it is this one, and shall not see what runs where it cannot go.
func Process(tools *spacetools.Tools) Handler {
	return func(ctx context.Context, by Caller, arguments json.RawMessage) (space.Answer, error) {
		var call daemon.ProcessCall
		if json.Unmarshal(arguments, &call) != nil || call.Action != daemon.ProcessList {
			return space.Answer{Text: prompt.Command.Asked("asked_what", "process "+call.Action), Failed: true}, nil
		}
		var told prompt.Processes
		var err error
		told.Running, told.Ended, told.More, err = tools.Commands(ctx, by.Agent, by.Space)
		switch {
		case errors.Is(err, space.ErrNotFound):
			return space.Answer{Text: prompt.Command.Asked("process_no_space", ""), Failed: true}, nil
		case errors.Is(err, space.ErrNotConnected), errors.Is(err, space.ErrUncertain):
			return space.Answer{Text: prompt.Command.Asked("process_away", ""), Failed: true}, nil
		case err != nil:
			return space.Answer{}, fmt.Errorf("letterati process list: %w", err)
		}
		return space.Answer{Text: prompt.Command.Processes(told)}, nil
	}
}
