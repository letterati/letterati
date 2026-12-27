package wake

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/stickers"
	"github.com/letterati/letterati/internal/timeline"
)

// heardAs is what the agent is told of an event besides what is in it; nil for nothing.
func (w *wake) heardAs(tx pgx.Tx, e events.Event) (any, error) {
	var m events.Message
	if e.Kind != events.KindMessage {
		return nil, nil
	}
	if err := e.Decode(&m); err != nil {
		return nil, err
	}
	platform := ""
	if m.Via != nil {
		platform = m.Via.Platform
	}
	own, err := stickers.Own(w.ctx, tx, w.agent.ID, events.Stuck(m.Text, m.Files, m.Emoji, platform))
	if err != nil || len(own) == 0 {
		return nil, err
	}
	return timeline.Heard{Own: own}, nil
}

// lines tells of what was said in a room, with the stickers and custom emoji that the agent
// has by the names it gave them.
func (w *wake) lines(tx pgx.Tx, r rooms.Result) (string, error) {
	var all []events.File
	for _, l := range r.Page.Lines {
		all = append(all, events.Stuck(l.Text, l.Files, l.Pictures, "")...)
	}
	voice := w.voice
	var err error
	voice.Own, err = stickers.Own(w.ctx, tx, w.agent.ID, all)
	return voice.Room(r), err
}

// search looks up what was said before.
func (w *wake) search(tx pgx.Tx, s memory.Search) (string, bool, error) {
	r, err := s.Past(w.ctx, tx)
	if err != nil {
		return "", false, err
	}
	var all []events.File
	for _, e := range r.Found.Entries {
		all = append(all, slices.DeleteFunc(slices.Clone(e.Files), func(f events.File) bool { return f.Sticker == nil })...)
	}
	voice := w.voice
	voice.Own, err = stickers.Own(w.ctx, tx, w.agent.ID, all)
	return voice.Memory(r), !r.Refused, err
}

// picked are the sticker and the custom emoji that a call of say names, out of the agent's
// library.
type picked struct {
	sticker []events.File // one, or none
	emoji   map[string]events.File
}

// pick looks up what a call of say names. whys are all the reasons for which nothing of it
// can be said: nobody gets half of a message, or something else in the place of a sticker.
func (w *wake) pick(tx pgx.Tx, all texts, sticker string) (out picked, whys []string, err error) {
	why := func(name, about string) {
		if text := w.voice.Stickers(name, prompt.Stickers{Name: about}); !slices.Contains(whys, text) {
			whys = append(whys, text)
		}
	}
	find := func(name, kind, none, other string) (events.File, error) {
		i, err := stickers.Named(w.ctx, tx, w.agent.ID, name)
		switch {
		case errors.Is(err, stickers.ErrNone):
			why(none, name)
		case err != nil:
			return events.File{}, err
		case i.Kind != kind:
			why(other, name)
		}
		return i.File, nil
	}
	out.emoji = map[string]events.File{}
	for _, text := range all {
		names, ok := events.EmojiNames(text)
		if !ok {
			why("why_emoji_written", "")
		}
		if events.EmojiInCode(text) {
			why("why_emoji_code", "")
		}
		for _, name := range names {
			if _, ok := out.emoji[name]; ok {
				continue
			}
			if out.emoji[name], err = find(name, stickers.CustomEmoji, "why_emoji_none", "why_emoji_sticker"); err != nil {
				return picked{}, nil, err
			}
		}
	}
	if sticker = strings.TrimSpace(sticker); sticker != "" {
		f, err := find(sticker, stickers.Sticker, "why_sticker_none", "why_sticker_emoji")
		if err != nil {
			return picked{}, nil, err
		}
		out.sticker = []events.File{f}
	}
	return out, whys, nil
}

// carried are the reasons for which something of the agent's library cannot be sent where a
// route leads.
func (w *wake) carried(to im.Route, all []rooms.Saying) (whys []string) {
	if to.Via == nil {
		return nil
	}
	for _, one := range all {
		for _, f := range slices.Concat(one.Files, one.Emoji) {
			if why := w.r.IM.Carries(to, f); why != "" {
				if text := w.voice.NotCarried(why, to, f.Sticker.Name); !slices.Contains(whys, text) {
					whys = append(whys, text)
				}
			}
		}
	}
	return whys
}

// unnamed is what a call of say is answered with that cannot be said for these reasons.
func (w *wake) unnamed(whys []string) (string, bool, error) {
	return w.voice.Stickers("say_unnamed", prompt.Stickers{Whys: whys}), false, nil
}

const (
	stickerFind    = "find"
	stickerLook    = "look"
	stickerCollect = "collect"

	// maxItems is how many of its library an agent is shown at once.
	maxItems = 30
)

func (w *wake) stickerTool() llm.Tool {
	return w.tool(toolSticker, param{"action", `"string","enum":["` + strings.Join([]string{stickerFind, stickerLook, stickerCollect}, `","`) + `"]`},
		param{"words", typeTextOrNull}, param{"name", typeTextOrNull}, param{"message", typeNumberOrNull}, param{"emoji_id", typeTextOrNull},
		param{"note", typeTextOrNull}, param{"emoji", typeTextOrNull})
}

// refused is why a call of sticker does nothing, by the name of the text that says so.
type refused string

func (r refused) Error() string { return string(r) }

// useStickers finds something in the agent's library, shows it, or puts something into it
// that came up in this conversation. It is the same in every kind of conversation, and goes
// no further than that one and the agent's own library. A picture may have to be fetched
// from a platform and read from the storage, so that comes first, without a transaction.
func (w *wake) useStickers(step int64, c llm.ToolCall) error {
	var args struct {
		Action  string          `json:"action"`
		Words   string          `json:"words"`
		Name    string          `json:"name"`
		Message json.RawMessage `json:"message"`
		EmojiID string          `json:"emoji_id"`
		Note    string          `json:"note"`
		Emoji   string          `json:"emoji"`
	}
	say := func(name string) error {
		return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return w.voice.Say(name), false, nil })
	}
	if json.Unmarshal(c.Args, &args) != nil {
		return say("bad_arguments")
	}
	// What it thought of before it was stopped has no effect.
	if err := w.stands(w.r.Pool); err != nil {
		return err
	}
	told := prompt.Stickers{Name: strings.TrimSpace(args.Name), ID: strings.TrimSpace(args.EmojiID)}
	var err error
	switch args.Action {
	case stickerFind:
		return w.answer(c, func(tx pgx.Tx, _ *timeline.Writer) (string, bool, error) { return w.findStickers(tx, args.Words) })
	case stickerLook, stickerCollect:
		var ok bool
		if told.Number, ok = numberOf(args.Message); !ok {
			return say("sticker_message_invalid")
		}
		if ids := events.EmojiIDs(told.ID); len(ids) == 1 {
			told.ID = ids[0] // the tag, and not only what is in it
		}
	default:
		return say("bad_arguments")
	}
	n := stickers.New{Name: told.Name, Note: strings.TrimSpace(args.Note)}
	if args.Action == stickerLook {
		err = w.lookedAt(&told)
	} else {
		n.Is.Emoji = args.Emoji
		err = w.collected(&told, &n)
	}
	no, isNo := errors.AsType[refused](err)
	if err != nil && !isNo {
		return err
	}
	return w.answer(c, func(tx pgx.Tx, _ *timeline.Writer) (string, bool, error) {
		if isNo {
			return w.voice.Stickers(string(no), told), false, nil
		}
		if args.Action == stickerLook {
			told.Item, err = stickers.Same(w.ctx, tx, w.agent.ID, told.One)
			if err != nil && !errors.Is(err, stickers.ErrNone) {
				return "", false, err
			}
			if told.One.Copy != "" {
				w.pictures = []events.File{told.One}
			}
			return w.voice.Stickers("sticker_shown", told), told.One.Copy != "", nil
		}
		library := stickers.Library{Clock: w.r.Clock}
		told.Item, err = library.Add(w.ctx, tx, w.agent.ID, n, step)
		name := "sticker_collected"
		switch {
		case errors.Is(err, stickers.ErrName):
			name = "sticker_taken"
			told.Item, err = stickers.Named(w.ctx, tx, w.agent.ID, n.Name)
		case errors.Is(err, stickers.ErrHas):
			name = "sticker_has"
			told.Item, err = stickers.Same(w.ctx, tx, w.agent.ID, told.One)
		case errors.Is(err, stickers.ErrFile):
			name, err = "sticker_storage", nil
		}
		if err != nil {
			return "", false, err
		}
		return w.voice.Stickers(name, told), name == "sticker_collected", nil
	})
}

func (w *wake) findStickers(tx pgx.Tx, words string) (string, bool, error) {
	all, err := stickers.All(w.ctx, tx, w.agent.ID)
	if err != nil {
		return "", false, err
	}
	if w.outside() {
		// Nor is it found by its note, which would tell what is in that.
		for i := range all {
			all[i].Note = ""
		}
	}
	looked := stickers.Words(words)
	found := stickers.Find(all, looked)
	told := prompt.Stickers{Total: len(all), Found: len(found), Searched: len(looked) > 0, More: max(0, len(found)-maxItems)}
	for _, f := range found[:min(len(found), maxItems)] {
		told.Items = append(told.Items, f.Item)
	}
	name := "sticker_found"
	switch {
	case len(all) == 0:
		name = "sticker_empty"
	case len(found) == 0:
		name = "sticker_unfound"
	}
	return w.voice.Stickers(name, told), true, nil
}

// lookedAt finds what the agent wants to look at: something in its library, or something
// that came up in this conversation. An error may be refused.
func (w *wake) lookedAt(told *prompt.Stickers) (err error) {
	switch {
	case told.Name != "" && (told.Number != 0 || told.ID != ""):
		return refused("sticker_which")
	case told.Name == "":
		told.One, err = w.cameUp(told.Number, told.ID)
		return err
	}
	i, err := stickers.Named(w.ctx, w.r.Pool, w.agent.ID, told.Name)
	if errors.Is(err, stickers.ErrNone) {
		return refused("sticker_none")
	}
	told.One = i.File
	return err
}

// collected finds what the agent wants to have in its library, and checks all of it. n has
// what the agent said for it. An error may be refused.
func (w *wake) collected(told *prompt.Stickers, n *stickers.New) (err error) {
	for bad, name := range map[error]refused{
		stickers.NameEmpty: "sticker_name_empty", stickers.NameLong: "sticker_name_long", stickers.NameMarks: "sticker_name_marks", stickers.NameLine: "sticker_name_line",
		stickers.ErrNote: "sticker_note_long",
	} {
		if errors.Is(stickers.CheckName(n.Name), bad) || errors.Is(stickers.CheckNote(n.Note), bad) {
			return name
		}
	}
	emoji := strings.TrimSpace(n.Is.Emoji)
	if emoji != "" && !oneEmoji(emoji) {
		return refused("sticker_emoji_invalid")
	}
	if told.One, err = w.cameUp(told.Number, told.ID); err != nil {
		return err
	}
	n.File, n.Is = told.One.ID, *told.One.Sticker
	if emoji != "" {
		n.Is.Emoji = emoji
	}
	if n.Is.Emoji == "" {
		return refused("sticker_emoji_missing")
	}
	// Whoever sent it, what it is goes by what is in the file.
	o, err := w.r.Files.Open(w.ctx, n.File)
	if err == nil {
		n.Is.Format, err = stickers.Check(o, true)
		_ = o.Close()
	}
	if wrong, ok := errors.AsType[*stickers.FileError](err); ok {
		told.Wrong = wrong.Why
		return refused("sticker_wrong")
	}
	if errors.Is(err, files.ErrNone) || errors.Is(err, files.ErrStorage) {
		return refused("sticker_storage")
	}
	return err
}

// cameUp is the sticker in a message of this conversation, or a custom emoji that came up in
// one, with its picture. Whatever the agent may not find in it is not there. An error may be
// refused.
func (w *wake) cameUp(message int64, emoji string) (events.File, error) {
	none := events.File{}
	if (message != 0) == (emoji != "") {
		return none, refused("sticker_which")
	}
	if emoji != "" && !events.IsEmojiID(emoji) {
		return none, refused("sticker_id_invalid")
	}
	q := dbq.New(w.r.Pool)
	var raw []byte
	var err error
	if emoji == "" {
		raw, err = q.MessageFor(w.ctx, dbq.MessageForParams{ID: message, ConversationID: w.agent.Conversation, AgentID: w.agent.ID})
	} else {
		raw, err = q.MessageWithEmoji(w.ctx, dbq.MessageWithEmojiParams{ConversationID: w.agent.Conversation, EmojiID: emoji, AgentID: w.agent.ID})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		if emoji == "" {
			return none, refused("sticker_message_unknown")
		}
		return none, refused("sticker_id_unknown")
	}
	var m events.Message
	if err == nil {
		err = json.Unmarshal(raw, &m)
	}
	if err != nil {
		return none, fmt.Errorf("the message of a sticker: %w", err)
	}
	if emoji != "" {
		if i := slices.IndexFunc(m.Emoji, func(f events.File) bool { return f.Sticker != nil && f.Sticker.EmojiID == emoji }); i >= 0 {
			return m.Emoji[i], nil
		}
		if m.Via == nil || w.r.IM == nil {
			return none, refused("sticker_id_unseen")
		}
		f, err := w.r.IM.CustomEmoji(w.ctx, w.agent.ID, m.Via.Platform, emoji)
		if errors.Is(err, im.ErrNoEmoji) {
			return none, refused("sticker_id_unseen")
		}
		return f, err
	}
	if i := slices.IndexFunc(m.Files, func(f events.File) bool { return f.Sticker != nil }); i >= 0 {
		return m.Files[i], nil
	}
	switch {
	case slices.ContainsFunc(m.Named, func(f events.NamedFile) bool { return f.Sticker }):
		return none, refused("sticker_message_unseen")
	case len(m.Emoji) > 0 || len(events.EmojiIDs(m.Text)) > 0:
		return none, refused("sticker_message_emoji")
	}
	return none, refused("sticker_message_none")
}

// oneEmoji reports whether a text may be a single emoji. Which there are is known to nobody
// for long: this only keeps out words, blanks and marks.
func oneEmoji(s string) bool {
	return utf8.RuneCountInString(s) <= 10 && strings.ContainsFunc(s, func(r rune) bool { return r >= 0x80 }) && !strings.ContainsFunc(s, func(r rune) bool {
		return r < 0x80 && !strings.ContainsRune("0123456789#*", r) || unicode.IsSpace(r) || unicode.IsLetter(r) || unicode.IsControl(r) || r == utf8.RuneError
	})
}
