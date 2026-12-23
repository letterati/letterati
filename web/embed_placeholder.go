//go:build !webui

package web

import "embed"

//go:embed placeholder
var placeholder embed.FS

var assets = mustSub(placeholder, "placeholder")

const built = false
