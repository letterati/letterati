# Builds the encoder of libopus for wasm32-wasip1 with wasi-sdk, and links it with
# dr_mp3, dr_wav and opusw.c into a WASI reactor. Run it through build.sh.
FROM debian:trixie-slim@sha256:a29215f6a35e51e22adffa17f89e9d2ef06214e64a2bad10d765c46aea49f11f AS build

ARG WASI_SDK_TAG=wasi-sdk-34
ARG WASI_SDK_VERSION=34.0
ARG WASI_SDK_SHA256=b761e3a0721dbae9c09a0059e5fdb2bf917d1b4a8a7b430fb3b5aafb0984b2c4
ARG OPUS_VERSION=1.6.1
ARG OPUS_SHA256=6ffcb593207be92584df15b32466ed64bbec99109f007c82205f0194572411a1
ARG DR_LIBS_COMMIT=dfbebc36e7a17a0f9511798c1bd77d96f0e74413

RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl git meson ninja-build python3 \
 && rm -rf /var/lib/apt/lists/*

RUN curl -fsSL -o /tmp/wasi-sdk.tar.gz \
      "https://github.com/WebAssembly/wasi-sdk/releases/download/${WASI_SDK_TAG}/wasi-sdk-${WASI_SDK_VERSION}-x86_64-linux.tar.gz" \
 && echo "${WASI_SDK_SHA256}  /tmp/wasi-sdk.tar.gz" | sha256sum -c - \
 && mkdir /opt/wasi-sdk \
 && tar -xzf /tmp/wasi-sdk.tar.gz -C /opt/wasi-sdk --strip-components=1 \
 && rm /tmp/wasi-sdk.tar.gz

RUN curl -fsSL -o /tmp/opus.tar.gz "https://downloads.xiph.org/releases/opus/opus-${OPUS_VERSION}.tar.gz" \
 && echo "${OPUS_SHA256}  /tmp/opus.tar.gz" | sha256sum -c - \
 && mkdir -p /src/opus \
 && tar -xzf /tmp/opus.tar.gz -C /src/opus --strip-components=1 \
 && echo "${OPUS_VERSION}" > /src/opus.version

# It has no tags.
RUN git init --quiet /src/dr_libs \
 && git -C /src/dr_libs fetch --quiet --depth 1 https://github.com/mackron/dr_libs "${DR_LIBS_COMMIT}" \
 && git -C /src/dr_libs checkout --quiet FETCH_HEAD

COPY wasi.cross opusw.c compile.sh /build/
RUN sh /build/compile.sh

FROM scratch
COPY --from=build /out/ /
