package wake

import (
	"encoding/json"
	"slices"
	"strconv"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/notation"
	"github.com/letterati/letterati/internal/prompt"
)

// misused finds what is wrong with the arguments of a call, by what the model was told of
// the tool, so that it can be told that. Without this a parameter that the tool does not
// have would pass unseen, and the call do something else than was meant: edit_file with
// old_string for old_text would make a new file. One that is not given at all is for the
// tool to judge.
func (w *wake) misused(c llm.ToolCall) (prompt.Misused, bool) {
	i := slices.IndexFunc(w.tools, func(t llm.Tool) bool { return t.Name == c.Name })
	if i < 0 {
		return prompt.Misused{}, false
	}
	var given map[string]json.RawMessage
	if c.Raw != "" || len(c.Args) > 0 && json.Unmarshal(c.Args, &given) != nil {
		return prompt.Misused{NoObject: true}, true
	}
	var takes fields
	if json.Unmarshal(w.tools[i].Parameters, &takes) != nil {
		return prompt.Misused{}, false
	}
	wrong := prompt.Misused{}
	takes.check("", given, &wrong)
	slices.Sort(wrong.Unknown)
	return wrong, len(wrong.Unknown)+len(wrong.Expected) > 0
}

// fields are the parameters of a tool, or what each of a list has that is one of them.
type fields struct {
	Properties map[string]struct {
		Type  json.RawMessage `json:"type"`
		Items fields          `json:"items"`
	} `json:"properties"`
	// Required are all that there are: what may be left out takes null.
	Required []string `json:"required"`
}

// check adds what is wrong with an object. Within a list its names have that of the list
// before them, as in models.effort.
func (f fields) check(within string, given map[string]json.RawMessage, wrong *prompt.Misused) {
	for name, value := range given {
		p, is := f.Properties[name]
		if !is {
			// Models fill in what they have no use for, which changes nothing.
			if slices.Contains([]string{`null`, `false`, `""`, `[]`, `{}`}, string(value)) || slices.Contains(wrong.Unknown, within+name) {
				continue
			}
			wrong.Unknown, wrong.Allowed = append(wrong.Unknown, within+name), nil
			for _, one := range f.Required {
				wrong.Allowed = append(wrong.Allowed, within+one)
			}
			continue
		}
		if !fits(name, value, p.Type) {
			if wrong.Expected == nil {
				wrong.Expected = map[string]json.RawMessage{}
			}
			wrong.Expected[within+name] = p.Type
			continue
		}
		var all []map[string]json.RawMessage
		if len(p.Items.Properties) > 0 && json.Unmarshal(value, &all) == nil {
			for _, one := range all {
				p.Items.check(within+name+".", one, wrong)
			}
		}
	}
}

// fits reports whether a value is of a type that a parameter has. The tools read more than
// they say they take: null is as good as nothing, a text stands for a list of one, and an id
// may be a number as well as a text.
func fits(name string, value, kind json.RawMessage) bool {
	var one string
	var kinds []string
	if json.Unmarshal(kind, &one) == nil {
		kinds = []string{one}
	} else if json.Unmarshal(kind, &kinds) != nil {
		return true // a function for programs, whose types nobody was told
	}
	has := func(k string) bool { return slices.Contains(kinds, k) }
	switch value[0] {
	case 'n':
		return true
	case '"':
		return has("string") || has("array") || notation.Takes(name)
	case '[':
		return has("array")
	case '{':
		return has("object")
	case 't', 'f':
		return has("boolean")
	}
	_, err := strconv.ParseInt(string(value), 10, 64)
	return has("integer") && err == nil || notation.Takes(name)
}
