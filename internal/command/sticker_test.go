package command_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/command"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/stickers"
	"github.com/letterati/letterati/internal/tests3"
)

// TestSticker: an agent takes files of its Space into its library, looks at them there and
// puts them in order. Nothing is in it twice, and what is no sticker is not in it at all,
// whatever the machine says of it.
func TestSticker(t *testing.T) {
	b := newBench(t)
	ada, eve := b.somebody("Ada", "ada"), b.somebody("Eve", "eve")
	b.Attach()
	b.Give(b.ID, ada.ID, space.Authorized)
	room, there := b.room(false, ada, eve)
	elsewhere, _ := b.room(false, eve)
	store, _ := tests3.Files(t, b.Pool, clock.Real{}, 1<<20)
	b.commands.Handle("sticker", command.Sticker(command.Stickers{Pool: b.Pool, Library: &stickers.Library{Clock: clock.Real{}}, Files: store, Spaces: b.Manager}))
	spin, err := os.ReadFile("../space/daemon/thorvg/testdata/spin.tgs")
	if err != nil {
		t.Fatal(err)
	}
	put := func(name string, data []byte) string {
		return "echo " + base64.StdEncoding.EncodeToString(data) + " | base64 -d > " + name + "; "
	}
	b.runs(ada, there[0], put("cat.png", tests3.PNG(30, 20))+put("dog.png", tests3.PNG(20, 30))+put("spin.tgs", spin)+
		`gzip -dc spin.tgs | sed 's/^{/{"tgs":1,/' | gzip > right.tgs; mkdir out; echo mine > out/cat.png`)
	home := b.Machine.Home
	sent, err := store.Take(t.Context(), "sent.png", -1, bytes.NewReader(tests3.PNG(40, 40)))
	if err != nil {
		t.Fatal(err)
	}
	sent.Sticker = &events.Sticker{Format: events.StickerStatic, Emoji: "🙃"}
	says := func(in uuid.UUID, m events.Message) (number int64) {
		payload, _ := json.Marshal(m)
		if err := b.Pool.QueryRow(t.Context(), `INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz)
			SELECT gen_random_uuid()::text, 'message', $1, m.id, $2, now(), '' FROM members m JOIN persons p ON p.id = m.person_id WHERE m.conversation_id = $1 AND p.kind = 'user' RETURNING id`, in, payload).Scan(&number); err != nil {
			t.Fatal(err)
		}
		return number
	}
	with, without := says(room, events.Message{Files: []events.File{sent}}), says(room, events.Message{Text: "Hello."})
	other := says(elsewhere, events.Message{Files: []events.File{sent}})
	for _, step := range []struct {
		line string
		code int
		want string
	}{
		{"letterati sticker list", 0, "library is empty"},
		{"letterati sticker add cat --path cat.png --emoji 😽 --note 'when happy' --fav", 0, "Added: ★ “cat” (sticker, 😽)"},
		{"letterati sticker add kitten --path cat.png --emoji 😽", 1, "you have the same file already: ★ “cat”"},
		{"letterati sticker add cat --path dog.png --emoji 🐶", 1, "something called “cat” already"},
		{"letterati sticker add 'a<b' --path dog.png --emoji 🐶", 1, "no < or >"},
		{"letterati sticker add dog --path dog.png --emoji woof", 1, "one emoji"},
		{"letterati sticker add spin --path spin.tgs --emoji 🌀", 1, `does not have "tgs": 1`},
		{"letterati sticker add spin --path right.tgs --emoji 🌀", 0, "Added: “spin” (sticker, moves, 🌀)"},
		{"letterati sticker note spin 'round and round'", 0, "is now: round and round"},
		{"letterati sticker list", 0, "Name|Kind|Emoji|Favorite|Note\ncat|sticker|😽|yes|when happy\nspin|sticker, moves|🌀|round and round"},
		{"letterati sticker list 'ROUND|dog' cat", 0, "Found: 2."},
		{"letterati sticker list --recent", 0, "Found: none."},
		{"letterati sticker list --sheet --out out", 0, "\nSheet: " + home + "/out/sheet-"},
		{"ls -A out | grep -v sheet-", 0, "cat.png"},
		{"letterati sticker show cat --out out", 0, "\nFile: " + home + "/out/cat-2.png"},
		{"cat out/cat.png", 0, "mine"},
		{"letterati sticker show spin --frames 2", 0, "\nFile: " + home + "/.letterati/stickers/spin.tgs\nStill picture: " + home + "/.letterati/stickers/spin-still.png\nFrame: " + home + "/.letterati/stickers/spin-frame-1.png\n"},
		{"cmp right.tgs .letterati/stickers/spin.tgs && echo same", 0, "same"},
		{fmt.Sprintf("letterati sticker show message_%d", with), 0, fmt.Sprintf("The sticker in message_%d of this conversation, which you do not have in your library; it stands for 🙃.\nFile: %s/.letterati/stickers/sticker-%[1]d.png", with, home)},
		{fmt.Sprintf("letterati sticker show %d", without), 1, "no message with that id that has a sticker"},
		{fmt.Sprintf("letterati sticker show %d", other), 1, "no message with that id that has a sticker"},
		{fmt.Sprintf("LETTERATI_CONVERSATION= letterati sticker show %d", with), 1, "no message with that id that has a sticker"},
		{"letterati sticker rename spin cat", 1, "already"},
		{"letterati sticker rename spin top", 0, "“spin” is called “top” now"},
		{"letterati sticker fav top", 0, "a favorite now"},
		{"letterati sticker unfav top", 0, "no favorite any more"},
		{"letterati sticker rm top", 0, "Deleted: “top”"},
		{"letterati sticker rm top", 1, "nothing called “top”"},
		{"letterati --agent eve sticker list", 1, "eve"},
	} {
		c := b.runs(ada, there[0], step.line)
		if c.ExitCode != step.code || !strings.Contains(cells(c.Output), step.want) {
			t.Errorf("%s: %d %q", step.line, c.ExitCode, c.Output)
		}
	}
	if all, err := stickers.All(t.Context(), b.Pool, ada.ID); err != nil || len(all) != 1 || all[0].File.Copy == "" {
		t.Errorf("at the end the library has %+v, %v", all, err)
	}
	if ever, err := stickers.Ever(t.Context(), b.Pool, ada.ID); err != nil || len(ever) != 2 || ever[0].Name != "top" || ever[0].File.Copy != "image/png" {
		t.Errorf("it ever had %+v, %v", ever, err)
	}
}
