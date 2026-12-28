// Package help holds what the command `letterati` says by itself in a Space: how it
// is used, and what is wrong when it could not ask the core. It speaks English alone,
// as other commands there do. What the core answers is in internal/prompt. The two are
// apart since this goes along to the machines of agents, within their daemon, which has
// use for nothing else of the core's.
package help

import (
	_ "embed"
	"strings"
	"text/template"
)

//go:embed help.tmpl
var written string

var texts = template.Must(template.New("help.tmpl").Option("missingkey=error").Parse(written))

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
func Say(name string, about any) string {
	var b strings.Builder
	if err := texts.ExecuteTemplate(&b, name, about); err != nil {
		panic("letterati: " + err.Error()) // the tests write each of them
	}
	return b.String()
}
