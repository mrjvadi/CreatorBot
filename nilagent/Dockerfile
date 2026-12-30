# Build from the repository root, because the module replaces
# platform-contracts, platform-sdk-go and products/kit with sibling
# directories:
#
#   docker build -f nilagent/Dockerfile -t creatorbot/nilagentd:<version> .
#
# No secrets are baked in; everything comes from the environment
# (nilagent/README.md). The migrations and the time zones are in the binary.

FROM golang:1.24-alpine AS build
WORKDIR /src
COPY platform-contracts/ platform-contracts/
COPY platform-sdk-go/ platform-sdk-go/
COPY products/kit/ products/kit/
COPY nilagent/ nilagent/
WORKDIR /src/nilagent
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /nilagentd ./cmd/nilagentd
RUN mkdir /tmpfiles

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /nilagentd /nilagentd
# Where downloads pass through; the volume mounted here takes this owner.
COPY --from=build --chown=nonroot:nonroot /tmpfiles /var/tmp/nil
USER nonroot:nonroot
ENTRYPOINT ["/nilagentd"]
