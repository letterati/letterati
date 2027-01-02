package prompt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"text/template"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/memory"
	"github.com/letterati/letterati/internal/notation"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/spacetools"
	"github.com/letterati/letterati/internal/stickers"
)

// What a call is answered with begins with one line of JSON, which text/results.tmpl writes
// with these: names and values are the same whatever language an agent speaks, so that none
// of them is taken for something somebody said to it, and an id is only ever a value. A text
// that is shown to it, such as the output of a command, stands below as it is.
var resultFunctions = template.FuncMap{
	"json":  object,
	"list":  func(all ...any) []any { return append([]any{}, all...) },
	"push":  func(all []any, one any) []any { return append(all, one) },
	"maybe": maybe,
	// path is the whole path of a file in a Space, and colons are what one can begin with.
	"path": func(in, name string) string {
		if name == "" {
			return ""
		}
		return spacetools.Full(in, name)
	},
	"colons": func(names []string) []string {
		out := make([]string, len(names))
		for i, n := range names {
			out[i] = n + ":"
		}
		return out
	},
	"ids":   identified,
	"lines": objects,
	// These are for programs. What has no value is empty, for a name that ends in ?.
	"known": func(kind string, id any) string {
		if maybe(id) == nil {
			return ""
		}
		return identify(kind, id)
	},
	"roomID": func(id uuid.UUID) string {
		if id == uuid.Nil {
			return ""
		}
		return identify("room", rooms.Short(id))
	},
	"pause": func(d time.Duration) string {
		if d == 0 {
			return ""
		}
		return notation.Length(d)
	},
	"account": func(called string) (line, error) {
		name, account := rooms.Account(called)
		return whole("from?", name, "account?", account)
	},
}

// line is an object of JSON on one line. Written as a value it is one within another.
type line string

// MarshalJSON writes it as it is.
func (l line) MarshalJSON() ([]byte, error) { return []byte(l), nil }

// object writes names and their values in the order they are given. A name that ends in ? is
// left out, without that, where its value is empty. In the place of a name there may be a
// line, which gives all it has.
func object(parts ...any) (line, error) { return write(false, parts) }

// whole is an object that has every name: one that ends in ? is null where object leaves it
// out.
func whole(parts ...any) (line, error) { return write(true, parts) }

func write(whole bool, parts []any) (line, error) {
	var all []string
	for len(parts) > 0 {
		first := parts[0]
		parts = parts[1:]
		if l, ok := first.(line); ok {
			if inner := inside(l); inner != "" {
				all = append(all, inner)
			}
			continue
		}
		name, ok := first.(string)
		if !ok || len(parts) == 0 {
			return "", fmt.Errorf("no name, or no value for it: %v", first)
		}
		of := parts[0]
		parts = parts[1:]
		name, optional := strings.CutSuffix(name, "?")
		if optional && maybe(of) == nil {
			if !whole {
				continue
			}
			of = nil
		}
		key, err := encoded(name)
		if err != nil {
			return "", err
		}
		value, err := encoded(of)
		if err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
		all = append(all, key+":"+value)
	}
	return line("{" + strings.Join(all, ",") + "}"), nil
}

func inside(l line) string {
	return strings.TrimSuffix(strings.TrimPrefix(string(l), "{"), "}")
}

// encoded leaves <, > and & as they are: an agent may have to write them back.
func encoded(value any) (string, error) {
	if v := reflect.ValueOf(value); v.Kind() == reflect.Slice && v.IsNil() {
		return "[]", nil
	}
	var b bytes.Buffer
	to := json.NewEncoder(&b)
	to.SetEscapeHTML(false)
	err := to.Encode(value)
	return strings.TrimSuffix(b.String(), "\n"), err
}

// maybe is a value, or null in the place of an empty one.
func maybe(value any) any {
	v := reflect.ValueOf(value)
	if !v.IsValid() || v.IsZero() || v.Kind() == reflect.Slice && v.Len() == 0 {
		return nil
	}
	return value
}

// identified are ids with their kind.
func identified(kind string, all any) []string {
	v := reflect.ValueOf(all)
	out := make([]string, v.Len())
	for i := range out {
		out[i] = identify(kind, v.Index(i).Interface())
	}
	return out
}

func identify(kind string, id any) string { return notation.ID(kind, fmt.Sprint(id)) }

// objects are lines that were written before.
func objects(all []string) []line {
	out := make([]line, len(all))
	for i, one := range all {
		out[i] = line(one)
	}
	return out
}

// with adds what one line has to the first of an answer, which stands before all else.
func with(answer, more string) string {
	first, rest, below := strings.Cut(answer, "\n")
	whole, err := object(line(first), line(more))
	if err != nil || !strings.HasPrefix(first, "{") {
		return answer + "\n" + more
	}
	if !below {
		return string(whole)
	}
	return string(whole) + "\n" + rest
}

// Data is what a call was answered with, of a voice that speaks to a program, as the object
// that this is given: the first line, and in it as "text" what stands below that, if anything.
// failed says that it is why nothing was done, which then has nothing without a value.
func Data(answer string) (value json.RawMessage, failed bool, err error) {
	first, rest, below := strings.Cut(answer, "\n")
	in := json.NewDecoder(strings.NewReader(first))
	if _, err := in.Token(); err != nil {
		return nil, false, fmt.Errorf("an answer for a program: %w", err)
	}
	var all []any
	for in.More() {
		name, err := in.Token()
		if err != nil {
			return nil, false, fmt.Errorf("an answer for a program: %w", err)
		}
		var of json.RawMessage
		if err := in.Decode(&of); err != nil {
			return nil, false, fmt.Errorf("an answer for a program: %w", err)
		}
		all, failed = append(all, name, of), failed || name == "error"
	}
	var parts []any
	for i := 0; i < len(all); i += 2 {
		// Advice on what is done is for a model.
		if of, _ := all[i+1].(json.RawMessage); failed && string(of) == "null" || !failed && all[i] == "hint" {
			continue
		}
		parts = append(parts, all[i], all[i+1])
	}
	if below {
		parts = append(parts, "text", rest)
	}
	out, err := object(parts...)
	return json.RawMessage(out), failed, err
}

// Told writes a text to be a value in a line, with the words it has where that is read, and
// Gives a line that is to be a part of another.
func (w words) Told(name string) string { return w.write(name, w) }

// Gives is described at Told.
func (w words) Gives(name string) line { return line(w.write(name, w)) }

// Telling speaks of something that happened in a room, Remembering of something that was found
// in the past, Sticking of one in the library and Listing of a room among others.
func (w words) Telling(l rooms.Line) words {
	w.Line = l
	return w
}

// Remembering is described at Telling.
func (w words) Remembering(p memory.Past) words {
	w.Memory.Found.Entries = []memory.Past{p}
	return w
}

// Sticking is described at Telling.
func (w words) Sticking(i stickers.Item) words {
	w.Stickers.Item, w.Stickers.Use = i, w.Stickers.Uses[i.ID]
	return w
}

// Listing is described at Telling.
func (w words) Listing(r rooms.Listed) words {
	w.Room.Room = r
	return w
}

// GivenRooms are rooms for a program, each by the text of that name.
func (w words) GivenRooms(all []rooms.Listed, name string) []line {
	out := make([]line, len(all))
	for i, r := range all {
		out[i] = w.Listing(r).Gives(name)
	}
	return out
}

// GivenFiles are files for a program, and those that were not fetched, which have no id.
func (w words) GivenFiles(files []events.File, named []events.NamedFile) []line {
	out := []line{}
	add := func(f events.File) {
		w.Files = []events.File{f}
		out = append(out, w.Gives("given_file"))
	}
	for _, f := range files {
		add(f)
	}
	for _, n := range named {
		f := events.File{Name: n.Name}
		if n.Sticker {
			f.Sticker = &events.Sticker{Emoji: n.Emoji}
		}
		add(f)
	}
	return out
}

// Change is what changed in a room, in words.
func (w words) Change() string { return w.execute("change", w.Line) }

// Whom is what the user is called, and On what a platform is, each to be a value.
func (w words) Whom() string { return w.Told("user") }

// On is described at Whom.
func (w words) On(platform string) string { return w.execute("platform", platform) }
