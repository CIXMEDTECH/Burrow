# syntax=docker/dockerfile:1

# 1. Admin UI (React). The output is plain files, so build it once on the
#    build machine's own platform.
FROM --platform=$BUILDPLATFORM node:24-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# 2. Go binary with the UI embedded. Cross-compiles for the target platform.
FROM --platform=$BUILDPLATFORM golang:1.26 AS build
ARG TARGETOS
ARG TARGETARCH
# Empty keeps the version from internal/app; CI passes the version it
# publishes (e.g. 0.1.1, or 0.1.1-edge.abc1234 for edge builds).
ARG VERSION=
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY web/embed.go ./web/embed.go
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w ${VERSION:+-X burrow/internal/app.Version=$VERSION}" -o /out/burrow ./cmd/burrow

# 3. Minimal runtime: CA certificates and time zones, nothing else.
#    Runs as root so it can listen on ports 25, 80 and 443.
FROM gcr.io/distroless/static-debian12
COPY --from=build /out/burrow /usr/local/bin/burrow
VOLUME /data
EXPOSE 25 80 443 465 587 993
HEALTHCHECK --interval=30s --timeout=6s --start-period=20s --retries=3 \
    CMD ["/usr/local/bin/burrow", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/burrow"]
