package driver

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Claude is Claude Code, as `claude -p` with a JSON value on each line both
// ways.
func Claude() Driver { return claude{} }

type claude struct{}

// claudeOutside are tools nobody could make use of here: a question needs an
// answer in a form there is none for, and the two others wake a program that
// may not be running any more by then.
const claudeOutside = "AskUserQuestion,CronCreate,ScheduleWakeup"

func (claude) Command(o Open, errors string) string {
	var run strings.Builder
	run.WriteString("exec claude -p --input-format stream-json --output-format stream-json --verbose" +
		" --include-partial-messages --replay-user-messages --forward-subagent-text --permission-prompt-tool stdio --disallowedTools " + claudeOutside)
	if o.Session != "" {
		run.WriteString(" --resume " + quoted(o.Session))
	}
	if o.Instructions != "" {
		run.WriteString(" --append-system-prompt " + quoted(o.Instructions))
	}
	var rules []string
	for _, g := range o.Grants {
		var rule string
		if json.Unmarshal(g, &rule) == nil {
			rules = append(rules, rule)
		}
	}
	if o.Given != "" {
		// Two slashes begin a path from the root.
		rules = append(rules, claudeRule{"Read", "/" + o.Given + "/**"}.written())
	}
	if o.Tools != nil {
		// Besides the user's own servers. Without alwaysLoad the model would
		// have to search for the tools before it knows of them.
		run.WriteString(" --mcp-config " + quoted(string(mustJSON(map[string]any{"mcpServers": map[string]any{
			o.Tools.Name: map[string]any{"type": "stdio", "command": o.Tools.Command[0], "args": o.Tools.Command[1:], "alwaysLoad": true},
		}}))))
		for _, name := range o.Tools.Has {
			rules = append(rules, "mcp__"+o.Tools.Name+"__"+name)
		}
	}
	settings := map[string]any{}
	if len(rules) > 0 {
		settings["permissions"] = map[string]any{"allow": rules}
	}
	switch o.Connectors {
	case ConnectorsOff:
		settings["disableClaudeAiConnectors"] = true
	case ConnectorsOn:
		// In the environment of the process it would not do: what the user's
		// settings have there goes before that, and these go before both. Settings
		// that turn them off win against this all the same.
		settings["env"] = map[string]any{"ENABLE_CLAUDEAI_MCP_SERVERS": "true"}
	}
	if len(settings) > 0 {
		run.WriteString(" --settings " + quoted(string(mustJSON(settings))))
	}
	// Being free of approvals is chosen for a turn, but has to be possible
	// from the start. With this option it does not start at all as root.
	return "exec 2>" + errors + "\n" +
		`free=--allow-dangerously-skip-permissions; [ "$(id -u)" = 0 ] && free=` + "\n" +
		run.String() + " $free"
}

func (claude) Begin(o Open) (Session, Result) {
	s := &claudeSession{base: begun(o), Controls: map[string]claudeControl{}, Background: map[string]open{}}
	s.Past, s.Stops = s.Stops, nil
	s.control("initialize", "", map[string]any{"subtype": "initialize"})
	s.control("settings", "", map[string]any{"subtype": "get_settings"})
	return s, s.take()
}

func (claude) Load(state json.RawMessage) (Session, error) {
	s := &claudeSession{}
	if err := json.Unmarshal(state, s); err != nil {
		return nil, fmt.Errorf("read a session of Claude Code: %w", err)
	}
	return s, nil
}

type claudeSession struct {
	base

	// Ready says that it told its settings. Model and Mode are those of its
	// configuration, Applied what holds now.
	Ready       bool
	Model, Mode string
	Applied     Settings
	// Controls are the requests to it that it has not answered.
	Controls map[string]claudeControl
	// Lives says that it tells of an input as soon as it arrives. Older ones
	// only do when a turn takes it in.
	Lives bool
	// Fresh says that a turn begins: an input that comes back without that is
	// one it knew already.
	Fresh bool
	// Failure is why its last call to a model failed.
	Failure *Problem
	// Background are the commands it does not wait for, by task, and Listed all
	// that goes on there.
	Background map[string]open
	Listed     []string
	// Rested are the subagents that have ended, the latest last. Any of them may go
	// on: when a command that it left in the background has ended, or because it is
	// spoken to again.
	Rested []open
	// Past is what the user ended in another process. Of what they end in this one
	// it tells its model by itself, with what that hears next.
	Past []string
	// Measuring is the request for where its conversation is made shorter that it
	// has not answered. Nothing waits for that, and an older one may never answer.
	// Measured is the turn in which it was asked last.
	Measuring, Measured string
	// Todo is its list, where it changes one entry at a time.
	Todo []claudeTodo
	// Compaction is the input that has it make the conversation shorter, and Went what
	// it said of how that went, and why.
	Compaction string
	Went, Why  string

	// Ephemeral streaming trackers for --include-partial-messages, not persisted.
	liveMsg   map[string]string
	liveBlock map[claudeBlockKey]LiveKind
}

type claudeBlockKey struct {
	parent string
	index  int
}

type claudeControl struct{ What, Value string }

type claudeTodo struct {
	ID string
	Item
}

func (s *claudeSession) MarshalJSON() ([]byte, error) {
	type plain claudeSession
	return json.Marshal((*plain)(s))
}

// control sends a request about the program itself.
func (s *claudeSession) control(what, value string, request map[string]any) {
	id := s.id()
	s.Controls[id] = claudeControl{what, value}
	s.write(map[string]any{"type": "control_request", "request_id": id, "request": request})
}

func (s *claudeSession) Say(in Input, st Settings) Result {
	if s.Lost || s.known(in.ID) {
		return Result{}
	}
	s.Settings = st
	s.Waiting = append(s.Waiting, in)
	if !s.Stopping && (s.Turn != "" || len(s.Written) > 0) {
		s.give()
	}
	s.next()
	return s.take()
}

// give writes what waits.
func (s *claudeSession) give() {
	if s.shortening() {
		return
	}
	for _, in := range s.Waiting {
		if strings.HasPrefix(in.Text, "/") {
			in.Text = " " + in.Text // else it is a command of the program's: /clear
		}
		if len(s.Past) > 0 {
			now := s.Stops
			s.Stops, s.Past = s.Past, nil
			in.Text = s.informing(in.Text)
			s.Stops = now
		}
		s.Written = append(s.Written, written{Input: Input{ID: in.ID}})
		s.write(map[string]any{
			"type": "user", "uuid": in.ID, "parent_tool_use_id": nil,
			"message": map[string]any{"role": "user", "content": in.Text},
		})
	}
	s.Waiting = nil
}

// next has the settings applied that are wanted, and once they are, gives what
// waits. They hold for the turns it begins by itself too.
func (s *claudeSession) next() {
	if !s.Ready || s.Lost || s.Turn != "" || len(s.Controls) > 0 || len(s.Written) > 0 || s.shortening() {
		return
	}
	if want := s.Settings.Model; want != s.Applied.Model {
		// Without a model it takes the vendor's advice, not its
		// configuration's.
		s.control("model", want, map[string]any{"subtype": "set_model", "model": cmp.Or(want, s.Model, "default")})
	}
	if want := s.Settings.Effort; want != s.Applied.Effort {
		var level any // null is its configuration's
		if want != "" {
			level = want
		}
		s.control("effort", want, map[string]any{"subtype": "apply_flag_settings", "settings": map[string]any{"effortLevel": level}})
	}
	if want := s.Settings.Free; want != s.Applied.Free {
		mode := cmp.Or(s.Mode, "default")
		if want {
			mode = claudeFree
		}
		s.control("mode", strconv.FormatBool(want), map[string]any{"subtype": "set_permission_mode", "mode": mode})
	}
	if len(s.Controls) > 0 {
		return
	}
	if s.Short == shorterWanted {
		s.Short, s.Compaction, s.Went, s.Why = shorterAsked, s.id(), "", ""
		s.write(map[string]any{
			"type": "user", "uuid": s.Compaction, "parent_tool_use_id": nil,
			"message": map[string]any{"role": "user", "content": "/compact"},
		})
		return
	}
	s.give()
}

const claudeFree = "bypassPermissions"

func (s *claudeSession) Compact() Result {
	s.wantsShorter()
	s.next()
	return s.take()
}

func (s *claudeSession) Settle(st Settings) Result {
	s.Settings = st
	s.next()
	return s.take()
}

func (s *claudeSession) Stop() Result {
	busy := s.Turn != "" && !s.Stopping || s.Turn == "" && (len(s.Written) > 0 || len(s.Open) > 0)
	if halts := s.halts(); (busy || halts) && !s.Lost {
		// It ends subagents too, and tells the model of all of it.
		s.Stopping = s.Turn != ""
		s.interrupt()
	}
	return s.take()
}

func (s *claudeSession) interrupt() {
	s.control("interrupt", "", map[string]any{"subtype": "interrupt"})
}

func (s *claudeSession) Tasks() []Task {
	var out []Task
	for _, o := range s.Open {
		if o.Step.Kind == Agent {
			out = append(out, Task{o.Turn, o.Step.Key, o.Task != ""})
		}
	}
	for _, task := range slices.Sorted(maps.Keys(s.Background)) {
		o := s.Background[task]
		out = append(out, Task{o.Turn, o.Step.Key, true})
	}
	return out
}

var claudeName = regexp.MustCompile(`^[\w-]+$`)

// Printing goes by what Claude Code does and documents nowhere: what a command prints goes
// to a file called like its task, in a directory called like the conversation. It tells of
// the task as soon as a command has run for a few seconds, and of one in the background at
// once. Should that change, one sees the output at the end, as of a quick command.
func (s *claudeSession) Printing() []Printing {
	var out []Printing
	add := func(o open, task string) {
		if o.Step.Kind == Command && claudeName.MatchString(task) && claudeName.MatchString(s.Name) {
			out = append(out, Printing{o.Turn, o.Step.Parent, o.Step.Key,
				`ls "${CLAUDE_CODE_TMPDIR:-/tmp}/claude-$(id -u)"/*/` + s.Name + `/tasks/` + task + `.output`})
		}
	}
	for _, o := range s.Open {
		add(o, o.Task)
	}
	for _, task := range slices.Sorted(maps.Keys(s.Background)) {
		add(s.Background[task], task)
	}
	return out
}

// task is one of Tasks, with the vendor's name for it.
func (s *claudeSession) task(key string) (o open, task string) {
	for task, o := range s.Background {
		if o.Step.Key == key {
			return o, task
		}
	}
	if o := s.step(key); o != nil && o.Step.Kind == Agent {
		return *o, o.Task
	}
	return open{}, ""
}

func (s *claudeSession) End(key string) Result {
	if _, task := s.task(key); task != "" && !s.Lost {
		s.ends(key)
		s.control("end", key, map[string]any{"subtype": "stop_task", "task_id": task})
	}
	return s.take()
}

func (s *claudeSession) Untold() []string { return append(slices.Clone(s.Past), s.Stops...) }

func (s *claudeSession) Answer(request string, d Decision) Result {
	p, ok := s.answer(request)
	if !ok {
		return Result{}
	}
	answer := map[string]any{"behavior": "allow", "updatedInput": p.Input}
	switch {
	case d.How == Deny:
		answer = map[string]any{"behavior": "deny", "message": s.refusal(d)}
	case d.How == ApproveRoom && len(p.Grants) > 0:
		// What it suggests is to be written into the configuration. This holds
		// for as long as the process, and comes again with the next one.
		var rules []claudeRule
		for _, g := range p.Grants {
			var r claudeRule
			_ = json.Unmarshal(g, &r)
			rules = append(rules, r)
			s.tell(Granted{mustJSON(r.written())})
		}
		answer["updatedPermissions"] = []any{map[string]any{"type": "addRules", "rules": rules, "behavior": "allow", "destination": "session"}}
	}
	s.reply(p.Key, answer)
	return s.take()
}

func (s *claudeSession) reply(key json.RawMessage, answer any) {
	s.write(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": key, "response": answer}})
}

func (s *claudeSession) Ended(errors string) Result {
	s.gone(errors)
	s.lost(s.Background)
	s.Listed, s.Background, s.Controls = nil, nil, nil
	return s.take()
}

func (s *claudeSession) Busy() bool {
	return s.Turn != "" || s.Short != "" || len(s.Written)+len(s.Waiting)+len(s.Open)+len(s.Requests)+len(s.Listed) > 0
}

func (s *claudeSession) Unanswered() bool {
	return !s.Lost && (len(s.Controls) > 0 || s.Short == shorterAsked && (s.Turn == "" || s.Lives) || slices.ContainsFunc(s.Written, func(in written) bool {
		return !in.Arrived && (s.Turn == "" || s.Lives)
	}))
}

// claudeRule is what it lets through without asking.
type claudeRule struct {
	Tool    string `json:"toolName"`
	Content string `json:"ruleContent,omitempty"`
}

var claudeEscape = strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`)

// written is the rule as its settings have it.
func (r claudeRule) written() string {
	if r.Content == "" {
		return r.Tool
	}
	return r.Tool + "(" + claudeEscape.Replace(r.Content) + ")"
}

type claudeLine struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	UUID    string `json:"uuid"`
	Session string `json:"session_id"`
	Parent  string `json:"parent_tool_use_id"`

	Replay  bool `json:"isReplay"`
	Message struct {
		ID      string          `json:"id"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
		Usage   struct {
			Input   int64 `json:"input_tokens"`
			Written int64 `json:"cache_creation_input_tokens"`
			Read    int64 `json:"cache_read_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
	Rich json.RawMessage `json:"tool_use_result"`
	Meta []struct {
		ID     string `json:"id"`
		NotRun string `json:"non_execution_kind"`
	} `json:"tool_result_meta"`

	// Of an answer that is an error of the vendor's.
	Error    string `json:"error"`
	APIError bool   `json:"is_api_error_message"`

	// Of a result.
	IsError  bool     `json:"is_error"`
	Errors   []string `json:"errors"`
	Result   string   `json:"result"`
	Reason   string   `json:"terminal_reason"`
	NotBegun string   `json:"startup_failure_reason"`
	Inputs   []string `json:"user_message_uuids"`

	// Of an input's way.
	Input string `json:"command_uuid"`
	State string `json:"state"`

	// Of its status: how it went that the conversation was made shorter, and why.
	Went string `json:"compact_result"`
	Why  string `json:"compact_error"`

	// Of something in the background.
	Task    string `json:"task_id"`
	Tool    string `json:"tool_use_id"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
	File    string `json:"output_file"`
	Tasks   []struct {
		ID string `json:"task_id"`
	} `json:"tasks"`

	// Of --include-partial-messages stream_event lines.
	Event *struct {
		Type    string `json:"type"`
		Index   int    `json:"index"`
		Message struct {
			ID string `json:"id"`
		} `json:"message"`
		Block struct {
			Type string `json:"type"`
		} `json:"content_block"`
		Delta struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
		} `json:"delta"`
	} `json:"event"`

	RequestID string `json:"request_id"`
	Request   struct {
		Subtype     string          `json:"subtype"`
		Tool        string          `json:"tool_name"`
		Input       json.RawMessage `json:"input"`
		ToolUse     string          `json:"tool_use_id"`
		Description string          `json:"description"`
		Reason      string          `json:"decision_reason"`
		Blocked     string          `json:"blocked_path"`
		Server      string          `json:"mcp_server_name"`
		Suggestions []struct {
			Type     string       `json:"type"`
			Behavior string       `json:"behavior"`
			Rules    []claudeRule `json:"rules"`
		} `json:"permission_suggestions"`
	} `json:"request"`
	Response struct {
		Subtype   string          `json:"subtype"`
		RequestID string          `json:"request_id"`
		Error     string          `json:"error"`
		Code      string          `json:"error_code"`
		Response  json.RawMessage `json:"response"`
	} `json:"response"`
}

func (s *claudeSession) Line(line []byte) Result {
	var l claudeLine
	if s.Lost || !understood(line, &l) {
		return Result{}
	}
	if l.Session != "" {
		s.Name = l.Session
	}
	switch l.Type {
	case "control_response":
		s.answered(&l)
	case "control_request":
		s.asked(&l)
	case "control_cancel_request":
		key := mustJSON(l.RequestID)
		for _, p := range s.Requests {
			if string(p.Key) == string(key) {
				s.withdraw(p.ID)
				break
			}
		}
	case "command_lifecycle":
		s.moved(&l)
	case "system":
		s.system(&l)
	case "stream_event":
		s.streamed(&l)
	case "assistant":
		s.assistant(&l)
	case "user":
		if l.Replay {
			s.came(l.UUID)
		} else {
			s.used(&l)
		}
	case "result":
		s.result(&l)
	}
	return s.take()
}

// answered takes in the answer to a request about the program itself.
func (s *claudeSession) answered(l *claudeLine) {
	if id := l.Response.RequestID; id != "" && id == s.Measuring {
		s.Measuring = ""
		s.limited(l.Response.Response)
		return
	}
	c, ok := s.Controls[l.Response.RequestID]
	if !ok {
		return
	}
	delete(s.Controls, l.Response.RequestID)
	if l.Response.Subtype == "error" {
		p := Problem{Kind: ProblemOther, Detail: l.Response.Error}
		switch c.What {
		case "model":
			p.Kind = ProblemModel
			if l.Response.Code == "check_failed" {
				p.Kind = ProblemBusy // it could not find out
			}
		case "mode":
			p.Kind = ProblemNotFree
		case "end":
			if o, task := s.task(c.Value); task != "" {
				s.resisted(o)
			}
			s.ready()
			return
		case "effort":
		default:
			// An older one may not know the request. What it does not tell of
			// its configuration is taken to be as it comes.
			s.ready()
			return
		}
		s.refuse(p)
		return
	}
	switch c.What {
	case "settings":
		var is struct {
			Effective claudeSettings `json:"effective"`
		}
		_ = understood(l.Response.Response, &is)
		s.Model, s.Mode = is.Effective.Model, is.Effective.Permissions.Mode
	case "model":
		s.Applied.Model = c.Value
	case "effort":
		s.Applied.Effort = c.Value
	case "mode":
		s.Applied.Free = c.Value == "true"
	case "end":
		// It may tell nothing more of it.
		if o, task := s.task(c.Value); s.Background[task].Turn != "" {
			delete(s.Background, task)
			o.Step.State = Stopped
			s.settled(&o.Step)
			s.tell(Did{o.Turn, o.Step})
		} else {
			s.end(c.Value, Stopped, nil)
		}
	}
	s.ready()
}

// measure asks how long the conversation is and where it is made shorter, which asks
// no model.
func (s *claudeSession) measure() {
	s.Measuring, s.Measured = s.id(), s.Turn
	s.write(map[string]any{"type": "control_request", "request_id": s.Measuring, "request": map[string]any{"subtype": "get_context_usage"}})
}

// limited takes in the answer to that. What a call to the model had since says better
// how long it is.
func (s *claudeSession) limited(answer json.RawMessage) {
	var is struct {
		Tokens int64 `json:"totalTokens"`
		Window int64 `json:"maxTokens"`
		Limit  int64 `json:"autoCompactThreshold"`
		Auto   bool  `json:"isAutoCompactEnabled"`
	}
	if !understood(answer, &is) || is.Window <= 0 {
		return // an older one does not know the request
	}
	if s.Length != nil && s.Length.Tokens > 0 {
		is.Tokens = s.Length.Tokens
	}
	if !is.Auto {
		is.Limit = 0
	}
	s.measured(Context{is.Tokens, is.Window, is.Limit})
}

func (s *claudeSession) ready() {
	s.Ready = s.Ready || len(s.Controls) == 0
	s.next()
}

type claudeSettings struct {
	Model       string `json:"model"`
	Permissions struct {
		Mode    string `json:"defaultMode"`
		NotFree string `json:"disableBypassPermissionsMode"`
	} `json:"permissions"`
}

// moved tells how far an input came.
func (s *claudeSession) moved(l *claudeLine) {
	s.Lives = true
	if s.Compaction != "" && l.Input == s.Compaction {
		s.compacting()
		return
	}
	i := s.input(l.Input)
	if i < 0 {
		return
	}
	s.Written[i].Arrived = true
	if s.Turn == "" && (l.State == "completed" || l.State == "cancelled") {
		// It is done with it, and never took it into a turn.
		s.Written = slices.Delete(s.Written, i, i+1)
		s.before(l.Input)
		s.next()
	}
}

func (s *claudeSession) input(id string) int {
	return slices.IndexFunc(s.Written, func(in written) bool { return in.ID == id })
}

// came tells that a turn took in an input. One that the conversation had
// before comes back as well, but no turn begins for it.
func (s *claudeSession) came(id string) {
	i := s.input(id)
	if i < 0 {
		return
	}
	s.Written = slices.Delete(s.Written, i, i+1)
	if s.Turn == "" && !s.Fresh {
		s.before(id)
		s.next()
		return
	}
	if s.Turn == "" {
		s.begin(false)
	}
	s.words("")
	s.heard(id, s.Turn)
	s.give() // whatever waited for its turn goes into this one
}

func (s *claudeSession) system(l *claudeLine) {
	switch l.Subtype {
	case "init":
		if s.Fresh = true; !s.shortening() {
			s.Stops = nil // with that no model has heard of them
		}
	case "status":
		if !s.shortening() || s.Turn != "" {
			return // it does so by itself in a turn, too
		}
		if l.Status == "compacting" {
			s.compacting()
			if s.Halting {
				s.interrupt() // the word to stop may have come before it began
			}
		}
		if l.Went != "" {
			s.Went, s.Why = l.Went, l.Why
		}
	case "compact_boundary":
		if l.Parent == "" {
			// What it says itself is left leaves out much of it.
			s.shortened()
			s.measure()
		}
		if s.Turn != "" && l.Parent == "" {
			s.words("")
			s.tell(Did{s.Turn, Step{Key: cmp.Or(l.UUID, s.id()), Kind: Compact, State: Done}})
		}
	case "task_started":
		// One that goes on is known by its task: the tool may be the one that it was
		// spoken to with.
		if i := slices.IndexFunc(s.Rested, func(o open) bool { return o.Task == l.Task }); i >= 0 {
			s.goesOn(i)
		} else if o := s.step(l.Tool); o != nil {
			o.Task = l.Task
		}
	case "background_tasks_changed":
		s.Listed = nil
		for _, t := range l.Tasks {
			s.Listed = append(s.Listed, t.ID)
		}
	case "task_notification":
		s.finished(l)
	}
}

// mostRested is how many subagents that have ended are remembered.
const mostRested = 50

// rests ends a subagent, which may go on later.
func (s *claudeSession) rests(o open, state State, change func(*Step)) {
	s.end(o.Step.Key, state, func(step *Step) {
		change(step)
		if o.Task != "" {
			o.Step = *step
			s.Rested = append(s.Rested, o)
			s.Rested = s.Rested[max(0, len(s.Rested)-mostRested):]
		}
	})
}

// goesOn begins a subagent again that had ended. What it does then names the tool
// that it was made with, and what it reported before becomes one of the things that
// it said.
func (s *claudeSession) goesOn(i int) {
	o := s.Rested[i]
	s.Rested = slices.Delete(s.Rested, i, i+1)
	if o.Step.Output != "" {
		s.tell(Did{o.Turn, Step{Key: s.id(), Parent: o.Step.Key, Kind: Words, State: Done, Text: o.Step.Output}})
	}
	o.Apart, o.Step.State, o.Step.Output = true, Running, ""
	s.start(o)
}

// finished tells of the end of something in the background.
func (s *claudeSession) finished(l *claudeLine) {
	state := map[string]State{"completed": Done, "stopped": Stopped}[l.Status]
	if state == "" {
		state = Failed
	}
	if o, ok := s.Background[l.Task]; ok {
		delete(s.Background, l.Task)
		o.Step.State = state
		if m := claudeExit.FindStringSubmatch(l.Summary); m != nil && state != Stopped {
			code, _ := strconv.Atoi(m[1])
			o.Step.ExitCode = &code
		}
		if l.File != "" {
			o.Step.Cut, o.Step.More = true, l.File
		}
		s.settled(&o.Step)
		s.tell(Did{o.Turn, o.Step})
		return
	}
	i := slices.IndexFunc(s.Open, func(o open) bool { return o.Apart && (o.Task != "" && o.Task == l.Task || o.Step.Key == l.Tool) })
	if i < 0 {
		return // somebody waits for it, and gets its report
	}
	s.rests(s.Open[i], state, func(step *Step) {
		if state != Stopped {
			step.Output = l.Summary
		}
	})
}

var (
	claudeExit    = regexp.MustCompile(`\bexit code (\d+)`)
	claudeFailed  = regexp.MustCompile(`^Exit code (\d+)\n?`)
	claudeShorter = regexp.MustCompile(`\[\d+ characters truncated\]`)
)

type claudeBlock struct {
	Type     string          `json:"type"`
	ID       string          `json:"id"`
	Text     string          `json:"text"`
	Thinking string          `json:"thinking"`
	Name     string          `json:"name"`
	Input    json.RawMessage `json:"input"`
	ToolUse  string          `json:"tool_use_id"`
	IsError  bool            `json:"is_error"`
	Content  json.RawMessage `json:"content"`
}

// streamed handles ephemeral partial message chunks from --include-partial-messages.
func (s *claudeSession) streamed(l *claudeLine) {
	ev := l.Event
	if ev == nil {
		return
	}
	turn := s.turnOf(l.Parent)
	if turn == "" {
		return
	}
	if s.liveMsg == nil {
		s.liveMsg = map[string]string{}
	}
	if s.liveBlock == nil {
		s.liveBlock = map[claudeBlockKey]LiveKind{}
	}
	switch ev.Type {
	case "message_start":
		if ev.Message.ID != "" {
			s.liveMsg[l.Parent] = ev.Message.ID
		}
	case "content_block_start":
		bk := claudeBlockKey{l.Parent, ev.Index}
		switch ev.Block.Type {
		case "thinking":
			s.liveBlock[bk] = LiveThought
		case "text":
			if l.Parent == "" {
				s.liveBlock[bk] = LiveReply
			} else {
				s.liveBlock[bk] = LiveWords
			}
		}
	case "content_block_delta":
		bk := claudeBlockKey{l.Parent, ev.Index}
		key := cmp.Or(s.liveMsg[l.Parent], "live") + ":" + strconv.Itoa(ev.Index)
		switch ev.Delta.Type {
		case "thinking_delta":
			if ev.Delta.Thinking != "" {
				s.live(Live{Turn: turn, Parent: l.Parent, Key: key, Kind: LiveThought, Text: ev.Delta.Thinking})
			}
		case "text_delta":
			if ev.Delta.Text != "" {
				kind := s.liveBlock[bk]
				if kind == "" {
					if l.Parent == "" {
						kind = LiveReply
					} else {
						kind = LiveWords
					}
				}
				s.live(Live{Turn: turn, Parent: l.Parent, Key: key, Kind: kind, Text: ev.Delta.Text})
			}
		}
	case "message_stop":
		delete(s.liveMsg, l.Parent)
		for bk := range s.liveBlock {
			if bk.parent == l.Parent {
				delete(s.liveBlock, bk)
			}
		}
	}
}

func (s *claudeSession) assistant(l *claudeLine) {
	if l.Parent == "" && s.Turn == "" && s.shortening() && l.Message.Model == claudeNobody {
		return // what it says to that is in its status
	}
	if l.Parent == "" && s.Turn == "" {
		s.begin(true) // something in the background had ended
		s.give()
	}
	turn := s.turnOf(l.Parent)
	if turn == "" {
		return
	}
	var blocks []claudeBlock
	_ = understood(l.Message.Content, &blocks)
	if l.APIError || l.Error != "" {
		if l.Parent == "" {
			s.words("")
			s.Failure = claudeProblem(l.Error, claudeText(l.Message.Content))
		}
		return
	}
	if u := l.Message.Usage; l.Parent == "" && u.Input+u.Written+u.Read > 0 {
		now := Context{Tokens: u.Input + u.Written + u.Read}
		if s.Length != nil {
			now.Window, now.Limit = s.Length.Window, s.Length.Limit
		}
		s.measured(now)
		if s.Measured != s.Turn {
			// It only knows them once the model has answered, and may be wrong
			// until the end of the turn.
			s.measure()
		}
	}
	// A tool on the vendor's own server has its result in the same message, or
	// not at all.
	for _, o := range slices.Clone(s.Open) {
		if o.Message != "" && o.Message != l.Message.ID && o.Step.Parent == l.Parent {
			s.end(o.Step.Key, Unanswered, nil)
		}
	}
	for i, b := range blocks {
		key := l.UUID + ":" + strconv.Itoa(i)
		switch {
		case b.Type == "text":
			s.hold(l.Parent, turn, key, l.Message.ID, b.Text)
			if l.Parent == "" && strings.TrimSpace(b.Text) != "" {
				// Replace streamed key with the held reply until tool_use or result settles it.
				s.live(
					Live{Turn: turn, Parent: l.Parent, Kind: LiveReply, Clear: true},
					Live{Turn: turn, Parent: l.Parent, Key: s.Held[""].Key, Kind: LiveReply, Text: s.Held[""].Text, Replace: true},
				)
			} else if l.Parent != "" {
				s.live(Live{Turn: turn, Parent: l.Parent, Kind: LiveWords, Clear: true})
			}
			continue
		case b.Type == "thinking" && strings.TrimSpace(b.Thinking) != "":
			s.words(l.Parent)
			s.tell(Did{turn, Step{Key: key, Parent: l.Parent, Kind: Thought, State: Done, Text: b.Thinking}})
			s.live(Live{Turn: turn, Parent: l.Parent, Kind: LiveThought, Clear: true})
		case b.Type == "tool_use" || b.Type == "server_tool_use":
			s.words(l.Parent)
			s.live(
				Live{Turn: turn, Parent: l.Parent, Kind: LiveThought, Clear: true},
				Live{Turn: turn, Parent: l.Parent, Kind: LiveReply, Clear: true},
				Live{Turn: turn, Parent: l.Parent, Kind: LiveWords, Clear: true},
			)
			o := open{Turn: turn, Step: s.toolStep(b.Name, b.Input)}
			o.Step.Key, o.Step.Parent, o.Step.State = b.ID, l.Parent, Running
			o.Quiet = o.Step.Kind == Plan
			if b.Type == "server_tool_use" {
				o.Message = l.Message.ID
			}
			s.start(o)
		case strings.HasSuffix(b.Type, "_tool_result"):
			var r struct {
				Type string `json:"type"`
				Code string `json:"error_code"`
			}
			_ = understood(b.Content, &r)
			state := Done
			if strings.HasSuffix(r.Type, "_error") {
				state = Failed
			}
			s.end(b.ToolUse, state, func(step *Step) { step.Output = r.Code })
		}
	}
}

// claudeNobody is the model of what the program says in the place of one.
const claudeNobody = "<synthetic>"

// claudeText is the words in content, which is a text or blocks.
func claudeText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []claudeBlock
	_ = understood(raw, &blocks)
	var all []string
	for _, b := range blocks {
		if b.Type == "text" {
			all = append(all, b.Text)
		}
	}
	return strings.Join(all, "\n")
}

type claudeInput struct {
	Command  string `json:"command"`
	File     string `json:"file_path"`
	Notebook string `json:"notebook_path"`
	Old      string `json:"old_string"`
	New      string `json:"new_string"`
	Content  string `json:"content"`
	Source   string `json:"new_source"`
	Edits    []struct {
		Old string `json:"old_string"`
		New string `json:"new_string"`
	} `json:"edits"`
	Pattern     string `json:"pattern"`
	Path        string `json:"path"`
	Query       string `json:"query"`
	URL         string `json:"url"`
	Description string `json:"description"`
	Prompt      string `json:"prompt"`
	Kind        string `json:"subagent_type"`
	Subject     string `json:"subject"`
	Task        string `json:"taskId"`
	Status      string `json:"status"`
	Todos       []struct {
		Content string `json:"content"`
		Status  string `json:"status"`
	} `json:"todos"`
}

// toolStep is the use of a tool.
func (s *claudeSession) toolStep(name string, raw json.RawMessage) Step {
	var in claudeInput
	_ = understood(raw, &in)
	switch name {
	case "Bash":
		return Step{Kind: Command, Command: in.Command}
	case "Write":
		// Whether there is a file already is known afterwards.
		return Step{Kind: Edit, Files: []File{file(in.File, "", "change", replaced("", in.Content))}}
	case "Edit", "MultiEdit":
		diff := replaced(lined(in.Old), lined(in.New))
		for _, e := range in.Edits {
			diff += replaced(lined(e.Old), lined(e.New))
		}
		return Step{Kind: Edit, Files: []File{file(in.File, "", "change", diff)}}
	case "NotebookEdit":
		return Step{Kind: Edit, Files: []File{file(in.Notebook, "", "change", replaced("", in.Source))}}
	case "Read", "NotebookRead":
		return Step{Kind: Look, Name: name, Detail: cmp.Or(in.File, in.Notebook)}
	case "Grep", "Glob", "LS":
		return Step{Kind: Look, Name: name, Detail: strings.TrimSpace(in.Pattern + "  " + in.Path)}
	case "WebSearch", "WebFetch", "web_search", "web_fetch":
		return Step{Kind: Web, Name: name, Detail: cmp.Or(in.Query, in.URL)}
	case "Agent", "Task":
		return Step{Kind: Agent, Name: cmp.Or(in.Description, in.Kind), Text: in.Prompt}
	case "TodoWrite", "TaskCreate", "TaskUpdate":
		return Step{Kind: Plan, Name: name, Input: raw}
	}
	if server, tool, ok := strings.Cut(strings.TrimPrefix(name, "mcp__"), "__"); ok && strings.HasPrefix(name, "mcp__") {
		name = s.tool(server, tool)
	}
	return Step{Kind: Tool, Name: name, Input: raw}
}

// used takes in what tools gave back.
func (s *claudeSession) used(l *claudeLine) {
	var blocks []claudeBlock
	_ = understood(l.Message.Content, &blocks)
	for _, b := range blocks {
		o := s.step(b.ToolUse)
		if b.Type != "tool_result" || o == nil {
			continue
		}
		state := Done
		if b.IsError {
			state = Failed
		}
		for _, m := range l.Meta {
			if m.ID == b.ToolUse && m.NotRun != "" {
				state = Stopped // the user refused it, or ended the turn
			}
		}
		text := claudeText(b.Content)
		var parts content
		_ = understood(b.Content, &parts)
		o.Step.Pictures = parts.pictures()
		switch o.Step.Kind {
		case Command:
			s.ran(*o, state, text, l.Rich)
		case Edit:
			s.end(b.ToolUse, state, func(step *Step) { step.edited(state, text, l.Rich) })
		case Agent:
			var r struct {
				Async   bool            `json:"isAsync"`
				ID      string          `json:"agentId"`
				Content json.RawMessage `json:"content"`
			}
			_ = understood(l.Rich, &r)
			if r.Async && state == Done {
				o.Apart, o.Task = true, cmp.Or(o.Task, r.ID)
				continue
			}
			s.rests(*o, state, func(step *Step) {
				if state != Stopped {
					step.Output = cmp.Or(claudeText(r.Content), text)
				}
			})
		case Plan:
			s.planned(*o, state, l.Rich)
		case Look, Web:
			// What it read is not told again, only why it could not.
			s.end(b.ToolUse, state, func(step *Step) {
				if state == Failed {
					step.Output = text
				}
			})
		default:
			s.end(b.ToolUse, state, func(step *Step) {
				if state != Stopped { // that is what the model is told then
					step.Output = text
				}
			})
		}
	}
}

// ran ends a command, or leaves it in the background.
func (s *claudeSession) ran(o open, state State, text string, rich json.RawMessage) {
	var r struct {
		Stdout     *string `json:"stdout"`
		Stderr     string  `json:"stderr"`
		Background string  `json:"backgroundTaskId"`
		File       string  `json:"persistedOutputPath"`
		Means      *string `json:"returnCodeInterpretation"`
	}
	_ = understood(rich, &r)
	if r.Stdout == nil && slices.Contains(s.Listed, o.Task) {
		r.Background = o.Task // of a subagent's it does not say so here
	}
	s.end(o.Step.Key, state, func(step *Step) {
		step.Cut, step.More = r.File != "" || claudeShorter.MatchString(text), r.File
		switch {
		case state == Stopped:
		case state == Failed:
			step.Output = text
			if m := claudeFailed.FindStringSubmatch(text); m != nil {
				code, _ := strconv.Atoi(m[1])
				step.ExitCode, step.Output = &code, text[len(m[0]):]
			}
		case r.Background != "":
			o.Step = *step
			s.Background[r.Background] = o
		case r.Stdout == nil:
			step.Output = text // of a subagent's it tells no more
		default:
			step.Output = *r.Stdout
			if r.Stderr != "" {
				step.Output = lined(step.Output) + r.Stderr
			}
			if r.Means == nil { // else it was not zero, and is not told
				step.ExitCode = new(int)
			}
		}
	})
}

// edited puts in what really changed.
func (step *Step) edited(state State, text string, rich json.RawMessage) {
	if state == Failed {
		step.Output = text
	}
	var r struct {
		Type    string `json:"type"`
		Path    string `json:"filePath"`
		Content string `json:"content"`
		Patch   []struct {
			OldStart int      `json:"oldStart"`
			OldLines int      `json:"oldLines"`
			NewStart int      `json:"newStart"`
			NewLines int      `json:"newLines"`
			Lines    []string `json:"lines"`
		} `json:"structuredPatch"`
	}
	if state != Done || !understood(rich, &r) || r.Path == "" {
		return
	}
	if r.Type == "create" {
		step.Files = []File{file(r.Path, "", "create", replaced("", r.Content))}
		return
	}
	var diff strings.Builder
	for _, h := range r.Patch {
		fmt.Fprintf(&diff, "@@ -%d,%d +%d,%d @@\n", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
		for _, line := range h.Lines {
			diff.WriteString(line + "\n")
		}
	}
	step.Files = []File{file(r.Path, "", "change", diff.String())}
}

// planned tells of its list as it is now. A turn has one, however often it
// changes.
func (s *claudeSession) planned(o open, state State, rich json.RawMessage) {
	s.end(o.Step.Key, state, nil)
	if state != Done {
		return
	}
	var in claudeInput
	_ = understood(o.Step.Input, &in)
	switch o.Step.Name {
	case "TodoWrite":
		s.Todo = nil
		for _, t := range in.Todos {
			s.Todo = append(s.Todo, claudeTodo{Item: Item{Text: t.Content, State: claudeItem(t.Status)}})
		}
	case "TaskCreate":
		var r struct {
			Task struct {
				ID string `json:"id"`
			} `json:"task"`
		}
		_ = understood(rich, &r)
		s.Todo = append(s.Todo, claudeTodo{ID: r.Task.ID, Item: Item{Text: in.Subject, State: "open"}})
	case "TaskUpdate":
		i := slices.IndexFunc(s.Todo, func(t claudeTodo) bool { return t.ID == in.Task })
		switch {
		case i < 0: // begun in a process before this one
			return
		case in.Status == "deleted":
			s.Todo = slices.Delete(s.Todo, i, i+1)
		default:
			s.Todo[i].Text = cmp.Or(in.Subject, s.Todo[i].Text)
			if in.Status != "" {
				s.Todo[i].State = claudeItem(in.Status)
			}
		}
	}
	step := Step{Key: "plan:" + o.Step.Parent, Parent: o.Step.Parent, Kind: Plan, State: Done}
	for _, t := range s.Todo {
		step.Items = append(step.Items, t.Item)
	}
	s.tell(Did{o.Turn, step})
}

func claudeItem(status string) string {
	return cmp.Or(map[string]string{"in_progress": "doing", "completed": "done"}[status], "open")
}

// claudeBeyond is beyond for a tool's input, without what is off anyway.
func claudeBeyond(input json.RawMessage, shown ...string) map[string]json.RawMessage {
	more := beyond(input, shown...)
	for _, name := range []string{"dangerouslyDisableSandbox", "replace_all", "run_in_background"} {
		if string(more[name]) == "false" {
			delete(more, name)
		}
	}
	return more
}

// asked takes in a request of the program's.
func (s *claudeSession) asked(l *claudeLine) {
	r, key := &l.Request, mustJSON(l.RequestID)
	switch r.Subtype {
	case "can_use_tool":
	case "elicitation":
		s.cannot(s.Turn, r.Server)
		s.reply(key, map[string]any{"action": "decline"})
		return
	default:
		s.write(map[string]any{"type": "control_response", "response": map[string]any{
			"subtype": "error", "request_id": key, "error": "not supported: " + r.Subtype,
		}})
		return
	}
	turn, agent := s.Turn, ""
	if o := s.step(r.ToolUse); o != nil {
		turn, agent = o.Turn, o.Step.Parent
	}
	if turn == "" {
		s.begin(true)
		turn = s.Turn
	}
	step := s.toolStep(r.Tool, r.Input)
	out := Request{Step: r.ToolUse, Kind: step.Kind, Command: step.Command, Files: step.Files, Name: step.Name, Input: step.Input, Why: cmp.Or(r.Reason, r.Description)}
	// A yes allows all of the input, so all of it is shown: a command may be
	// let out of its sandbox, or an edit be made wherever the text is.
	switch {
	case step.Kind == Command && step.Command != "":
		out.Input = object(claudeBeyond(r.Input, "command", "description", "timeout"))
	case step.Kind == Edit && step.Files[0].Path != "":
		out.Input = object(claudeBeyond(r.Input, "file_path", "notebook_path", "old_string", "new_string", "content", "new_source"))
	case step.Kind != Tool:
		out.Kind, out.Name, out.Command, out.Files, out.Input = Tool, r.Tool, "", nil, r.Input
	}
	// What it is stopped at may be named otherwise there, or behind a link.
	if path := mustJSON(r.Blocked); r.Blocked != "" && !bytes.Contains(r.Input, path[1:len(path)-1]) {
		more := beyond(out.Input)
		more["blocked_path"] = path
		out.Input = object(more)
	}
	p := pending{Key: key, Agent: agent, Input: r.Input}
	var scope []string
	for _, g := range r.Suggestions {
		// Others change how it asks in general, or for which directories.
		if g.Type != "addRules" || g.Behavior != "allow" {
			continue
		}
		for _, rule := range g.Rules {
			p.Grants = append(p.Grants, mustJSON(rule))
			scope = append(scope, rule.written())
		}
	}
	out.Scope = strings.Join(scope, "\n")
	s.ask(turn, out, p)
}

// claudeNothing is what it says when there is nothing to make shorter.
const claudeNothing = "No messages to compact"

// shorter takes in the end of making the conversation shorter. Its result is a success
// whatever came of it: how it went it has said before.
func (s *claudeSession) shorter(l *claudeLine) {
	why := cmp.Or(s.Why, l.Result, strings.Join(l.Errors, "\n"))
	went := s.Went
	s.Compaction, s.Went, s.Why = "", "", ""
	switch {
	case went == "success":
		s.compacted(Done, nil)
	case strings.Contains(why, claudeNothing):
		s.compacted(Failed, &Problem{Kind: ProblemNothing})
	default:
		s.compacted(Failed, &Problem{Kind: ProblemOther, Detail: why})
	}
	if s.Turn == "" {
		s.Fresh = false
		s.next()
	}
}

func (s *claudeSession) result(l *claudeLine) {
	if l.NotBegun == "resume_target_not_found" || s.Turn == "" && slices.ContainsFunc(l.Errors, func(e string) bool {
		return strings.HasPrefix(e, "No conversation found with session ID")
	}) {
		s.forget()
		return
	}
	if s.shortening() && slices.Contains(l.Inputs, s.Compaction) {
		s.shorter(l)
		return
	}
	for _, id := range l.Inputs {
		if s.input(id) >= 0 {
			s.Fresh = true
			s.came(id)
		}
	}
	s.Fresh = false
	if s.Turn == "" {
		s.next() // of something that ended while no process ran: no turn
		return
	}
	if s.Measured == s.Turn {
		s.measure()
	}
	failure := s.Failure
	s.Failure = nil
	switch {
	case strings.HasPrefix(l.Reason, "aborted") || s.Stopping && l.IsError:
		s.ended(Stopped, nil)
	case failure != nil && l.IsError:
		s.ended(Failed, failure)
	case l.IsError || l.Subtype != "success":
		s.ended(Failed, &Problem{Kind: ProblemOther, Detail: cmp.Or(strings.Join(l.Errors, "\n"), l.Result, l.Subtype)})
	default:
		s.ended(Done, nil)
	}
	s.next()
}

func claudeProblem(code, text string) *Problem {
	kind := ProblemOther
	switch code {
	case "authentication_failed", "oauth_org_not_allowed":
		kind = ProblemSignedOut
	case "rate_limit", "billing_error":
		kind = ProblemLimit
	case "model_not_found":
		kind = ProblemModel
	case "overloaded", "server_error":
		kind = ProblemBusy
	}
	return &Problem{Kind: kind, Detail: text}
}

// Why it cannot go without approvals, in its own words.
const (
	claudeRoot      = "--dangerously-skip-permissions cannot be used with root/sudo privileges for security reasons"
	claudeForbidden = "Cannot set permission mode to bypassPermissions because it is disabled by settings or configuration"
)

func (claude) Look(run Run) (Standing, error) {
	out, code, err := run("claude --version 2>/dev/null", "")
	if err != nil {
		return Standing{}, fmt.Errorf("ask Claude Code for its version: %w", err)
	}
	if code != 0 {
		return Standing{}, nil
	}
	st := Standing{Installed: true, Version: versionIn(out)}

	// It says that nobody is signed in with a code other than 0.
	if out, _, err = run("claude auth status --json", ""); err != nil {
		return Standing{}, fmt.Errorf("ask Claude Code who is signed in: %w", err)
	}
	var account struct {
		LoggedIn bool `json:"loggedIn"`
	}
	st.SignedIn = jsonIn(out, &account) && account.LoggedIn

	// These it answers at once, without a model and without a conversation.
	const ask = `{"type":"control_request","request_id":"models","request":{"subtype":"initialize"}}
{"type":"control_request","request_id":"settings","request":{"subtype":"get_settings"}}
`
	out, _, err = run(`id -u; claude -p --input-format stream-json --output-format stream-json --verbose`, ask)
	if err != nil {
		return Standing{}, fmt.Errorf("ask Claude Code for its models: %w", err)
	}
	if user, _, _ := strings.Cut(out, "\n"); strings.TrimSpace(user) == "0" {
		st.NotFree = claudeRoot
	}
	for line := range strings.Lines(out) {
		var l claudeLine
		if !understood([]byte(line), &l) || l.Type != "control_response" {
			continue
		}
		var r struct {
			Models []struct {
				Value   string   `json:"value"`
				Is      string   `json:"resolvedModel"`
				Name    string   `json:"displayName"`
				Efforts []string `json:"supportedEffortLevels"`
			} `json:"models"`
			Effective claudeSettings `json:"effective"`
			Applied   struct {
				Model  string `json:"model"`
				Effort string `json:"effort"`
			} `json:"applied"`
		}
		_ = understood(l.Response.Response, &r)
		for _, m := range r.Models {
			st.Models = append(st.Models, Model{ID: m.Value, Name: cmp.Or(m.Name, m.Value), Efforts: m.Efforts, Default: m.Value == "default"})
		}
		if l.Response.RequestID == "settings" {
			st.Model, st.Effort = cmp.Or(r.Effective.Model, r.Applied.Model), r.Applied.Effort
			if r.Effective.Permissions.NotFree == "disable" {
				st.NotFree = cmp.Or(st.NotFree, claudeForbidden)
			}
		}
	}
	return st, nil
}

// claudePaid is what each way to be signed in pays by, of those that are known, and
// claudeKeys are the keys that it uses, and pays by, in spite of a login.
var (
	claudePaid = map[string]Paid{"claude.ai": BySubscription, "api_key": ByUse, "api_key_helper": ByUse, "console": ByUse}
	claudeKeys = []string{"ANTHROPIC_API_KEY", "apiKeyHelper", "/login managed key"}
)

type claudeWindow struct {
	Used   *float64 `json:"utilization"`
	Resets string   `json:"resets_at"`
}

func (claude) Quota(run Run) Account {
	out, code, err := run("command -v claude >/dev/null || exit 127\nclaude auth status --json </dev/null 2>/dev/null", "")
	if err != nil {
		return Account{Failure: reasonIn(err.Error())}
	}
	if code == 127 {
		return Account{}
	}
	var who struct {
		LoggedIn *bool  `json:"loggedIn"`
		Method   string `json:"authMethod"`
		Plan     string `json:"subscriptionType"`
	}
	if !jsonIn(out, &who) || who.LoggedIn == nil {
		return Account{Installed: true, Failure: ReasonOther}
	}
	a := Account{Installed: true, SignedIn: *who.LoggedIn}
	if !a.SignedIn {
		return a
	}
	if a.Paid = claudePaid[who.Method]; a.Paid == ByUse {
		return a
	}
	a.Plan = who.Plan

	// It answers both without a model. Which key it uses is known only once it runs.
	const ask = `{"type":"control_request","request_id":"look-0","request":{"subtype":"initialize"}}
{"type":"control_request","request_id":"look-1","request":{"subtype":"get_usage","skip_behaviors":true}}
`
	out, _, err = run(answers("claude -p --input-format stream-json --output-format stream-json --verbose --no-session-persistence", 2), ask)
	why := ReasonOther
	if err != nil {
		why = reasonIn(err.Error())
	}
	for line := range strings.Lines(out) {
		var l claudeLine
		if !understood([]byte(line), &l) {
			continue
		}
		var r struct {
			Account struct {
				Key string `json:"apiKeySource"`
			} `json:"account"`
			Limits struct {
				Hours *claudeWindow `json:"five_hour"`
				Week  *claudeWindow `json:"seven_day"`
				// All has each of them once more, and those that only one model has.
				All []struct {
					Kind   string   `json:"kind"`
					Used   *float64 `json:"percent"`
					Resets string   `json:"resets_at"`
					Scope  struct {
						Model struct {
							Name string `json:"display_name"`
						} `json:"model"`
					} `json:"scope"`
				} `json:"limits"`
			} `json:"rate_limits"`
		}
		if l.Response.Error != "" {
			why = reasonIn(l.Response.Error)
		} else if !understood(l.Response.Response, &r) {
			continue
		}
		if slices.Contains(claudeKeys, r.Account.Key) {
			return Account{Installed: true, SignedIn: true, Paid: ByUse}
		}
		if w := r.Limits.Hours; w != nil {
			a.count("", 5*60, w.Used, moment(w.Resets))
		}
		if w := r.Limits.Week; w != nil {
			a.count("", 7*24*60, w.Used, moment(w.Resets))
		}
		for _, w := range r.Limits.All {
			if w.Kind == "weekly_scoped" && w.Scope.Model.Name != "" {
				a.count(w.Scope.Model.Name, 7*24*60, w.Used, moment(w.Resets))
			}
		}
	}
	return a.counted(why)
}

var versionNumber = regexp.MustCompile(`\d+\.\d+\.\d+\S*`)

func versionIn(out string) string { return versionNumber.FindString(out) }
