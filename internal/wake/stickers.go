package wake

import (
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/memory"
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
		all = append(all, events.Stuck(l.Text, l.Files, l.Emoji, "")...)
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
