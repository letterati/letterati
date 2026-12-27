#!/bin/sh
# Runs inside the build container (see Dockerfile).
set -eu

SDK=/opt/wasi-sdk
TARGET="--target=wasm32-wasip1 --sysroot=$SDK/share/wasi-sysroot"
mkdir -p /out

# Nothing of what Opus has for lost packets and for other machines: this only encodes.
meson setup /tmp/build /src/opus --cross-file /build/wasi.cross \
  --buildtype=release -Db_ndebug=true -Ddefault_library=static \
  -Dasm=disabled -Drtcd=disabled -Dintrinsics=disabled \
  -Ddeep-plc=disabled -Ddred=disabled -Dosce=disabled \
  -Dextra-programs=disabled -Dtests=disabled -Ddocs=disabled
ninja -C /tmp/build

# A reactor: the host calls the opusw_* exports. The shadow stack goes first, so an
# overflow runs below address 0 and traps instead of overwriting the heap.
# shellcheck disable=SC2086
$SDK/bin/clang $TARGET -O3 -std=gnu11 -DNDEBUG -mexec-model=reactor \
  -I/src/opus/include -I/src/dr_libs \
  /build/opusw.c "$(find /tmp/build -name libopus.a)" \
  -Wl,--stack-first -Wl,-z,stack-size=1048576 -Wl,--gc-sections -Wl,--strip-all \
  -o /out/opus.wasm

version() { sed -n "s/^#define $1_VERSION_$2 *//p" "$3" | tr -d ' \r'; }
{
  echo "opus $(cat /src/opus.version)"
  echo "dr_libs $(git -C /src/dr_libs rev-parse HEAD)"
  for lib in mp3 wav; do
    of="DR$(echo $lib | tr a-z A-Z)"
    file="/src/dr_libs/dr_$lib.h"
    echo "dr_$lib $(version "$of" MAJOR "$file").$(version "$of" MINOR "$file").$(version "$of" REVISION "$file")"
  done
  echo "wasi-sdk $(head -1 $SDK/VERSION)"
  echo "clang $($SDK/bin/clang --version | head -1)"
  echo "meson $(meson --version)"
  echo "ninja $(ninja --version)"
  echo "sha256 $(sha256sum /out/opus.wasm | cut -d' ' -f1)"
  echo "size $(wc -c < /out/opus.wasm)"
} > /out/BUILDINFO
cat /out/BUILDINFO
