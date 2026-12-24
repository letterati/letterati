package lark

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/letterati/letterati/internal/im"
)

// message is one that somebody wrote, as an event or the chat's history has it.
type message struct {
	ID       string    `json:"message_id"`
	Created  string    `json:"create_time"`
	Type     string    `json:"msg_type"`
	Content  string    `json:"-"`
	Mentions []mention `json:"mentions"`
}

// mention is somebody who is named in a message, where a placeholder stands.
type mention struct {
	Key  string `json:"key"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// read returns what a message says. It reports false for what tells of something
// that happened in the chat.
func (m message) read() (im.Incoming, bool) {
	var text string
	words := false
	switch m.Type {
	case "system":
		return im.Incoming{}, false
	case "text":
		var c struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(m.Content), &c) == nil {
			text, words = m.names().Replace(c.Text), true
		}
	case "post":
		text, words = m.post()
	}
	if text = strings.TrimSpace(text); !words || text == "" {
		return im.Incoming{Other: true}, true
	}
	return im.Incoming{Text: text}, true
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
}

var (
	// called is somebody named in Markdown, by placeholder or id.
	called = regexp.MustCompile(`<at user_id="([^"]*)">([^<]*)</at>`)
	// picture is one in Markdown.
	picture = regexp.MustCompile(`!\[[^\]]*\]\(`)
)

// post is a post as Markdown. It reports false when there is more in it than
// words.
func (m message) post() (string, bool) {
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
				if picture.MatchString(n.Text) {
					return "", false
				}
				b.WriteString(called.ReplaceAllStringFunc(names.Replace(n.Text), func(tag string) string {
					found := called.FindStringSubmatch(tag)
					return m.name(found[1], found[2])
				}))
			default:
				return "", false
			}
		}
		lines = append(lines, b.String())
	}
	return strings.Join(lines, "\n"), true
}

// name is who is named by a placeholder or an id.
func (m message) name(id, name string) string {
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
