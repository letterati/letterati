package codingagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

var (
	// ErrInvalid means that something is missing, too long or impossible.
	ErrInvalid = rooms.ErrInvalid
	// ErrNone means that there is no such coding agent, turn, step or request.
	ErrNone = errors.New("no such coding agent, turn, step or request")
	// ErrDecided means that a request does not wait any more.
	ErrDecided = errors.New("the request does not wait any more")
	// ErrNoDirectory means that there is no such directory on the machine.
	ErrNoDirectory = errors.New("no such directory")
	// ErrNotMade means that the machine did not let a directory be made.
	ErrNotMade = errors.New("the directory could not be made")
)

// Vendors are the programs there can be, in the order they are offered in.
var Vendors = []string{"codex", "claude", "antigravity", "pi"}

// setup are the commands that install a program and that sign in with it, by the vendor.
// The vendors' documents say how it is installed.
var setup = map[string]struct{ install, signIn string }{
	"codex":       {"curl -fsSL https://chatgpt.com/codex/install.sh | sh", "codex login --device-auth"},
	"claude":      {"curl -fsSL https://claude.ai/install.sh | bash", "claude auth login"},
	"antigravity": {"curl -fsSL https://antigravity.google/cli/install.sh | bash", "agy login --no-browser"},
	// It signs in from within: with /login, which the page says.
	"pi": {"curl -fsSL https://pi.dev/install.sh | sh", driver.PiPath + " pi"},
}

// Installs is the command with which an agent installs a program in a Space of its own.
func Installs(vendor string) string { return setup[vendor].install }

const (
	// looksWithin is how long looking around takes at most, and remembered how
	// long that is not done again.
	looksWithin = 20 * time.Second
	remembered  = 5 * time.Minute
	// maxLooked is how much a program may print of itself.
	maxLooked = 8 << 20
	// maxNames is how many directories are listed.
	maxNames = 500
	// maxSetting is how long the name of a model may be, and maxPath a path.
	maxSetting = 200
	maxPath    = 4096
	maxReason  = 10_000
)

// Standing is how a program stands on a machine.
type Standing struct {
	Vendor string
	driver.Standing
	// Failure says why that could not be found out.
	Failure string
}

// looks remembers what was found in each Space. It is about the machine, so it is the
// same for whoever may look there, which is asked each time.
type looks struct {
	mu    sync.Mutex
	found map[uuid.UUID]looked
	// forgotten counts how often that was forgotten. Who looks just then may have seen how
	// it was before, and that must not be remembered in its place.
	forgotten map[uuid.UUID]int
}

// forget has the programs in a Space looked at anew.
func (l *looks) forget(in uuid.UUID) {
	l.mu.Lock()
	delete(l.found, in)
	if l.forgotten == nil {
		l.forgotten = map[uuid.UUID]int{}
	}
	l.forgotten[in]++
	l.mu.Unlock()
}

type looked struct {
	at        time.Time
	standings []Standing
}

// LookAround finds out which programs there are in a Space. What was found lately is not
// looked for again unless it has to be. Only then is a machine started that is stopped: a page
// that is opened is no reason to.
func (h *Host) LookAround(ctx context.Context, in uuid.UUID, again bool) ([]Standing, error) {
	as := h.Spaces.ForUser()
	if !again {
		as = as.Quietly()
	} else if err := as.Ready(ctx, in); err != nil {
		return nil, err
	}
	return h.lookAround(ctx, as, in, again)
}

// inRoom is the coding agent in a room that has a Space to work in. ErrNone means that
// there is none.
func (h *Host) inRoom(ctx context.Context, room uuid.UUID) (dbq.ProgramInRoomRow, error) {
	row, err := dbq.New(h.Pool).ProgramInRoom(ctx, room)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && row.SpaceID == nil {
		return row, ErrNone
	}
	if err != nil {
		return row, fmt.Errorf("look up the coding agent in room %s: %w", room, err)
	}
	return row, nil
}

// Found is how the program of the coding agent in a room stands where it works, whoever has
// that Space. No machine is started for that. Where it cannot be found out now,
// it is how it stood when the coding agent came, which is known of one in an agent's own
// Space. ErrNone means that the room has no coding agent with a Space.
func (h *Host) Found(ctx context.Context, room uuid.UUID) (Standing, error) {
	var out Standing
	row, err := h.inRoom(ctx, room)
	if err != nil {
		return out, err
	}
	all, err := h.lookAround(ctx, h.Spaces.ForCoding(row.ID).Quietly(), *row.SpaceID, false)
	if i := slices.IndexFunc(all, func(s Standing) bool { return s.Vendor == row.Vendor }); i >= 0 {
		out = all[i]
	}
	if row.Standing == nil || err == nil && out.Failure == "" {
		return out, err
	}
	out = Standing{}
	if err := json.Unmarshal(row.Standing, &out); err != nil {
		return out, fmt.Errorf("how the program in room %s stood: %w", room, err)
	}
	return out, nil
}

func (h *Host) lookAround(ctx context.Context, as space.Agent, in uuid.UUID, again bool) ([]Standing, error) {
	ctx, cancel := context.WithTimeout(ctx, looksWithin)
	defer cancel()
	h.looks.mu.Lock()
	last, known := h.looks.found[in]
	forgotten := h.looks.forgotten[in]
	h.looks.mu.Unlock()
	if _, err := as.Stat(ctx, in, "~"); known && !again && errors.Is(err, space.ErrNotConnected) && h.Spaces.Asleep(in) {
		return last.standings, nil // it is still as it was
	} else if err != nil {
		return nil, err
	}
	tasks, lately, err := h.tasks(ctx, in)
	if err != nil {
		return nil, err
	}
	if known && !again && !lately && h.Clock.Now().Before(last.at.Add(remembered)) {
		return last.standings, nil
	}
	out := make([]Standing, len(Vendors))
	var all sync.WaitGroup
	for i, vendor := range Vendors {
		all.Go(func() { out[i] = h.look(ctx, as, in, vendor) })
	}
	all.Wait()
	if !slices.ContainsFunc(out, func(s Standing) bool { return s.Failure != "" }) {
		h.looks.mu.Lock()
		if h.looks.found == nil {
			h.looks.found = map[uuid.UUID]looked{}
		}
		if h.looks.forgotten[in] == forgotten {
			h.looks.found[in] = looked{h.Clock.Now(), out}
		}
		h.looks.mu.Unlock()
	}
	h.finish(ctx, in, tasks, out)
	return out, nil
}

func (h *Host) look(ctx context.Context, as space.Agent, in uuid.UUID, vendor string) Standing {
	d := h.Drivers[vendor]
	if d == nil {
		return Standing{Vendor: vendor, Failure: "there is no driver for it"}
	}
	found := make(chan Standing, 1)
	go func() {
		s, err := d.Look(func(command, input string) (string, int, error) { return run(ctx, as, in, command, input) })
		if err != nil {
			reason, _ := clip(err.Error(), 1000)
			found <- Standing{Vendor: vendor, Failure: reason}
			return
		}
		found <- Standing{Vendor: vendor, Standing: s}
	}()
	select {
	case s := <-found:
		return s
	case <-ctx.Done():
		return Standing{Vendor: vendor, Failure: "the machine did not answer in time"}
	}
}

func run(ctx context.Context, as space.Agent, in uuid.UUID, command, input string) (string, int, error) {
	p, err := as.Start(ctx, in, space.Command{Command: command, InitialInput: []byte(input), Timeout: looksWithin})
	if err != nil {
		return "", 0, err
	}
	if p, err = as.Wait(ctx, in, p.ID); err != nil {
		return "", 0, err
	}
	if p.State != space.ProcessExited {
		return "", 0, fmt.Errorf("the command did not end by itself: %s %s", p.State, p.Error)
	}
	out, err := as.Output(ctx, in, p.ID, 0, maxLooked)
	return string(out), p.ExitCode, err
}

// Directory is a directory in a Space with the directories in it.
type Directory struct {
	Path string
	// In begins with those that do not begin with a dot. More says that some are left out.
	In   []space.Directory
	More bool
}

func cleanPath(p string) (string, error) {
	if p == "" {
		return "~", nil
	}
	if len(p) > maxPath || !utf8.ValidString(p) || strings.ContainsFunc(p, unicode.IsControl) || p != "~" && !strings.HasPrefix(p, "~/") && !strings.HasPrefix(p, "/") {
		return "", ErrInvalid
	}
	return p, nil
}

// directory looks for a directory and returns it with its absolute path.
func (h *Host) directory(ctx context.Context, as space.Agent, in uuid.UUID, name string) (space.File, error) {
	name, err := cleanPath(name)
	if err != nil {
		return space.File{}, err
	}
	f, err := as.Stat(ctx, in, name)
	if errors.Is(err, space.ErrMissing) || err == nil && !f.Dir {
		return f, ErrNoDirectory
	}
	return f, err
}

// RecentPlaces are those where the user had work done, in all Spaces they may choose one
// in, the latest first.
func (h *Host) RecentPlaces(ctx context.Context) ([]rooms.Place, error) {
	rows, err := dbq.New(h.Pool).RecentPlaces(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the places of late: %w", err)
	}
	out := make([]rooms.Place, len(rows))
	for i, r := range rows {
		out[i] = rooms.Place{Space: r.SpaceID, Directory: r.Directory}
	}
	return out, nil
}

// Directories lists the directories in one whose names begin with prefix; an empty name
// is the home directory.
func (h *Host) Directories(ctx context.Context, in uuid.UUID, name, prefix string) (Directory, error) {
	name, err := cleanPath(name)
	if err != nil {
		return Directory{}, err
	}
	if len(prefix) > maxPath || !utf8.ValidString(prefix) {
		return Directory{}, ErrInvalid
	}
	as := h.Spaces.ForUser()
	if err := as.Ready(ctx, in); err != nil {
		return Directory{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	top, err := h.directory(ctx, as, in, name)
	if err != nil {
		return Directory{}, err
	}
	var out Directory
	out.Path, out.In, out.More, err = as.Directories(ctx, in, top.Path, prefix, maxNames)
	return out, err
}

// Opening is a room with a coding agent that the user opens. The page makes
// its id, so that one sent twice is one room.
type Opening struct {
	ID        uuid.UUID
	Space     uuid.UUID
	Directory string
	// Create makes the directory first.
	Create bool
	Vendor string
	driver.Settings
	// Agent is there from the start, and the first message is for it; Nil for
	// none.
	Agent              uuid.UUID
	Text, TZ, Language string
	// Files are sent along with the first message.
	Files []uuid.UUID
}

// checked are settings that can be handed to a program as they are.
func checked(s driver.Settings) error {
	for _, v := range []string{s.Model, s.Effort} {
		if len(v) > maxSetting || !utf8.ValidString(v) || strings.HasPrefix(v, "-") || strings.ContainsFunc(v, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
			return ErrInvalid
		}
	}
	return nil
}

// Open opens a room with a coding agent and says the first message there.
func (h *Host) Open(ctx context.Context, o Opening) error {
	if o.Space == uuid.Nil {
		return ErrInvalid
	}
	if _, err := dbq.New(h.Pool).GetConversation(ctx, o.ID); err == nil {
		return nil // whatever has become of the machine since
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read room %s: %w", o.ID, err)
	}
	coming, err := h.comes(ctx, uuid.New(), o)
	if err != nil {
		return err
	}
	first := rooms.Opening{ID: o.ID, Text: o.Text, TZ: o.TZ, Files: o.Files}
	if o.Agent != uuid.Nil {
		first.With = []uuid.UUID{o.Agent}
	}
	return h.Rooms.OpenCoding(ctx, first, coming)
}

// Join brings a coding agent into a room that is there, where nothing is said to
// it yet. What an Opening has counts as for Coming.
func (h *Host) Join(ctx context.Context, room uuid.UUID, o Opening) error {
	coming, err := h.Coming(ctx, room, o)
	if err != nil {
		return err
	}
	return h.Rooms.InviteCoding(ctx, room, coming)
}

// Coming finds out whether a coding agent of the user's can go to work in a room that
// is there, and returns what brings it. The page makes its id, so that one sent twice
// brings one: of what an Opening has, ID is that, and nothing of the first message
// counts. Without a Space it is for where the room works.
func (h *Host) Coming(ctx context.Context, room uuid.UUID, o Opening) (rooms.Coming, error) {
	if o.ID == uuid.Nil {
		return rooms.Coming{}, ErrInvalid
	}
	if there, err := dbq.New(h.Pool).HasCodingAgent(ctx, o.ID); err != nil {
		return rooms.Coming{}, fmt.Errorf("look for coding agent %s: %w", o.ID, err)
	} else if there {
		// It came, whatever has become of the machine since, and is not made again.
		return rooms.Coming{ID: o.ID, Make: func(pgx.Tx) error { return ErrInvalid }}, nil
	}
	if o.Space == uuid.Nil {
		at, err := rooms.PlaceOf(ctx, h.Pool, room)
		if err != nil {
			return rooms.Coming{}, err
		}
		if at.Space == uuid.Nil {
			return rooms.Coming{}, ErrInvalid
		}
		o.Space, o.Directory = at.Space, at.Directory
	}
	return h.comes(ctx, o.ID, o)
}

// comes checks what the user chose for a coding agent, and returns what brings it
// under an id.
func (h *Host) comes(ctx context.Context, id uuid.UUID, o Opening) (rooms.Coming, error) {
	if h.Drivers[o.Vendor] == nil || checked(o.Settings) != nil {
		return rooms.Coming{}, ErrInvalid
	}
	if !slices.Contains(prompt.Languages, o.Language) {
		o.Language = prompt.Languages[0]
	}
	at, err := h.place(ctx, o.Space, o.Directory, o.Create)
	if err != nil {
		return rooms.Coming{}, err
	}
	o.Directory = at.Directory
	return rooms.Coming{ID: id, Place: at, Make: func(tx pgx.Tx) error { return h.make(ctx, tx, id, o, nil) }}, nil
}

// place looks for a directory that the user chose for a room, or makes it. They cannot
// choose one in a Space that an agent has to itself. While a machine has yet to start, a
// directory where they had work done before is taken as it is: should it be gone, the
// coding agent says so in the room.
func (h *Host) place(ctx context.Context, in uuid.UUID, directory string, create bool) (rooms.Place, error) {
	as := h.Spaces.ForUser()
	at := rooms.Place{Space: in, Directory: directory}
	if starting, err := as.Wake(ctx, in); err != nil {
		return rooms.Place{}, err
	} else if starting && !create {
		if known, err := h.RecentPlaces(ctx); err != nil || slices.Contains(known, at) {
			return at, err
		}
	}
	if err := as.Ready(ctx, in); err != nil {
		return rooms.Place{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	if create {
		name, err := cleanPath(directory)
		if err != nil {
			return rooms.Place{}, err
		}
		at.Directory, err = as.MakeDirectory(ctx, in, name)
		if errors.Is(err, space.ErrMissing) {
			return rooms.Place{}, ErrNoDirectory
		} else if no, refused := errors.AsType[*space.InvalidError](err); refused {
			return rooms.Place{}, fmt.Errorf("%w: %w", ErrNotMade, no)
		}
		return at, err
	}
	found, err := h.directory(ctx, as, in, directory)
	at.Directory = found.Path
	return at, err
}

// SetPlace says for the user where a room works, once.
func (h *Host) SetPlace(ctx context.Context, room, in uuid.UUID, directory string, create bool) error {
	at, err := h.place(ctx, in, directory, create)
	if err != nil {
		return err
	}
	return h.Rooms.SetPlace(ctx, room, at)
}

// OpenRoom opens a room without a coding agent that has a place from the start.
func (h *Host) OpenRoom(ctx context.Context, o rooms.Opening, in uuid.UUID, directory string) error {
	if _, err := dbq.New(h.Pool).GetConversation(ctx, o.ID); err == nil {
		return nil // whatever has become of the machine since
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read room %s: %w", o.ID, err)
	}
	var err error
	if o.Place, err = h.place(ctx, in, directory, false); err != nil {
		return err
	}
	return h.Rooms.Open(ctx, o)
}

// make makes a coding agent for a room. own is how its program stands in the
// agent's own Space that it is put into, or nil in every other.
func (h *Host) make(ctx context.Context, tx pgx.Tx, id uuid.UUID, o Opening, own *Standing) error {
	p := dbq.InsertCodingAgentParams{
		ID: id, Vendor: o.Vendor, SpaceID: o.Space, Directory: o.Directory, Model: o.Model, Effort: o.Effort,
		Permission: permission(o.Free), Language: o.Language, Now: h.Clock.Now(),
	}
	if own != nil {
		p.Own, p.Standing = true, db.CleanJSON(encode(own), "\uFFFD")
	}
	n, err := dbq.New(tx).InsertCodingAgent(ctx, p)
	if err == nil && n == 0 {
		err = space.ErrNotFound
	}
	return err
}

// Place is where an agent wants a coding agent to go to work.
type Place struct {
	Agent uuid.UUID
	Space uuid.UUID
	// Own says that the agent has the Space to itself.
	Own bool
	// Directory is, when it begins nowhere, one from the home directory, as in
	// the agent's other tools.
	Directory        string
	Vendor, Language string
}

// Maker returns what brings a coding agent into a room. own says whether the agent
// that brings it has the Space to itself then.
type Maker func(ctx context.Context, own bool) rooms.Coming

// Prepare finds out for an agent whether a program could go to work in a place,
// and returns how it stands there and what makes it a coding agent, with the
// model of its own configuration. In a Space of the user's an agent loosens
// nothing: it asks as that configuration says. In the agent's own it asks nobody,
// unless its program cannot be let free there. ErrNoDirectory means that there is
// no such directory.
func (h *Host) Prepare(ctx context.Context, p Place) (Standing, Maker, error) {
	in, as := p.Space, h.Spaces.ForUser()
	if p.Own {
		as = h.Spaces.ForOwn(p.Agent)
	}
	directory, err := h.Find(ctx, p)
	if err != nil {
		return Standing{}, nil, err
	}
	var stands Standing
	// What was wrong a while ago may have been put right since.
	for _, again := range []bool{false, true} {
		all, err := h.lookAround(ctx, as, in, again)
		if err != nil {
			return Standing{}, nil, err
		}
		for _, one := range all {
			if one.Vendor == p.Vendor {
				stands = one
			}
		}
		if stands.Failure == "" && stands.Installed && stands.SignedIn {
			break
		}
	}
	return stands, func(ctx context.Context, own bool) rooms.Coming {
		id, o := uuid.New(), Opening{Space: in, Vendor: p.Vendor, Directory: directory, Language: p.Language}
		var has *Standing
		if own {
			o.Free, has = stands.NotFree == "", &stands
		}
		return rooms.Coming{
			ID: id, Place: rooms.Place{Space: in, Directory: directory},
			Make: func(tx pgx.Tx) error { return h.make(ctx, tx, id, o, has) },
		}
	}, nil
}

// Find looks for the directory of a place, with or without a program that is to work
// there, and returns its absolute path. ErrNoDirectory means that there is none.
func (h *Host) Find(ctx context.Context, p Place) (string, error) {
	as, directory := h.Spaces.ForUser(), p.Directory
	if p.Own {
		as = h.Spaces.ForOwn(p.Agent)
	}
	if directory != "" && !strings.HasPrefix(directory, "/") && !strings.HasPrefix(directory, "~") {
		directory = "~/" + directory
	}
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	at, err := h.directory(ctx, as, p.Space, directory)
	if errors.Is(err, ErrInvalid) {
		err = ErrNoDirectory
	}
	return at.Path, err
}

// Change changes what the one in a room works with from its next turn on. Whether
// one in an agent's own Space asks is not the user's to change.
func (h *Host) Change(ctx context.Context, room uuid.UUID, s driver.Settings) error {
	if err := checked(s); err != nil {
		return err
	}
	changed, err := dbq.New(h.Pool).ChangeCodingAgent(ctx, dbq.ChangeCodingAgentParams{ConversationID: room, Model: s.Model, Effort: s.Effort, Permission: permission(s.Free)})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNone
	}
	if err != nil {
		return fmt.Errorf("change the coding agent of room %s: %w", room, err)
	}
	if !changed {
		return ErrInvalid
	}
	h.Bell.Ring()
	return nil
}

// Answer decides a request, once. Its host tells the program.
func (h *Host) Answer(ctx context.Context, request uuid.UUID, how driver.Verdict, reason string) error {
	if reason = events.Clean(reason); utf8.RuneCountInString(reason) > maxReason || !slices.Contains([]driver.Verdict{driver.Approve, driver.ApproveRoom, driver.Deny}, how) {
		return ErrInvalid
	}
	if how != driver.Deny {
		reason = ""
	}
	err := db.InTx(ctx, h.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		r, err := q.GetCodingRequest(ctx, request)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNone
		}
		if err != nil {
			return err
		}
		var asked driver.Request
		if err := json.Unmarshal(r.Body, &asked); err != nil {
			return err
		}
		if how == driver.ApproveRoom && asked.Scope == "" {
			return ErrInvalid
		}
		if err := q.LockCodingAgent(ctx, r.CodingAgentID); err != nil {
			return err
		}
		n, err := q.DecideCodingRequest(ctx, dbq.DecideCodingRequestParams{ID: request, State: string(how), Reason: reason, StepState: string(driver.Done), Now: h.Clock.Now()})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrDecided
		}
		return q.ShowCodingChange(ctx, r.CodingAgentID)
	})
	if err != nil {
		return fmt.Errorf("answer request %s: %w", request, err)
	}
	h.Bell.Ring()
	return nil
}

// ErrNothing means that there is nothing to make shorter.
var ErrNothing = errors.New("the coding agent has not been told anything that could be made shorter, or the room is archived")

// Compact has the conversation of the one in a room made shorter for its model, once.
// Whoever looks after it sees to that when no turn runs. That something could not be
// begun before is no reason not to try again.
func (h *Host) Compact(ctx context.Context, room uuid.UUID) error {
	err := db.InTx(ctx, h.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		at, err := q.CodingAgentAt(ctx, room)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && at.Shut != "" {
			return ErrNone
		}
		if err != nil {
			return err
		}
		if err := q.LockCodingAgent(ctx, at.ID); err != nil {
			return err
		}
		is, err := q.GetCodingAgent(ctx, at.ID)
		if err != nil {
			return err
		}
		if is.Archived || is.CodingAgent.SessionID == "" {
			return ErrNothing
		}
		n, err := q.AskCompaction(ctx, dbq.AskCompactionParams{ID: uuid.Must(uuid.NewV7()), CodingAgentID: at.ID, Now: h.Clock.Now()})
		if err != nil || n == 0 {
			return err
		}
		if err := q.ClearCodingProblem(ctx, at.ID); err != nil {
			return err
		}
		return q.ShowCodingChange(ctx, at.ID)
	})
	if err != nil {
		return fmt.Errorf("make the conversation in room %s shorter: %w", room, err)
	}
	h.Bell.Ring()
	return nil
}

// EndTasks ends some of what goes on beside the turns of the one in a room, by their
// steps, and nothing else. What has ended, or is about to, is left alone. Whoever looks
// after it tells the program.
func (h *Host) EndTasks(ctx context.Context, room uuid.UUID, steps []int64) error {
	err := db.InTx(ctx, h.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		at, err := q.CodingAgentAt(ctx, room)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && at.Shut != "" {
			return ErrNone
		}
		if err != nil {
			return err
		}
		if err := q.LockCodingAgent(ctx, at.ID); err != nil {
			return err
		}
		n, err := q.EndCodingTasks(ctx, dbq.EndCodingTasksParams{CodingAgentID: at.ID, Steps: steps, Now: h.Clock.Now()})
		if err != nil || n == 0 {
			return err
		}
		return q.ShowCodingChange(ctx, at.ID)
	})
	if err != nil {
		return fmt.Errorf("end something in room %s: %w", room, err)
	}
	h.Bell.Ring()
	return nil
}
