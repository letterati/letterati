package daemon_test

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/space/daemon"
	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
	"github.com/letterati/letterati/rpc/letterati/space/v1/spacev1connect"
)

// stickers is a Space where `letterati sticker` is called, and the core.
type stickers struct {
	*space
	c     spacev1connect.DaemonServiceClient
	calls <-chan *spacev1.TakeCallsResponse
}

func newStickers(t *testing.T) *stickers {
	t.Helper()
	s := &stickers{space: newSpace(t)}
	s.c, _ = s.start(0)
	t.Setenv("HOME", s.home)
	t.Setenv("LETTERATI_AGENT", "Ada")
	t.Setenv("LETTERATI_LANGUAGE", "")
	t.Chdir(s.home)
	calls, stop := core(t, s.c)
	t.Cleanup(stop)
	s.calls = calls
	return s
}

// ask runs the command until it asks the core, and answer goes on with it.
func (s *stickers) ask(args ...string) (call daemon.StickerCall, answer func(text string, failed bool, paths ...string) ran) {
	s.t.Helper()
	r := letterati(append([]string{"sticker"}, args...)...)
	var one *spacev1.TakeCallsResponse
	select {
	case one = <-s.calls:
	case got := <-r:
		s.t.Fatalf("%q ended without asking: %+v", args, got)
	}
	if err := json.Unmarshal(one.GetArguments(), &call); err != nil || one.GetCommand() != "sticker" {
		s.t.Fatalf("%q: asked %+v, %v", args, one, err)
	}
	return call, func(text string, failed bool, paths ...string) ran {
		answered(s.t, s.c, &spacev1.AnswerCallRequest{Ref: one.GetRef(), Text: text, Failed: failed, Paths: paths})
		return ended(s.t, r)
	}
}

func (s *stickers) file(name string, data []byte) string {
	s.t.Helper()
	at := filepath.Join(s.home, name)
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		s.t.Fatal(err)
	}
	put(s.t, at, string(data))
	return at
}

func encoded(t *testing.T, write func(io.Writer) error) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := write(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func aPNG(t *testing.T, w, h int) []byte {
	return encoded(t, func(to io.Writer) error { return png.Encode(to, image.NewNRGBA(image.Rect(0, 0, w, h))) })
}

// aGIF has n frames of a tenth of a second.
func aGIF(t *testing.T, n int) []byte {
	g := &gif.GIF{}
	for i := range n {
		img := image.NewPaletted(image.Rect(0, 0, 100, 60), color.Palette{color.Transparent, color.Black})
		for x := range 100 {
			img.SetColorIndex(x, i%60, 1)
		}
		g.Image, g.Delay = append(g.Image, img), append(g.Delay, 10)
	}
	return encoded(t, func(to io.Writer) error { return gif.EncodeAll(to, g) })
}

// spin is a square that turns for three seconds.
//
//go:embed thorvg/testdata/spin.tgs
var spin []byte

// size is that of the picture in a file; nothing for one that is not there.
func size(path string) (w, h int) {
	f, err := os.Open(path) //nolint:gosec // the test's own
	if err != nil {
		return 0, 0
	}
	defer func() { _ = f.Close() }()
	c, _, _ := image.DecodeConfig(f)
	return c.Width, c.Height
}

func gone(paths ...string) bool {
	for _, p := range paths {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			return false
		}
	}
	return true
}

// TestStickerCommand: what it asks the core for, and what it does not ask at all.
func TestStickerCommand(t *testing.T) {
	s := newStickers(t)
	kept := s.home + "/.letterati/stickers"
	for _, one := range []struct {
		args []string
		want daemon.StickerCall
	}{
		{[]string{"list"}, daemon.StickerCall{Action: "list"}},
		{[]string{"list", "happy|heart", "--recent", "cat", "--fav"}, daemon.StickerCall{Action: "list", Words: []string{"happy|heart", "cat"}, Recent: true, Favorite: true}},
		{[]string{"show", "12"}, daemon.StickerCall{Action: "show", Name: "12", Directory: kept}},
		{[]string{"show", "cat", "--out", "a/../b"}, daemon.StickerCall{Action: "show", Name: "cat", Directory: s.home + "/b"}},
		{[]string{"note", "cat", "when", "happy"}, daemon.StickerCall{Action: "note", Name: "cat", Note: "when happy"}},
		{[]string{"note", "cat", ""}, daemon.StickerCall{Action: "note", Name: "cat"}},
		{[]string{"fav", "cat"}, daemon.StickerCall{Action: "fav", Name: "cat"}},
		{[]string{"unfav", "cat"}, daemon.StickerCall{Action: "unfav", Name: "cat"}},
		{[]string{"rename", "--", "-a", "-b"}, daemon.StickerCall{Action: "rename", Name: "-a", NewName: "-b"}},
		{[]string{"rm", "cat"}, daemon.StickerCall{Action: "rm", Name: "cat"}},
	} {
		got, answer := s.ask(one.args...)
		if !reflect.DeepEqual(got, one.want) {
			t.Errorf("%q: asked %+v", one.args, got)
		}
		if r := answer("Here.", false); r != (ran{0, "Here.\n", ""}) {
			t.Errorf("%q: %+v", one.args, r)
		}
	}
	s.file("words.txt", []byte("words"))
	for line, want := range map[string]string{
		"":                                      "say list, show <name>",
		"put cat":                               "say list, show <name>",
		"rm":                                    "say list, show <name>",
		"rm cat --fav":                          "say list, show <name>",
		"list --out a":                          "needs --sheet",
		"show cat --frames 31":                  "from 1 to 30",
		"add cat --path words.txt":              "--emoji",
		"add cat --path none.png --emoji 😀":     "there is no " + s.home + "/none.png",
		"add cat --path words.txt --emoji 😀":    "is no picture",
		"add cat --path .letterati/run --emoji": "flag needs an argument",
	} {
		if r := ended(t, letterati(append([]string{"sticker"}, strings.Fields(line)...)...)); r.code != 1 || r.out != "" || !strings.Contains(r.err, want) {
			t.Errorf("%q: %+v", line, r)
		}
	}
}

// TestStickerAdd: a file is made what platforms take before the core is asked, and
// nothing of that stays behind but the agent's own file.
func TestStickerAdd(t *testing.T) {
	s := newStickers(t)
	s.file("wide.png", aPNG(t, 1024, 300))
	s.file("one.gif", aGIF(t, 1))
	tgs := s.file("spin.tgs", spin)
	moving := s.file("moving.gif", aGIF(t, 20))
	path := os.Getenv("PATH")
	t.Setenv("PATH", "/nowhere") // and so without ffmpeg

	call, answer := s.ask("add", "wide", "--path", "wide.png", "--emoji", "😀", "--note", "a note", "--fav")
	if w, h := size(call.Path); w != 512 || h != 150 || call.Still != "" || call.Name != "wide" || call.Emoji != "😀" || call.Note != "a note" || !call.Favorite {
		t.Errorf("a picture: %+v of %d×%d", call, w, h)
	}
	if r := answer("Added.", false); r.code != 0 || !gone(call.Path) {
		t.Errorf("a picture: %+v", r)
	}
	call, answer = s.ask("add", "one", "--path", "one.gif", "--emoji", "😀")
	if w, h := size(call.Path); w != 512 || h != 307 {
		t.Errorf("a GIF that does not move: %+v of %d×%d", call, w, h)
	}
	if r := answer("No.", true); r.code != 1 || !gone(call.Path) {
		t.Errorf("a GIF that does not move: %+v", r)
	}
	call, answer = s.ask("add", "spin", "--path", "spin.tgs", "--emoji", "😀")
	if w, h := size(call.Still); call.Path != tgs || w != 512 || h != 512 {
		t.Errorf("a .tgs: %+v, still of %d×%d", call, w, h)
	}
	if r := answer("Added.", false); r.code != 0 || !gone(call.Still) || gone(tgs) {
		t.Errorf("a .tgs: %+v", r)
	}
	if r := ended(t, letterati("sticker", "add", "moving", "--path", "moving.gif", "--emoji", "😀")); r.code != 1 || !strings.Contains(r.err, "takes ffmpeg, which is not installed") {
		t.Errorf("without ffmpeg: %+v", r)
	}

	t.Setenv("PATH", path)
	tool, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("there is no ffmpeg here")
	}
	call, answer = s.ask("add", "moving", "--path", "moving.gif", "--emoji", "😀")
	said, _ := exec.Command(tool, "-hide_banner", "-i", call.Path).CombinedOutput()
	if info, err := os.Stat(call.Path); err != nil || info.Size() > 256<<10 || !strings.Contains(string(said), "Video: vp9") || !strings.Contains(string(said), "512x308") {
		t.Errorf("a GIF: %v, %v, %s", info, err, said)
	}
	if w, h := size(call.Still); w != 512 || h != 308 {
		t.Errorf("a GIF: still of %d×%d", w, h)
	}
	if r := answer("Added.", false); r.code != 0 || !gone(call.Path, call.Still) || gone(moving) {
		t.Errorf("a GIF: %+v", r)
	}
	s.file("long.gif", aGIF(t, 32))
	s.file("longer.gif", aGIF(t, 60))
	for name, want := range map[string]string{"long.gif": "plays for 3.2 seconds", "longer.gif": "plays for more than 3.5 seconds"} {
		if r := ended(t, letterati("sticker", "add", "long", "--path", name, "--emoji", "😀")); r.code != 1 || !strings.Contains(r.err, want) {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

// TestStickerFiles: frames, videos and sheets are made of what the core wrote, beside what
// is there already and never over it.
func TestStickerFiles(t *testing.T) {
	s := newStickers(t)
	dir := s.home + "/50%d"
	tgs := s.file("50%d/spin.tgs", spin)
	s.file("50%d/spin-frame-1.png", []byte("mine"))
	path := os.Getenv("PATH")
	t.Setenv("PATH", "/nowhere")

	_, answer := s.ask("show", "spin", "--frames", "2", "--video", "--out", dir)
	r := answer("Here.", false, tgs)
	if r.code != 1 || r.out != "Here.\nFrame: "+dir+"/spin-frame-1-2.png\nFrame: "+dir+"/spin-frame-2.png\n" || !strings.Contains(r.err, "no video of it: that takes ffmpeg") {
		t.Errorf("a .tgs without ffmpeg: %+v", r)
	}
	if mine, _ := os.ReadFile(dir + "/spin-frame-1.png"); string(mine) != "mine" {
		t.Error("a file was overwritten")
	}
	if w, _ := size(dir + "/spin-frame-2.png"); w != 512 {
		t.Error("the second frame is no picture")
	}
	// An earlier daemon does not hand on where the files are.
	_, answer = s.ask("show", "spin", "--frames", "2")
	if r := answer("Here.", false); r.code != 1 || !strings.Contains(r.err, "did not say where") {
		t.Errorf("without paths: %+v", r)
	}

	call, answer := s.ask("list", "--sheet", "--out", dir)
	files := make([]string, 37)
	for i := range files {
		files[i] = filepath.Join(call.Directory, string(rune('a'+i%26))+".png")
	}
	if filepath.Dir(call.Directory) != dir {
		t.Errorf("the files for a sheet go to %s", call.Directory)
	}
	for _, f := range files {
		put(t, f, string(aPNG(t, 30, 20)))
	}
	put(t, files[0], "words")
	files[3], files[4], files[5], files[9] = "", "", "", tgs
	r = answer("The list.", false, files...)
	sheets, _ := filepath.Glob(s.home + "/50%d/sheet-*.png")
	if len(sheets) != 2 {
		t.Fatalf("a list on %q: %+v", sheets, r)
	}
	if want := "The list.\nSheet of 1–36: " + sheets[0] + "\nSheet of 37: " + sheets[1] +
		"\nEmpty on the sheet, 1, 27: the file cannot be opened.\nEmpty on the sheet, 4–6: Letterati could not put its file here.\n"; r.code != 0 || r.out != want {
		t.Errorf("a list: %+v, want %s", r, want)
	}
	if w, h := size(sheets[0]); w != 6*256 || h != 6*256 {
		t.Errorf("the first sheet is %d×%d", w, h)
	}
	if !gone(call.Directory) {
		t.Error("the files for the sheet are still there")
	}

	t.Setenv("PATH", path)
	tool, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("there is no ffmpeg here")
	}
	webm := dir + "/bar.webm"
	if out, err := exec.Command(tool, "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=100x64:rate=10:duration=2", "-c:v", "libvpx-vp9", webm).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	_, answer = s.ask("show", "bar", "--frames", "3", "--video")
	r = answer("Here.", false, webm)
	if want := "Here.\nFrame: " + dir + "/bar-frame-1.png\nFrame: " + dir + "/bar-frame-2.png\nFrame: " + dir + "/bar-frame-3.png\nVideo: " + dir + "/bar.mp4\n"; r != (ran{0, want, ""}) {
		t.Errorf("a video: %+v", r)
	}
	first, _ := os.ReadFile(dir + "/bar-frame-1.png")
	if last, _ := os.ReadFile(dir + "/bar-frame-3.png"); len(first) == 0 || bytes.Equal(first, last) {
		t.Error("the frames of a video are all the same")
	}
	_, answer = s.ask("show", "spin", "--video")
	if r := answer("Here.", false, tgs); r != (ran{0, "Here.\nVideo: " + dir + "/spin.mp4\n", ""}) {
		t.Errorf("a .tgs as a video: %+v", r)
	}
	for _, f := range []string{"bar.mp4", "spin.mp4"} {
		if said, _ := exec.Command(tool, "-hide_banner", "-i", dir+"/"+f).CombinedOutput(); !strings.Contains(string(said), "Video: h264") {
			t.Errorf("%s: %s", f, said)
		}
	}
}
