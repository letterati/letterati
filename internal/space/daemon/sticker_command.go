package daemon

import (
	"context"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/letterati/letterati/internal/prompt/help"
)

// StickerCall is what `letterati sticker` asks the core for. The library is there; what
// takes a Space is done here, before the core is asked or after it.
type StickerCall struct {
	// Action is one of the constants below.
	Action string `json:"action"`
	// Name is the one in the library that is meant, or what a new one is to be called. For
	// StickerShow it may be the number of a message with a sticker, where this was called.
	Name string `json:"name,omitempty"`
	// Words are what StickerList looks for, as they were written, Recent wants only what
	// was sent, and Favorite only favorites. For StickerAdd that makes it one.
	Words    []string `json:"words,omitempty"`
	Recent   bool     `json:"recent,omitempty"`
	Favorite bool     `json:"favorite,omitempty"`
	// Directory is where the core writes files, by its absolute path: for StickerShow the
	// sticker and, if it moves, a still picture of it. For StickerList it is empty unless
	// there is to be a sheet; then the core writes a file to be drawn for each in the list.
	// Their paths come back in this order.
	Directory string `json:"directory,omitempty"`
	// Path is the file for StickerAdd, made ready, and Still a picture of one that moves,
	// if there could be made any.
	Path  string `json:"path,omitempty"`
	Still string `json:"still,omitempty"`
	Emoji string `json:"emoji,omitempty"`
	Note  string `json:"note,omitempty"`
	// NewName is for StickerRename.
	NewName string `json:"new_name,omitempty"`
}

const (
	StickerList   = "list"
	StickerShow   = "show"
	StickerAdd    = "add"
	StickerNote   = "note"
	StickerFavor  = "fav"
	StickerUnfav  = "unfav"
	StickerRename = "rename"
	StickerRemove = "rm"
)

// maxFrames is how many frames of a sticker one may ask for.
const maxFrames = 30

// problem is why there is no file, or nothing could be made of one, as one of the texts
// says it.
type problem struct {
	text, detail string
	file         help.File
}

func (p *problem) Error() string { return "letterati sticker: " + p.text + " " + p.detail }

// refuseFor says what the problem was. Whatever else an error is, it is its detail.
func (c *cli) refuseFor(p *problem) int {
	c.print(c.err, Command+": "+c.sayOfFile(p.text, p.detail, p.file))
	return exitNotDone
}

// sticker is `letterati sticker`: the agent puts the library of its stickers in order,
// takes files of the Space into it, and looks at those that move or at all of them at
// once.
func (c *cli) sticker(args []string) int {
	var call StickerCall
	var sheet, video bool
	var frames int
	var out string
	given := map[string]bool{}
	fs := c.set()
	fs.BoolVar(&call.Recent, "recent", false, "")
	fs.BoolVar(&call.Favorite, "fav", false, "")
	fs.BoolVar(&sheet, "sheet", false, "")
	fs.StringVar(&out, "out", "", "")
	fs.IntVar(&frames, "frames", 0, "")
	fs.BoolVar(&video, "video", false, "")
	fs.StringVar(&call.Path, "path", "", "")
	fs.StringVar(&call.Emoji, "emoji", "", "")
	fs.StringVar(&call.Note, "note", "", "")
	words, ok := c.words(fs, args)
	if !ok {
		return exitNotDone
	}
	if len(words) == 0 {
		return c.refuse("sticker_how", "")
	}
	call.Action, words = words[0], words[1:]
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	// A flag that does nothing here would leave the agent to think that it did.
	fits := func(flags string) bool {
		for name := range given {
			if name != "agent" && !strings.Contains(" "+flags+" ", " "+name+" ") {
				return false
			}
		}
		return true
	}
	right := false
	switch call.Action {
	case StickerList:
		right, call.Words = fits("recent fav sheet out"), words
	case StickerShow:
		right = fits("out frames video") && len(words) == 1
	case StickerAdd:
		right = fits("path emoji note fav") && len(words) == 1
	case StickerNote:
		right = fits("") && len(words) >= 2
	case StickerRename:
		right = fits("") && len(words) == 2
	case StickerFavor, StickerUnfav, StickerRemove:
		right = fits("") && len(words) == 1
	}
	if !right {
		return c.refuse("sticker_how", "")
	}
	if call.Action != StickerList {
		call.Name = words[0]
	}
	dir := c.l.stickers()
	for _, p := range []*string{&out, &call.Path} {
		if *p == "" {
			continue
		}
		at, err := filepath.Abs(*p)
		if err != nil {
			return c.refuse("not_asked", err.Error())
		}
		*p = at
	}
	if out != "" {
		dir = out
	}
	ctx := context.Background()
	switch call.Action {
	case StickerNote:
		call.Note = strings.Join(words[1:], " ")
	case StickerRename:
		call.NewName = words[1]
	case StickerAdd:
		if call.Path == "" || strings.TrimSpace(call.Emoji) == "" {
			return c.refuse("sticker_add", "")
		}
		ready, err := readySticker(ctx, call.Path)
		if err != nil {
			return c.refuseFor(err)
		}
		defer ready.clear()
		call.Path, call.Still = ready.path, ready.still
	case StickerList:
		if given["out"] && !sheet {
			return c.refuse("sticker_out", "")
		}
		if sheet {
			return c.stickerSheet(ctx, call, dir)
		}
	case StickerShow:
		if given["frames"] && (frames < 1 || frames > maxFrames) {
			return c.refuse("sticker_frames", "")
		}
		call.Directory = dir
		return c.stickerShow(ctx, call, frames, video)
	}
	return c.ask(call)
}

// stickerSheet lists stickers and puts them together in pictures.
func (c *cli) stickerSheet(ctx context.Context, call StickerCall, dir string) int {
	// What the core writes to be drawn goes into a directory of its own, which is gone
	// again whatever happens. When there is no room for it, there is none for a sheet.
	err := os.MkdirAll(dir, 0o755) //nolint:gosec // an ordinary directory of the agent's
	if err == nil {
		call.Directory, err = os.MkdirTemp(dir, Unfinished+"sheet-*")
	}
	if err != nil {
		return c.refuseFor(&problem{text: "sticker_no_directory", detail: err.Error(), file: help.File{Path: dir}})
	}
	defer func() { _ = os.RemoveAll(call.Directory) }()
	paths, code := c.askFor(call)
	if code != exitDone {
		return code
	}
	if len(paths) == 0 {
		c.print(c.out, c.say("sticker_sheet_nothing"))
		return exitDone
	}
	made, empty, err := drawSheets(ctx, dir, time.Now(), paths)
	for _, s := range made {
		c.print(c.out, c.sayOfFile("sticker_sheet", "", s))
	}
	for _, e := range empty {
		c.print(c.out, c.sayOfFile("sticker_empty", c.sayOf(e.why, ""), help.File{Numbers: ranges(e.numbers, c.say("sticker_comma"))}))
	}
	if err != nil {
		return c.refuse("sticker_no_sheet", c.reason(err))
	}
	return exitDone
}

// stickerShow has the core put a sticker into the Space, and takes frames and a video of
// it.
func (c *cli) stickerShow(ctx context.Context, call StickerCall, frames int, video bool) int {
	paths, code := c.askFor(call)
	if code != exitDone || frames == 0 && !video {
		return code
	}
	if len(paths) == 0 {
		return c.refuse("sticker_nowhere", "")
	}
	s, err := openSticker(paths[0])
	if err != nil {
		return c.refuse("sticker_no_frames", c.reason(err))
	}
	if frames > 0 {
		if s.format == stickerStatic {
			c.print(c.out, c.sayOfFile("sticker_one_frame", "", help.File{Path: s.path}))
		} else {
			made, err := s.frames(ctx, frames)
			for _, p := range made {
				c.print(c.out, c.sayOfFile("sticker_frame", "", help.File{Path: p}))
			}
			if err != nil {
				code = c.refuse("sticker_no_frames", c.reason(err))
			}
		}
	}
	if video {
		p, err := s.video(ctx)
		if err != nil {
			return c.refuse("sticker_no_video", c.reason(err))
		}
		c.print(c.out, c.sayOfFile("sticker_video", "", help.File{Path: p}))
	}
	return code
}

// reason is an error in words for the agent. What a program or the system says is in its
// own.
func (c *cli) reason(err error) string {
	if p, ok := err.(*problem); ok { //nolint:errorlint // made here, and wrapped by nobody
		return c.sayOfFile(p.text, p.detail, p.file)
	}
	return err.Error()
}
