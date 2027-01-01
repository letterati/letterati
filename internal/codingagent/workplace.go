package codingagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

// What the user sees of where a room works: the directory and the same place in the
// other worktrees of its repository, what changed there, and what its coding agent
// edited itself. A page names the room and nothing else of the machine. What is asked
// there goes through ForRoom, which asks whether it still may, and Quietly, so that no
// machine is started for a look.

// Sight says whether that can be seen now, and why not.
type Sight string

const (
	SightOpen Sight = "open"
	// SightStopped is that the machine is stopped until it is used, and SightAway
	// that it is not connected.
	SightStopped Sight = "stopped"
	SightAway    Sight = "away"
	// SightGone is that the directory is not there any more.
	SightGone Sight = "gone"
	// SightShut is that nothing may be done there for the room any more.
	SightShut Sight = "shut"
)

// Workplace is where a room works. Without SightOpen there is nothing else to say.
type Workplace struct {
	Sight Sight
	space.Project
	// Recent is the one of Trees that the coding agent worked in last; empty when none
	// is there.
	Recent string
}

// StepAt is a step of a turn, as a page shows it.
type StepAt struct {
	Turn uuid.UUID
	Step int64
}

// Work is what changed in one of the trees.
type Work struct {
	// Against is as space.Changes has it, and More.
	Against string
	Files   []Changed
	More    bool
	// Edited are the files that the coding agent changed with its tools and that are
	// not among Files, those last edited first: git ignores them, or they are
	// elsewhere, or as they were. Without a repository they are all there is.
	Edited []Edited
	At     time.Time
}

// Changed is a changed file with the step that changed it last, if the coding agent
// did it with its tools.
type Changed struct {
	space.Change
	StepAt
}

// Edited is a file under the path that its edits name. Kind is what the last one did.
type Edited struct {
	Path, Kind string
	Edits      int
	StepAt
}

// Edit is what one step did to a file.
type Edit struct {
	driver.File
	StepAt
	At time.Time
}

// Seen is a file as it is on the machine.
type Seen struct {
	Kind SeenKind
	// Data is the text or the picture, and Type what kind of picture that is.
	Data []byte
	Type string
	Size int64
	// More says that this is only the beginning of the text.
	More bool
	At   time.Time
}

// SeenKind is what a page can show of a file: of SeenOther only its size.
type SeenKind string

const (
	SeenText    SeenKind = "text"
	SeenPicture SeenKind = "picture"
	SeenOther   SeenKind = "other"
)

const (
	// maxSeen is how much of a file is read, and so how big a picture may be, and
	// maxText how much of a text is shown.
	maxSeen = 3 << 20
	maxText = 1 << 20
	// maxEdits is how many edits of a file are shown, and maxEditDiffs how much of
	// their diffs all together.
	maxEdits     = 100
	maxEditDiffs = 2 << 20
	// maxFound is how many files are offered to somebody who types, and maxSought how long
	// what they typed may be, in bytes.
	maxFound  = 20
	maxSought = 1000
)

// workplace is where a room works, and what the user may do there.
type workplace struct {
	rooms.Place
	as space.Agent
	// coding is the coding agent that is there, or Nil.
	coding uuid.UUID
}

// workplace returns ErrNone for a room that has no place, and space.ErrNotFound for one
// whose Space is gone.
func (h *Host) workplace(ctx context.Context, room uuid.UUID) (workplace, error) {
	at, err := rooms.PlaceOf(ctx, h.Pool, room)
	switch {
	case err != nil:
		return workplace{}, err
	case at.Directory == "":
		return workplace{}, ErrNone
	case at.Space == uuid.Nil:
		return workplace{}, space.ErrNotFound
	}
	rows, err := dbq.New(h.Pool).CodingAgentsIn(ctx, []uuid.UUID{room})
	if err != nil {
		return workplace{}, fmt.Errorf("the coding agent of room %s: %w", room, err)
	}
	w := workplace{Place: at, as: h.Spaces.ForRoom(room).Quietly()}
	if len(rows) > 0 {
		w.coding = rows[0].CodingAgent.ID
	}
	return w, nil
}

// Workplace looks at where a room works.
func (h *Host) Workplace(ctx context.Context, room uuid.UUID) (Workplace, error) {
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	w, err := h.workplace(ctx, room)
	var p space.Project
	if err == nil {
		p, err = w.as.Project(ctx, w.Space, w.Directory)
	}
	switch {
	case errors.Is(err, space.ErrNotFound):
		return Workplace{Sight: SightShut}, nil
	case errors.Is(err, space.ErrNotConnected) && h.Spaces.Asleep(w.Space):
		return Workplace{Sight: SightStopped}, nil
	case errors.Is(err, space.ErrNotConnected):
		return Workplace{Sight: SightAway}, nil
	case errors.Is(err, space.ErrMissing):
		return Workplace{Sight: SightGone}, nil
	case err != nil:
		return Workplace{}, err
	}
	out := Workplace{Sight: SightOpen, Project: p}
	if w.coding == uuid.Nil {
		return out, nil
	}
	out.Recent = p.Trees[0].Path
	if len(p.Trees) > 1 {
		rows, err := dbq.New(h.Pool).CodingWhereabouts(ctx, w.coding)
		if err != nil {
			return Workplace{}, fmt.Errorf("where coding agent %s was: %w", w.coding, err)
		}
		out.Recent = recent(w.Directory, p, rows)
	}
	return out, nil
}

// on is the absolute path that a coding agent means by one. Its directory may be
// behind a link, and the machine names that where it really is.
func on(directory string, p space.Project, name string) string {
	if !path.IsAbs(name) {
		return path.Join(p.Directory, name)
	}
	if rest, ok := strings.CutPrefix(name, strings.TrimSuffix(directory, "/")+"/"); ok {
		return path.Join(p.Directory, rest)
	}
	return path.Clean(name)
}

// recent is the tree that the last of some steps was in, other than the first: that
// one is where it begins, and where it returns to for a look or to merge. It is the
// first when no step was in another.
func recent(directory string, p space.Project, steps []dbq.CodingWhereaboutsRow) string {
	for _, s := range steps {
		var at []string
		if s.Kind == string(driver.Command) {
			// What a command says of where it goes tells more than where it began.
			at = append(goesTo(s.Command), s.Directory)
		} else if s.State != string(driver.Failed) {
			at = s.Paths
		}
		for _, one := range at {
			if one == "" || s.Kind == string(driver.Command) && !path.IsAbs(one) {
				continue
			}
			// They may lie within one another.
			tree, one := "", on(directory, p, one)
			for _, t := range p.Trees {
				if (one == t.Path || strings.HasPrefix(one, strings.TrimSuffix(t.Path, "/")+"/")) && len(t.Path) > len(tree) {
					tree = t.Path
				}
			}
			if tree != "" && tree != p.Trees[0].Path {
				return tree
			}
		}
	}
	return p.Trees[0].Path
}

var (
	// word is one of a shell line, quoted whole or with nothing in it that a shell
	// would read otherwise.
	word = `('[^']*'|"[^"\\$` + "`" + `]*"|[^\s;&|<>()'"\\$` + "`" + `]+)`
	// The brief of a step has its command on one line.
	cdFirst = regexp.MustCompile(`^\s*cd\s+` + word + `(?:\s|;|&|\||$)`)
	gitIn   = regexp.MustCompile(`(?:^|[\s;&|(])git\s+-C\s+` + word)
)

// goesTo are the directories in which a command says that it works: the one it
// changes to first, and those that git is given. Nothing else of it is understood.
func goesTo(command string) (out []string) {
	for _, m := range append(cdFirst.FindAllStringSubmatch(command, 1), gitIn.FindAllStringSubmatch(command, -1)...) {
		out = append(out, strings.Trim(m[1], `'"`))
	}
	return out
}

// Work lists what changed in one of the trees, the first for an empty one.
func (h *Host) Work(ctx context.Context, room uuid.UUID, tree string) (Work, error) {
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	w, err := h.workplace(ctx, room)
	if err != nil {
		return Work{}, err
	}
	p, err := w.as.Project(ctx, w.Space, w.Directory)
	if err != nil {
		return Work{}, err
	}
	if tree == "" {
		tree = p.Trees[0].Path
	}
	var out Work
	if p.Repository {
		found, err := w.as.Changes(ctx, w.Space, space.Within{Project: w.Directory, Tree: tree})
		if err != nil {
			return Work{}, err
		}
		out.Against, out.More = found.Against, found.More
		for _, f := range found.Files {
			out.Files = append(out.Files, Changed{Change: f})
		}
	}
	out.At = h.Clock.Now()
	rows, err := dbq.New(h.Pool).CodingEdits(ctx, dbq.CodingEditsParams{ID: w.coding})
	if err != nil {
		return Work{}, fmt.Errorf("the edits of coding agent %s: %w", w.coding, err)
	}
	changed, edited := map[string]*Changed{}, map[string]int{}
	for i := range out.Files {
		changed[path.Join(tree, out.Files[i].Path)] = &out.Files[i]
	}
	// What was done to a file before it was renamed belongs to it, unless there is
	// another of that name now.
	for i := range out.Files {
		if before := path.Join(tree, out.Files[i].From); out.Files[i].From != "" && changed[before] == nil {
			changed[before] = &out.Files[i]
		}
	}
	for _, r := range slices.Backward(rows) {
		at, step := on(w.Directory, p, r.Path), StepAt{r.TurnID, r.Shown}
		if c := changed[at]; c != nil {
			if c.Step == 0 {
				c.StepAt = step
			}
			continue
		}
		i, known := edited[at]
		if !known {
			i = len(out.Edited)
			edited[at] = i
			out.Edited = append(out.Edited, Edited{Path: r.Path, Kind: r.Kind, StepAt: step})
		}
		out.Edited[i].Edits++
	}
	return out, nil
}

// Diff is what changed in a file of Work.
func (h *Host) Diff(ctx context.Context, room uuid.UUID, tree, file, from string) (diff string, more bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	w, err := h.workplace(ctx, room)
	if err != nil {
		return "", false, err
	}
	return w.as.Diff(ctx, w.Space, space.Within{Project: w.Directory, Tree: tree}, file, from)
}

// Edits are what the coding agent did to a file with its tools, the first edit
// first, by the path that they name. more says that earlier ones are left out.
func (h *Host) Edits(ctx context.Context, room uuid.UUID, file string) (edits []Edit, more bool, err error) {
	q := dbq.New(h.Pool)
	agents, err := q.CodingAgentsIn(ctx, []uuid.UUID{room})
	if err == nil && len(agents) == 0 || strings.ContainsRune(file, 0) || file == "" {
		return nil, false, ErrNone
	}
	if err != nil {
		return nil, false, fmt.Errorf("the coding agent of room %s: %w", room, err)
	}
	rows, err := q.CodingEdits(ctx, dbq.CodingEditsParams{ID: agents[0].CodingAgent.ID, Path: file})
	if err != nil {
		return nil, false, fmt.Errorf("the edits of a file: %w", err)
	}
	if len(rows) == 0 {
		return nil, false, ErrNone
	}
	if more = len(rows) > maxEdits; more {
		rows = rows[len(rows)-maxEdits:]
	}
	of, ids := map[int64]dbq.CodingEditsRow{}, []int64{}
	for _, r := range rows {
		of[r.ID] = r
		ids = append(ids, r.ID)
	}
	whole, err := q.CodingEditsWhole(ctx, dbq.CodingEditsWholeParams{Ids: ids, Path: file})
	if err != nil {
		return nil, false, fmt.Errorf("the edits of a file: %w", err)
	}
	size := 0
	for _, r := range slices.Backward(whole) {
		e := Edit{StepAt: StepAt{of[r.ID].TurnID, of[r.ID].Shown}, At: of[r.ID].At}
		if err := json.Unmarshal(r.File, &e.File); err != nil {
			return nil, false, fmt.Errorf("read step %d: %w", r.ID, err)
		}
		if size += len(e.Diff); size > maxEditDiffs && len(edits) > 0 {
			more = true
			break
		}
		edits = append(edits, e)
	}
	slices.Reverse(edits)
	return edits, more, nil
}

// Browse lists a directory in one of the trees.
func (h *Host) Browse(ctx context.Context, room uuid.UUID, tree, dir string, ignored bool) ([]space.Entry, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	w, err := h.workplace(ctx, room)
	if err != nil {
		return nil, false, err
	}
	return w.as.Browse(ctx, w.Space, space.Within{Project: w.Directory, Tree: tree}, dir, ignored)
}

// FindFiles finds files of the directory by what the user has typed of their paths.
func (h *Host) FindFiles(ctx context.Context, room uuid.UUID, words string) ([]string, error) {
	if words == "" || len(words) > maxSought {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	w, err := h.workplace(ctx, room)
	if err != nil {
		return nil, err
	}
	return w.as.Find(ctx, w.Space, space.Within{Project: w.Directory}, words, maxFound)
}

// See reads a file in one of the trees. With edited it is one that the coding agent
// changed with its tools, by the very path that an edit names, wherever that is: what
// was in it then can be read in the conversation anyway.
func (h *Host) See(ctx context.Context, room uuid.UUID, tree, file string, edited bool) (Seen, error) {
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	w, err := h.workplace(ctx, room)
	if err != nil {
		return Seen{}, err
	}
	var data []byte
	var size int64
	if edited {
		if file == "" || strings.ContainsRune(file, 0) {
			return Seen{}, ErrNone
		}
		rows, err := dbq.New(h.Pool).CodingEdits(ctx, dbq.CodingEditsParams{ID: w.coding, Path: file})
		if err != nil {
			return Seen{}, fmt.Errorf("the edits of a file: %w", err)
		}
		if len(rows) == 0 {
			return Seen{}, ErrNone
		}
		p, err := w.as.Project(ctx, w.Space, w.Directory)
		if err != nil {
			return Seen{}, err
		}
		data, size, err = w.as.ReadEdited(ctx, w.Space, on(w.Directory, p, file), maxSeen)
		if err != nil {
			return Seen{}, err
		}
	} else if data, size, err = w.as.Read(ctx, w.Space, space.Within{Project: w.Directory, Tree: tree}, file, maxSeen); err != nil {
		return Seen{}, err
	}
	out := Seen{Kind: SeenOther, Size: size, At: h.Clock.Now()}
	whole := int64(len(data)) == size
	switch kind := http.DetectContentType(data); {
	case files.Picture(kind):
		if whole {
			out.Kind, out.Data, out.Type = SeenPicture, data, kind
		}
	case bytes.IndexByte(data[:min(len(data), 8000)], 0) < 0: // as git tells them apart
		if out.More = !whole || len(data) > maxText; len(data) > maxText {
			data = data[:maxText]
			if end := bytes.LastIndexByte(data, '\n'); end > 0 {
				data = data[:end+1]
			}
		}
		out.Kind, out.Data = SeenText, []byte(space.Clean(string(data)))
	}
	return out, nil
}
