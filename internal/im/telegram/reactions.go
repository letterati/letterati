package telegram

import (
	"context"

	"github.com/letterati/letterati/internal/im"
)

// React stands in for what is written elsewhere at this time.
func (*Telegram) React(context.Context, im.Connection, im.Reaction) im.Answer {
	return im.Answer{Outcome: im.Refused, Reason: im.ReasonEmoji}
}
