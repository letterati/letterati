#!/bin/sh
# Runs inside the build container (see Dockerfile).
set -eu

SDK=/opt/wasi-sdk
TARGET="--target=wasm32-wasip1 --sysroot=$SDK/share/wasi-sysroot"
mkdir -p /out

# Only the CPU renderer and the Lottie loader. No threads, SIMD, file I/O,
# expressions (JerryScript) or image/font loaders: .tgs stickers may not use
# them, and each one is more attack surface.
meson setup /tmp/build /src/thorvg --cross-file /build/wasi.cross \
  --buildtype=release -Db_ndebug=true -Ddefault_library=static \
  -Dengines=cpu -Dloaders=lottie -Dsavers= -Dthreads=false -Dsimd=false \
  -Dbindings= -Dtools= -Dtests=false -Dlog=false -Dstatic=true \
  -Dfile=false -Dpartial=false -Dextra=
ninja -C /tmp/build

# A reactor: _initialize runs constructors, then the host calls the tvgw_*
# exports. The shadow stack goes first, so an overflow runs below address 0
# and traps instead of overwriting the heap.
# shellcheck disable=SC2086
$SDK/bin/clang++ $TARGET -O2 -std=c++14 -fno-exceptions -fno-rtti -DTVG_STATIC \
  -I/src/thorvg/inc -mexec-model=reactor \
  /build/tvgw.cpp /tmp/build/src/libthorvg-1.a \
  -Wl,--stack-first -Wl,-z,stack-size=1048576 -Wl,--gc-sections -Wl,--strip-all \
  -o /out/thorvg.wasm

{
  echo "thorvg $(git -C /src/thorvg describe --tags) $(git -C /src/thorvg rev-parse HEAD)"
  echo "wasi-sdk $(cat $SDK/VERSION 2>/dev/null | head -1)"
  echo "clang $($SDK/bin/clang --version | head -1)"
  echo "meson $(meson --version)"
  echo "ninja $(ninja --version)"
  echo "sha256 $(sha256sum /out/thorvg.wasm | cut -d' ' -f1)"
  echo "size $(wc -c < /out/thorvg.wasm)"
} > /out/BUILDINFO
cat /out/BUILDINFO
