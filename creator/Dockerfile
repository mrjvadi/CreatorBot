# Build from the repository root, because the module replaces
# platform-contracts, platform-sdk-go and products/kit with sibling directories:
#
#   docker build -f creator/Dockerfile -t registry/creatord:<version> .
#
# Migrations are NOT in the image. The operator applies them with psql, in
# order, before the first start and after each upgrade (creator/README.md, migrations section).
# No secrets are baked in; everything comes from the environment:
#
# Required:  POSTGRES_DSN
# Needed in practice: SERVICE_HMAC_SECRET, NATS_URL (default
#             nats://127.0.0.1:4222), SETTINGS_KEY (32 bytes, base64; without
#             it purchases that carry settings are refused)
# NATS auth: NATS_NKEY_SEED (secret) or NATS_NKEY_SEED_FILE, and
#             NATS_INBOX_PREFIX (e.g. _INBOX.<role>); see platform-nats/README.md
# Notices:   CREATOR_BOT_TOKEN (expiry notices; send only), TOPUP_NOTICE_BOT_TOKEN
#             (walletbot's token, top-up notices; unset = they go out from creatorbot)
# Health:    HEALTH_ADDR (default :8088)
# Domains:   BOTS_DOMAIN (empty = custom domains off), EDGE_TARGET, EDGE_IPS,
#             PANEL_DOMAIN, DNS_RESOLVERS, DOMAIN_RECHECK, DANGLING_GRACE,
#             DOMAINS_PER_INSTANCE (default for plans with no max_domains), EDGE_SERVICES (default edge), DOMAIN_SALT
#             (default derived from SERVICE_HMAC_SECRET; never change it)
#
# The only embedded files are the Persian words (internal/lang); no web assets.

FROM golang:1.24-alpine AS build
WORKDIR /src
COPY platform-contracts/ platform-contracts/
COPY platform-sdk-go/ platform-sdk-go/
COPY products/kit/ products/kit/
COPY creator/ creator/
WORKDIR /src/creator
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /creatord ./cmd/creatord

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /creatord /creatord
USER nonroot:nonroot
ENTRYPOINT ["/creatord"]
