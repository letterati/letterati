#!/bin/sh
# Writes the files with which a version runs without its source into a directory:
#
#   sh deploy/release-files.sh 1.2.3 directory
#
# In the repository they name "dev", which is never published; here every image
# of Letterati's gets the number instead.
set -eu
version=$1 to=$2
from=$(dirname "$0")/..
for file in compose.yaml letterati.toml; do
  sed "s|\(ghcr\.io/letterati/[a-z]*\):dev|\1:$version|" "$from/$file" > "$to/$file"
done
grep -q "ghcr.io/letterati/letterati:$version\$" "$to/compose.yaml"
