# Builds ThorVG for wasm32-wasip1 (CPU renderer, Lottie loader only) with
# wasi-sdk and links tvgw.cpp into a WASI reactor. Run it through build.sh.
FROM debian:trixie-slim@sha256:a29215f6a35e51e22adffa17f89e9d2ef06214e64a2bad10d765c46aea49f11f AS build

ARG WASI_SDK_TAG=wasi-sdk-34
ARG WASI_SDK_VERSION=34.0
ARG WASI_SDK_SHA256=b761e3a0721dbae9c09a0059e5fdb2bf917d1b4a8a7b430fb3b5aafb0984b2c4
ARG THORVG_TAG=v1.1.2
ARG THORVG_COMMIT=b004a778f53a5df61f06be45748761ae42c52dda

RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl git meson ninja-build python3 \
 && rm -rf /var/lib/apt/lists/*

RUN curl -fsSL -o /tmp/wasi-sdk.tar.gz \
      "https://github.com/WebAssembly/wasi-sdk/releases/download/${WASI_SDK_TAG}/wasi-sdk-${WASI_SDK_VERSION}-x86_64-linux.tar.gz" \
 && echo "${WASI_SDK_SHA256}  /tmp/wasi-sdk.tar.gz" | sha256sum -c - \
 && mkdir /opt/wasi-sdk \
 && tar -xzf /tmp/wasi-sdk.tar.gz -C /opt/wasi-sdk --strip-components=1 \
 && rm /tmp/wasi-sdk.tar.gz

RUN git clone --quiet --depth 1 --branch "${THORVG_TAG}" https://github.com/thorvg/thorvg /src/thorvg \
 && test "$(git -C /src/thorvg rev-parse HEAD)" = "${THORVG_COMMIT}"

COPY wasi.cross tvgw.cpp compile.sh /build/
RUN sh /build/compile.sh

FROM scratch
COPY --from=build /out/ /
