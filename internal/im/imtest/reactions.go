package imtest

import (
	"context"

	"github.com/letterati/letterati/internal/im"
)

// React stands in for what is written elsewhere at this time.
func (*Platform) React(context.Context, im.Connection, im.Reaction) im.Answer {
	return im.Answer{Outcome: im.Refused, Reason: im.ReasonEmoji}
}
