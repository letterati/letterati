package rooms

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// CodingCall is a coding agent at work in its room: what it does there with one
// call of a tool. It is the counterpart of Call, which is an agent's.
type CodingCall struct {
	// Coding is the coding agent, as coding_agents has it.
	Coding uuid.UUID
	// ID makes what the call does count once, however often it arrives.
	ID string
	// User and Self are the words for the user and for the coding agent itself
	// in what it reads, in its language.
	User, Self string
}

var errNotYet = errors.New("not written yet")

// Say says something in the room while it works. It wakes the agent it names,
// and nobody when it names none; what it says at the end of a turn is told by
// itself (internal/codingagent). A Result that is Refused has no effect.
func (c CodingCall) Say(ctx context.Context, tx pgx.Tx, text string, to []string) (Result, error) {
	return Result{}, errNotYet
}

// History reads what happened in the room, the latest first and then
// backwards, as Call.History does for an agent.
func (c CodingCall) History(ctx context.Context, tx pgx.Tx, before int64) (Result, error) {
	return Result{}, errNotYet
}
