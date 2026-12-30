# Build from the repository root, because the module replaces
# platform-contracts and platform-sdk-go with sibling directories:
#
#   docker build -f wallet/Dockerfile -t registry/walletd:<version> .
#
# Migrations are NOT in the image. The operator applies them with psql, in
# order, before the first start and after each upgrade (wallet/migrations/*.sql).
# No secrets are baked in; everything comes from the environment:
#
# Required:  POSTGRES_DSN
# Needed in practice: SERVICE_HMAC_SECRET (without it every money request is
#             refused), NATS_URL (default nats://127.0.0.1:4222)
# NATS auth: NATS_NKEY_SEED (secret) or NATS_NKEY_SEED_FILE, and
#             NATS_INBOX_PREFIX (e.g. _INBOX.<role>); see platform-nats/README.md
# Health:    HEALTH_ADDR (default :8087)
# Limits (nanoton): P2P_DAILY_CAP_MINOR (5 TON), P2P_MAX_PER_TRANSFER_MINOR (2 TON),
#             WITHDRAW_MIN_MINOR (1 TON), WITHDRAW_FEE_MINOR (0.05 TON),
#             WITHDRAW_MAX_PENDING (1); ADMIN_SERVICES (panel),
#             TOTALS_SERVICES (panel,creator). See wallet/WITHDRAW.md.
#
# Nothing is embedded at build time (no go:embed, no web assets).

FROM golang:1.24-alpine AS build
WORKDIR /src
COPY platform-contracts/ platform-contracts/
COPY platform-sdk-go/ platform-sdk-go/
COPY wallet/ wallet/
WORKDIR /src/wallet
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /walletd ./cmd/walletd

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /walletd /walletd
USER nonroot:nonroot
ENTRYPOINT ["/walletd"]
