package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const agyVersion = "1.6.3"

// agy is `agy acp`, the Agent Client Protocol over its input and output. It
// serves one session.
type agy struct {
	session, appended string
	cwd               string
	server            *server

	mu            sync.Mutex
	inputs        int // how many prompts the session had
	model, effort string
	// asked is the prompt that is answered at the end of the turn, queue what
	// came into it since, and usage what waits for that end.
	asked   json.RawMessage
	queue   []string
	usage   []json.RawMessage
	running bool
	// left are the instructions of a turn that ended with a refusal. The model
	// remembers them.
	left    []string
	ctx     context.Context // of all that runs
	stop    context.CancelFunc
	said    int
	number  int
	waiting map[string]chan bool
	// ended are the commands in the background that began no turn yet.
	ended []string
	below sync.WaitGroup // the subagents
	// subs end one of them, by its conversation.
	subs map[string]context.CancelFunc
}

func agyMain(args []string) {
	how := standingOf("antigravity")
	model, effort := or(how.Model, models[0]), or(how.Effort, "low")
	switch strings.Join(args, " ") {
	case "--version":
		fmt.Println(agyVersion)
		return
	case "login --no-browser":
		signInHere("antigravity")
		return
	case "login --status":
		switch {
		case how.SignedOut:
			fmt.Println("Not signed in.")
			os.Exit(1)
		case how.Pays == "key":
			fmt.Println("Signed in with a Gemini API key.")
			return
		}
		fmt.Println("Signed in as someone@example.com (Google OAuth).")
		return
	case "usage --json":
		resets := how.quota("antigravity")
		if how.Refuses != "" {
			fmt.Fprintln(os.Stderr, "Error:", how.Refuses)
			os.Exit(1)
		}
		bucket := func(i int, name, window string) obj {
			return obj{"id": window, "name": name, "window": window, "remaining_fraction": 1 - used[i]/100, "reset_time": resets[i].UTC().Format(time.RFC3339)}
		}
		put(obj{"conversation_id": "", "status": "SUCCESS", "response": "Usage of someone@example.com", "account": "someone@example.com", "command": obj{"name": "usage", "data": obj{"groups": []obj{
			{"name": "Fake models", "buckets": []obj{bucket(1, "Weekly", "weekly"), bucket(0, "Five Hour", "5h")}},
			{"name": "Other models", "buckets": []obj{bucket(1, "Weekly", "weekly")}},
		}}}})
		return
	case "models":
		for _, m := range models {
			for _, e := range []string{"high", "low"} {
				fmt.Printf("%s-%s\t%s (%s)\n", m, e, strings.ToUpper(m[:1])+m[1:], strings.ToUpper(e[:1])+e[1:])
			}
		}
		return
	case "-p /model --output-format json --print-timeout 20s":
		put(obj{"conversation_id": "", "status": "SUCCESS", "command": obj{"name": "model", "data": obj{"id": model + "-" + effort, "effort": effort}}})
		return
	case "acp":
	default:
		fmt.Fprintln(os.Stderr, "fake agy: only --version, login --status, usage, models, -p /model and acp")
		os.Exit(2)
	}
	// It does not begin with the model of its configuration.
	g := &agy{model: models[0], effort: "low", waiting: map[string]chan bool{}, subs: map[string]context.CancelFunc{}}
	g.ctx, g.stop = context.WithCancel(context.Background())
	lines(g.line)
	g.mu.Lock()
	g.stop()
	time.Sleep(50 * time.Millisecond)
}

func agyAnswer(id json.RawMessage, result obj) {
	put(obj{"jsonrpc": "2.0", "id": id, "result": result})
}

func agyRefuse(id json.RawMessage, code int, why string) {
	put(obj{"jsonrpc": "2.0", "id": id, "error": obj{"code": code, "message": why}})
}

// line handles one line of input.
func (g *agy) line(raw []byte) {
	var in struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Session string `json:"sessionId"`
			Servers []struct {
				Name string `json:"name"`
				serverConfig
			} `json:"mcpServers"`
			Meta struct {
				Own struct {
					Prompt struct {
						Append string `json:"append"`
					} `json:"systemPrompt"`
				} `json:"antigravity"`
			} `json:"_meta"`
			Option string `json:"configId"`
			Value  string `json:"value"`
			Prompt []struct {
				Text string `json:"text"`
			} `json:"prompt"`
		} `json:"params"`
		Result struct {
			Outcome struct {
				Option string `json:"optionId"`
			} `json:"outcome"`
		} `json:"result"`
	}
	_ = json.Unmarshal(raw, &in)
	p := &in.Params
	if out := standingOf("antigravity").SignedOut; out && (strings.HasPrefix(in.Method, "session/") && in.Method != "session/cancel") {
		agyRefuse(in.ID, -32000, "Authentication required")
		return
	}
	switch in.Method {
	case "":
		var id string
		_ = json.Unmarshal(in.ID, &id)
		g.mu.Lock()
		if ch := g.waiting[id]; ch != nil {
			ch <- in.Result.Outcome.Option == "allow"
			delete(g.waiting, id)
		}
		g.mu.Unlock()
	case "initialize":
		agyAnswer(in.ID, obj{"protocolVersion": 1, "agentInfo": obj{"name": "Antigravity ACP Server", "version": agyVersion}})
	case "session/new", "session/resume":
		if in.Method == "session/new" {
			g.session = uuid()
		} else if g.session = p.Session; !load("antigravity-"+p.Session, &g.inputs) {
			agyRefuse(in.ID, -32603, "Failed to read session "+p.Session+"; retry, or load it with session/load")
			return
		}
		g.cwd, _ = os.Getwd()
		g.appended = p.Meta.Own.Prompt.Append
		servers := map[string]serverConfig{}
		for _, one := range p.Servers {
			servers[one.Name] = one.serverConfig
		}
		if g.server = serve(servers); g.server != nil {
			g.server.tools = g.server.eager // the others it would have to search for
		}
		agyAnswer(in.ID, obj{"sessionId": g.session, "configOptions": g.options()})
	case "session/set_config_option":
		g.mu.Lock()
		defer g.mu.Unlock()
		switch {
		case p.Option == "model" && slices.Contains(models, p.Value):
			g.model = p.Value
		case p.Option == "model":
			agyRefuse(in.ID, -32602, "Unknown model ID: "+p.Value)
			return
		default:
			g.effort = p.Value
		}
		agyAnswer(in.ID, obj{"configOptions": g.options()})
	case "session/prompt":
		g.prompt(in.ID, p.Prompt[0].Text)
	case "session/cancel":
		g.mu.Lock()
		if end := g.subs[p.Session]; end != nil {
			end()
			g.mu.Unlock()
			return
		}
		g.stop() // what runs in the background too
		g.ctx, g.stop = context.WithCancel(context.Background())
		for id, ch := range g.waiting {
			close(ch)
			delete(g.waiting, id)
		}
		g.mu.Unlock()
	default:
		agyRefuse(in.ID, -32601, "Method not found: "+in.Method)
	}
}

func (g *agy) options() []obj {
	one := func(id, current string, all ...string) obj {
		var options []obj
		for _, v := range all {
			options = append(options, obj{"value": v, "name": v})
		}
		return obj{"id": id, "category": id, "type": "select", "currentValue": current, "options": options}
	}
	return []obj{one("model", g.model, models...), one("thought_level", g.effort, "low", "high")}
}

func (g *agy) update(kind string, more obj) {
	more["sessionUpdate"] = kind
	put(obj{"jsonrpc": "2.0", "method": "session/update", "params": obj{"sessionId": g.session, "update": more}})
}

func (g *agy) prompt(id json.RawMessage, text string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if text == "/usage" {
		if g.asked != nil {
			g.usage = append(g.usage, id)
		} else {
			g.used(id)
		}
		return
	}
	if len(g.waiting) > 0 {
		agyRefuse(id, -32603, "Can't add this prompt to session "+g.session+": the running prompt is waiting for a permission or question answer; answer it or send session/cancel, then send this prompt again")
		return
	}
	if text == "/compact" && !g.running {
		g.running, g.asked = true, id
		go g.shorten(g.ctx)
		return
	}
	g.inputs++
	save("antigravity-"+g.session, g.inputs)
	if g.asked != nil {
		agyAnswer(g.asked, obj{"stopReason": "end_turn"})
	}
	g.asked = id
	g.queue = append(g.queue, text)
	if !g.running {
		g.running = true
		go g.turn(g.ctx, nil)
	}
}

// shorten makes its context shorter, and says nothing when that works.
func (g *agy) shorten(ctx context.Context) {
	why := shortens(ctx)
	g.mu.Lock()
	defer g.mu.Unlock()
	stop := "end_turn"
	switch {
	case ctx.Err() != nil:
		stop = "cancelled"
	case why != "":
		g.said++
		g.update("agent_message_chunk", obj{"messageId": "step-" + strconv.Itoa(g.said), "content": obj{"type": "text", "text": "\n⚠ " + why + "\n"}})
	}
	agyAnswer(g.asked, obj{"stopReason": stop})
	for _, id := range g.usage {
		g.used(id)
	}
	g.asked, g.usage, g.running = nil, nil, false
	g.wake()
}

// used answers /usage, which asks no model.
func (g *agy) used(id json.RawMessage) {
	g.update("agent_message_chunk", obj{"content": obj{"type": "text", "text": "### Session\n- Context: 0 / 1000 tokens"}})
	agyAnswer(id, obj{"stopReason": "end_turn"})
}

// more takes in what was said meanwhile.
func (g *agy) more() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.come()
}

func (g *agy) come() []string {
	var out []string
	for _, text := range g.queue {
		out = append(out, instructionsIn(text)...)
	}
	if len(g.queue) > 0 {
		out, g.left = append(out, g.left...), nil
	}
	g.queue = nil
	return out
}

func (g *agy) turn(ctx context.Context, steps []string) {
	a := &agent{ctx: ctx}
	for {
		failed := play(g, a, steps, g.more)
		g.below.Wait() // it is told of their ends in the same turn
		g.mu.Lock()
		if a.quit {
			g.left, a.quit = a.rest, false
		}
		if failed != nil {
			why := map[string]string{"limit": "Individual quota reached. Please upgrade your plan.", "busy": "There was a network issue connecting to the server, please try again."}
			g.said++
			g.update("agent_message_chunk", obj{"messageId": "step-" + strconv.Itoa(g.said), "content": obj{"type": "text", "text": "\n⚠ " + or(why[failed.kind], failed.text) + "\n"}})
		}
		if failed == nil && ctx.Err() == nil && len(g.queue) > 0 {
			steps = g.come()
			g.mu.Unlock()
			continue
		}
		break
	}
	defer g.mu.Unlock()
	stop := "end_turn"
	if ctx.Err() != nil {
		stop = "cancelled"
		g.queue, g.ended, g.left = nil, nil, nil
	}
	if g.asked != nil {
		agyAnswer(g.asked, obj{"stopReason": stop})
		for _, id := range g.usage {
			g.used(id)
		}
	}
	g.asked, g.usage, g.running = nil, nil, false
	g.wake()
}

// wake begins a turn for what ended in the background. mu is held.
func (g *agy) wake() {
	if g.running || len(g.ended) == 0 {
		return
	}
	var steps []string
	for _, command := range g.ended {
		steps = append(steps, "say "+command+" ended")
	}
	g.ended, g.running = nil, true
	go g.turn(g.ctx, steps)
}

// answer tells that the model has answered, which is before its tools are
// used.
func (g *agy) answer(a *agent) {
	if a.tool == "" {
		g.update("usage_update", obj{"used": length.Load(), "size": window})
	}
}

func (g *agy) words(a *agent, kind, text string) {
	if a.tool != "" {
		return // of a subagent it tells nothing
	}
	g.mu.Lock()
	g.said++
	id := "step-" + strconv.Itoa(g.said)
	g.mu.Unlock()
	half := len(text) / 2
	for !strings.HasPrefix(text[half:], " ") && half > 0 {
		half--
	}
	for _, piece := range []string{"\n\n" + text[:half], text[half:]} {
		g.update(kind, obj{"messageId": id, "content": obj{"type": "text", "text": piece}})
	}
}

func (g *agy) say(a *agent, text string) {
	a.report = text
	g.words(a, "agent_message_chunk", text)
	g.answer(a)
}

func (g *agy) think(a *agent, text string) { g.words(a, "agent_thought_chunk", text) }

// agyUse is a tool that is used.
type agyUse struct {
	g    *agy
	a    *agent
	tell bool
	call obj
}

func (g *agy) use(a *agent, name, kind, title string, input obj) *agyUse {
	u := &agyUse{g: g, a: a, tell: a.tool == "", call: obj{"toolCallId": named("call_"), "name": name, "kind": kind, "title": title, "rawInput": input}}
	if a.tool != "" {
		u.call["toolCallId"] = a.id + ":" + asString(u.call["toolCallId"])
	}
	if path := asString(input["Path"]); path != "" {
		u.call["locations"] = []obj{{"path": path}}
	}
	g.answer(a)
	u.told("tool_call", "in_progress", nil)
	return u
}

func (u *agyUse) told(kind, status string, more obj) {
	if !u.tell {
		return
	}
	line := obj{"status": status}
	for _, from := range []obj{u.call, more} {
		for k, v := range from {
			line[k] = v
		}
	}
	u.g.update(kind, line)
}

func agyText(text string) []obj {
	return []obj{{"type": "content", "content": obj{"type": "text", "text": text}}}
}

func (u *agyUse) end(status, text string, more obj) {
	line := obj{"rawOutput": text, "content": agyText(text)}
	for k, v := range more {
		line[k] = v
	}
	u.told("tool_call_update", status, line)
}

// allow asks for approval. Without it the turn ends, and nothing is said.
func (u *agyUse) allow(content []obj) bool {
	g := u.g
	g.mu.Lock()
	if u.a.ctx.Err() != nil {
		g.mu.Unlock()
		u.end("failed", "canceled", nil)
		return false
	}
	g.number++
	id, ch := strconv.Itoa(g.number), make(chan bool, 1)
	g.waiting[id] = ch
	u.told("tool_call_update", "pending", nil)
	u.tell = true // of a subagent's it is told from here on
	call := obj{"status": "pending"}
	for k, v := range u.call {
		call[k] = v
	}
	if content != nil {
		call["content"] = content
	}
	put(obj{"jsonrpc": "2.0", "id": id, "method": "session/request_permission", "params": obj{
		"sessionId": g.session, "toolCall": call,
		"options": []obj{{"optionId": "allow", "name": "Allow", "kind": "allow_once"}, {"optionId": "deny", "name": "Deny", "kind": "reject_once"}},
	}})
	g.mu.Unlock()
	if yes, ok := <-ch; yes {
		u.told("tool_call_update", "in_progress", nil)
		return true
	} else if !ok {
		u.end("failed", "canceled", nil)
		return false
	}
	if u.a.tool != "" {
		// It stands there without an end until its own hears of it.
		for before := g.heard(); u.a.ctx.Err() == nil && g.heard() == before; {
			time.Sleep(10 * time.Millisecond)
		}
	} else {
		u.end("failed", "permission check failed: user denied permission", nil)
	}
	u.a.quit = true
	return false
}

func agyRan(out string, code int) (string, obj) {
	text := fmt.Sprintf("Command exited with code %d.\n\nCommand output:\n%s", code, strings.ReplaceAll(out, "\n", "\r\n"))
	if out == "" {
		text = fmt.Sprintf("Command exited with code %d.\n\nNo output from the command.", code)
	}
	return text, obj{"rawOutput": obj{"output": text, "exit_code": code}}
}

// agyMost is how much of an output it passes on: all of it is in a file.
const agyMost = 10 << 10

func (u *agyUse) ran(ctx context.Context, out string, code int) {
	if ctx.Err() != nil || code < 0 {
		text := "Command was terminated by signal or canceled.\n\nNo output from the command."
		u.end("failed", text, obj{"rawOutput": obj{"output": text, "exit_code": -1}})
		return
	}
	text, more := agyRan(out, code)
	if len(text) > agyMost {
		file := keepAt("outputs", asString(u.call["toolCallId"])+".txt")
		_ = os.MkdirAll(filepath.Dir(file), 0o700)
		_ = os.WriteFile(file, []byte(text), 0o600)
		text = fmt.Sprintf("The tool's output was truncated due to being too long. You can find the full output in a file at file://%s.\n\nHere is a preview with the middle of the output truncated:\n%s", file, text[:agyMost])
	}
	u.end("completed", text, more)
}

func (g *agy) command(a *agent, command string, ask bool) {
	u := g.use(a, "run_command", "execute", command, obj{"CommandLine": command, "WaitMsBeforeAsync": 5000, "toolSummary": "Run " + command})
	if ask && !u.allow(nil) {
		return
	}
	out, code := shell(a.ctx, command, u.env()...)
	u.ran(a.ctx, out, code)
}

// env says whose a command is.
func (u *agyUse) env() []string {
	call := asString(u.call["toolCallId"])
	if u.a.tool != "" {
		call = strings.TrimPrefix(call, u.a.id+":")
	}
	source, _ := json.Marshal(obj{"tool": obj{"toolCall": obj{"id": call, "name": "run_command"}}})
	return []string{"ANTIGRAVITY_SOURCE_METADATA=" + string(source)}
}

func (g *agy) background(a *agent, command string) {
	u := g.use(a, "run_command", "execute", command, obj{"CommandLine": command, "IsDaemon": true, "WaitMsBeforeAsync": 500, "toolSummary": "Run " + command})
	// Whoever ends it looks for its process, which is there before the turn goes on.
	wait := begin(a.ctx, command, u.env()...)
	go func() {
		out, code := wait()
		g.mu.Lock()
		defer g.mu.Unlock()
		u.ran(a.ctx, out, code)
		if a.ctx.Err() == nil && code >= 0 { // else somebody ended it
			g.ended = append(g.ended, command)
			g.wake()
		}
	}()
}

func (g *agy) edit(a *agent, file, text string, ask bool) {
	if !filepath.IsAbs(file) {
		file = filepath.Join(g.cwd, file)
	}
	u := g.use(a, "write_file", "edit", "File "+filepath.Base(file), obj{"Path": file, "Content": text})
	diff := obj{"type": "diff", "path": file, "newText": text}
	if b, err := os.ReadFile(file); err == nil { //nolint:gosec // it is told to
		diff["oldText"] = string(b)
	}
	if ask && !u.allow([]obj{diff}) {
		return
	}
	if _, _, err := change(file, text); err != nil {
		u.end("failed", err.Error(), nil)
		return
	}
	u.end("completed", "", obj{"rawOutput": obj{}, "content": []obj{diff}})
}

func (g *agy) read(a *agent, file string) {
	u := g.use(a, "read_file", "read", "File "+filepath.Base(file), obj{"Path": file})
	b, err := os.ReadFile(file) //nolint:gosec // it is told to
	if err != nil {
		u.end("failed", "no such file", nil)
		return
	}
	if kind := picture(b); kind != "" {
		u.end("completed", "Showing binary file of type "+kind, nil)
		return
	}
	u.end("completed", string(b), nil)
}

func (g *agy) web(a *agent, address string) {
	g.use(a, "read_url_content", "fetch", address, obj{"Url": address}).end("completed", "It says nothing.", nil)
}

func (g *agy) tool(a *agent, name, text string, ask bool) {
	u := g.use(a, "call_mcp_tool", "other", "Run "+name, obj{"ServerName": "fake", "ToolName": name, "Arguments": obj{"text": text}, "toolSummary": "Use " + name})
	if ask && !u.allow(nil) {
		return
	}
	u.end("completed", name+" had "+text, nil)
}

func (g *agy) call(a *agent, name string, arguments json.RawMessage) {
	of := "none"
	if g.server != nil {
		of = g.server.name
	}
	input := obj{}
	_ = json.Unmarshal(arguments, &input)
	input["toolSummary"] = "Use " + name
	full := "mcp_" + of + "_" + name
	u := g.use(a, full, "other", "Run "+full, input)
	if !u.allow(nil) {
		return
	}
	text, failed := g.server.call(a.ctx, name, arguments)
	if failed || a.ctx.Err() != nil {
		u.end("failed", text, nil)
		return
	}
	u.end("completed", text, nil)
}

func (g *agy) tools() string { return g.server.has() }

func (g *agy) plan(_ *agent, items []item) {
	entries := []obj{}
	for _, i := range items {
		state := map[string]string{"open": "pending", "doing": "in_progress", "done": "completed"}[i.state]
		entries = append(entries, obj{"content": i.text, "status": state, "priority": "medium"})
	}
	g.update("plan", obj{"entries": entries})
}

func (g *agy) subagent(a *agent, steps []string, _ bool) {
	u := g.use(a, "invoke_subagent", "other", "Run invoke_subagent", obj{"Role": "subagent", "TypeName": "self", "Prompt": strings.Join(steps, "\n")})
	ctx, end := context.WithCancel(a.ctx)
	sub := &agent{id: uuid(), tool: asString(u.call["toolCallId"]), ctx: ctx}
	g.mu.Lock()
	g.subs[sub.id] = end
	g.mu.Unlock()
	u.told("tool_call_update", "completed", nil)
	g.below.Go(func() {
		play(g, sub, steps, none)
		end()
	})
}

// compact is done without a word.
func (g *agy) compact(*agent) {}

// settings cannot say whether it is free: it asks, and is told yes.
func (g *agy) settings() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return "model " + g.model + ", effort " + g.effort + ", asks"
}

func (g *agy) instructions() string { return g.appended }

func (g *agy) heard() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.inputs
}
