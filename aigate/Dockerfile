# Build from the repository root (the module replaces sibling directories):
#
#   docker build -f aigate/Dockerfile -t registry/aigated:<version> .
FROM golang:1.24-alpine AS build
WORKDIR /src
COPY platform-contracts/ platform-contracts/
COPY platform-sdk-go/ platform-sdk-go/
COPY products/kit/ products/kit/
COPY aigate/ aigate/
WORKDIR /src/aigate
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /aigated ./cmd/aigated

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /aigated /aigated
USER nonroot:nonroot
ENTRYPOINT ["/aigated"]
