# syntax=docker/dockerfile:1

FROM golang:1.26.12-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/solvio-agent ./cmd/agent

FROM alpine:3.21 AS runtime
RUN apk add --no-cache ca-certificates tzdata && \
    addgroup -S solvio && adduser -S solvio -G solvio

WORKDIR /app
COPY --from=builder /out/solvio-agent /app/solvio-agent
USER solvio:solvio

ENV APP_ENV=production \
    HOST=0.0.0.0 \
    PORT=8000 \
    AGENT_EXECUTION_MODE=async

EXPOSE 8000
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1:${PORT}/health/live >/dev/null || exit 1

ENTRYPOINT ["/app/solvio-agent"]
