package agents

import (
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/events"
)

// Whoever goes back goes by this: put together, the pieces are both texts, and only what
// changed is marked.
func TestWhatIsDifferentBetweenTwoTexts(t *testing.T) {
	t.Parallel()
	for _, each := range []struct{ was, now, want string }{
		{"", "New.", "+New."},
		{"I like rain. I am dry.", "I like rain. I am dry.", "I like rain. I am dry."},
		{"I like rain. I am dry. I sleep.", "I like snow. I am dry.", "-I like rain. |+I like snow. |I am dry.|-I sleep."},
		{"我喜欢雨。话不多。\n\n爱睡觉。", "我喜欢雨。话很多。\n\n爱睡觉。早起。", "我喜欢雨。|-话不多。\n\n|+话很多。\n\n|爱睡觉。|+早起。"},
		{"“Go.” I went, 3.5 miles. a.go", "“Go.” I went, 3.5 miles. b.go", "“Go.” I went, 3.5 miles. |-a.go|+b.go"},
	} {
		var got []string
		for _, p := range Pieces(each.was, each.now) {
			mark := ""
			if p.Gone {
				mark = "-"
			} else if p.New {
				mark = "+"
			}
			got = append(got, mark+p.Text)
		}
		if one := strings.Join(got, "|"); one != each.want {
			t.Errorf("%q to %q: %q", each.was, each.now, one)
		}
	}
	if c := Compare(Self{Name: "A", About: "One. Two."}, Self{Name: "A", About: "One. Three."}, 8); c.About != events.ChangedAnew {
		t.Errorf("too much to tell: %+v", c)
	}
}
