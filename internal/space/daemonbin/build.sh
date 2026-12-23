#!/bin/sh
# Builds the Space daemon for each architecture, for embed.go. Run it from
# the root of the repository. The same source gives the same bytes: their hash
# is the daemon's version, and another one replaces the daemon on every
# machine.
set -eu
dist=internal/space/daemonbin/dist
mkdir -p $dist
for arch in amd64 arm64; do
  CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -buildvcs=false -ldflags "-s -w" -o $dist/spaced ./cmd/letterati-spaced
  gzip -9nc $dist/spaced > $dist/spaced-linux-$arch.gz
done
rm $dist/spaced
