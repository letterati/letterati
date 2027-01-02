// Package script runs the programs that agents write to use many of their tools at once, in
// JavaScript or TypeScript. A program reaches nothing but the functions it is given: no
// file, no network and nothing else of Letterati. It is bounded in how long it computes, in
// how long it takes with all that it waits for, and in memory. What the functions do, and
// what of it is written down, is for whoever gives them (internal/wake).
package script

import (
	"context"
	_ "embed" // of around.js
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
)

const (
	// Within is how long a program may take, with all that it waits for. What it has called
	// by then still comes to its end, and it calls nothing more. Nobody has to wait for it that
	// long: it goes on in the background.
	Within = 15 * time.Minute
	// Computes is how long it may compute, without what it waits for.
	Computes = 5 * time.Second
	// MaxMemory is how much it may have, in bytes.
	MaxMemory = 64 << 20
	// atOnce is how many calls run at the same time.
	atOnce = 8
	// maxPrinted is how much is kept of what a program prints, in bytes.
	maxPrinted = 200_000
	// tick is how exactly it is told how long a program has computed.
	tick = 50 * time.Millisecond
)

// Function is one that a program may call, with one object of these parameters. Those that
// are Alone run one after another, in the order they are called: of two that change the same
// thing at once, one would be lost.
type Function struct {
	Name   string   `json:"name"`
	Params []string `json:"params"`
	Alone  bool     `json:"-"`
}

// Call is one call of a function. They are counted from 1, in the order a program makes them.
type Call struct {
	Number int
	Name   string
	Args   json.RawMessage
}

// Answer is what a call returns to the program, or with Failed what it throws there: an
// object of JSON.
type Answer struct {
	Value  json.RawMessage
	Failed bool
}

// Program is what to run.
type Program struct {
	Code string
	// Zone is the one that dates are in there.
	Zone      *time.Location
	Functions []Function
	// Do makes a call. Several may run at once. An error is none of the program's: it ends
	// all of it, and Run returns it.
	Do func(context.Context, Call) (Answer, error)
}

// The kinds of what may be wrong with a program.
const (
	Syntax    = "syntax"    // it cannot be read, and nothing of it ran
	Exception = "exception" // it threw something
	Failed    = "failed"    // a call failed, and it did nothing about that
	Unending  = "unending"  // it waited for what never comes
	Late      = "late"      // Within
	Computed  = "computed"  // Computes
	Memory    = "memory"    // MaxMemory
	Broken    = "broken"    // the interpreter has a fault
)

// Problem is what is wrong with a program.
type Problem struct {
	Kind string
	// Message is in the words of the interpreter, or of what was thrown, and Line where that
	// was, from 1; 0 where nobody can tell.
	Message string
	Line    int
	// Unknown says that it used a name that there is not.
	Unknown bool
	// Function is the one that failed, and Answer what it was answered with.
	Function string
	Answer   json.RawMessage
}

// Result is what came of a program.
type Result struct {
	// Returned is what it returned, a text as it is and all else as JSON; nil for nothing.
	Returned *string
	// Printed is what it wrote to its console, a line for each time.
	Printed string
	// Problem is nil when it came to its end.
	Problem *Problem
}

//go:embed around.js
var around string

var prelude = func() *moejs.Script {
	s, err := moejs.CompileScript("around", around)
	if err != nil {
		panic(err) // the tests run it
	}
	return s
}()

// name is what a program is called in a stack, and begins the line on which it does: it
// stands in a function that begins before it.
const (
	name   = "program"
	begins = 2
)

// compile reads a program as TypeScript, which nearly all JavaScript is, too: models write
// either, whatever they are asked for.
func compile(ctx context.Context, code string) (*moejs.Script, error) {
	return moejs.CompileScriptWith(name, "(async () => {\n"+code+"\n})", moejs.CompileOptions{TypeScript: true, Context: ctx})
}

var (
	errLate     = errors.New("the program takes too long")
	errComputed = errors.New("the program computes too long")
)

// run is a program under way.
type run struct {
	Program
	as   *Running
	ctx  context.Context
	rt   *moejs.Runtime
	loop *eventloop.Loop

	// stopping ends once the program is to call nothing more.
	stopping context.Context
	stop     context.CancelFunc
	slots    chan struct{}
	calls    sync.WaitGroup
	mu       sync.Mutex
	broke    error // what a call ended all of it with

	// The rest belongs to the loop.
	number int
	open   int           // how many calls the program has not heard of yet
	last   chan struct{} // closed when the last call that is Alone is done
	over   bool          // the program itself has ended
	// refused are the promises that were rejected while nobody waits for them.
	refused []moejs.Value
}

// Running is a program that was started.
type Running struct {
	ended chan struct{}
	res   Result
	err   error

	mu      sync.Mutex
	printed strings.Builder
}

// Start runs a program, which ends at the latest when ctx does.
func Start(ctx context.Context, p Program) *Running {
	r := &Running{ended: make(chan struct{})}
	go func() {
		defer close(r.ended)
		r.res, r.err = r.run(ctx, p)
	}()
	return r
}

// Ended is closed when the program has come to its end. What it called is over then, whatever
// became of it.
func (r *Running) Ended() <-chan struct{} { return r.ended }

// Result waits for that end. An error is that of a call, or why ctx has ended.
func (r *Running) Result() (Result, error) {
	<-r.ended
	return r.res, r.err
}

// Printed is what it has written to its console so far.
func (r *Running) Printed() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.TrimSuffix(r.printed.String(), "\n")
}

// Run runs a program to its end.
func Run(ctx context.Context, p Program) (Result, error) { return Start(ctx, p).Result() }

func (r *Running) run(ctx context.Context, p Program) (Result, error) {
	reading, read := context.WithTimeout(ctx, Computes)
	defer read()
	program, err := compile(reading, p.Code)
	if ctx.Err() != nil {
		return Result{}, context.Cause(ctx)
	}
	if err != nil {
		return Result{Problem: unread(err)}, nil
	}
	now := &run{Program: p, as: r, ctx: ctx, slots: make(chan struct{}, atOnce)}
	now.stopping, now.stop = context.WithCancel(ctx)
	res := now.run(program)
	now.stop()
	now.calls.Wait()
	if now.broke != nil {
		return Result{}, now.broke
	}
	if ctx.Err() != nil {
		return Result{}, context.Cause(ctx)
	}
	res.Printed = r.Printed()
	return res, nil
}

func (r *run) run(program *moejs.Script) (res Result) {
	defer func() {
		if recover() != nil { // it is another's program, and runs what anybody may have written
			res = Result{Problem: &Problem{Kind: Broken}}
		}
	}()
	r.rt = moejs.NewRuntime(moejs.Options{TimeZone: r.Zone, DisableDynamicCode: true, MemoryLimit: MaxMemory})
	r.rt.SetPromiseRejectionTracker(func(p moejs.Value, op moejs.PromiseRejectionOperation) {
		if op == moejs.PromiseRejectionReject {
			r.refused = append(r.refused, p)
			return
		}
		r.refused = slices.DeleteFunc(r.refused, func(one moejs.Value) bool { return one.AsObject() == p.AsObject() })
	})
	var computes atomic.Bool
	var err error
	if r.loop, err = eventloop.New(r.rt, eventloop.Options{
		OnIdle: func() { computes.Store(false) },
		OnWake: func() error { computes.Store(true); return nil },
	}); err != nil {
		return Result{Problem: stopped(err)}
	}
	computes.Store(true)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		r.watch(&computes)
	}()
	defer func() { r.stop(); <-watched }()

	var explain, ended moejs.Value
	if err := r.loop.Run(func(rt *moejs.Runtime) error {
		around, err := r.around()
		if err != nil {
			return err
		}
		if explain, err = rt.Get(around, "explain"); err != nil {
			return err
		}
		start, err := rt.Get(around, "run")
		if err != nil {
			return err
		}
		written, err := rt.RunScript(program)
		if err != nil {
			return err
		}
		ended, err = rt.CallFunction(start, moejs.Undefined(), written)
		return err
	}); err != nil {
		return Result{Problem: stopped(err)}
	}
	state, value, _ := moejs.PromiseResult(ended)
	if state == moejs.PromisePending {
		return Result{Problem: &Problem{Kind: Unending}}
	}
	if state == moejs.PromiseFulfilled && len(r.refused) > 0 {
		// It did not wait for this one, and would never have heard that it failed.
		state, value, _ = moejs.PromiseResult(r.refused[0])
	}
	if state == moejs.PromiseRejected {
		return Result{Problem: r.explained(explain, value)}
	}
	text, err := r.rt.ToGo(value)
	if err != nil {
		return Result{Problem: stopped(err)}
	}
	if text, ok := text.(string); ok {
		res.Returned = &text
	}
	return res
}

// around puts what a program has into its runtime.
func (r *run) around() (moejs.Value, error) {
	made, err := r.rt.RunScript(prelude)
	if err != nil {
		return made, err
	}
	names, err := json.Marshal(r.Functions)
	if err != nil {
		return made, err
	}
	functions, err := r.rt.ParseJSON(names)
	if err != nil {
		return made, err
	}
	return r.rt.CallFunction(made, moejs.Undefined(),
		r.rt.Function("call", 2, r.call), r.rt.Function("print", 1, r.print), r.rt.Function("over", 1, r.ends), functions)
}

func (r *run) print(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	line, err := r.text(args, 0)
	r.as.mu.Lock()
	defer r.as.mu.Unlock()
	if room := maxPrinted - r.as.printed.Len(); err == nil && room > 0 {
		if len(line) >= room {
			line = strings.ToValidUTF8(line[:room], "") + "…"
		}
		r.as.printed.WriteString(line + "\n")
	}
	return moejs.Undefined(), err
}

// ends is told that the program has come to its end, and whether that is where it wanted to
// go. What it has called and not waited for still goes on then, and may call more. After a
// mistake nothing does.
func (r *run) ends(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	r.over = true
	if well, _ := r.rt.ToGo(moejs.Arg(args, 0)); well != true || r.open == 0 {
		r.loop.StopNoWait()
	}
	return moejs.Undefined(), nil
}

func (r *run) text(args []moejs.Value, i int) (string, error) {
	v, err := r.rt.ToGo(moejs.Arg(args, i))
	text, _ := v.(string)
	return text, err
}

// call makes a call, and returns the promise of its answer.
func (r *run) call(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	function, err := r.text(args, 0)
	if err != nil {
		return moejs.Undefined(), err
	}
	given, err := r.text(args, 1)
	if err != nil {
		return moejs.Undefined(), err
	}
	i := slices.IndexFunc(r.Functions, func(f Function) bool { return f.Name == function })
	if i < 0 {
		return moejs.Undefined(), fmt.Errorf("there is no %s", function)
	}
	r.number++
	r.open++
	c := Call{Number: r.number, Name: function, Args: json.RawMessage(given)}
	var before, done chan struct{}
	if r.Functions[i].Alone {
		before, done = r.last, make(chan struct{})
		r.last = done
	}
	promise, settle := r.loop.NewPromise()
	r.calls.Go(func() {
		if done != nil {
			defer close(done)
		}
		answer, made := r.do(c, before)
		if !made {
			return // nothing runs any more that would hear of it
		}
		settle(func(rt *moejs.Runtime) (moejs.Value, error) {
			r.open--
			r.loop.RunOnLoop(func(*moejs.Runtime) { // once the program has heard of it
				if r.over && r.open == 0 {
					r.loop.StopNoWait()
				}
			})
			text, err := json.Marshal(struct {
				OK     bool            `json:"ok"`
				Answer json.RawMessage `json:"answer"`
			}{!answer.Failed, answer.Value})
			return moejs.String(string(text)), err
		})
	})
	return promise, nil
}

// do makes a call once its turn has come; made is false when that never did.
func (r *run) do(c Call, before chan struct{}) (answer Answer, made bool) {
	if before != nil {
		<-before // it ends, however the program does
	}
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-r.stopping.Done():
	}
	if r.stopping.Err() != nil {
		return Answer{}, false
	}
	answer, err := r.Do(r.ctx, c)
	if err != nil {
		r.mu.Lock()
		if r.broke == nil {
			r.broke = err
		}
		r.mu.Unlock()
		r.stop()
		return Answer{}, false
	}
	return answer, true
}

// watch stops the program when it is to call nothing more, or has taken too long.
func (r *run) watch(computes *atomic.Bool) {
	late := time.NewTimer(Within) //nolint:forbidigo // no rule of the product, only a guard
	defer late.Stop()
	ticks := time.NewTicker(tick) //nolint:forbidigo // as above
	defer ticks.Stop()
	left := int(Computes / tick)
	for {
		select {
		case <-r.stopping.Done():
			r.loop.Interrupt(context.Canceled)
			return
		case <-late.C:
			r.loop.Interrupt(errLate)
			return
		case <-ticks.C:
			if !computes.Load() {
				continue
			}
			if left--; left <= 0 {
				r.loop.Interrupt(errComputed)
				return
			}
		}
	}
}

// at finds the first line of a program in a stack.
var at = regexp.MustCompile(`\b` + name + `:(\d+):\d+`)

// explained is what a program threw and did nothing about.
func (r *run) explained(explain, thrown moejs.Value) *Problem {
	v, err := r.rt.CallFunction(explain, moejs.Undefined(), thrown)
	if err != nil {
		return stopped(err)
	}
	text, _ := r.rt.ToGo(v)
	written, _ := text.(string)
	var about struct {
		Function, Message, Stack string
		Answer                   json.RawMessage
		Unknown                  bool
	}
	if json.Unmarshal([]byte(written), &about) != nil {
		return &Problem{Kind: Exception}
	}
	p := &Problem{Kind: Exception, Message: about.Message, Unknown: about.Unknown, Function: about.Function, Answer: about.Answer}
	if p.Function != "" {
		p.Kind = Failed
	}
	if m := at.FindStringSubmatch(about.Stack); m != nil {
		line, _ := strconv.Atoi(m[1])
		p.Line = max(1, line-begins+1)
	}
	return p
}

// unread is why a program cannot be read.
func unread(err error) *Problem {
	if syntax, ok := errors.AsType[*moejs.SyntaxError](err); ok {
		return &Problem{Kind: Syntax, Message: syntax.Message, Line: max(1, syntax.Line-begins+1)}
	}
	return stopped(err)
}

// stopped is why a program was stopped that threw nothing.
func stopped(err error) *Problem {
	interrupted, _ := errors.AsType[*moejs.InterruptedError](err)
	var why error
	if interrupted != nil {
		why, _ = interrupted.Value.(error)
	}
	switch {
	case errors.Is(err, moejs.ErrMemoryLimit):
		return &Problem{Kind: Memory}
	case errors.Is(why, errLate):
		return &Problem{Kind: Late}
	case interrupted != nil, errors.Is(err, context.DeadlineExceeded):
		return &Problem{Kind: Computed}
	}
	return &Problem{Kind: Broken, Message: err.Error()}
}
