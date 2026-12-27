package lark

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
)

// message is one that somebody wrote, as an event or the chat's history has it.
type message struct {
	ID string `json:"message_id"`
	// Parent is the message that it is a reply to; empty when it is none.
	Parent string `json:"parent_id"`
	// Thread is the topic it is in, and Root what that began with, or else a row of
	// replies; empty for what began it.
	Thread   string    `json:"thread_id"`
	Root     string    `json:"root_id"`
	Created  string    `json:"create_time"`
	Type     string    `json:"msg_type"`
	Content  string    `json:"-"`
	Mentions []mention `json:"mentions"`

	// From and Union are who wrote it in a group, as ids has it, and Bot says that it was
	// an app; the history names that by its app_id.
	From  string `json:"-"`
	Union string `json:"-"`
	Bot   bool   `json:"-"`
}

// created is when it was written, in milliseconds.
func (m message) created() int64 {
	at, _ := strconv.ParseInt(m.Created, 10, 64)
	return at
}

// everybody is the placeholder for all who are in a group. An event has it without a
// mention that tells what it stands for.
const (
	everybody     = "@_all"
	everybodyName = "all"
)

// toAll says whether a message names all who are in the group.
func (m message) toAll() bool {
	return (m.Type == "text" || m.Type == "post") && strings.Contains(m.Content, everybody)
}

// mention is somebody who is named in a message, where a placeholder stands.
type mention struct {
	Key  string `json:"key"`
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is of what kind the id is, in the history, and Type is user or bot, in an event.
	Kind string `json:"id_type"`
	Type string `json:"-"`
}

// add makes a file of a message one to fetch. kind is image, file or sticker.
type add func(kind, key, name string)

// read returns what a message says, and has its files added. It reports false for
// what tells of something that happened in the chat.
func (m message) read(add add) (im.Incoming, bool) {
	if m.Type == "system" {
		return im.Incoming{}, false
	}
	var c struct {
		Text  string `json:"text"`
		Image string `json:"image_key"`
		File  string `json:"file_key"`
		Name  string `json:"file_name"`
	}
	text, files, whole := "", false, m.Type == "post" || json.Unmarshal([]byte(m.Content), &c) == nil
	with := func(kind, key, name string) {
		if key != "" {
			files = true
			add(kind, key, name)
		}
	}
	switch m.Type {
	case "text":
		text = m.names().Replace(c.Text)
	case "image":
		with("image", c.Image, "")
	case "file", "audio", "media":
		with("file", c.File, c.Name)
	case "sticker":
		with(m.Type, c.File, "")
	case "post":
		text, whole = m.post(with)
	}
	if text = strings.TrimSpace(text); !whole || text == "" && !files {
		return im.Incoming{Other: true}, true
	}
	return im.Incoming{Text: events.Untagged(text)}, true
}

// names puts back who is named: a text has "@_user_1" there, and Markdown a tag.
func (m message) names() *strings.Replacer {
	all := slices.Clone(m.Mentions)
	// One placeholder may begin as another.
	slices.SortFunc(all, func(a, b mention) int { return cmp.Compare(len(b.Key), len(a.Key)) })
	var pairs []string
	for _, w := range all {
		if w.Key != "" && w.Name != "" {
			pairs = append(pairs, w.Key, "@"+w.Name)
		}
	}
	pairs = append(pairs, everybody, "@"+everybodyName) // of two that are the same, the first counts
	return strings.NewReplacer(pairs...)
}

// node is a piece of a post. A post is what Lark makes of anything with some
// formatting in it, or pasted in several paragraphs.
type node struct {
	Tag      string   `json:"tag"`
	Text     string   `json:"text"`
	Style    []string `json:"style"`
	Href     string   `json:"href"`
	User     string   `json:"user_id"`
	UserName string   `json:"user_name"`
	Emoji    string   `json:"emoji_type"`
	Language string   `json:"language"`
	Image    string   `json:"image_key"`
	File     string   `json:"file_key"`
}

var (
	// called is somebody named in Markdown, by placeholder or id.
	called = regexp.MustCompile(`<at user_id="([^"]*)">([^<]*)</at>`)
	// picture is one in Markdown, by what Lark calls it. One with an address is only
	// what somebody wrote.
	picture = regexp.MustCompile(`!\[[^\]]*\]\(([^)\s:]+)\)`)
	// gap is what is left where a picture stood between two paragraphs.
	gap = regexp.MustCompile(`\n{3,}`)
)

// post is a post as Markdown, without the pictures and videos in it, which are
// added. It reports false when there is anything else in it.
func (m message) post(add add) (string, bool) {
	var c struct {
		Title   string   `json:"title"`
		Content [][]node `json:"content"`
		// Whole is the same, and has what was written in Markdown as it is.
		Whole [][]node `json:"content_v2"`
	}
	if json.Unmarshal([]byte(m.Content), &c) != nil {
		return "", false
	}
	if len(c.Whole) == 0 {
		c.Whole = c.Content
	}
	names := m.names()
	var lines []string
	if c.Title != "" {
		lines = append(lines, styled(c.Title, []string{"bold"}), "")
	}
	for _, line := range c.Whole {
		var b strings.Builder
		seen := false // it has something that is no words
		for _, n := range line {
			switch n.Tag {
			case "text":
				b.WriteString(styled(n.Text, n.Style))
			case "a":
				if n.Text == "" || n.Text == n.Href {
					b.WriteString(n.Href)
				} else {
					b.WriteString(styled("["+n.Text+"]("+n.Href+")", n.Style))
				}
			case "at":
				b.WriteString(m.name(n.User, n.UserName))
			case "emotion":
				b.WriteString("[" + n.Emoji + "]")
			case "hr":
				// Right below words it would make a heading of them.
				b.WriteString("\n---")
			case "code_block":
				b.WriteString("```" + strings.ToLower(n.Language) + "\n" + strings.TrimSuffix(n.Text, "\n") + "\n```")
			case "md":
				words := picture.ReplaceAllStringFunc(n.Text, func(found string) string {
					seen = true
					add("image", picture.FindStringSubmatch(found)[1], "")
					return ""
				})
				if seen {
					words = strings.TrimSpace(gap.ReplaceAllString(words, "\n\n"))
				}
				b.WriteString(called.ReplaceAllStringFunc(names.Replace(words), func(tag string) string {
					found := called.FindStringSubmatch(tag)
					return m.name(found[1], found[2])
				}))
			case "img":
				seen = true
				add("image", n.Image, "")
			case "media":
				seen = true
				add("file", n.File, "")
			default:
				return "", false
			}
		}
		if !seen || b.Len() > 0 {
			lines = append(lines, b.String())
		}
	}
	return strings.Join(lines, "\n"), true
}

// name is who is named by a placeholder or an id.
func (m message) name(id, name string) string {
	if id == everybody {
		name = cmp.Or(name, everybodyName)
	}
	for _, w := range m.Mentions {
		if w.Name != "" && (w.Key == id || w.ID == id) {
			name = w.Name
		}
	}
	return "@" + strings.TrimPrefix(cmp.Or(name, "…"), "@")
}

// styled is words in Markdown. Its signs have to stand right at them.
func styled(text string, style []string) string {
	bare := strings.TrimSpace(text)
	if bare == "" {
		return text
	}
	before, after, _ := strings.Cut(text, bare)
	for _, s := range []struct{ name, sign string }{{"italic", "*"}, {"bold", "**"}, {"lineThrough", "~~"}} {
		if slices.Contains(style, s.name) {
			bare = s.sign + bare + s.sign
		}
	}
	return before + bare + after
}
