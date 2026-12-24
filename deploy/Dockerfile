# syntax=docker/dockerfile:1
# Self-contained multi-stage source build with BuildKit module & compiler cache mounts.
# Build from repository root: docker build -f deploy/Dockerfile -t heimdall-server:local .
ARG GO_IMAGE=golang:1.27-alpine
ARG RUNTIME_IMAGE=alpine:3.24.3

FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS builder
ARG TARGETOS=linux
ARG TARGETARCH=amd64
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download
COPY cmd/heimdall-server ./cmd/heimdall-server
COPY internal ./internal
COPY deploy/action ./deploy/action
COPY deploy/lenses ./deploy/lenses
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags='-s -w' -o /out/heimdall-server ./cmd/heimdall-server

FROM ${RUNTIME_IMAGE}
RUN apk add --no-cache ca-certificates \
  && addgroup -S -g 65532 heimdall \
  && adduser -S -D -H -u 65532 -G heimdall heimdall \
  && mkdir -p /var/lib/heimdall \
  && chown 65532:65532 /var/lib/heimdall
COPY --from=builder --chown=65532:65532 --chmod=0755 /out/heimdall-server /usr/local/bin/heimdall-server
WORKDIR /var/lib/heimdall
USER 65532:65532
EXPOSE 8080
HEALTHCHECK --interval=5s --timeout=3s --start-period=3s --retries=3 \
  CMD printf 'GET /healthz HTTP/1.0\r\nHost: localhost\r\n\r\n' | nc -w 3 127.0.0.1 8080 | grep -q '"status":"ok"' || exit 1
ENTRYPOINT ["/usr/local/bin/heimdall-server"]
