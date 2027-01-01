package driver

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// base is what a session of any vendor keeps, and how it tells of things.
type base struct {
	// Seed and Made make the ids. They are the same ones when a session goes
	// on from where it was written down.
	Seed uuid.UUID
	Made int

	Phrases Phrases
	// Room is the server that has the tools of the room.
	Room string
	// Name is the vendor's for the conversation. Opened is the one that was
	// told: there is nothing to go on with before the first input is in.
	Name, Opened string
	// Settings are those wanted for the next turn.
	Settings Settings
	// Waiting are the inputs that are to begin the next turn, not written yet.
	Waiting []Input
	// Written are those the program has not said it has.
	Written []written
	// Lost says that the conversation is not there. Nothing goes on then.
	Lost bool

	// Turn is the one that runs, Stopping whether it was told to end.
	Turn     string
	Stopping bool
	// Open are the steps that go on, those of a subagent too, and Requests
	// what waits for the user.
	Open     []open
	Requests []pending
	// Ending are the steps the user wants ended, each for as long as it goes on,
	// and Stops what they ended that the model is to be told of.
	Ending, Stops []string
	// Held are the last words of each agent, by the key of its step: whether
	// they are the last is only known when something else comes, or the end.
	Held map[string]held
	// Length is how long the conversation is, once this process has said so.
	Length *Context
	// Short is how far Compact has come, and Halting says that this is to stop.
	Short   shorter
	Halting bool

	out Result
}

// shorter is how far it is that the conversation is made shorter because the user wants
// that.
type shorter string

const (
	shorterWanted shorter = "wanted" // it waits for the end of a turn
	shorterAsked  shorter = "asked"  // the program was told, and has not shown that it knows
	shorterRuns   shorter = "runs"
)

type written struct {
	Input
	// Arrived says that the program has them, though not yet in a turn.
	Arrived bool
}

// open is a step that goes on.
type open struct {
	Turn string
	Step Step
	// Task is the vendor's name for what does it, if it has one.
	Task string
	// Apart says that nobody waits for its end, which may come after the
	// turn's.
	Apart bool
	// Left says that whoever began it does not wait for it any more, though it
	// has a part in the turn until that ends.
	Left bool
	// Quiet says that nothing is told of it before its end.
	Quiet bool
	// Message is what a tool of the vendor's own server was used in. Its end
	// may never be told.
	Message string
}

type held struct{ Turn, Key, Text, Message string }

// pending is a request that waits.
type pending struct {
	ID string
	// Key is the vendor's name for it, as JSON.
	Key json.RawMessage
	// Agent is the key of the step of the subagent that asked.
	Agent string
	// Input is what has to be given back with a yes, and Grants what approving
	// it for the room allows.
	Input  json.RawMessage
	Grants []json.RawMessage
	// Form is the way in which the vendor wants the answer.
	Form string
}

func begun(o Open) base {
	b := base{Seed: uuid.New(), Phrases: o.Phrases, Name: o.Session, Opened: o.Session, Settings: o.Settings, Stops: o.Stops, Held: map[string]held{}}
	if o.Tools != nil {
		b.Room = o.Tools.Name
	}
	return b
}

// tool is what a tool of an MCP server is called. Those of the room are known
// without saying whose they are.
func (b *base) tool(server, name string) string {
	if server == b.Room {
		return name
	}
	return server + "." + name
}

// take is what came of a call.
func (b *base) take() Result {
	r := b.out
	b.out = Result{}
	return r
}

func (b *base) tell(h ...Happening) { b.out.What = append(b.out.What, h...) }

func (b *base) live(l ...Live) { b.out.Live = append(b.out.Live, l...) }

// write puts a line to the program.
func (b *base) write(v any) {
	b.out.Write = append(append(b.out.Write, mustJSON(v)...), '\n')
}

// id makes one that nothing else has.
func (b *base) id() string {
	b.Made++
	return uuid.NewSHA1(b.Seed, []byte(strconv.Itoa(b.Made))).String()
}

func (b *base) begin(alone bool) {
	b.Turn, b.Stopping = b.id(), false
	b.tell(TurnBegan{Turn: b.Turn, Alone: alone})
}

// heard says that the program has an input, and in which turn.
func (b *base) heard(id, turn string) {
	if b.Name != b.Opened {
		b.Opened = b.Name
		b.tell(Opened{Session: b.Name})
	}
	b.tell(Taken{Input: id, Turn: turn})
}

// before tells of an input that the program had already before this process
// was started. It is not acted on again: whatever it was, it may have been
// done.
func (b *base) before(id string) {
	turn := b.id()
	b.tell(TurnBegan{Turn: turn})
	b.heard(id, turn)
	b.notice(turn, b.Phrases.HeardBefore)
	b.tell(TurnEnded{Turn: turn, State: Done})
}

// forget says that there is no such conversation. Nothing goes on then.
func (b *base) forget() {
	b.Lost, b.Waiting, b.Written, b.Short, b.Halting = true, nil, nil, "", false
	b.tell(Lost{})
}

// wantsShorter notes that the conversation is to be made shorter, if that can be.
func (b *base) wantsShorter() {
	if !b.Lost && b.Short == "" {
		b.Short = shorterWanted
	}
}

// shortening says that the program was told to make the conversation shorter, and is not
// done with it: nothing is said to it meanwhile.
func (b *base) shortening() bool { return b.Short == shorterAsked || b.Short == shorterRuns }

// halts has the driver stop that: true when the program has to be told.
func (b *base) halts() bool {
	if b.Short == shorterWanted {
		b.compacted(Stopped, nil)
	}
	if !b.shortening() || b.Halting {
		return false
	}
	b.Halting = true
	return true
}

// compacting says that the program is at it.
func (b *base) compacting() {
	if b.Short == shorterAsked {
		b.Short = shorterRuns
		is := Compacting{}
		if b.Length != nil {
			is.Tokens = b.Length.Tokens
		}
		b.tell(is)
	}
}

// compacted says how that went. What was to stop and did not come to a good end was
// stopped, whatever the program says to it.
func (b *base) compacted(state State, p *Problem) {
	if b.Short == "" {
		return
	}
	if b.Halting && state != Done {
		state, p = Stopped, nil
	}
	b.Short, b.Halting = "", false
	b.tell(Compacted{State: state, Problem: p})
}

// refuse ends a turn that never began, because the program would not have the
// settings. What was to be done before it does not come to anything either.
func (b *base) refuse(p Problem) {
	b.compacted(Failed, &p)
	if len(b.Waiting) == 0 {
		return
	}
	turn := b.id()
	b.tell(TurnBegan{Turn: turn})
	for _, in := range b.Waiting {
		b.tell(Taken{Input: in.ID, Turn: turn})
	}
	b.Waiting = nil
	b.tell(TurnEnded{Turn: turn, State: Failed, Problem: &p})
}

// cannot tells that somebody asked for something that nobody can give here.
func (b *base) cannot(turn, who string) {
	if turn == "" && len(b.Open) > 0 {
		turn = b.Open[len(b.Open)-1].Turn
	}
	if turn != "" {
		b.notice(turn, phrase(b.Phrases.CannotAsk, who))
	}
}

func (b *base) notice(turn, text string) {
	b.tell(Did{turn, Step{Key: b.id(), Kind: Notice, State: Done, Text: text}})
}

// known says whether an input was given already.
func (b *base) known(id string) bool {
	return slices.ContainsFunc(b.Waiting, func(in Input) bool { return in.ID == id }) ||
		slices.ContainsFunc(b.Written, func(in written) bool { return in.ID == id })
}

// step is one that goes on, or nil. It is good until another begins or ends.
func (b *base) step(key string) *open {
	if i := slices.IndexFunc(b.Open, func(o open) bool { return o.Step.Key == key }); i >= 0 {
		return &b.Open[i]
	}
	return nil
}

// turnOf is the turn that the steps of an agent belong to; empty when there is
// none. The key is empty for the program itself.
func (b *base) turnOf(agent string) string {
	if agent == "" {
		return b.Turn
	}
	if o := b.step(agent); o != nil {
		return o.Turn
	}
	return ""
}

func (b *base) start(o open) {
	b.Open = append(b.Open, o)
	if !o.Quiet {
		b.tell(Did{o.Turn, o.Step})
	}
}

// ends notes that the user wants a step ended.
func (b *base) ends(key string) {
	if !slices.Contains(b.Ending, key) {
		b.Ending = append(b.Ending, key)
	}
}

// settled is told of a step before its end is. One that the user wanted ended was
// stopped, unless it was quicker and came to a good end by itself.
func (b *base) settled(step *Step) {
	i := slices.Index(b.Ending, step.Key)
	if i < 0 {
		return
	}
	b.Ending = slices.Delete(b.Ending, i, i+1)
	if step.Kind != Agent && step.ExitCode != nil && *step.ExitCode == 0 {
		return
	}
	step.State = Stopped
	b.stopped(*step)
}

// resisted says that a step goes on that was to be ended.
func (b *base) resisted(o open) {
	if i := slices.Index(b.Ending, o.Step.Key); i >= 0 {
		b.Ending = slices.Delete(b.Ending, i, i+1)
		b.tell(Resisted{o.Turn, o.Step.Key})
	}
}

// mostStops is how much is told of what the user ended, the latest, and mostStop how
// much of each, in characters.
const (
	mostStops = 20
	mostStop  = 300
)

// stopped notes what the model is to be told of.
func (b *base) stopped(step Step) {
	what := cmp.Or(step.Name, "subagent")
	if step.Kind != Agent {
		what = "`" + cmp.Or(step.Command, step.Detail) + "`"
	}
	if r := []rune(what); len(r) > mostStop {
		what = string(r[:mostStop]) + "…"
	}
	b.Stops = append(b.Stops, what)
	b.Stops = b.Stops[max(0, len(b.Stops)-mostStops):]
}

func (b *base) Untold() []string { return b.Stops }

func (b *base) Printing() []Printing { return nil }

func (b *base) Context() *Context { return b.Length }

// mostTokens is more than any model takes. What a program says beyond that is not
// so.
const mostTokens = 1_000_000_000

// measured takes in how long the conversation is, as the program says; with 0 nobody
// knows.
func (b *base) measured(c Context) {
	for _, n := range []*int64{&c.Tokens, &c.Window, &c.Limit} {
		if *n < 0 || *n > mostTokens {
			*n = 0
		}
	}
	b.Length = &c
}

// shortened says that the conversation is not as long any more as was said before.
func (b *base) shortened() {
	if b.Length == nil {
		b.Length = &Context{}
	}
	b.Length.Tokens = 0
}

// informing is what the model is told of what the user ended, once, and before what
// they say; without anything to tell it is that alone.
func (b *base) informing(text string) string {
	if len(b.Stops) == 0 {
		return text
	}
	what := phrase(b.Phrases.Stopped, strings.Join(b.Stops, ", "))
	b.Stops = nil
	return strings.TrimSpace(what + "\n\n" + text)
}

// leaves tells that a turn does not wait for a command any more, which goes on. It is
// told of again when it ends.
func (b *base) leaves(key string) open {
	i := slices.IndexFunc(b.Open, func(o open) bool { return o.Step.Key == key })
	o := b.Open[i]
	b.Open = slices.Delete(b.Open, i, i+1)
	told := o.Step
	told.State = Done
	b.tell(Did{o.Turn, told})
	return o
}

// lost tells of what was to be ended in the background, and has with the process.
func (b *base) lost(background map[string]open) {
	for _, name := range slices.Sorted(maps.Keys(background)) {
		if o := background[name]; slices.Contains(b.Ending, o.Step.Key) {
			b.settled(&o.Step)
			b.tell(Did{o.Turn, o.Step})
		}
	}
}

// end ends a step, and with an agent all that it does.
func (b *base) end(key string, state State, change func(*Step)) {
	i := slices.IndexFunc(b.Open, func(o open) bool { return o.Step.Key == key })
	if i < 0 {
		return
	}
	o := b.Open[i]
	b.Open = slices.Delete(b.Open, i, i+1)
	if o.Step.Kind == Agent && slices.Contains(b.Ending, key) {
		state = Stopped
	}
	b.over(key, state)
	o.Step.State = state
	if change != nil {
		change(&o.Step)
	}
	b.settled(&o.Step)
	if h, ok := b.Held[key]; ok && strings.TrimSpace(h.Text) == strings.TrimSpace(o.Step.Output) {
		delete(b.Held, key) // its report is what it said last
	}
	b.words(key)
	if !o.Quiet {
		b.tell(Did{o.Turn, o.Step})
	}
	b.live(Live{Turn: o.Turn, Key: key, Clear: true})
	if o.Step.Kind == Agent {
		b.live(Live{Turn: o.Turn, Parent: key, Clear: true})
	}
}

// over ends what an agent was waiting for when it has ended itself. Unless it
// was stopped, there is no telling why that has no end of its own.
func (b *base) over(agent string, state State) {
	if state != Stopped {
		state = Unanswered
	}
	for {
		i := slices.IndexFunc(b.Open, func(o open) bool { return o.Step.Parent == agent && !o.Apart })
		if i < 0 {
			break
		}
		b.end(b.Open[i].Step.Key, state, nil)
	}
	for _, r := range slices.Clone(b.Requests) {
		if r.Agent == agent {
			b.withdraw(r.ID)
		}
	}
}

// hold keeps words back until it is known whether they are the last.
func (b *base) hold(agent, turn, key, message, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if h, ok := b.Held[agent]; ok && message != "" && h.Message == message {
		h.Text += "\n\n" + text
		b.Held[agent] = h
		return
	}
	b.words(agent)
	b.Held[agent] = held{Turn: turn, Key: key, Text: text, Message: message}
}

// words tells of what an agent said before something else.
func (b *base) words(agent string) {
	if h, ok := b.Held[agent]; ok {
		delete(b.Held, agent)
		b.tell(Did{h.Turn, Step{Key: h.Key, Parent: agent, Kind: Words, State: Done, Text: h.Text}})
		b.live(
			Live{Turn: h.Turn, Parent: agent, Kind: LiveReply, Clear: true},
			Live{Turn: h.Turn, Parent: agent, Kind: LiveWords, Clear: true},
		)
	}
}

// ended ends the turn that runs. What it said last is for everybody only when
// it came to its end.
func (b *base) ended(state State, p *Problem) {
	b.over("", state)
	say := ""
	if state == Done {
		say = b.Held[""].Text
		delete(b.Held, "")
	}
	b.words("")
	turn := b.Turn
	b.Turn, b.Stopping = "", false
	b.live(Live{Turn: turn, Clear: true, AllParents: true})
	b.tell(TurnEnded{Turn: turn, State: state, Say: say, Problem: p})
}

// gone ends all there is, with the process.
func (b *base) gone(said string) {
	if b.Halting || b.Short == shorterRuns {
		b.compacted(Failed, &Problem{Kind: ProblemEnded, Detail: strings.TrimSpace(said)})
	}
	b.Short = ""
	state := Unanswered
	if b.Stopping {
		state = Stopped
	}
	for len(b.Open) > 0 {
		o := b.Open[len(b.Open)-1]
		b.end(o.Step.Key, state, nil)
	}
	for _, r := range slices.Clone(b.Requests) {
		b.withdraw(r.ID)
	}
	if b.Turn == "" {
		return
	}
	if b.Stopping {
		b.ended(Stopped, nil)
	} else {
		b.ended(Failed, &Problem{Kind: ProblemEnded, Detail: strings.TrimSpace(said)})
	}
}

func (b *base) ask(turn string, r Request, p pending) {
	p.ID = b.id()
	r.ID = p.ID
	b.Requests = append(b.Requests, p)
	b.tell(Asked{turn, r})
}

// answer takes a request off those that wait.
func (b *base) answer(id string) (pending, bool) {
	i := slices.IndexFunc(b.Requests, func(p pending) bool { return p.ID == id })
	if i < 0 {
		return pending{}, false
	}
	p := b.Requests[i]
	b.Requests = slices.Delete(b.Requests, i, i+1)
	return p, true
}

func (b *base) withdraw(id string) {
	if _, ok := b.answer(id); ok {
		b.tell(Withdrawn{Request: id})
	}
}

// refusal is what the model is told when the user refuses.
func (b *base) refusal(d Decision) string {
	if strings.TrimSpace(d.Reason) == "" {
		return b.Phrases.Denied
	}
	return phrase(b.Phrases.DeniedBecause, d.Reason)
}

// phrase puts something into a phrase. Without a place for it, it stands
// alone.
func phrase(p, what string) string {
	if !strings.Contains(p, "%s") {
		return what
	}
	return strings.Replace(p, "%s", what, 1)
}

// understood reads a line as far as it is as expected, and says whether it is
// JSON at all. A field that has another type in another version of the program
// is no reason to miss the rest.
func understood(line []byte, v any) bool {
	err := json.Unmarshal(line, v)
	var other *json.UnmarshalTypeError
	return err == nil || errors.As(err, &other)
}

// beyond is what an object has besides the fields that are named: of what a
// program asks to be allowed, all that the other fields of a Request do not
// show. So it has what a later version of the program adds, too.
func beyond(raw json.RawMessage, shown ...string) map[string]json.RawMessage {
	all := map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &all)
	maps.DeleteFunc(all, func(name string, value json.RawMessage) bool { return !given(value) || slices.Contains(shown, name) })
	return all
}

func given(raw json.RawMessage) bool { return len(raw) > 0 && string(raw) != "null" }

// object is a value for an Input; nil when there is nothing in it.
func object(fields map[string]json.RawMessage) json.RawMessage {
	if len(fields) == 0 {
		return nil
	}
	return mustJSON(fields)
}

// quoted makes a text one word of a shell line.
func quoted(s string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(s, "\x00", ""), "'", `'\''`) + "'"
}

// file is a change to one, with its lines counted.
func file(path, from, kind, diff string) File {
	f := File{Path: path, From: from, Kind: kind, Diff: diff}
	for line := range strings.Lines(diff) {
		switch line[0] {
		case '+':
			f.Added++
		case '-':
			f.Removed++
		}
	}
	return f
}

// replaced is a diff in which old goes and what is new comes. Where in the
// file that is, nobody knows here.
func replaced(old, new string) string {
	var out strings.Builder
	n, m := strings.Count(lined(old), "\n"), strings.Count(lined(new), "\n")
	if n+m == 0 {
		return ""
	}
	fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", min(n, 1), n, min(m, 1), m)
	for _, part := range []struct{ mark, text string }{{"-", old}, {"+", new}} {
		for line := range strings.Lines(part.text) {
			out.WriteString(part.mark + lined(line))
			if !strings.HasSuffix(line, "\n") {
				out.WriteString("\\ No newline at end of file\n")
			}
		}
	}
	return out.String()
}

// changed is a diff between two texts that are mostly the same: what differs, with
// a few lines around it. It counts the lines as if a file began with them.
func changed(old, now string) string {
	const around = 3
	a, b := slices.Collect(strings.Lines(old)), slices.Collect(strings.Lines(now))
	var out strings.Builder
	for all := differing(a, b); len(all) > 0; {
		n := 1
		for n < len(all) && all[n].from-all[n-1].to <= 2*around {
			n++
		}
		var body strings.Builder
		put := func(mark string, lines []string) {
			for _, line := range lines {
				body.WriteString(mark + lined(line))
				if !strings.HasSuffix(line, "\n") {
					body.WriteString("\\ No newline at end of file\n")
				}
			}
		}
		from := max(all[0].from-around, 0)
		to := min(all[n-1].to+around, len(a))
		begins, removed, added, at := all[0].nowFrom-(all[0].from-from), 0, 0, from
		for _, p := range all[:n] {
			put(" ", a[at:p.from])
			put("-", a[p.from:p.to])
			put("+", b[p.nowFrom:p.nowTo])
			removed, added, at = removed+p.to-p.from, added+p.nowTo-p.nowFrom, p.to
		}
		put(" ", a[at:to])
		was := to - from
		is := was - removed + added
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n%s", from+min(was, 1), was, begins+min(is, 1), is, body.String())
		all = all[n:]
	}
	return out.String()
}

// piece is where two texts differ: lines of the old one, and those there now.
type piece struct{ from, to, nowFrom, nowTo int }

// differing finds the fewest lines that differ, the way Myers does. When there are
// very many, all from the first to the last of them are one piece.
func differing(a, b []string) []piece {
	head, tail := 0, 0
	for head < min(len(a), len(b)) && a[head] == b[head] {
		head++
	}
	for tail < min(len(a), len(b))-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	whole := piece{head, len(a) - tail, head, len(b) - tail}
	a, b = a[head:len(a)-tail], b[head:len(b)-tail]
	switch {
	case len(a)+len(b) == 0:
		return nil
	case len(a) == 0 || len(b) == 0:
		return []piece{whole}
	}
	const most = 400
	bound := min(most, len(a)+len(b))
	far := make([]int, 2*bound+3) // by how many more lines of a than of b are done
	mid := bound + 1
	var before [][]int
	gone, came := make([]bool, len(a)), make([]bool, len(b))
	found := false
	for d := 0; d <= bound && !found; d++ {
		before = append(before, slices.Clone(far))
		for k := -d; k <= d; k += 2 {
			x := far[mid+k-1] + 1
			if k == -d || k != d && far[mid+k-1] < far[mid+k+1] {
				x = far[mid+k+1]
			}
			for x < len(a) && x-k < len(b) && a[x] == b[x-k] {
				x++
			}
			far[mid+k] = x
			if x >= len(a) && x-k >= len(b) {
				found = true
				break
			}
		}
	}
	if !found {
		return []piece{whole}
	}
	k := len(a) - len(b)
	for d := len(before) - 1; d > 0; d-- {
		was := before[d]
		if k == -d || k != d && was[mid+k-1] < was[mid+k+1] {
			k++
			came[was[mid+k]-k] = true
		} else {
			k--
			gone[was[mid+k]] = true
		}
	}
	var out []piece
	for i, j := 0, 0; i < len(a) || j < len(b); {
		p := piece{from: head + i, nowFrom: head + j}
		for i < len(a) && gone[i] || j < len(b) && came[j] {
			if i < len(a) && gone[i] {
				i++
			} else {
				j++
			}
		}
		p.to, p.nowTo = head+i, head+j
		if p.to > p.from || p.nowTo > p.nowFrom {
			out = append(out, p)
			continue
		}
		i, j = i+1, j+1
	}
	return out
}

// lined is a text with an end to its last line, if it has any.
func lined(s string) string {
	if s == "" || strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

// mustJSON encodes what is made here, or was read as JSON.
func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
