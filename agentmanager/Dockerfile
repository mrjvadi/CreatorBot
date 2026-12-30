# Build from the repository root, because the module replaces
# platform-contracts and platform-sdk-go with sibling directories:
#
#   docker build -f agentmanager/Dockerfile -t registry/agentd:<version> .
#
# NATS auth: NATS_NKEY_SEED (secret) or NATS_NKEY_SEED_FILE, and
#             NATS_INBOX_PREFIX (e.g. _INBOX.<role>); see platform-nats/README.md

FROM golang:1.24-alpine AS build
WORKDIR /src
COPY platform-contracts/ platform-contracts/
COPY platform-sdk-go/ platform-sdk-go/
COPY agentmanager/ agentmanager/
WORKDIR /src/agentmanager
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /agentd ./cmd/agentd

# Not the :nonroot variant, on purpose. The agent creates each instance's data
# directory and must chown it to the product's uid (PRODUCT_USER), which only
# root or CAP_CHOWN may do. The compose file drops every capability except
# CHOWN, FOWNER and DAC_OVERRIDE, so root here is a narrow, fixed set of
# file-ownership rights, not a full root.
FROM gcr.io/distroless/static-debian12
COPY --from=build /agentd /agentd
ENTRYPOINT ["/agentd"]
