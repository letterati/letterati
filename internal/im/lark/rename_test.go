package lark

import (
	"strings"
	"testing"

	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/lark/larktest"
)

func TestRename(t *testing.T) {
	s, l, _ := served(t)
	for _, brand := range []string{larktest.Feishu, larktest.Lark} {
		a := s.Add(brand, "Ferney")
		c := connection(a)
		rename := func(name string, want im.Outcome, detail, called string) {
			t.Helper()
			got := l.Rename(t.Context(), c, name)
			if got.Outcome != want || !strings.Contains(got.Detail, detail) || detail == "" && got.Detail != "" || a.Called() != called {
				t.Errorf("%s as %s: %+v, and it is called %s", brand, name, got, a.Called())
			}
		}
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
}
