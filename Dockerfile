# syntax=docker/dockerfile:1

# The Go and Node versions match mise.toml; change them together.

# Everything is built on the architecture of the machine that builds, for the one
# asked for. No step runs in the last stage, so none has to be emulated.

FROM --platform=$BUILDPLATFORM node:24.24.0-alpine AS web
WORKDIR /src/web
RUN corepack enable
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
COPY --parents web/./packages/*/package.json ./
COPY web/vendor ./vendor
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS core
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN --mount=type=cache,target=/root/.cache/go-build sh internal/space/daemonbin/build.sh
ARG TARGETARCH
ARG VERSION=dev
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOARCH=$TARGETARCH go build -tags webui,spaced -trimpath \
    -ldflags "-s -w -X main.version=${VERSION}" -o /out/letterati ./cmd/letterati && mkdir /out/data

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=core /out/letterati /usr/local/bin/letterati
# A new volume takes over the owner of what the image has in its place.
COPY --from=core --chown=nonroot:nonroot /out/data /var/lib/letterati
ENV LETTERATI_CONFIG=/etc/letterati/letterati.toml
EXPOSE 7880
ENTRYPOINT ["/usr/local/bin/letterati"]
CMD ["serve"]
