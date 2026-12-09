FROM golang:1.26-alpine AS builder

WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/nnaper-server .

FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata curl && \
    adduser -D -u 1000 appuser

WORKDIR /app

COPY --from=builder /out/nnaper-server /usr/local/bin/nnaper-server

RUN chmod +x /usr/local/bin/nnaper-server && \
    chown -R appuser:appuser /app

USER appuser

EXPOSE 8000

ENV PORT=8000

HEALTHCHECK --interval=15s --timeout=3s --start-period=15s --retries=3 \
  CMD curl -fsS http://127.0.0.1:${PORT:-8000}/api/health || exit 1

CMD ["/usr/local/bin/nnaper-server"]
