# Build from the repository root, because the module replaces
# platform-contracts, platform-sdk-go and products/kit with sibling
# directories:
#
#   docker build -f monitor/Dockerfile -t creatorbot/monitord:<version> .
#
# No secrets are baked in; everything comes from the environment
# (monitor/README.md). The migrations are in the binary: `monitord migrate`.

FROM golang:1.24-alpine AS build
WORKDIR /src
COPY platform-contracts/ platform-contracts/
COPY platform-sdk-go/ platform-sdk-go/
COPY products/kit/ products/kit/
COPY monitor/ monitor/
WORKDIR /src/monitor
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /monitord ./cmd/monitord

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /monitord /monitord
USER nonroot:nonroot
ENTRYPOINT ["/monitord"]
