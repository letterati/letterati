package driver

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// The Agent Client Protocol, https://agentclientprotocol.com: JSON-RPC on each
// line both ways, in which a program answers prompts. All that is one vendor's
// own is in an acpVendor.
//
// The protocol leaves four things open that a Session has to know:
//
//   - Nothing says that a prompt has arrived; its answer comes with the end of
//     the turn. So after each a method is called that no program has, and the
//     answer that there is no such method is the sign.
//   - A prompt has no id that the program keeps. One that it had already, and
//     whose sign got lost together with the program's output, is acted on
//     again.
//   - Another prompt in a running turn goes into it. The one before is
//     answered then, and the turn ends with the answer to the last.
//   - Nothing says that a turn is over that the program began by itself: see
//     acpVendor.Idle.
type acpVendor struct {
	// Name is what people call it.
	Name string
	// Start is the shell line that starts it. What it prints as errors goes to
	// the file.
	Start func(errors string) string
	// Meta is what a conversation is opened with beside the protocol: the
	// instructions, and that it is to know the tools of room from the start.
	// Either may be empty.
	Meta func(instructions, room string) map[string]any
	// Configured reads what its own configuration says from a line that is not
	// the protocol's. Without one, a new conversation begins with that.
	Configured func(line []byte) (Settings, bool)
	// Lost says whether it refuses to go on with a conversation because there
	// is none.
	Lost func(code int, message string) bool
	// Failed takes why a turn failed out of what it said last, if that is what
	// it said, and Problem is the kind of a problem in its words.
	Failed  func(said string) (string, bool)
	Problem func(why string) string
	// Refine puts into a step what the protocol has no field for. room is the
	// server that has the tools of the room.
	Refine func(t *acpTool, room string, step *Step)
	// Shown are the fields of a tool's input that a step has in others of its,
	// or that allow nothing, and Why is the one with what the model says to it.
	Shown func(input json.RawMessage) []string
	Why   string
	// Parent is the conversation of the subagent whose tool call it is; empty
	// for its own.
	Parent func(call string) string
	// Idle is a prompt that it answers without asking a model: at once in a
	// turn it began by itself, too. When it has nothing to say in between, the
	// turn is over.
	Idle string
	// Compact is a prompt with which it makes the conversation shorter. When that works
	// it says nothing, and else why not.
	Compact string
	// End is a command for a shell that ends one of its commands, by the name of
	// the tool call, for the protocol has no way to; empty when there is none.
	End func(call string) string
	// Stands is Driver's Look, and Counts its Quota.
	Stands func(run Run) (Standing, error)
	Counts func(run Run) Account
}

// acp is the driver of one vendor.
type acp struct{ acpVendor }

func (d acp) Command(_ Open, errors string) string { return d.Start(errors) }

func (d acp) Begin(o Open) (Session, Result) {
	s := &acpSession{
		vendor: d.acpVendor, base: begun(o), Directory: o.Directory, Instructions: o.Instructions, Tools: o.Tools,
		Calls: map[string]acpCall{}, Used: map[string]acpTool{}, Background: map[string]open{},
	}
	for _, g := range o.Grants {
		var grant acpGrant
		if understood(g, &grant) {
			s.Grants = append(s.Grants, grant)
		}
	}
	s.call(acpCall{What: "hello"}, "initialize", map[string]any{
		"protocolVersion": 1,
		"clientInfo":      map[string]any{"name": "letterati", "title": "Letterati", "version": "1"},
		"clientCapabilities": map[string]any{
			"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false,
		},
	})
	s.open()
	return s, s.take()
}

func (d acp) Load(state json.RawMessage) (Session, error) {
	s := &acpSession{vendor: d.acpVendor}
	if err := json.Unmarshal(state, s); err != nil {
		return nil, fmt.Errorf("read a session of %s: %w", d.Name, err)
	}
	return s, nil
}

func (d acp) Look(run Run) (Standing, error) { return d.Stands(run) }

func (d acp) Quota(run Run) Account { return d.Counts(run) }

type acpSession struct {
	vendor acpVendor
	base

	Directory, Instructions string
	Tools                   *Tools
	// Calls are the requests to it that it has not answered.
	Calls map[string]acpCall
	// Ready says that the conversation is open.
	Ready bool

	// Own are the settings of its configuration, Now those that hold.
	// ModelOption and EffortOption are what it calls them, and Efforts what the
	// model offers.
	Own, Now                  Settings
	ModelOption, EffortOption string
	Efforts                   []string

	// Alone says that the turn has none of the user's words, as far as is known.
	Alone bool
	// Late says that it takes nothing into the turn any more.
	Late bool
	// Refusals are what it is to be told of what the user refused, once it has
	// stopped for that. Those of a subagent it is told at once.
	Refusals, Below []string
	// Saying are the words it is in the middle of.
	Saying acpWords
	// Stirred counts what it did, to know whether anything came in between.
	// Rests says that the last of it was the end of an answer.
	Stirred int
	Rests   bool

	// Used are the tool calls that go on, as far as it told of them, and
	// Refused those that the user did not allow.
	Used    map[string]acpTool
	Refused []string
	// Background are the commands that went on when their turn was over.
	Background map[string]open
	Grants     []acpGrant
	// Aside is what it said to that the conversation is to be made shorter.
	Aside string
}

type acpCall struct{ What, Value string }

// acpWords come in pieces.
type acpWords struct {
	Key, Message, Text string
	Thought            bool
}

// acpGrant is what the user approved for the room. The program could remember
// it, but would neither say what nor beyond its end.
type acpGrant struct {
	Command   string `json:"command,omitempty"`
	Directory string `json:"directory,omitempty"`
	File      string `json:"file,omitempty"`
	Tool      string `json:"tool,omitempty"`
}

func (s *acpSession) MarshalJSON() ([]byte, error) {
	type plain acpSession
	return json.Marshal((*plain)(s))
}

func (s *acpSession) call(c acpCall, method string, params map[string]any) {
	id := s.id()
	s.Calls[id] = c
	s.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
}

// calls says whether one of a kind has no answer.
func (s *acpSession) calls(what string) bool {
	for _, c := range s.Calls {
		if c.What == what {
			return true
		}
	}
	return false
}

// sign has the program show that all it was written has arrived.
func (s *acpSession) sign(input string) {
	s.call(acpCall{"sign", input}, "_letterati/sign", map[string]any{})
}

func (s *acpSession) open() {
	with := map[string]any{"cwd": s.Directory, "mcpServers": []any{}}
	if s.Tools != nil {
		with["mcpServers"] = []any{map[string]any{
			"name": s.Tools.Name, "command": s.Tools.Command[0], "args": s.Tools.Command[1:], "env": []any{},
		}}
	}
	if s.Instructions != "" || s.Room != "" {
		with["_meta"] = s.vendor.Meta(s.Instructions, s.Room)
	}
	if s.Name == "" {
		s.call(acpCall{What: "open"}, "session/new", with)
		return
	}
	with["sessionId"] = s.Name
	s.call(acpCall{What: "open"}, "session/resume", with)
}

func (s *acpSession) Say(in Input, st Settings) Result {
	if s.Lost || s.known(in.ID) {
		return Result{}
	}
	s.Settings = st
	s.Waiting = append(s.Waiting, in)
	s.next()
	return s.take()
}

// prompt writes one; input is empty when it is not the user's.
func (s *acpSession) prompt(input, text string) {
	if strings.HasPrefix(text, "/") {
		text = " " + text // else it is a command of the program's: /compact
	}
	s.put("prompt", input, text)
	s.sign(input)
}

func (s *acpSession) put(what, value, text string) {
	s.call(acpCall{what, value}, "session/prompt", map[string]any{
		"sessionId": s.Name, "prompt": []any{map[string]any{"type": "text", "text": text}},
	})
}

// next gives what waits: into the turn that runs, or to begin one.
func (s *acpSession) next() {
	if s.Lost {
		return
	}
	if s.Turn != "" {
		// While it waits for an answer it takes nothing.
		if s.Stopping || s.Late || len(s.Requests) > 0 {
			return
		}
		for _, text := range s.Below {
			s.prompt("", text)
		}
		s.Below = nil
		if len(s.Refusals) > 0 {
			return // it is about to stop, and is told these first
		}
		if len(s.Stops) > 0 && len(s.Ending) == 0 && len(s.Waiting) == 0 {
			s.prompt("", s.informing(""))
		}
		for _, in := range s.Waiting {
			s.give(in)
		}
		s.Waiting = nil
		return
	}
	if len(s.Waiting) == 0 && s.Short == "" || slices.ContainsFunc(slices.Collect(maps.Values(s.Calls)), func(c acpCall) bool { return c.What != "idle" }) {
		return
	}
	if !s.Ready {
		s.open() // it could not before
		return
	}
	if want := cmp.Or(s.Settings.Model, s.Own.Model); want != s.Now.Model {
		s.set("model", s.ModelOption, want)
		return
	}
	// The effort stays with another model, unless that does not offer it.
	want := cmp.Or(s.Settings.Effort, s.Own.Effort)
	if want != s.Now.Effort && (s.Settings.Effort != "" || slices.Contains(s.Efforts, want)) {
		s.set("effort", s.EffortOption, want)
		return
	}
	if s.Short == shorterWanted {
		s.Short, s.Aside = shorterAsked, ""
		s.put("compact", "", s.vendor.Compact)
		s.call(acpCall{What: "compacting"}, "_letterati/sign", map[string]any{})
		return
	}
	s.Now.Free = s.Settings.Free
	// One after the other: the rest follows once the turn runs.
	in := s.Waiting[0]
	s.Waiting = s.Waiting[1:]
	s.give(in)
}

func (s *acpSession) give(in Input) {
	s.Written = append(s.Written, written{Input: in})
	s.prompt(in.ID, s.informing(in.Text))
}

func (s *acpSession) set(what, option, value string) {
	s.call(acpCall{what, value}, "session/set_config_option", map[string]any{"sessionId": s.Name, "configId": option, "value": value})
}

func (s *acpSession) Compact() Result {
	s.wantsShorter()
	s.next()
	return s.take()
}

func (s *acpSession) Settle(st Settings) Result {
	s.Settings = st // it hears of it with the next turn
	return s.take()
}

// Stop ends all that it does: the protocol knows no difference between what it
// waits for and what it left in the background.
func (s *acpSession) Stop() Result {
	if s.halts() && s.Turn == "" {
		s.cancels()
	}
	if s.Lost || s.Turn == "" || s.Stopping {
		return s.take()
	}
	s.Stopping = true
	for _, p := range s.Requests {
		s.choose(p.Key, "")
	}
	s.cancel()
	return s.take()
}

func (s *acpSession) Tasks() []Task {
	var out []Task
	for _, o := range s.Open {
		switch {
		case o.Step.Kind == Agent:
			out = append(out, Task{o.Turn, o.Step.Key, o.Task != ""})
		case o.Step.Kind == Command && o.Left:
			out = append(out, Task{o.Turn, o.Step.Key, s.vendor.End(o.Step.Key) != ""})
		}
	}
	for _, key := range slices.Sorted(maps.Keys(s.Background)) {
		out = append(out, Task{s.Background[key].Turn, key, s.vendor.End(key) != ""})
	}
	return out
}

func (s *acpSession) End(key string) Result {
	o := s.step(key)
	switch {
	case s.Lost:
	case s.Background[key].Turn != "", o != nil && o.Step.Kind == Command:
		if end := s.vendor.End(key); end != "" {
			s.ends(key)
			s.out.Run = append(s.out.Run, end)
		}
	case o != nil && o.Step.Kind == Agent && o.Task != "":
		s.ends(key)
		for _, p := range slices.Clone(s.Requests) {
			if p.Agent == key {
				s.choose(p.Key, "")
				s.withdraw(p.ID)
			}
		}
		// Nothing tells of its end but that this has arrived.
		s.write(map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]any{"sessionId": o.Task}})
		s.call(acpCall{"ended", key}, "_letterati/sign", map[string]any{})
	}
	return s.take()
}

func (s *acpSession) cancels() {
	s.write(map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]any{"sessionId": s.Name}})
}

func (s *acpSession) cancel() {
	s.cancels()
	if s.calls("prompt") {
		s.sign("")
		return
	}
	s.rests() // nothing else tells of the end
}

// rests finds out whether a turn is over that it began by itself.
func (s *acpSession) rests() {
	s.Rests = true
	if !s.calls("idle") {
		s.put("idle", strconv.Itoa(s.Stirred), s.vendor.Idle)
	}
}

func (s *acpSession) Answer(request string, d Decision) Result {
	p, ok := s.answer(request)
	if !ok {
		return Result{}
	}
	var options [2]string
	_ = json.Unmarshal(p.Input, &options)
	switch d.How {
	case Deny:
		// The answer has no place for a reason, and the program stops at it
		// without a word. A subagent does, and its program goes on waiting.
		s.refused(p, options[1], s.refusal(d))
	case ApproveRoom:
		for _, g := range p.Grants {
			var grant acpGrant
			_ = json.Unmarshal(g, &grant)
			s.Grants = append(s.Grants, grant)
			s.tell(Granted{g})
		}
		s.choose(p.Key, options[0])
	default:
		s.choose(p.Key, options[0])
	}
	// This may be written twice, and so has nothing else in it: what waits
	// follows with the sign.
	s.sign("")
	return s.take()
}

// refused refuses what a request is about, and has it told why.
func (s *acpSession) refused(p pending, option, why string) {
	if p.Agent == "" {
		s.Refusals = append(s.Refusals, why)
	} else {
		s.Below = append(s.Below, why)
	}
	s.Refused = append(s.Refused, p.Form)
	s.choose(p.Key, option)
}

// choose answers a request with one of its options, or with none.
func (s *acpSession) choose(key json.RawMessage, option string) {
	outcome := map[string]any{"outcome": "cancelled"}
	if option != "" {
		outcome = map[string]any{"outcome": "selected", "optionId": option}
	}
	s.write(map[string]any{"jsonrpc": "2.0", "id": key, "result": map[string]any{"outcome": outcome}})
}

func (s *acpSession) Ended(errors string) Result {
	s.said()
	s.gone(errors)
	s.lost(s.Background)
	s.Background, s.Calls, s.Used = nil, nil, nil
	return s.take()
}

func (s *acpSession) Busy() bool {
	return s.Turn != "" || s.Short != "" || len(s.Written)+len(s.Waiting)+len(s.Open)+len(s.Requests)+len(s.Background) > 0
}

func (s *acpSession) Unanswered() bool {
	for _, c := range s.Calls {
		if c.What != "prompt" && c.What != "idle" && c.What != "compact" { // each has a sign, or needs none
			return !s.Lost
		}
	}
	return false
}

type acpLine struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		Session string `json:"sessionId"`
		Update  struct {
			Kind string `json:"sessionUpdate"`
			acpTool
			Message string `json:"messageId"`
			Used    int64  `json:"used"`
			Size    int64  `json:"size"`
			Entries []struct {
				Content string `json:"content"`
				Status  string `json:"status"`
			} `json:"entries"`
		} `json:"update"`

		Tool    acpTool `json:"toolCall"`
		Options []struct {
			ID   string `json:"optionId"`
			Kind string `json:"kind"`
		} `json:"options"`
	} `json:"params"`
	Result struct {
		Session string      `json:"sessionId"`
		Options []acpOption `json:"configOptions"`
		Stop    string      `json:"stopReason"`
	} `json:"result"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type acpOption struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Current  string `json:"currentValue"`
	Options  []struct {
		Value string `json:"value"`
	} `json:"options"`
}

func (s *acpSession) Line(line []byte) Result {
	var l acpLine
	if s.Lost || !understood(line, &l) {
		return Result{}
	}
	switch {
	case l.Method == "" && len(l.ID) > 0:
		s.answered(&l)
	case l.Method == "":
		if own, ok := s.vendor.Configured(line); ok {
			s.Own = own
		}
	case l.Method == "session/update" && l.Params.Session == s.Name:
		s.told(&l)
	case l.Method == "session/request_permission" && l.Params.Session == s.Name:
		s.asked(&l)
	case len(l.ID) > 0:
		s.cannot(s.Turn, s.vendor.Name)
		s.write(map[string]any{"jsonrpc": "2.0", "id": l.ID, "error": map[string]any{"code": -32601, "message": "not supported: " + l.Method}})
	}
	s.next()
	return s.take()
}

// acpSignedOut is the protocol's code for that.
const acpSignedOut = -32000

// answered takes in the answer to a request.
func (s *acpSession) answered(l *acpLine) {
	var id string
	_ = json.Unmarshal(l.ID, &id)
	c, ok := s.Calls[id]
	if !ok {
		return
	}
	delete(s.Calls, id)
	var p *Problem
	if l.Error != nil {
		p = &Problem{Kind: s.vendor.Problem(l.Error.Message), Detail: l.Error.Message}
		if l.Error.Code == acpSignedOut {
			p.Kind = ProblemSignedOut
		}
	}
	switch c.What {
	case "sign":
		s.took(c.Value)
	case "compacting":
		s.compacting()
		if s.Halting {
			s.cancels() // one that comes right behind its prompt gets lost
		}
	case "compact":
		s.shorter(l.Result.Stop, p)
	case "ended":
		s.end(c.Value, Stopped, nil)
	case "open":
		switch {
		case p == nil:
			s.Ready, s.Name = true, cmp.Or(s.Name, l.Result.Session)
			s.offers(l.Result.Options)
			s.Own.Model, s.Own.Effort = cmp.Or(s.Own.Model, s.Now.Model), cmp.Or(s.Own.Effort, s.Now.Effort)
		case s.Name != "" && s.vendor.Lost(l.Error.Code, l.Error.Message):
			s.forget()
		default:
			s.refuse(*p)
		}
	case "model":
		if p != nil {
			s.refuse(Problem{Kind: ProblemModel, Detail: p.Detail})
			return
		}
		// It may know the model by another name than it was asked for.
		s.offers(l.Result.Options)
		s.Now.Model = c.Value
	case "effort":
		if p != nil {
			s.refuse(*p)
			return
		}
		s.Now.Effort = c.Value
	case "idle":
		switch {
		case s.Turn == "" || s.calls("prompt"):
		case s.Stopping || s.Rests && c.Value == strconv.Itoa(s.Stirred):
			s.over(nil)
		case s.Rests:
			s.rests()
		}
	case "prompt":
		s.prompted(c.Value, l.Result.Stop, p)
	}
}

// shorter takes in the end of making the conversation shorter. How long it is now, the
// next call to the model shows.
func (s *acpSession) shorter(stop string, p *Problem) {
	said := strings.TrimSpace(s.Aside)
	s.Aside = ""
	why, failed := s.vendor.Failed(said)
	switch {
	case p != nil:
		s.compacted(Failed, p)
	case stop == "cancelled":
		s.compacted(Stopped, nil)
	case failed:
		s.compacted(Failed, &Problem{Kind: s.vendor.Problem(why), Detail: why})
	case said != "" || stop != "end_turn":
		s.compacted(Failed, &Problem{Kind: ProblemOther, Detail: cmp.Or(said, stop)})
	default:
		s.shortened()
		s.compacted(Done, nil)
	}
	if s.Turn != "" && !s.Stopping {
		s.rests() // one that it began by itself, of whose end nothing tells
	}
}

// offers takes in the settings there are.
func (s *acpSession) offers(options []acpOption) {
	s.Now.Effort, s.Efforts = "", nil
	for _, o := range options {
		switch o.Category {
		case "model":
			s.ModelOption, s.Now.Model = o.ID, o.Current
		case "thought_level":
			s.EffortOption, s.Now.Effort = o.ID, o.Current
			for _, one := range o.Options {
				s.Efforts = append(s.Efforts, one.Value)
			}
		}
	}
	// A model that offers none may still be asked for one, and says so.
	s.EffortOption = cmp.Or(s.EffortOption, "thought_level")
}

// took says that the program has an input.
func (s *acpSession) took(id string) {
	i := slices.IndexFunc(s.Written, func(in written) bool { return in.ID == id })
	if i < 0 {
		return
	}
	s.Written = slices.Delete(s.Written, i, i+1)
	if s.Turn == "" {
		s.begin(false)
	}
	if !s.Alone {
		s.said()
		s.words("")
	}
	// Else it may have been quicker to answer than to give the sign, and what
	// it said is the answer.
	s.Alone = false
	s.heard(id, s.Turn)
}

// prompted takes in the end of a prompt.
func (s *acpSession) prompted(input, stop string, p *Problem) {
	i := slices.IndexFunc(s.Written, func(in written) bool { return in.ID == input })
	if p != nil && i >= 0 && s.Turn != "" {
		// It is not taken in now: something waits for the user, or it comes
		// too late and begins the next turn.
		s.Waiting = append(s.Waiting, s.Written[i].Input)
		s.Written = slices.Delete(s.Written, i, i+1)
		s.Late = len(s.Requests) == 0
		return
	}
	s.took(input)
	if s.Turn == "" || s.calls("prompt") {
		return // the turn goes on with the one after it
	}
	if p == nil && stop != "end_turn" && stop != "cancelled" {
		p = &Problem{Kind: ProblemOther, Detail: stop}
	}
	if stop == "cancelled" {
		s.Stopping = true // by somebody
	}
	s.over(p)
}

// over ends the turn that runs, or goes on with it when there is something to
// say to what the user refused.
func (s *acpSession) over(p *Problem) {
	if why, failed := s.vendor.Failed(s.Saying.Text); failed && !s.Stopping && p == nil {
		p = &Problem{Kind: s.vendor.Problem(why), Detail: why}
		s.Saying = acpWords{} // it is told once
	}
	if !s.Stopping && p == nil && len(s.Refusals)+len(s.Below) > 0 {
		text := strings.Join(append(s.Refusals, s.Below...), "\n\n")
		s.Refusals, s.Below = nil, nil
		s.prompt("", text)
		return
	}
	state := Done
	switch {
	case s.Stopping:
		state, p = Stopped, nil
	case p != nil:
		state = Failed
	}
	s.said()
	for _, o := range slices.Clone(s.Open) {
		switch {
		case slices.Contains(s.Refused, o.Step.Key): // a subagent's
			s.end(o.Step.Key, Stopped, nil)
		case state == Done && o.Step.Kind == Command && o.Step.Parent == "":
			s.Background[o.Step.Key] = s.leaves(o.Step.Key)
		}
	}
	s.ended(state, p)
	s.Alone, s.Late, s.Rests, s.Refusals, s.Below, s.Refused = false, false, false, nil, nil, nil
	for key := range s.Used {
		if s.Background[key].Turn == "" {
			delete(s.Used, key)
		}
	}
}

// stirs is told of all that it does by itself or for a prompt.
func (s *acpSession) stirs() {
	s.Stirred++
	s.Rests = false
	if s.Turn == "" {
		s.Now.Free = s.Settings.Free
		if len(s.Written) > 0 && len(s.Background) == 0 {
			// It was quicker than its sign: this is what it does about that, for
			// nothing else is there that could have moved it.
			s.took(s.Written[0].ID)
		} else {
			s.begin(true)
			s.Alone = true
		}
	}
	if s.Stopping {
		// One that comes right behind its prompt gets lost.
		s.cancel()
	}
}

// told takes in what it tells.
func (s *acpSession) told(l *acpLine) {
	u := &l.Params.Update
	switch u.Kind {
	case "agent_message_chunk", "agent_thought_chunk":
		var piece struct {
			Text string `json:"text"`
		}
		_ = understood(u.Content, &piece)
		if u.Message == "" && s.calls("idle") && !s.calls("prompt") {
			return // the answer to that
		}
		if s.shortening() && s.Turn == "" {
			if u.Kind == "agent_message_chunk" {
				s.Aside += piece.Text
			}
			return
		}
		s.stirs()
		thought := u.Kind == "agent_thought_chunk"
		if s.Saying.Thought != thought || s.Saying.Message != u.Message {
			s.said()
		}
		if s.Saying.Key == "" {
			s.Saying = acpWords{Key: s.id(), Message: u.Message, Thought: thought}
		}
		s.Saying.Text += piece.Text
		if s.Turn != "" {
			if text := strings.TrimLeft(s.Saying.Text, "\n"); strings.TrimSpace(text) != "" {
				if s.Saying.Thought {
					s.live(Live{Turn: s.Turn, Key: s.Saying.Key, Kind: LiveThought, Text: text, Replace: true})
				} else if _, failed := s.vendor.Failed(text); !failed {
					s.live(Live{Turn: s.Turn, Key: s.Saying.Key, Kind: LiveReply, Text: text, Replace: true})
				}
			}
		}
		if _, failed := s.vendor.Failed(s.Saying.Text); failed && !s.calls("prompt") {
			s.rests()
		}
	case "usage_update":
		if s.shortening() && s.Turn == "" {
			return // of the call that makes it shorter
		}
		if u.Used > 0 { // as the conversation is opened it says 0
			s.measured(Context{Tokens: u.Used, Window: u.Size})
		}
		// It comes with every answer of the model's, before the tools that
		// this uses. So the model did not wait for what was begun before, even
		// if the turn stays open for it.
		for i, o := range s.Open {
			s.Open[i].Left = o.Left || o.Step.Parent == "" && o.Step.Kind == Command
		}
		if s.Turn != "" && !s.calls("prompt") && !s.Stopping {
			s.Stirred++
			s.rests()
		}
	case "plan":
		s.stirs()
		step := Step{Key: "plan:", Kind: Plan, State: Done}
		for _, e := range u.Entries {
			state := cmp.Or(map[string]string{"in_progress": "doing", "completed": "done"}[e.Status], "open")
			step.Items = append(step.Items, Item{Text: e.Content, State: state})
		}
		s.tell(Did{s.Turn, step})
	case "tool_call", "tool_call_update":
		s.used(&u.acpTool, u.Kind == "tool_call")
	}
}

// said ends the words it was in the middle of.
func (s *acpSession) said() {
	w := s.Saying
	s.Saying = acpWords{}
	w.Text = strings.Trim(w.Text, "\n")
	switch {
	case strings.TrimSpace(w.Text) == "" || s.Turn == "":
		if w.Key != "" && s.Turn != "" {
			s.live(Live{Turn: s.Turn, Key: w.Key, Clear: true})
		}
	case w.Thought:
		s.words("")
		s.tell(Did{s.Turn, Step{Key: w.Key, Kind: Thought, State: Done, Text: w.Text}})
		s.live(Live{Turn: s.Turn, Key: w.Key, Clear: true})
	default:
		s.hold("", s.Turn, w.Key, "", w.Text)
	}
}

// acpTool is a use of a tool, as far as it was told.
type acpTool struct {
	ID        string          `json:"toolCallId"`
	Name      string          `json:"name"` // not the protocol's, but some tell it
	Title     string          `json:"title"`
	Kind      string          `json:"kind"`
	Status    string          `json:"status"`
	Input     json.RawMessage `json:"rawInput"`
	Output    json.RawMessage `json:"rawOutput"`
	Content   json.RawMessage `json:"content"`
	Locations []struct {
		Path string `json:"path"`
	} `json:"locations"`
}

// with is the tool with what is new.
func (t acpTool) with(u *acpTool) acpTool {
	t.ID, t.Status = u.ID, cmp.Or(u.Status, t.Status)
	t.Name, t.Title, t.Kind = cmp.Or(u.Name, t.Name), cmp.Or(u.Title, t.Title), cmp.Or(u.Kind, t.Kind)
	for to, from := range map[*json.RawMessage]json.RawMessage{&t.Input: u.Input, &t.Output: u.Output, &t.Content: u.Content} {
		if given(from) {
			*to = from
		}
	}
	if len(u.Locations) > 0 {
		t.Locations = u.Locations
	}
	return t
}

// used takes in what is told of a tool; begins says that it is the first.
func (s *acpSession) used(u *acpTool, begins bool) {
	was, known := s.Used[u.ID]
	if !known && !begins {
		return
	}
	t := was.with(u)
	step := s.made(&t)
	if step.State == Failed && (s.Stopping || slices.Contains(s.Refused, t.ID)) {
		step.State = Stopped
	}
	if o, ok := s.Background[t.ID]; ok {
		if step.State != Running {
			delete(s.Background, t.ID)
			delete(s.Used, t.ID)
			s.settled(&step)
			s.tell(Did{o.Turn, step})
		}
		return
	}
	if !known {
		s.stirs()
		if sub := s.vendor.Parent(t.ID); sub != "" {
			step.Parent = s.agent(sub)
		} else {
			s.said()
			s.words("")
		}
		first := step
		first.State = Running
		s.start(open{Turn: s.Turn, Step: first, Quiet: step.State != Running})
	}
	s.Used[t.ID] = t
	o := s.step(t.ID)
	if o == nil || step.State == Running || step.Kind == Agent && step.State == Done {
		if o != nil && step.State == Running && step.Kind == Command && step.Output != "" {
			s.live(Live{Turn: o.Turn, Parent: o.Step.Parent, Key: t.ID, Kind: LiveOutput, Text: step.Output, Replace: true})
		}
		return // a subagent has only begun with that
	}
	o.Quiet = false
	delete(s.Used, t.ID)
	step.Parent = o.Step.Parent
	s.end(t.ID, step.State, func(to *Step) { *to = step })
}

// agent is the step of the subagent that has a conversation. Which one began
// it is not told: when there is more than one it can be, it gets a step of its
// own.
func (s *acpSession) agent(conversation string) string {
	var it []*open
	for i, o := range s.Open {
		if o.Step.Kind == Agent && o.Task == conversation {
			return o.Step.Key
		}
		if o.Step.Kind == Agent && o.Task == "" {
			it = append(it, &s.Open[i])
		}
	}
	if len(it) == 1 {
		it[0].Task = conversation
		return it[0].Step.Key
	}
	s.start(open{Turn: s.Turn, Task: conversation, Step: Step{Key: conversation, Kind: Agent, State: Running}})
	return conversation
}

// made is a tool call as a step.
func (s *acpSession) made(t *acpTool) Step {
	step := Step{Key: t.ID, State: cmp.Or(map[string]State{"completed": Done, "failed": Failed}[t.Status], Running)}
	var parts []struct {
		Type    string `json:"type"`
		Content struct {
			Text string `json:"text"`
		} `json:"content"`
		Path string  `json:"path"`
		Old  *string `json:"oldText"`
		New  string  `json:"newText"`
	}
	_ = understood(t.Content, &parts)
	var all content
	_ = understood(t.Content, &all)
	step.Pictures = all.pictures()
	var text []string
	for _, p := range parts {
		switch {
		case p.Type == "diff" && p.Old == nil:
			step.Files = append(step.Files, file(p.Path, "", "create", replaced("", p.New)))
		case p.Type == "diff":
			f := file(p.Path, "", "change", changed(*p.Old, p.New))
			if n := len(step.Files) - 1; n >= 0 && step.Files[n].Path == f.Path && step.Files[n].Kind == f.Kind {
				// One change in several places, each told by itself.
				f = file(f.Path, "", f.Kind, step.Files[n].Diff+f.Diff)
				step.Files = step.Files[:n]
			}
			step.Files = append(step.Files, f)
		case p.Content.Text != "":
			text = append(text, p.Content.Text)
		}
	}
	step.Output = strings.Join(text, "\n")
	path := ""
	if len(t.Locations) > 0 {
		path = t.Locations[0].Path
	}
	switch {
	case t.Kind == "execute":
		step.Kind, step.Command = Command, t.Title
	case t.Kind == "edit" && len(step.Files)+len(path) > 0:
		if step.Kind = Edit; len(step.Files) == 0 {
			step.Files = []File{{Path: path, Kind: "change"}}
		}
	case t.Kind == "read", t.Kind == "search":
		step.Kind, step.Name, step.Detail = Look, t.Kind, cmp.Or(path, t.Title)
		if t.Kind == "search" {
			step.Detail = t.Title
		}
	case t.Kind == "fetch":
		step.Kind, step.Name, step.Detail = Web, t.Kind, t.Title
	default:
		step.Kind, step.Name, step.Input = Tool, cmp.Or(t.Name, t.Title), object(beyond(t.Input, s.vendor.Why))
	}
	s.vendor.Refine(t, s.Room, &step)
	if step.State != Failed && (step.Kind == Look || step.Kind == Web || step.Kind == Edit) {
		step.Output = ""
	}
	return step
}

// asked takes in a request for approval.
func (s *acpSession) asked(l *acpLine) {
	p := &l.Params
	p.Tool.Status = "pending"
	if s.Stopping {
		s.choose(l.ID, "")
		return
	}
	s.used(&p.Tool, true)
	if o, ok := s.Used[p.Tool.ID]; ok {
		p.Tool = o
	}
	o := s.step(p.Tool.ID)
	wait := pending{Key: l.ID, Form: p.Tool.ID}
	var options [2]string
	for _, one := range p.Options {
		switch one.Kind {
		case "allow_once":
			options[0] = one.ID
		case "reject_once":
			options[1] = one.ID
		}
	}
	wait.Input = mustJSON(options)
	step := s.made(&p.Tool)
	ask := Request{Step: step.Key, Kind: step.Kind, Command: step.Command, Directory: step.Directory, Files: step.Files}
	var why string
	_ = json.Unmarshal(beyond(p.Tool.Input)[s.vendor.Why], &why)
	ask.Why = why
	// A yes allows all of the input, so all of it is shown.
	more := beyond(p.Tool.Input, append(s.vendor.Shown(p.Tool.Input), s.vendor.Why)...)
	var grants []acpGrant
	switch {
	case step.Kind == Command && step.Command != "":
		ask.Scope, grants = step.Command, []acpGrant{{Command: step.Command, Directory: step.Directory}}
	case step.Kind == Edit && step.Files[0].Diff != "":
		var names []string
		for _, f := range step.Files {
			grants, names = append(grants, acpGrant{File: f.Path}), append(names, f.Path)
		}
		ask.Scope = strings.Join(names, "\n")
	default:
		ask.Kind, ask.Command, ask.Directory, ask.Files = Tool, "", "", nil
		if ask.Name = step.Name; step.Kind != Tool {
			ask.Name = cmp.Or(p.Tool.Name, p.Tool.Title) // the step says only what sort it is
		}
		ask.Scope, grants = ask.Name, []acpGrant{{Tool: ask.Name}}
		more = nil
		if ask.Input = step.Input; !given(ask.Input) {
			ask.Input = object(beyond(p.Tool.Input, s.vendor.Why))
		}
	}
	if len(more) > 0 {
		ask.Input, ask.Scope, grants = object(more), "", nil
	}
	turn := s.Turn
	if o != nil {
		turn, wait.Agent = o.Turn, o.Step.Parent
	}
	switch {
	case options[0] == "" || ask.Kind == Tool && ask.Name == "":
		s.cannot(turn, s.vendor.Name)
		s.refused(wait, options[1], s.Phrases.Unasked)
	case s.Now.Free, s.Tools != nil && step.Kind == Tool && slices.Contains(s.Tools.Has, step.Name),
		len(grants) > 0 && !slices.ContainsFunc(grants, func(g acpGrant) bool { return !slices.Contains(s.Grants, g) }):
		s.choose(l.ID, options[0])
	default:
		for _, g := range grants {
			wait.Grants = append(wait.Grants, mustJSON(g))
		}
		s.ask(turn, ask, wait)
	}
}
