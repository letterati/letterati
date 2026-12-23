package codingagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/letterati/letterati/internal/codingagent/driver"
)

func newReader(offset int64) *reader {
	return &reader{ready: make(chan struct{}, 1), taken: make(chan struct{}, 1), offset: offset}
}

func TestLinesInPieces(t *testing.T) {
	r := newReader(10)
	for _, piece := range []string{"one", " more\n\ntw", "o\nth", "ree"} {
		if err := r.add(t.Context(), []byte(piece)); err != nil {
			t.Fatal(err)
		}
	}
	got, over := r.take()
	if len(got) != 3 || string(got[0].text) != "one more" || got[0].end != 19 || len(got[1].text) != 0 || got[1].end != 20 || string(got[2].text) != "two" || got[2].end != 24 || over != nil {
		t.Errorf("cut into %+v", got)
	}
	if string(r.part) != "three" {
		t.Errorf("left is %q", r.part)
	}
}

func TestALineThatIsTooLong(t *testing.T) {
	r := newReader(0)
	piece := bytes.Repeat([]byte("x"), 1<<20)
	add := func(b []byte) {
		t.Helper()
		if err := r.add(t.Context(), b); err != nil {
			t.Fatal(err)
		}
	}
	for range maxLine >> 20 {
		add(piece)
	}
	add([]byte("\n"))
	if got, _ := r.take(); len(got) != 1 || got[0].skipped || len(got[0].text) != maxLine {
		t.Errorf("one as long as can be: %d lines", len(got))
	}
	for range maxLine>>20 + 3 {
		add(piece)
		if r.skip && r.part != nil {
			t.Fatal("it is kept though it is skipped")
		}
	}
	add([]byte("\nnext\n"))
	got, _ := r.take()
	if len(got) != 2 || !got[0].skipped || got[0].text != nil || got[0].end != 2*maxLine+3<<20+2 || string(got[1].text) != "next" || got[1].skipped {
		t.Errorf("one that is longer: %d lines, up to %d", len(got), got[0].end)
	}
}

// What a program prints is not read far ahead of what has been dealt with.
func TestAReaderWaits(t *testing.T) {
	r := newReader(0)
	long := append(bytes.Repeat([]byte("x"), maxWaiting-1), '\n')
	if err := r.add(t.Context(), long); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := r.add(ctx, []byte("more\n")); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a second one: %v", err)
	}
	r.take()
	if err := r.add(t.Context(), long); err != nil {
		t.Error(err)
	}
}

func TestClip(t *testing.T) {
	if got, cut := clip("a\x00b\xff", 10); got != "a\uFFFDb\uFFFD" || cut {
		t.Errorf("%q %v", got, cut)
	}
	long := strings.Repeat("字", 100)
	for most := range 40 {
		got, cut := clip(long, most)
		if !cut || !utf8.ValidString(got) || strings.ContainsRune(got, '\uFFFD') || len(got) > most+len("\n…\n") {
			t.Errorf("of 300 bytes %d are %q", most, got)
		}
	}
}

func TestBrief(t *testing.T) {
	long := strings.Repeat("字", 1000)
	code := 1
	s := Step{Step: driver.Step{
		Kind: driver.Command, Text: long, Command: "a \\\n\t b " + long, Output: long, Input: json.RawMessage("{}"), More: "/x", ExitCode: &code,
		Files: []driver.File{{Path: "f", Diff: long, Added: 3}}, Items: []driver.Item{{Text: long, State: "open"}},
	}}
	b := brief(s)
	if n := utf8.RuneCountInString(b.Text); n != maxBrief+1 {
		t.Errorf("the text has %d characters", n)
	}
	if !strings.HasPrefix(b.Command, `a \ b 字`) || utf8.RuneCountInString(b.Command) != maxBrief+1 {
		t.Errorf("the command is %q", b.Command)
	}
	if b.Output != "" || b.Input != nil || b.More != "" || b.Files[0].Diff != "" || b.Files[0].Added != 3 || *b.ExitCode != 1 || len(b.Items[0].Text) > 3*maxBrief+3 {
		t.Errorf("in brief %+v", b)
	}
	if s.Files[0].Diff == "" || s.Items[0].Text != long {
		t.Error("the step itself changed")
	}
}

func TestDiffsTogether(t *testing.T) {
	files := make([]driver.File, 10)
	for i := range files {
		files[i].Diff = strings.Repeat("+x\n", maxKept/3)
	}
	n := 0
	files, cut := cleanFiles(files)
	for _, f := range files {
		n += len(f.Diff)
	}
	if !cut {
		t.Error("nothing says that some of it is missing")
	}
	if n > maxDiffs+100 {
		t.Errorf("%d bytes are kept", n)
	}
}

// Nobody can approve what they have not been shown, so a request says when
// some of it is missing.
func TestARequestIsCut(t *testing.T) {
	long := strings.Repeat("x", maxKept+1)
	for name, r := range map[string]driver.Request{
		"command":   {Command: long},
		"directory": {Directory: long},
		"name":      {Name: long},
		"why":       {Why: long},
		"scope":     {Scope: long},
		"input":     {Input: encode(long)},
		"path":      {Files: []driver.File{{Path: "f"}, {Path: long}}},
		"from":      {Files: []driver.File{{Path: "f", From: long}}},
		"diff":      {Files: []driver.File{{Path: "f", Diff: long}, {Path: "g"}}},
	} {
		if got := cleanRequest(r); !got.Cut || len(encode(got)) > maxKept+1000 {
			t.Errorf("%s: %d bytes, cut %v", name, len(encode(got)), got.Cut)
		}
	}
	if whole := cleanRequest(driver.Request{Command: "make", Input: encode("a\x00"), Files: []driver.File{{Path: "f", Diff: "+a"}}}); whole.Cut {
		t.Error("a short one is said to be cut")
	}
}
