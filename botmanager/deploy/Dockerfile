FROM golang:1.25-alpine AS builder
WORKDIR /workspace
COPY go.work ./
COPY go.work.sum ./
COPY shared/ shared/
COPY botmanager/ botmanager/
WORKDIR /workspace/botmanager
RUN CGO_ENABLED=0 go build -o /out/app ./cmd

FROM gcr.io/distroless/static-debian12:nonroot
USER nonroot:nonroot
WORKDIR /app
COPY --from=builder /out/app .
ENTRYPOINT ["/app/app"]
