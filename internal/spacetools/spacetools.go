// Package spacetools is what an agent works with in its Spaces: it runs
// commands, looks after them, and reads and changes files, those in its Drive
// as well, which is no machine (places.go). It also finds out
// how the commands end that go on in the background, and has the agent told
// (Run). For the user it writes down what was done in a Space, before it is
// done, and how it ended (log.go); the agents know nothing of that.
//
// No call to a machine is made within a transaction. Do works without one, and
// what has to be true together with its result is written by Settle, in the
// transaction that writes the result. A core that is killed in between finds
// the call without a result, and Interrupted says what is known of it: nothing
// is ever done again by the core itself.
//
// What a machine says is cleaned and cut here. The words for all of it are in
// internal/prompt.
package spacetools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/drive"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/notation"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

// The tools, by name.
const (
	RunCommand     = "run_command"
	ReadOutput     = "read_output"
	WriteInput     = "write_input"
	StopProcess    = "stop_process"
	ReadFile       = "read_file"
	EditFile       = "edit_file"
	SaveAttachment = "save_attachment"
	CopyFile       = "copy_file"
	// These are there for a program alone, and for the Drive alone.
	MoveFile   = "move_file"
	DeleteFile = "delete_file"
)

// Is reports whether a tool is one of these.
func Is(tool string) bool {
	return slices.Contains([]string{RunCommand, ReadOutput, WriteInput, StopProcess, ReadFile, EditFile, SaveAttachment, CopyFile, MoveFile, DeleteFile}, tool)
}

const (
	// DefaultWait is how long a call waits for its command before that goes on
	// in the background, and MaxWait the longest an agent can ask for. A command
	// is the only thing it calls that may never end, as a server does not, and it
	// alone knows which do: the others are waited for as long as they take.
	DefaultWait = 10 * time.Second
	MaxWait     = 2 * time.Minute
	// answerWithin is how long a machine has to answer. One that stopped
	// answering must not keep the agent until it is back.
	answerWithin = 30 * time.Second
	// moveWithin is the same for all of a file.
	moveWithin = 2 * time.Minute
	// haltWithin is how long there is to stop a command whose agent has been
	// stopped. The command itself has five seconds to end.
	haltWithin = 10 * time.Second
)

// Options configures Tools.
type Options struct {
	Pool   *pgxpool.Pool
	Clock  clock.Clock
	Log    *slog.Logger
	Bell   *bell.Bell
	Spaces *space.Manager
	// Files keeps what is sent along with messages.
	Files *files.Store
}

// Tools works in the Spaces for the agents that have them.
type Tools struct {
	Options

	mu sync.Mutex
	// starting are the calls that are about to begin something, which nobody
	// else may take for lost meanwhile (log.go).
	starting map[string]bool
}

// New returns the tools; Run watches the commands.
func New(o Options) *Tools { return &Tools{Options: o, starting: map[string]bool{}} }

// Place is a Space as its agent is told of it. Nothing in it changes by
// itself over and over, such as the connection: it stands in the agent's
// instructions, and each change of those begins a new context.
type Place struct {
	// ID is not for the agent.
	ID   uuid.UUID
	Name string
	// Own says that the agent has it to itself; else it is the user's, and
	// the agent a guest.
	Own bool
	// Default is the main one, or the only one.
	Default bool
	// Preparing says that it was never there yet. That ends once.
	Preparing bool
	// Stops says that its machine is stopped when nobody uses it.
	Stops bool
	// Note is what the user said when giving it, on one line.
	Note string
}

// maxShown is more than a name or a note may have.
const maxShown = 1000

// Places are the Spaces an agent has.
func (t *Tools) Places(ctx context.Context, agent uuid.UUID) ([]Place, error) {
	all, err := t.Spaces.As(agent).Spaces(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Place, len(all))
	for i, s := range all {
		out[i] = Place{ID: s.ID, Name: Called(s), Own: s.Mode == space.Exclusive, Default: i == byDefault(all), Preparing: s.Preparing, Stops: s.Stops, Note: rooms.Plain(s.Note, maxShown)}
	}
	return out, nil
}

// Called is what an agent calls one of its Spaces.
func Called(s space.Granted) string { return rooms.Plain(s.Name, maxShown) }

// byDefault is the main Space, or the only one; -1 when there is none of them.
func byDefault(all []space.Granted) int {
	if len(all) == 1 {
		return 0
	}
	return slices.IndexFunc(all, func(s space.Granted) bool { return s.Main })
}

// HasHome reports whether an agent has a Space to itself that is its main one: its Skills
// are there, and nowhere else.
func HasHome(all []space.Granted) bool {
	i := byDefault(all)
	return i >= 0 && all[i].Mode == space.Exclusive
}

// Call is one call of a tool.
type Call struct {
	Agent uuid.UUID
	// Member is the agent in the conversation it makes the call in.
	Member, Conversation uuid.UUID
	// ID tells the call from all others.
	ID   string
	Name string
	Args json.RawMessage
	// At is told which Space the agent is at work in; may be nil.
	At func(space string)
	// Code says that a program of the agent's makes the call. It is given more at once, and
	// a file as it is.
	Code bool
	// Hurry closes when the agent is not to wait any longer for a command, however long it
	// wanted to, which goes on without it; may be nil.
	Hurry <-chan struct{}
	// Zone is the time zone in which the agent is told of times.
	Zone string
	// Within is the directory of the Drive that is all the agent has where it makes the call, in
	// a private chat or a group with people from outside; empty for all of its files.
	Within string
}

// letters leave out what is easily taken for something else.
const letters = "abcdefghjkmnpqrstuvwxyz23456789"

// ProcessID is what the command of a call is known by: known before anything
// runs, and short enough for a model to copy. There are so many that two alike
// are not to be expected among those a machine still knows of.
func ProcessID(call string) string {
	sum := sha256.Sum256([]byte(call))
	id := make([]byte, 8)
	for i := range id {
		id[i] = letters[int(sum[i])%len(letters)]
	}
	return string(id)
}

// Result is what became of a call.
type Result struct {
	// Say names the text that tells the agent, and what follows is what that
	// text may speak of.
	Say string
	// Refused means that it was not done, or not known to be.
	Refused bool
	// Space is what the Space is called, or what the agent called it, and
	// State how it stands when it could not be reached.
	Space string
	State space.State
	// Names are the Spaces there are.
	Names []string
	// Reason is what the machine said against it.
	Reason string
	// Field is the parameter that had something wrong.
	Field string
	// Command is a command as it stands. Its output is the beginning, and End
	// the end, when what is between them is left out.
	Command events.Command
	End     string
	File    File
	// Files are what was saved, the attachment that was read, or a picture that the agent is
	// shown.
	Files []events.File
	// Listed is what is in a directory, with its times to be told in Zone.
	Listed []Listed
	Zone   string

	// Seen are the files of the Drive that the agent knows by this call as they now are.
	Seen []Seen

	// later is what is still to be done, together with writing the result down.
	later settling
	// begun is a command that goes on in the background, and over one that the
	// agent is told the end of here.
	begun, over *command
}

// Seen is a file of the Drive that the agent knows by a call: it read it, or made it what
// it is.
type Seen struct {
	// Path is the whole path, as Full makes it; empty when the agent deleted the file.
	Path string
	// File is what is there now, and Was what was there before the agent changed a part of it,
	// if it did.
	File, Was uuid.UUID
	// From is the whole path from which the agent moved or deleted it. What it knew of it
	// then, it knows still.
	From string
}

type command struct {
	id    string
	space uuid.UUID
	name  string
	line  string
	by    uuid.UUID
}

// refusal is a result that ends a call where it is.
type refusal struct{ Result }

func (r refusal) Error() string { return "refused: " + r.Say }

func no(r Result) error { return refusal{r} }

type args struct {
	Command   string          `json:"command"`
	Directory string          `json:"directory"`
	Input     string          `json:"input"`
	KeepInput bool            `json:"keep_input"`
	Timeout   int64           `json:"timeout_seconds"`
	Wait      *int64          `json:"wait_seconds"`
	Space     string          `json:"space"`
	Process   notation.Text   `json:"process"`
	Text      string          `json:"text"`
	EndInput  bool            `json:"end_input"`
	Path      string          `json:"path"`
	StartLine int             `json:"start_line"`
	Lines     int             `json:"lines"`
	Old       string          `json:"old_text"`
	New       string          `json:"new_text"`
	File      notation.Number `json:"file"`
	Replace   bool            `json:"replace"`
	FromPath  string          `json:"from_path"`
	ToPath    string          `json:"to_path"`
}

// Do does what a call asks for, without a transaction. An error means that
// nothing can be said of it now, as when ctx has ended.
func (t *Tools) Do(ctx context.Context, c Call) (Result, error) {
	var a args
	if json.Unmarshal(c.Args, &a) != nil {
		return Result{Say: "bad_arguments", Refused: true}, nil
	}
	var res Result
	var err error
	switch c.Name {
	case RunCommand:
		res, err = t.run(ctx, c, a)
	case ReadOutput:
		res, err = t.output(ctx, c, a)
	case WriteInput:
		res, err = t.write(ctx, c, a)
	case StopProcess:
		res, err = t.stop(ctx, c, a)
	case ReadFile:
		res, err = t.read(ctx, c, a)
	case EditFile:
		res, err = t.edit(ctx, c, a)
	case SaveAttachment:
		res, err = t.save(ctx, c, a)
	case CopyFile:
		res, err = t.copy(ctx, c, a)
	case MoveFile:
		res, err = t.move(ctx, c, a)
	case DeleteFile:
		res, err = t.remove(c, a)
	default:
		return Result{}, fmt.Errorf("%s is no tool for a Space", c.Name)
	}
	if r, ok := errors.AsType[refusal](err); ok {
		r.Refused = true
		return told(r.Result), nil
	}
	return told(res), err
}

// GoesOn reports whether it is about a command that goes on in the background. However that
// ends the agent is told by itself.
func (r Result) GoesOn() bool { return r.begun != nil }

// Pictures are those a result shows the agent.
func (r Result) Pictures() []events.File {
	if r.Say != "file_picture" {
		return nil
	}
	return r.Files
}

// Settle writes what goes with a result, in the transaction that writes that,
// and returns the result as it then is.
func (t *Tools) Settle(ctx context.Context, tx pgx.Tx, r Result) (Result, error) {
	if r.later != nil {
		// Whoever changes what is in a Drive holds this, here as below.
		if err := dbq.New(tx).LockInstallation(ctx); err != nil {
			return Result{}, err
		}
		other, err := r.later(ctx, tx)
		if err != nil {
			return Result{}, err
		}
		if other != nil {
			return *other, nil
		}
	}
	for _, f := range r.Pictures() {
		n, err := dbq.New(tx).KeepFiles(ctx, dbq.KeepFilesParams{Ids: []uuid.UUID{f.ID}})
		if err == nil && n == 0 {
			err = files.ErrNone
		}
		if err != nil {
			return Result{}, fmt.Errorf("keep a picture: %w", err)
		}
	}
	if r.begun == nil && r.over == nil {
		return r, nil
	}
	q := dbq.New(tx)
	// Whoever tells of an end holds this first and then the row.
	if err := q.LockInstallation(ctx); err != nil {
		return Result{}, err
	}
	if r.begun != nil {
		return r, t.goesOn(ctx, q, *r.begun)
	}
	n, err := q.TakeFromBackground(ctx, dbq.TakeFromBackgroundParams{SpaceID: r.over.space, ProcessID: r.over.id})
	if err != nil {
		return Result{}, fmt.Errorf("take command %s from the background: %w", r.over.id, err)
	}
	if n == 0 {
		return Result{Say: "process_told", Space: r.Space, Command: r.Command}, nil
	}
	return r, nil
}

func (t *Tools) goesOn(ctx context.Context, q *dbq.Queries, c command) error {
	err := q.PutInBackground(ctx, dbq.PutInBackgroundParams{ProcessID: c.id, SpaceID: c.space, SpaceName: c.name, Command: c.line, MemberID: c.by, Now: t.Clock.Now()})
	if err != nil {
		return fmt.Errorf("put command %s in the background: %w", c.id, err)
	}
	return nil
}

// Interrupted is the result of a call that has none, because the core or the
// agent's work was stopped in the middle of it. It is part of the transaction
// that writes the result.
func (t *Tools) Interrupted(ctx context.Context, tx pgx.Tx, c Call) (Result, error) {
	switch c.Name {
	case RunCommand:
		q, id := dbq.New(tx), ProcessID(c.ID)
		was, err := q.ProcessOf(ctx, dbq.ProcessOfParams{ProcessID: id, AgentID: c.Agent})
		if errors.Is(err, pgx.ErrNoRows) {
			return Result{Say: "command_no_trace", Refused: true}, nil
		}
		if err != nil {
			return Result{}, fmt.Errorf("look up command %s: %w", id, err)
		}
		var a args
		_ = json.Unmarshal(c.Args, &a) // it ran, so they were read before
		return Result{Say: "command_uncertain", Refused: true, Space: was.Name, Command: events.Command{ID: id}},
			t.goesOn(ctx, q, command{id, was.SpaceID, was.Name, line(a.Command, maxCommand), c.Member})
	case EditFile, SaveAttachment, CopyFile, MoveFile, DeleteFile:
		var a args
		_ = json.Unmarshal(c.Args, &a)             // what cannot be read did nothing
		at := strings.TrimSpace(a.Path + a.ToPath) // none has both
		if _, in := begins(at, drive.Name); in || at == "" {
			return Result{Say: "edit_undone", Refused: true}, nil
		}
		return Result{Say: "edit_uncertain", Refused: true}, nil
	case WriteInput, StopProcess:
		return Result{Say: "process_uncertain", Refused: true}, nil
	}
	return Result{Say: "interrupted", Refused: true}, nil
}

// Halt stops the command a call waits for, since the agent was told to stop.
// One that is in the background already goes on.
func (t *Tools) Halt(ctx context.Context, c Call) {
	if c.Name != RunCommand {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), haltWithin)
	defer cancel()
	id := ProcessID(c.ID)
	was, err := dbq.New(t.Pool).ProcessOf(ctx, dbq.ProcessOfParams{ProcessID: id, AgentID: c.Agent})
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err == nil {
		_, err = t.Spaces.As(c.Agent).Stop(ctx, was.SpaceID, id)
	}
	if err != nil {
		t.Log.Warn("stop the command of an agent that was stopped", "id", id, "err", err)
	}
}

// here is an agent in a Space.
type here struct {
	space.Agent
	t    *Tools
	id   uuid.UUID
	name string
	// directory is where the room works that the call is made in, when that is in this
	// Space; empty for the home directory.
	directory string
	// code says that a program makes the call.
	code bool
}

// under is a path that a call names: a relative one begins where the room works.
func (h here) under(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return h.directory
	}
	if h.directory == "" || path.IsAbs(trimmed) || trimmed == "~" || strings.HasPrefix(trimmed, "~/") {
		return name
	}
	// What ends with a slash is a directory, which path.Join would hide.
	return strings.TrimSuffix(h.directory, "/") + "/" + name
}

// at finds the Space a call names, and refuses when nothing can be done there. None is
// meant without its name: which one it would have been is easily mistaken.
func (t *Tools) at(ctx context.Context, c Call, name string) (here, error) {
	all, names, err := t.spaces(ctx, c)
	if err != nil {
		return here{}, err
	}
	if len(all) == 0 {
		return here{}, no(Result{Say: "space_none"})
	}
	if name = rooms.Plain(name, maxShown); name == "" {
		return here{}, no(Result{Say: "space_which", Field: "space", Names: names})
	}
	i := slices.IndexFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
	if i < 0 {
		return here{}, no(Result{Say: "space_unknown", Field: "space", Space: rooms.Plain(name, 60), Names: names})
	}
	return t.there(ctx, c, all[i])
}

// spaces are those that the agent of a call has, and what it calls them.
func (t *Tools) spaces(ctx context.Context, c Call) ([]space.Granted, []string, error) {
	all, err := t.Spaces.As(c.Agent).Spaces(ctx)
	if err != nil {
		return nil, nil, err
	}
	names := make([]string, len(all))
	for i, s := range all {
		names[i] = Called(s)
	}
	return all, names, nil
}

// there is start, where the room that the call is made in works.
func (t *Tools) there(ctx context.Context, c Call, s space.Granted) (here, error) {
	// Read each time: a call before this one may have said it.
	place, err := rooms.PlaceOf(ctx, t.Pool, c.Conversation)
	if err != nil {
		return here{}, err
	}
	h, err := t.start(ctx, c, s)
	if h.id == place.Space {
		h.directory = place.Directory
	}
	return h, err
}

// start is in, but where the machine of the Space was stopped since nobody used it,
// it starts that first.
func (t *Tools) start(ctx context.Context, c Call, s space.Granted) (here, error) {
	s, err := t.Spaces.As(c.Agent).Started(ctx, s)
	if errors.Is(err, space.ErrNotFound) {
		return here{}, no(Result{Say: "space_gone", Space: Called(s)})
	}
	if err != nil {
		return here{}, err
	}
	return t.in(c, s)
}

func (t *Tools) in(c Call, s space.Granted) (here, error) {
	h := here{Agent: t.Spaces.As(c.Agent), t: t, id: s.ID, name: Called(s), code: c.Code}
	if s.State != space.StateConnected {
		return h, no(Result{Say: "space_away", Space: h.name, State: s.State})
	}
	if c.At != nil {
		c.At(h.name)
	}
	return h, nil
}

// holding finds the command that a call names, by its id, and the Space that has it.
func (t *Tools) holding(ctx context.Context, c Call, a args) (here, string, error) {
	id := strings.ToLower(strings.TrimSpace(string(a.Process)))
	was, err := dbq.New(t.Pool).ProcessOf(ctx, dbq.ProcessOfParams{ProcessID: id, AgentID: c.Agent})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return here{}, "", fmt.Errorf("look up a command: %w", err)
	}
	if err == nil && !was.Ending && !strings.HasPrefix(id, space.Unlisted) {
		all, err := t.Spaces.As(c.Agent).Spaces(ctx)
		if err != nil {
			return here{}, "", err
		}
		if i := slices.IndexFunc(all, func(s space.Granted) bool { return s.ID == was.SpaceID }); i >= 0 {
			h, err := t.start(ctx, c, all[i])
			return h, id, err
		}
	}
	return here{}, "", no(Result{Say: "process_unknown", Command: events.Command{ID: rooms.Plain(id, 60)}})
}

// state is how a Space stands after a call to it failed; empty when the agent
// does not have it any more.
func (h here) state(ctx context.Context) (space.State, error) {
	all, err := h.Spaces(context.WithoutCancel(ctx))
	for _, s := range all {
		if s.ID == h.id {
			return s.State, nil
		}
	}
	return "", err
}

var errNoAnswer = errors.New("the machine does not answer")

// within bounds how long a machine has for something.
func within(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeoutCause(ctx, d, errNoAnswer)
}

// refused turns the error of a call to a Space into what the agent is told.
// ctx is the one the call was made with, from within, and lost names the text
// for when the machine went away in the middle.
func (h here) refused(ctx context.Context, err error, lost string) error {
	silent := errors.Is(context.Cause(ctx), errNoAnswer)
	if ctx.Err() != nil && !silent {
		return ctx.Err()
	}
	if errors.Is(err, space.ErrNotFound) {
		return no(Result{Say: "space_gone", Space: h.name})
	}
	if bad, ok := errors.AsType[*space.InvalidError](err); ok {
		return no(Result{Say: "space_refused", Space: h.name, Reason: bad.Reason})
	}
	if silent || errors.Is(err, space.ErrNotConnected) || errors.Is(err, space.ErrUncertain) {
		state, err := h.state(ctx)
		if err != nil {
			return err
		}
		if state == "" {
			return no(Result{Say: "space_gone", Space: h.name})
		}
		return no(Result{Say: lost, Space: h.name, State: state})
	}
	return err
}
