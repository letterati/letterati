package im

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
)

const (
	// maxPictures is how many custom emoji are fetched for one message, atOnce how many of
	// them at a time, and picturesFor how long the message waits for that. One that was not
	// fetched is still there by its id, and is fetched with the next message that has it.
	maxPictures = 30
	atOnce      = 6
	picturesFor = 20 * time.Second
)

// ErrNoEmoji means that a platform has no such custom emoji, or that nobody can ask it now.
var ErrNoEmoji = errors.New("the custom emoji cannot be fetched")

// source is where an account is asked for what it was sent.
type source struct {
	adapter Adapter
	c       Connection
	r       dbq.ImAccount
}

// pictures are those of the custom emoji in a text. What cannot be had is left out: the
// message has the emoji it stands for in any case.
func (s *Service) pictures(ctx context.Context, log *slog.Logger, from source, text string) []events.File {
	ids := events.EmojiIDs(text)
	if len(ids) == 0 {
		return nil
	}
	ctx, stop := context.WithTimeout(ctx, picturesFor)
	defer stop()
	there, err := s.known(ctx, from.r.Platform, ids)
	if err == nil {
		missing := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { _, ok := there[id]; return ok })
		if missing = missing[:min(len(missing), maxPictures)]; len(missing) > 0 {
			if err = s.fetchEmoji(ctx, from, missing); err == nil {
				there, err = s.known(ctx, from.r.Platform, ids)
			} else if more, again := s.known(context.WithoutCancel(ctx), from.r.Platform, ids); again == nil {
				there = more // some of them
			}
		}
	}
	if err != nil {
		log.Warn("not all custom emoji of a message could be fetched", "err", err)
	}
	var out []events.File
	for _, id := range ids {
		if f, ok := there[id]; ok {
			out = append(out, f)
		}
	}
	return out
}

// known are the custom emoji that were fetched before, by their ids.
func (s *Service) known(ctx context.Context, platform string, ids []string) (map[string]events.File, error) {
	rows, err := dbq.New(s.Pool).CustomEmoji(ctx, dbq.CustomEmojiParams{Platform: platform, Ids: ids})
	if err != nil {
		return nil, fmt.Errorf("read custom emoji: %w", err)
	}
	out := make(map[string]events.File, len(rows))
	for _, r := range rows {
		f := events.FileOf(r.File)
		if err := json.Unmarshal(r.IsOf, &f.Sticker); err != nil {
			return nil, fmt.Errorf("read custom emoji %s: %w", r.EmojiID, err)
		}
		out[r.EmojiID] = f
	}
	return out, nil
}

// fetchEmoji fetches custom emoji and keeps them for all agents.
func (s *Service) fetchEmoji(ctx context.Context, from source, ids []string) error {
	all, err := from.adapter.CustomEmoji(ctx, from.c, ids)
	if err != nil {
		return err
	}
	var some sync.WaitGroup
	free, failed := make(chan struct{}, atOnce), make([]error, len(all))
	for i, one := range all {
		free <- struct{}{}
		some.Go(func() {
			defer func() { <-free }()
			failed[i] = s.keepEmoji(ctx, from.r.Platform, one)
		})
	}
	some.Wait()
	return errors.Join(failed...)
}

func (s *Service) keepEmoji(ctx context.Context, platform string, one Attachment) error {
	f, _, err := s.try(ctx, one)
	if err != nil {
		return err
	}
	is, err := json.Marshal(one.Sticker)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Another account may have fetched it meanwhile. Then this file is cleared away.
		n, err := q.KeepCustomEmoji(ctx, dbq.KeepCustomEmojiParams{Platform: platform, EmojiID: one.Sticker.EmojiID, FileID: f.ID, IsOf: is})
		if err != nil || n == 0 {
			return err
		}
		_, err = q.KeepFiles(ctx, dbq.KeepFilesParams{Ids: []uuid.UUID{f.ID}})
		return err
	})
}

// CustomEmoji is a custom emoji of a platform with its picture, which is fetched when that
// was not done before, through whichever account of the agent is there. The error is
// ErrNoEmoji when it cannot be had. It is not to be called in a transaction.
func (s *Service) CustomEmoji(ctx context.Context, agent uuid.UUID, platform, id string) (events.File, error) {
	ctx, stop := context.WithTimeout(ctx, picturesFor)
	defer stop()
	there, err := s.known(ctx, platform, []string{id})
	if err != nil {
		return events.File{}, err
	}
	if f, ok := there[id]; ok {
		return f, nil
	}
	r, err := s.find(ctx, dbq.New(s.Pool), agent, platform)
	adapter := s.Adapters[platform]
	if errors.Is(err, ErrNone) || adapter == nil {
		return events.File{}, ErrNoEmoji
	}
	if err != nil {
		return events.File{}, err
	}
	c := Connection{Account: r.Account}
	if c.Credential, err = s.Vault.Open(sealedAs(r.Platform, r.Account), r.Credential); err != nil {
		return events.File{}, ErrNoEmoji
	}
	if err := s.fetchEmoji(ctx, source{adapter, c, r}, []string{id}); err != nil {
		return events.File{}, fmt.Errorf("%w: %w", ErrNoEmoji, err)
	}
	if there, err = s.known(ctx, platform, []string{id}); err != nil {
		return events.File{}, err
	}
	f, ok := there[id]
	if !ok {
		return events.File{}, ErrNoEmoji
	}
	return f, nil
}

// add takes in a file of a message, or says what to tell the user when it does not get here.
// A sticker that does not is named, and nobody has to send it again: some platforms give
// out none.
func (s *Service) add(ctx context.Context, log *slog.Logger, from source, m *taken, f Attachment) (instead string, err error) {
	id, instead, err := s.fetchOne(ctx, log, f)
	switch {
	case err != nil:
		return "", err
	case instead != "" && f.Sticker != nil:
		m.named = append(m.named, events.NamedFile{Sticker: true, Emoji: f.Sticker.Emoji})
		return "", nil
	case instead != "":
		return instead, nil
	}
	if m.files = append(m.files, id); f.Sticker == nil {
		return "", nil
	}
	if m.stickers == nil {
		m.stickers = map[uuid.UUID]events.Sticker{}
	}
	m.stickers[id] = *f.Sticker
	if f.Sent == "" {
		return "", nil
	}
	return "", dbq.New(s.Pool).KnowStickerFile(ctx, dbq.KnowStickerFileParams{AccountID: from.r.ID, FileID: id, PlatformID: f.Sent})
}

// fileOf is a file that is sent, as its message has it, with that message: what it is as a
// sticker or a voice message is known nowhere else.
func fileOf(ctx context.Context, q *dbq.Queries, o dbq.ImOutgoing) (events.File, events.Message, error) {
	m, err := messageOf(ctx, q, o)
	if err != nil || o.FileID == nil {
		return events.File{}, m, err
	}
	for _, f := range m.Files {
		if f.ID == *o.FileID {
			return f, m, nil
		}
	}
	return events.File{}, m, nil
}

// messageOf is the message of which something is sent.
func messageOf(ctx context.Context, q *dbq.Queries, o dbq.ImOutgoing) (m events.Message, err error) {
	if o.EventID == nil {
		return m, nil
	}
	raw, err := q.PayloadOf(ctx, *o.EventID)
	if err == nil {
		err = json.Unmarshal(raw, &m)
	}
	if err != nil {
		return m, fmt.Errorf("read message %d: %w", *o.EventID, err)
	}
	return m, nil
}

// wentAstray tells an agent what of something that it said arrived, but not as it meant it.
// That stays: whoever has read it would read it twice.
func (s *Service) wentAstray(ctx context.Context, tx pgx.Tx, q *dbq.Queries, r dbq.ImAccount, o dbq.ImOutgoing, a Astray) error {
	if !a.Sticker && len(a.Emoji) == 0 {
		return nil
	}
	m, err := messageOf(ctx, q, o)
	if err != nil {
		return err
	}
	about := events.IM{What: events.IMAstray, Via: s.via(r)}
	for _, f := range slices.Concat(m.Files, m.Emoji) {
		switch {
		case f.Sticker == nil:
		case a.Sticker && o.FileID != nil && f.ID == *o.FileID:
			about.Sticker = f.Sticker.Name
		case slices.Contains(a.Emoji, f.Sticker.EmojiID):
			about.Astray = append(about.Astray, f.Sticker.Name)
		}
	}
	key := "im:" + events.IMAstray + ":" + o.Key
	if o.PeerID != nil {
		return s.notThere(ctx, tx, q, *o.EventID, key, about)
	}
	return rooms.About(ctx, tx, r.AgentID, key, about, s.Clock.Now())
}

// Why something of an agent's library cannot be sent on a platform.
const (
	// NoSticker means that an account can send no stickers there, or none of this format,
	// NoEmoji that it can send no custom emoji, OtherEmoji that this one is of another
	// platform, and BareEmoji that nobody knows which emoji it stands for, without which
	// there is nothing to send.
	NoSticker  = "sticker"
	NoEmoji    = "emoji"
	OtherEmoji = "other"
	BareEmoji  = "bare"
)

// Carries says why a sticker or a custom emoji cannot be sent where a route leads: one of
// the constants above, or empty when it can. On the web all of them can.
func (s *Service) Carries(to Route, f events.File) string {
	if to.Via == nil || f.Sticker == nil {
		return ""
	}
	limits := s.Adapters[to.Via.Platform].Limits()
	switch is := f.Sticker; {
	case is.EmojiID == "" && !limits.Stickers(is.Format):
		return NoSticker
	case is.EmojiID == "":
		return ""
	case !limits.Emoji:
		return NoEmoji
	case is.Platform != to.Via.Platform:
		return OtherEmoji
	case is.Emoji == "":
		return BareEmoji
	}
	return ""
}
