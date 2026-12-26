package lark

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/events"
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

// An avatar is handed in first and then published with the settings, and what the
// platform does not want is said.
func TestSetAvatar(t *testing.T) {
	s, l, _ := served(t)
	a := s.Add(larktest.Feishu, "Ferney")
	give := func(what string, want im.Outcome, detail, shown string) {
		t.Helper()
		content := "\xff\xd8" + what
		got := l.SetAvatar(t.Context(), connection(a), im.Upload{File: events.File{Name: "avatar.jpg", Type: "image/jpeg", Size: int64(len(content))}, Open: func(context.Context) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(content)), nil
		}})
		if got.Outcome != want || !strings.Contains(got.Detail, detail) || detail == "" && got.Detail != "" || strings.TrimPrefix(a.Avatar(), "\xff\xd8") != shown {
			t.Errorf("%s: %+v, and %q is shown", what, got, a.Avatar())
		}
	}
	give("one", im.Sent, "", "one")
	if a.Called() != "Ferney" {
		t.Errorf("it is called %q", a.Called())
	}
	a.Reviews(true)
	give("two", im.Sent, "", "one")
	give("three", im.NotNow, "under review", "one")
	a.Reviews(false)
	give("three", im.Sent, "", "three")
	a.Outside()
	give("four", im.Refused, "not created via developer platform", "three")
	a = s.Add(larktest.Lark, "Ferney")
	give("one", im.Refused, "", "")
	if n := s.Asked("/open-apis/application/v7/app_avatar/upload"); n != 5 {
		t.Errorf("%d were handed in", n)
	}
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
