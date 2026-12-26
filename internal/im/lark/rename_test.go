package lark

import (
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/lark/larktest"
)

func TestRename(t *testing.T) {
	s, l, _ := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	rename := renames(t, l, a)
	rename("Voltaire", im.Sent, "", "Voltaire")
	publish := "/open-apis/application/v7/applications/" + a.ID + "/publish"
	rename("Voltaire", im.Sent, "", "Voltaire")
	if n := s.Asked(publish); n != 1 {
		t.Errorf("published %d times", n)
	}
	// Until somebody has allowed one name there is no other.
	a.Reviews(true)
	rename("Ada", im.Sent, "", "Voltaire")
	rename("Bea", im.NotNow, "under review", "Voltaire")
	a.Reviews(false)
	rename("Bea", im.Sent, "", "Bea")
	a.Outside()
	rename("Cy", im.Refused, "not created via developer platform", "Bea")
	a.Status(1)
	rename("Cy", im.NotNow, "", "Bea")
}

// Lark has no way to do it, but the user may have done it there.
func TestRenameAtLark(t *testing.T) {
	s, l, _ := served(t)
	rename := renames(t, l, s.Add(larktest.Lark, "Ferney"))
	rename("Ferney", im.Sent, "", "Ferney")
	rename("Ada", im.Refused, "", "Ferney")
}

func renames(t *testing.T, l *Lark, a *larktest.App) func(name string, want im.Outcome, detail, called string) {
	return func(name string, want im.Outcome, detail, called string) {
		t.Helper()
		got := l.Rename(t.Context(), connection(a), name)
		if got.Outcome != want || !strings.Contains(got.Detail, detail) || detail == "" && got.Detail != "" || a.Called() != called {
			t.Errorf("as %s: %+v, and it is called %s", name, got, a.Called())
		}
	}
}
