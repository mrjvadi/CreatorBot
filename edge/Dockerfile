# Build from the repository root, because the module replaces
# platform-contracts and platform-sdk-go with sibling directories:
#
#   docker build -f edge/Dockerfile -t registry/edged:<version> .
#
# Ports: edged wants 80 and 443, which a nonroot process may not bind. Prefer
# high ports inside the container and publish the real ones onto them:
#
#   -e HTTP_ADDR=:8080 -e HTTPS_ADDR=:8443 -p 80:8080 -p 443:8443
#
# (the alternative is `--cap-add NET_BIND_SERVICE` with the defaults :80/:443).
# HEALTH_ADDR (:8092) is internal: do not publish it.
#
# This file is edged in direct mode. With separate edge servers (TLS_MODE=tunnel)
# edged publishes nothing and the images of edged and edgenode are built by
# devstack/release/platform.sh; see README.md.
#
# Storage: CERT_DIR must be a persistent volume writable by uid 65532 (nonroot),
# else every restart asks Let's Encrypt for new certificates.
#
# NATS auth: NATS_NKEY_SEED (secret) or NATS_NKEY_SEED_FILE, and
#             NATS_INBOX_PREFIX (e.g. _INBOX.edge); see platform-nats/README.md

FROM golang:1.24-alpine AS build
WORKDIR /src
COPY platform-contracts/ platform-contracts/
COPY platform-sdk-go/ platform-sdk-go/
COPY edge/ edge/
WORKDIR /src/edge
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /edged ./cmd/edged

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /edged /edged
USER nonroot:nonroot
ENTRYPOINT ["/edged"]
