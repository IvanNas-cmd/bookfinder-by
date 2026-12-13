# syntax=docker/dockerfile:1

FROM golang:1.26-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/bookfinder ./cmd/bot

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -H -u 10001 appuser
USER appuser
WORKDIR /app

COPY --from=builder /out/bookfinder /app/bookfinder

ENTRYPOINT ["/app/bookfinder"]
