package codingagent

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/daemon"
)

// The tools a coding agent has in its room, and the MCP server that they are
// on. The name is what the vendors' programs show beside the user's own
// servers.
const (
	toolServer  = "letterati"
	toolSay     = "room_say"
	toolHistory = "room_history"
	// What the user is to enter and no model may see (secrets.go).
	toolSecretFile  = "ask_for_secret_file"
	toolSecretInput = "ask_for_secret_input"
)

// toolNames are all of them.
var toolNames = []string{toolSay, toolHistory, toolSecretFile, toolSecretInput}

// tool is one as MCP has it.
type tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations map[string]bool `json:"annotations"`
	// Meta is for Antigravity, whose model would have to search for the tool
	// before it knew of it. The others are told where the server is named.
	Meta map[string]bool `json:"_meta"`
}

// toolList are the tools in a language. The text with a tool's name describes
// it, and the one with its name and a parameter's describes that.
func toolList(v prompt.Voice) []tool {
	one := func(name, required string, readOnly bool, params ...[2]string) tool {
		var props []string
		for _, p := range params {
			described, _ := json.Marshal(v.Say("coding_" + name + "_" + p[0])) // a string always encodes
			props = append(props, fmt.Sprintf(`%q:{"type":%s,"description":%s}`, p[0], p[1], described))
		}
		// openWorldHint is true unless said otherwise, and destructiveHint too:
		// neither is so.
		return tool{Name: name, Description: v.Say("coding_" + name), InputSchema: json.RawMessage(
			`{"type":"object","properties":{` + strings.Join(props, ",") + `},"required":[` + required + `],"additionalProperties":false}`),
			Annotations: map[string]bool{"readOnlyHint": readOnly, "destructiveHint": false, "openWorldHint": false},
			Meta:        map[string]bool{"antigravity/alwaysLoad": true}}
	}
	const texts = `"array","items":{"type":"string"}`
	said := func(what string) string {
		text, _ := json.Marshal(v.Say("coding_" + toolSecretFile + "_" + what)) // as above
		return string(text)
	}
	each := `"array","items":{"type":"object","properties":{"name":{"type":"string","description":` + said("name") + `},"path":{"type":"string","description":` + said("path") +
		`}},"required":["name","path"],"additionalProperties":false}`
	return []tool{
		one(toolSay, `"text"`, false, [2]string{"text", `"string"`}, [2]string{"to", texts}, [2]string{"files", texts}),
		one(toolHistory, "", true, [2]string{"before", `"integer"`}),
		one(toolSecretFile, `"secrets"`, false, [2]string{"secrets", each}, [2]string{"url", `"string"`}, [2]string{"replace", `"boolean"`}),
		one(toolSecretInput, `"name","command"`, false, [2]string{"name", `"string"`}, [2]string{"command", `"string"`}, [2]string{"directory", `"string"`}, [2]string{"url", `"string"`}),
	}
}

// tools gives a session its tools, and returns what the process with this id
// has to have beside it for that.
func (w *worker) tools(ctx context.Context, open *driver.Open, process string) ([]byte, error) {
	c := w.row.CodingAgent
	command, err := w.as.ToolsCommand(ctx, *c.SpaceID, process)
	if err != nil {
		return nil, err
	}
	list, err := json.Marshal(toolList(prompt.Voice{Language: c.Language, MaxFile: w.Files.Max}))
	if err != nil {
		return nil, err
	}
	t := daemon.Tools{Credential: credential(c), List: list}
	t.Unreached, t.Unknown, t.TooLong = prompt.CodingCalls(c.Language)
	open.Tools = &driver.Tools{Name: toolServer, Command: command, Has: toolNames}
	return space.Tools(t)
}

// credential shows whose a call is: the coding agent's id, and the secret that
// goes with it.
func credential(c dbq.CodingAgent) string { return c.ID.String() + "." + c.Credential.String() }

// call does what a program in a Space asks for with a tool. Whoever calls may be
// anybody who found the credential: it is worth no more than its one coding
// agent in its room, from the Space it works in and while its program runs.
func (h *Host) call(ctx context.Context, c space.Call) (space.Answer, error) {
	var answer space.Answer
	said := false
	var args struct {
		Text   string   `json:"text"`
		To     []string `json:"to"`
		Files  []string `json:"files"`
		Before int64    `json:"before"`
		wanting
	}
	id, wrong := uuid.Parse(c.ID)
	if len(c.Arguments) > 0 && wrong == nil {
		wrong = json.Unmarshal(c.Arguments, &args)
	}
	var sent []uuid.UUID
	if c.Tool == toolSay && len(args.Files) > 0 && wrong == nil {
		var why string
		var err error
		if sent, why, err = h.fetch(ctx, c, id.String(), args.Files); err != nil {
			return space.Answer{}, fmt.Errorf("a coding agent's files: %w", err)
		}
		if why != "" {
			return space.Answer{Text: why, Failed: true}, nil
		}
	}
	if (c.Tool == toolSecretFile || c.Tool == toolSecretInput) && wrong == nil {
		return h.askForSecret(ctx, c, id, args.wanting)
	}
	err := db.InTx(ctx, h.Pool, func(tx pgx.Tx) error {
		answer, said = space.Answer{Failed: true}, false
		q := dbq.New(tx)
		row, err := caller(ctx, q, c)
		if err != nil {
			return err
		}
		v := prompt.Voice{Language: row.CodingAgent.Language}
		if row.MemberID == uuid.Nil {
			answer.Text = v.Say("coding_call_shut")
			return nil
		}
		if wrong != nil {
			answer.Text = v.Say("coding_call_wrong")
			return nil
		}
		in := rooms.CodingCall{Coding: row.CodingAgent.ID, ID: id.String(), Now: h.Clock.Now(), User: v.Say("user"), Self: v.Say("you")}
		var res rooms.Result
		switch c.Tool {
		case toolSay:
			res, err = in.Say(ctx, tx, args.Text, args.To, sent)
			said = !res.Refused
		case toolHistory:
			res, err = in.History(ctx, tx, args.Before)
		default:
			answer.Text = v.Say("unknown_tool")
			return nil
		}
		answer = space.Answer{Text: v.Room(res), Failed: res.Refused}
		return err
	})
	if err != nil {
		return space.Answer{}, fmt.Errorf("a call of a coding agent's: %w", err)
	}
	if said {
		h.Bell.Ring()
	}
	return answer, nil
}

// caller is the coding agent that makes a call, and holds the installation, so
// that nothing about its room changes meanwhile. When it may not, nothing but
// the language is in what it returns.
func caller(ctx context.Context, q *dbq.Queries, c space.Call) (dbq.GetCodingAgentRow, error) {
	var nobody dbq.GetCodingAgentRow
	name, _, _ := strings.Cut(c.Credential, ".")
	id, err := uuid.Parse(name)
	if err != nil {
		return nobody, nil //nolint:nilerr // a wrong credential, and it is told so
	}
	row, err := q.GetCodingAgent(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nobody, nil
	}
	if err != nil {
		return nobody, err
	}
	if subtle.ConstantTimeCompare([]byte(c.Credential), []byte(credential(row.CodingAgent))) != 1 {
		return nobody, nil
	}
	if err := q.LockInstallation(ctx); err != nil {
		return nobody, err
	}
	if row, err = q.GetCodingAgent(ctx, id); err != nil {
		return nobody, err
	}
	if in := row.CodingAgent.SpaceID; in == nil || *in != c.Space || row.CodingAgent.ProcessID == "" || row.Shut != "" || row.Archived {
		nobody.CodingAgent.Language = row.CodingAgent.Language
		return nobody, nil
	}
	return row, nil
}
