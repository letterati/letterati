//go:build webui

package web

import "embed"

//go:embed all:dist
var dist embed.FS

var assets = mustSub(dist, "dist")

const built = true
