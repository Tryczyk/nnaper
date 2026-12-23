FROM golang:1.27-alpine AS builder

WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/nnaper-server .

# Debian zamiast Alpine: pakiet pyosmium (pyosmium-up-to-date) nakłada diffy OSM na plik PBF.
FROM debian:trixie-slim

RUN apt-get update && \
    apt-get install -y --no-install-recommends ca-certificates curl pyosmium && \
    rm -rf /var/lib/apt/lists/* && \
    useradd --create-home --uid 1000 appuser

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
