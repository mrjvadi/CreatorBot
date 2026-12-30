# Build from the repository root (the module replaces sibling directories):
#
#   docker build -f emojisearch/Dockerfile -t registry/emojisearchd:<version> .
FROM golang:1.24-alpine AS build
WORKDIR /src
COPY platform-contracts/ platform-contracts/
COPY platform-sdk-go/ platform-sdk-go/
COPY emojisearch/ emojisearch/
WORKDIR /src/emojisearch
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /emojisearchd ./cmd/emojisearchd

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /emojisearchd /emojisearchd
USER nonroot:nonroot
ENTRYPOINT ["/emojisearchd"]
