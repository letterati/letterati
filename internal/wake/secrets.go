package wake

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/secrets"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

// An agent asks the user for what no model may see with one of two tools, which show as the
// same card: what is entered goes into files of a Space, or to a command there as its input.
// The agent does not wait for it. It wakes once the user has entered it or declines
// (rooms.SecretSettled). There is neither where people from outside speak.
const (
	toolSecretFile  = "ask_for_secret_file"
	toolSecretInput = "ask_for_secret_input"
)

// secretTools are both of them.
func (w *wake) secretTools(spaces []string) []llm.Tool {
	if !w.voice.AsksSecrets {
		return nil
	}
	said := func(what string) string {
		text, _ := json.Marshal(w.voice.Say(toolSecretFile + "_" + what)) // a string always encodes
		return string(text)
	}
	each := `"array","items":{"type":"object","properties":{"name":{"type":"string","description":` + said("name") + `},"path":{"type":"string","description":` + said("path") +
		`}},"required":["name","path"],"additionalProperties":false}`
	return []llm.Tool{
		w.tool(toolSecretFile, param{"secrets", each}, param{"url", typeTextOrNull}, param{"replace", typeYesOrNull}),
		w.tool(toolSecretInput, param{"name", typeText}, param{"space", oneOf(spaces)}, param{"command", typeText}, param{"directory", typeTextOrNull}, param{"url", typeTextOrNull}),
	}
}

// askForSecret asks the user for something. Whether it can go where it is to is found out
// before, without a transaction: a machine takes its time, and the user is not to enter
// something in vain. They are told of it where they are.
func (w *wake) askForSecret(step int64, i int, c llm.ToolCall) error {
	// What it thought of before it was stopped has no effect.
	if err := w.stands(w.r.Pool); err != nil {
		return err
	}
	var args struct {
		Secrets []secrets.Wanted `json:"secrets"`
		URL     string           `json:"url"`
		Replace bool             `json:"replace"`
		// Of one for a command.
		Name      string `json:"name"`
		Space     string `json:"space"`
		Command   string `json:"command"`
		Directory string `json:"directory"`
	}
	refuse := func(answer string) error {
		return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return answer, false, nil })
	}
	if json.Unmarshal(c.Args, &args) != nil {
		return refuse(w.voice.Say("bad_arguments"))
	}
	asked, paths := secrets.Asked{Secrets: args.Secrets, URL: args.URL, Replace: args.Replace}, []string{}
	if c.Name == toolSecretInput {
		if asked = (secrets.Asked{Secrets: []secrets.Wanted{{Name: args.Name}}, URL: args.URL, Command: strings.TrimSpace(events.Clean(args.Command)), Directory: args.Directory}); asked.Command == "" {
			return refuse(w.voice.Say("command_empty"))
		}
	}
	if wrong := asked.Clean(); wrong != "" {
		return refuse(w.voice.Secret(prompt.Secret{Say: wrong}))
	}
	for _, s := range asked.Secrets {
		paths = append(paths, s.Path)
	}
	var at spacetools.SecretPlace
	var no spacetools.Result
	var err error
	if call := w.spaceCall(step, i, c); c.Name == toolSecretInput {
		at, no, err = w.r.Spaces.SecretInput(w.ctx, call, args.Space, args.Directory)
	} else {
		at, no, err = w.r.Spaces.SecretFiles(w.ctx, call, paths, asked.Replace)
	}
	w.goesTo("")
	if err != nil {
		return err
	}
	if no.Refused {
		return refuse(w.voice.Space(no))
	}
	for i := range at.Paths {
		asked.Secrets[i].Path = at.Paths[i]
	}
	asked.Directory = at.Directory
	// Right after a start of the core nobody knows yet whether the user is at a page.
	if w.r.Presence != nil && !w.r.Presence.Known() {
		if err := w.r.Presence.Wait(w.ctx); err != nil {
			return err
		}
	}
	return w.answer(c, func(tx pgx.Tx, _ *timeline.Writer) (string, bool, error) {
		told := prompt.Secret{Say: "secret_asked"}
		request, number, event, err := secrets.Ask(w.ctx, tx, secrets.Asking{
			Conversation: w.agent.Conversation, Member: w.agent.Member, Space: at.Space, SpaceName: at.Name, Asked: asked,
		}, w.r.Clock.Now())
		if err != nil {
			return "", false, err
		}
		told.Number = number
		if w.r.IM != nil {
			if told.Route, err = w.r.IM.AsksForSecret(w.ctx, tx, w.agent.ID, w.agent.Member, request, asked.Names()); err != nil {
				return "", false, err
			}
		}
		if told.Route.Via == nil && !w.agent.Room && w.r.Push != nil {
			told.Reminds = w.r.Push.Queue(w.ctx, tx, w.agent.ID, []int64{event})
		}
		return w.voice.Secret(told), true, nil
	})
}

// cancelSecret takes back one that the agent asked for.
func (w *wake) cancelSecret(tx pgx.Tx, number int64) (string, bool, error) {
	_, err := secrets.Withdraw(w.ctx, tx, w.agent.ID, number, w.r.Clock.Now())
	told := prompt.Secret{Say: "secret_cancelled", Number: number}
	switch {
	case errors.Is(err, secrets.ErrNone):
		told.Say = "secret_unknown"
	case errors.Is(err, secrets.ErrOver):
		told.Say = "secret_over"
	case err != nil:
		return "", false, err
	}
	return w.voice.Secret(told), err == nil, nil
}
