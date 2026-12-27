package daemon

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// DrawCall is what `letterati draw` asks the core for. Every path is absolute.
type DrawCall struct {
	Prompt string `json:"prompt"`
	// References are pictures to go by.
	References []string `json:"references,omitempty"`
	// Aspect is how wide it is to how high, such as "3:4"; empty leaves it to the model.
	Aspect string `json:"aspect,omitempty"`
	// Out is the file to put it in, or a directory. Without it the core names a file in
	// Directory, which is where the command runs.
	Out       string `json:"out,omitempty"`
	Directory string `json:"directory"`
	// Model is one of those that the user chose for that; empty for the first.
	Model string `json:"model,omitempty"`
}

const (
	// MaxDrawPrompt is how long the description of a picture may be, in bytes, and
	// MaxReferences how many pictures may go with it.
	MaxDrawPrompt = 16 << 10
	MaxReferences = 6
)

var drawAspect = regexp.MustCompile(`^[1-9][0-9]?:[1-9][0-9]?$`)

// Valid says whether it is one that the command itself would ask for.
func (d DrawCall) Valid() bool {
	for _, p := range append([]string{d.Directory}, d.References...) {
		if !filepath.IsAbs(p) {
			return false
		}
	}
	return strings.TrimSpace(d.Prompt) != "" && len(d.Prompt) <= MaxDrawPrompt && utf8.ValidString(d.Prompt) && !strings.Contains(d.Prompt, "\x00") &&
		len(d.References) <= MaxReferences && (d.Aspect == "" || drawAspect.MatchString(d.Aspect)) && (d.Out == "" || filepath.IsAbs(d.Out))
}

// draw is `letterati draw`: the core has a model draw, and puts the picture into this
// Space. What can be found wrong here is said here: once the model was asked, the picture
// has to be paid for.
func (c *cli) draw(args []string) int {
	var call DrawCall
	fs := c.set()
	some := func(to func(string)) func(string) error {
		return func(value string) error {
			if value == "" {
				return errors.New("it is empty")
			}
			to(value)
			return nil
		}
	}
	fs.Func("ref", "", some(func(v string) { call.References = append(call.References, v) }))
	fs.Func("aspect", "", some(func(v string) { call.Aspect = v }))
	fs.Func("out", "", some(func(v string) { call.Out = v }))
	fs.Func("model", "", some(func(v string) { call.Model = v }))
	words, ok := c.words(fs, args)
	if !ok {
		return exitNotDone
	}
	prompt := strings.Join(words, " ")
	if len(words) == 0 {
		b, err := io.ReadAll(io.LimitReader(c.in, MaxDrawPrompt+1))
		if err != nil {
			return c.refuse("draw_unread", err.Error())
		}
		prompt = string(b)
	}
	if len(prompt) > MaxDrawPrompt {
		return c.refuse("draw_long", "")
	}
	call.Prompt = strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(prompt, "\x00", ""), "\uFFFD"))
	switch {
	case call.Prompt == "":
		return c.refuse("draw_empty", "")
	case len(call.References) > MaxReferences:
		return c.refuse("draw_references", "")
	case call.Aspect != "" && !drawAspect.MatchString(call.Aspect):
		return c.refuse("draw_aspect", call.Aspect)
	}
	paths := []*string{&call.Directory} // which begins empty: where this runs
	if call.Out != "" {
		paths = append(paths, &call.Out)
	}
	for i := range call.References {
		paths = append(paths, &call.References[i])
	}
	for _, p := range paths {
		at, err := filepath.Abs(*p)
		if err != nil {
			return c.refuse("not_asked", err.Error())
		}
		*p = at
	}
	into := call.Directory
	if call.Out != "" {
		into = call.Out
		if f, err := os.Stat(call.Out); err != nil || !f.IsDir() {
			into = filepath.Dir(call.Out)
		}
	}
	if err := writable(into); err != nil {
		return c.refuse("draw_nowhere", err.Error())
	}
	return c.ask(call)
}

// writable finds out whether a file can be put into a directory, or into one that is still
// to be made there.
func writable(dir string) error {
	for {
		_, err := os.Stat(dir)
		if err == nil || !errors.Is(err, os.ErrNotExist) || dir == filepath.Dir(dir) {
			break
		}
		dir = filepath.Dir(dir)
	}
	if err := unix.Access(dir, unix.W_OK|unix.X_OK); err != nil {
		return fmt.Errorf("%s: %w", dir, err)
	}
	return nil
}
