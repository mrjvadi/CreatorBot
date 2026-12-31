FROM golang:1.25-alpine AS builder
WORKDIR /app
COPY go.work go.work.sum ./
COPY shared/ shared/
COPY log-collector/ log-collector/
RUN CGO_ENABLED=0 go build -o /bin/service ./log-collector/cmd/...

FROM gcr.io/distroless/static-debian12:nonroot
USER nonroot:nonroot
COPY --from=builder /bin/service /service
ENTRYPOINT ["/service"]
