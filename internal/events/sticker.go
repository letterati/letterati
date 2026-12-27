package events

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Custom emoji within words. An agent writes one by the name it has in its library, and a
// platform by its id, with the emoji that it stands for. Whatever people write themselves
// is broken up where it looks like one of the two, so that only what a platform says is a
// custom emoji ever is one.
var (
	emojiByName = regexp.MustCompile(`<emoji>([^<>]*)</emoji>`)
	emojiByID   = regexp.MustCompile(`<emoji id="([0-9A-Za-z_-]{1,64})">([^<>]*)</emoji>`)
	ticks       = regexp.MustCompile("`+")
	emojiID     = regexp.MustCompile(`^[0-9A-Za-z_-]{1,64}$`)
)

// IsEmojiID reports whether something can be the id of a custom emoji.
func IsEmojiID(id string) bool { return emojiID.MatchString(id) }

// EmojiTag is a custom emoji as it stands in a text, by its id and the emoji it stands for.
func EmojiTag(id, emoji string) string {
	emoji = strings.Map(func(r rune) rune {
		if strings.ContainsRune("<>\n", r) {
			return -1
		}
		return r
	}, emoji)
	return fmt.Sprintf(`<emoji id="%s">%s</emoji>`, id, emoji)
}

// CustomEmoji is the id of a custom emoji and the emoji that it stands for, when a text is one
// and nothing else.
func CustomEmoji(text string) (id, emoji string, ok bool) {
	text = strings.TrimSpace(text)
	m := emojiByID.FindStringSubmatch(text)
	if m == nil || m[0] != text {
		return "", "", false
	}
	return m[1], m[2], true
}

// NamedEmoji is the name of a custom emoji, when an agent has written one and nothing else.
func NamedEmoji(text string) (name string, ok bool) {
	text = strings.TrimSpace(text)
	m := emojiByName.FindStringSubmatch(text)
	if m == nil || m[0] != text {
		return "", false
	}
	return strings.TrimSpace(m[1]), true
}

// Untagged breaks up what somebody wrote that looks like a custom emoji. It is still to be
// read, and is none any more.
func Untagged(text string) string {
	apart := func(tag string) string { return "< " + tag[1:] }
	return emojiByID.ReplaceAllStringFunc(emojiByName.ReplaceAllStringFunc(text, apart), apart)
}

// EmojiIDs are those of the custom emoji in a text, each once and in their order.
func EmojiIDs(text string) []string { return each(emojiByID, text) }

// EmojiNames are the names of the custom emoji that an agent has written in a text, each
// once and in their order. ok is false when something in it is meant as one and is none.
func EmojiNames(text string) (names []string, ok bool) {
	rest := emojiByName.ReplaceAllString(text, "")
	return each(emojiByName, text), !strings.Contains(rest, "<emoji") && !strings.Contains(rest, "</emoji>")
}

// EmojiInCode reports whether an agent has written a custom emoji in a block of code or
// between backticks, where every character is shown as it is written.
func EmojiInCode(text string) bool {
	if !emojiByName.MatchString(text) {
		return false
	}
	fence := ""
	var prose []string
	for l := range strings.SplitSeq(text, "\n") {
		mark := strings.TrimSpace(l)
		n := len(mark) - len(strings.TrimLeft(mark, "`"))
		if n == 0 {
			n = len(mark) - len(strings.TrimLeft(mark, "~"))
		}
		switch {
		case fence != "":
			if strings.HasPrefix(mark, fence) && strings.Trim(mark, fence[:1]) == "" {
				fence = ""
			} else if emojiByName.MatchString(l) {
				return true
			}
		case n >= 3 && !strings.Contains(mark[n:], "`"):
			fence = mark[:n]
			prose = append(prose, "") // which no backticks reach across
		default:
			prose = append(prose, l)
		}
	}
	return slices.ContainsFunc(strings.Split(strings.Join(prose, "\n"), "\n\n"), inTicks)
}

// inTicks reports whether a custom emoji stands between backticks in a paragraph: between
// some and as many again.
func inTicks(paragraph string) bool {
	runs := ticks.FindAllStringIndex(paragraph, -1)
	for i := 0; i < len(runs); i++ {
		for j := i + 1; j < len(runs); j++ {
			if runs[i][1]-runs[i][0] != runs[j][1]-runs[j][0] {
				continue
			}
			if emojiByName.MatchString(paragraph[runs[i][1]:runs[j][0]]) {
				return true
			}
			i = j
			break
		}
	}
	return false
}

func each(tag *regexp.Regexp, text string) []string {
	var out []string
	for _, m := range tag.FindAllStringSubmatch(text, -1) {
		if one := strings.TrimSpace(m[1]); !slices.Contains(out, one) {
			out = append(out, one)
		}
	}
	return out
}

// EmojiByID writes the custom emoji of a text by their ids that an agent wrote by names.
// pictures are those of the text (Message.Emoji).
func EmojiByID(text string, pictures []File) string {
	return emojiByName.ReplaceAllStringFunc(text, func(tag string) string {
		if s := called(pictures, tag); s != nil {
			return EmojiTag(s.EmojiID, s.Emoji)
		}
		return tag
	})
}

func called(pictures []File, tag string) *Sticker {
	name := strings.TrimSpace(emojiByName.FindStringSubmatch(tag)[1])
	for _, f := range pictures {
		if f.Sticker != nil && f.Sticker.EmojiID != "" && f.Sticker.Name == name {
			return f.Sticker
		}
	}
	return nil
}

// EmojiByName writes the custom emoji of a text as an agent does, for those of which names
// has what the agent calls them, by their ids.
func EmojiByName(text string, names map[string]string) string {
	if len(names) == 0 {
		return text
	}
	return emojiByID.ReplaceAllStringFunc(text, func(tag string) string {
		if name := names[emojiByID.FindStringSubmatch(tag)[1]]; name != "" {
			return "<emoji>" + name + "</emoji>"
		}
		return tag
	})
}

// WithoutTags is a text with nothing but the emoji that its custom emoji stand for, for
// whoever has no use for more. pictures are those of the text.
func WithoutTags(text string, pictures []File) string {
	return EachEmoji(EmojiByID(text, pictures), func(_, emoji string) string { return emoji })
}

// EachEmoji replaces every custom emoji that stands in a text by its id.
func EachEmoji(text string, with func(id, emoji string) string) string {
	return emojiByID.ReplaceAllStringFunc(text, func(tag string) string {
		m := emojiByID.FindStringSubmatch(tag)
		return with(m[1], m[2])
	})
}

// WithinEmoji is where the custom emoji begins that a place in a text is within, or else -1:
// whatever divides the text must not do so within one.
func WithinEmoji(text string, at int) int {
	for _, tag := range slices.Concat(emojiByID.FindAllStringIndex(text, -1), emojiByName.FindAllStringIndex(text, -1)) {
		if tag[0] < at && at < tag[1] {
			return tag[0]
		}
	}
	return -1
}

// Stuck are the stickers among the files of a message and the custom emoji in its text, each
// once. One without a picture is there as well, as one of the platform.
func Stuck(text string, files, emoji []File, platform string) []File {
	var out []File
	seen := map[string]bool{}
	add := func(f File) {
		if key := f.Key(); f.Sticker != nil && !seen[key] {
			seen[key], out = true, append(out, f)
		}
	}
	for _, f := range slices.Concat(files, emoji) {
		add(f)
	}
	for _, id := range EmojiIDs(text) {
		add(File{Sticker: &Sticker{Platform: platform, EmojiID: id}})
	}
	return out
}

// Key is what a sticker or a custom emoji is known by among those of some messages: the
// second by its id, since not each has a picture.
func (f File) Key() string {
	if f.Sticker != nil && f.Sticker.EmojiID != "" {
		return f.Sticker.EmojiID
	}
	return f.ID.String()
}
