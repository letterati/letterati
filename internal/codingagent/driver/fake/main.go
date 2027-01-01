// Command fake speaks as Codex, Claude Code, Antigravity and Pi do, as far as
// package driver uses them, and asks no model. Under the name codex it is
// `codex app-server`, under the name claude it is `claude -p` with stream-json,
// under the name agy it is `agy acp`, under the name pi it is `pi --mode rpc`;
// tests build it and put it under these names on the PATH of the machine they
// work with:
//
//	go build -o bin/codex ./internal/codingagent/driver/fake
//	ln bin/codex bin/claude
//	ln bin/codex bin/agy
//	ln bin/codex bin/pi
//
// # What it does
//
// It follows what it is told, one instruction on each line, one after another:
//
//	say <text>             it says that; the last one of a turn is its answer
//	think <text>           it shows that much of its thinking
//	run <command>          it runs the command, really, and waits for its end
//	ask <command>          the same, but it asks for approval first
//	edit <file> <text>     it makes the text all there is in the file
//	askedit <file> <text>  the same, but it asks for approval first
//	read <file>            it reads the file
//	web <address>          it reads a page: only says so
//	tool <name> <text>     it uses a tool of the name with the text
//	asktool <name> <text>  the same, but it asks for approval first
//	call <name> <JSON>     it uses a tool of the MCP server it was given, with
//	                       the arguments, as in
//	                       call room_say {"text":"Hello.","to":["Ada"]}
//	                       What the tool gives back is the step's output
//	tools                  it says the names of that server's tools, or "no
//	                       tools"
//	plan <a>; <b>; <c>     it plans that: the first is done, the second under
//	                       way, the others are open
//	background <command>   it runs the command and goes on without waiting. As
//	                       Claude Code and Antigravity, it begins a turn when
//	                       the command ends, and answers "<command> ended"
//	subagent <a>; <b>      it starts a subagent, which does these instructions,
//	                       and waits for it. The last thing it says is its
//	                       report
//	background subagent <a>; <b>
//	                       the same, without waiting
//	sleep <seconds>        it thinks for that long
//	compact                it makes its context shorter
//	compacting <how>       what becomes of it from now on when it is told to do
//	                       that, outside of any turn: waits, until it is stopped;
//	                       dies, at once; or any other words, which are then why it
//	                       fails. Without this it takes a moment, and works
//	context <tokens>       from now on it says that its context is that long. It
//	                       makes it shorter by itself at 160000, of 200000, which
//	                       Antigravity does not say
//	settings               it says "model <m>, effort <e>, asks" or "…, free"
//	instructions           it says what it was started with as instructions
//	heard                  it says how many inputs its session has had
//	fail <why>             the turn fails: limit, signedout, model, busy, or
//	                       any other words, which are then the reason
//	die                    the program ends at once, with status 3
//
// Lines that are none of these are left out, so an instruction may stand among
// other text. A text with no instruction at all is answered with "heard: " and
// the text. What is said while a turn runs is taken in after the instruction
// that is being done, and its instructions come after those that are left.
//
// As Antigravity, it says nothing of what a subagent does and of its end unless
// that asks for approval, waits for all of them at the end of the turn, does
// not say that it makes its context shorter nor whether it is free, and ends
// what is in the background when it is stopped.
//
// As Pi it has no web, no plan, no subagents and nothing in the background, and
// leaves those lines out. It does itself what Letterati's extension would do in
// Pi, which it only reads the beginning of; but it asks before a command only
// where it is told to ask, and the extension would before each.
//
// Commands run with `bash -c` in the directory it was started in. When a
// request is refused, it says "refused" and goes on; Claude Code and Pi say it
// with the reason they were told, Codex hears that as something said meanwhile. As
// Antigravity it ends the turn there without a word, and goes on after what it
// is told next.
//
// An MCP server that it is given, it starts for as long as it runs itself, and
// the first time it asks for its tools it waits no longer than the programs do.
// It uses no tool that it would have to search for or ask about.
//
// # What it keeps
//
// All of it is in $HOME/.fake-coding:
//
//	sessions/<vendor>-<id>.json  a session. Without the file, it is lost
//	settings.json                how it stands on the machine, all of it
//	                             optional and read anew when it matters:
//	    {"codex":  {"signed_out": true, "model": "…", "effort": "…"},
//	     "claude": {"signed_out": true, "model": "…", "effort": "…", "not_free": true},
//	     "antigravity": {"signed_out": true, "model": "…", "effort": "…"},
//	     "pi":     {"signed_out": true, "model": "…", "effort": "…"}}
//	quotas                       a line with the vendor for each time that it was
//	                             asked for the quota
//
// It is signed in with a subscription, and has used 12.5 percent of five hours and 90
// of a week, which begin anew in three hours and in five days. Claude Code has a week
// of its own for one model, too, with 40 percent used. Each vendor but Pi can
// have other settings for that: "pays" is "key" for one that is paid by use, or for
// Claude Code "key besides", when that is so in spite of the login; "refuses" is what
// the vendor says instead of the quota; "used" are the two shares, and "resets" the two
// times.
//
// One signs in with it, too, which takes signed_out out of the settings: as Codex with a
// code, once the file code-entered is there with "yes" in it, or in vain with anything
// else; as Claude Code and Antigravity in a terminal, by typing right.
//
// The models are fake-large and fake-small, with the efforts low and high; a
// turn with any other fails. As Pi, whose models have the name of who serves
// them in front, they are fake/fake-large and fake/fake-small, and there are 300
// others of fake-router.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type obj = map[string]any

func main() {
	args := os.Args[1:]
	switch filepath.Base(os.Args[0]) {
	case "codex":
		codexMain(args)
	case "claude":
		claudeMain(args)
	case "agy":
		agyMain(args)
	case "pi":
		piMain(args)
	default:
		fmt.Fprintln(os.Stderr, "fake: it has to be called codex, claude, agy or pi")
		os.Exit(2)
	}
}

// vendor is one way to tell of what happens.
type vendor interface {
	say(a *agent, text string)
	think(a *agent, text string)
	command(a *agent, command string, ask bool)
	background(a *agent, command string)
	edit(a *agent, file, text string, ask bool)
	read(a *agent, file string)
	web(a *agent, address string)
	tool(a *agent, name, text string, ask bool)
	call(a *agent, name string, arguments json.RawMessage)
	tools() string
	plan(a *agent, items []item)
	subagent(a *agent, steps []string, background bool)
	compact(a *agent)
	settings() string
	instructions() string
	heard() int
}

// agent is what does things: the program itself, or a subagent of its.
type agent struct {
	// id is the vendor's name for it, tool the step that began a subagent.
	id, tool string
	// ctx is over once it is stopped.
	ctx context.Context
	// report is the last thing a subagent said.
	report string
	// turn is what the vendor counts its steps to.
	turn string
	// last says that it has nothing to do after this.
	last bool
	// quit says that it stops here, and rest is what it had still to do.
	quit bool
	rest []string
}

type item struct{ text, state string }

// failure is why a turn fails.
type failure struct{ kind, text string }

// length is how long it says its context is, and left how long after it was made
// shorter.
var length atomic.Int64

const (
	left   = 21000
	window = 200000
	limit  = 160000
)

// instructionWords are the words an instruction begins with.
var instructionWords = map[string]bool{
	"say": true, "think": true, "run": true, "ask": true, "edit": true, "askedit": true, "read": true, "web": true,
	"tool": true, "asktool": true, "call": true, "tools": true, "plan": true, "background": true, "subagent": true, "sleep": true, "compact": true, "context": true,
	"compacting": true, "settings": true, "instructions": true, "heard": true, "fail": true, "die": true,
}

// instructionsIn are the instructions in what it is told.
func instructionsIn(text string) []string {
	var out []string
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if word, _, _ := strings.Cut(line, " "); instructionWords[word] {
			out = append(out, line)
		}
	}
	if out == nil {
		out = []string{"say heard: " + strings.Join(strings.Fields(text), " ")}
	}
	return out
}

// play does the instructions. more returns those that came meanwhile.
func play(v vendor, a *agent, steps []string, more func() []string) *failure {
	for {
		steps = append(steps, more()...)
		if len(steps) == 0 || a.ctx.Err() != nil {
			return nil
		}
		word, rest, _ := strings.Cut(steps[0], " ")
		steps = steps[1:]
		a.last = len(steps) == 0
		first, second, _ := strings.Cut(rest, " ")
		switch word {
		case "say":
			v.say(a, rest)
		case "settings":
			v.say(a, v.settings())
		case "instructions":
			v.say(a, v.instructions())
		case "heard":
			v.say(a, strconv.Itoa(v.heard()))
		case "think":
			v.think(a, rest)
		case "run", "ask":
			v.command(a, rest, word == "ask")
		case "edit", "askedit":
			v.edit(a, first, second+"\n", word == "askedit")
		case "read":
			v.read(a, rest)
		case "web":
			v.web(a, rest)
		case "tool", "asktool":
			v.tool(a, first, second, word == "asktool")
		case "call":
			v.call(a, first, arguments(second))
		case "tools":
			v.say(a, v.tools())
		case "plan":
			var items []item
			for i, text := range split(rest) {
				items = append(items, item{text, []string{"done", "doing", "open"}[min(i, 2)]})
			}
			v.plan(a, items)
		case "background":
			if first == "subagent" {
				v.subagent(a, split(second), true)
			} else {
				v.background(a, rest)
			}
		case "subagent":
			v.subagent(a, split(rest), false)
		case "sleep":
			s, _ := strconv.ParseFloat(rest, 64)
			select {
			case <-time.After(time.Duration(s * float64(time.Second))):
			case <-a.ctx.Done():
			}
		case "context":
			n, _ := strconv.ParseInt(rest, 10, 64)
			length.Store(n)
		case "compacting":
			compacting.Store(&rest)
		case "compact":
			length.Store(left)
			v.compact(a)
		case "fail":
			return &failure{rest, rest}
		case "die":
			// Not before it has shown that it had these words: without that they
			// are given again.
			time.Sleep(100 * time.Millisecond)
			os.Exit(3)
		}
		if a.quit {
			a.rest = steps
			return nil
		}
	}
}

// compacting is what becomes of it when it is told to make its context shorter.
var compacting atomic.Pointer[string]

// shortens makes its context shorter, and says why that failed. ctx is over once it is
// stopped.
func shortens(ctx context.Context) (why string) {
	how := ""
	if is := compacting.Load(); is != nil {
		how = *is
	}
	switch how {
	case "":
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(50 * time.Millisecond):
			length.Store(left)
			return ""
		}
	case "waits":
		<-ctx.Done()
		return ""
	case "dies":
		time.Sleep(100 * time.Millisecond) // as die does
		os.Exit(3)
	}
	return how
}

func none() []string { return nil }

func split(s string) []string {
	parts := strings.Split(s, ";")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// shell runs a command until it ends or ctx does, with more in its environment.
func shell(ctx context.Context, command string, more ...string) (output string, code int) {
	return begin(ctx, command, more...)()
}

// begin starts a command as shell does, and gives back what waits for its end.
func begin(ctx context.Context, command string, more ...string) func() (output string, code int) {
	return beginTo(ctx, io.Discard, command, more...)
}

// beginTo is begin for a command whose output goes to a file as well, while it runs.
func beginTo(ctx context.Context, file io.Writer, command string, more ...string) func() (output string, code int) {
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, "bash", "-c", command) //nolint:gosec // it is told to
	cmd.Env = append(os.Environ(), more...)
	both := io.MultiWriter(&out, file) // one for both, so that they do not write at once
	cmd.Stdout, cmd.Stderr = both, both
	cmd.WaitDelay = 100 * time.Millisecond
	if err := cmd.Start(); err != nil {
		return func() (string, int) { return err.Error(), 127 }
	}
	return func() (string, int) {
		err := cmd.Wait()
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			return out.String(), exit.ExitCode()
		}
		return out.String(), 0
	}
}

// uuid is a random one.
func uuid() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// named is a random name that begins so.
func named(prefix string) string { return prefix + strings.ReplaceAll(uuid(), "-", "")[:20] }

var outMu sync.Mutex

// put writes one line of output.
func put(line obj) {
	b, err := json.Marshal(line)
	if err != nil {
		panic(err)
	}
	outMu.Lock()
	defer outMu.Unlock()
	_, _ = os.Stdout.Write(append(b, '\n'))
}

// lines calls f with each line of the input until it ends. One that was cut
// off is left out, as whoever wrote it finds out by getting no answer.
func lines(f func(line []byte)) {
	r := bufio.NewReader(os.Stdin)
	for {
		line, err := r.ReadBytes('\n')
		if json.Valid(line) {
			f(line)
		}
		if err != nil {
			return
		}
	}
}

func keepAt(parts ...string) string {
	return filepath.Join(append([]string{os.Getenv("HOME"), ".fake-coding"}, parts...)...)
}

// standing is how a vendor's program stands on the machine.
type standing struct {
	SignedOut bool   `json:"signed_out"`
	Model     string `json:"model"`
	Effort    string `json:"effort"`
	NotFree   bool   `json:"not_free"`

	Pays    string      `json:"pays"`
	Refuses string      `json:"refuses"`
	Used    []float64   `json:"used"`
	Resets  []time.Time `json:"resets"`
}

func standingOf(vendor string) standing {
	all := map[string]standing{}
	if b, err := os.ReadFile(keepAt("settings.json")); err == nil {
		if err := json.Unmarshal(b, &all); err != nil {
			fmt.Fprintln(os.Stderr, "fake: settings.json:", err)
			os.Exit(2)
		}
	}
	return all[vendor]
}

// signIn notes down that somebody signed in.
func signIn(vendor string) {
	all := map[string]map[string]any{}
	b, err := os.ReadFile(keepAt("settings.json"))
	if err == nil {
		err = json.Unmarshal(b, &all)
	}
	delete(all[vendor], "signed_out")
	if err == nil {
		b, err = json.Marshal(all)
	}
	if err == nil {
		err = os.WriteFile(keepAt("settings.json"), b, 0o600) //nolint:gosec // its own directory
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake: sign in:", err)
		os.Exit(2)
	}
}

// codeEntered waits for somebody to say how it went at the vendor's.
func codeEntered() bool {
	for {
		if b, err := os.ReadFile(keepAt("code-entered")); err == nil && len(b) > 0 {
			_ = os.Remove(keepAt("code-entered"))
			return strings.TrimSpace(string(b)) == "yes"
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// signInHere signs in with a code that is typed in the terminal.
func signInHere(vendor string) {
	fmt.Print("Open this page to sign in:\r\n\r\nhttps://vendor.example/oauth/authorize?client=fake&code=true\r\n\r\nPaste code here if prompted > ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	if strings.TrimSpace(line) != "right" {
		fmt.Println("Login failed: the code is wrong")
		os.Exit(1)
	}
	signIn(vendor)
	fmt.Println("Login successful.")
}

// used is how much of five hours and of a week is, in percent, unless the settings say
// otherwise.
var used = [2]float64{12.5, 90}

// quota notes down that a vendor was asked for it, and returns when the five hours and
// the week begin anew.
func (s standing) quota(vendor string) [2]time.Time {
	err := os.MkdirAll(keepAt(), 0o700)
	f, openErr := os.OpenFile(keepAt("quotas"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err = errors.Join(err, openErr); err == nil {
		_, err = fmt.Fprintln(f, vendor)
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake:", err)
		os.Exit(2)
	}
	now := time.Now().Truncate(time.Second)
	resets := [2]time.Time{now.Add(3 * time.Hour), now.Add(5 * 24 * time.Hour)}
	copy(used[:], s.Used)
	copy(resets[:], s.Resets)
	return resets
}

// load reads a session into v, and says whether there is one.
func load(name string, v any) bool {
	b, err := os.ReadFile(keepAt("sessions", name+".json")) //nolint:gosec // it is told to
	return err == nil && json.Unmarshal(b, v) == nil
}

// save writes a session down, whole or not at all.
func save(name string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	path := keepAt("sessions", name+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "fake:", err)
		os.Exit(2)
	}
	if err := errors.Join(os.WriteFile(path+".new", b, 0o600), os.Rename(path+".new", path)); err != nil {
		fmt.Fprintln(os.Stderr, "fake:", err)
		os.Exit(2)
	}
}

// change writes a file, and says what there was before.
func change(file, text string) (old string, existed bool, err error) {
	b, err := os.ReadFile(file) //nolint:gosec // it is told to
	if err != nil && !os.IsNotExist(err) {
		return "", false, err
	}
	return string(b), err == nil, os.WriteFile(file, []byte(text), 0o600)
}

// marked is a text's lines, each after the mark.
func marked(mark, text string) []string {
	var out []string
	for line := range strings.Lines(text) {
		out = append(out, mark+strings.TrimSuffix(line, "\n"))
	}
	return out
}

var models = []string{"fake-large", "fake-small"}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// picture is what a file is as a picture; empty for none.
func picture(b []byte) string {
	if kind := http.DetectContentType(b); strings.HasPrefix(kind, "image/") {
		return kind
	}
	return ""
}
