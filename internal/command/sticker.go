package command

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/daemon"
	"github.com/letterati/letterati/internal/stickers"
)

// Stickers is what Sticker needs.
type Stickers struct {
	Pool    *pgxpool.Pool
	Library *stickers.Library
	Files   *files.Store
	Spaces  *space.Manager
}

const (
	// maxStickerWords is how many words are looked for at once, and maxListed how many
	// stickers a list has, on a sheet or not.
	maxStickerWords = 20
	maxListed       = 500
	// maxStickerNames is how many names are tried for a file in the Space, and
	// writtenAtOnce how many files go there at a time for a sheet.
	maxStickerNames = 100
	writtenAtOnce   = 8
)

// errNumber means that where the program was started there is no message of this number, or
// none with a sticker, that the agent may find.
var errNumber = errors.New("no such sticker in the conversation")

// errEmoji means that what a sticker is to stand for is no emoji.
var errEmoji = errors.New("no emoji")

// oneEmoji reports whether a text may be a single emoji. Which there are is known to nobody
// for long: this only keeps out words, blanks and marks.
func oneEmoji(s string) bool {
	return s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= 10 && !strings.ContainsFunc(s, func(r rune) bool {
		return r < 0x80 && !strings.ContainsRune("0123456789#*", r) || unicode.IsSpace(r) || unicode.IsLetter(r) || unicode.IsControl(r)
	}) && strings.ContainsFunc(s, func(r rune) bool { return r >= 0x80 })
}

// Sticker answers `letterati sticker`: the agent looks at its library and puts it in order,
// with files that the command made ready there or is to draw. As with every subcommand,
// another agent of the Space can say that it is this one; nothing that is in a library is
// ever lost by that. A sticker out of a conversation is only given to a program that was
// started there, by which nobody gets at what was sent elsewhere.
func Sticker(s Stickers) Handler {
	return func(ctx context.Context, by Caller, arguments json.RawMessage) (space.Answer, error) {
		var call daemon.StickerCall
		if err := json.Unmarshal(arguments, &call); err != nil {
			call.Action = "" // which is none
		}
		call.Name = strings.TrimSpace(call.Name)
		told := prompt.Library{Name: call.Name, Path: call.Path}
		done, err := s.do(ctx, by, call, &told)
		voice := prompt.Voice{Language: by.Language}
		if err == nil {
			return space.Answer{Text: voice.Library(done, told), Paths: told.Paths}, nil
		}
		for why, name := range map[error]string{
			errUsage:              "library_what",
			errNumber:             "library_number",
			stickers.ErrNone:      "library_none",
			stickers.ErrName:      "library_taken",
			stickers.ErrHas:       "library_has",
			stickers.ErrNote:      "library_note_long",
			stickers.ErrFile:      "library_storage",
			stickers.NameEmpty:    "library_name_empty",
			stickers.NameLong:     "library_name_long",
			stickers.NameMarks:    "library_name_marks",
			stickers.NameLine:     "library_name_line",
			errEmoji:              "library_emoji",
			files.ErrTooBig:       "library_storage", // of what may be there at all
			files.ErrStorage:      "library_storage",
			files.ErrNone:         "library_storage", // somebody took it out of there
			space.ErrMissing:      "library_missing",
			space.ErrFileExists:   "library_there",
			space.ErrNotConnected: "library_away",
			space.ErrNotFound:     "library_no_space",
		} {
			if errors.Is(err, why) {
				return space.Answer{Text: voice.Library(name, told), Failed: true}, nil
			}
		}
		if wrong, ok := errors.AsType[*stickers.FileError](err); ok {
			told.Wrong = *wrong
			return space.Answer{Text: voice.Library("library_wrong", told), Failed: true}, nil
		}
		if said, ok := errors.AsType[*space.InvalidError](err); ok {
			told.Reason = said.Reason
			return space.Answer{Text: voice.Library("library_unreadable", told), Failed: true}, nil
		}
		return space.Answer{}, fmt.Errorf("letterati sticker %s: %w", call.Action, err)
	}
}

// do returns the text for what was done. No step is known for a change, since a program
// can go on long after the agent started it.
func (s Stickers) do(ctx context.Context, by Caller, call daemon.StickerCall, told *prompt.Library) (done string, err error) {
	switch call.Action {
	case daemon.StickerList:
		return "library_list", s.list(ctx, by, call, told)
	case daemon.StickerShow:
		return "library_shown", s.show(ctx, by, call, told)
	case daemon.StickerAdd:
		return "library_added", s.add(ctx, by, call, told)
	case daemon.StickerNote:
		if err := s.Library.Note(ctx, s.Pool, by.Agent, call.Name, strings.TrimSpace(call.Note), 0); err != nil {
			return "", err
		}
		told.One, err = stickers.Named(ctx, s.Pool, by.Agent, call.Name)
		return "library_noted", err
	case daemon.StickerFavor, daemon.StickerUnfav:
		changed, err := s.Library.Favor(ctx, s.Pool, by.Agent, call.Name, call.Action == daemon.StickerFavor, 0)
		if err != nil {
			return "", err
		}
		told.Same = !changed
		told.One, err = stickers.Named(ctx, s.Pool, by.Agent, call.Name)
		return "library_favored", err
	case daemon.StickerRename:
		to := strings.TrimSpace(call.NewName)
		told.Was = call.Name
		if told.Same = to == call.Name; !told.Same {
			if err := s.Library.Rename(ctx, s.Pool, by.Agent, call.Name, to, 0); err != nil {
				if !errors.Is(err, stickers.ErrNone) {
					told.Name = to
				}
				return "", err
			}
		}
		told.One, err = stickers.Named(ctx, s.Pool, by.Agent, to)
		return "library_renamed", err
	case daemon.StickerRemove:
		if told.One, err = stickers.Named(ctx, s.Pool, by.Agent, call.Name); err != nil {
			return "", err
		}
		return "library_deleted", s.Library.Delete(ctx, s.Pool, by.Agent, call.Name, 0)
	}
	return "", errUsage
}

func (s Stickers) list(ctx context.Context, by Caller, call daemon.StickerCall, told *prompt.Library) error {
	if call.Directory != "" && !path.IsAbs(call.Directory) {
		return errUsage
	}
	all, err := stickers.All(ctx, s.Pool, by.Agent)
	if err != nil {
		return err
	}
	told.Total, told.Recent, told.Favorites, told.Numbered = len(all), call.Recent, call.Favorite, call.Directory != ""
	told.Words = stickers.Words(strings.Join(call.Words, " "))
	if len(told.Words) > maxStickerWords {
		told.Words = told.Words[:maxStickerWords]
	}
	var used map[string]prompt.LibraryItem
	if call.Recent {
		if used, err = s.used(ctx, by); err != nil {
			return err
		}
	}
	found := stickers.Find(all, told.Words)
	found = slices.DeleteFunc(found, func(f stickers.Found) bool {
		_, sent := used[f.ID.String()]
		return call.Favorite && !f.Favorite || call.Recent && !sent
	})
	for _, f := range found {
		one := used[f.ID.String()]
		one.Item, one.By = f.Item, f.By
		told.Found = append(told.Found, one)
	}
	if call.Recent {
		slices.SortStableFunc(told.Found, func(a, b prompt.LibraryItem) int {
			// More words first, as ever, but then when it was, and not what is a favorite.
			return cmp.Or(cmp.Compare(len(b.By), len(a.By)), b.Last.Compare(a.Last))
		})
	}
	if told.More = max(0, len(told.Found)-maxListed); told.More > 0 {
		told.Found = told.Found[:maxListed]
	}
	if told.Numbered {
		told.Paths = s.toDraw(ctx, by, call.Directory, told.Found)
	}
	return nil
}

// used are those that the agent has sent, by their ids, with nothing but that.
func (s Stickers) used(ctx context.Context, by Caller) (map[string]prompt.LibraryItem, error) {
	uses, err := stickers.Used(ctx, s.Pool, by.Agent)
	if err != nil {
		return nil, err
	}
	zone, err := dbq.New(s.Pool).UserZone(ctx)
	if err != nil {
		return nil, fmt.Errorf("where the user is: %w", err)
	}
	voice, out := prompt.Voice{Language: by.Language}, map[string]prompt.LibraryItem{}
	for id, u := range uses {
		out[id.String()] = prompt.LibraryItem{Times: u.Times, Last: u.At, When: voice.Time(u.At, zone)}
	}
	return out, nil
}

// toDraw writes a file for each of these into a directory of the command's, and returns
// their paths, which are empty for those that could not be written: the command says which
// they are.
func (s Stickers) toDraw(ctx context.Context, by Caller, dir string, found []prompt.LibraryItem) []string {
	paths := make([]string, len(found))
	var all sync.WaitGroup
	room := make(chan struct{}, writtenAtOnce)
	for i, f := range found {
		room <- struct{}{}
		all.Go(func() {
			defer func() { <-room }()
			// A still picture saves the Space from needing ffmpeg. Of an animated one the
			// command draws a better one by itself.
			still := f.File.Sticker.Format == events.StickerVideo && f.File.Copy != ""
			at := path.Join(dir, fmt.Sprintf("%03d%s", i+1, ending(f.File, still)))
			if s.write(ctx, by, f.File, still, at) == nil {
				paths[i] = at
			}
		})
	}
	all.Wait()
	return paths
}

// ending is that of a sticker's file, or of the still picture of one.
func ending(f events.File, still bool) string {
	kind := f.Type
	if still {
		kind = f.Copy
	} else if f.Sticker.Format == events.StickerAnimated {
		return ".tgs"
	} else if f.Sticker.Format == events.StickerVideo {
		return ".webm"
	}
	switch kind {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	}
	return ".webp"
}

// write puts the file of a sticker, or the still picture of it, into the Space, under a
// path that must be free (space.ErrFileExists).
func (s Stickers) write(ctx context.Context, by Caller, f events.File, still bool, at string) error {
	open := s.Files.Open
	if still {
		open = s.Files.OpenCopy
	}
	from, err := open(ctx, f.ID)
	if err != nil {
		return err
	}
	defer func() { _ = from.Close() }()
	_, err = s.Spaces.As(by.Agent).WriteFile(ctx, by.Space, at, from, 0, true)
	return err
}

// sent is the sticker in a message of the conversation that the program was started in.
func (s Stickers) sent(ctx context.Context, by Caller, message int64) (events.File, error) {
	raw, err := dbq.New(s.Pool).MessageFor(ctx, dbq.MessageForParams{ID: message, ConversationID: by.Conversation, AgentID: by.Agent})
	if errors.Is(err, pgx.ErrNoRows) {
		return events.File{}, errNumber
	}
	var m events.Message
	if err == nil {
		err = json.Unmarshal(raw, &m)
	}
	if err != nil {
		return events.File{}, fmt.Errorf("the message of a sticker: %w", err)
	}
	if i := slices.IndexFunc(m.Files, func(f events.File) bool { return f.Sticker != nil }); i >= 0 {
		return m.Files[i], nil
	}
	return events.File{}, errNumber
}

func (s Stickers) show(ctx context.Context, by Caller, call daemon.StickerCall, told *prompt.Library) error {
	if !path.IsAbs(call.Directory) {
		return errUsage
	}
	one, err := stickers.Named(ctx, s.Pool, by.Agent, call.Name)
	stem := one.Name
	if errors.Is(err, stickers.ErrNone) {
		number, bad := strconv.ParseInt(call.Name, 10, 64)
		if bad != nil || number <= 0 {
			return err
		}
		if told.Number = number; !by.within {
			return errNumber
		}
		f, err := s.sent(ctx, by, number)
		if err != nil {
			return err
		}
		stem = "sticker-" + call.Name
		if one, err = stickers.Same(ctx, s.Pool, by.Agent, f); err != nil && !errors.Is(err, stickers.ErrNone) {
			return err
		}
		one.File = f
	} else if err != nil {
		return err
	}
	told.One = one
	f := one.File
	// The same rules as for the names of files that are sent. The name of a sticker may be
	// anything that is one line.
	stem = strings.TrimSuffix(events.FileName(strings.NewReplacer("/", "_", `\`, "_").Replace(stem)+".x"), ".x")
	for _, still := range []bool{false, true} {
		if still && (f.Sticker.Format == events.StickerStatic || f.Copy == "") {
			break
		}
		end := ending(f, still)
		if still {
			end = "-still" + end
		}
		for n := 1; ; n++ {
			at := path.Join(call.Directory, stem+end)
			if n > 1 {
				at = path.Join(call.Directory, stem+"-"+strconv.Itoa(n)+end)
			}
			err := s.write(ctx, by, f, still, at)
			if errors.Is(err, space.ErrFileExists) && n < maxStickerNames {
				continue
			}
			if err != nil && !still {
				told.Path = at
				return err
			}
			if err == nil {
				told.Paths = append(told.Paths, at)
			}
			break // a sticker without a still picture is what was asked for all the same
		}
	}
	return nil
}

func (s Stickers) add(ctx context.Context, by Caller, call daemon.StickerCall, told *prompt.Library) error {
	n := stickers.New{Name: call.Name, Note: strings.TrimSpace(call.Note), Favorite: call.Favorite, Is: events.Sticker{Emoji: strings.TrimSpace(call.Emoji)}}
	// What can be refused without the file is refused before it is fetched.
	if err := errors.Join(stickers.CheckName(n.Name), stickers.CheckNote(n.Note)); err != nil {
		return err
	}
	if !path.IsAbs(call.Path) || call.Still != "" && !path.IsAbs(call.Still) {
		return errUsage
	}
	if !oneEmoji(n.Is.Emoji) {
		return errEmoji
	}
	one, err := stickers.Named(ctx, s.Pool, by.Agent, n.Name)
	if err == nil {
		told.One = one
		return stickers.ErrName
	}
	if !errors.Is(err, stickers.ErrNone) {
		return err
	}
	in := s.Spaces.As(by.Agent)
	at, from, err := in.OpenFile(ctx, by.Space, call.Path, 0, stickers.MaxStatic+1)
	if err != nil {
		return err
	}
	defer func() { _ = from.Close() }()
	if at.Size > stickers.MaxStatic {
		return &stickers.FileError{Why: stickers.FileBig, Size: at.Size}
	}
	var still io.Reader
	if call.Still != "" {
		// Without it, it is a sticker all the same.
		if _, picture, err := in.OpenFile(ctx, by.Space, call.Still, 0, stickers.MaxStatic+1); err == nil {
			defer func() { _ = picture.Close() }()
			still = picture
		}
	}
	taken, err := s.Files.TakeMoving(ctx, n.Name+path.Ext(at.Path), -1, io.LimitReader(from, stickers.MaxStatic+1), still)
	if err != nil {
		return err
	}
	// What was taken is what is checked, and not what the machine may give the next time.
	// A file that is no sticker is part of nothing, and is cleared away.
	kept, err := s.Files.Open(ctx, taken.ID)
	if err != nil {
		return err
	}
	defer func() { _ = kept.Close() }()
	if n.Is.Format, err = stickers.Check(kept, false); err != nil {
		return err
	}
	n.File = taken.ID
	one, err = s.Library.Add(ctx, s.Pool, by.Agent, n, 0)
	if errors.Is(err, stickers.ErrHas) {
		taken.Sticker = &n.Is
		if told.One, err = stickers.Same(ctx, s.Pool, by.Agent, taken); err == nil {
			err = stickers.ErrHas
		}
	}
	if err != nil {
		return err
	}
	told.One = one
	return nil
}
