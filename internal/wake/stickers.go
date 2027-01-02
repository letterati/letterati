package wake

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/notation"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/stickers"
	"github.com/letterati/letterati/internal/timeline"
)

// heardAs is what the agent is told of an event besides what is in it; nil for nothing.
func (w *wake) heardAs(tx pgx.Tx, e events.Event) (any, error) {
	var text string
	var some, emoji []events.File
	var via *events.Via
	switch e.Kind {
	case events.KindMessage:
		var m events.Message
		if err := e.Decode(&m); err != nil {
			return nil, err
		}
		text, some, emoji, via = m.Text, m.Files, m.Emoji, m.Via
	case events.KindEdited:
		var m events.Edited
		if err := e.Decode(&m); err != nil {
			return nil, err
		}
		text, some, emoji, via = m.Text, m.Files, m.Emoji, m.Via
	case events.KindReaction:
		var r events.Reaction
		if err := e.Decode(&r); err != nil {
			return nil, err
		}
		text, emoji, via = strings.Join(r.Emoji, ""), r.Pictures, r.Via
	case events.KindIM:
		var n events.IM
		if err := e.Decode(&n); err != nil {
			return nil, err
		}
		text, via = n.Emoji, &n.Via
	default:
		return nil, nil
	}
	platform := ""
	if via != nil {
		platform = via.Platform
	}
	own, err := stickers.Own(w.ctx, tx, w.agent.ID, events.Stuck(text, some, emoji, platform))
	as := timeline.Heard{Own: own, Texts: w.texts[e.ID]}
	if err != nil || len(as.Own) == 0 && len(as.Texts) == 0 {
		return nil, err
	}
	return as, nil
}

// lines tells of what was said in a room, with the stickers and custom emoji that the agent
// has by the names it gave them.
func (w *wake) lines(tx pgx.Tx, r rooms.Result) (string, error) {
	var all []events.File
	for _, l := range r.Page.Lines {
		all = append(all, events.Stuck(l.Text+strings.Join(l.Emoji, ""), l.Files, l.Pictures, "")...)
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
func (w *wake) pick(tx pgx.Tx, all []saying, sticker string) (out picked, whys []string, err error) {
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
	for _, one := range all {
		names, ok := events.EmojiNames(one.text)
		if !ok {
			why("why_emoji_written", "")
		}
		if events.EmojiInCode(one.text) {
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
func (w *wake) unnamed(whys []string) string {
	return w.voice.Stickers("say_unnamed", prompt.Stickers{Whys: whys})
}

// reacting is the emoji that the agent wants to put on a message as it is to be written, with
// its picture when it is a custom one: one in its library, by the name it has there, or one
// that is on the message already, by its id too. no is what the agent is told when it is none
// of these.
func (w *wake) reacting(tx pgx.Tx, written string, on []events.Standing) (emoji string, picture []events.File, no string, err error) {
	if e, ok := events.OneEmoji(written); ok {
		return e, nil, "", nil
	}
	if name, ok := events.NamedEmoji(written); ok {
		i, err := stickers.Named(w.ctx, tx, w.agent.ID, name)
		switch {
		case errors.Is(err, stickers.ErrNone):
			return "", nil, w.voice.Stickers("react_custom_none", prompt.Stickers{Name: name}), nil
		case err != nil:
			return "", nil, "", err
		case i.Kind != stickers.CustomEmoji:
			return "", nil, w.voice.Stickers("react_sticker", prompt.Stickers{Name: name}), nil
		}
		return events.EmojiTag(i.File.Sticker.EmojiID, i.File.Sticker.Emoji), []events.File{i.File}, "", nil
	}
	id, _, ok := events.CustomEmoji(written)
	if !ok {
		return "", nil, w.voice.Say("react_no_emoji"), nil
	}
	for _, one := range on {
		for _, e := range one.Emoji {
			if is, _, ok := events.CustomEmoji(e); ok && is == id {
				return e, events.PicturesOf([]string{e}, one.Pictures), "", nil
			}
		}
	}
	return "", nil, w.voice.Say("react_custom_unknown"), nil
}

// maxItems is how many of its library an agent is shown at once.
const maxItems = 30

// sentTools are those for what an agent reads, sees and collects of what was sent. They are
// the same in every kind of conversation.
func (w *wake) sentTools() []llm.Tool {
	return []llm.Tool{
		w.tool(toolReadAttachment, param{"file", typeText}, param{"start_line", typeNumberOrNull}, param{"lines", typeNumberOrNull}),
		w.tool(toolViewPicture, param{"id", typeText}),
		w.tool(toolFindStickers, param{"words", typeTextOrNull}),
		w.tool(toolCollectSticker, param{"id", typeText}, param{"name", typeText}, param{"note", typeTextOrNull}, param{"emoji", typeTextOrNull}),
	}
}

// ofPictures reports whether a call is one of these, and can be read.
func (w *wake) ofPictures(c llm.ToolCall) bool {
	return slices.Contains([]string{toolViewPicture, toolFindStickers, toolCollectSticker}, c.Name) && w.offered(c.Name) && c.Raw == ""
}

// refused is why a call of these tools does nothing, by the name of the text that says so.
type refused string

func (r refused) Error() string { return string(r) }

// usePictures shows the agent a picture, finds something in its library, or puts something
// into it. A picture may have to be fetched from a platform and read from the storage, so
// that comes first, without a transaction.
func (w *wake) usePictures(step int64, c llm.ToolCall) error {
	var args struct {
		ID    string `json:"id"`
		Words string `json:"words"`
		Name  string `json:"name"`
		Note  string `json:"note"`
		Emoji string `json:"emoji"`
	}
	if json.Unmarshal(c.Args, &args) != nil {
		return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return w.voice.Say("bad_arguments"), false, nil })
	}
	// What it thought of before it was stopped has no effect.
	if err := w.stands(w.r.Pool); err != nil {
		return err
	}
	if c.Name == toolFindStickers {
		return w.answer(c, func(tx pgx.Tx, _ *timeline.Writer) (string, bool, error) { return w.findStickers(tx, args.Words) })
	}
	told := prompt.Stickers{Name: strings.TrimSpace(args.Name)}
	n := stickers.New{Name: told.Name, Note: strings.TrimSpace(args.Note)}
	var err error
	if c.Name == toolViewPicture {
		err = w.meant(&told, args.ID)
	} else {
		n.Is.Emoji = args.Emoji
		err = w.collected(&told, &n, args.ID)
	}
	no, isNo := errors.AsType[refused](err)
	if err != nil && !isNo {
		return err
	}
	return w.answer(c, func(tx pgx.Tx, _ *timeline.Writer) (string, bool, error) {
		switch {
		case no == "file_unknown":
			return w.voice.File(string(no), told.One), false, nil
		case isNo:
			return w.voice.Stickers(string(no), told), false, nil
		case c.Name == toolViewPicture:
			return w.viewed(tx, told)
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

// viewed shows the agent the picture that it asked for.
func (w *wake) viewed(tx pgx.Tx, told prompt.Stickers) (string, bool, error) {
	f := told.One
	if f.Copy != "" {
		w.pictures = []events.File{f}
	}
	if f.Sticker != nil {
		var err error
		if told.Item, err = stickers.Same(w.ctx, tx, w.agent.ID, f); err != nil && !errors.Is(err, stickers.ErrNone) {
			return "", false, err
		}
		return w.voice.Stickers("sticker_shown", told), f.Copy != "", nil
	}
	if f.Copy == "" {
		return w.voice.File("picture_none", f), false, nil
	}
	return w.voice.File("picture_shown", f), true, nil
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
	most := maxItems
	if w.in != nil {
		most = len(all)
	}
	looked := stickers.Words(words)
	found := stickers.Find(all, looked)
	told := prompt.Stickers{Total: len(all), Found: len(found), Searched: len(looked) > 0, More: max(0, len(found)-most)}
	for _, f := range found[:min(len(found), most)] {
		told.Items = append(told.Items, f.Item)
	}
	if w.in != nil && !w.outside() {
		used, err := stickers.Used(w.ctx, tx, w.agent.ID)
		if err != nil {
			return "", false, err
		}
		told.Uses = make(map[uuid.UUID]prompt.StickerUse, len(used))
		for id, u := range used {
			told.Uses[id] = prompt.StickerUse{Times: u.Times, Last: w.voice.Time(u.At, w.zone)}
		}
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

// refusedName is what is wrong with a name or a note that something in the library is to have,
// if that is what an error says.
func refusedName(err error) (refused, bool) {
	for _, one := range []struct {
		is  error
		say refused
	}{
		{stickers.NameEmpty, "sticker_name_empty"}, {stickers.NameLong, "sticker_name_long"}, {stickers.NameMarks, "sticker_name_marks"}, {stickers.NameLine, "sticker_name_line"},
		{stickers.ErrNote, "sticker_note_long"},
	} {
		if errors.Is(err, one.is) {
			return one.say, true
		}
	}
	return "", false
}

// collected finds what the agent wants to have in its library, and checks all of it. n has
// what the agent said for it. An error may be refused.
func (w *wake) collected(told *prompt.Stickers, n *stickers.New, id string) (err error) {
	if no, is := refusedName(errors.Join(stickers.CheckName(n.Name), stickers.CheckNote(n.Note))); is {
		return no
	}
	emoji := strings.TrimSpace(n.Is.Emoji)
	if emoji != "" {
		var ok bool
		if emoji, ok = events.OneEmoji(emoji); !ok {
			return refused("sticker_emoji_invalid")
		}
	}
	if err = w.meant(told, id); err != nil {
		return err
	}
	if told.One.Sticker == nil {
		return refused("sticker_not_one")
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

// meant finds the picture that an id names, as told.One: a file, a custom emoji that came up
// in this conversation, or, by its name, one of the library. Whatever the agent may not find
// is not there. An error may be refused.
func (w *wake) meant(told *prompt.Stickers, id string) (err error) {
	id = strings.TrimSpace(id)
	if name, ok := events.NamedEmoji(id); ok {
		i, err := stickers.Named(w.ctx, w.r.Pool, w.agent.ID, name)
		if errors.Is(err, stickers.ErrNone) {
			told.Name = name
			return refused("sticker_none")
		}
		told.One = i.File
		return err
	}
	tag := events.EmojiIDs(id)
	if len(tag) == 1 {
		id = tag[0] // not only what is in it
	}
	number, isFile := notation.ReadFile(id)
	if len(tag) != 1 && notation.IsID(id) {
		if !isFile {
			return refused("picture_id_invalid")
		}
		told.One, err = w.fileSeen(number)
		return err
	}
	if !events.IsEmojiID(id) {
		return refused("picture_id_invalid")
	}
	told.ID = id
	told.One, err = w.emojiCameUp(dbq.New(w.r.Pool), id)
	if isFile && len(tag) != 1 && errors.Is(err, refused("sticker_id_unknown")) {
		told.One, err = w.fileSeen(number) // a file as it was written before
	}
	return err
}

// fileSeen is a file by its number, with what a message says of the sticker that it may be:
// one of the agent's library, or one that was said where the agent is, which outside is this
// conversation alone.
func (w *wake) fileSeen(number int64) (events.File, error) {
	all, err := stickers.All(w.ctx, w.r.Pool, w.agent.ID)
	if err != nil {
		return events.File{}, err
	}
	if i := slices.IndexFunc(all, func(i stickers.Item) bool { return i.File.Number == number }); i >= 0 {
		return all[i].File, nil
	}
	var only *uuid.UUID
	if w.outside() {
		only = &w.agent.Conversation
	}
	raw, err := dbq.New(w.r.Pool).StickerSent(w.ctx, dbq.StickerSentParams{Number: number, AgentID: w.agent.ID, ConversationID: only})
	if err == nil {
		var f events.File
		if err := json.Unmarshal(raw, &f); err != nil {
			return f, fmt.Errorf("a sticker in a message: %w", err)
		}
		return f, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return events.File{}, fmt.Errorf("look for a sticker: %w", err)
	}
	var f events.File
	if only != nil {
		f, err = w.r.Files.In(w.ctx, w.r.Pool, *only, w.agent.ID, number)
	} else {
		f, err = w.r.Files.For(w.ctx, w.r.Pool, w.agent.ID, number)
	}
	if errors.Is(err, files.ErrNone) {
		return f, refused("file_unknown")
	}
	return f, err
}

// emojiCameUp is a custom emoji that came up in a message of this conversation, or in what was
// put on one.
func (w *wake) emojiCameUp(q *dbq.Queries, id string) (events.File, error) {
	found, err := q.MessageWithEmoji(w.ctx, dbq.MessageWithEmojiParams{ConversationID: w.agent.Conversation, EmojiID: id, AgentID: w.agent.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return events.File{}, refused("sticker_id_unknown")
	}
	var pictures []events.File
	if err == nil {
		err = json.Unmarshal(found.Pictures, &pictures)
	}
	if err != nil {
		return events.File{}, fmt.Errorf("where a custom emoji came up: %w", err)
	}
	if of := events.PicturesOf([]string{events.EmojiTag(id, "")}, pictures); len(of) > 0 {
		return of[0], nil
	}
	if found.Platform == "" || w.r.IM == nil {
		return events.File{}, refused("sticker_id_unseen")
	}
	f, err := w.r.IM.CustomEmoji(w.ctx, w.agent.ID, found.Platform, id)
	if errors.Is(err, im.ErrNoEmoji) {
		return events.File{}, refused("sticker_id_unseen")
	}
	return f, err
}
