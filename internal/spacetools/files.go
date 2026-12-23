package spacetools

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/letterati/letterati/internal/space"
)

const (
	// maxPage is how much of a file a result holds, in characters, and maxLine
	// how much of one line.
	maxPage = 5_200
	maxLine = 1_500
	// maxScan is how far into a file read_file looks for a line, in bytes.
	maxScan = 64 << 20
	// maxEdit is the largest file edit_file changes.
	maxEdit = 4 << 20
	// sniffed is how much of a file tells what is in it.
	sniffed = 8 << 10
)

// File is a file, or what a call read or wrote of it.
type File struct {
	Path string
	Size int64
	// Kind is what a file that is no text seems to be.
	Kind string
	// Text are the lines from First to Last with their numbers. Next is where
	// to read on; 0 at the end. Cut says that a line is not shown whole.
	Text              string
	First, Last, Next int
	Cut               bool
	// Lines is how many there are.
	Lines int
	// Times is how often the text to replace occurs.
	Times int
}

func (t *Tools) read(ctx context.Context, c Call, a args) (Result, error) {
	if strings.TrimSpace(a.Path) == "" {
		return Result{}, no(Result{Say: "file_no_path"})
	}
	if a.StartLine < 0 || a.Lines < 0 {
		return Result{}, no(Result{Say: "bad_arguments"})
	}
	h, err := t.at(ctx, c, a.Space)
	if err != nil {
		return Result{}, err
	}
	reading, over := within(ctx, moveWithin)
	defer over()
	lost := func(err error) (Result, error) { return Result{}, h.refused(reading, err, "space_away") }
	f, r, err := h.OpenFile(reading, h.id, a.Path, 0, 0)
	if errors.Is(err, space.ErrMissing) {
		return Result{}, no(Result{Say: "file_missing", Space: h.name, File: File{Path: cut(space.Clean(a.Path), 300)}})
	}
	if err != nil {
		return lost(err)
	}
	defer func() { _ = r.Close() }()
	file := File{Path: f.Path, Size: f.Size}
	in := bufio.NewReaderSize(r, 64<<10)
	first, err := in.Peek(sniffed)
	if err != nil && !errors.Is(err, io.EOF) {
		return lost(err)
	}
	switch {
	case len(first) == 0:
		return Result{Say: "file_empty", Space: h.name, File: file}, nil
	case !isText(first):
		file.Kind = http.DetectContentType(first)
		return Result{}, no(Result{Say: "file_binary", Space: h.name, File: file})
	}
	res, err := page(in, file, max(a.StartLine, 1), a.Lines)
	if err != nil {
		if _, ok := errors.AsType[refusal](err); ok {
			return Result{}, err
		}
		return lost(err)
	}
	res.Space = h.name
	return res, nil
}

// isText reports whether the beginning of a file reads as text.
func isText(b []byte) bool {
	if bytes.IndexByte(b, 0) >= 0 {
		return false
	}
	if len(b) == sniffed {
		// The last character may go on behind it.
		for i := 1; i < utf8.UTFMax; i++ {
			if utf8.RuneStart(b[len(b)-i]) {
				if !utf8.FullRune(b[len(b)-i:]) {
					b = b[:len(b)-i]
				}
				break
			}
		}
	}
	return utf8.Valid(b)
}

// page reads the lines from start on: at most count, or as many as fit when
// that is 0.
func page(in *bufio.Reader, f File, start, count int) (Result, error) {
	f.First = start
	var out strings.Builder
	size, scanned := 0, 0
	for n := 1; ; n++ {
		if _, err := in.Peek(1); errors.Is(err, io.EOF) {
			f.Lines = n - 1
			if f.Last == 0 {
				return Result{}, no(Result{Say: "file_no_line", File: f})
			}
			break
		}
		line, took, whole, err := readLine(in)
		if err != nil {
			return Result{}, err
		}
		if scanned += took; scanned > maxScan {
			f.Lines = n
			return Result{}, no(Result{Say: "file_too_far", File: f})
		}
		if n < start {
			continue
		}
		entry := fmt.Sprintf("%d\t%s\n", n, line)
		size += utf8.RuneCountInString(entry)
		if f.Last > 0 && (size > maxPage || count > 0 && n-start == count) {
			f.Next = n
			break
		}
		out.WriteString(entry)
		f.Last, f.Cut = n, f.Cut || !whole
	}
	f.Text = strings.TrimSuffix(out.String(), "\n")
	return Result{Say: "file_page", File: f}, nil
}

// readLine reads one line without its end, and says how many bytes it took and
// whether the line is whole: of a long one it keeps the beginning.
func readLine(in *bufio.Reader) (line string, took int, whole bool, err error) {
	var kept []byte
	for {
		part, err := in.ReadSlice('\n')
		took += len(part)
		if room := maxLine*utf8.UTFMax - len(kept); room > 0 {
			kept = append(kept, part[:min(len(part), room)]...)
		}
		if errors.Is(err, bufio.ErrBufferFull) && took <= maxScan {
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
			return "", took, false, err
		}
		line := strings.TrimSuffix(space.Clean(string(kept)), "\n")
		if r := []rune(line); len(r) > maxLine {
			return string(r[:maxLine]) + "…", took, false, nil
		}
		return line, took, true, nil
	}
}

func (t *Tools) edit(ctx context.Context, c Call, a args) (Result, error) {
	switch {
	case strings.TrimSpace(a.Path) == "":
		return Result{}, no(Result{Say: "file_no_path"})
	case a.Old != "" && a.Old == a.New:
		return Result{}, no(Result{Say: "edit_same"})
	case len(a.New) > maxEdit:
		return Result{}, no(Result{Say: "edit_too_large", File: File{Path: cut(space.Clean(a.Path), 300), Size: maxEdit}})
	}
	h, err := t.at(ctx, c, a.Space)
	if err != nil {
		return Result{}, err
	}
	moving, over := within(ctx, moveWithin)
	defer over()
	file := File{Path: cut(space.Clean(a.Path), 300)}
	if a.Old == "" {
		f, err := h.WriteFile(moving, h.id, a.Path, []byte(a.New), 0, true)
		if errors.Is(err, space.ErrFileExists) {
			return Result{}, no(Result{Say: "edit_exists", Space: h.name, File: file})
		}
		if err != nil {
			return Result{}, h.refused(moving, err, "edit_uncertain")
		}
		return Result{Say: "edit_created", Space: h.name, File: File{Path: f.Path, Lines: lines(a.New)}}, nil
	}

	f, r, err := h.OpenFile(moving, h.id, a.Path, 0, 0)
	if errors.Is(err, space.ErrMissing) {
		return Result{}, no(Result{Say: "file_missing", Space: h.name, File: file})
	}
	if err != nil {
		return Result{}, h.refused(moving, err, "space_away")
	}
	defer func() { _ = r.Close() }()
	data, err := io.ReadAll(io.LimitReader(r, maxEdit+1))
	if err != nil {
		return Result{}, h.refused(moving, err, "space_away")
	}
	file.Path = f.Path
	if len(data) > maxEdit {
		file.Size = maxEdit
		return Result{}, no(Result{Say: "edit_too_large", Space: h.name, File: file})
	}
	if !isText(data[:min(len(data), sniffed)]) {
		file.Size, file.Kind = f.Size, http.DetectContentType(data)
		return Result{}, no(Result{Say: "file_binary", Space: h.name, File: file})
	}
	at, times := find(data, []byte(a.Old))
	file.Times = times
	switch {
	case times == 0:
		return Result{}, no(Result{Say: "edit_not_found", Space: h.name, File: file})
	case times > 1:
		return Result{}, no(Result{Say: "edit_ambiguous", Space: h.name, File: file})
	}
	changed := bytes.Join([][]byte{data[:at], []byte(a.New), data[at+len(a.Old):]}, nil)
	if _, err := h.WriteFile(moving, h.id, a.Path, changed, 0, false); err != nil {
		return Result{}, h.refused(moving, err, "edit_uncertain")
	}
	file.First = bytes.Count(data[:at], []byte("\n")) + 1
	file.Last = file.First + max(lines(a.New), 1) - 1
	return Result{Say: "edit_saved", Space: h.name, File: file}, nil
}

// find returns where part first is in data and how often it occurs, those that
// overlap among them: each could be the one that is meant.
func find(data, part []byte) (at, n int) {
	at = -1
	for from := 0; ; {
		i := bytes.Index(data[from:], part)
		if i < 0 {
			return at, n
		}
		if n++; n == 1 {
			at = from + i
		}
		from += i + 1
	}
}

func lines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(strings.TrimSuffix(s, "\n"), "\n") + 1
}
