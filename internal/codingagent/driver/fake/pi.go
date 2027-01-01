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

const piVersion = "1.11.0"

// piAgent is `pi --mode rpc` with Letterati's extension in it: it cannot run
// that, and does what it does.
type piAgent struct {
	// given is what stands in front of the extension.
	given struct {
		Mark         string `json:"mark"`
		Instructions string `json:"instructions"`
		Tools        *struct {
			Name    string   `json:"name"`
			Command []string `json:"command"`
		} `json:"tools"`
	}
	server *server
	id     string

	mu      sync.Mutex
	kept    piKept
	free    bool
	queue   []piInput
	running bool
	ctx     context.Context // of the turn
	stop    context.CancelFunc
	number  int
	waiting map[string]chan string // the answers to its questions
	idle    []func()               // what waits for the end of the turn
}

// piKept is a session, which is written down once something was said in it.
type piKept struct {
	Inputs        []string
	Model, Effort string
}

type piInput struct{ id, text string }

func piMain(args []string) {
	p := &piAgent{waiting: map[string]chan string{}}
	p.ctx, p.stop = context.WithCancel(context.Background())
	how := standingOf("pi")
	own := piKept{Model: piModel(or(how.Model, models[0])), Effort: or(how.Effort, "low")}
	p.id, p.kept = uuid(), own
	for i, arg := range args {
		switch arg {
		case "--version":
			fmt.Println(piVersion)
			return
		case "-e":
			p.extension(args[i+1])
		case "--session-id":
			p.id = args[i+1]
			load("pi-"+p.id, &p.kept)
		}
	}
	if how.SignedOut {
		own = piKept{Model: "unknown/unknown", Effort: "off"}
		p.kept.Model, p.kept.Effort = own.Model, own.Effort
	}
	p.tell(obj{"hello": obj{
		"session": p.id, "messages": len(p.kept.Inputs), "efforts": obj{},
		"now": obj{"model": p.kept.Model, "effort": p.kept.Effort}, "own": obj{"model": own.Model, "effort": own.Effort},
	}})
	lines(p.line)
	p.mu.Lock()
	p.stop()
	time.Sleep(50 * time.Millisecond)
}

// piModel is a model with who serves it.
func piModel(name string) string {
	if strings.Contains(name, "/") {
		return name
	}
	return "fake/" + name
}

// piModels are the models of two providers, one of them with so many that
// nobody would look through them.
func piModels() []obj {
	var out []obj
	for i := 1; i <= 300; i++ {
		id := fmt.Sprintf("maker-%d/model-%03d", (i-1)/20+1, i)
		out = append(out, obj{"id": id, "name": fmt.Sprintf("Maker %d: Model %03d", (i-1)/20+1, i), "provider": "fake-router", "reasoning": i%2 == 0})
	}
	for _, m := range models {
		out = append(out, obj{
			"id": m, "name": strings.ToUpper(m[:1]) + m[1:], "provider": "fake", "reasoning": true,
			"thinkingLevelMap": obj{"off": nil, "minimal": nil, "medium": nil},
		})
	}
	return out
}

func (p *piAgent) extension(file string) {
	b, err := os.ReadFile(file) //nolint:gosec // it is told to
	first, _, _ := strings.Cut(string(b), "\n")
	if err != nil || json.Unmarshal([]byte(strings.TrimPrefix(first, "const given = ")), &p.given) != nil {
		fmt.Fprintln(os.Stderr, `Error: Failed to load extension "`+file+`"`)
		os.Exit(1)
	}
	if t := p.given.Tools; t != nil {
		p.server = serve(map[string]serverConfig{t.Name: {Command: t.Command[0], Args: t.Command[1:]}})
	}
}

// tell is what the extension has to say.
func (p *piAgent) tell(what obj) {
	if p.given.Mark == "" {
		return
	}
	b, _ := json.Marshal(what)
	put(obj{"type": "extension_ui_request", "id": uuid(), "method": "setStatus", "statusKey": p.given.Mark, "statusText": string(b)})
}

func (p *piAgent) line(raw []byte) {
	var in struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		Message  string `json:"message"`
		Provider string `json:"provider"`
		Model    string `json:"modelId"`
		Level    string `json:"level"`
		Value    string `json:"value"`
	}
	_ = json.Unmarshal(raw, &in)
	answer := func(data obj) {
		put(obj{"id": in.ID, "type": "response", "command": in.Type, "success": true, "data": data})
	}
	refuse := func(why string) {
		put(obj{"id": in.ID, "type": "response", "command": in.Type, "success": false, "error": why})
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch in.Type {
	case "extension_ui_response":
		if ch := p.waiting[in.ID]; ch != nil {
			ch <- in.Value
			delete(p.waiting, in.ID)
		}
	case "get_state":
		provider, model, _ := strings.Cut(p.kept.Model, "/")
		answer(obj{"model": obj{"provider": provider, "id": model}, "thinkingLevel": p.kept.Effort, "isStreaming": p.running, "sessionId": p.id})
	case "get_available_models":
		list := piModels()
		if standingOf("pi").SignedOut {
			list = []obj{}
		}
		answer(obj{"models": list})
	case "set_model":
		if !slices.ContainsFunc(piModels(), func(m obj) bool { return m["provider"] == in.Provider && m["id"] == in.Model }) {
			refuse("Model not found: " + in.Provider + "/" + in.Model)
			return
		}
		p.kept.Model, p.kept.Effort = in.Provider+"/"+in.Model, or(standingOf("pi").Effort, "low")
		answer(obj{"provider": in.Provider, "id": in.Model})
	case "set_thinking_level":
		p.kept.Effort = in.Level
		answer(nil)
	case "prompt":
		p.prompt(in.Message, func(how string) { answer(obj{"disposition": how}) }, refuse)
	case "clear_queue":
		p.queue = nil
		answer(obj{"steering": []string{}, "followUp": []string{}})
	case "compact":
		p.stop() // whatever runs
		p.ctx, p.stop = context.WithCancel(context.Background())
		go p.shorten(p.ctx, func() { answer(obj{"summary": "…"}) }, refuse)
	case "abort":
		p.stop()
		p.idle = append(p.idle, func() { answer(nil) })
		if !p.running {
			p.rest()
		}
	default:
		refuse("Unknown command: " + in.Type)
	}
}

// shorten makes its context shorter.
func (p *piAgent) shorten(ctx context.Context, answer func(), refuse func(string)) {
	put(obj{"type": "compaction_start", "reason": "manual"})
	why := shortens(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	end := obj{"type": "compaction_end", "reason": "manual", "aborted": ctx.Err() != nil, "willRetry": false}
	switch {
	case ctx.Err() != nil:
		put(end)
		refuse("Compaction cancelled")
	case why != "":
		end["errorMessage"] = "Compaction failed: " + why
		put(end)
		refuse(why)
	default:
		p.uses(0) // how much is left, it does not know before the next answer
		end["result"] = obj{"summary": "…"}
		put(end)
		answer()
	}
}

// rest is the end of a turn. mu is held.
func (p *piAgent) rest() {
	p.running = false
	for _, f := range p.idle {
		f()
	}
	p.idle = nil
}

func (p *piAgent) prompt(message string, answer, refuse func(string)) {
	var head struct {
		Free  *bool  `json:"free"`
		Leave bool   `json:"leave"`
		Input string `json:"input"`
	}
	first, text, _ := strings.Cut(message, "\n")
	if err := json.Unmarshal([]byte(strings.TrimPrefix(first, p.given.Mark+":")), &head); err != nil {
		refuse("without the extension it is not to be told anything: " + err.Error())
		return
	}
	switch {
	case head.Free != nil:
		p.free = *head.Free
		answer("handled")
	case head.Leave:
		answer("handled")
		os.Exit(0)
	case slices.Contains(p.kept.Inputs, head.Input):
		p.tell(obj{"had": head.Input})
		answer("handled")
	case p.running:
		p.queue = append(p.queue, piInput{head.Input, text})
		answer("queued")
	case standingOf("pi").SignedOut:
		refuse("No API key found for the selected model.\n\nUse /login to log into a provider via OAuth or API key.")
	default:
		p.running = true
		p.queue = append(p.queue, piInput{head.Input, text})
		p.ctx, p.stop = context.WithCancel(context.Background())
		answer("started")
		put(obj{"type": "agent_start"})
		go p.turn()
	}
}

// more takes in what was said meanwhile.
func (p *piAgent) more() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.come()
}

func (p *piAgent) come() []string {
	var out []string
	for _, in := range p.queue {
		out = append(out, instructionsIn(in.text)...)
		put(obj{"type": "message_start", "message": obj{"role": "user", "content": []obj{{"type": "text", "text": in.text}}}})
		p.kept.Inputs = append(p.kept.Inputs, in.id)
		save("pi-"+p.id, p.kept)
		p.tell(obj{"took": in.id})
	}
	p.queue = nil
	return out
}

func (p *piAgent) turn() {
	var steps []string
	for {
		p.mu.Lock()
		ctx := p.ctx
		p.mu.Unlock()
		failed := play(p, &agent{ctx: ctx}, steps, p.more)
		if failed != nil {
			p.fails(failed)
		}
		p.mu.Lock()
		if len(p.queue) > 0 {
			// It goes on with what is there, though it was told to stop.
			if ctx.Err() != nil {
				p.ctx, p.stop = context.WithCancel(context.Background())
			}
			steps = p.come()
			p.mu.Unlock()
			continue
		}
		put(obj{"type": "agent_end", "messages": []obj{}, "willRetry": false})
		put(obj{"type": "agent_settled", "aborted": ctx.Err() != nil})
		p.rest()
		p.mu.Unlock()
		return
	}
}

func (p *piAgent) fails(f *failure) {
	why := or(map[string]string{
		"limit": `429: {"message":"You exceeded your current quota"}`, "signedout": `401: {"message":"Incorrect API key provided"}`,
		"model": `404: {"message":"The model does not exist"}`, "busy": `503: {"message":"Overloaded"}`,
	}[f.kind], f.text)
	if f.kind == "busy" {
		put(obj{"type": "auto_retry_start", "attempt": 1, "maxAttempts": 1, "delayMs": 1, "errorMessage": why})
		put(obj{"type": "auto_retry_end", "success": false, "attempt": 1, "finalError": why})
	}
	put(obj{"type": "message_end", "message": obj{"role": "assistant", "content": []obj{}, "stopReason": "error", "errorMessage": why}})
}

func (p *piAgent) says(part obj) {
	put(obj{"type": "message_start", "message": obj{"role": "assistant", "content": []obj{}}})
	put(obj{"type": "message_end", "message": obj{"role": "assistant", "content": []obj{part}, "stopReason": "stop"}})
	if n := length.Load(); n > 0 {
		p.uses(n)
	}
}

// uses is what the extension tells at the end of each answer.
func (p *piAgent) uses(tokens int64) {
	p.tell(obj{"context": obj{"tokens": tokens, "window": window, "limit": limit}})
}

func (p *piAgent) say(_ *agent, text string)   { p.says(obj{"type": "text", "text": text}) }
func (p *piAgent) think(_ *agent, text string) { p.says(obj{"type": "thinking", "thinking": text}) }

// use uses a tool. Whether it asks is said by the instruction, so that the same
// words do the same with all programs: the extension would ask of each.
func (p *piAgent) use(a *agent, name string, input obj, ask bool, do func() (string, obj, bool)) {
	call := named("call_")
	put(obj{"type": "tool_execution_start", "toolCallId": call, "toolName": name, "args": input})
	end := func(text string, more obj, failed bool) {
		result := obj{"content": []obj{{"type": "text", "text": text}}}
		for k, v := range more {
			result[k] = v
		}
		put(obj{"type": "tool_execution_end", "toolCallId": call, "toolName": name, "result": result, "isError": failed})
	}
	if name == "write" {
		var old any
		if b, err := os.ReadFile(asString(input["path"])); err == nil {
			old = string(b)
		}
		p.tell(obj{"call": call, "text": input["content"], "old": old})
	}
	p.mu.Lock()
	free := p.free
	p.mu.Unlock()
	if ask && !free {
		var answer struct {
			OK  bool   `json:"ok"`
			Why string `json:"why"`
		}
		_ = json.Unmarshal([]byte(p.ask(a, obj{"call": call, "name": name, "own": !strings.HasPrefix(name, "mcp__"), "input": input})), &answer)
		if !answer.OK {
			end(or(answer.Why, "Operation aborted"), nil, true)
			if a.ctx.Err() == nil {
				p.say(a, "refused: "+answer.Why)
			}
			return
		}
	}
	if a.ctx.Err() != nil {
		end("Operation aborted", nil, true)
		return
	}
	text, more, failed := do()
	end(text, more, failed)
}

// ask asks the extension's question, and returns the answer, which is nothing
// once the turn is stopped.
func (p *piAgent) ask(a *agent, what obj) string {
	b, _ := json.Marshal(what)
	ch := make(chan string, 1)
	p.mu.Lock()
	p.number++
	id := "ui-" + strconv.Itoa(p.number)
	p.waiting[id] = ch
	p.mu.Unlock()
	put(obj{"type": "extension_ui_request", "id": id, "method": "input", "title": p.given.Mark, "placeholder": string(b)})
	select {
	case said := <-ch:
		return said
	case <-a.ctx.Done():
		p.mu.Lock()
		delete(p.waiting, id)
		p.mu.Unlock()
		return ""
	}
}

func (p *piAgent) command(a *agent, command string, ask bool) {
	p.use(a, "bash", obj{"command": command}, ask, func() (string, obj, bool) {
		out, code := shell(a.ctx, command)
		if a.ctx.Err() != nil {
			return out + "Command aborted", nil, true
		}
		return out, obj{"structuredContent": obj{"output": out, "truncated": false, "exit_code": code}}, code != 0
	})
}

func (p *piAgent) edit(a *agent, file, text string, ask bool) {
	if !filepath.IsAbs(file) {
		at, _ := os.Getwd()
		file = filepath.Join(at, file)
	}
	p.use(a, "write", obj{"path": file, "content": text}, ask, func() (string, obj, bool) {
		if _, _, err := change(file, text); err != nil {
			return err.Error(), nil, true
		}
		return "Successfully wrote to " + file, nil, false
	})
}

func (p *piAgent) read(a *agent, file string) {
	p.use(a, "read", obj{"path": file}, false, func() (string, obj, bool) {
		b, err := os.ReadFile(file) //nolint:gosec // it is told to
		if err != nil {
			return err.Error(), nil, true
		}
		if kind := picture(b); kind != "" {
			text := "Read image file [" + kind + "]"
			return "", obj{"content": []obj{{"type": "text", "text": text}, {"type": "image", "data": b, "mimeType": kind}}}, false
		}
		return string(b), nil, false
	})
}

func (p *piAgent) tool(a *agent, name, text string, ask bool) {
	p.use(a, "mcp__fake__"+name, obj{"text": text}, ask, func() (string, obj, bool) { return name + " had " + text, nil, false })
}

func (p *piAgent) call(a *agent, name string, arguments json.RawMessage) {
	input := obj{}
	_ = json.Unmarshal(arguments, &input)
	server := "none"
	if p.server != nil {
		server = p.server.name
	}
	p.use(a, "mcp__"+server+"__"+name, input, false, func() (string, obj, bool) {
		text, failed := p.server.call(a.ctx, name, arguments)
		return text, nil, failed
	})
}

func (p *piAgent) tools() string { return p.server.has() }

func (p *piAgent) compact(*agent) {
	put(obj{"type": "compaction_start", "reason": "threshold"})
	put(obj{"type": "compaction_end", "reason": "threshold", "aborted": false, "willRetry": false})
	p.uses(0) // it does not know before the next answer
}

// It has none of these.
func (p *piAgent) web(*agent, string)              {}
func (p *piAgent) plan(*agent, []item)             {}
func (p *piAgent) background(*agent, string)       {}
func (p *piAgent) subagent(*agent, []string, bool) {}

func (p *piAgent) settings() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	asks := "asks"
	if p.free {
		asks = "free"
	}
	return "model " + strings.TrimPrefix(p.kept.Model, "fake/") + ", effort " + p.kept.Effort + ", " + asks
}

func (p *piAgent) instructions() string { return p.given.Instructions }

func (p *piAgent) heard() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.kept.Inputs)
}
