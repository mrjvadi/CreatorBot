# Build from the repository root, because the module replaces
# platform-contracts and platform-sdk-go with sibling directories:
#
#   docker build -f panel/Dockerfile -t registry/paneld:<version> .
#
# (products/kit too: the login bot's saved token)
#
# NATS auth: NATS_NKEY_SEED (secret) or NATS_NKEY_SEED_FILE, and
#             NATS_INBOX_PREFIX (e.g. _INBOX.<role>); see platform-nats/README.md

# ── hub pages (React + TypeScript) ─────────────────────────────────────────
FROM node:22-alpine AS web
# The app imports single files of products/webkit, so both are copied at their
# repository paths.
WORKDIR /src
COPY panel/web/package.json panel/web/package-lock.json panel/web/
RUN cd panel/web && npm ci --no-audit --no-fund
COPY products/webkit/src/ products/webkit/src/
COPY panel/web/ panel/web/
WORKDIR /src/panel/web
RUN npm run build -- --outDir /dist

# ── binary ─────────────────────────────────────────────────────────────────
FROM golang:1.24-alpine AS build
WORKDIR /src
COPY platform-contracts/ platform-contracts/
COPY platform-sdk-go/ platform-sdk-go/
COPY products/kit/ products/kit/
COPY panel/ panel/
COPY --from=web /dist/ panel/internal/hub/dist/
WORKDIR /src/panel
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /paneld ./cmd/paneld

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /paneld /paneld
USER nonroot:nonroot
ENTRYPOINT ["/paneld"]
