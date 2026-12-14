# Primary Host image. Built in isolation (GOWORK=off): the host module is
# compiled against the core version pinned in host/go.mod, as in a release.
# The web console is built first and embedded in the binary.
FROM node:22-alpine AS web

WORKDIR /web
RUN corepack enable
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web ./
RUN pnpm build

FROM golang:1.26-alpine AS builder

WORKDIR /src
COPY core/go.mod core/go.sum ./core/
COPY host/go.mod host/go.sum ./host/
WORKDIR /src/host
RUN GOWORK=off go mod download

WORKDIR /src
COPY core ./core
COPY host ./host
COPY --from=web /web/dist/ ./host/adapters/primary/web/dist/
WORKDIR /src/host
RUN CGO_ENABLED=0 GOOS=linux GOWORK=off go build -trimpath -tags timetzdata -ldflags "-s -w" -o /out/sparkplug-host ./cmd/sparkplug-host

FROM alpine:3.21

# No package installs at runtime: the CA bundle comes from the builder and
# time zone data is embedded in the binary (-tags timetzdata).
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
RUN adduser -D -H -u 10001 sparkplug \
    && mkdir -p /app/config /app/data \
    && chown sparkplug /app/data

COPY --from=builder /out/sparkplug-host /app/sparkplug-host
# Versioned example configuration; replace it by mounting a file on
# /app/config/config.yaml or override values with SPARKPLUG_* variables.
COPY config/config.example.yaml /app/config/config.yaml

WORKDIR /app
USER sparkplug
EXPOSE 8080
VOLUME ["/app/data"]

ENV GIN_MODE=release \
    SPARKPLUG_SERVER_PORT=8080 \
    SPARKPLUG_STORAGE_PATH=/app/data/sparkplug.db

CMD ["/app/sparkplug-host"]
