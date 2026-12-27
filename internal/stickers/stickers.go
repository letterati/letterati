// Package stickers keeps the libraries of the agents: the stickers and custom emoji that
// each has collected, with the names it gave them. A library is one agent's, and only that
// agent changes it. Nothing else writes these tables.
package stickers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
)

// The kinds of what is in a library. A sticker is sent as a message of its own, and a
// custom emoji stands within words.
const (
	Sticker     = "sticker"
	CustomEmoji = "custom_emoji"
)

// The changes.
const (
	Added     = "added"
	Renamed   = "renamed"
	Noted     = "noted"
	Favored   = "favored"
	Unfavored = "unfavored"
	Deleted   = "deleted"
)

const (
	// MaxName and MaxNote are how long a name and a note may be, in characters.
	MaxName = 40
	MaxNote = 500
)

var (
	// ErrNone means that the library has nothing of this name.
	ErrNone = errors.New("there is no such sticker in the library")
	// ErrName means that something else in it has the name.
	ErrName = errors.New("the library has something of this name already")
	// ErrHas means that the same sticker or custom emoji is in it already.
	ErrHas = errors.New("the library has this sticker already")
	// ErrFile means that the file is not there any more.
	ErrFile = errors.New("the file of the sticker is not there")
	// ErrNote means that a note is longer than MaxNote.
	ErrNote = errors.New("the note is too long")
)

// NameError says what is wrong with a name: one of the constants below.
type NameError string

func (e NameError) Error() string { return "the name of a sticker: " + string(e) }

const (
	NameEmpty = NameError("empty")
	// NameLong means that it has more than MaxName characters, NameMarks that < or > is in
	// it, which would end the tag that a custom emoji is written with, and NameLine that it
	// is not one line that can be seen.
	NameLong  = NameError("long")
	NameMarks = NameError("marks")
	NameLine  = NameError("line")
)

// CheckName returns what is wrong with a name, which has no blanks around it.
func CheckName(name string) error {
	switch {
	case name == "":
		return NameEmpty
	case utf8.RuneCountInString(name) > MaxName:
		return NameLong
	case strings.ContainsAny(name, "<>"):
		return NameMarks
	case name != strings.TrimSpace(name), !utf8.ValidString(name), strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) }):
		return NameLine
	}
	return nil
}

// CheckNote returns ErrNote when a note is too long.
func CheckNote(note string) error {
	if utf8.RuneCountInString(note) > MaxNote {
		return ErrNote
	}
	return nil
}

// Item is one sticker or custom emoji in a library.
type Item struct {
	ID   uuid.UUID
	Kind string
	Name string
	// Note is what the agent wrote down about when to use it.
	Note     string
	Favorite bool
	// File is as a message has it that it is sent with. Its Sticker is always there, and
	// has the Item and Name too.
	File events.File
	At   time.Time
	// Deleted is when the agent deleted it; nil while it has it.
	Deleted *time.Time
}

func item(s dbq.Sticker, f dbq.File) Item {
	i := Item{ID: s.ID, Kind: s.Kind, Name: s.Name, Note: s.Note, Favorite: s.Favorite, File: events.FileOf(f), At: s.CreatedAt, Deleted: s.DeletedAt}
	i.File.Sticker = &events.Sticker{Format: s.Format, Emoji: s.Emoji, Platform: s.Platform, UniqueID: s.UniqueID, EmojiID: s.EmojiID, Set: s.SetName, Item: s.ID, Name: s.Name}
	return i
}

// DB is a pool or a transaction. What changes a library is a transaction within it.
type DB interface {
	dbq.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Library changes the libraries of all agents.
type Library struct{ Clock clock.Clock }

// New is what goes into a library.
type New struct {
	Name, Note string
	Favorite   bool
	// File is one that is ready, or that a message has. It is kept from then on.
	File uuid.UUID
	// Is says what it is. A custom emoji has an EmojiID. Item and Name do not count.
	Is events.Sticker
}

// Add puts something into an agent's library. step is the one of the agent that does it, by
// its number in the timeline, or 0 when that is not known. An error may be a NameError,
// ErrNote, ErrName, ErrHas or ErrFile. Whether the file is one of a sticker is for Check.
func (l *Library) Add(ctx context.Context, db DB, agent uuid.UUID, n New, step int64) (Item, error) {
	if err := CheckName(n.Name); err != nil {
		return Item{}, err
	}
	if err := CheckNote(n.Note); err != nil {
		return Item{}, err
	}
	kind, now := Sticker, l.Clock.Now()
	if n.Is.EmojiID != "" {
		kind = CustomEmoji
	}
	row := dbq.InsertStickerParams{
		ID: uuid.New(), AgentID: agent, Kind: kind, Name: n.Name, Note: n.Note, Favorite: n.Favorite, FileID: n.File, Format: n.Is.Format, Emoji: n.Is.Emoji,
		Platform: n.Is.Platform, UniqueID: n.Is.UniqueID, EmojiID: n.Is.EmojiID, SetName: n.Is.Set, Now: now,
	}
	var out Item
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Held, so that it is not cleared away meanwhile.
		found, err := q.LockFiles(ctx, []uuid.UUID{n.File})
		if err != nil {
			return err
		}
		if len(found) == 0 || found[0].State != "ready" && found[0].State != "kept" {
			return ErrFile
		}
		// Which of the two a second index would refuse is not certain, and a name is the
		// easier to change.
		if _, err := named(ctx, tx, agent, n.Name); !errors.Is(err, ErrNone) {
			if err == nil {
				err = ErrName
			}
			return err
		}
		if found[0].State == "ready" {
			if _, err := q.KeepFiles(ctx, dbq.KeepFilesParams{Ids: []uuid.UUID{n.File}}); err != nil {
				return err
			}
		}
		row.Sha256 = found[0].Sha256
		if err := q.InsertSticker(ctx, row); err != nil {
			return err
		}
		if err := change(ctx, tx, Added, dbq.Sticker{ID: row.ID, AgentID: agent, Name: n.Name, Note: n.Note, Favorite: n.Favorite}, step, now); err != nil {
			return err
		}
		out, err = named(ctx, tx, agent, n.Name)
		return err
	})
	if err != nil {
		return Item{}, wrong("add a sticker", err)
	}
	return out, nil
}

// wrong tells which rule of the database's an error is about.
func wrong(what string, err error) error {
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok && pg.Code == "23505" {
		if pg.ConstraintName == "stickers_name" {
			return ErrName
		}
		return ErrHas
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNone
	}
	return fmt.Errorf("%s: %w", what, err)
}

func change(ctx context.Context, tx pgx.Tx, what string, s dbq.Sticker, step int64, now time.Time) error {
	c := dbq.InsertStickerChangeParams{StickerID: s.ID, Change: what, Name: s.Name, Note: s.Note, Favorite: s.Favorite, AgentID: s.AgentID, Now: now}
	if step != 0 {
		c.Step = &step
	}
	return dbq.New(tx).InsertStickerChange(ctx, c)
}

func (l *Library) change(ctx context.Context, db DB, what string, step int64, do func(*dbq.Queries, time.Time) (dbq.Sticker, error)) error {
	now := l.Clock.Now()
	if err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		s, err := do(dbq.New(tx), now)
		if err != nil {
			return err
		}
		return change(ctx, tx, what, s, step, now)
	}); err != nil {
		return wrong("change a sticker", err)
	}
	return nil
}

// Rename gives something in the library another name.
func (l *Library) Rename(ctx context.Context, db DB, agent uuid.UUID, name, to string, step int64) error {
	if err := CheckName(to); err != nil {
		return err
	}
	return l.change(ctx, db, Renamed, step, func(q *dbq.Queries, _ time.Time) (dbq.Sticker, error) {
		return q.RenameSticker(ctx, dbq.RenameStickerParams{AgentID: agent, Name: name, ToName: to})
	})
}

// Note writes down when to use it; empty takes the note away.
func (l *Library) Note(ctx context.Context, db DB, agent uuid.UUID, name, note string, step int64) error {
	if err := CheckNote(note); err != nil {
		return err
	}
	return l.change(ctx, db, Noted, step, func(q *dbq.Queries, _ time.Time) (dbq.Sticker, error) {
		return q.NoteSticker(ctx, dbq.NoteStickerParams{AgentID: agent, Name: name, Note: note})
	})
}

// Favor makes it one of the agent's favorites, or none any more, and reports whether that
// changed anything.
func (l *Library) Favor(ctx context.Context, db DB, agent uuid.UUID, name string, favorite bool, step int64) (bool, error) {
	what := Favored
	if !favorite {
		what = Unfavored
	}
	err := l.change(ctx, db, what, step, func(q *dbq.Queries, _ time.Time) (dbq.Sticker, error) {
		return q.FavorSticker(ctx, dbq.FavorStickerParams{AgentID: agent, Name: name, Favorite: favorite})
	})
	if errors.Is(err, ErrNone) {
		_, err = Named(ctx, db, agent, name)
		return false, err
	}
	return err == nil, err
}

// Delete takes it out of the library. What was said with it still has it, and so has its
// history.
func (l *Library) Delete(ctx context.Context, db DB, agent uuid.UUID, name string, step int64) error {
	return l.change(ctx, db, Deleted, step, func(q *dbq.Queries, now time.Time) (dbq.Sticker, error) {
		return q.DeleteSticker(ctx, dbq.DeleteStickerParams{AgentID: agent, Name: name, Now: now})
	})
}

// All is what an agent has, the oldest first.
func All(ctx context.Context, db dbq.DBTX, agent uuid.UUID) ([]Item, error) {
	rows, err := dbq.New(db).StickersOf(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("the stickers of %s: %w", agent, err)
	}
	out := make([]Item, len(rows))
	for i, r := range rows {
		out[i] = item(r.Sticker, r.File)
	}
	return out, nil
}

// Ever is what an agent has and what it deleted, the newest first.
func Ever(ctx context.Context, db dbq.DBTX, agent uuid.UUID) ([]Item, error) {
	rows, err := dbq.New(db).StickersEver(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("the stickers of %s: %w", agent, err)
	}
	out := make([]Item, len(rows))
	for i, r := range rows {
		out[i] = item(r.Sticker, r.File)
	}
	return out, nil
}

// Named is what an agent has by a name. The error is ErrNone when it has nothing by it.
func Named(ctx context.Context, db dbq.DBTX, agent uuid.UUID, name string) (Item, error) {
	return named(ctx, db, agent, name)
}

func named(ctx context.Context, db dbq.DBTX, agent uuid.UUID, name string) (Item, error) {
	r, err := dbq.New(db).StickerNamed(ctx, dbq.StickerNamedParams{AgentID: agent, Name: name})
	if err != nil {
		return Item{}, wrong("a sticker by its name", err)
	}
	return item(r.Sticker, r.File), nil
}

// Same is the one that an agent has which is the same as a sticker or custom emoji: by what
// the platform calls it, or by what is in its file. The error is ErrNone when it has none.
func Same(ctx context.Context, db dbq.DBTX, agent uuid.UUID, f events.File) (Item, error) {
	if f.Sticker == nil {
		return Item{}, ErrNone
	}
	r, err := dbq.New(db).SameSticker(ctx, dbq.SameStickerParams{
		AgentID: agent, FileID: f.ID, Platform: f.Sticker.Platform, UniqueID: f.Sticker.UniqueID, EmojiID: f.Sticker.EmojiID,
	})
	if err != nil {
		return Item{}, wrong("the same sticker", err)
	}
	return item(r.Sticker, r.File), nil
}

// EmojiIn are the custom emoji of the agents who are in a conversation, each once.
func EmojiIn(ctx context.Context, db dbq.DBTX, conversation uuid.UUID) ([]Item, error) {
	rows, err := dbq.New(db).EmojiIn(ctx, conversation)
	if err != nil {
		return nil, fmt.Errorf("the custom emoji in conversation %s: %w", conversation, err)
	}
	var out []Item
	seen := map[[2]string]bool{}
	for _, r := range rows {
		if key := [2]string{r.Sticker.Platform, r.Sticker.EmojiID}; !seen[key] {
			seen[key], out = true, append(out, item(r.Sticker, r.File))
		}
	}
	return out, nil
}

// Own are the names by which an agent has some of what is given, by events.File.Key.
func Own(ctx context.Context, db dbq.DBTX, agent uuid.UUID, some []events.File) (map[string]string, error) {
	var out map[string]string
	for _, f := range some {
		if _, known := out[f.Key()]; known {
			continue
		}
		i, err := Same(ctx, db, agent, f)
		if errors.Is(err, ErrNone) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if out == nil {
			out = map[string]string{}
		}
		out[f.Key()] = i.Name
	}
	return out, nil
}

// Change is one change, with how the sticker was after it.
type Change struct {
	What, Name, Note string
	Favorite         bool
	At               time.Time
	// Agent did it, in the step that has this number in its timeline, or 0 when that is
	// not known.
	Agent uuid.UUID
	Step  int64
}

// History is every change to one of them, the newest first.
func History(ctx context.Context, db dbq.DBTX, id uuid.UUID) ([]Change, error) {
	rows, err := dbq.New(db).StickerChanges(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("the history of sticker %s: %w", id, err)
	}
	out := make([]Change, len(rows))
	for i, r := range rows {
		out[i] = Change{What: r.Change, Name: r.Name, Note: r.Note, Favorite: r.Favorite, At: r.CreatedAt, Agent: r.AgentID}
		if r.Step != nil {
			out[i].Step = *r.Step
		}
	}
	return out, nil
}

// Use is how often an agent has sent something, and when and where it last did.
type Use struct {
	Times        int64
	At           time.Time
	Conversation uuid.UUID
	Event        int64
}

// Used is the use of everything that an agent has or had, by Item.ID. It has nothing of
// what was never sent.
func Used(ctx context.Context, db dbq.DBTX, agent uuid.UUID) (map[uuid.UUID]Use, error) {
	rows, err := dbq.New(db).StickersSent(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("the stickers that %s has sent: %w", agent, err)
	}
	out := make(map[uuid.UUID]Use, len(rows))
	for _, r := range rows {
		out[r.Item] = Use{Times: r.Times, At: r.LastAt, Conversation: r.LastConversation, Event: r.LastEvent}
	}
	return out, nil
}

// Words are those a search is for: what stands between blanks and |, each once.
func Words(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return r == '|' || unicode.IsSpace(r) }) {
		if !slices.ContainsFunc(out, func(o string) bool { return folded(o) == folded(w) }) && folded(w) != "" {
			out = append(out, w)
		}
	}
	return out
}

// folded is a text as it is compared: without capitals, and without U+FE0F, which an emoji
// has or not.
func folded(s string) string { return strings.ReplaceAll(strings.ToLower(s), "\ufe0f", "") }

// Found is something in the library, with the words it was found by.
type Found struct {
	Item
	By []string
}

// Find looks for words in names, notes, emoji and sets. One word is enough; whatever has
// more of them comes first, then the favorites, and else they stay in their order. Without
// words it is all.
func Find(all []Item, words []string) []Found {
	var out []Found
	for _, i := range all {
		text := folded(strings.Join([]string{i.Name, i.Note, i.File.Sticker.Emoji, i.File.Sticker.Set}, "\n"))
		f := Found{Item: i}
		for _, w := range words {
			if strings.Contains(text, folded(w)) {
				f.By = append(f.By, w)
			}
		}
		if len(words) == 0 || len(f.By) > 0 {
			out = append(out, f)
		}
	}
	slices.SortStableFunc(out, func(a, b Found) int {
		if d := len(b.By) - len(a.By); d != 0 || a.Favorite == b.Favorite {
			return d
		}
		if a.Favorite {
			return -1
		}
		return 1
	})
	return out
}
