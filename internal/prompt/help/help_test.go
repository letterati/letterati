package help

import (
	"slices"
	"strings"
	"testing"
)

// TestEveryLanguage: each text is there in each language, and can be written.
func TestEveryLanguage(t *testing.T) {
	names := func(language string) []string {
		var out []string
		for _, one := range texts[language].Templates() {
			if one.Name() != language && !strings.HasSuffix(one.Name(), ".tmpl") {
				out = append(out, one.Name())
			}
		}
		slices.Sort(out)
		return out
	}
	about := struct {
		Path, Agent, Name, Detail string
		MaxEvent, MaxWaiting      int
		MaxDrawPrompt             int
		MaxReferences             int
		File                      File
	}{Path: "/bin/letterati", Name: "event", Detail: "x"}
	first := names(Languages[0])
	for _, l := range Languages {
		if got := names(l); !slices.Equal(got, first) {
			t.Errorf("%s has %q, %s has %q", l, got, Languages[0], first)
		}
		for _, name := range first {
			for _, about.Agent = range []string{"", "Ada"} {
				if s := Say(l, name, about); strings.TrimSpace(s) == "" || strings.Contains(s, "<no value>") {
					t.Errorf("%s in %s is %q", name, l, s)
				}
			}
		}
	}
	if Say("xx", "away", about) != Say("en", "away", about) {
		t.Error("an unknown language is not English")
	}
}
