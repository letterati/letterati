package driver

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Codex is OpenAI's, as `codex app-server` with JSON-RPC on each line both
// ways.
func Codex() Driver { return codex{} }

type codex struct{}

func (codex) Command(_ Open, errors string) string { return "exec codex app-server 2>" + errors }

// codexUnwanted is what it need not tell of: what goes on outside of a turn and
// deltas we do not stream. Reasoning summary/text, agent message and command
// output deltas stay enabled for ephemeral live display.
var codexUnwanted = []string{
	"account/rateLimits/updated", "app/list/updated", "command/exec/outputDelta", "hook/completed", "hook/started",
	"item/fileChange/outputDelta", "item/fileChange/patchUpdated",
	"item/mcpToolCall/progress", "item/plan/delta",
	"mcpServer/startupStatus/updated", "rawResponse/completed", "remoteControl/status/changed", "skills/changed",
	"thread/goal/cleared", "thread/name/updated", "thread/readState/changed", "thread/settings/updated", "thread/started",
	"thread/status/changed", "turn/diff/updated", "turn/moderationMetadata",
}

// codexHello begins every process. The name is how it shows up at the vendor.
func codexHello() []any {
	return []any{
		map[string]any{"id": "hello", "method": "initialize", "params": map[string]any{
			"clientInfo":   map[string]any{"name": "letterati", "title": "Letterati", "version": "1"},
			"capabilities": map[string]any{"experimentalApi": true, "optOutNotificationMethods": codexUnwanted},
		}},
		map[string]any{"method": "initialized"},
	}
}

func (codex) Begin(o Open) (Session, Result) {
	s := &codexSession{
		base: begun(o), Directory: o.Directory, Instructions: o.Instructions, Tools: o.Tools, Connectors: o.Connectors,
		Calls: map[string]codexCall{}, Background: map[string]open{}, Agents: map[string]codexAgent{},
		Raw: map[string]codexWait{}, Cells: map[string]codexWait{},
	}
	for _, line := range codexHello() {
		s.write(line)
	}
	s.Calls["hello"] = codexCall{}
	s.call(codexCall{What: "config"}, "config/read", map[string]any{"cwd": o.Directory})
	s.call(codexCall{What: "models"}, "model/list", map[string]any{})
	for _, g := range o.Grants {
		var grant codexGrant
		if understood(g, &grant) {
			s.Grants = append(s.Grants, grant)
		}
	}
	s.join()
	return s, s.take()
}

func (codex) Load(state json.RawMessage) (Session, error) {
	s := &codexSession{}
	if err := json.Unmarshal(state, s); err != nil {
		return nil, fmt.Errorf("read a session of Codex: %w", err)
	}
	return s, nil
}

type codexSession struct {
	base

	Directory, Instructions string
	Tools                   *Tools
	Connectors              Connectors
	// Calls are the requests to it that it has not answered.
	Calls map[string]codexCall
	// Ready says that the thread is there.
	Ready bool

	// Model and Effort are those of its configuration, Efforts what each model
	// offers. Asks and Sandbox say when its configuration has it ask, and what
	// holds it back; empty until that has to be known. Wide says that something
	// else than that may hold for the thread.
	Model, Effort string
	Efforts       map[string]codexEfforts
	Asks, Sandbox json.RawMessage
	Wide          bool
	// Shorter is where its configuration has it make the conversation shorter, 0
	// for nowhere, and nil when nobody knows. Guessed says that the last length it
	// told is its own guess of what that left.
	Shorter *int64
	Guessed bool
	// Compaction is Codex's name for what looks like a turn, in which it makes the
	// conversation shorter because the user wants that.
	Compaction string

	// Past are the inputs that the last turns of the thread had when it was
	// gone on with. Codex would act on them again.
	Past []string
	// Running is Codex's name for the turn, First the input it begins with.
	// Late says that it takes no more.
	Running, First string
	Late           bool
	// Kill are the commands that end with the turn, by their steps.
	Kill   []string
	Grants []codexGrant

	// Background are the commands nobody waits for whose turn is over.
	Background map[string]open
	// Agents are the subagents, by thread.
	Agents map[string]codexAgent

	// Raw are the calls of the model's that have not returned, Cells the
	// scripts that went on when theirs did.
	Raw, Cells map[string]codexWait

	// Ephemeral streaming trackers, not persisted across restarts.
	phases     map[string]string
	hasSummary map[string]bool
}

type codexCall struct {
	What  string
	Value string
}

type codexEfforts struct {
	All     []string
	Default string
}

type codexAgent struct {
	Name, Parent, Prompt string
	// Turn is the one its steps were last counted to, Running Codex's name for
	// its own, while it runs. Stopping says that it was told to end.
	Turn, Running string
	Stopping      bool
}

// codexWait is what a call of the model's waits for.
type codexWait struct {
	// Call is the one that began it, Processes those it asks for more output.
	Call      string
	Processes []string
}

// codexGrant is what the user approved for the room. Codex could remember it
// for a thread, but then would not say so, nor would it last.
type codexGrant struct {
	Command   string `json:"command,omitempty"`
	Directory string `json:"directory,omitempty"`
	File      string `json:"file,omitempty"`
	Server    string `json:"server,omitempty"`
	Tool      string `json:"tool,omitempty"`
}

func (s *codexSession) MarshalJSON() ([]byte, error) {
	type plain codexSession
	return json.Marshal((*plain)(s))
}

func (s *codexSession) call(c codexCall, method string, params map[string]any) {
	id := s.id()
	s.Calls[id] = c
	s.write(map[string]any{"id": id, "method": method, "params": params})
}

// join goes on with the thread, or begins one. A new one names no directory,
// and is in the one the process was started in: named together with a sandbox
// that lets it write, whether that is asked for or in the configuration, Codex
// writes it into the user's configuration as trusted.
func (s *codexSession) join() {
	with := map[string]any{}
	if s.Instructions != "" {
		with["developerInstructions"] = s.Instructions
	}
	// This is added to the user's configuration for the thread and its subagents, and
	// not written into it.
	config := map[string]any{}
	switch s.Connectors {
	case ConnectorsOn:
		config["features.apps"] = true
	case ConnectorsOff:
		config["features.apps"] = false
	}
	if s.Tools != nil {
		// Codex would show an MCP server's tools only to a
		// model that searches for them, or in a script of its: left out of
		// both, they are there from the start.
		config["mcp_servers"] = map[string]any{s.Tools.Name: map[string]any{
			"command": s.Tools.Command[0], "args": s.Tools.Command[1:],
			"default_tools_approval_mode": "approve", "tool_timeout_sec": codexPatience, "omit_tools_from": []string{"code_mode", "deferred"},
		}}
	}
	if len(config) > 0 {
		with["config"] = config
	}
	if s.Name == "" {
		with["experimentalRawEvents"] = true // only here can it be asked for
		s.call(codexCall{What: "start"}, "thread/start", with)
		return
	}
	with["threadId"], with["excludeTurns"], with["cwd"] = s.Name, true, s.Directory
	with["initialTurnsPage"] = map[string]any{"limit": 5, "itemsView": "full"}
	s.call(codexCall{What: "resume"}, "thread/resume", with)
}

func (s *codexSession) Say(in Input, st Settings) Result {
	if s.Lost || s.known(in.ID) {
		return Result{}
	}
	s.Settings = st
	s.Waiting = append(s.Waiting, in)
	s.next()
	return s.take()
}

// next gives what waits: into the turn that runs, or to begin one.
func (s *codexSession) next() {
	if s.Lost || s.shortening() || len(s.Waiting) == 0 && s.Short == "" {
		return
	}
	if s.Turn != "" {
		if s.Stopping || s.Late {
			return // it comes to its end first
		}
		for _, in := range s.Waiting {
			s.Written = append(s.Written, written{Input: in})
			s.steer(in.ID, in.Text, in.Pictures)
		}
		s.Waiting = nil
		return
	}
	// One after the other: the rest follows once the turn runs.
	if !s.Ready || len(s.Calls) > 0 || s.First != "" {
		return
	}
	if s.Short == shorterWanted {
		// It takes no model and no effort for that, and uses those it had last. A turn
		// that runs it would end.
		s.Short, s.Compaction, s.Guessed = shorterAsked, "", false
		s.call(codexCall{What: "compact"}, "thread/compact/start", map[string]any{"threadId": s.Name})
		return
	}
	s.Waiting = slices.DeleteFunc(s.Waiting, func(in Input) bool {
		past := slices.Contains(s.Past, in.ID)
		if past {
			s.before(in.ID)
		}
		return past
	})
	if len(s.Waiting) == 0 {
		return
	}
	with := map[string]any{"threadId": s.Name}
	switch {
	case s.Settings.Free:
		with["approvalPolicy"], with["sandboxPolicy"], s.Wide = "never", map[string]any{"type": "dangerFullAccess"}, true
	case s.Wide && !given(s.Asks):
		// What holds for the thread is what was said last. A new one that is
		// not kept tells what its configuration would have.
		s.call(codexCall{What: "probe"}, "thread/start", map[string]any{"ephemeral": true})
		return
	case s.Wide:
		with["approvalPolicy"], with["sandboxPolicy"], s.Wide = s.Asks, s.Sandbox, false
	}
	// These hold until others are said, too.
	model := cmp.Or(s.Settings.Model, s.Model)
	if model != "" {
		with["model"] = model
	}
	efforts, known := s.Efforts[model]
	effort := cmp.Or(s.Settings.Effort, s.Effort, efforts.Default)
	if s.Settings.Effort == "" && known && !slices.Contains(efforts.All, effort) {
		effort = efforts.Default // its configuration's was for another model
	}
	if effort != "" {
		with["effort"] = effort
	}
	in := s.Waiting[0]
	s.Waiting = s.Waiting[1:]
	with["clientUserMessageId"], with["input"] = in.ID, codexInput(s.informing(in.Text), in.Pictures)
	s.Written = append(s.Written, written{Input: in})
	s.First = in.ID
	s.call(codexCall{What: "turn"}, "turn/start", with)
}

// codexPatience is how many seconds it waits for one of the tools: longer than
// the core takes for one that sends big files.
const codexPatience = 900

func codexInput(text string, pictures []string) []any {
	out := []any{map[string]any{"type": "text", "text": text, "text_elements": []any{}}}
	for _, path := range pictures {
		out = append(out, map[string]any{"type": "localImage", "path": path})
	}
	return out
}

func (s *codexSession) steer(id, text string, pictures []string) {
	s.into(codexCall{"steer", id}, id, text, pictures)
}

// into says something in the turn that runs.
func (s *codexSession) into(c codexCall, id, text string, pictures []string) {
	s.call(c, "turn/steer", map[string]any{
		"threadId": s.Name, "expectedTurnId": s.Running, "clientUserMessageId": id, "input": codexInput(text, pictures),
	})
}

// inform tells the turn that runs what the user ended. The model would begin it again,
// for all it learns by itself is that it is over.
func (s *codexSession) inform() {
	if len(s.Stops) == 0 || len(s.Ending) > 0 || s.Turn == "" || s.Stopping || s.Late {
		return
	}
	c := codexCall{"inform", strings.Join(s.Stops, ", ")}
	s.into(c, s.id(), s.informing(""), nil)
}

func (s *codexSession) Compact() Result {
	s.wantsShorter()
	s.next()
	return s.take()
}

func (s *codexSession) Settle(st Settings) Result {
	s.Settings = st // it begins nothing by itself, and hears of it with the next turn
	return s.take()
}

// Stop has to end one after the other what Codex would leave running: the
// command it waits for, and the subagents with theirs.
func (s *codexSession) Stop() Result {
	if s.halts() && s.Compaction != "" {
		s.interrupt(s.Name, s.Compaction)
	}
	if s.Lost || s.Stopping {
		return s.take()
	}
	var list []string
	if s.Turn != "" {
		s.Stopping = true
		if key := s.awaited(); key != "" {
			s.Kill = append(s.Kill, key)
			s.stopped(s.step(key).Step)
			list = append(list, s.Name)
		}
		s.interrupt(s.Name, s.Running)
	}
	for _, id := range s.threads() {
		a := s.Agents[id]
		if a.Running == "" || a.Stopping {
			continue
		}
		a.Stopping = true
		s.Agents[id] = a
		s.stopped(Step{Kind: Agent, Name: a.Name})
		s.interrupt(id, a.Running)
		list = append(list, id)
	}
	for _, id := range list {
		s.commands(codexCall{"commands", id}, id)
	}
	return s.take()
}

func (s *codexSession) interrupt(thread, turn string) {
	s.call(codexCall{"interrupt", thread}, "turn/interrupt", map[string]any{"threadId": thread, "turnId": turn})
}

// commands asks for those of a thread that run.
func (s *codexSession) commands(c codexCall, thread string) {
	s.call(c, "thread/backgroundTerminals/list", map[string]any{"threadId": thread})
}

func (s *codexSession) Tasks() []Task {
	var out []Task
	awaited := s.awaited()
	for _, o := range s.Open {
		switch key := o.Step.Key; {
		case o.Step.Kind == Agent:
			out = append(out, Task{o.Turn, key, s.Agents[key].Running != ""})
		case o.command() && o.Left && key != awaited:
			out = append(out, Task{o.Turn, key, true})
		}
	}
	for _, key := range slices.Sorted(maps.Keys(s.Background)) {
		out = append(out, Task{s.Background[key].Turn, key, true})
	}
	return out
}

// task is one of Tasks, if there is one.
func (s *codexSession) task(key string) (open, bool) {
	if o := s.step(key); o != nil {
		return *o, true
	}
	o, ok := s.Background[key]
	return o, ok
}

// End ends a subagent with its commands and all those that it began.
func (s *codexSession) End(key string) Result {
	o, ok := s.task(key)
	if !ok || s.Lost {
		return Result{}
	}
	if o.Step.Kind != Agent {
		s.ends(key)
		s.commands(codexCall{"one", key}, cmp.Or(o.Step.Parent, s.Name))
		return s.take()
	}
	if s.Agents[key].Running == "" {
		return Result{}
	}
	s.ends(key)
	for _, id := range s.threads() {
		if !s.within(id, key) {
			continue
		}
		if a := s.Agents[id]; a.Running != "" {
			a.Stopping = true
			s.Agents[id] = a
			s.interrupt(id, a.Running)
		}
		s.commands(codexCall{"commands", id}, id)
	}
	return s.take()
}

// within says whether a subagent is another, or was begun by it or below it.
func (s *codexSession) within(thread, other string) bool {
	for range s.Agents {
		if thread == other {
			return true
		}
		thread = s.Agents[thread].Parent
	}
	return false
}

// vanished ends a command that Codex does not know to run.
func (s *codexSession) vanished(key string) {
	if o, ok := s.Background[key]; ok {
		delete(s.Background, key)
		o.Step.State = Stopped
		s.settled(&o.Step)
		s.tell(Did{o.Turn, o.Step})
		return
	}
	s.end(key, Stopped, nil)
}

// threads are the subagents' in an order that is always the same.
func (s *codexSession) threads() []string {
	var ids []string
	for id := range s.Agents {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// awaited is the command that the model waits for; empty when there is none,
// or no telling which it is. A command goes on when the call that began it
// does not wait any longer, and nothing of the command says so. But:
//
//   - A thread that was begun with experimentalRawEvents tells of the model's
//     calls. One that has not returned waits for the commands it asks for more
//     output, or for the script that began them.
//   - Any thread tells of the tokens used once all calls of an answer have
//     returned. What runs since then is in the background. Of what was begun
//     later, a single one is waited for.
func (s *codexSession) awaited() string {
	var is []string
	for _, wait := range s.Raw {
		var script []string
		for _, o := range s.Open {
			if !o.command() || o.Step.Parent != "" {
				continue
			}
			if o.Task != "" && slices.Contains(wait.Processes, o.Task) {
				is = append(is, o.Step.Key)
			} else if o.Message != "" && o.Message == wait.Call {
				script = append(script, o.Step.Key)
			}
		}
		if len(script) == 1 {
			is = append(is, script[0])
		}
	}
	if len(is) == 0 {
		for _, o := range s.Open {
			if o.command() && o.Step.Parent == "" && !o.Left {
				is = append(is, o.Step.Key)
			}
		}
	}
	slices.Sort(is)
	if is = slices.Compact(is); len(is) != 1 {
		return ""
	}
	return is[0]
}

// command says whether a step is one, though it may only have read files.
func (o open) command() bool {
	return o.Step.Kind == Command || o.Step.Kind == Look && o.Step.Command != ""
}

func (s *codexSession) Answer(request string, d Decision) Result {
	p, ok := s.answer(request)
	if !ok {
		return Result{}
	}
	if d.How == Deny && strings.TrimSpace(d.Reason) != "" && s.Turn != "" && !s.Stopping {
		// The answer has no place for a reason. It has to be there before the
		// model goes on.
		s.steer(s.id(), s.refusal(d), nil)
	}
	if d.How == ApproveRoom {
		for _, g := range p.Grants {
			var grant codexGrant
			_ = json.Unmarshal(g, &grant)
			s.Grants = append(s.Grants, grant)
			s.tell(Granted{g})
		}
	}
	s.reply(p.Key, codexAnswer(p, d.How != Deny))
	return s.take()
}

func codexAnswer(p pending, yes bool) any {
	switch p.Form {
	case "tool":
		if yes {
			return map[string]any{"action": "accept", "content": map[string]any{}}
		}
		return map[string]any{"action": "decline"}
	case "permissions":
		if yes {
			return map[string]any{"permissions": p.Input, "scope": "turn"}
		}
		return map[string]any{"permissions": map[string]any{}, "scope": "turn"}
	}
	if yes {
		return map[string]any{"decision": "accept"}
	}
	return map[string]any{"decision": "decline"}
}

func (s *codexSession) reply(key json.RawMessage, result any) {
	s.write(map[string]any{"id": key, "result": result})
}

func (s *codexSession) Ended(errors string) Result {
	s.gone(errors)
	s.lost(s.Background)
	s.Background, s.Agents, s.Calls, s.Running = nil, nil, nil, ""
	return s.take()
}

func (s *codexSession) Busy() bool {
	return s.Turn != "" || s.Short != "" || len(s.Written)+len(s.Waiting)+len(s.Open)+len(s.Requests)+len(s.Background) > 0
}

func (s *codexSession) Unanswered() bool { return !s.Lost && len(s.Calls) > 0 }

type codexLine struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		Thread string    `json:"threadId"`
		Turn   codexTurn `json:"turn"`
		TurnID string    `json:"turnId"`
		Item   codexItem `json:"item"`
		Plan   []struct {
			Step   string `json:"step"`
			Status string `json:"status"`
		} `json:"plan"`
		Usage struct {
			Last struct {
				Input int64 `json:"inputTokens"`
				Total int64 `json:"totalTokens"`
			} `json:"last"`
			Window int64 `json:"modelContextWindow"`
		} `json:"tokenUsage"`
		Message string `json:"message"`
		From    string `json:"fromModel"`
		To      string `json:"toModel"`

		// Of its requests and streaming deltas.
		RequestID    json.RawMessage `json:"requestId"`
		ItemID       string          `json:"itemId"`
		Delta        string          `json:"delta"`
		SummaryIndex int             `json:"summaryIndex"`
		ContentIndex int             `json:"contentIndex"`
		Command      string          `json:"command"`
		Cwd          string          `json:"cwd"`
		Reason       string          `json:"reason"`
		Permissions  json.RawMessage `json:"permissions"`
		Server       string          `json:"serverName"`
		Meta         struct {
			Kind   string          `json:"codex_approval_kind"`
			Tool   string          `json:"tool_name"`
			Params json.RawMessage `json:"tool_params"`
		} `json:"_meta"`
	} `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type codexTurn struct {
	ID     string      `json:"id"`
	Status string      `json:"status"`
	Items  []codexItem `json:"items"`
	Error  *struct {
		Message string          `json:"message"`
		Info    json.RawMessage `json:"codexErrorInfo"`
	} `json:"error"`
}

func (s *codexSession) Line(line []byte) Result {
	var l codexLine
	if s.Lost || !understood(line, &l) {
		return Result{}
	}
	p := &l.Params
	agent, ours := p.Thread, p.Thread != "" && p.Thread == s.Name
	if ours {
		agent = ""
	}
	switch l.Method {
	case "":
		s.answered(&l)
	case "turn/started":
		s.started(agent, p.Turn.ID)
	case "turn/completed":
		s.completed(agent, &p.Turn)
	case "item/started", "item/completed":
		if agent != "" || p.TurnID == s.Running || s.Background[p.Item.ID].Turn != "" {
			s.item(agent, &p.Item, l.Method == "item/completed")
		}
	case "item/reasoning/summaryTextDelta":
		if turn := s.liveTurn(agent, p.TurnID); turn != "" && p.ItemID != "" && p.Delta != "" {
			if s.hasSummary == nil {
				s.hasSummary = map[string]bool{}
			}
			s.hasSummary[p.ItemID] = true
			s.live(Live{Turn: turn, Parent: agent, Key: p.ItemID, Kind: LiveThought, Part: p.SummaryIndex, Text: p.Delta})
		}
	case "item/reasoning/textDelta":
		if turn := s.liveTurn(agent, p.TurnID); turn != "" && p.ItemID != "" && p.Delta != "" && !s.hasSummary[p.ItemID] {
			s.live(Live{Turn: turn, Parent: agent, Key: p.ItemID, Kind: LiveThought, Part: p.ContentIndex, Text: p.Delta})
		}
	case "item/agentMessage/delta":
		if turn := s.liveTurn(agent, p.TurnID); turn != "" && p.ItemID != "" && p.Delta != "" {
			kind := LiveReply
			if agent != "" || s.phases[p.ItemID] == "commentary" {
				kind = LiveWords
			}
			s.live(Live{Turn: turn, Parent: agent, Key: p.ItemID, Kind: kind, Text: p.Delta})
		}
	case "item/commandExecution/outputDelta":
		turn := s.liveTurn(agent, p.TurnID)
		if turn == "" {
			turn = s.Background[p.ItemID].Turn
		}
		if turn != "" && p.ItemID != "" && p.Delta != "" {
			s.live(Live{Turn: turn, Parent: agent, Key: p.ItemID, Kind: LiveOutput, Text: p.Delta})
		}
	case "rawResponseItem/completed":
		if ours {
			s.raw(&p.Item)
		}
	case "thread/tokenUsage/updated":
		for i, o := range s.Open {
			if o.command() && o.Step.Parent == agent {
				s.Open[i].Left = true
			}
		}
		if last := p.Usage.Last; ours && last.Total > 0 {
			s.Guessed = last.Input == 0
			s.measured(Context{last.Total, p.Usage.Window, s.limit(p.Usage.Window)})
		}
	case "turn/plan/updated":
		if turn := s.turnOf(agent); turn != "" {
			step := Step{Key: "plan:" + agent, Parent: agent, Kind: Plan, State: Done}
			for _, i := range p.Plan {
				state := cmp.Or(map[string]string{"inProgress": "doing", "completed": "done"}[i.Status], "open")
				step.Items = append(step.Items, Item{Text: i.Step, State: state})
			}
			s.tell(Did{turn, step})
		}
	case "warning", "model/rerouted":
		if ours && s.Turn != "" {
			s.notice(s.Turn, cmp.Or(p.Message, p.From+" → "+p.To))
		}
	case "serverRequest/resolved":
		for _, r := range s.Requests {
			if bytes.Equal(r.Key, p.RequestID) {
				s.withdraw(r.ID)
				break
			}
		}
	default:
		if len(l.ID) > 0 {
			s.asked(agent, &l, line)
		}
	}
	s.inform()
	return s.take()
}

// limit is where it makes the conversation shorter by itself, which it does not say: at
// 90 % of what the model takes, of which it tells 95, or where its configuration has
// it, if that is earlier.
func (s *codexSession) limit(window int64) int64 {
	if s.Shorter == nil || window <= 0 || window > mostTokens {
		return 0
	}
	at := window * 90 / 95
	if *s.Shorter > 0 {
		at = min(at, *s.Shorter)
	}
	return at
}

// answered takes in the answer to a request.
func (s *codexSession) answered(l *codexLine) {
	var id string
	_ = json.Unmarshal(l.ID, &id)
	c, ok := s.Calls[id]
	if !ok {
		return
	}
	delete(s.Calls, id)
	if l.Error != nil {
		s.failed(c, l.Error.Message)
		s.next()
		return
	}
	var r struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
		Asks    json.RawMessage `json:"approvalPolicy"`
		Sandbox json.RawMessage `json:"sandbox"`
		Page    struct {
			Data []codexTurn `json:"data"`
		} `json:"initialTurnsPage"`
		Config codexConfig     `json:"config"`
		Data   json.RawMessage `json:"data"`
	}
	_ = understood(l.Result, &r)
	switch c.What {
	case "config":
		s.Model, s.Effort = r.Config.Model, r.Config.Effort
		if r.Config.Scope == "" || r.Config.Scope == "total" { // else it counts something else
			s.Shorter = &r.Config.Shorter
		}
	case "models":
		var models []codexModel
		_ = understood(r.Data, &models)
		s.Efforts = map[string]codexEfforts{}
		for _, m := range models {
			s.Efforts[m.Model] = codexEfforts{m.efforts(), m.Effort}
			if m.Default && s.Model == "" {
				s.Model = m.Model
			}
		}
	case "start":
		s.Ready, s.Name, s.Asks, s.Sandbox = true, r.Thread.ID, r.Asks, r.Sandbox
	case "probe":
		s.Asks, s.Sandbox = r.Asks, r.Sandbox
	case "compact":
		s.compacting()
	case "unarchive":
		s.join()
	case "resume":
		// What it went on with last may be its configuration's or not.
		s.Ready, s.Wide = true, string(r.Asks) == `"never"` && strings.Contains(string(r.Sandbox), `"dangerFullAccess"`)
		for _, turn := range r.Page.Data {
			for _, it := range turn.Items {
				if it.Type == "userMessage" && it.Client != "" {
					s.Past = append(s.Past, it.Client)
				}
			}
		}
	case "one":
		var commands []codexTerminal
		_ = understood(r.Data, &commands)
		i := slices.IndexFunc(commands, func(one codexTerminal) bool { return one.Item == c.Value })
		if i < 0 {
			s.vanished(c.Value)
		} else if o, ok := s.task(c.Value); ok {
			s.call(codexCall{"end", c.Value}, "thread/backgroundTerminals/terminate", map[string]any{"threadId": cmp.Or(o.Step.Parent, s.Name), "processId": commands[i].Process})
		}
	case "commands":
		var commands []codexTerminal
		_ = understood(r.Data, &commands)
		kill := s.Kill
		if c.Value == s.Name {
			s.Kill = nil
		}
		for _, one := range commands {
			if c.Value != s.Name || slices.Contains(kill, one.Item) {
				s.call(codexCall{What: "end"}, "thread/backgroundTerminals/terminate", map[string]any{"threadId": c.Value, "processId": one.Process})
			}
		}
	}
	s.next()
}

// codexTerminal is a command that runs.
type codexTerminal struct {
	Item    string `json:"itemId"`
	Process string `json:"processId"`
}

// failed is what follows when it cannot do what it was asked for.
func (s *codexSession) failed(c codexCall, why string) {
	switch c.What {
	case "resume":
		switch {
		case strings.Contains(why, "is archived"):
			s.call(codexCall{What: "unarchive"}, "thread/unarchive", map[string]any{"threadId": s.Name})
		case strings.Contains(why, "no rollout found"), strings.Contains(why, "invalid session id"), strings.Contains(why, "invalid thread id"):
			s.forget()
		default:
			s.refuse(Problem{Kind: ProblemOther, Detail: why})
		}
	case "start", "probe", "unarchive":
		s.refuse(Problem{Kind: ProblemOther, Detail: why})
	case "compact":
		s.compacted(Failed, &Problem{Kind: ProblemOther, Detail: why})
	case "turn":
		s.First = ""
		s.back()
		s.refuse(Problem{Kind: ProblemOther, Detail: why})
	case "steer":
		// It came too late for the turn, and begins the next.
		if i := slices.IndexFunc(s.Written, func(in written) bool { return in.ID == c.Value }); i >= 0 {
			s.Waiting = append(s.Waiting, s.Written[i].Input)
			s.Written = slices.Delete(s.Written, i, i+1)
			s.Late = s.Turn != ""
		}
	case "inform":
		s.Stops, s.Late = append([]string{c.Value}, s.Stops...), s.Turn != ""
	case "interrupt":
		if a, ok := s.Agents[c.Value]; ok {
			a.Stopping = false
			s.Agents[c.Value] = a
		}
		fallthrough
	case "one", "end":
		if o, ok := s.task(c.Value); ok {
			s.resisted(o)
		}
	}
}

// back takes back what was given and not taken.
func (s *codexSession) back() {
	var in []Input
	for _, w := range s.Written {
		in = append(in, w.Input)
	}
	s.Waiting, s.Written = append(in, s.Waiting...), nil
}

func (s *codexSession) started(agent, turn string) {
	if agent == "" && s.shortening() && s.Compaction == "" {
		// No other turn begins meanwhile.
		s.Compaction = turn
		s.compacting()
		if s.Halting {
			s.interrupt(s.Name, turn)
		}
		return
	}
	if agent == "" {
		s.Running = turn
		s.begin(s.First == "")
		s.next()
		return
	}
	s.agent(agent, func(a *codexAgent) { a.Running = turn })
}

// agent takes in something about a subagent. Its step goes on for as long as
// it has a turn, also when that is not its first.
func (s *codexSession) agent(thread string, change func(*codexAgent)) {
	a := s.Agents[thread]
	change(&a)
	if o := s.step(thread); o != nil {
		if o.Step.Name != a.Name || o.Step.Parent != a.Parent || o.Step.Text != a.Prompt {
			o.Step.Name, o.Step.Parent, o.Step.Text = a.Name, a.Parent, a.Prompt
			s.tell(Did{o.Turn, o.Step})
		}
	} else if a.Turn = cmp.Or(s.turnOf(a.Parent), s.Turn, a.Turn); a.Turn != "" {
		// Nobody waits for it but by asking, so its end may come at any time.
		s.start(open{Turn: a.Turn, Apart: true, Step: Step{Key: thread, Parent: a.Parent, Kind: Agent, State: Running, Name: a.Name, Text: a.Prompt}})
	}
	s.Agents[thread] = a
}

func (s *codexSession) completed(agent string, t *codexTurn) {
	state := map[string]State{"completed": Done, "interrupted": Stopped}[t.Status]
	if state == "" {
		state = Failed
	}
	if agent != "" {
		a, ok := s.Agents[agent]
		if !ok || a.Running != t.ID {
			return
		}
		if !a.Stopping {
			s.leave(agent) // else its commands are ended with it
		}
		a.Running, a.Stopping = "", false
		s.Agents[agent] = a
		s.end(agent, state, func(step *Step) {
			if step.Output = s.Held[agent].Text; step.Output == "" && t.Error != nil {
				step.Output = t.Error.Message
			}
		})
		return
	}
	if s.shortening() && s.Compaction != "" && s.Compaction == t.ID {
		s.shorter(state, t)
		return
	}
	if s.Turn == "" || s.Running != t.ID {
		return
	}
	s.took(s.First) // else it came to nothing before it was told of
	s.leave("")
	s.Running, s.First, s.Late, s.Raw, s.Cells = "", "", false, map[string]codexWait{}, map[string]codexWait{}
	s.ended(state, t.problem(state))
	s.back()
	s.next()
}

// problem is why a turn failed, if it did.
func (t *codexTurn) problem(state State) *Problem {
	switch {
	case state != Failed:
		return nil
	case t.Error == nil:
		return &Problem{Kind: ProblemOther}
	}
	return &Problem{Kind: codexProblem(t.Error.Info), Detail: t.Error.Message}
}

// shorter takes in the end of making the conversation shorter.
func (s *codexSession) shorter(state State, t *codexTurn) {
	s.Compaction = ""
	if state == Done && !s.Guessed {
		s.shortened() // it has not told what is left
	}
	s.compacted(state, t.problem(state))
	s.next()
}

// took says that the turn has an input. What it was told of a refusal is none.
func (s *codexSession) took(id string) {
	i := slices.IndexFunc(s.Written, func(in written) bool { return in.ID == id })
	if i < 0 || s.Turn == "" {
		return
	}
	s.Written = slices.Delete(s.Written, i, i+1)
	s.words("")
	s.heard(id, s.Turn)
}

// leave tells of the commands that go on when their agent does not. They are
// in the background, and told of again when they end.
func (s *codexSession) leave(agent string) {
	for _, o := range slices.Clone(s.Open) {
		switch {
		case !o.command() || o.Step.Parent != agent:
		case slices.Contains(s.Kill, o.Step.Key):
			s.end(o.Step.Key, Stopped, nil)
		default:
			s.Background[o.Step.Key] = s.leaves(o.Step.Key)
		}
	}
}

// raw takes in a call of the model's, or its return.
func (s *codexSession) raw(it *codexItem) {
	if it.Call == "" {
		return
	}
	if strings.HasSuffix(it.Type, "_output") {
		wait := s.Raw[it.Call]
		delete(s.Raw, it.Call)
		if m := codexCell.FindSubmatch(it.Output); m != nil {
			s.Cells[string(m[1])] = wait
		}
		return
	}
	var arguments string
	_ = json.Unmarshal(it.Arguments, &arguments)
	wait := codexWait{Call: it.Call}
	if it.Name == "wait" {
		var in struct {
			Cell string `json:"cell_id"`
		}
		_ = understood([]byte(arguments), &in)
		wait = s.Cells[in.Cell]
	} else if text := it.Input + arguments; it.Name == "write_stdin" || strings.Contains(text, "write_stdin") {
		for _, m := range codexAsksFor.FindAllStringSubmatch(text, -1) {
			wait.Processes = append(wait.Processes, m[1])
		}
	}
	s.Raw[it.Call] = wait
}

var (
	codexCell    = regexp.MustCompile(`Script running with cell ID ([0-9A-Za-z_-]+)`)
	codexAsksFor = regexp.MustCompile(`session_id["']?\s*:\s*["']?(\d+)`)
)

type codexItem struct {
	Type   string `json:"type"`
	ID     string `json:"id"`
	Status string `json:"status"`
	Client string `json:"clientId"`

	Text    string   `json:"text"`
	Phase   string   `json:"phase"`
	Summary []string `json:"summary"`
	Content content  `json:"content"`

	Command string `json:"command"`
	Cwd     string `json:"cwd"`
	Process string `json:"processId"`
	Actions []struct {
		Type  string `json:"type"`
		Path  string `json:"path"`
		Query string `json:"query"`
	} `json:"commandActions"`
	Printed  string `json:"aggregatedOutput"`
	ExitCode *int   `json:"exitCode"`

	Changes []struct {
		Path string `json:"path"`
		Kind struct {
			Type string `json:"type"`
			To   string `json:"move_path"`
		} `json:"kind"`
		Diff string `json:"diff"`
	} `json:"changes"`

	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
	Result    struct {
		Content content `json:"content"`
	} `json:"result"`
	Contents content `json:"contentItems"`
	Error    struct {
		Message string `json:"message"`
	} `json:"error"`

	Query  string `json:"query"`
	Path   string `json:"path"`
	Action struct {
		Type  string `json:"type"`
		Query string `json:"query"`
		URL   string `json:"url"`
	} `json:"action"`

	// Of a subagent.
	Kind      string   `json:"kind"`
	Agent     string   `json:"agentThreadId"`
	AgentPath string   `json:"agentPath"`
	Receivers []string `json:"receiverThreadIds"`
	Prompt    string   `json:"prompt"`

	// Of a call of the model's, as it is.
	Call   string          `json:"call_id"`
	Name   string          `json:"name"`
	Input  string          `json:"input"`
	Output json.RawMessage `json:"output"`
}

// content is a list of parts, some of which are words.
type content []json.RawMessage

func (c content) text() string {
	var all []string
	for _, raw := range c {
		var words string
		var part struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &words) != nil {
			_ = understood(raw, &part)
			words = part.Text
		}
		if words != "" {
			all = append(all, words)
		}
	}
	return strings.Join(all, "\n")
}

// pictures are those among the parts. Each vendor has its own way to write one.
func (c content) pictures() []Picture {
	type part struct {
		Type   string `json:"type"`
		Data   string `json:"data"`     // as in MCP, which ACP and Pi have from there
		URL    string `json:"imageUrl"` // Codex
		Source struct {
			Data string `json:"data"`
		} `json:"source"` // Claude Code
	}
	var all []Picture
	for _, raw := range c {
		var p struct {
			part
			Content part `json:"content"` // ACP has the part within another
		}
		_ = understood(raw, &p)
		one := p.part
		if one.Type == "content" {
			one = p.Content
		}
		if one.Type != "image" && one.Type != "inputImage" {
			continue
		}
		_, inURL, _ := strings.Cut(one.URL, ";base64,")
		data, err := base64.StdEncoding.DecodeString(cmp.Or(one.Data, one.Source.Data, inURL))
		if err != nil {
			data = nil
		}
		all = append(all, Picture{Data: data})
	}
	return all
}

// liveTurn returns the active turn key for streaming notifications.
func (s *codexSession) liveTurn(agent, turnID string) string {
	if agent == "" && turnID != s.Running {
		return ""
	}
	return s.turnOf(agent)
}

// item takes in a step; over says that it has ended.
func (s *codexSession) item(agent string, it *codexItem, over bool) {
	if !over && it.Type == "agentMessage" && it.ID != "" {
		if s.phases == nil {
			s.phases = map[string]string{}
		}
		s.phases[it.ID] = it.Phase
	}
	if over && it.ID != "" {
		delete(s.phases, it.ID)
		delete(s.hasSummary, it.ID)
	}
	step, known := s.told(it)
	step.Key, step.Parent = it.ID, agent
	if o, ok := s.Background[it.ID]; ok && over {
		delete(s.Background, it.ID)
		s.settled(&step)
		s.tell(Did{o.Turn, step})
		s.live(Live{Turn: o.Turn, Key: it.ID, Clear: true})
		return
	}
	if it.Type == "contextCompaction" && agent == "" && (!over || !s.Guessed) {
		// Before its end it tells what is left.
		s.shortened()
	}
	turn := s.turnOf(agent)
	if turn == "" {
		return
	}
	if !known {
		switch {
		case it.Type == "userMessage" && agent == "":
			s.took(it.Client)
		case it.Type == "subAgentActivity" && it.Kind == "started" && !over:
			s.agent(it.Agent, func(a *codexAgent) { a.Name, a.Parent = path.Base(it.AgentPath), agent })
		case it.Type == "collabAgentToolCall" && it.Tool == "spawnAgent" && over:
			for _, id := range it.Receivers {
				s.agent(id, func(a *codexAgent) { a.Prompt, a.Parent = it.Prompt, agent })
			}
		case (it.Type == "agentMessage" || it.Type == "plan") && over && it.Phase != "commentary":
			s.hold(agent, turn, it.ID, "", it.Text)
			if agent == "" && strings.TrimSpace(it.Text) != "" {
				// Keep the final reply visible until turn/completed or another step turns it into Words.
				s.live(Live{Turn: turn, Key: it.ID, Kind: LiveReply, Text: it.Text, Replace: true})
			} else if it.ID != "" {
				s.live(Live{Turn: turn, Key: it.ID, Clear: true})
			}
		}
		return
	}
	switch o := s.step(it.ID); {
	case step.State != Running && !over, strings.TrimSpace(step.Text) == "" && (step.Kind == Words || step.Kind == Thought):
		// What is told of in one piece.
		if over && it.ID != "" {
			s.live(Live{Turn: turn, Key: it.ID, Clear: true})
		}
	case !over && o == nil:
		s.words(agent)
		next := open{Turn: turn, Step: step, Task: it.Process}
		if len(s.Raw) == 1 && agent == "" {
			for _, wait := range s.Raw {
				next.Message = wait.Call
			}
		}
		s.start(next)
	case over && o == nil:
		s.words(agent)
		s.tell(Did{turn, step})
		s.live(Live{Turn: turn, Key: it.ID, Clear: true})
	case over:
		if slices.Contains(s.Kill, it.ID) {
			step.State = Stopped
		}
		s.end(it.ID, step.State, func(to *Step) { *to = step })
	}
}

// told is an item as a step, when it is one that is told of as it comes.
func (s *codexSession) told(it *codexItem) (Step, bool) {
	state, ok := map[string]State{"inProgress": Running, "failed": Failed, "declined": Stopped}[it.Status]
	if !ok {
		state = Done
	}
	switch it.Type {
	case "agentMessage":
		return Step{Kind: Words, State: Done, Text: it.Text}, it.Phase == "commentary"
	case "reasoning":
		text := strings.Join(it.Summary, "\n\n")
		return Step{Kind: Thought, State: Done, Text: cmp.Or(text, it.Content.text())}, true
	case "contextCompaction":
		return Step{Kind: Compact, State: Done}, true
	case "commandExecution":
		return codexRan(it, state), true
	case "fileChange":
		step := Step{Kind: Edit, State: state}
		for _, c := range it.Changes {
			switch c.Kind.Type {
			case "add":
				step.Files = append(step.Files, file(c.Path, "", "create", replaced("", c.Diff)))
			case "delete":
				step.Files = append(step.Files, file(c.Path, "", "delete", replaced(c.Diff, "")))
			default:
				from, diff := "", c.Diff
				if c.Kind.To != "" {
					from, c.Path = c.Path, c.Kind.To
					diff = strings.TrimSuffix(diff, "\n\nMoved to: "+c.Path)
				}
				step.Files = append(step.Files, file(c.Path, from, "change", diff))
			}
		}
		return step, true
	case "mcpToolCall":
		return Step{Kind: Tool, State: state, Name: s.tool(it.Server, it.Tool), Input: it.Arguments, Output: cmp.Or(it.Error.Message, it.Result.Content.text()), Pictures: it.Result.Content.pictures()}, true
	case "dynamicToolCall":
		return Step{Kind: Tool, State: state, Name: it.Tool, Input: it.Arguments, Output: it.Contents.text(), Pictures: it.Contents.pictures()}, true
	case "imageGeneration":
		return Step{Kind: Tool, State: state, Name: "image"}, true
	case "webSearch":
		// It has no status, and what it looks for only at its end.
		return Step{Kind: Web, State: Done, Name: cmp.Or(it.Action.Type, "search"), Detail: cmp.Or(it.Action.Query, it.Action.URL, it.Query)}, true
	case "imageView":
		return Step{Kind: Look, State: Done, Name: "view", Detail: it.Path, Pictures: []Picture{{Path: it.Path}}}, true
	}
	return Step{}, false
}

// codexMost is how much of an output it keeps, its beginning and its end.
const codexMost = 1 << 20

func codexRan(it *codexItem, state State) Step {
	step := Step{Kind: Command, State: state, Command: bare(it.Command), Directory: it.Cwd, Output: it.Printed, Cut: len(it.Printed) >= codexMost}
	if it.ExitCode != nil {
		if *it.ExitCode >= 0 {
			step.ExitCode = it.ExitCode
		} else {
			step.State = Stopped // it was ended
		}
	}
	names := map[string]string{"read": "read", "listFiles": "list", "search": "search"}
	for _, a := range it.Actions {
		if names[a.Type] == "" {
			return step
		}
	}
	if len(it.Actions) == 0 {
		return step
	}
	// All of it only reads.
	a := it.Actions[0]
	step.Kind, step.Name, step.Detail = Look, names[a.Type], step.Command
	if len(it.Actions) == 1 {
		step.Detail = cmp.Or(strings.TrimSpace(a.Query+"  "+a.Path), step.Command)
	}
	if state != Failed {
		step.Output, step.Cut = "", false
	}
	return step
}

var codexShell = regexp.MustCompile(`^\S*sh -l?c (?s:(.+))$`)

// bare is a command without the shell Codex runs it with.
func bare(command string) string {
	m := codexShell.FindStringSubmatch(command)
	if m == nil {
		return command
	}
	// What it was made into is one word, quoted in one way or another.
	var out strings.Builder
	quote, in := byte(0), m[1]
	for i := 0; i < len(in); i++ {
		c := in[i]
		switch {
		case quote != 0 && c == quote:
			quote = 0
		case quote == 0 && (c == '\'' || c == '"'):
			quote = c
		case c == '\\' && i+1 < len(in) && (quote == 0 || quote == '"' && strings.IndexByte("$`\"\\\n", in[i+1]) >= 0):
			i++
			out.WriteByte(in[i])
		case quote == 0 && (c == ' ' || c == '\t' || c == '\n'):
			return command // more than one word: as it is
		default:
			out.WriteByte(c)
		}
	}
	if quote != 0 {
		return command
	}
	return out.String()
}

// codexNamed are the fields of a request that say which one it is, or are in a
// Request's own, or only offer other answers than the ones given here.
var codexNamed = []string{
	"approvalId", "availableDecisions", "command", "commandActions", "cwd", "itemId", "proposedExecpolicyAmendment",
	"proposedNetworkPolicyAmendments", "reason", "startedAtMs", "threadId", "turnId",
}

// asked takes in a request of Codex's. A yes may allow more than the command
// or the change: other permissions, a host, a directory to write to from then
// on. All of that is shown, and what cannot be is refused.
func (s *codexSession) asked(agent string, l *codexLine, line []byte) {
	p := &l.Params
	turn := s.turnOf(agent)
	ask := Request{Step: p.ItemID, Why: p.Reason}
	wait := pending{Key: l.ID, Agent: agent}
	var grants []codexGrant
	var whole struct {
		Params json.RawMessage `json:"params"`
	}
	_ = json.Unmarshal(line, &whole)
	more := beyond(whole.Params, codexNamed...)
	for name, usual := range map[string]string{"kind": `"command"`, "environmentId": `"local"`} {
		if string(more[name]) == usual {
			delete(more, name)
		}
	}
	unseen := false
	switch {
	case l.Method == "item/commandExecution/requestApproval":
		ask.Kind, ask.Command, ask.Directory = Command, bare(p.Command), p.Cwd
		if o := s.step(p.ItemID); o != nil && p.Command == "" {
			ask.Command, ask.Directory = o.Step.Command, o.Step.Directory
		}
		ask.Input, unseen = object(more), ask.Command == "" && len(more) == 0
		if len(more) == 0 {
			grants = []codexGrant{{Command: ask.Command, Directory: ask.Directory}}
			ask.Scope = ask.Command
		}
	case l.Method == "item/fileChange/requestApproval":
		ask.Kind = Edit
		if o := s.step(p.ItemID); o != nil {
			ask.Files = o.Step.Files
		}
		ask.Input, unseen = object(more), len(ask.Files) == 0
		if len(more) == 0 {
			var names []string
			for _, f := range ask.Files {
				for _, name := range []string{f.From, f.Path} {
					if name != "" {
						grants, names = append(grants, codexGrant{File: name}), append(names, name)
					}
				}
			}
			ask.Scope = strings.Join(names, "\n")
		}
	case l.Method == "item/permissions/requestApproval":
		ask.Kind, ask.Name, ask.Directory, ask.Input = Tool, "request_permissions", p.Cwd, object(more)
		wait.Form, wait.Input, unseen = "permissions", p.Permissions, !given(p.Permissions)
	case l.Method == "mcpServer/elicitation/request" && p.Meta.Kind == "mcp_tool_call":
		ask.Kind, ask.Name, ask.Input = Tool, s.tool(p.Server, p.Meta.Tool), p.Meta.Params
		ask.Scope = ask.Name
		wait.Form, grants = "tool", []codexGrant{{Server: p.Server, Tool: p.Meta.Tool}}
		if !given(p.Meta.Params) {
			ask.Why = p.Message
		}
	default:
		s.decline(turn, l)
		return
	}
	if unseen {
		s.cannot(turn, "Codex")
	}
	if turn == "" || unseen {
		s.reply(l.ID, codexAnswer(wait, false))
		return
	}
	if len(grants) > 0 && !slices.ContainsFunc(grants, func(g codexGrant) bool { return !slices.Contains(s.Grants, g) }) {
		s.reply(l.ID, codexAnswer(wait, true))
		return
	}
	for _, g := range grants {
		wait.Grants = append(wait.Grants, mustJSON(g))
	}
	s.ask(turn, ask, wait)
}

// decline answers what is no approval, but a question or something only a
// program of the vendor's own could do.
func (s *codexSession) decline(turn string, l *codexLine) {
	switch l.Method {
	case "mcpServer/elicitation/request":
		s.cannot(turn, l.Params.Server)
		s.reply(l.ID, map[string]any{"action": "decline", "content": nil})
	case "item/tool/requestUserInput":
		s.cannot(turn, "Codex")
		s.reply(l.ID, map[string]any{"answers": map[string]any{}})
	default:
		s.write(map[string]any{"id": l.ID, "error": map[string]any{"code": -32601, "message": "not supported: " + l.Method}})
	}
}

func codexProblem(info json.RawMessage) string {
	var code string
	if json.Unmarshal(info, &code) != nil {
		var http map[string]struct {
			Status int `json:"httpStatusCode"`
		}
		_ = understood(info, &http)
		for _, one := range http {
			if one.Status == 401 || one.Status == 403 {
				return ProblemSignedOut
			}
			return ProblemBusy
		}
	}
	switch {
	case code == "unauthorized":
		return ProblemSignedOut
	case code == "usageLimitExceeded", code == "sessionBudgetExceeded", strings.HasSuffix(code, "SpendLimitExceeded"):
		return ProblemLimit
	case code == "modelNotFound":
		return ProblemModel
	case code == "rateLimitExceeded", code == "serverOverloaded", code == "internalServerError":
		return ProblemBusy
	}
	return ProblemOther
}

type codexConfig struct {
	Model  string `json:"model"`
	Effort string `json:"model_reasoning_effort"`
	// Shorter is a number of tokens, of what Scope says.
	Shorter int64  `json:"model_auto_compact_token_limit"`
	Scope   string `json:"model_auto_compact_token_limit_scope"`
}

type codexModel struct {
	Model   string `json:"model"`
	Name    string `json:"displayName"`
	Hidden  bool   `json:"hidden"`
	Default bool   `json:"isDefault"`
	Effort  string `json:"defaultReasoningEffort"`
	Efforts []struct {
		Effort string `json:"reasoningEffort"`
	} `json:"supportedReasoningEfforts"`
}

func (m codexModel) efforts() []string {
	var all []string
	for _, e := range m.Efforts {
		all = append(all, e.Effort)
	}
	return all
}

const (
	codexThere  = "command -v codex >/dev/null || exit 127\n"
	codexLimits = "account/rateLimits/read"
)

// codexAsk is what app-server is asked for each of the methods, with "look-" and a
// number as the id.
func codexAsk(methods ...string) string {
	var ask bytes.Buffer
	lines := codexHello()
	for i, method := range methods {
		params := map[string]any{}
		if method == codexLimits {
			params = nil // it takes none
		}
		lines = append(lines, map[string]any{"id": "look-" + strconv.Itoa(i), "method": method, "params": params})
	}
	for _, line := range lines {
		ask.Write(append(mustJSON(line), '\n'))
	}
	return ask.String()
}

func (codex) Look(run Run) (Standing, error) {
	out, code, err := run(codexThere+"codex --version 2>/dev/null\n"+answers("codex app-server", 3), codexAsk("account/read", "config/read", "model/list"))
	if err != nil {
		return Standing{}, fmt.Errorf("ask Codex how it stands: %w", err)
	}
	if code == 127 {
		return Standing{}, nil
	}
	st := Standing{Installed: true}
	first, _, _ := strings.Cut(out, "\n")
	st.Version = versionIn(first)
	var config codexConfig
	for line := range strings.Lines(out) {
		var l struct {
			ID     string `json:"id"`
			Result struct {
				Account json.RawMessage `json:"account"`
				Needed  bool            `json:"requiresOpenaiAuth"`
				Config  codexConfig     `json:"config"`
				Data    []codexModel    `json:"data"`
			} `json:"result"`
		}
		if !understood([]byte(line), &l) {
			continue
		}
		switch l.ID {
		case "look-0":
			st.SignedIn = given(l.Result.Account) || !l.Result.Needed
		case "look-1":
			config = l.Result.Config
		case "look-2":
			for _, m := range l.Result.Data {
				if !m.Hidden {
					st.Models = append(st.Models, Model{ID: m.Model, Name: cmp.Or(m.Name, m.Model), Efforts: m.efforts(), Default: m.Default})
				}
				if m.Default && config.Model == "" {
					st.Model = m.Model
				}
			}
		}
	}
	st.Model, st.Effort = cmp.Or(config.Model, st.Model), config.Effort
	return st, nil
}

// codexPaid is what each kind of account pays by, of those that are known.
var codexPaid = map[string]Paid{"chatgpt": BySubscription, "apiKey": ByUse}

type codexWindow struct {
	Used    *float64 `json:"usedPercent"`
	Minutes int      `json:"windowDurationMins"`
	Resets  int64    `json:"resetsAt"`
}

func (codex) Quota(run Run) Account {
	var who struct {
		Account *struct {
			Type string `json:"type"`
			Plan string `json:"planType"`
		} `json:"account"`
		Needed bool `json:"requiresOpenaiAuth"`
	}
	there, why := codexTold(run, "account/read", &who)
	a := Account{Installed: there, Failure: why}
	switch {
	case !there || why != "":
		return a
	case who.Account == nil:
		// With another provider in its configuration it needs no account.
		if a.SignedIn = !who.Needed; a.SignedIn {
			a.Unknown = ReasonNoWay
		}
		return a
	}
	a.SignedIn, a.Paid = true, codexPaid[who.Account.Type]
	if a.Paid == ByUse {
		return a
	}
	a.Plan = who.Account.Plan
	var limits struct {
		Limits struct {
			First  *codexWindow `json:"primary"`
			Second *codexWindow `json:"secondary"`
		} `json:"rateLimits"`
	}
	_, why = codexTold(run, codexLimits, &limits)
	for _, w := range []*codexWindow{limits.Limits.First, limits.Limits.Second} {
		if w == nil {
			continue
		}
		var resets time.Time
		if w.Resets > 0 {
			resets = time.Unix(w.Resets, 0)
		}
		a.count("", w.Minutes, w.Used, resets)
	}
	return a.counted(why)
}

// codexTold asks app-server for one thing, and says whether there is a Codex and why
// there was no answer.
func codexTold(run Run, method string, v any) (there bool, why Reason) {
	out, code, err := run(codexThere+answers("codex app-server", 1), codexAsk(method))
	if err != nil {
		return true, reasonIn(err.Error())
	}
	if code == 127 {
		return false, ""
	}
	for line := range strings.Lines(out) {
		var l struct {
			ID     string          `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		switch {
		case !understood([]byte(line), &l) || l.ID != "look-0":
		case l.Error.Message != "":
			return true, reasonIn(l.Error.Message)
		case understood(l.Result, v):
			return true, ""
		}
	}
	return true, ReasonOther
}
