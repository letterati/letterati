package wake

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/notation"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/script"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/stickers"
	"github.com/letterati/letterati/internal/timeline"
)

// An agent can write a program that calls its tools (run_js, internal/script). Each of these
// calls is made as if the agent had made it itself, by the same code and with the same
// checks, and is written down in a transaction of its own (timeline.Called); only what it is
// answered with is data and not words. So a core that is killed has done what is written
// down, and does none of it again: closeCalls tells the agent how far the program came, and
// what to do then is the agent's to decide.
//
// What an agent says to somebody it has to say itself, having seen what it says it about.
// That is so whatever a model may be able to do, and holds for everything that somebody else
// reads as the agent's words.
const (
	toolRunJS    = "run_js"
	toolDescribe = "describe_function"
	// These are there for a program alone.
	toolChangeSticker = "change_sticker"
	toolDeleteSticker = "delete_sticker"
	toolCodingStatus  = "coding_agent_status"
	toolChangeAvatar  = "change_avatar"
	toolSaveAvatar    = "save_avatar"
	toolProcesses     = "list_processes"
	toolSetDirectory  = "set_room_directory"

	// maxKept is how much is kept of what a program's call was answered with, for the user to
	// look at, and maxGiven how much of a text that it was given, in characters.
	maxKept  = 4_000
	maxGiven = 4_000
)

// spoken are the tools that no program can call: by all of them somebody is told something.
var spoken = []string{toolSay, toolReact, toolPassOn, toolOpenRoom, toolInvite, toolSecretFile, toolSecretInput}

// looking are those that change nothing, and are not told of when a program fails.
var looking = []string{
	toolReadMemory, toolSearchPast, toolListRooms, toolRoomHistory, toolListWakes, toolReadAttachment, toolViewPicture, toolFindStickers, toolWebSearch, toolCodingStatus, toolProcesses, toolDescribe,
	spacetools.ReadOutput, spacetools.ReadFile,
}

// together are those of which several may run at the same time. They take long, and what one
// does is nothing to another; whoever runs two commands at once wants just that.
var together = []string{toolWebSearch, toolDrawPicture, toolCodingStatus, toolProcesses, toolReadAttachment, spacetools.RunCommand, spacetools.ReadOutput, spacetools.ReadFile}

// uncertain are those whose work is done before it is written down, since it takes long or is
// done elsewhere. That they begin is written down first.
var uncertain = []string{spacetools.RunCommand, spacetools.WriteInput, spacetools.StopProcess, spacetools.EditFile, spacetools.SaveAttachment, spacetools.CopyFile, toolWebSearch, toolDrawPicture, toolSaveAvatar}

// program is one that is running.
type program struct {
	step  int64
	place int
	code  string
	began time.Time
	// of is the wake as its calls find it. None of them changes it.
	of wake
	// looked is that the core has looked after the agent's Skills (space.go).
	looked sync.Once

	// running is the program itself, within ctx, which halt ends. names are the functions it
	// can call.
	running *script.Running
	ctx     context.Context
	halt    context.CancelCauseFunc
	names   []string
	// id is what it is known by once it is away, which is to say in the background
	// (programs.go), and ending how many calls are about to end it there.
	id     string
	away   atomic.Bool
	ending int

	mu        sync.Mutex
	calls     int
	searches  int
	drawings  int
	made      []prompt.Made
	pictures  []events.File
	strangers bool
}

// within is the program that a call is made in, with the number of the call there.
type within struct {
	*program
	number int
	// said is what the call was answered with.
	said string
}

// programTools are those by which an agent writes programs.
func (w *wake) programTools() []llm.Tool {
	return []llm.Tool{w.tool(toolRunJS, param{"code", typeText}, param{"wait_seconds", typeNumberOrNull}), w.tool(toolDescribe, param{"function", typeText})}
}

// functions are the tools as a program has them. The text of run_js has no more than an
// example of those that are there for a program alone, and describe_function says the rest.
// Where people from outside speak it has those of that conversation and no others.
func (w *wake) functions() []llm.Tool {
	out := slices.DeleteFunc(slices.Clone(w.tools), func(t llm.Tool) bool { return t.Name == toolRunJS || slices.Contains(spoken, t.Name) })
	if w.voice.Drive {
		out = append(out, w.tool(spacetools.MoveFile, param{"from_path", typeText}, param{"to_path", typeText}, param{"replace", typeYesOrNull}),
			w.tool(spacetools.DeleteFile, param{"path", typeText}))
	}
	if !w.offered(spacetools.StopProcess) { // for its programs: it has no commands then
		out = append(out, w.tool(spacetools.ReadOutput, param{"process", typeText}), w.tool(spacetools.StopProcess, param{"process", typeText}))
	}
	if w.outside() {
		return out
	}
	out = append(out, w.tool(toolChangeSticker, param{"name", typeText}, param{"new_name", typeTextOrNull}, param{"note", typeTextOrNull}, param{"favorite", typeYesOrNull}),
		w.tool(toolDeleteSticker, param{"name", typeText}))
	if w.voice.Drive {
		out = append(out, w.tool(toolChangeAvatar, param{"path", typeTextOrNull}, param{"restore", typeNumberOrNull}),
			w.tool(toolSaveAvatar, param{"whose", oneOf([]string{avatarOwn, avatarUsers})}, param{"version", typeNumberOrNull}, param{"path", typeText}))
	}
	out = append(out, w.tool(toolProcesses))
	if w.voice.Settles() {
		out = append(out, w.tool(toolSetDirectory, param{"path", typeText}))
	}
	if w.voice.MeetsCoders {
		out = append(out, w.tool(toolCodingStatus))
	}
	return out
}

// describe says all there is to say of a function that a program can call.
func (w *wake) describe(c llm.ToolCall) error {
	var args struct {
		Function string `json:"function"`
	}
	bad := json.Unmarshal(c.Args, &args) != nil
	all := w.tools
	if w.in == nil {
		all = w.functions()
	}
	i := slices.IndexFunc(all, func(t llm.Tool) bool { return t.Name == strings.TrimSpace(args.Function) })
	return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) {
		switch {
		case bad:
			return w.voice.Say("bad_arguments"), false, nil
		case i < 0:
			return w.voice.NoFunction(args.Function, all), false, nil
		}
		told, err := w.voice.Function(all[i])
		return told, true, err
	})
}

// runJS runs a program of the agent's, and waits for its end as long as the call says. After
// that it goes on in the background (programs.go).
func (w *wake) runJS(step int64, i int, c llm.ToolCall) error {
	var args struct {
		Code string `json:"code"`
		Wait *int64 `json:"wait_seconds"`
	}
	refused, others := "", w.r.running(w.agent.ID)
	switch {
	case json.Unmarshal(c.Args, &args) != nil:
		refused = w.voice.Say("bad_arguments")
	case strings.TrimSpace(args.Code) == "":
		refused = w.voice.Say("code_empty")
	case args.Wait != nil && *args.Wait < 0:
		refused = w.voice.Space(spacetools.Result{Say: "negative", Field: "wait_seconds"})
	case len(others) >= maxPrograms:
		ids := make([]string, len(others))
		for i, p := range others {
			ids[i] = p.id
		}
		refused = w.voice.ManyPrograms(maxPrograms, ids)
	}
	if refused != "" {
		return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return refused, false, nil })
	}
	wait := spacetools.DefaultWait
	if args.Wait != nil {
		wait = time.Duration(min(*args.Wait, int64(spacetools.MaxWait/time.Second))) * time.Second
	}
	// What it thought of before it was stopped has no effect.
	if err := w.stands(w.r.Pool); err != nil {
		return err
	}
	p := &program{step: step, place: i, code: args.Code, began: w.r.Clock.Now(), of: *w}
	p.of.tools, p.of.voice.InCode, p.of.lastBut = w.functions(), true, false
	zone, _, err := notation.Zone(w.zone)
	if err != nil {
		zone = time.UTC
	}
	var functions []script.Function
	for _, t := range p.of.tools {
		var takes struct {
			Required []string `json:"required"`
		}
		if err := json.Unmarshal(t.Parameters, &takes); err != nil {
			return err
		}
		functions = append(functions, script.Function{Name: t.Name, Params: takes.Required, Alone: !slices.Contains(together, t.Name)})
		p.names = append(p.names, t.Name)
	}
	slices.Sort(p.names)
	// It is the core's, and not of this wake, which may end before it. While the wake waits for
	// it, it ends with that.
	p.ctx, p.halt = context.WithCancelCause(w.r.life)
	p.running = script.Start(p.ctx, script.Program{Code: args.Code, Zone: zone, Functions: functions, Do: p.do})
	waiting, waited := context.WithTimeout(w.ctx, wait)
	defer waited()
	select {
	case <-p.running.Ended():
	case <-waiting.Done():
		if w.ctx.Err() == nil {
			return w.leaves(c, p)
		}
		p.halt(context.Cause(w.ctx))
	}
	_, err = p.result()
	p.halt(nil)
	if err != nil {
		return err
	}
	return w.answer(c, func(tx pgx.Tx, _ *timeline.Writer) (string, bool, error) {
		w.pictures = p.pictures
		return p.ended(w.ctx, tx)
	})
}

// result waits for the end of the program. Where that was made to end, the error is why, and
// not what a call of it failed by.
func (p *program) result() (script.Result, error) {
	res, err := p.running.Result()
	if why := context.Cause(p.ctx); err != nil && why != nil {
		err = why
	}
	return res, err
}

// do makes one call of a program. An error is the core's own, or that the agent was stopped,
// and ends the program.
func (p *program) do(ctx context.Context, c script.Call) (script.Answer, error) {
	in := &within{program: p, number: c.Number}
	w := p.of
	w.ctx, w.in, w.pictures = ctx, in, nil
	call := llm.ToolCall{Name: c.Name, Args: c.Args}
	if name, most := p.counted(c.Name); name != "" {
		return answered(w.voice.TooMany(name, most))
	}
	if slices.Contains(uncertain, c.Name) {
		err := w.write(func(tx pgx.Tx, t *timeline.Writer) error {
			if err := w.stands(tx); err != nil {
				return err
			}
			_, err := t.Append(ctx, w.now.ID, timeline.KindCalled, 0, in.called(call, timeline.Called{Open: true}))
			return err
		})
		if err != nil {
			return script.Answer{}, err
		}
	}
	if err := w.act(p.step, p.place, call); err != nil {
		return script.Answer{}, w.toolFailed(c.Name, err)
	}
	out, err := answered(in.said)
	if err != nil {
		return out, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !out.Failed && !slices.Contains(looking, c.Name) {
		p.made = append(p.made, prompt.Made{Name: c.Name, Args: string(c.Args), Answer: string(out.Value)})
	}
	return out, nil
}

func answered(text string) (script.Answer, error) {
	value, failed, err := prompt.Data(text)
	return script.Answer{Value: value, Failed: failed}, err
}

// counted counts a call before it is made, and names the text that says that there were too
// many already.
func (p *program) counted(name string) (tooMany string, most int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.calls == prompt.MaxCalls:
		return "code_calls_many", prompt.MaxCalls
	case name == toolWebSearch && p.searches == prompt.MaxSearches:
		return "code_searches_many", prompt.MaxSearches
	case name == toolDrawPicture && p.drawings == prompt.MaxDrawings:
		return "draw_many", prompt.MaxDrawings
	}
	p.calls++
	if name == toolWebSearch {
		p.searches++
		p.strangers = true
	}
	if name == toolDrawPicture {
		p.drawings++
	}
	return "", 0
}

// reads says that it reads what a coding agent did or a file that was sent, in which there may
// be anybody's words.
func (p *program) reads() {
	p.mu.Lock()
	p.strangers = true
	p.mu.Unlock()
}

// shows keeps the pictures that a call shows, for when the program has ended. It reports
// false when there would be too many.
func (p *program) shows(files []events.File) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	fresh := slices.DeleteFunc(slices.Clone(files), func(f events.File) bool {
		return slices.ContainsFunc(p.pictures, func(o events.File) bool { return o.ID == f.ID })
	})
	if len(p.pictures)+len(fresh) > prompt.MaxPictures {
		return false
	}
	p.pictures = append(p.pictures, fresh...)
	return true
}

// called is a call of the program with what is known of it, as it is kept.
func (in *within) called(c llm.ToolCall, of timeline.Called) timeline.Called {
	of.Step, of.Place, of.Number, of.Name, of.Args = in.step, in.place, in.number, c.Name, kept(c.Args)
	of.Text, _ = cut(of.Text, maxKept)
	return of
}

// kept are the arguments of a call without the most of texts that are long: a program can
// make them as long as it likes, and as often.
func kept(args json.RawMessage) json.RawMessage {
	if utf8.RuneCount(args) <= maxGiven {
		return args
	}
	var all map[string]any
	if json.Unmarshal(args, &all) != nil {
		return json.RawMessage(`{}`)
	}
	for name, value := range all {
		text, is := value.(string)
		if !is {
			raw, _ := json.Marshal(value) // it was just read
			text = string(raw)
		}
		if short, isCut := cut(text, maxGiven/4); isCut {
			all[name] = short
		}
	}
	out, _ := json.Marshal(all)
	return out
}

// settled writes down what came of the call that is at work now in a program, within the
// transaction that does it.
func (w *wake) settled(tx *timeline.Writer, c llm.ToolCall, answer string, ok bool) error {
	if len(w.pictures) > 0 && !w.in.shows(w.pictures) {
		answer, ok, w.pictures = w.voice.TooMany("code_pictures_many", prompt.MaxPictures), false, nil
	}
	w.in.said = answer
	_, err := tx.Append(w.ctx, w.now.ID, timeline.KindCalled, 0, w.in.called(c, timeline.Called{Text: answer, Error: !ok, Pictures: w.pictures}))
	return err
}

// unended is what is known of a program that did not come to its end, since a core stopped or
// the program was, by the agent itself where byItself says so. It is part of the transaction
// that tells of it.
func (w *wake) unended(tx pgx.Tx, step int64, place int, byItself bool) (string, error) {
	all, err := timeline.CallsWithin(w.ctx, tx, w.agent.ID, step, place)
	if err != nil {
		return "", err
	}
	told := prompt.Ran{Interrupted: !byItself, Stopped: byItself}
	ended := func(n int) bool {
		return slices.ContainsFunc(all, func(c timeline.Called) bool { return c.Number == n && !c.Open })
	}
	in := *w
	in.voice.InCode = true
	for _, c := range all {
		if c.Open && ended(c.Number) {
			continue // it is told below
		}
		told.Calls++
		made := prompt.Made{Name: c.Name, Args: string(c.Args), Answer: c.Text}
		switch {
		case c.Open && spacetools.Is(c.Name) && w.r.Spaces != nil:
			in.in = &within{program: &program{step: step, place: place}, number: c.Number}
			known, err := w.r.Spaces.Interrupted(w.ctx, tx, in.spaceCall(step, place, llm.ToolCall{Name: c.Name, Args: c.Args}))
			if err != nil {
				return "", err
			}
			made.Answer = w.voice.Space(known)
			told.Unsure = append(told.Unsure, made)
		case c.Open && unsure[c.Name] != "":
			made.Answer = w.voice.Say(unsure[c.Name])
			told.Unsure = append(told.Unsure, made)
		case !c.Open && !c.Error && !slices.Contains(looking, c.Name):
			told.Made = append(told.Made, made)
		}
	}
	return w.voice.Ran(told), nil
}

// changeSticker changes what a program names in the agent's library, and only what it says.
func (w *wake) changeSticker(tx pgx.Tx, step int64, raw json.RawMessage) (string, bool, error) {
	var args struct {
		Name     string  `json:"name"`
		NewName  *string `json:"new_name"`
		Note     *string `json:"note"`
		Favorite *bool   `json:"favorite"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return w.voice.Say("bad_arguments"), false, nil
	}
	name, library := strings.TrimSpace(args.Name), stickers.Library{Clock: w.r.Clock}
	now := name
	change := func() error {
		if args.Note != nil {
			if err := stickers.CheckNote(strings.TrimSpace(*args.Note)); err != nil {
				return err
			}
		}
		if args.NewName != nil && strings.TrimSpace(*args.NewName) != name {
			now = strings.TrimSpace(*args.NewName)
			if err := library.Rename(w.ctx, tx, w.agent.ID, name, now, step); err != nil {
				return err
			}
		}
		if args.Note != nil {
			if err := library.Note(w.ctx, tx, w.agent.ID, now, strings.TrimSpace(*args.Note), step); err != nil {
				return err
			}
		}
		if args.Favorite != nil {
			if _, err := library.Favor(w.ctx, tx, w.agent.ID, now, *args.Favorite, step); err != nil {
				return err
			}
		}
		return nil
	}
	told := prompt.Stickers{Name: name}
	err := change()
	switch {
	case errors.Is(err, stickers.ErrNone):
		return w.voice.Stickers("sticker_none", told), false, nil
	case errors.Is(err, stickers.ErrName):
		if told.Item, err = stickers.Named(w.ctx, tx, w.agent.ID, now); err != nil {
			return "", false, err
		}
		return w.voice.Stickers("sticker_taken", told), false, nil
	}
	if no, is := refusedName(err); is {
		return w.voice.Stickers(string(no), told), false, nil
	}
	if err != nil {
		return "", false, err
	}
	told.Item, err = stickers.Named(w.ctx, tx, w.agent.ID, now)
	if errors.Is(err, stickers.ErrNone) { // it named nothing to change
		return w.voice.Stickers("sticker_none", told), false, nil
	}
	return w.voice.Stickers("sticker_changed", told), true, err
}

func (w *wake) deleteSticker(tx pgx.Tx, step int64, name string) (string, bool, error) {
	told := prompt.Stickers{Name: strings.TrimSpace(name)}
	library := stickers.Library{Clock: w.r.Clock}
	err := library.Delete(w.ctx, tx, w.agent.ID, told.Name, step)
	if errors.Is(err, stickers.ErrNone) {
		return w.voice.Stickers("sticker_none", told), false, nil
	}
	return w.voice.Stickers("sticker_deleted", told), true, err
}

// codingStatus looks how the coding agents stand in the agent's Spaces. The machines are
// asked without a transaction.
func (w *wake) codingStatus(c llm.ToolCall) error {
	if err := w.stands(w.r.Pool); err != nil {
		return err
	}
	all, err := w.r.Coding.Status(w.ctx, w.agent.ID)
	if err != nil {
		return err
	}
	return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return w.voice.CodingSpaces(all), true, nil })
}
