package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/letterati/letterati/internal/forward"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/daemon"
)

// Forward answers `letterati forward`: the agent opens, lists and closes its links. A
// link leads to the Space that was called from, and only those there are listed and
// closed: another agent that shares it can say that it is this one, and shall learn
// nothing of the Spaces that it does not have. Whether anybody may open a link is not
// to be asked for here; that is the user's alone.
func Forward(links *forward.Service) Handler {
	return func(ctx context.Context, by Caller, arguments json.RawMessage) (space.Answer, error) {
		var call daemon.ForwardCall
		if err := json.Unmarshal(arguments, &call); err != nil {
			call.Action = "" // which is none
		}
		voice := prompt.Voice{Language: by.Language}
		told := prompt.Links{Name: call.Name, Path: call.Path}
		not := func(name string) (space.Answer, error) {
			return space.Answer{Text: voice.Link(name, told), Failed: true}, nil
		}
		var one forward.Forward
		var err error
		done := "forward_opened"
		switch call.Action {
		case daemon.ForwardOpen, daemon.ForwardServe:
			one, err = links.Open(ctx, by.Agent, by.Space, space.ForwardTo{Port: call.Port, Path: call.Path}, call.Name)
		case daemon.ForwardList:
			done = "forward_list"
			var all []forward.Forward
			all, err = links.List(ctx, by.Agent)
			for _, f := range all {
				if f.Space == by.Space {
					told.All = append(told.All, f)
				}
			}
		case daemon.ForwardClose:
			done = "forward_closed"
			one, err = links.Close(ctx, by.Agent, by.Space, call.Name)
		default:
			return not("forward_what")
		}
		if err == nil {
			told.One = one
			return space.Answer{Text: voice.Link(done, told)}, nil
		}
		for why, name := range map[error]string{
			forward.ErrNoDomain:   "forward_no_domain",
			forward.ErrPort:       "forward_bad_port",
			forward.ErrPath:       "forward_bad_path",
			forward.ErrName:       "forward_bad_name",
			forward.ErrNoName:     "forward_no_name",
			forward.ErrTaken:      "forward_taken",
			forward.ErrMany:       "forward_many",
			forward.ErrNotFound:   "forward_none",
			space.ErrMissing:      "forward_missing",
			space.ErrNotConnected: "forward_away",
			space.ErrNotFound:     "forward_no_space",
		} {
			if errors.Is(err, why) {
				return not(name)
			}
		}
		if said, ok := errors.AsType[*space.InvalidError](err); ok {
			told.Reason = said.Reason
			return not("forward_unreadable")
		}
		return space.Answer{}, fmt.Errorf("letterati forward %s: %w", call.Action, err)
	}
}
