package main

import (
	"cmp"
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

const claudeVersion = "2.1.357"

// claudeInput is something said to it.
type claudeInput struct{ id, text string }

// claude is `claude -p` with stream-json both ways.
type claude struct {
	session, appended string
	cwd               string
	server            *server

	mu            sync.Mutex
	inputs        []string // the ids of all the session had
	queue         []claudeInput
	compacts      []string // the inputs that are to make its context shorter
	taken         []string // those of the turn that runs
	running       bool
	stop          context.CancelFunc
	model, effort string
	mode          string
	allowed       []string
	waiting       map[string]chan json.RawMessage
	tasks         []*claudeTask
	ended         []string // what ended in the background, to begin a turn for
}

// claudeTask is something in the background.
type claudeTask struct {
	id, tool, kind, title string
	stop                  context.CancelFunc
	// agent says that it is a subagent, front that the turn waits for it.
	agent, front bool
}

type claudeSession struct {
	Inputs []string `json:"inputs"`
}

func claudeMain(args []string) {
	at := func(name string) string {
		if i := slices.Index(args, name); i >= 0 && i+1 < len(args) {
			return args[i+1]
		}
		return ""
	}
	how := standingOf("claude")
	switch {
	case slices.Contains(args, "--version"):
		fmt.Println(claudeVersion + " (Claude Code)")
		return
	case len(args) > 1 && args[0] == "auth" && args[1] == "status":
		switch {
		case how.SignedOut:
			fmt.Println(`{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}`)
			os.Exit(1)
		case how.Pays == "key":
			fmt.Println(`{"loggedIn":true,"authMethod":"api_key","apiProvider":"firstParty","apiKeySource":"ANTHROPIC_API_KEY"}`)
			return
		}
		fmt.Println(`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"someone@example.com","orgName":"Example","subscriptionType":"max"}`)
		return
	case len(args) == 2 && args[0] == "auth" && args[1] == "login":
		signInHere("claude")
		return
	case at("--input-format") != "stream-json" || at("--output-format") != "stream-json":
		fmt.Fprintln(os.Stderr, "fake claude: only --version, auth status, auth login and stream-json both ways")
		os.Exit(2)
	}
	c := &claude{session: uuid(), appended: at("--append-system-prompt"), effort: how.Effort, mode: "default", waiting: map[string]chan json.RawMessage{}}
	c.cwd, _ = os.Getwd()
	c.model = or(how.Model, "default")
	if id := at("--session-id"); id != "" {
		c.session = id
	}
	var flags struct {
		Permissions struct {
			Allow []string `json:"allow"`
		} `json:"permissions"`
	}
	_ = json.Unmarshal([]byte(at("--settings")), &flags)
	c.allowed = flags.Permissions.Allow
	var given struct {
		Servers map[string]serverConfig `json:"mcpServers"`
	}
	_ = json.Unmarshal([]byte(at("--mcp-config")), &given)
	if c.server = serve(given.Servers); c.server != nil && !given.Servers[c.server.name].Always {
		c.server = nil
	}
	if id := at("--resume"); id != "" {
		c.session = id
		var kept claudeSession
		if !load("claude-"+id, &kept) {
			why := "No conversation found with session ID: " + id
			fmt.Fprintln(os.Stderr, why)
			c.put(obj{"type": "result", "subtype": "error_during_execution", "is_error": true, "num_turns": 0, "errors": []string{why}, "startup_failure_reason": "resume_target_not_found"})
			os.Exit(1)
		}
		c.inputs = kept.Inputs
	}
	lines(c.line)
	// Its input has ended: it finishes what it was told, and what it left in
	// the background ends with it.
	for {
		c.mu.Lock()
		over := !c.running
		if over {
			for _, t := range c.tasks {
				t.stop()
			}
			time.Sleep(50 * time.Millisecond)
			return
		}
		c.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
}

func (c *claude) put(line obj) {
	line["session_id"], line["uuid"] = c.session, cmp.Or(asString(line["uuid"]), uuid())
	put(line)
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func (c *claude) system(subtype string, more obj) {
	line := obj{"type": "system", "subtype": subtype}
	for k, v := range more {
		line[k] = v
	}
	c.put(line)
}

// line handles one line of input.
func (c *claude) line(raw []byte) {
	var in struct {
		Type    string `json:"type"`
		UUID    string `json:"uuid"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		RequestID string          `json:"request_id"`
		Request   json.RawMessage `json:"request"`
		Response  struct {
			RequestID string          `json:"request_id"`
			Response  json.RawMessage `json:"response"`
		} `json:"response"`
	}
	_ = json.Unmarshal(raw, &in)
	switch in.Type {
	case "user":
		c.said(claudeInput{cmp.Or(in.UUID, uuid()), claudeText(in.Message.Content)})
	case "control_request":
		c.asked(in.RequestID, in.Request)
	case "control_response":
		c.mu.Lock()
		ch := c.waiting[in.Response.RequestID]
		delete(c.waiting, in.Response.RequestID)
		c.mu.Unlock()
		if ch != nil {
			ch <- in.Response.Response
		}
	}
}

// claudeText is the words of content, which is a string or blocks.
func claudeText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &blocks)
	for _, b := range blocks {
		s += b.Text
	}
	return s
}

func (c *claude) echo(in claudeInput) {
	c.put(obj{"type": "user", "uuid": in.id, "isReplay": true, "parent_tool_use_id": nil, "message": obj{"role": "user", "content": in.text}})
}

func (c *claude) lifecycle(id, state string) {
	c.put(obj{"type": "command_lifecycle", "command_uuid": id, "state": state})
}

func (c *claude) said(in claudeInput) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if slices.Contains(c.inputs, in.id) || slices.ContainsFunc(c.queue, func(q claudeInput) bool { return q.id == in.id }) {
		// One it has had is only echoed.
		c.echo(in)
		return
	}
	c.lifecycle(in.id, "queued")
	if in.text == "/compact" {
		c.compacts = append(c.compacts, in.id)
	} else {
		c.queue = append(c.queue, in)
	}
	c.next()
}

// shorten makes its context shorter. Its result does not say how that went.
func (c *claude) shorten(ctx context.Context, id string) {
	c.lifecycle(id, "started")
	c.system("status", obj{"status": "compacting"})
	why := shortens(ctx)
	if ctx.Err() != nil {
		why = "API Error: Request was aborted."
	}
	went := obj{"status": nil, "compact_result": "success"}
	if why != "" {
		went["compact_result"], went["compact_error"] = "failed", why
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.system("status", went)
	c.system("init", obj{"cwd": c.cwd, "model": c.model, "permissionMode": c.mode, "claude_code_version": claudeVersion})
	if why == "" {
		c.system("compact_boundary", obj{"compact_metadata": obj{"trigger": "manual", "pre_tokens": 1000}})
	} else {
		c.put(obj{"type": "assistant", "parent_tool_use_id": nil, "message": obj{"id": named("msg_"), "model": "<synthetic>", "role": "assistant", "content": []obj{{"type": "text", "text": "Error during compaction: " + why}}}})
	}
	c.echo(claudeInput{id, "/compact"})
	c.put(obj{"type": "result", "subtype": "success", "is_error": false, "num_turns": 0, "result": "", "user_message_uuids": []string{id}, "local_command": "compact"})
	c.lifecycle(id, "completed")
	c.running = false
	c.next()
}

// next begins a turn when there is something to do and none runs. mu is held.
func (c *claude) next() {
	if c.running || len(c.queue) == 0 && len(c.ended) == 0 && len(c.compacts) == 0 {
		return
	}
	c.running, c.taken = true, nil
	ctx, stop := context.WithCancel(context.Background())
	c.stop = stop
	if len(c.compacts) > 0 {
		id := c.compacts[0]
		c.compacts = c.compacts[1:]
		go c.shorten(ctx, id)
		return
	}
	alone := len(c.queue) == 0
	var steps []string
	if alone {
		for _, what := range c.ended {
			steps = append(steps, "say "+what+" ended")
		}
		c.ended = nil
	}
	c.system("init", obj{"cwd": c.cwd, "model": c.model, "permissionMode": c.mode, "claude_code_version": claudeVersion, "apiKeySource": "none", "tools": []string{"Bash"}})
	go c.turn(ctx, steps, alone)
}

// more takes in what was said meanwhile.
func (c *claude) more() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, in := range c.queue {
		c.lifecycle(in.id, "started")
		c.echo(in)
		c.inputs, c.taken = append(c.inputs, in.id), append(c.taken, in.id)
		out = append(out, instructionsIn(in.text)...)
	}
	if len(c.queue) > 0 {
		save("claude-"+c.session, claudeSession{c.inputs})
	}
	c.queue = nil
	return out
}

func (c *claude) turn(ctx context.Context, steps []string, alone bool) {
	a := &agent{ctx: ctx}
	first := c.more()
	failed := c.standing()
	if failed == nil {
		failed = play(c, a, append(steps, first...), c.more)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	end := obj{
		"type": "result", "subtype": "success", "is_error": false, "num_turns": 1 + len(c.taken), "result": a.report,
		"terminal_reason": "completed", "user_message_uuids": c.taken, "duration_ms": 1, "usage": obj{},
	}
	state := "completed"
	switch {
	case failed != nil:
		code, text := claudeFailure(failed, c.model)
		c.put(obj{
			"type": "assistant", "error": code, "is_api_error_message": true, "parent_tool_use_id": nil, "user_message_uuids": c.taken,
			"message": obj{"id": named("msg_"), "model": "<synthetic>", "role": "assistant", "content": []obj{{"type": "text", "text": text}}},
		})
		end["is_error"], end["result"], end["terminal_reason"] = true, text, "api_error"
	case ctx.Err() != nil:
		c.put(obj{"type": "user", "parent_tool_use_id": nil, "message": obj{"role": "user", "content": []obj{{"type": "text", "text": "[Request interrupted by user]"}}}})
		delete(end, "result")
		end["subtype"], end["is_error"], end["terminal_reason"], end["errors"] = "error_during_execution", true, "aborted_tools", []string{}
		state = "cancelled"
	}
	if alone {
		end["origin"] = obj{"kind": "task-notification"}
	}
	c.put(end)
	for _, id := range c.taken {
		c.lifecycle(id, state)
	}
	c.running = false
	c.next()
}

// standing is why no turn can come to anything now.
func (c *claude) standing() *failure {
	if standingOf("claude").SignedOut {
		return &failure{"signedout", ""}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.model != "default" && !slices.Contains(models, c.model) {
		return &failure{"model", ""}
	}
	return nil
}

func claudeFailure(f *failure, model string) (code, text string) {
	switch f.kind {
	case "limit":
		return "rate_limit", "You've hit your limit · resets 3am"
	case "signedout":
		return "authentication_failed", "Not logged in · Please run /login"
	case "model":
		return "model_not_found", "There's an issue with the selected model (" + model + "). It may not exist or you may not have access to it."
	case "busy":
		return "overloaded", "API Error: 529 Overloaded"
	}
	return "unknown", f.text
}

// asked answers a control request.
func (c *claude) asked(id string, raw json.RawMessage) {
	var r struct {
		Subtype  string  `json:"subtype"`
		Model    *string `json:"model"`
		Mode     string  `json:"mode"`
		Task     string  `json:"task_id"`
		Settings struct {
			Effort *string `json:"effortLevel"`
		} `json:"settings"`
	}
	_ = json.Unmarshal(raw, &r)
	how := standingOf("claude")
	answer, refused, code := obj{}, "", ""
	c.mu.Lock()
	defer c.mu.Unlock()
	switch r.Subtype {
	case "initialize":
		var all []obj
		for _, m := range append([]string{"default"}, models...) {
			all = append(all, obj{"value": m, "resolvedModel": cmp.Or(map[string]string{"default": models[0]}[m], m), "displayName": strings.ToUpper(m[:1]) + m[1:], "description": "", "supportsEffort": true, "supportedEffortLevels": []string{"low", "high"}})
		}
		account := obj{"email": "someone@example.com", "organization": "Example", "subscriptionType": "Claude Max"}
		if how.Pays != "" {
			account["apiKeySource"] = "ANTHROPIC_API_KEY"
		}
		answer = obj{"commands": []obj{}, "models": all, "account": account, "pid": os.Getpid(), "current_permission_mode": c.mode}
	case "get_settings":
		permissions := obj{}
		if how.NotFree {
			permissions["disableBypassPermissionsMode"] = "disable"
		}
		effective := obj{"permissions": permissions}
		if how.Model != "" {
			effective["model"] = how.Model
		}
		answer = obj{"effective": effective, "applied": obj{"model": cmp.Or(how.Model, models[0]), "effort": cmp.Or(how.Effort, "high")}}
	case "set_model":
		c.model = or(how.Model, "default")
		if r.Model != nil {
			c.model = *r.Model
		}
		answer = obj{"model": c.model}
	case "apply_flag_settings":
		c.effort = how.Effort
		if r.Settings.Effort != nil {
			c.effort = *r.Settings.Effort
		}
	case "set_permission_mode":
		if r.Mode == "bypassPermissions" && how.NotFree {
			refused, code = "Cannot set permission mode to bypassPermissions because it is disabled by settings or configuration", "bypass_disabled"
		} else {
			c.mode = r.Mode
			answer = obj{"mode": r.Mode}
		}
	case "interrupt":
		for asked, ch := range c.waiting {
			c.put(obj{"type": "control_cancel_request", "request_id": asked})
			delete(c.waiting, asked)
			close(ch)
		}
		if c.running {
			c.stop()
		}
		for _, t := range slices.Clone(c.tasks) {
			if t.agent {
				t.stop()
			}
		}
		answer = obj{"still_queued": []string{}}
	case "stop_task":
		i := slices.IndexFunc(c.tasks, func(t *claudeTask) bool { return t.id == r.Task })
		if i < 0 {
			refused = "No task found with ID: " + r.Task
		} else {
			c.tasks[i].stop()
		}
	case "get_usage":
		resets := how.quota("claude")
		window := func(i int) obj {
			return obj{"utilization": used[i], "resets_at": resets[i].Format("2006-01-02T15:04:05.000000-07:00")}
		}
		limit := func(kind string, percent float64, scope any) obj {
			return obj{"kind": kind, "group": "weekly", "percent": percent, "resets_at": window(1)["resets_at"], "scope": scope}
		}
		answer = obj{"subscription_type": "max", "member": "someone@example.com", "rate_limits": obj{
			"five_hour": window(0), "seven_day": window(1), "seven_day_opus": nil,
			"limits": []obj{limit("weekly_all", used[1], nil), limit("weekly_scoped", 40, obj{"model": obj{"id": nil, "display_name": "Fake Large"}, "surface": nil})},
		}}
		refused = how.Refuses
	case "get_context_usage":
		answer = obj{"totalTokens": length.Load(), "maxTokens": window, "autoCompactThreshold": limit, "isAutoCompactEnabled": true}
	default:
		refused = "Unsupported control request subtype: " + r.Subtype
	}
	if refused != "" {
		c.put(obj{"type": "control_response", "response": obj{"subtype": "error", "request_id": id, "error": refused, "error_code": code}})
		return
	}
	c.put(obj{"type": "control_response", "response": obj{"subtype": "success", "request_id": id, "response": answer}})
}

// block tells of one block of what an agent says.
func (c *claude) block(a *agent, block obj) {
	line := obj{
		"type": "assistant", "parent_tool_use_id": nil,
		"message": obj{"id": named("msg_"), "type": "message", "role": "assistant", "model": c.model, "content": []obj{block}, "usage": obj{"input_tokens": 0, "cache_read_input_tokens": length.Load(), "output_tokens": 9}},
	}
	if a.tool != "" {
		line["parent_tool_use_id"], line["agent_id"] = a.tool, a.id
	} else {
		c.mu.Lock()
		line["user_message_uuids"] = slices.Clone(c.taken)
		c.mu.Unlock()
	}
	c.put(line)
}

func (c *claude) use(a *agent, name string, input obj) string {
	id := named("toolu_")
	c.block(a, obj{"type": "tool_use", "id": id, "name": name, "input": input})
	return id
}

// gave tells of what a tool gave back; rich is its own answer, meta what more
// is known of one that did not run.
func (c *claude) gave(a *agent, id string, content any, failed bool, rich any, meta obj) {
	line := obj{
		"type": "user", "parent_tool_use_id": nil,
		"message": obj{"role": "user", "content": []obj{{"type": "tool_result", "tool_use_id": id, "content": content, "is_error": failed}}},
	}
	if a.tool != "" {
		line["parent_tool_use_id"], line["agent_id"] = a.tool, a.id
	} else {
		line["tool_use_result"] = rich
	}
	if meta != nil {
		meta["id"] = id
		line["tool_result_meta"] = []obj{meta}
	}
	c.put(line)
}

const claudeRefused = "The user doesn't want to proceed with this tool use. The tool use was rejected."

func (c *claude) stopped(a *agent, id string) {
	c.gave(a, id, claudeRefused, true, "User rejected tool use", obj{"non_execution_kind": "user-rejected", "call_ended": "stopped_during_run"})
}

var claudeEscape = strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`)

// allow says whether a tool may be used, and the reason if not. rule is what
// it suggests to allow for good.
func (c *claude) allow(a *agent, id, name string, input obj, rule string) (ok bool, reason string) {
	c.mu.Lock()
	written := name
	if rule != "" {
		written += "(" + claudeEscape.Replace(rule) + ")"
	}
	if c.mode == "bypassPermissions" || slices.Contains(c.allowed, written) {
		c.mu.Unlock()
		return true, ""
	}
	asked, ch := uuid(), make(chan json.RawMessage, 1)
	c.waiting[asked] = ch
	c.mu.Unlock()
	suggestions := []obj{{"type": "setMode", "mode": "acceptEdits", "destination": "session"}}
	if name != "Write" && name != "Edit" {
		r := obj{"toolName": name}
		if rule != "" {
			r["ruleContent"] = rule
		}
		suggestions = append([]obj{{"type": "addRules", "rules": []obj{r}, "behavior": "allow", "destination": "localSettings"}}, suggestions...)
	}
	request := obj{"subtype": "can_use_tool", "tool_name": name, "display_name": name, "input": input, "tool_use_id": id, "permission_suggestions": suggestions}
	if a.tool != "" {
		request["agent_id"] = a.id
	}
	put(obj{"type": "control_request", "request_id": asked, "request": request})
	var got struct {
		Behavior string `json:"behavior"`
		Message  string `json:"message"`
		Updated  []struct {
			Rules []struct {
				Tool    string `json:"toolName"`
				Content string `json:"ruleContent"`
			} `json:"rules"`
		} `json:"updatedPermissions"`
	}
	var raw json.RawMessage
	select {
	case raw = <-ch:
	case <-a.ctx.Done():
		c.mu.Lock()
		if c.waiting[asked] != nil {
			c.put(obj{"type": "control_cancel_request", "request_id": asked})
			delete(c.waiting, asked)
		}
		c.mu.Unlock()
	}
	if json.Unmarshal(raw, &got) != nil {
		return false, ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, u := range got.Updated {
		for _, r := range u.Rules {
			if r.Content != "" {
				r.Tool += "(" + claudeEscape.Replace(r.Content) + ")"
			}
			c.allowed = append(c.allowed, r.Tool)
		}
	}
	return got.Behavior == "allow", got.Message
}

// denied tells that a tool was not used.
func (c *claude) denied(a *agent, id, reason string) {
	if a.ctx.Err() != nil || reason == "" {
		c.stopped(a, id)
		return
	}
	c.gave(a, id, reason, true, "Error: "+reason, obj{"non_execution_kind": "permission-rule"})
	c.block(a, obj{"type": "text", "text": "refused: " + reason})
}

func (c *claude) say(a *agent, text string) {
	a.report = text
	c.block(a, obj{"type": "text", "text": text})
}

func (c *claude) think(a *agent, text string) {
	c.block(a, obj{"type": "thinking", "thinking": text, "signature": "c2lnbmVk"})
}

// claudeMost is how much of an output it passes on: the rest is in a file.
const claudeMost = 30000

// claudeSlow is how long a command runs before it is told of as a task.
const claudeSlow = 300 * time.Millisecond

// shell runs a command, and has what it prints in the file of its task meanwhile.
func (c *claude) shell(ctx context.Context, task, command string) (out string, code int, file string) {
	file = filepath.Join(os.TempDir(), "claude-"+strconv.Itoa(os.Getuid()), strings.ReplaceAll(c.cwd, "/", "-"), c.session, "tasks", task+".output")
	_ = os.MkdirAll(filepath.Dir(file), 0o700)
	f, err := os.Create(file) //nolint:gosec // it is its own
	if err != nil {
		out, code = shell(ctx, command)
		return out, code, ""
	}
	defer func() { _ = f.Close() }()
	out, code = beginTo(ctx, f, command)()
	return out, code, file
}

func (c *claude) command(a *agent, command string, ask bool) {
	input := obj{"command": command, "description": "Run " + command}
	id := c.use(a, "Bash", input)
	if ask {
		if ok, reason := c.allow(a, id, "Bash", input, command); !ok {
			c.denied(a, id, reason)
			return
		}
	}
	task := named("b")
	slow := time.AfterFunc(claudeSlow, func() {
		c.system("task_started", obj{"task_id": task, "tool_use_id": id, "description": command, "is_backgrounded": false, "task_type": "local_bash"})
	})
	out, code, printed := c.shell(a.ctx, task, command)
	slow.Stop()
	_ = os.Remove(printed)
	out = strings.TrimSuffix(out, "\n")
	switch {
	case a.ctx.Err() != nil:
		c.stopped(a, id)
	case code != 0:
		text := fmt.Sprintf("Exit code %d\n%s", code, out)
		c.gave(a, id, text, true, "Error: "+text, nil)
	case len(out) > claudeMost:
		file := keepAt("outputs", id+".txt")
		_ = os.MkdirAll(filepath.Dir(file), 0o700)
		_ = os.WriteFile(file, []byte(out), 0o600)
		c.gave(a, id, "<persisted-output>\nOutput too large. Full output saved to: "+file+"\n\nPreview:\n"+out[:2000], false, obj{"stdout": out[:claudeMost], "stderr": "", "interrupted": false, "persistedOutputPath": file, "persistedOutputSize": len(out)}, nil)
	default:
		c.gave(a, id, out, false, obj{"stdout": out, "stderr": "", "interrupted": false}, nil)
	}
}

// begin puts something in the background.
func (c *claude) begin(t *claudeTask) context.Context {
	ctx, stop := context.WithCancel(context.Background())
	t.stop = stop
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tasks = append(c.tasks, t)
	if !t.front {
		c.listed()
	}
	return ctx
}

// listed tells of all in the background. mu is held.
func (c *claude) listed() {
	all := []obj{}
	for _, t := range c.tasks {
		if !t.front {
			all = append(all, obj{"task_id": t.id, "task_type": t.kind, "description": t.title})
		}
	}
	c.system("background_tasks_changed", obj{"tasks": all})
}

// end tells of the end of something in the background. When nobody stopped it,
// the model hears of it: in the turn that runs, or in one of its own.
func (c *claude) end(t *claudeTask, status, summary string, more obj) {
	c.mu.Lock()
	defer c.mu.Unlock()
	line := obj{"task_id": t.id, "tool_use_id": t.tool, "status": status, "summary": summary, "output_file": ""}
	for k, v := range more {
		line[k] = v
	}
	c.system("task_notification", line)
	c.tasks = slices.DeleteFunc(c.tasks, func(o *claudeTask) bool { return o == t })
	c.listed()
	if status != "stopped" {
		if !c.running {
			c.ended = append(c.ended, t.title)
		}
		c.next()
	}
}

func (c *claude) background(a *agent, command string) {
	t := &claudeTask{id: named("b"), kind: "local_bash", title: command}
	t.tool = c.use(a, "Bash", obj{"command": command, "description": "Run " + command, "run_in_background": true})
	ctx := c.begin(t)
	c.system("task_started", obj{"task_id": t.id, "tool_use_id": t.tool, "description": command, "is_backgrounded": true, "task_type": t.kind})
	c.gave(a, t.tool, "Command running in background with ID: "+t.id+".", false, obj{"stdout": "", "stderr": "", "interrupted": false, "backgroundTaskId": t.id}, nil)
	go func() {
		_, code, file := c.shell(ctx, t.id, command)
		where := obj{"output_file": file}
		switch {
		case ctx.Err() != nil:
			c.end(t, "stopped", command, where)
		case code != 0:
			c.end(t, "failed", fmt.Sprintf("Background command %q failed with exit code %d", command, code), where)
		default:
			c.end(t, "completed", fmt.Sprintf("Background command %q completed (exit code 0)", command), where)
		}
	}()
}

func (c *claude) edit(a *agent, file, text string, ask bool) {
	if !filepath.IsAbs(file) {
		file = filepath.Join(c.cwd, file)
	}
	input := obj{"file_path": file, "content": text}
	id := c.use(a, "Write", input)
	if ask {
		if ok, reason := c.allow(a, id, "Write", input, ""); !ok {
			c.denied(a, id, reason)
			return
		}
	}
	old, existed, err := change(file, text)
	if err != nil {
		c.gave(a, id, err.Error(), true, "Error: "+err.Error(), nil)
		return
	}
	if !existed {
		c.gave(a, id, "File created successfully at: "+file, false, obj{"type": "create", "filePath": file, "content": text, "structuredPatch": []obj{}, "originalFile": nil}, nil)
		return
	}
	gone, added := marked("-", old), marked("+", text)
	hunk := obj{"oldStart": 1, "oldLines": len(gone), "newStart": 1, "newLines": len(added), "lines": append(gone, added...)}
	c.gave(a, id, "The file "+file+" has been updated successfully.", false, obj{"type": "update", "filePath": file, "content": text, "structuredPatch": []obj{hunk}, "originalFile": old}, nil)
}

func (c *claude) read(a *agent, file string) {
	id := c.use(a, "Read", obj{"file_path": file})
	b, err := os.ReadFile(file) //nolint:gosec // it is told to
	if err != nil {
		c.gave(a, id, "File does not exist.", true, "Error: File does not exist.", nil)
		return
	}
	if kind := picture(b); kind != "" {
		c.gave(a, id, []obj{{"type": "image", "source": obj{"type": "base64", "data": b, "media_type": kind}}}, false, obj{"type": "image", "file": obj{"base64": b, "type": kind}}, nil)
		return
	}
	c.gave(a, id, string(b), false, obj{"type": "text", "file": obj{"filePath": file, "content": string(b)}}, nil)
}

func (c *claude) web(a *agent, address string) {
	id := c.use(a, "WebFetch", obj{"url": address, "prompt": "What does it say?"})
	c.gave(a, id, "It says nothing.", false, obj{"url": address, "code": 200, "result": "It says nothing."}, nil)
}

func (c *claude) tool(a *agent, name, text string, ask bool) {
	input := obj{"text": text}
	id := c.use(a, "mcp__fake__"+name, input)
	if ask {
		if ok, reason := c.allow(a, id, "mcp__fake__"+name, input, ""); !ok {
			c.denied(a, id, reason)
			return
		}
	}
	c.gave(a, id, name+" had "+text, false, nil, nil)
}

func (c *claude) call(a *agent, name string, arguments json.RawMessage) {
	of := "none"
	if c.server != nil {
		of = c.server.name
	}
	full := "mcp__" + of + "__" + name
	input := obj{}
	_ = json.Unmarshal(arguments, &input)
	id := c.use(a, full, input)
	if ok, reason := c.allow(a, id, full, input, ""); !ok {
		c.denied(a, id, reason)
		return
	}
	text, failed := c.server.call(a.ctx, name, arguments)
	if a.ctx.Err() != nil {
		c.stopped(a, id)
		return
	}
	c.gave(a, id, text, failed, nil, nil)
}

func (c *claude) tools() string { return c.server.has() }

func (c *claude) plan(a *agent, items []item) {
	todos := []obj{}
	for _, i := range items {
		state := map[string]string{"open": "pending", "doing": "in_progress", "done": "completed"}[i.state]
		todos = append(todos, obj{"content": i.text, "status": state, "activeForm": i.text})
	}
	id := c.use(a, "TodoWrite", obj{"todos": todos})
	c.gave(a, id, "Todos have been modified successfully.", false, obj{"newTodos": todos}, nil)
}

func (c *claude) subagent(a *agent, steps []string, background bool) {
	t := &claudeTask{id: named("a"), kind: "local_agent", title: "subagent", agent: true, front: !background}
	prompt := strings.Join(steps, "\n")
	t.tool = c.use(a, "Agent", obj{"description": t.title, "prompt": prompt, "subagent_type": "general-purpose", "run_in_background": background})
	sub := &agent{id: t.id, tool: t.tool, ctx: c.begin(t)}
	c.system("task_started", obj{"task_id": t.id, "tool_use_id": t.tool, "description": t.title, "is_backgrounded": background, "task_type": t.kind, "prompt": prompt})
	if background {
		c.gave(a, t.tool, "Async agent launched successfully.", false, obj{"isAsync": true, "status": "async_launched", "agentId": t.id}, nil)
		go func() {
			play(c, sub, steps, none)
			if sub.ctx.Err() != nil {
				c.end(t, "stopped", t.title, nil)
				return
			}
			c.end(t, "completed", sub.report, nil)
		}()
		return
	}
	defer context.AfterFunc(a.ctx, t.stop)()
	play(c, sub, steps, none)
	c.mu.Lock()
	c.tasks = slices.DeleteFunc(c.tasks, func(o *claudeTask) bool { return o == t })
	c.mu.Unlock()
	status := "completed"
	if sub.ctx.Err() != nil {
		status = "stopped"
	}
	c.system("task_notification", obj{"task_id": t.id, "tool_use_id": t.tool, "status": status, "summary": or(sub.report, t.title)})
	if status == "stopped" {
		c.gave(a, t.tool, "[Request interrupted by user for tool use]", true, "Error: [Request interrupted by user for tool use]", obj{"non_execution_kind": "interrupted"})
		return
	}
	c.gave(a, t.tool, sub.report, false, obj{"status": "completed", "agentId": t.id, "content": []obj{{"type": "text", "text": sub.report}}}, nil)
}

func (c *claude) compact(*agent) {
	c.system("compact_boundary", obj{"compact_metadata": obj{"trigger": "auto", "pre_tokens": 1000}})
}

func (c *claude) settings() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	free := "asks"
	if c.mode == "bypassPermissions" {
		free = "free"
	}
	return "model " + c.model + ", effort " + or(c.effort, "default") + ", " + free
}

func (c *claude) instructions() string { return c.appended }

func (c *claude) heard() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.inputs)
}
