package wake_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/stickers"
	"github.com/letterati/letterati/internal/tests3"
)

// An agent sends what is in its library, and only as a whole. Another one can take what was
// said to all, and finds nothing of what was whispered.
func TestStickersInAGroup(t *testing.T) {
	m, _ := gardeners(t, "Ada", "Bea")
	library := stickers.Library{Clock: m.clock}
	for i, n := range []stickers.New{
		{Name: "cat", Is: events.Sticker{Format: events.StickerStatic, Emoji: "😽"}},
		{Name: "secret", Note: "When Kim asks.", Is: events.Sticker{Format: events.StickerStatic, Emoji: "🤫"}},
		{Name: "wave", Is: events.Sticker{Format: events.StickerStatic, Emoji: "👋", Platform: "carrier", EmojiID: "7"}},
		{Name: "far", Is: events.Sticker{Format: events.StickerStatic, Emoji: "🌍", Platform: "pigeon", EmojiID: "8"}},
	} {
		n.File = m.stores("sticker.png", tests3.PNG(8, 8+i)).ID
		_, err := library.Add(t.Context(), m.pool, m.ids["Ada"], n, 0)
		m.must(err)
	}
	says := func(args map[string]any) llm.ToolCall { return call("say", args) }
	sent := func() (out []im.Outgoing) {
		return slices.DeleteFunc(m.carrier.Sent("Ada"), func(o im.Outgoing) bool { return !o.Group })
	}

	for i, one := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"text": []string{"Hi.", "<emoji>dog</emoji>"}, "sticker": "wave"}, `{"emoji":"dog","error":"not_found"}`},
		{map[string]any{"text": []string{"Hi.", "`<emoji>wave</emoji>`"}}, `"error":"emoji_in_code"`},
		{map[string]any{"text": []string{"Hi.", `<emoji id="7">👋</emoji>`}}, `"error":"emoji_not_written_by_name"`},
		{map[string]any{"text": []string{"Hi.", "<emoji>far</emoji>"}, "sticker": "cat"}, `{"emoji":"far","error":"from_another_platform"`},
	} {
		about := fmt.Sprintf("Try %d.", i)
		m.mind("Ada", "chat: "+about, says(one.args))
		m.talks(mira, about, "Ada")
		m.settled()
		if got := m.insight("Ada"); !strings.Contains(got, one.want) || len(sent()) > 0 {
			t.Errorf("%v: %d are sent, and she reads %s", one.args, len(sent()), got)
		}
	}
	m.mind("Ada", "chat: Whisper.", says(map[string]any{"text": nil, "sticker": "secret", "whisper": true}))
	m.talks(mira, "Whisper.", "Ada")
	m.settled()
	m.mind("Ada", "chat: Aloud.", says(map[string]any{"text": []string{"Hi <emoji>wave</emoji>"}, "sticker": "cat"}))
	m.talks(mira, "Aloud.", "Ada")
	m.settled()
	m.until("both are sent", func() bool { return len(sent()) == 2 })
	if got := sent(); got[0].Text != `Hi <emoji id="7">👋</emoji>` || got[1].File == nil || got[1].File.Sticker.Name != "cat" {
		t.Errorf("sent %+v", got)
	}

	// On a message there she can put it only where somebody has, and on one of the web at once.
	home := m.home("Ada").Conversation
	m.mind("Ada", "chat: On this.", call("react", map[string]any{"message": m.event("Aloud."), "emoji": "<emoji>wave</emoji>"}))
	m.talks(mira, "On this.", "Ada")
	m.settled()
	if got := m.insight("Ada"); !strings.Contains(got, `"reason":"custom_emoji_not_on_message"`) {
		t.Errorf("Ada reads %s", got)
	}
	m.tells(home, "Here.")
	m.settled()
	here := m.event("Here.")
	m.mind("Ada", "home: Your turn.", call("react", map[string]any{"message": here, "emoji": "<emoji>wave</emoji>"}))
	m.tells(home, "Your turn.")
	m.settled()
	if on, err := events.Reactions(t.Context(), m.pool, here); err != nil || len(on[here]) != 1 || !slices.Equal(on[here][0].Emoji, []string{`<emoji id="7">👋</emoji>`}) || len(on[here][0].Pictures) != 1 {
		t.Errorf("there is %+v, %v", on, err)
	}
	if got := m.sees("Ada", ""); !strings.Contains(got, fmt.Sprintf(`{"ok":true,"message":"message_%d","emoji":"<emoji>wave</emoji>"`, here)) {
		t.Errorf("Ada reads %s", got)
	}

	file := func(name string) (id string) {
		m.must(m.pool.QueryRow(t.Context(), "SELECT 'file_' || (payload->'files'->0->>'number') FROM events WHERE payload->'files'->0->'sticker'->>'name' = $1", name).Scan(&id))
		return id
	}
	collect := func(id string, args map[string]any) llm.ToolCall {
		c := call("collect_sticker", args)
		c.ID = id
		return c
	}
	m.mind("Bea", "chat: Take them.", collect("a", map[string]any{"id": file("secret"), "name": "psst"}),
		collect("b", map[string]any{"id": file("cat"), "name": "kitten", "note": "For Mira."}), collect("c", map[string]any{"id": file("cat"), "name": "twice"}),
		collect("d", map[string]any{"id": `<emoji id="7">👋</emoji>`, "name": "hello"}), collect("e", map[string]any{"id": "abc8", "name": "world"}))
	m.talks(mira, "Take them.", "Bea")
	m.settled()
	all, err := stickers.All(t.Context(), m.pool, m.ids["Bea"])
	m.must(err)
	if len(all) != 2 || all[0].Name != "kitten" || all[0].File.Sticker.Emoji != "😽" || all[1].Name != "hello" || all[1].Kind != stickers.CustomEmoji {
		t.Errorf("Bea has %+v", all)
	}
	got := m.insight("Bea")
	for _, want := range []string{`"error":"file_not_found","file":"` + file("secret"), `"error":"already_in_library","name":"kitten"`, `"error":"emoji_not_found","id":"abc8"`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
	if strings.Contains(got, "🤫") {
		t.Errorf("Bea reads %s", got)
	}
	m.mind("Ada", "chat: What have you got?", call("find_stickers", map[string]any{"words": "Kim secret"}))
	m.talks(mira, "What have you got?", "Ada")
	m.settled()
	if got := m.insight("Ada"); !strings.Contains(got, "“secret”, a sticker") || strings.Contains(got, "When Kim asks") {
		t.Errorf("Ada reads %s", got)
	}

	// What was said at home she looks at there, and nowhere among others.
	only, err := library.Add(t.Context(), m.pool, m.ids["Ada"], stickers.New{Name: "only", File: m.stores("sticker.png", tests3.PNG(8, 30)).ID, Is: events.Sticker{Format: events.StickerStatic, Emoji: "🏠"}}, 0)
	m.must(err)
	m.mind("Ada", "home: Just us.", says(map[string]any{"text": nil, "sticker": "only"}))
	m.tells(home, "Just us.")
	m.settled()
	m.must(library.Delete(t.Context(), m.pool, m.ids["Ada"], "only", 0))
	look := call("view_picture", map[string]any{"id": fmt.Sprintf("file_%d", only.File.Number)})
	m.mind("Ada", "home: Look.", look, call("view_picture", map[string]any{"id": "<emoji>wave</emoji>"}), call("view_picture", map[string]any{"id": "message_1"}))
	m.tells(home, "Look.")
	m.settled()
	for _, want := range []string{`"in_library":false}` + "\nsticker, stands for 🏠", `"in_library":true}` + "\n“wave”, a custom emoji, stands for 👋", `"error":"invalid_id","field":"id"`} {
		if got := m.sees("Ada", ""); !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
	m.mind("Ada", "chat: Show us.", look, call("collect_sticker", map[string]any{"id": fmt.Sprint(only.File.Number), "name": "mine"}))
	m.talks(mira, "Show us.", "Ada")
	m.settled()
	if got := m.insight("Ada"); strings.Contains(got, "🏠") || !strings.Contains(got, fmt.Sprintf(`"error":"file_not_found","file":"file_%d"`, only.File.Number)) {
		t.Errorf("Ada reads %s", got)
	}

	// Where the platform takes none, nothing of it is said.
	m.connect("Ada", "pigeon", &there)
	m.mind("Ada", "home: From afar.", says(map[string]any{"text": []string{"Hello there."}, "sticker": "cat"}))
	m.pigeon.Write("Ada", incoming("1", "From afar."))
	m.until("she wakes", func() bool { m.clock.Advance(1e8); return strings.Contains(m.sees("Ada", ""), "From afar.") })
	m.settled()
	if got := m.sees("Ada", ""); !strings.Contains(got, `"error":"platform_has_no_stickers"`) || m.count("SELECT count(*) FROM events WHERE payload->>'text' = 'Hello there.'") != 0 {
		t.Errorf("Ada reads %s", got)
	}
}
