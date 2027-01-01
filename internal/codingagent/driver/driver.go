// Package driver knows how to speak to coding agents: programs such as Codex,
// Claude Code, Antigravity and Pi. It only translates. What it is told and what
// it returns is the same for all of them; it starts no process, reads no file,
// knows no database and no clock, and never waits.
//
// The program runs in a Space for as long as its conversation is in use. Its
// input stays open and its output, one JSON value on each line, is kept in a
// file there, so that it goes on whatever becomes of the core. The caller
// feeds the output to a Session line by line. After each line, or a few, it
// writes down in one transaction what came of them, how far it read, and the
// session itself; a core that was killed reads on from there and has missed
// nothing and counted nothing twice. This only works because a Session is
// nothing but its exported fields, encoded as JSON.
package driver

import (
	"encoding/json"
	"time"
)

// Driver is one vendor's program.
type Driver interface {
	// Command is what the Space's shell runs for a session. What the program
	// prints as errors goes to the file errors, a path in the Space that is
	// quoted already, and not among the output.
	Command(o Open, errors string) string
	// Begin is a session with a process that has just been started with
	// Command. It has no output yet.
	Begin(o Open) (Session, Result)
	// Load reads a session as it was written down.
	Load(state json.RawMessage) (Session, error)

	// Look finds out how the program stands on a machine: whether it is there,
	// signed in, and which models it has. It asks no model anything, leaves no
	// session behind, and returns nothing of whose account it is.
	Look(run Run) (Standing, error)
	// Quota finds out what the program is paid by and how much of a subscription
	// is used. It has the vendor asked, which takes a while and which vendors
	// count, so it is no part of Look; and it does so only where somebody is
	// signed in and does not pay by use. For the rest it is as Look.
	Quota(run Run) Account
}

// Open is what a session's process is started with.
type Open struct {
	// Session is the vendor's name for a conversation to go on with; empty for
	// a new one.
	Session   string
	Directory string
	Settings
	// Connectors says whether it has what is connected to its account.
	Connectors Connectors
	// Grants are what was approved for all of the room.
	Grants []json.RawMessage
	// Instructions are what the core tells it, besides its own.
	Instructions string
	// Stops is what the process before left Untold.
	Stops []string
	// Given is the directory in which files lie that were sent to it. It is
	// outside its own, and reading there needs nobody's approval.
	Given string
	// Phrases are what the driver itself has to say.
	Phrases Phrases
	// Tools is a program that gives it the tools of the room, for as long as
	// the process lives; nil for none. They need nobody's approval.
	Tools *Tools
}

// Connectors says whether a coding agent has what is connected to the account it is
// signed in with, such as GitHub or Google Drive. Codex and Claude Code bring that
// along by themselves, with tools that change things there. It is said when a process
// is started, and holds for as long as that. What is configured on the machine
// besides, such as an MCP server, has nothing to do with it.
type Connectors string

const (
	// ConnectorsConfigured leaves it to the vendor's configuration on the machine, as
	// anything does that is none of the others.
	ConnectorsConfigured Connectors = "config"
	ConnectorsOn         Connectors = "on"
	ConnectorsOff        Connectors = "off"
)

// Tools is an MCP server that speaks over its standard input and output.
type Tools struct {
	// Name is what the server is called, and Command its program and arguments,
	// each as it is and quoted for no shell.
	Name    string
	Command []string
	// Has are the names of its tools.
	Has []string
}

// Phrases are what a driver says on its own account, in the language of the
// room. It has no words of its own: what a model reads, and what people read,
// is written in one place for all languages. Where there is a %s, something
// goes in. The first four are for the model, the others for the user.
type Phrases struct {
	// Denied is that the user refused what it asked for, and DeniedBecause the
	// same with what they said to it.
	Denied, DeniedBecause string
	// Unasked is that something was not allowed because the user could not be
	// asked: what they would have allowed could not be shown.
	Unasked string
	// Stopped is that the user ended what is listed, and that it is not to be
	// begun again by itself. It is said in the turn that runs, or comes with the
	// next thing the user says.
	Stopped string
	// HeardBefore is a Notice: the program had this input already when it was
	// ended, so it was not told again and may have been left half done.
	HeardBefore string
	// CannotAsk is a Notice: it asked the user for something that cannot be
	// answered here, a form for example, or an approval that does not say of
	// what, and was told so. What goes in is who asked.
	CannotAsk string
}

// Settings can change from one turn to the next.
type Settings struct {
	// Model and Effort are empty for what its own configuration says. That has
	// to come back when a model that was chosen is taken away again.
	Model, Effort string
	// Free means that it asks for nothing and is held back by nothing. Without
	// it, its own configuration says when it asks.
	Free bool
}

// Session is one conversation with one process. It is not safe for use by
// several at once.
type Session interface {
	json.Marshaler

	// Line takes one line of output, without its end. A line that is not
	// understood changes nothing.
	Line(line []byte) Result
	// Say gives it something the user said. It begins a turn, or goes into the
	// one that runs. An input is Taken once the program has it, and until then
	// it counts as unheard, whatever was written. Settings apply when it
	// begins a turn.
	Say(in Input, s Settings) Result
	// Stop ends the turn that runs: the command it waits for and its subagents
	// too, but not what it left in the background on purpose. TurnEnded
	// follows. It is safe to repeat.
	Stop() Result
	// Answer answers a request that waits.
	Answer(request string, d Decision) Result
	// Compact makes the conversation shorter, which is neither a turn nor a step of
	// one: it begins when no turn runs, before anything else that waits. What is said
	// from then on waits for its end. Compacting follows once the program is at it, and
	// Compacted. A process that ends before it was at it says nothing of it, and the next
	// one can be asked. Stop ends it as well. It is safe to repeat.
	Compact() Result
	// Settle changes what applies without anybody having said anything: it may
	// begin a turn by itself. In the middle of a turn it waits for its end.
	Settle(s Settings) Result
	// Ended is told that the process has ended, with the end of what it
	// printed as errors. Whatever ran is over.
	Ended(errors string) Result

	// Tasks are what goes on beside the turn, or after it.
	Tasks() []Task
	// Printing are the commands that run now and print to a file, of a program that says
	// what they printed only once they have ended.
	Printing() []Printing
	// End ends one of Tasks, by its Key, and nothing else but what that has begun
	// itself. Did follows once it has ended, or Resisted. It needs no turn that
	// runs, and the program is told of it. It is safe to repeat.
	End(key string) Result
	// Untold is what the user ended that the model does not know yet, for the
	// next process to say.
	Untold() []string

	// Context is how long the conversation is for the model. It is nil until the
	// process says so: what was known from the one before holds until then.
	Context() *Context

	// Busy says that a turn runs, or something in the background, or that the
	// conversation is to be made shorter, so that the process must not be ended to save
	// memory.
	Busy() bool
	// Unanswered is what was written and has had no sign of having arrived. The
	// caller asks after it has read all there is. If that lasts, the line to
	// the program was cut in the middle of a write: the caller ends the process
	// and begins again, and gives again every input that was not Taken.
	Unanswered() bool
}

// Context is the length of a conversation, in tokens, without those of its subagents.
// What is 0 is not known.
type Context struct {
	// Tokens is what the last call to the model had. Nobody knows it when the
	// program has made the conversation shorter since.
	Tokens int64
	// Window is what the model can take, and Limit where the program makes the
	// conversation shorter by itself.
	Window, Limit int64
}

// Input is something said to it.
type Input struct {
	// ID is a UUID. The same input with the same id is never acted on twice.
	ID   string `json:"id"`
	Text string `json:"text"`
	// Pictures are paths of some that the model is to see. The text names them
	// too, for a program that can only open them by itself.
	Pictures []string `json:"pictures,omitempty"`
}

// Result is what came of something: lines to write to the program, each with
// its end, in order, and what happened, in order.
type Result struct {
	Write []byte
	What  []Happening
	// Live are ephemeral streaming updates that are never written to the
	// database: the finished step or turn still arrives in What.
	Live []Live
	// Run are commands for a shell on the machine, beside the program. Nobody
	// waits for what comes of them.
	Run []string
}

// LiveKind is what kind of ephemeral text a program is streaming right now.
type LiveKind string

const (
	LiveThought LiveKind = "thought"
	LiveWords   LiveKind = "words"
	LiveReply   LiveKind = "reply"
	LiveOutput  LiveKind = "output"
)

// Live is an ephemeral streaming update from a program.
type Live struct {
	Turn   string
	Parent string
	Key    string
	Kind   LiveKind
	// Part indexes sections that stream separately (such as Codex reasoning
	// summary parts), joined with blank lines.
	Part int
	// Text is appended unless Replace is true.
	Text    string
	Replace bool
	// Clear removes live item(s). When Key is set, removes that item; otherwise
	// removes items for Turn matching Parent (or all parents when AllParents is
	// true) and Kind (empty matches all kinds).
	Clear      bool
	AllParents bool
}

// Task is something that goes on beside a turn, or after it: a subagent, or a
// command that nobody waits for. Turn and Key are those of its step.
type Task struct {
	Turn, Key string
	// CanEnd says that there is a way to end this one alone.
	CanEnd bool
}

// Printing is a command that prints to a file while it runs. Turn, Parent and Key are
// those of its step.
type Printing struct {
	Turn, Parent, Key string
	// Find is a command for the Space's shell that says where the file is.
	Find string
}

// Happening is one of the types below.
type Happening interface{ happening() }

type (
	// Opened says that the conversation goes on under a name.
	Opened struct{ Session string }
	// Lost says that there is no conversation of the name it was opened with:
	// it was cleaned up, or belongs to another machine. The process is of no
	// use.
	Lost struct{}
	// Taken says that the program has an input. Turn is the one it went into.
	Taken struct{ Input, Turn string }
	// TurnBegan has a UUID that the driver made. It comes before everything
	// else of the turn. Alone means that nobody had said anything: something
	// in the background had ended.
	TurnBegan struct {
		Turn  string
		Alone bool
	}
	// Did is a step as it now stands, whole; its Key tells it from the others
	// of the turn. A step of a subagent may come after its turn has ended.
	Did struct {
		Turn string
		Step Step
	}
	// Asked is a request, with an id that no other request ever has.
	Asked struct {
		Turn    string
		Request Request
	}
	// Withdrawn says that a request does not wait any more, though nobody
	// answered it.
	Withdrawn struct{ Request string }
	// Resisted says that one of the Tasks was to be ended, and goes on.
	Resisted struct{ Turn, Key string }
	// Compacting says that the program is at what Compact asked for, and Compacted that
	// this is over: Done, Stopped or Failed, and then with a Problem. Where it is not
	// Done, the conversation is as it was. Tokens is how long it was, or 0 when this
	// process has not said.
	Compacting struct{ Tokens int64 }
	Compacted  struct {
		State   State
		Problem *Problem
	}
	// Granted is something to put into Open.Grants from now on.
	Granted struct{ Grant json.RawMessage }
	// TurnEnded ends a turn, once. All its own steps have ended before it.
	TurnEnded struct {
		Turn  string
		State State // Done, Stopped or Failed
		// Say is the last it said, which is for everybody. It is no step. What
		// it said before a turn was cut off is one.
		Say string
		// Problem is why it failed.
		Problem *Problem
	}
)

func (Opened) happening()     {}
func (Lost) happening()       {}
func (Taken) happening()      {}
func (TurnBegan) happening()  {}
func (Did) happening()        {}
func (Asked) happening()      {}
func (Withdrawn) happening()  {}
func (Resisted) happening()   {}
func (Compacting) happening() {}
func (Compacted) happening()  {}
func (Granted) happening()    {}
func (TurnEnded) happening()  {}

// Kind is what sort of step it is.
type Kind string

// The kinds. What fits none of the others is a Tool.
const (
	Words   Kind = "words"   // Text: what it said on the way
	Thought Kind = "thought" // Text: what the vendor shows of its thinking
	Command Kind = "command" // Command, Directory, Output, ExitCode
	Edit    Kind = "edit"    // Files
	Look    Kind = "look"    // Name, Detail: it read or searched files
	Web     Kind = "web"     // Name, Detail: it searched or read the web
	Tool    Kind = "tool"    // Name, Input, Output
	Agent   Kind = "agent"   // Name, Text, Output: a subagent, what it was told and what it reported
	Plan    Kind = "plan"    // Items
	Compact Kind = "compact" // it made its own context shorter
	Notice  Kind = "notice"  // Text: something the program says about itself
)

// State is how a step or a turn stands.
type State string

const (
	Running State = "running"
	Done    State = "done"
	Failed  State = "failed"
	Stopped State = "stopped"
	// Unanswered is a step whose end the vendor never told, though nobody
	// stopped it. It is not a failure.
	Unanswered State = "unanswered"
)

// Step is one thing it did. Which fields it has is said at its kind.
type Step struct {
	Key string `json:"key"`
	// Parent is the key of the Agent step that did it; empty for its own.
	Parent string `json:"parent,omitempty"`
	Kind   Kind   `json:"kind"`
	State  State  `json:"state"`

	Name   string `json:"name,omitempty"`
	Detail string `json:"detail,omitempty"`
	Text   string `json:"text,omitempty"`

	Command   string `json:"command,omitempty"`
	Directory string `json:"directory,omitempty"`
	ExitCode  *int   `json:"exit_code,omitempty"`

	Input json.RawMessage `json:"input,omitempty"`
	// Output is all that the vendor gives. Cut says that it left something out.
	Output string `json:"output,omitempty"`
	Cut    bool   `json:"cut,omitempty"`
	// More is a file in the Space that has all of an output the vendor cut.
	More string `json:"more,omitempty"`

	Files []File `json:"files,omitempty"`
	Items []Item `json:"items,omitempty"`

	// Pictures are those its model was shown, once the step has ended. They are too big
	// to be written down with it, and in no session either.
	Pictures []Picture `json:"-"`
}

// Picture is a picture that a model was shown. Without Data it is the file at Path, or
// cannot be read if that is empty, too.
type Picture struct {
	Data []byte
	Path string
}

// File is a change to one file.
type File struct {
	Path string `json:"path"`
	// From is what it was called before, if it was moved.
	From string `json:"from,omitempty"`
	Kind string `json:"kind"` // create, change, delete
	// Diff is a unified diff without the header of files. A created file is
	// all additions.
	Diff    string `json:"diff,omitempty"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

// Item is something it means to do.
type Item struct {
	Text  string `json:"text"`
	State string `json:"state"` // open, doing, done
}

// Request is something it asks the user to approve. Whatever a yes allows is
// in it: a driver refuses by itself, with a Notice, what it cannot put here.
type Request struct {
	ID string `json:"id"`
	// Step is the key of the step it is about, where there is one.
	Step string `json:"step,omitempty"`
	// Kind is Command, Edit or Tool, with the fields a step of that kind has.
	Kind      Kind   `json:"kind"`
	Command   string `json:"command,omitempty"`
	Directory string `json:"directory,omitempty"`
	Files     []File `json:"files,omitempty"`
	Name      string `json:"name,omitempty"`
	// Input is what a Tool is given. A Command or an Edit has one too when a
	// yes allows more than the command or the change, in the vendor's words:
	// to leave the sandbox, to reach a host, to write to another directory.
	Input json.RawMessage `json:"input,omitempty"`
	// Cut says that something was too long to be kept, and is missing.
	Cut bool `json:"cut,omitempty"`
	// Why is what it says for itself.
	Why string `json:"why,omitempty"`
	// Scope is what ApproveRoom would allow from then on, in words that can be
	// shown; empty when it cannot be approved for all of the room.
	Scope string `json:"scope,omitempty"`
}

// Decision is the user's answer to a request.
type Decision struct {
	How Verdict
	// Reason is what the user says to a refusal. The turn goes on with it.
	Reason string
}

// Verdict is how a request was decided.
type Verdict string

// The verdicts.
const (
	Approve     Verdict = "approved"
	ApproveRoom Verdict = "approved_room"
	Deny        Verdict = "denied"
)

// Problem is why something failed.
type Problem struct {
	Kind string `json:"kind"` // one of the constants below
	// Detail is what the vendor or the machine said, in its own words.
	Detail string `json:"detail,omitempty"`
}

// Kinds of problems. The words for them are the page's.
const (
	ProblemSignedOut = "signed_out" // it has to be signed in on the machine
	ProblemMissing   = "missing"    // the program is not there
	ProblemLimit     = "limit"      // the account's quota is used up
	ProblemModel     = "model"      // the model is not there, or not for this account
	ProblemBusy      = "busy"       // the vendor cannot answer now
	ProblemDirectory = "directory"  // the directory is not there
	ProblemNotFree   = "not_free"   // Free is not possible there
	ProblemEnded     = "ended"      // the process ended in the middle of the turn
	ProblemNothing   = "nothing"    // there is nothing to make shorter
	ProblemOther     = "other"
)

// Run runs a short command on the machine and returns what it printed and its
// exit code. input is what it reads.
type Run func(command, input string) (output string, code int, err error)

// Standing is how a program stands on a machine.
type Standing struct {
	Installed bool
	Version   string
	SignedIn  bool
	Models    []Model
	// Model and Effort are what its configuration says, where it tells.
	Model, Effort string
	// NotFree says why Settings.Free is not possible there; empty when it is.
	NotFree string
}

// Model is one the program offers.
type Model struct {
	ID, Name string
	// Provider is who serves it, for a program that has models of several.
	Provider string
	Efforts  []string
	Default  bool
}

// Account is what a program on a machine is paid by, and how much of that is used.
type Account struct {
	Installed, SignedIn bool
	Paid                Paid
	// Plan is what the vendor calls the subscription, where it tells.
	Plan string
	// Windows are its quota. Those of one group stand together.
	Windows []Window
	// Failure is why nothing of all this is known. Unknown is why there are no
	// Windows, though there may be a quota and much of it used.
	Failure, Unknown Reason
}

// Paid is what a program is paid by; empty when it does not tell.
type Paid string

const (
	BySubscription Paid = "subscription"
	ByUse          Paid = "use"
)

// Window is a time for which there is a quota, and how much of that is used.
type Window struct {
	// Group is the models that count, as the vendor calls them together; empty
	// when all do.
	Group string
	// Minutes is how long it is, or 0 when the vendor does not tell.
	Minutes int
	// Used is in percent.
	Used float64
	// Resets is when it begins anew, or zero when the vendor does not tell.
	Resets time.Time
}

// Reason is why something could not be found out. There is nothing else of it: what
// the program and the vendor say may name the account, or have a key in it.
type Reason string

const (
	ReasonNoWay      Reason = "no_way"      // the program cannot be asked for it
	ReasonTooOften   Reason = "too_often"   // the vendor was asked too often
	ReasonSignedOut  Reason = "signed_out"  // the login does not hold any more
	ReasonNotAllowed Reason = "not_allowed" // the account may not ask
	ReasonLate       Reason = "late"        // there was no answer in time
	ReasonNetwork    Reason = "network"     // the vendor could not be reached
	ReasonOther      Reason = "other"
)
