package driver

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Pi is Earendil's, as `pi --mode rpc`: commands go in, and their answers and
// what happens come out, one JSON value on each line.
//
// It never asks for anything, which its authors mean so. An extension that is
// put beside its errors asks instead: see pi_extension.js. That is a question
// and no sandbox: what was approved can do all that the user can.
//
// It has no plan, no subagents and nothing that goes on in the background, and
// takes pictures only as what is in them, so the text has to name them.
func Pi() Driver { return pi{} }

type pi struct{}

// PiPath is the PATH to run Pi with. Its installer puts it into ~/.local/bin only when
// that is on the PATH already, and otherwise into a directory of its own, which it adds
// in ~/.bashrc: only shells that somebody types into read that, and ours is none.
const PiPath = `PATH="$HOME/.pi/agent/bin:$PATH"`

//go:embed pi_extension.js
var piExtension string

// piMark is what the extension's messages are known by, and ours by it.
const piMark = "letterati"

func (pi) Command(o Open, errors string) string {
	given := map[string]any{"mark": piMark, "instructions": o.Instructions}
	if o.Tools != nil {
		given["tools"] = map[string]any{"name": o.Tools.Name, "command": o.Tools.Command, "has": o.Tools.Has}
	}
	// The directory of the errors is this process's own, and goes with it.
	line := "exec 2>" + errors + "\nprintf %s " + quoted("const given = "+string(mustJSON(given))+"\n"+piExtension) + " >" + errors + ".js || exit\n" +
		PiPath + "\nexec pi --mode rpc -e " + errors + ".js"
	if o.Session != "" {
		// Another way to name it would ask on the terminal when it is not there.
		line += " --session-id " + quoted(o.Session)
	}
	return line
}

func (pi) Begin(o Open) (Session, Result) {
	s := &piSession{base: begun(o), Directory: o.Directory, Calls: map[string]piCall{}}
	for _, g := range o.Grants {
		var grant piGrant
		if understood(g, &grant) {
			s.Grants = append(s.Grants, grant)
		}
	}
	s.sign("hello")
	return s, s.take()
}

func (pi) Load(state json.RawMessage) (Session, error) {
	s := &piSession{}
	if err := json.Unmarshal(state, s); err != nil {
		return nil, fmt.Errorf("read a session of Pi: %w", err)
	}
	return s, nil
}

type piSession struct {
	base

	Directory string
	// Calls are the commands to it that it has not answered.
	Calls map[string]piCall
	// Ready says that the extension is there. Without it nothing is said to Pi,
	// for nothing would ask.
	Ready bool

	// Own are the settings of its configuration, with the efforts it has for
	// some models, and Now those that hold.
	Own, Now Settings
	Efforts  map[string]string

	// Runs says that the turn has begun for Pi, and will be told to end.
	// Before that it may already have shortened its context.
	Runs bool
	// Compacting is the step in which it does that. It takes nothing then.
	Compacting string
	// Failure is why its last answer failed, unless it goes on after it.
	Failure *Problem
	// Refused are the uses of tools that the user did not allow.
	Refused []string
	Grants  []piGrant
}

type piCall struct{ What, Value string }

// piGrant is what the user approved for the room. A command holds in the
// directory of the room, which Pi never leaves.
type piGrant struct {
	Command string `json:"command,omitempty"`
	File    string `json:"file,omitempty"`
	Tool    string `json:"tool,omitempty"`
}

func (s *piSession) MarshalJSON() ([]byte, error) {
	type plain piSession
	return json.Marshal((*plain)(s))
}

func (s *piSession) call(c piCall, command string, with map[string]any) {
	id := s.id()
	s.Calls[id] = c
	line := map[string]any{"id": id, "type": command}
	for k, v := range with {
		line[k] = v
	}
	s.write(line)
}

// sign has it show that all it was written has arrived. It answers one command
// while it is at work on another.
func (s *piSession) sign(what string) { s.call(piCall{What: what}, "get_state", nil) }

// tellExtension says something with a first line that is for the extension.
func (s *piSession) tellExtension(c piCall, head map[string]any, text string) {
	s.call(c, "prompt", map[string]any{
		"message": piMark + ":" + string(mustJSON(head)) + "\n" + text,
		// Which only counts when a turn runs.
		"streamingBehavior": "steer",
	})
}

func (s *piSession) Say(in Input, st Settings) Result {
	if s.Lost || s.known(in.ID) {
		return Result{}
	}
	s.Settings = st
	s.Waiting = append(s.Waiting, in)
	s.next()
	return s.take()
}

func (s *piSession) Compact() Result {
	s.wantsShorter()
	s.next()
	return s.take()
}

func (s *piSession) Settle(st Settings) Result {
	s.Settings = st
	s.next()
	return s.take()
}

// next gives what waits: into the turn that runs, or to begin one.
func (s *piSession) next() {
	if s.Lost || s.Stopping || s.Compacting != "" || s.shortening() {
		return
	}
	if s.Turn != "" {
		for s.Runs && len(s.Waiting) > 0 {
			s.give()
		}
		return
	}
	if len(s.Calls)+len(s.Written) > 0 {
		return
	}
	if !s.Ready {
		if len(s.Waiting) > 0 || s.Short != "" {
			s.sign("hello")
		}
		return
	}
	if s.Now.Free != s.Settings.Free {
		// Without anything said, too: an extension may begin a turn.
		s.tellExtension(piCall{"free", strconv.FormatBool(s.Settings.Free)}, map[string]any{"free": s.Settings.Free}, "")
		return
	}
	if len(s.Waiting) == 0 && s.Short == "" {
		return
	}
	model := cmp.Or(s.Settings.Model, s.Own.Model)
	if model != s.Now.Model {
		provider, id, _ := strings.Cut(model, "/")
		s.call(piCall{"model", model}, "set_model", map[string]any{"provider": provider, "modelId": id})
		return
	}
	if effort := cmp.Or(s.Settings.Effort, s.Efforts[model], s.Own.Effort); effort != s.Now.Effort {
		s.call(piCall{"effort", effort}, "set_thinking_level", map[string]any{"level": effort})
		return
	}
	if s.Short == shorterWanted {
		// A turn that runs it would end.
		s.Short = shorterAsked
		s.call(piCall{What: "compact"}, "compact", nil)
		s.sign("sign")
		return
	}
	// One after the other: the rest follows once the turn runs.
	s.give()
}

func (s *piSession) give() {
	in := s.Waiting[0]
	s.Waiting = s.Waiting[1:]
	s.Written = append(s.Written, written{Input: in})
	text := in.Text
	if strings.HasPrefix(text, "/") {
		text = " " + text // else it is one of the user's templates
	}
	s.tellExtension(piCall{"prompt", in.ID}, map[string]any{"input": in.ID}, text)
	s.sign("sign")
}

func (s *piSession) Stop() Result {
	if s.halts() {
		s.call(piCall{What: "abort"}, "abort", nil)
	}
	if s.Lost || s.Turn == "" || s.Stopping {
		return s.take()
	}
	s.Stopping = true
	for _, p := range s.Requests {
		s.choose(p.Key, map[string]any{})
	}
	s.abort()
	return s.take()
}

func (s *piSession) abort() {
	// It would go on with what is in its queue.
	s.call(piCall{What: "sign"}, "clear_queue", nil)
	s.call(piCall{What: "abort"}, "abort", nil)
	if !s.Runs && s.Compacting == "" {
		s.finish(true) // it had not begun, and will tell of no end
	}
}

func (s *piSession) Answer(request string, d Decision) Result {
	p, ok := s.answer(request)
	if !ok {
		return Result{}
	}
	if d.How == Deny {
		s.Refused = append(s.Refused, p.Form)
		s.choose(p.Key, map[string]any{"why": s.refusal(d)})
	} else {
		if d.How == ApproveRoom {
			for _, g := range p.Grants {
				var grant piGrant
				_ = json.Unmarshal(g, &grant)
				s.Grants = append(s.Grants, grant)
				s.tell(Granted{g})
			}
		}
		s.choose(p.Key, map[string]any{"ok": true})
	}
	s.sign("sign")
	return s.take()
}

// choose answers a question of the extension's.
func (s *piSession) choose(key json.RawMessage, answer map[string]any) {
	s.write(map[string]any{"type": "extension_ui_response", "id": key, "value": string(mustJSON(answer))})
}

func (s *piSession) Ended(errors string) Result {
	s.gone(errors)
	s.Calls = nil
	return s.take()
}

// Tasks are none: it has no subagents, and waits for every command.
func (*piSession) Tasks() []Task { return nil }

func (*piSession) End(string) Result { return Result{} }

func (s *piSession) Busy() bool {
	return s.Turn != "" || s.Short != "" || len(s.Written)+len(s.Waiting)+len(s.Open)+len(s.Requests) > 0
}

func (s *piSession) Unanswered() bool {
	for _, c := range s.Calls {
		if c.What != "prompt" && c.What != "abort" && c.What != "compact" { // they take as long as they take
			return !s.Lost
		}
	}
	return false
}

type piLine struct {
	Type string `json:"type"`

	// The answer to a command.
	ID      json.RawMessage `json:"id"`
	Success bool            `json:"success"`
	Error   string          `json:"error"`
	Data    struct {
		Disposition string `json:"disposition"`
	} `json:"data"`

	// What an extension wants shown.
	Method    string `json:"method"`
	Title     string `json:"title"`
	Text      string `json:"placeholder"`
	Status    string `json:"statusKey"`
	Said      string `json:"statusText"`
	Extension string `json:"extensionPath"`

	Message struct {
		Role    string `json:"role"`
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
		} `json:"content"`
		Stop  string `json:"stopReason"`
		Error string `json:"errorMessage"`
	} `json:"message"`

	// Of message_update and tool_execution_update streaming lines.
	AssistantEvent *struct {
		Type         string `json:"type"`
		ContentIndex int    `json:"contentIndex"`
		Delta        string `json:"delta"`
	} `json:"assistantMessageEvent"`
	PartialResult *piResult `json:"partialResult"`

	Call   string          `json:"toolCallId"`
	Name   string          `json:"toolName"`
	Args   json.RawMessage `json:"args"`
	Result piResult        `json:"result"`
	Failed bool            `json:"isError"`

	Aborted bool   `json:"aborted"`
	Reason  string `json:"reason"`
	Why     string `json:"errorMessage"`
}

type piResult struct {
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
	Details struct {
		Patch string `json:"patch"`
		More  string `json:"fullOutputPath"`
	} `json:"details"`
	// Command is what one that ran printed, and how it ended.
	Command *struct {
		Output string `json:"output"`
		Cut    bool   `json:"truncated"`
		Code   *int   `json:"exit_code"`
	} `json:"structuredContent"`
}

func (s *piSession) Line(line []byte) Result {
	var l piLine
	if s.Lost || !understood(line, &l) {
		return Result{}
	}
	switch l.Type {
	case "response":
		s.answered(&l)
	case "extension_ui_request":
		s.wants(&l)
	case "extension_error":
		if s.Turn != "" || len(s.Written) > 0 {
			s.stirs()
			s.notice(s.Turn, path.Base(l.Extension)+": "+l.Error)
		}
	case "agent_start":
		s.stirs()
		s.Runs = true
	case "message_update":
		if s.Turn != "" && l.AssistantEvent != nil && l.AssistantEvent.Delta != "" {
			key := "live:" + strconv.Itoa(l.AssistantEvent.ContentIndex)
			switch l.AssistantEvent.Type {
			case "thinking_delta":
				s.live(Live{Turn: s.Turn, Key: key, Kind: LiveThought, Text: l.AssistantEvent.Delta})
			case "text_delta":
				s.live(Live{Turn: s.Turn, Key: key, Kind: LiveReply, Text: l.AssistantEvent.Delta})
			}
		}
	case "message_end":
		if l.Message.Role == "assistant" {
			s.said(&l)
		}
	case "tool_execution_start":
		s.stirs()
		s.words("")
		s.live(
			Live{Turn: s.Turn, Kind: LiveThought, Clear: true},
			Live{Turn: s.Turn, Kind: LiveReply, Clear: true},
		)
		s.start(open{Turn: s.Turn, Step: s.made(l.Call, l.Name, l.Args)})
	case "tool_execution_update":
		if o := s.step(l.Call); o != nil && o.Step.Kind == Command && l.PartialResult != nil {
			var texts []string
			for _, c := range l.PartialResult.Content {
				texts = append(texts, c.Text)
			}
			if out := strings.Join(texts, "\n"); out != "" {
				s.live(Live{Turn: o.Turn, Key: l.Call, Kind: LiveOutput, Text: out, Replace: true})
			}
		}
	case "tool_execution_end":
		s.used(&l)
	case "auto_retry_start":
		s.stirs()
		s.notice(s.Turn, l.Why)
	case "compaction_start":
		if s.shortening() && l.Reason == piAsked {
			s.compacting()
			if s.Halting {
				s.call(piCall{What: "abort"}, "abort", nil) // the first may have come before it
			}
			break
		}
		// What it said before may still be the last: often it does this at the
		// end, for the next turn.
		s.stirs()
		s.Compacting = s.id()
		s.start(open{Turn: s.Turn, Step: Step{Key: s.Compacting, Kind: Compact, State: Running}})
	case "compaction_end":
		if s.shortening() && l.Reason == piAsked {
			s.shorter(l.Aborted, l.Why)
			break
		}
		s.shorten(&l)
	case "agent_settled":
		s.finish(l.Aborted)
	}
	s.next()
	return s.take()
}

// stirs is told of all that it does. A turn without anything the user said is
// one that an extension began.
func (s *piSession) stirs() {
	if s.Turn == "" {
		s.begin(len(s.Written) == 0)
	}
}

// finish ends the turn that runs.
func (s *piSession) finish(stopped bool) {
	p := s.Failure
	turn := s.Turn
	stopped = stopped || s.Stopping
	s.Runs, s.Compacting, s.Failure, s.Refused = false, "", nil, nil
	if turn == "" {
		return
	}
	switch {
	case stopped:
		s.ended(Stopped, nil)
	case p != nil:
		s.ended(Failed, p)
		s.leave(*p)
	default:
		s.ended(Done, nil)
	}
	// What it had and did not begin with is given again, and not twice.
	again := false
	for i := len(s.Written) - 1; i >= 0; i-- {
		if s.Written[i].Arrived {
			s.Waiting = slices.Insert(s.Waiting, 0, s.Written[i].Input)
			s.Written = slices.Delete(s.Written, i, i+1)
			again = true
		}
	}
	if again {
		s.call(piCall{What: "sign"}, "clear_queue", nil)
	}
}

// answered takes in the answer to a command.
func (s *piSession) answered(l *piLine) {
	var id string
	_ = json.Unmarshal(l.ID, &id)
	c, ok := s.Calls[id]
	if !ok {
		return
	}
	delete(s.Calls, id)
	switch c.What {
	case "hello":
		if !s.Ready {
			s.refuse(Problem{Kind: ProblemOther, Detail: "Pi did not load Letterati's extension."})
		}
	case "free":
		if !l.Success || l.Data.Disposition != "handled" {
			s.Ready = false // nothing is said to it any more
			return
		}
		s.Now.Free = c.Value == "true"
	case "model":
		if !l.Success && s.Settings.Model != "" {
			s.refuse(Problem{Kind: ProblemModel, Detail: l.Error})
			return
		}
		// Its own configuration may name one it does not have. It takes another
		// then, and so does this. The effort is not the one it was, either way.
		s.Now.Model, s.Now.Effort = c.Value, ""
	case "effort":
		if !l.Success && s.Settings.Effort != "" {
			s.refuse(Problem{Kind: ProblemOther, Detail: l.Error})
			return
		}
		s.Now.Effort = c.Value
	case "prompt":
		s.prompted(c.Value, l)
	case "compact":
		// Its end was told before, unless it never began.
		if !l.Success && s.shortening() {
			s.shorter(false, cmp.Or(l.Error, "unknown"))
		}
	}
}

// prompted takes in what became of an input: that it begins a turn or is in the
// queue, that an extension took it, or that it is refused.
func (s *piSession) prompted(input string, l *piLine) {
	i := slices.IndexFunc(s.Written, func(in written) bool { return in.ID == input })
	if i < 0 {
		return
	}
	p := Problem{Kind: piProblem(l.Error), Detail: l.Error}
	if !l.Success && (s.Compacting != "" || s.Turn == "") {
		s.Waiting = slices.Insert(s.Waiting, 0, s.Written[i].Input)
		s.Written = slices.Delete(s.Written, i, i+1)
		if s.Compacting == "" {
			// The conversation is not kept before it has begun with something.
			s.refuse(p)
			s.leave(p)
		}
		return
	}
	if l.Success && l.Data.Disposition != "handled" {
		s.Written[i].Arrived = true
		return
	}
	s.took(input)
	if !l.Success {
		s.Failure = &p
	}
	if !s.Runs {
		s.finish(false)
	}
}

// leave has it end when nobody is signed in: which models and keys there are it
// reads only when it starts, and the next one is to know better.
func (s *piSession) leave(p Problem) {
	if p.Kind == ProblemSignedOut {
		s.tellExtension(piCall{What: "leave"}, map[string]any{"leave": true}, "")
	}
}

// took says that it has begun with an input.
func (s *piSession) took(id string) {
	i := slices.IndexFunc(s.Written, func(in written) bool { return in.ID == id })
	if i < 0 {
		return
	}
	s.stirs()
	s.Written = slices.Delete(s.Written, i, i+1)
	s.words("")
	s.heard(id, s.Turn)
	if s.Stopping {
		s.abort() // it came behind the word to stop
	}
}

// wants takes in what an extension wants of the user.
func (s *piSession) wants(l *piLine) {
	switch l.Method {
	case "setStatus":
		if l.Status == piMark {
			s.hears([]byte(l.Said))
		}
	case "select", "confirm", "input", "editor":
		if l.Method == "input" && l.Title == piMark {
			s.asked(l)
			return
		}
		if s.Turn != "" || len(s.Written) > 0 {
			s.stirs()
			s.cannot(s.Turn, cmp.Or(strings.TrimSpace(l.Title), "Pi"))
		}
		s.write(map[string]any{"type": "extension_ui_response", "id": l.ID, "cancelled": true})
	}
}

// hears takes in what the extension tells.
func (s *piSession) hears(said []byte) {
	var told struct {
		Hello *struct {
			Session  string
			Messages int
			Now, Own struct{ Model, Effort string }
			Efforts  map[string]string
		}
		Took, Had string
		Context   *Context

		Call, Text string
		Old        json.RawMessage
	}
	if !understood(said, &told) {
		return
	}
	switch {
	case told.Hello != nil:
		h := told.Hello
		if s.Name != "" && !s.Ready && h.Messages == 0 {
			s.forget()
			return
		}
		s.Ready, s.Name = true, h.Session
		s.Own = Settings{Model: h.Own.Model, Effort: h.Own.Effort}
		s.Now = Settings{Model: h.Now.Model, Effort: h.Now.Effort}
		s.Efforts = h.Efforts
	case told.Took != "":
		s.took(told.Took)
	case told.Context != nil:
		s.measured(*told.Context)
	case told.Had != "":
		if i := slices.IndexFunc(s.Written, func(in written) bool { return in.ID == told.Had }); i >= 0 {
			s.Written = slices.Delete(s.Written, i, i+1)
			s.before(told.Had)
		}
	case told.Call != "":
		// It writes a file, and now there is telling what changes in it.
		if o := s.step(told.Call); o != nil && len(o.Step.Files) == 1 {
			f := &o.Step.Files[0]
			var old string
			switch {
			case string(told.Old) == "null":
				*f = file(f.Path, "", "create", replaced("", told.Text))
			case json.Unmarshal(told.Old, &old) == nil:
				*f = file(f.Path, "", "change", changed(old, told.Text))
			}
			s.tell(Did{o.Turn, o.Step})
		}
	}
}

// said takes in an answer of the model's.
func (s *piSession) said(l *piLine) {
	s.stirs()
	s.live(Live{Turn: s.Turn, Kind: LiveThought, Clear: true})
	var saidText bool
	for _, part := range l.Message.Content {
		switch {
		case part.Type == "thinking" && strings.TrimSpace(part.Thinking) != "":
			s.words("")
			s.tell(Did{s.Turn, Step{Key: s.id(), Kind: Thought, State: Done, Text: part.Thinking}})
		case part.Type == "text":
			if strings.TrimSpace(part.Text) != "" {
				saidText = true
			}
			s.hold("", s.Turn, s.id(), "", part.Text)
		}
	}
	if saidText && s.Held[""].Text != "" {
		s.live(
			Live{Turn: s.Turn, Kind: LiveReply, Clear: true},
			Live{Turn: s.Turn, Key: s.Held[""].Key, Kind: LiveReply, Text: s.Held[""].Text, Replace: true},
		)
	} else {
		s.live(Live{Turn: s.Turn, Kind: LiveReply, Clear: true})
	}
	s.Failure = nil
	switch l.Message.Stop {
	case "error":
		s.Failure = &Problem{Kind: piProblem(l.Message.Error), Detail: l.Message.Error}
	case "length":
		s.Failure = &Problem{Kind: ProblemOther, Detail: "length"}
	}
}

// piAsked is why it makes its context shorter when it was told to.
const piAsked = "manual"

// piNothing is what it says when there is nothing to make shorter: too little, or
// nothing since the last time.
var piNothing = regexp.MustCompile(`Nothing to compact|Already compacted`)

// shorter takes in the end of what the user asked for.
func (s *piSession) shorter(aborted bool, why string) {
	why = strings.TrimPrefix(why, "Compaction failed: ")
	switch {
	case aborted:
		s.compacted(Stopped, nil)
	case piNothing.MatchString(why):
		s.compacted(Failed, &Problem{Kind: ProblemNothing})
	case why != "":
		p := Problem{Kind: piProblem(why), Detail: why}
		s.compacted(Failed, &p)
		s.leave(p)
	default:
		s.compacted(Done, nil)
	}
}

// shorten takes in the end of what it did by itself.
func (s *piSession) shorten(l *piLine) {
	state := Done
	switch {
	case l.Aborted:
		state = Stopped
	case l.Why != "":
		state = Failed
	}
	s.end(s.Compacting, state, nil)
	s.Compacting = ""
	if state == Failed && s.Turn != "" {
		s.notice(s.Turn, l.Why)
	}
	if !s.Runs && (s.Stopping || len(s.Written) == 0) {
		s.finish(false)
	}
}

// piTool takes the name of a tool apart. Those of MCP servers have the
// server's in it.
func (s *piSession) piTool(name string) string {
	server, tool, ok := strings.Cut(strings.TrimPrefix(name, "mcp__"), "__")
	if !ok || !strings.HasPrefix(name, "mcp__") {
		return name
	}
	return s.tool(server, tool)
}

type piInput struct {
	Command string `json:"command"`
	Path    string `json:"path"`
	Pattern string `json:"pattern"`
	Content string `json:"content"`
	Edits   []struct {
		Old string `json:"oldText"`
		New string `json:"newText"`
	} `json:"edits"`
}

// made is the use of a tool as a step. Another tool may have the name of one of
// Pi's: with other things in it, it is just a tool.
func (s *piSession) made(call, name string, input json.RawMessage) Step {
	var in piInput
	_ = understood(input, &in)
	step := Step{Key: call, State: Running}
	switch {
	case (name == "bash" || name == "powershell") && in.Command != "":
		step.Kind, step.Command, step.Directory = Command, in.Command, s.Directory
	case name == "edit" && in.Path != "" && len(in.Edits) > 0:
		var diff strings.Builder
		for _, e := range in.Edits {
			diff.WriteString(replaced(lined(e.Old), lined(e.New)))
		}
		step.Kind, step.Files = Edit, []File{file(s.at(in.Path), "", "change", diff.String())}
	case name == "write" && in.Path != "":
		step.Kind, step.Files = Edit, []File{file(s.at(in.Path), "", "change", replaced("", in.Content))}
	case name == "read", name == "grep", name == "find", name == "ls":
		step.Kind, step.Name, step.Detail = Look, name, strings.TrimSpace(in.Pattern+"  "+in.Path)
	default:
		step.Kind, step.Name, step.Input = Tool, s.piTool(name), input
	}
	return step
}

// at is a path as a whole one.
func (s *piSession) at(p string) string {
	if path.IsAbs(p) || strings.HasPrefix(p, "~") {
		return p
	}
	return path.Join(s.Directory, p)
}

// used takes in the end of the use of a tool.
func (s *piSession) used(l *piLine) {
	state := Done
	switch {
	case !l.Failed:
	case s.Stopping, slices.Contains(s.Refused, l.Call):
		state = Stopped
	default:
		state = Failed
	}
	s.end(l.Call, state, func(step *Step) {
		var texts []string
		for _, c := range l.Result.Content {
			texts = append(texts, c.Text)
		}
		output := strings.Join(texts, "\n")
		switch step.Kind {
		case Command:
			step.Output, step.More = output, l.Result.Details.More
			if c := l.Result.Command; c != nil {
				step.Output, step.Cut, step.ExitCode = c.Output, c.Cut, c.Code
			}
		case Look:
			if state == Failed {
				step.Output = output
			}
		case Edit:
			if state == Failed {
				step.Output = output
			} else if _, diff, ok := strings.Cut(l.Result.Details.Patch, "\n@@"); ok {
				// It knows where in the file that was.
				f := &step.Files[0]
				*f = file(f.Path, "", f.Kind, "@@"+diff)
			}
		default:
			step.Output = output
		}
	})
}

// asked takes in a question of the extension's.
func (s *piSession) asked(l *piLine) {
	var it struct {
		Call, Name string
		// Own says that it is one of Pi's own tools.
		Own   bool
		Input json.RawMessage
	}
	if s.Stopping || !understood([]byte(l.Text), &it) || it.Name == "" {
		s.choose(l.ID, map[string]any{})
		return
	}
	s.stirs()
	step := s.made(it.Call, it.Name, it.Input)
	if o := s.step(it.Call); o != nil && o.Step.Kind == Edit && it.Name == "write" {
		step.Files = o.Step.Files // it was told what was in the file
	}
	ask := Request{Step: step.Key, Kind: step.Kind, Command: step.Command, Directory: step.Directory, Files: step.Files}
	var (
		grant piGrant
		more  map[string]json.RawMessage
	)
	switch {
	case it.Own && step.Kind == Command:
		ask.Scope, grant.Command = step.Command, step.Command
		more = beyond(it.Input, "command", "timeout")
	case it.Own && step.Kind == Edit && step.Files[0].Diff != "":
		ask.Scope, grant.File = step.Files[0].Path, step.Files[0].Path
		more = beyond(it.Input, "path", "content", "edits")
	default:
		name := s.piTool(it.Name)
		ask = Request{Step: step.Key, Kind: Tool, Name: name, Input: it.Input, Scope: name}
		grant.Tool = it.Name
	}
	wait := pending{Key: l.ID, Form: it.Call, Grants: []json.RawMessage{mustJSON(grant)}}
	if len(more) > 0 {
		ask.Input, ask.Scope, wait.Grants = object(more), "", nil
	}
	if s.Now.Free || len(more) == 0 && slices.Contains(s.Grants, grant) {
		s.choose(l.ID, map[string]any{"ok": true})
		return
	}
	s.ask(s.Turn, ask, wait)
}

var piProblems = []struct {
	words *regexp.Regexp
	kind  string
}{
	{regexp.MustCompile(`(?i)quota|usage limit|insufficient|billing|credit|\b(402|429)\b|rate.?limit`), ProblemLimit},
	{regexp.MustCompile(`(?i)api key|authenticat|unauthori[sz]ed|/login|\b(401|403)\b`), ProblemSignedOut},
	{regexp.MustCompile(`(?i)no model|model.*(not (found|exist|available|supported)|does not exist)`), ProblemModel},
	{regexp.MustCompile(`(?i)overloaded|\b5\d\d\b|timed? ?out|network|connection|fetch failed|unavailable|ECONN`), ProblemBusy},
}

// piProblem is the kind of a problem in the words of whoever serves the model.
func piProblem(why string) string {
	for _, k := range piProblems {
		if k.words.MatchString(why) {
			return k.kind
		}
	}
	return ProblemOther
}

// piLook asks for what a session would begin with, and for the models there is
// a key for.
const piLook = PiPath + `
command -v pi >/dev/null || exit 127
pi --version </dev/null 2>/dev/null | tail -n 1
exec pi --mode rpc --no-session --no-mcp 2>&1`

// piLevels are the efforts, weakest first. The last two are there only for a
// model that names them.
var piLevels = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

func (pi) Look(run Run) (Standing, error) {
	out, code, err := run(piLook, `{"type":"get_state"}`+"\n"+`{"type":"get_available_models"}`+"\n")
	if err != nil {
		return Standing{}, fmt.Errorf("ask Pi how it stands: %w", err)
	}
	if code == 127 {
		return Standing{}, nil
	}
	first, rest, _ := strings.Cut(out, "\n")
	st := Standing{Installed: true, Version: versionIn(first)}
	answered := false
	for line := range strings.Lines(rest) {
		var l struct {
			Command string
			Data    struct {
				Model struct{ Provider, ID string }
				Level string `json:"thinkingLevel"`

				Models []struct {
					Provider, ID, Name string
					Reasoning          bool
					// Levels has null for an effort it does not have.
					Levels map[string]*string `json:"thinkingLevelMap"`
				}
			}
		}
		if !understood([]byte(line), &l) {
			continue
		}
		switch l.Command {
		case "get_state":
			if l.Data.Model.ID != "" {
				st.Model, st.Effort = l.Data.Model.Provider+"/"+l.Data.Model.ID, l.Data.Level
			}
		case "get_available_models":
			answered = true
			for _, m := range l.Data.Models {
				one := Model{ID: m.Provider + "/" + m.ID, Name: cmp.Or(m.Name, m.ID), Provider: m.Provider}
				for i, level := range piLevels {
					name, named := m.Levels[level]
					if m.Reasoning && (named && name != nil || !named && i < len(piLevels)-2) {
						one.Efforts = append(one.Efforts, level)
					}
				}
				one.Default = one.ID == st.Model
				st.Models = append(st.Models, one)
			}
		}
	}
	if strings.Contains(rest, "Unknown option") {
		// It is from before 1.0.4, and what is there is of no use.
		return Standing{Version: st.Version}, nil
	}
	if !answered {
		return st, fmt.Errorf("ask Pi how it stands: it ended with %d: %.300s", code, rest)
	}
	if st.SignedIn = len(st.Models) > 0; !st.SignedIn {
		st.Model, st.Effort = "", "" // it has a name for none
	}
	return st, nil
}

// Quota has nobody to ask: whoever serves the models is paid by a key or by a
// subscription, and Pi tells of neither.
func (p pi) Quota(run Run) Account {
	st, err := p.Look(run)
	if err != nil {
		return Account{Installed: st.Installed, Failure: reasonIn(err.Error())}
	}
	a := Account{Installed: st.Installed, SignedIn: st.SignedIn}
	if a.SignedIn {
		a.Unknown = ReasonNoWay
	}
	return a
}
