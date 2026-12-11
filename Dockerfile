# Multi-stage production Dockerfile
# Stage 1: Build binary
FROM golang:1.26-alpine AS builder

# Use the pinned image toolchain directly (avoids slow/heavy toolchain downloads on VPS)
ENV GOTOOLCHAIN=local

WORKDIR /app

# Install git and certificates
RUN apk add --no-cache git ca-certificates tzdata

COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Build stripped binaries with bounded memory & single-worker compilation (-p 1)
# Prevents OOM kills on 1GB-2GB VPS instances when compiling heavy packages (cdproto, aws-sdk-go, swag)
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOMEMLIMIT=450MiB GOGC=50 \
    go build -p 1 -ldflags="-s -w" -o /app/bin/api ./cmd/api && \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOMEMLIMIT=450MiB GOGC=50 \
    go build -p 1 -ldflags="-s -w" -o /app/bin/migrate ./cmd/migrate && \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOMEMLIMIT=450MiB GOGC=50 \
    go build -p 1 -ldflags="-s -w" -o /app/bin/seed ./cmd/seed

# Stage 2: Minimal runtime image
FROM alpine:3.20

WORKDIR /app

# Copy ca-certificates and timezone data
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo

# Copy compiled binaries
COPY --from=builder /app/bin/api /app/bin/api
COPY --from=builder /app/bin/migrate /app/bin/migrate
COPY --from=builder /app/bin/seed /app/bin/seed
COPY --from=builder /app/internal/migration /app/internal/migration
COPY --from=builder /app/.env.example /app/.env.example

EXPOSE 8080

CMD ["/app/bin/api"]