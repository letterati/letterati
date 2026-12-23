package wake

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/timeline"
)

const (
	toolSay         = "say"
	toolChooseColor = "choose_color"
	toolEditMemory  = "edit_memory"
	toolReadMemory  = "read_memory"
	toolSearchPast  = "search_past"

	maxSay = 20_000
)

// Red is what waits for a person, so nobody has it for their own.
const (
	redFrom = 10
	redTo   = 45
)

// param is a parameter of a tool: its name and the type it has. Each has to
// be given, since some providers want that; what may be left out is null.
type param struct{ name, kind string }

const (
	typeText         = `"string"`
	typeNumber       = `"integer"`
	typeTextOrNull   = `["string","null"]`
	typeNumberOrNull = `["integer","null"]`
)

// definitions are the tools. The text with a tool's name describes it, and
// the one with its name and a parameter's describes that.
func (w *wake) definitions() []llm.Tool {
	tool := func(name string, params ...param) llm.Tool {
		var props, names []string
		for _, p := range params {
			described, _ := json.Marshal(w.voice.Say(name + "_" + p.name)) // a string always encodes
			props = append(props, fmt.Sprintf(`%q:{"type":%s,"description":%s}`, p.name, p.kind, described))
			names = append(names, strconv.Quote(p.name))
		}
		return llm.Tool{Name: name, Description: w.voice.Say(name), Parameters: json.RawMessage(
			`{"type":"object","properties":{` + strings.Join(props, ",") + `},"required":[` + strings.Join(names, ",") + `],"additionalProperties":false}`)}
	}
	return []llm.Tool{
		tool(toolSay, param{"text", typeText}),
		tool(toolChooseColor, param{"hue", typeNumber}),
		tool(toolEditMemory, param{"name", typeTextOrNull}, param{"old_text", typeText}, param{"new_text", typeText}),
		tool(toolReadMemory, param{"name", typeTextOrNull}, param{"start_line", typeNumberOrNull}),
		tool(toolSearchPast, param{"words", typeTextOrNull}, param{"from", typeTextOrNull}, param{"to", typeTextOrNull}),
	}
}

// act runs one call. Its work and its result are written in one transaction,
// so there is never a call that may or may not have run.
func (w *wake) act(step int64, i int, c llm.ToolCall) error {
	return w.write(func(tx pgx.Tx, t *timeline.Writer) error {
		answer, ok, err := w.run(tx, t, step, i, c)
		if err != nil {
			return fmt.Errorf("%s: %w", c.Name, err)
		}
		_, err = t.Record(w.ctx, w.now.ID, timeline.KindResult, 0, timeline.Result{CallID: c.ID, Name: c.Name, Text: answer, Error: !ok})
		return err
	})
}

// run returns what the call is answered with, and whether it did what it was
// asked to. An error is the core's own. What a call says goes by its step and
// its place in that: the id the provider gave it may be anything.
func (w *wake) run(tx pgx.Tx, t *timeline.Writer, step int64, i int, c llm.ToolCall) (string, bool, error) {
	var args struct {
		Text  string      `json:"text"`
		Hue   json.Number `json:"hue"`
		Name  string      `json:"name"`
		Old   string      `json:"old_text"`
		New   string      `json:"new_text"`
		Start int         `json:"start_line"`
		Words string      `json:"words"`
		From  string      `json:"from"`
		To    string      `json:"to"`
	}
	no := func(why string) (string, bool, error) { return w.voice.Say(why), false, nil }
	remembered := func(r memory.Result, err error) (string, bool, error) {
		if err != nil {
			return "", false, err
		}
		return w.voice.Memory(r), !r.Refused, nil
	}
	if c.Raw != "" || json.Unmarshal(c.Args, &args) != nil {
		return no("bad_arguments")
	}
	now := w.r.Clock.Now()
	switch c.Name {
	case toolSay:
		text := strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(args.Text, "\x00", ""), ""))
		if text == "" || utf8.RuneCountInString(text) > maxSay {
			return no("say_empty")
		}
		// Some models say a message once more after its result, whatever the
		// result asks of them.
		again, err := dbq.New(tx).HasSaid(w.ctx, dbq.HasSaidParams{AgentID: w.agent.ID, Text: text})
		if err != nil {
			return "", false, err
		}
		if again {
			return no("say_again")
		}
		event, _, err := events.Record(w.ctx, tx, events.New{
			RequestID: fmt.Sprintf("say:%s:%d:%d", w.agent.ID, step, i), Kind: events.KindMessage,
			Conversation: w.agent.Conversation, Author: w.agent.Member, Payload: events.Message{Text: text}, At: now,
		})
		if err != nil {
			return "", false, err
		}
		_, err = t.Append(w.ctx, w.now.ID, timeline.KindSaid, event, nil)
		return w.voice.Say("said"), true, err
	case toolChooseColor:
		hue, err := args.Hue.Int64()
		if err != nil || hue < 0 || hue > 359 {
			return no("color_invalid")
		}
		if hue >= redFrom && hue <= redTo {
			return no("color_reserved")
		}
		small := int16(hue)
		return w.voice.Say("color_chosen"), true, dbq.New(tx).SetHue(w.ctx, dbq.SetHueParams{PersonID: w.agent.ID, Hue: &small})
	case toolEditMemory:
		return remembered(memory.Edit(w.ctx, tx, memory.Change{Agent: w.agent.ID, Step: step, At: now, Name: args.Name, Old: args.Old, New: args.New}))
	case toolReadMemory:
		return remembered(memory.Read(w.ctx, tx, w.agent.ID, args.Name, args.Start))
	case toolSearchPast:
		return remembered(memory.Search{Agent: w.agent.ID, Context: w.now.ID, Words: args.Words, From: args.From, To: args.To, Zone: zone(w.items)}.Past(w.ctx, tx))
	}
	return no("unknown_tool")
}
