package wake

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/timeline"
)

const (
	toolSay         = "say"
	toolChooseColor = "choose_color"

	maxSay = 20_000
)

// Red is what waits for a person, so nobody has it for their own.
const (
	redFrom = 10
	redTo   = 45
)

func (w *wake) definitions() []llm.Tool {
	one := func(name, param, schema, describe string) llm.Tool {
		described, _ := json.Marshal(w.voice.Say(describe)) // a string always encodes
		return llm.Tool{Name: name, Description: w.voice.Say(name), Parameters: json.RawMessage(
			`{"type":"object","properties":{"` + param + `":{` + schema + `,"description":` + string(described) + `}},"required":["` + param + `"],"additionalProperties":false}`)}
	}
	return []llm.Tool{
		one(toolSay, "text", `"type":"string"`, "say_text"),
		one(toolChooseColor, "hue", `"type":"integer"`, "choose_color_hue"),
	}
}

// act runs one call. Its work and its result are written in one transaction,
// so there is never a call that may or may not have run.
func (w *wake) act(step int64, i int, c llm.ToolCall) error {
	return w.write(func(tx pgx.Tx, t *timeline.Writer) error {
		answer, ok, err := w.run(tx, t, fmt.Sprintf("%s:%d:%d", w.agent.ID, step, i), c)
		if err != nil {
			return fmt.Errorf("%s: %w", c.Name, err)
		}
		_, err = t.Record(w.ctx, w.now.ID, timeline.KindResult, 0, timeline.Result{CallID: c.ID, Name: c.Name, Text: w.voice.Say(answer), Error: !ok})
		return err
	})
}

// run returns the name of the text the call is answered with, and whether it
// did what it was asked to. An error is the core's own. id names the call:
// the one the provider gave it may be anything.
func (w *wake) run(tx pgx.Tx, t *timeline.Writer, id string, c llm.ToolCall) (string, bool, error) {
	var args struct {
		Text string      `json:"text"`
		Hue  json.Number `json:"hue"`
	}
	if c.Raw != "" || json.Unmarshal(c.Args, &args) != nil {
		return "bad_arguments", false, nil
	}
	switch c.Name {
	case toolSay:
		text := strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(args.Text, "\x00", ""), ""))
		if text == "" || utf8.RuneCountInString(text) > maxSay {
			return "say_empty", false, nil
		}
		event, _, err := events.Record(w.ctx, tx, events.New{
			RequestID: "say:" + id, Kind: events.KindMessage,
			Conversation: w.agent.Conversation, Author: w.agent.Member, Payload: events.Message{Text: text}, At: w.r.Clock.Now(),
		})
		if err != nil {
			return "", false, err
		}
		_, err = t.Append(w.ctx, w.now.ID, timeline.KindSaid, event, nil)
		return "said", true, err
	case toolChooseColor:
		hue, err := args.Hue.Int64()
		if err != nil || hue < 0 || hue > 359 {
			return "color_invalid", false, nil
		}
		if hue >= redFrom && hue <= redTo {
			return "color_reserved", false, nil
		}
		small := int16(hue)
		return "color_chosen", true, dbq.New(tx).SetHue(w.ctx, dbq.SetHueParams{PersonID: w.agent.ID, Hue: &small})
	}
	return "unknown_tool", false, nil
}
