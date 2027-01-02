package spacetools

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/drive"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/timeline"
)

const (
	// maxPage is how much of a file a result holds, in characters, and maxLine
	// how much of one line. It is more than of an output: an agent that opens a
	// file wants what is in it, and reads on where a page ends, so shorter
	// pages show it no less and only take more steps.
	maxPage = 20_000
	maxLine = 1_500
	// maxScan is how far into a file read_file looks for a line, in bytes.
	maxScan = 64 << 20
	// maxEdit is the largest file edit_file changes.
	maxEdit = 4 << 20
	// maxPicture is the largest picture read_file shows.
	maxPicture = 50 << 20
	// sniffed is how much of a file tells what is in it.
	sniffed = 8 << 10
)

// File is a file, or what a call read or wrote of it.
type File struct {
	Path string
	Size int64
	// Kind is what a file that is no text seems to be, where that is known.
	Kind string
	// Text are the lines from First to Last, with their numbers but for a program. Next is where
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
	if a.StartLine < 0 {
		return Result{}, no(Result{Say: "negative", Field: "start_line"})
	}
	if a.Lines < 0 {
		return Result{}, no(Result{Say: "negative", Field: "lines"})
	}
	h, name, err := t.place(ctx, c, a.Path, "path")
	if err != nil {
		return Result{}, err
	}
	if strings.TrimSpace(name) == "" {
		name = "."
	}
	reading, done := within(ctx, moveWithin)
	defer done()
	lost := func(err error) (Result, error) { return Result{}, h.refused(reading, err, "space_away") }
	f, r, err := h.open(reading, name)
	if errors.Is(err, space.ErrMissing) {
		return Result{}, no(Result{Say: "file_missing", Space: h.called(), File: File{Path: cut(space.Clean(name), 300)}})
	}
	_, odd := errors.AsType[*space.InvalidError](err)
	if _, is := errors.AsType[*drive.DirectoryError](err); is || odd {
		// What is no file may be a directory, and otherwise it is as it was said.
		res, listing := directory(reading, h, name, c, a)
		if _, no := errors.AsType[refusal](listing); no || listing == nil {
			return res, listing
		}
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
	if kind := http.DetectContentType(first); !isText(first) && files.Picture(kind) {
		file.Kind = kind
		res, err := t.look(reading, h, file, in)
		res.Seen = seen(h, f.Path, false)
		return res, err
	}
	res, err := readText(in, file, a.StartLine, a.Lines, c.Code)
	if no, ok := errors.AsType[refusal](err); ok {
		no.Space = h.called()
		return Result{}, no
	}
	if err != nil {
		return lost(err)
	}
	res.Space, res.Seen = h.called(), seen(h, f.Path, false)
	return res, nil
}

// ReadAttachment reads lines of a text that was sent in a conversation, as read_file does of
// one in a Space, and needs no Space for it. Whoever calls it has asked whether the agent may
// have the file. start is the first line, or 0, and count how many, or 0 for as many as fit;
// code says that a program reads it.
func ReadAttachment(ctx context.Context, store *files.Store, f events.File, start, count int, code bool) (Result, error) {
	told := func(r Result) Result {
		r.Files = []events.File{f}
		return r
	}
	if start < 0 {
		return Result{Say: "negative", Field: "start_line", Refused: true}, nil
	}
	if count < 0 {
		return Result{Say: "negative", Field: "lines", Refused: true}, nil
	}
	reading, over := within(ctx, moveWithin)
	defer over()
	body, err := store.Open(reading, f.ID)
	var res Result
	if err == nil {
		defer func() { _ = body.Close() }()
		res, err = readText(bufio.NewReaderSize(body, 64<<10), File{Size: f.Size}, start, count, code)
	}
	if no, ok := errors.AsType[refusal](err); ok {
		no.Refused = true
		return told(no.Result), nil
	}
	if err != nil && ctx.Err() == nil {
		store.Log.Error("a file that an agent wants to read cannot be had", "file", f.ID, "err", err)
		return told(Result{Say: "file_storage", Refused: true}), nil
	}
	return told(res), err
}

// begun is how many characters there are of a text that is too long for Begin: enough to see
// what it is and how it is laid out.
const begun = 500

// Begin reads a text that was sent in a conversation for an agent that did not ask for it: all
// of it when it has at most so many characters, and otherwise how it begins. It is nil for a
// file that is no text, or has nothing in it.
func Begin(ctx context.Context, store *files.Store, f events.File, most int) (*timeline.FileText, error) {
	body, err := store.Open(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	in := bufio.NewReaderSize(body, 64<<10)
	first, err := in.Peek(sniffed)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(first) == 0 || !isText(first) {
		return nil, nil
	}
	room := max(most, begun) * utf8.UTFMax
	kept, err := io.ReadAll(io.LimitReader(in, int64(room)+1))
	if err != nil {
		return nil, err
	}
	text := strings.TrimSuffix(space.Clean(string(kept)), "\n")
	// A few words are there in full, even where there is no room for more.
	if r := []rune(text); len(kept) > room || len(r) > max(most, begun) {
		return &timeline.FileText{Text: string(r[:begun]) + "…", Lines: ends(kept, in), Shown: begun}, nil
	}
	return &timeline.FileText{Text: text, Lines: strings.Count(text, "\n") + 1}, nil
}

// ends counts the lines of a file, of which the beginning was read before; 0 when it is too
// long, or the rest of it cannot be had.
func ends(read []byte, rest io.Reader) int {
	n, scanned := 0, 0
	part := make([]byte, 64<<10)
	for over := false; ; {
		n, scanned = n+bytes.Count(read, []byte("\n")), scanned+len(read)
		if len(read) > 0 {
			over = bytes.HasSuffix(read, []byte("\n"))
		}
		took, err := rest.Read(part)
		switch read = part[:took]; {
		case took > 0 && scanned < maxScan: // what came with an error counts, which comes again
		case errors.Is(err, io.EOF) && over:
			return n
		case errors.Is(err, io.EOF):
			return n + 1
		case err != nil || scanned >= maxScan:
			return 0
		}
	}
}

// readText reads lines of a file, wherever it is, and refuses one that is no text.
func readText(in *bufio.Reader, f File, start, count int, code bool) (Result, error) {
	first, err := in.Peek(sniffed)
	switch {
	case err != nil && !errors.Is(err, io.EOF):
		return Result{}, err
	case len(first) == 0:
		return Result{Say: "file_empty", File: f}, nil
	case !isText(first):
		f.Kind = kindOf(first)
		return Result{}, no(Result{Say: "file_binary", File: f})
	}
	return page(in, f, max(start, 1), count, code)
}

// kindOf is what a file that is no UTF-8 text seems to be; empty when all that is known is
// that. What goes by its first bytes takes a text in any other encoding for one in UTF-8.
func kindOf(b []byte) string {
	if kind := http.DetectContentType(b); !strings.HasPrefix(kind, "text/") {
		return kind
	}
	return ""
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
// that is 0. A program is given them as they are, without numbers.
func page(in *bufio.Reader, f File, start, count int, code bool) (Result, error) {
	most, long := maxPage, maxLine
	if code {
		most, long = codeText, codeText
	}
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
		line, took, whole, err := readLine(in, long)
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
		entry := line + "\n"
		if !code {
			entry = strconv.Itoa(n) + "\t" + entry
		}
		size += utf8.RuneCountInString(entry)
		if f.Last > 0 && (size > most || count > 0 && n-start == count) {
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
// whether the line is whole: of a long one it keeps the beginning, so many characters.
func readLine(in *bufio.Reader, most int) (line string, took int, whole bool, err error) {
	var kept []byte
	for {
		part, err := in.ReadSlice('\n')
		took += len(part)
		if room := most*utf8.UTFMax - len(kept); room > 0 {
			kept = append(kept, part[:min(len(part), room)]...)
		}
		if errors.Is(err, bufio.ErrBufferFull) && took <= maxScan {
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
			return "", took, false, err
		}
		line := strings.TrimSuffix(space.Clean(string(kept)), "\n")
		if r := []rune(line); len(r) > most {
			return string(r[:most]) + "…", took, false, nil
		}
		return line, took, true, nil
	}
}

func (t *Tools) edit(ctx context.Context, c Call, a args) (Result, error) {
	switch {
	case a.Old != "" && a.Old == a.New:
		return Result{}, no(Result{Say: "edit_same"})
	case len(a.New) > maxEdit:
		return Result{}, no(Result{Say: "edit_too_large", File: File{Path: cut(space.Clean(a.Path), 300), Size: maxEdit}})
	}
	h, name, err := t.place(ctx, c, a.Path, "path")
	if err != nil {
		return Result{}, err
	}
	if strings.TrimSpace(name) == "" {
		return Result{}, no(Result{Say: "file_no_path", Field: "path"})
	}
	moving, done := within(ctx, moveWithin)
	defer done()
	file := File{Path: cut(space.Clean(name), 300)}
	if a.Old == "" {
		f, later, err := h.put(moving, c, name, strings.NewReader(a.New), fresh)
		if errors.Is(err, space.ErrFileExists) {
			return Result{}, no(Result{Say: "edit_exists", Space: h.called(), File: file})
		}
		if err != nil {
			return Result{}, h.refused(moving, err, "edit_uncertain")
		}
		return Result{Say: "edit_created", Space: h.called(), File: File{Path: f.Path, Lines: lines(a.New)}, Seen: seen(h, f.Path, true), later: later}, nil
	}

	f, r, err := h.open(moving, name)
	if errors.Is(err, space.ErrMissing) {
		return Result{}, no(Result{Say: "file_missing", Space: h.called(), File: file})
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
		return Result{}, no(Result{Say: "edit_too_large", Space: h.called(), File: file})
	}
	if !isText(data[:min(len(data), sniffed)]) {
		file.Size, file.Kind = f.Size, kindOf(data)
		return Result{}, no(Result{Say: "file_binary", Space: h.called(), File: file})
	}
	at, times := find(data, []byte(a.Old))
	file.Times = times
	switch {
	case times == 0:
		return Result{}, no(Result{Say: "edit_not_found", Space: h.called(), File: file})
	case times > 1:
		return Result{}, no(Result{Say: "edit_ambiguous", Space: h.called(), File: file})
	}
	changed := bytes.Join([][]byte{data[:at], []byte(a.New), data[at+len(a.Old):]}, nil)
	_, later, err := h.put(moving, c, name, bytes.NewReader(changed), opened)
	if err != nil {
		return Result{}, h.refused(moving, err, "edit_uncertain")
	}
	file.First = bytes.Count(data[:at], []byte("\n")) + 1
	file.Last = file.First + max(lines(a.New), 1) - 1
	return Result{Say: "edit_saved", Space: h.called(), File: file, Seen: seen(h, f.Path, true), later: later}, nil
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

// look shows a picture. The core keeps it as it is now, until Settle writes down
// that the agent was shown it.
func (t *Tools) look(ctx context.Context, h where, f File, in io.Reader) (Result, error) {
	shut := no(Result{Say: "file_picture_shut", Space: h.called(), File: f})
	if f.Size > maxPicture {
		return Result{}, shut
	}
	kept, err := t.Files.Take(ctx, path.Base(f.Path), -1, io.LimitReader(in, maxPicture+1))
	if errors.Is(err, files.ErrTooBig) || err == nil && (kept.Size > maxPicture || kept.Copy == "") {
		return Result{}, shut
	}
	if errors.Is(err, files.ErrStorage) && ctx.Err() == nil {
		return Result{}, t.storage(err, f.Path)
	}
	if err != nil {
		return Result{}, h.refused(ctx, err, "space_away")
	}
	return Result{Say: "file_picture", Space: h.called(), File: f, Files: []events.File{kept}}, nil
}

func (t *Tools) storage(err error, at string) error {
	t.Log.Error("the file storage does not work", "err", err)
	return no(Result{Say: "file_storage", File: File{Path: at}})
}

// Send keeps files out of a Space or the Drive as they are now, for a message that is still to
// be said, and returns their ids in the same order. When one of them cannot be
// had, it returns none, and what to tell the agent. As with Do, the machine is
// asked without a transaction; whatever comes of the message, files that end up
// in none are cleared away.
func (t *Tools) Send(ctx context.Context, c Call, paths []string) ([]uuid.UUID, Result, error) {
	ids, err := t.send(ctx, c, paths)
	if r, ok := errors.AsType[refusal](err); ok {
		r.Refused = true
		return nil, told(r.Result), nil
	}
	return ids, Result{}, err
}

func (t *Tools) send(ctx context.Context, c Call, paths []string) ([]uuid.UUID, error) {
	if len(paths) > events.MaxFiles {
		return nil, no(Result{Say: "files_many"})
	}
	var ids []uuid.UUID
	for _, p := range paths {
		h, name, err := t.place(ctx, c, p, "files")
		if err != nil {
			return nil, err
		}
		f, err := t.sendOne(ctx, h, name)
		if err != nil {
			return nil, err
		}
		ids = append(ids, f.ID)
	}
	return ids, nil
}

func (t *Tools) sendOne(ctx context.Context, h where, asked string) (events.File, error) {
	ctx, through, stop := space.Moving(ctx, moveWithin, errNoAnswer)
	defer stop()
	kept, res, err := Fetch(ctx, t.Files, asked, func(ctx context.Context) (space.File, io.ReadCloser, error) {
		return h.open(ctx, asked)
	}, through)
	if err != nil {
		return events.File{}, h.refused(ctx, err, "space_away")
	}
	if res.Refused {
		res.Space = h.called()
		return events.File{}, refusal{res}
	}
	return kept, nil
}

// Fetch keeps a file for a message, as it is now, out of a Space where open opens
// it. When that file cannot be sent, the result is Refused and says why; an error
// is anything else that went wrong. through is what is read through, as
// space.Moving has it.
func Fetch(ctx context.Context, store *files.Store, asked string, open func(context.Context) (space.File, io.ReadCloser, error), through func(io.Reader) io.Reader) (events.File, Result, error) {
	refuse := func(say string, f File, reason string) (events.File, Result, error) {
		return events.File{}, Result{Say: say, Refused: true, File: f, Reason: reason}, nil
	}
	if strings.TrimSpace(asked) == "" {
		return refuse("file_no_path", File{}, "")
	}
	file := File{Path: cut(space.Clean(asked), 300)}
	f, body, err := open(ctx)
	var kept events.File
	if err == nil {
		defer func() { _ = body.Close() }()
		file.Path = f.Path
		// How long it is said to be need not be so: what comes counts.
		kept, err = store.Take(ctx, path.Base(strings.TrimRight(asked, "/")), -1, through(body))
	}
	bad, refused := errors.AsType[*space.InvalidError](err)
	switch {
	case err == nil:
		return kept, Result{}, nil
	case errors.Is(err, space.ErrMissing):
		return refuse("file_missing", file, "")
	case errors.Is(err, space.ErrOutside):
		return refuse("file_outside", file, "")
	case errors.Is(err, files.ErrTooBig):
		file.Size = store.Max
		return refuse("file_too_big", file, "")
	case errors.Is(err, files.ErrStorage) && ctx.Err() == nil:
		store.Log.Error("the file storage does not work", "err", err)
		return refuse("file_storage", file, "")
	case refused:
		return refuse("file_refused", file, bad.Reason)
	}
	return events.File{}, Result{}, err
}

// save puts an attachment, a file that was sent to the agent, into a Space or the Drive.
func (t *Tools) save(ctx context.Context, c Call, a args) (Result, error) {
	var f events.File
	var err error
	if c.Within != "" {
		f, err = t.Files.In(ctx, t.Pool, c.Conversation, c.Agent, int64(a.File))
	} else {
		f, err = t.Files.For(ctx, t.Pool, c.Agent, int64(a.File))
	}
	if errors.Is(err, files.ErrNone) {
		return Result{}, no(Result{Say: "file_unknown", Files: []events.File{{Number: int64(a.File)}}})
	}
	if err != nil {
		return Result{}, err
	}
	h, to, err := t.place(ctx, c, a.Path, "path")
	if err != nil {
		return Result{}, err
	}
	to = into(to, f.Name)
	ctx, through, stop := space.Moving(ctx, moveWithin, errNoAnswer)
	defer stop()
	body, err := t.Files.Open(ctx, f.ID)
	if errors.Is(err, files.ErrNone) || errors.Is(err, files.ErrStorage) && ctx.Err() == nil {
		return Result{}, t.storage(err, "")
	}
	if err != nil {
		return Result{}, h.refused(ctx, err, "space_away")
	}
	defer func() { _ = body.Close() }()
	made, later, err := h.put(ctx, c, to, through(body), over(a.Replace))
	switch {
	case err == nil:
		return Result{Say: "file_saved", Space: h.called(), File: File{Path: made.Path}, Files: []events.File{f}, Seen: seen(h, made.Path, true), later: later}, nil
	case errors.Is(err, space.ErrFileExists):
		return Result{}, no(Result{Say: "file_there", Space: h.called(), File: File{Path: cut(space.Clean(to), 300)}})
	case errors.Is(err, files.ErrStorage) && ctx.Err() == nil:
		return Result{}, t.storage(err, "")
	}
	return Result{}, h.refused(ctx, err, "edit_uncertain")
}
