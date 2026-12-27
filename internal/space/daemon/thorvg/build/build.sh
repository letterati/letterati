#!/bin/sh
# Rebuilds ../thorvg.wasm and ../BUILDINFO in Docker. The versions are pinned
# in the Dockerfile; BUILDINFO records them with the hash of the result. The
# build is reproducible: the same sources give the same hash. Commit both files.
set -eu
cd "$(dirname "$0")"
docker build --progress=plain --output type=local,dest=.. .
