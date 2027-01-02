package memory

import (
	"reflect"
	"testing"
)

func TestHowAMemoryHasChanged(t *testing.T) {
	const long = "- likes long walks by the sea\n- has a cat\n"
	for name, c := range map[string]struct {
		was, now string
		want     Changed
	}{
		"nothing":       {long, long, Changed{}},
		"another order": {"a\nb\n\n", "b\na", Changed{}},
		"one line":      {long + "- Oslo", "- Rome\n" + long, Changed{Gone: []string{"- Oslo"}, Come: []string{"- Rome"}}},
		"one of two":    {long + "- Oslo\n- Oslo", long + "- Oslo", Changed{Gone: []string{"- Oslo"}}},
		"most of it":    {"- Oslo\n- cat", "- Rome\n- cat", Changed{Gone: []string{"- Oslo"}, Come: []string{"- Rome"}, Whole: "- Rome\n- cat"}},
		"the first":     {"", "- Rome", Changed{Come: []string{"- Rome"}, Whole: "- Rome"}},
		"all of it":     {"- Rome", "", Changed{Blank: true}},
	} {
		if got := changed("", c.was, c.now); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
