FROM golang:1.26-alpine AS builder

WORKDIR /go/src/app

# Copy source code
COPY . .

# Build
WORKDIR /go/src/app/host
RUN GOWORK=off go mod download
RUN CGO_ENABLED=0 GOOS=linux GOWORK=off go build -o /go/bin/sparkplug-host ./cmd/sparkplug-host

# Final image
FROM alpine:latest

# Add ca-certificates and timezone data
RUN apk --no-cache add ca-certificates tzdata

# Create directories for config and data
RUN mkdir -p /app/config /app/data

# Copy binary from builder
COPY --from=builder /go/bin/sparkplug-host /app/sparkplug-host

# Copy config
COPY config/config.yaml /app/config/

# Set working directory
WORKDIR /app

# Expose port
EXPOSE 8080

# Define environment variables
ENV SPARKPLUG_SERVER_PORT=8080
ENV SPARKPLUG_STORAGE_PATH=/app/data/sparkplug.db

# Run application
CMD ["/app/sparkplug-host"]