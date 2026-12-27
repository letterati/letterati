package events

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/db/dbq"
)

// emojiList is every emoji of Unicode 18.0 as it is to be written, one a line: those that
// https://www.unicode.org/Public/18.0.0/emoji/emoji-test.txt calls fully-qualified.
//
//go:embed emoji.txt
var emojiList string

var allEmoji = func() map[string]string {
	all := map[string]string{}
	for e := range strings.Lines(emojiList) {
		e = strings.TrimSpace(e)
		all[BareEmoji(e)] = e
	}
	return all
}()

// BareEmoji is an emoji without U+FE0F, which asks for it in colour. The same emoji is
// written with it in one place and without it in another, so they are compared like this. Of
// a custom emoji only the id tells which it is.
func BareEmoji(e string) string {
	if id, _, ok := CustomEmoji(e); ok {
		return EmojiTag(id, "")
	}
	return strings.ReplaceAll(e, "\ufe0f", "")
}

// OneEmoji is an emoji as it is to be written. It reports false when something is not one
// emoji of Unicode's and nothing else.
func OneEmoji(e string) (string, bool) {
	written, ok := allEmoji[BareEmoji(strings.TrimSpace(e))]
	return written, ok
}

// HasEmoji reports whether an emoji is among others, however each is written.
func HasEmoji(all []string, e string) bool {
	return slices.ContainsFunc(all, func(o string) bool { return BareEmoji(o) == BareEmoji(e) })
}

// WithoutEmoji are the others.
func WithoutEmoji(all []string, e string) []string {
	return slices.DeleteFunc(slices.Clone(all), func(o string) bool { return BareEmoji(o) == BareEmoji(e) })
}

// SameEmoji reports whether two reactions are the same but for their order.
func SameEmoji(a, b []string) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(e string) bool { return !HasEmoji(b, e) })
}

// PicturesOf are the pictures of the custom emoji among some, out of others.
func PicturesOf(emoji []string, pictures []File) []File {
	var out []File
	for _, e := range emoji {
		id, _, _ := CustomEmoji(e)
		if i := slices.IndexFunc(pictures, func(f File) bool { return id != "" && f.Sticker != nil && f.Sticker.EmojiID == id }); i >= 0 {
			out = append(out, pictures[i])
		}
	}
	return out
}

// Standing is what somebody has on a message now.
type Standing struct {
	// Author is the person, and ByUser says that it is the user.
	Author uuid.UUID
	ByUser bool
	// Emoji and Pictures are as in Reaction, and Elsewhere says that it was put there on a
	// platform.
	Emoji     []string
	Pictures  []File
	Elsewhere bool
}

// Reactions are those on some messages now, by the events of these. Whoever put something
// there first comes first.
func Reactions(ctx context.Context, db dbq.DBTX, messages ...int64) (map[int64][]Standing, error) {
	out := map[int64][]Standing{}
	if len(messages) == 0 {
		return out, nil
	}
	rows, err := dbq.New(db).ReactionsOn(ctx, messages)
	if err != nil {
		return nil, fmt.Errorf("the reactions on messages: %w", err)
	}
	for _, r := range rows {
		one := Standing{Author: r.Author, ByUser: r.ByUser, Elsewhere: r.Elsewhere}
		if err := errors.Join(json.Unmarshal(r.Emoji, &one.Emoji), json.Unmarshal(r.Pictures, &one.Pictures)); err != nil {
			return nil, fmt.Errorf("event %d: %w", r.ID, err)
		}
		out[r.Message] = append(out[r.Message], one)
	}
	return out, nil
}
