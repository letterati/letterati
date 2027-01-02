package wake

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/drive"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/timeline"
)

// An agent is in several conversations at once, and in each it knows what it keeps as that
// was when it last saw it there. Every model that was tried went on with that after it had
// changed elsewhere: told in its main conversation that the user had moved, the agent still
// recommended walks in the old town in a room that was open already, in all of 16 trials, and
// told of the change, in none of 16.

// What a note is about that tells of something at the head of the context.
const (
	aboutMemory = "memory_changed"
	aboutSkills = "skills_changed"
)

// tellChanged tells the agent, before its next step, what it keeps has changed elsewhere. It
// is no reason to wake.
func (w *wake) tellChanged(tx pgx.Tx, t *timeline.Writer) (bool, error) {
	told, err := w.tellModels(tx, t)
	if err != nil {
		return false, err
	}
	seen, err := t.Seen(w.ctx, w.now.ID)
	if err != nil {
		return false, err
	}
	was := maps.Clone(seen)
	var notes []timeline.Note

	// Only the main conversation changes these, or the user, of which that hears by an event.
	// Where people from outside speak, another context begins instead (open).
	if w.agent.Room && !w.outside() {
		var all []memory.Changed
		for _, one := range []struct{ which, head string }{{memory.ThePrivate, w.now.Memory}, {memory.ThePublic, w.now.Public}} {
			told, _ := strconv.Atoi(seen[one.which].Version)
			c, version, err := memory.Since(w.ctx, tx, w.agent.ID, one.which, told, one.head)
			if err != nil {
				return false, err
			}
			if c.Any() {
				seen[one.which] = timeline.Sight{Version: strconv.Itoa(version)}
				all = append(all, c)
			}
		}
		if len(all) > 0 {
			notes = append(notes, timeline.Note{Text: w.voice.MemoryChanged(all), About: aboutMemory, Once: true})
		}
	}

	var old []prompt.Outdated
	for _, name := range slices.Sorted(maps.Keys(seen)) {
		if name == memory.ThePrivate || name == memory.ThePublic || name == seenModels {
			continue
		}
		version, err := w.versionOf(tx, name)
		if err != nil {
			return false, err
		}
		if version == seen[name].Version {
			continue
		}
		// It knows from here on that what it saw is out of date, whatever else becomes of it.
		delete(seen, name)
		old = append(old, prompt.Outdated{Name: name, Gone: version == ""})
	}
	if len(old) > 0 {
		// What it saw may stand in the next context as well, and so does this.
		notes = append(notes, timeline.Note{Text: w.voice.SeenChanged(old), About: "seen_changed"})
	}

	if maps.Equal(was, seen) {
		return told, nil
	}
	for _, n := range notes {
		if _, err := t.Record(w.ctx, w.now.ID, timeline.KindNote, 0, n); err != nil {
			return false, err
		}
	}
	return true, t.Saw(w.ctx, w.now.ID, seen)
}

// headed reports whether an entry tells what has changed of something that stands at the head
// of a context. The next one has that as it is then, and may have it otherwise than the entry
// says, which comes after it and would count.
func headed(it timeline.Entry) (bool, error) {
	if it.Kind != timeline.KindNote {
		return false, nil
	}
	var n timeline.Note
	err := it.Decode(&n)
	return n.About == aboutMemory || n.About == aboutSkills, err
}

// versionOf is which version of what the agent saw there is now; empty when it is gone.
func (w *wake) versionOf(tx pgx.Tx, name string) (string, error) {
	if at, is := strings.CutPrefix(name, spacetools.Full(drive.Name, "")); is {
		f, err := drive.Get(w.ctx, tx, w.agent.ID, at)
		if _, directory := errors.AsType[*drive.DirectoryError](err); directory || errors.Is(err, drive.ErrNone) {
			return "", nil
		}
		return f.ID.String(), err
	}
	which, _ := memory.ReadWhich(name)
	res, _, err := w.readMemory(tx, which, 1)
	if err != nil || res.Version == 0 {
		return "", err
	}
	return strconv.Itoa(res.Version), nil
}

// readMemory shows the private memory, a note, or what the agent keeps about a person or a
// group; false when it has no such private chat or group.
func (w *wake) readMemory(tx pgx.Tx, which memory.Which, start int) (memory.Result, bool, error) {
	if which.Room == "" {
		res, err := memory.Read(w.ctx, tx, w.agent.ID, which.Note, start)
		return res, true, err
	}
	person, chat, err := rooms.FindPrivate(w.ctx, tx, w.agent.ID, which.Room)
	if err != nil {
		return memory.Result{}, false, err
	}
	if chat != uuid.Nil {
		res, err := memory.ReadPerson(w.ctx, tx, w.agent.ID, person, rooms.Directory(chat), start)
		return res, true, err
	}
	g, found, err := rooms.FindGroup(w.ctx, tx, w.agent.ID, which.Room)
	if err != nil || !found {
		return memory.Result{}, false, err
	}
	res, err := memory.ReadGroup(w.ctx, tx, w.agent.ID, g.Conversation.ID, rooms.Directory(g.Conversation.ID), start)
	return res, true, err
}

// sawMemory writes down that a step has read a note, or what the agent keeps about a person
// or a group.
func (w *wake) sawMemory(t *timeline.Writer, step int64, res memory.Result) error {
	which, _ := memory.ReadWhich(res.Which)
	// Nobody but the main conversation changes a note, which therefore has nothing to hear of.
	if res.Version == 0 || which.Room == "" && (which.Note == "" || !w.agent.Room) {
		return nil
	}
	seen, err := t.Seen(w.ctx, w.now.ID)
	if err != nil {
		return err
	}
	seen[res.Which] = timeline.Sight{Version: strconv.Itoa(res.Version), Step: step}
	return t.Saw(w.ctx, w.now.ID, seen)
}

// sawFiles writes down what a step has seen of the agent's Drive.
func (w *wake) sawFiles(t *timeline.Writer, step int64, all []spacetools.Seen) error {
	if len(all) == 0 {
		return nil
	}
	seen, err := t.Seen(w.ctx, w.now.ID)
	if err != nil {
		return err
	}
	for _, f := range all {
		if f.From != "" {
			was, known := seen[f.From]
			delete(seen, f.From)
			delete(seen, f.Path)
			if known && f.Path != "" {
				seen[f.Path] = was
			}
			continue
		}
		// Somebody else changed it since it was seen here: of that it is still to be told,
		// though it has changed another part of it itself.
		if was, known := seen[f.Path]; known && f.Was != uuid.Nil && was.Version != f.Was.String() {
			continue
		}
		seen[f.Path] = timeline.Sight{Version: f.File.String(), Step: step}
	}
	return t.Saw(w.ctx, w.now.ID, seen)
}
