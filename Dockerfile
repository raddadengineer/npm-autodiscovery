# ==============================================================================
# NPM Auto-Discovery Multi-Stage Production Dockerfile
# ==============================================================================

# Stage 1: Build binary
FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine AS builder

ARG TARGETOS
ARG TARGETARCH

WORKDIR /build

# Install build dependencies
RUN apk add --no-cache git ca-certificates tzdata

# Cache Go modules dependencies
COPY go.mod go.sum ./
RUN go mod download
COPY . .

# Statically compile single binary with stripped symbols for minimal footprint
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -ldflags="-s -w" -o npm-autodiscovery ./cmd/agent

# Stage 2: Minimal runtime image
FROM alpine:3.25

# Install runtime dependencies (certificates for HTTPS, tzdata for timezones)
RUN apk upgrade --no-cache && apk add --no-cache ca-certificates tzdata

# Create persistent data and application directories
RUN mkdir -p /data /app
WORKDIR /app

# Copy binary from builder stage
COPY --from=builder /build/npm-autodiscovery /app/npm-autodiscovery

# Environment defaults
ENV DATA_DIR=/data \
    PORT=8080 \
    POLL_INTERVAL=30s \
    DOCKER_SOCKET=/var/run/docker.sock \
    DEFAULT_FORWARD_SCHEME=http \
    DEFAULT_SSL_ENABLED=false \
    FORWARD_HOST_STRATEGY=auto

# Persistent volume for Proxmox endpoints, cluster configurations, and node identity
VOLUME ["/data"]

# Expose web dashboard & API port
EXPOSE 8080

# Health check against internal status endpoint
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget --no-verbose --tries=1 --spider http://127.0.0.1:${PORT:-8080}/api/status || exit 1

ENTRYPOINT ["/app/npm-autodiscovery"]
