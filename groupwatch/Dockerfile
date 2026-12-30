# Build from the repository root, because the module replaces
# platform-contracts and platform-sdk-go with sibling directories:
#
#   docker build -f groupwatch/Dockerfile -t registry/groupwatchd:<version> .
#
# Migrations are embedded and applied by the service at start (expand-only).
# No secrets are baked in; everything comes from the environment:
#
# Required:  BOT_TOKEN (the group watcher's own bot), POSTGRES_DSN (its own database)
# Needed in practice: NATS_URL (default nats://127.0.0.1:4222)
# Optional:  TELEGRAM_API_BASE, HEALTH_ADDR (default :8092), INSTANCE_ID, LOG_LEVEL,
#            NEW_ID_FLOOR (default 8000000000), FLUSH_EVERY (5m), HOURLY_EVERY (1h)
# NATS auth: NATS_NKEY_SEED (secret) or NATS_NKEY_SEED_FILE, and
#             NATS_INBOX_PREFIX (e.g. _INBOX.groupwatch); see platform-nats/README.md

FROM golang:1.24-alpine AS build
WORKDIR /src
COPY platform-contracts/ platform-contracts/
COPY platform-sdk-go/ platform-sdk-go/
COPY groupwatch/ groupwatch/
WORKDIR /src/groupwatch
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /groupwatchd ./cmd/groupwatchd

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /groupwatchd /groupwatchd
USER nonroot:nonroot
ENTRYPOINT ["/groupwatchd"]
