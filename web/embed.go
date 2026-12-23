// Package web embeds the Web UI. Built with the webui tag it serves the Vite
// build in dist/; without it, a placeholder page, so the core builds and runs
// without Node.
package web

import (
	"embed"
	"io/fs"
)

// Assets returns the files served at the site root.
func Assets() fs.FS { return assets }

// Built reports whether Assets holds the real single-page app.
func Built() bool { return built }

func mustSub(fsys embed.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
