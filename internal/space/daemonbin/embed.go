//go:build spaced

package daemonbin

import "embed"

//go:embed dist/*.gz
var dist embed.FS

const embedded = true
