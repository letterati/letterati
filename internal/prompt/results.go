package prompt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"text/template"

	"github.com/letterati/letterati/internal/notation"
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
	"ids":   identified,
	"lines": objects,
}

// line is an object of JSON on one line. Written as a value it is one within another.
type line string

// MarshalJSON writes it as it is.
func (l line) MarshalJSON() ([]byte, error) { return []byte(l), nil }

// object writes names and their values in the order they are given. A name that ends in ? is
// left out, without that, where its value is empty. In the place of a name there may be a
// line, which gives all it has.
func object(parts ...any) (line, error) {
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
			continue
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

// Told writes a text to be a value in a line, with the words it has where that is read, and
// Gives a line that is to be a part of another.
func (w words) Told(name string) string { return w.write(name, w) }

// Gives is described at Told.
func (w words) Gives(name string) line { return line(w.write(name, w)) }

// Whom is what the user is called, and On what a platform is, each to be a value.
func (w words) Whom() string { return w.Told("user") }

// On is described at Whom.
func (w words) On(platform string) string { return w.execute("platform", platform) }
