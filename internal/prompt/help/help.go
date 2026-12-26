// Package help holds what the command `letterati` says by itself in a Space, in
// each of the Web UI's languages: how it is used, and what is wrong when it could
// not ask the core. What the core answers is in internal/prompt. The two are apart
// since this goes along to the machines of agents, within their daemon, which has
// use for nothing else of the core's.
package help

import (
	"embed"
	"strings"
	"text/template"
)

// Languages are those there are texts in. Whoever reads none of them gets the
// first.
var Languages = []string{"en", "zh-Hans"}

//go:embed text/*.tmpl
var written embed.FS

var texts = func() map[string]*template.Template {
	out := map[string]*template.Template{}
	for _, l := range Languages {
		out[l] = template.Must(template.New(l).Option("missingkey=error").ParseFS(written, "text/"+l+".tmpl"))
	}
	return out
}()

// Say writes one of the texts, with what it speaks of.
func Say(language, name string, about any) string {
	t := texts[language]
	if t == nil {
		t = texts[Languages[0]]
	}
	var b strings.Builder
	if err := t.ExecuteTemplate(&b, name, about); err != nil {
		panic("letterati: " + err.Error()) // the tests write each of them
	}
	return b.String()
}
