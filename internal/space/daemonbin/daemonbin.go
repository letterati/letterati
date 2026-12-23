// Package daemonbin holds the Space daemon the core carries, built for
// each architecture. `mise run spaced` builds it into dist/, and the build
// tag spaced embeds it; a core built without the tag has none, so a plain
// `go build ./...` needs no extra step.
package daemonbin

import (
	"compress/gzip"
	"errors"
	"io"
)

// ErrNotEmbedded means this core was built without the daemon.
var ErrNotEmbedded = errors.New("this build carries no Space daemon; build it with `mise run build`, or use the container image")

// Built reports whether this core carries the daemon.
func Built() bool { return embedded }

// Binary returns the daemon for a GOARCH.
func Binary(arch string) ([]byte, error) {
	if !embedded {
		return nil, ErrNotEmbedded
	}
	f, err := dist.Open("dist/spaced-linux-" + arch + ".gz")
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	r, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}
