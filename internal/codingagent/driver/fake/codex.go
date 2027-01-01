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

const codexVersion = "0.179.0"

// codexMain is `codex app-server`, JSON-RPC over its input and output.
func codexMain(args []string) {
	switch {
	case slices.Contains(args, "--version"):
		fmt.Println("codex-cli " + codexVersion)
	case len(args) == 0 || args[0] != "app-server":
		fmt.Fprintln(os.Stderr, "fake codex: only --version and app-server")
		os.Exit(2)
	default:
		s := &codexServer{threads: map[string]*codexThread{}, waiting: map[int]chan json.RawMessage{}, commands: map[string]*codexCommand{}, process: 40000}
		s.cwd, _ = os.Getwd()
		lines(s.line)
		s.end()
	}
}

// end ends what runs, as the server does when its input ends.
func (s *codexServer) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.commands {
		c.stop()
	}
	time.Sleep(50 * time.Millisecond)
}

type codexServer struct {
	cwd string

	mu      sync.Mutex
	opted   []string // the notifications it does not send
	threads map[string]*codexThread
	// waiting are the requests that wait for an answer.
	asked    int
	waiting  map[int]chan json.RawMessage
	commands map[string]*codexCommand // those that run, by their process
	process  int
}

// codexCommand is a command that runs.
type codexCommand struct {
	thread, item string
	stop         context.CancelFunc
}

// codexThread is one that is loaded, or as it is kept in a file.
type codexThread struct {
	s *codexServer

	ID    string       `json:"id"`
	Turns []*codexTurn `json:"turns"`
	// Settings are those of the last turn, which hold until others are given.
	Model    string          `json:"model"`
	Effort   string          `json:"effort"`
	Approval json.RawMessage `json:"approval"`
	Sandbox  json.RawMessage `json:"sandbox"`

	parent    *codexThread
	cwd       string
	developer string
	ephemeral bool
	server    *server
	queue     []codexInput
	turn      *codexTurn // the one that runs
	stop      context.CancelFunc
}

type codexInput struct{ id, text string }

// codexTurn is a turn as it is kept.
type codexTurn struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Items  []obj  `json:"items"`
}

var (
	codexAsks    = json.RawMessage(`"on-request"`)
	codexSandbox = json.RawMessage(`{"type":"workspaceWrite","writableRoots":[],"networkAccess":false,"excludeTmpdirEnvVar":false,"excludeSlashTmp":false}`)
)

func (s *codexServer) notify(method string, params obj) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Contains(s.opted, method) {
		put(obj{"method": method, "params": params, "emittedAtMs": time.Now().UnixMilli()})
	}
}

func (s *codexServer) line(raw []byte) {
	var in struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
	}
	_ = json.Unmarshal(raw, &in)
	if in.Method == "" {
		id, _ := strconv.Atoi(string(in.ID))
		s.mu.Lock()
		ch := s.waiting[id]
		delete(s.waiting, id)
		s.mu.Unlock()
		if ch != nil {
			ch <- in.Result
		}
		return
	}
	if len(in.ID) == 0 {
		return
	}
	result, after, err := s.call(in.Method, in.Params)
	if err != nil {
		put(obj{"id": in.ID, "error": obj{"code": -32600, "message": err.Error()}})
		return
	}
	put(obj{"id": in.ID, "result": result})
	if after != nil {
		after()
	}
}

type codexParams struct {
	Capabilities struct {
		Opted []string `json:"optOutNotificationMethods"`
	} `json:"capabilities"`
	Type      string          `json:"type"`
	Thread    string          `json:"threadId"`
	Turn      string          `json:"turnId"`
	Expected  string          `json:"expectedTurnId"`
	Process   string          `json:"processId"`
	Cwd       string          `json:"cwd"`
	Ephemeral bool            `json:"ephemeral"`
	Developer string          `json:"developerInstructions"`
	InputID   string          `json:"clientUserMessageId"`
	Model     string          `json:"model"`
	Effort    string          `json:"effort"`
	Approval  json.RawMessage `json:"approvalPolicy"`
	Sandbox   json.RawMessage `json:"sandboxPolicy"`
	Exclude   bool            `json:"excludeTurns"`
	Config    struct {
		Servers map[string]serverConfig `json:"mcp_servers"`
	} `json:"config"`
	Page *struct {
		Limit int `json:"limit"`
	} `json:"initialTurnsPage"`
	Input []struct {
		Type string `json:"type"`
		Text string `json:"text"`
		Path string `json:"path"`
	} `json:"input"`
}

// call answers a request; what it returns besides is done after the answer.
func (s *codexServer) call(method string, raw json.RawMessage) (any, func(), error) {
	var p codexParams
	_ = json.Unmarshal(raw, &p)
	how := standingOf("codex")
	switch method {
	case "initialize":
		s.mu.Lock()
		s.opted = p.Capabilities.Opted
		s.mu.Unlock()
		return obj{"userAgent": "fake/" + codexVersion, "codexHome": keepAt(), "platformFamily": "unix", "platformOs": "linux"}, nil, nil
	case "account/read":
		switch {
		case how.SignedOut:
			return obj{"account": nil, "requiresOpenaiAuth": true}, nil, nil
		case how.Pays == "key":
			return obj{"account": obj{"type": "apiKey"}, "requiresOpenaiAuth": true}, nil, nil
		}
		return obj{"account": obj{"type": "chatgpt", "email": "someone@example.com", "planType": "pro", "workspaceName": "Example"}, "requiresOpenaiAuth": true}, nil, nil
	case "account/login/start":
		if p.Type != "chatgptDeviceCode" {
			return nil, nil, fmt.Errorf("fake codex: no login of type %q", p.Type)
		}
		id := uuid()
		return obj{"type": p.Type, "loginId": id, "verificationUrl": "https://vendor.example/device", "userCode": "FAKE-CODE1"}, func() {
			go func() {
				entered := codeEntered()
				if entered {
					signIn("codex")
				}
				done := obj{"loginId": id, "success": entered, "error": nil}
				if !entered {
					done["error"] = "device auth timed out after 15 minutes"
				}
				s.notify("account/login/completed", done)
			}()
		}, nil
	case "account/rateLimits/read":
		resets := how.quota("codex")
		if how.Refuses != "" {
			return nil, nil, fmt.Errorf("failed to fetch codex rate limits: %s", how.Refuses)
		}
		window := func(i, minutes int) obj {
			return obj{"usedPercent": used[i], "windowDurationMins": minutes, "resetsAt": resets[i].Unix()}
		}
		return obj{"accountId": "someone", "rateLimits": obj{"limitId": "codex", "planType": "pro", "primary": window(0, 5*60), "secondary": window(1, 7*24*60)}}, nil, nil
	case "config/read":
		config := obj{"model": nil, "model_reasoning_effort": nil, "approval_policy": nil, "sandbox_mode": nil, "model_auto_compact_token_limit": limit}
		if how.Model != "" {
			config["model"] = how.Model
		}
		if how.Effort != "" {
			config["model_reasoning_effort"] = how.Effort
		}
		return obj{"config": config, "origins": obj{}}, nil, nil
	case "model/list":
		data := []obj{}
		for i, m := range models {
			data = append(data, obj{
				"id": m, "model": m, "displayName": strings.ToUpper(m[:1]) + m[1:], "hidden": false, "isDefault": i == 0, "defaultReasoningEffort": "low",
				"supportedReasoningEfforts": []obj{{"reasoningEffort": "low", "description": ""}, {"reasoningEffort": "high", "description": ""}},
			})
		}
		return obj{"data": data, "nextCursor": nil}, nil, nil
	case "thread/start":
		t := &codexThread{s: s, ID: uuid(), Model: or(how.Model, models[0]), Effort: or(how.Effort, "low"), Approval: codexAsks, Sandbox: codexSandbox, cwd: or(p.Cwd, s.cwd), developer: p.Developer, ephemeral: p.Ephemeral, server: codexServe(p)}
		s.add(t)
		return t.answer(false), func() { s.notify("thread/started", obj{"thread": t.shown(false)}) }, nil
	case "thread/resume":
		t := &codexThread{s: s}
		if !load("codex-"+p.Thread, t) {
			return nil, nil, fmt.Errorf("no rollout found for thread id %s", p.Thread)
		}
		for _, turn := range t.Turns {
			if turn.Status == "inProgress" {
				turn.Status = "interrupted"
			}
		}
		t.cwd, t.developer, t.server = or(p.Cwd, s.cwd), p.Developer, codexServe(p)
		s.add(t)
		answer := t.answer(!p.Exclude)
		if p.Page != nil {
			page := []obj{}
			for _, turn := range slices.Backward(t.Turns) {
				one := turn.shown()
				one["items"], one["itemsView"] = turn.Items, "full"
				page = append(page, one)
			}
			answer["initialTurnsPage"] = obj{"data": page[:min(len(page), p.Page.Limit)], "nextCursor": nil}
		}
		return answer, nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.threads[p.Thread]
	if t == nil {
		return nil, nil, fmt.Errorf("thread not found: %s", p.Thread)
	}
	in := codexInput{id: p.InputID}
	for _, part := range p.Input {
		in.text += part.Text
		if part.Type == "localImage" {
			// Codex gives the model what is in the file, and fails without it.
			b, err := os.ReadFile(part.Path) //nolint:gosec // as it does
			if err != nil {
				return nil, nil, err
			}
			in.text += fmt.Sprintf("\n(sees a picture of %d bytes)", len(b))
		}
	}
	switch method {
	case "turn/start":
		t.Model, t.Effort = or(p.Model, t.Model), or(p.Effort, t.Effort)
		if len(p.Approval) > 0 {
			t.Approval = p.Approval
		}
		if len(p.Sandbox) > 0 {
			t.Sandbox = p.Sandbox
		}
		t.queue = append(t.queue, in)
		if t.turn != nil {
			return obj{"turn": t.turn.shown()}, nil, nil
		}
		ctx := t.begin()
		turn := t.turn
		return obj{"turn": turn.shown()}, func() { go t.work(ctx, turn, nil) }, nil
	case "thread/compact/start":
		if t.turn != nil {
			t.stop() // it is lost, and nothing is to come of that here
		}
		ctx := t.begin()
		turn := t.turn
		return obj{}, func() { go t.shorten(ctx, turn) }, nil
	case "turn/steer":
		switch {
		case t.turn == nil:
			return nil, nil, fmt.Errorf("no active turn to steer")
		case t.turn.ID != p.Expected:
			return nil, nil, fmt.Errorf("expected active turn id `%s` but found `%s`", p.Expected, t.turn.ID)
		}
		t.queue = append(t.queue, in)
		return obj{"turnId": t.turn.ID}, nil, nil
	case "turn/interrupt":
		if t.turn == nil || t.turn.ID != p.Turn {
			return nil, nil, fmt.Errorf("no active turn to interrupt")
		}
		t.stop()
		return obj{}, nil, nil
	case "thread/backgroundTerminals/list":
		data := []obj{}
		for process, c := range s.commands {
			if c.thread == t.ID {
				data = append(data, obj{"itemId": c.item, "processId": process})
			}
		}
		return obj{"data": data, "nextCursor": nil}, nil, nil
	case "thread/backgroundTerminals/terminate":
		c := s.commands[p.Process]
		if c == nil || c.thread != t.ID {
			return obj{"terminated": false}, nil, nil
		}
		return obj{"terminated": true}, c.stop, nil
	}
	return nil, nil, fmt.Errorf("unknown method %s", method)
}

func (s *codexServer) add(t *codexThread) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.threads[t.ID] = t
}

func (t *codexTurn) shown() obj {
	return obj{"id": t.ID, "items": []obj{}, "itemsView": "notLoaded", "status": t.Status, "error": nil}
}

func (t *codexThread) shown(turns bool) obj {
	all := []obj{}
	if turns {
		for _, turn := range t.Turns {
			one := turn.shown()
			one["items"], one["itemsView"] = turn.Items, "full"
			all = append(all, one)
		}
	}
	return obj{"id": t.ID, "ephemeral": t.ephemeral, "cwd": t.cwd, "cliVersion": codexVersion, "status": obj{"type": "idle"}, "turns": all}
}

func (t *codexThread) answer(turns bool) obj {
	return obj{"thread": t.shown(turns), "model": t.Model, "reasoningEffort": t.Effort, "cwd": t.cwd, "approvalPolicy": t.Approval, "approvalsReviewer": "user", "sandbox": t.Sandbox}
}

// save writes it down. s.mu is held.
func (t *codexThread) save() {
	if !t.ephemeral && t.parent == nil {
		save("codex-"+t.ID, t)
	}
}

// begin makes a turn the one that runs. s.mu is held.
func (t *codexThread) begin() context.Context {
	ctx, stop := context.WithCancel(context.Background())
	t.turn, t.stop = &codexTurn{ID: uuid(), Status: "inProgress", Items: []obj{}}, stop
	t.Turns = append(t.Turns, t.turn)
	return ctx
}

func (t *codexThread) work(ctx context.Context, turn *codexTurn, steps []string) *agent {
	s, a := t.s, &agent{id: t.ID, ctx: ctx, turn: turn.ID}
	s.notify("turn/started", obj{"threadId": t.ID, "turn": turn.shown()})
	failed := t.standing()
	if failed != nil {
		t.more()
	} else {
		failed = play(t, a, steps, t.more)
	}
	s.mu.Lock()
	turn.Status = "completed"
	var why any
	switch {
	case failed != nil:
		turn.Status, why = "failed", codexFailure(failed, t.Model)
	case ctx.Err() != nil:
		turn.Status = "interrupted"
	}
	t.turn, t.queue = nil, nil
	t.save()
	s.mu.Unlock()
	if failed != nil {
		s.notify("error", obj{"error": why, "willRetry": false, "threadId": t.ID, "turnId": turn.ID})
	}
	end := turn.shown()
	end["error"] = why
	s.notify("turn/completed", obj{"threadId": t.ID, "turn": end})
	return a
}

// shorten makes its context shorter, which looks like a turn.
func (t *codexThread) shorten(ctx context.Context, turn *codexTurn) {
	s := t.s
	s.notify("turn/started", obj{"threadId": t.ID, "turn": turn.shown()})
	item := obj{"type": "contextCompaction", "id": uuid()}
	t.item("started", turn.ID, item, nil)
	var problem any
	status := "completed"
	why := shortens(ctx)
	switch {
	case ctx.Err() != nil:
		status = "interrupted"
	case why != "":
		status, problem = "failed", codexFailure(&failure{"", why}, t.Model)
	default:
		t.uses(turn.ID, 0)
		t.item("completed", turn.ID, item, nil)
	}
	s.mu.Lock()
	turn.Status, t.turn = status, nil
	t.save()
	s.mu.Unlock()
	end := turn.shown()
	end["error"] = problem
	s.notify("turn/completed", obj{"threadId": t.ID, "turn": end})
}

// standing is why no turn can come to anything now.
func (t *codexThread) standing() *failure {
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	if standingOf("codex").SignedOut {
		return &failure{"signedout", ""}
	}
	if !slices.Contains(models, t.Model) {
		return &failure{"model", ""}
	}
	return nil
}

func codexFailure(f *failure, model string) obj {
	code, text := "other", f.text
	switch f.kind {
	case "limit":
		code, text = "usageLimitExceeded", "You've hit your usage limit. Try again later."
	case "signedout":
		code, text = "unauthorized", "unexpected status 401 Unauthorized"
	case "model":
		code, text = "modelNotFound", "The model `"+model+"` does not exist or you do not have access to it."
	case "busy":
		code, text = "serverOverloaded", "Selected model is at capacity. Please try a different model."
	}
	return obj{"message": text, "codexErrorInfo": code, "additionalDetails": nil}
}

// more takes in what was said meanwhile.
func (t *codexThread) more() []string {
	t.s.mu.Lock()
	queue := t.queue
	t.queue = nil
	turn := t.turn
	t.s.mu.Unlock()
	var out []string
	for _, in := range queue {
		var client any
		if in.id != "" {
			client = in.id
		}
		item := obj{"type": "userMessage", "id": uuid(), "clientId": client, "content": []obj{{"type": "text", "text": in.text, "text_elements": []obj{}}}}
		t.s.mu.Lock()
		turn.Items = append(turn.Items, item)
		t.save()
		t.s.mu.Unlock()
		t.item("started", turn.ID, item, nil)
		t.item("completed", turn.ID, item, nil)
		out = append(out, instructionsIn(in.text)...)
	}
	return out
}

// item tells of a step, with more fields than it had.
func (t *codexThread) item(what, turn string, item, more obj) {
	all := obj{}
	for _, fields := range []obj{item, more} {
		for k, v := range fields {
			all[k] = v
		}
	}
	t.s.notify("item/"+what, obj{"threadId": t.ID, "turnId": turn, "item": all})
}

// returned tells that all calls of the model's have returned.
func (t *codexThread) returned(turn string) {
	t.uses(turn, length.Load())
}

// uses tells how long its context is. Its guess of what is left has no input.
func (t *codexThread) uses(turn string, input int64) {
	last := obj{"inputTokens": input, "totalTokens": length.Load()}
	t.s.notify("thread/tokenUsage/updated", obj{"threadId": t.ID, "turnId": turn, "tokenUsage": obj{"total": obj{"totalTokens": 2000000}, "last": last, "modelContextWindow": window}})
}

// ask asks for an approval, and waits for the answer.
func (t *codexThread) ask(a *agent, method string, params obj) bool {
	s := t.s
	s.mu.Lock()
	if string(t.Approval) == `"never"` {
		s.mu.Unlock()
		return true
	}
	id, ch := s.asked, make(chan json.RawMessage, 1)
	s.asked++
	s.waiting[id] = ch
	s.mu.Unlock()
	params["threadId"], params["turnId"] = t.ID, a.turn
	put(obj{"id": id, "method": method, "params": params})
	var got struct{ Decision, Action string }
	select {
	case raw := <-ch:
		_ = json.Unmarshal(raw, &got)
	case <-a.ctx.Done():
		s.mu.Lock()
		delete(s.waiting, id)
		s.mu.Unlock()
	}
	s.notify("serverRequest/resolved", obj{"threadId": t.ID, "requestId": id})
	return cmp.Or(got.Decision, got.Action) == "accept"
}

func (t *codexThread) refused(a *agent) {
	if a.ctx.Err() == nil {
		t.say(a, "refused")
	}
}

func (t *codexThread) say(a *agent, text string) {
	a.report = text
	item := obj{"type": "agentMessage", "id": named("msg_"), "text": "", "phase": "commentary"}
	if a.last {
		item["phase"] = "final_answer"
	}
	t.item("started", a.turn, item, nil)
	t.s.notify("item/agentMessage/delta", obj{"threadId": t.ID, "turnId": a.turn, "itemId": item["id"], "delta": text})
	t.item("completed", a.turn, item, obj{"text": text})
	if n := length.Load(); n > 0 {
		t.uses(a.turn, n)
	}
}

func (t *codexThread) think(a *agent, text string) {
	item := obj{"type": "reasoning", "id": named("rs_"), "summary": []string{}, "content": []string{}}
	t.item("started", a.turn, item, nil)
	t.s.notify("item/reasoning/summaryPartAdded", obj{"threadId": t.ID, "turnId": a.turn, "itemId": item["id"], "summaryIndex": 0})
	t.s.notify("item/reasoning/summaryTextDelta", obj{"threadId": t.ID, "turnId": a.turn, "itemId": item["id"], "summaryIndex": 0, "delta": text})
	t.item("completed", a.turn, item, obj{"summary": []string{text}})
}

// start begins a command, if it may.
func (t *codexThread) start(a *agent, command string, ask bool) (item obj, over chan struct{}) {
	shown := "/bin/bash -lc '" + strings.ReplaceAll(command, "'", `'\''`) + "'"
	actions := []obj{{"type": "unknown", "command": command}}
	item = obj{
		"type": "commandExecution", "id": "exec-" + uuid(), "command": shown, "cwd": t.cwd, "processId": nil, "source": "agent",
		"status": "inProgress", "commandActions": actions, "aggregatedOutput": nil, "exitCode": nil,
	}
	// With nobody to ask it tells of the command once that runs.
	if ask {
		t.item("started", a.turn, item, nil)
		if !t.ask(a, "item/commandExecution/requestApproval", obj{
			"kind": "command", "environmentId": "local", "itemId": item["id"], "command": shown, "cwd": t.cwd, "commandActions": actions,
			"availableDecisions": []string{"accept", "cancel"},
		}) {
			t.item("completed", a.turn, item, obj{"status": "declined"})
			return item, nil
		}
	}
	ctx, stop := context.WithCancel(context.Background()) //nolint:gosec // whoever stops the command calls it
	t.s.mu.Lock()
	t.s.process++
	process := strconv.Itoa(t.s.process)
	t.s.commands[process] = &codexCommand{t.ID, asString(item["id"]), stop}
	t.s.mu.Unlock()
	if !ask {
		item["processId"], item["source"] = process, "unifiedExecStartup"
		t.item("started", a.turn, item, nil)
	}
	over = make(chan struct{})
	go func() {
		out, code := shell(ctx, command)
		t.s.mu.Lock()
		delete(t.s.commands, process)
		t.s.mu.Unlock()
		status := "completed"
		if code != 0 {
			status = "failed"
		}
		t.item("completed", a.turn, item, obj{"processId": process, "source": "unifiedExecStartup", "status": status, "aggregatedOutput": out, "exitCode": code})
		close(over)
	}()
	return item, over
}

// command waits for the end of the command, or of the turn: that alone does
// not end the command.
func (t *codexThread) command(a *agent, command string, ask bool) {
	_, over := t.start(a, command, ask)
	if over == nil {
		t.refused(a)
	} else {
		select {
		case <-over:
		case <-a.ctx.Done():
			return
		}
	}
	t.returned(a.turn)
}

func (t *codexThread) background(a *agent, command string) {
	t.start(a, command, false)
	t.returned(a.turn)
}

func (t *codexThread) edit(a *agent, file, text string, ask bool) {
	if !filepath.IsAbs(file) {
		file = filepath.Join(t.cwd, file)
	}
	b, err := os.ReadFile(file) //nolint:gosec // it is told to
	change1 := obj{"path": file, "kind": obj{"type": "add"}, "diff": text}
	if err == nil {
		gone, added := marked("-", string(b)), marked("+", text)
		change1["kind"] = obj{"type": "update", "move_path": nil}
		change1["diff"] = fmt.Sprintf("@@ -1,%d +1,%d @@\n%s\n", len(gone), len(added), strings.Join(append(gone, added...), "\n"))
	}
	item := obj{"type": "fileChange", "id": "exec-" + uuid(), "changes": []obj{change1}, "status": "inProgress"}
	t.item("started", a.turn, item, nil)
	if ask && !t.ask(a, "item/fileChange/requestApproval", obj{"itemId": item["id"], "reason": nil}) {
		t.item("completed", a.turn, item, obj{"status": "declined"})
		t.refused(a)
		return
	}
	status := "completed"
	if _, _, err := change(file, text); err != nil {
		status = "failed"
	}
	t.item("completed", a.turn, item, obj{"status": status})
	t.returned(a.turn)
}

func (t *codexThread) read(a *agent, file string) {
	b, err := os.ReadFile(file) //nolint:gosec // it is told to
	if picture(b) != "" {
		item := obj{"type": "imageView", "id": "exec-" + uuid(), "path": file}
		t.item("started", a.turn, item, nil)
		t.item("completed", a.turn, item, nil)
		t.returned(a.turn)
		return
	}
	item := obj{
		"type": "commandExecution", "id": "exec-" + uuid(), "command": "/bin/bash -lc 'cat " + file + "'", "cwd": t.cwd, "processId": nil, "source": "agent", "status": "inProgress",
		"commandActions": []obj{{"type": "read", "command": "cat " + file, "name": filepath.Base(file), "path": file}}, "aggregatedOutput": nil, "exitCode": nil,
	}
	t.item("started", a.turn, item, nil)
	status, code := "completed", 0
	if err != nil {
		status, code = "failed", 1
	}
	t.item("completed", a.turn, item, obj{"status": status, "exitCode": code, "aggregatedOutput": string(b)})
	t.returned(a.turn)
}

func (t *codexThread) web(a *agent, address string) {
	item := obj{"type": "webSearch", "id": named("ws_"), "query": "", "action": nil}
	t.item("started", a.turn, item, nil)
	t.item("completed", a.turn, item, obj{"query": address, "action": obj{"type": "openPage", "url": address}})
}

func (t *codexThread) tool(a *agent, name, text string, ask bool) {
	arguments := obj{"text": text}
	item := obj{"type": "mcpToolCall", "id": "exec-" + uuid(), "server": "fake", "tool": name, "status": "inProgress", "arguments": arguments, "result": nil, "error": nil}
	t.item("started", a.turn, item, nil)
	if ask && !t.ask(a, "mcpServer/elicitation/request", obj{
		"serverName": "fake", "mode": "form", "message": "Allow the fake MCP server to run tool \"" + name + "\"?", "requestedSchema": obj{"type": "object", "properties": obj{}},
		"_meta": obj{"codex_approval_kind": "mcp_tool_call", "tool_name": name, "tool_params": arguments},
	}) {
		t.item("completed", a.turn, item, obj{"status": "failed", "error": obj{"message": "user rejected MCP tool call"}})
		t.refused(a)
		return
	}
	t.item("completed", a.turn, item, obj{"status": "completed", "result": obj{"content": []obj{{"type": "text", "text": name + " had " + text}}}})
	t.returned(a.turn)
}

// codexServe starts the server a thread is given, whose tools count when they
// are neither hidden nor asked about.
func codexServe(p codexParams) *server {
	s := serve(p.Config.Servers)
	if s == nil {
		return nil
	}
	c := p.Config.Servers[s.name]
	if c.Approval != "approve" || !slices.Contains(c.Omit, "code_mode") || !slices.Contains(c.Omit, "deferred") {
		return nil
	}
	return s
}

func (t *codexThread) call(a *agent, name string, arguments json.RawMessage) {
	of := "none"
	if t.server != nil {
		of = t.server.name
	}
	item := obj{"type": "mcpToolCall", "id": named("call_"), "server": of, "tool": name, "status": "inProgress", "arguments": arguments, "result": nil, "error": nil}
	t.item("started", a.turn, item, nil)
	text, failed := t.server.call(a.ctx, name, arguments)
	if a.ctx.Err() != nil {
		return
	}
	status := "completed"
	if failed {
		status = "failed"
	}
	t.item("completed", a.turn, item, obj{"status": status, "result": obj{"content": []obj{{"type": "text", "text": text}}}})
	t.returned(a.turn)
}

func (t *codexThread) tools() string { return t.server.has() }

func (t *codexThread) plan(a *agent, items []item) {
	steps := []obj{}
	for _, i := range items {
		state := map[string]string{"open": "pending", "doing": "inProgress", "done": "completed"}[i.state]
		steps = append(steps, obj{"step": i.text, "status": state})
	}
	t.s.notify("turn/plan/updated", obj{"threadId": t.ID, "turnId": a.turn, "explanation": nil, "plan": steps})
}

func (t *codexThread) subagent(a *agent, steps []string, background bool) {
	s := t.s
	sub := &codexThread{s: s, ID: uuid(), Model: t.Model, Effort: t.Effort, Approval: t.Approval, Sandbox: t.Sandbox, cwd: t.cwd, parent: t, server: t.server}
	s.add(sub)
	activity := func(kind string) {
		item := obj{"type": "subAgentActivity", "id": "call_" + uuid(), "kind": kind, "agentThreadId": sub.ID, "agentPath": "/root/subagent"}
		t.item("started", a.turn, item, nil)
		t.item("completed", a.turn, item, nil)
	}
	activity("started")
	s.mu.Lock()
	ctx := sub.begin()
	turn := sub.turn
	s.mu.Unlock()
	over := make(chan struct{})
	go func() {
		sub.work(ctx, turn, steps)
		activity("completed")
		close(over)
	}()
	if background {
		t.returned(a.turn)
		return
	}
	item := obj{"type": "collabAgentToolCall", "id": "call_" + uuid(), "tool": "wait", "status": "inProgress", "senderThreadId": t.ID, "receiverThreadIds": []string{}, "prompt": nil, "agentsStates": obj{}}
	t.item("started", a.turn, item, nil)
	select {
	case <-over:
		t.item("completed", a.turn, item, obj{"status": "completed"})
		t.returned(a.turn)
	case <-a.ctx.Done():
	}
}

func (t *codexThread) compact(a *agent) {
	item := obj{"type": "contextCompaction", "id": uuid()}
	t.item("started", a.turn, item, nil)
	t.uses(a.turn, 0)
	t.item("completed", a.turn, item, nil)
}

func (t *codexThread) settings() string {
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	free := "asks"
	if string(t.Approval) == `"never"` && strings.Contains(string(t.Sandbox), "dangerFullAccess") {
		free = "free"
	}
	return "model " + t.Model + ", effort " + t.Effort + ", " + free
}

func (t *codexThread) instructions() string { return t.developer }

func (t *codexThread) heard() int {
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	n := 0
	for _, turn := range t.Turns {
		n += len(turn.Items)
	}
	return n
}
