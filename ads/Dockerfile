# Build from the repository root, because the module replaces
# platform-contracts and platform-sdk-go with sibling directories:
#
#   docker build -f ads/Dockerfile -t registry/adsd:<version> .
#
# Migrations are NOT in the image. The operator applies them with psql, in
# order, before the first start and after each upgrade (ads/README.md and ads/migrations/*.sql).
# No secrets are baked in; everything comes from the environment:
#
# Required:  POSTGRES_DSN, PLATFORM_PRIVATE_KEY (64 hex chars, ed25519 seed)
# Needed in practice: SERVICE_HMAC_SECRET, NATS_URL (default
#             nats://127.0.0.1:4222)
# Optional:  BOT_TOKEN (adsbot's token; only used to SEND decision notices,
#             off when empty), ADS_BOT_USERNAME
# NATS auth: NATS_NKEY_SEED (secret) or NATS_NKEY_SEED_FILE, and
#             NATS_INBOX_PREFIX (e.g. _INBOX.<role>); see platform-nats/README.md
# Health:    HEALTH_ADDR (default :8089)
#
# Nothing is embedded at build time (no go:embed, no web assets).

FROM golang:1.24-alpine AS build
WORKDIR /src
COPY platform-contracts/ platform-contracts/
COPY platform-sdk-go/ platform-sdk-go/
COPY ads/ ads/
WORKDIR /src/ads
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /adsd ./cmd/adsd

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /adsd /adsd
USER nonroot:nonroot
ENTRYPOINT ["/adsd"]
