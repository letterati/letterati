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

// File is what the texts of `letterati sticker` speak of: a file, and what is wrong
// with it, as far as that is a number.
type File struct {
	Path string
	// Width and Height are in pixels, KB and MaxKB in kilobytes of 1024 bytes, and
	// Seconds how long it plays. Longer says that it is more than that.
	Width, Height, KB, MaxKB int
	Seconds                  float64
	Longer                   bool
	// Numbers are those of the pictures on a sheet, as they are printed there.
	Numbers string
}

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
