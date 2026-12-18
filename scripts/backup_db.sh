#!/usr/bin/env bash
set -euo pipefail

COMPOSE_FILE="${COMPOSE_FILE:-docker-compose.yml}"
BACKUP_DIR="${BACKUP_DIR:-./backups}"
RETENTION_DAYS="${RETENTION_DAYS:-14}"
DB_SERVICE="${DB_SERVICE:-db}"
POSTGRES_USER="${POSTGRES_USER:-nnaper}"
POSTGRES_DB="${POSTGRES_DB:-nnaper_db}"

mkdir -p "$BACKUP_DIR"

TIMESTAMP="$(date -u +%Y%m%dT%H%M%SZ)"
OUT_FILE="${BACKUP_DIR%/}/nnaper_${POSTGRES_DB}_${TIMESTAMP}.dump"

echo "[BACKUP] Tworzenie kopii bazy ${POSTGRES_DB} -> ${OUT_FILE}"

if [ -n "${DB_URL:-}" ] && command -v pg_dump >/dev/null 2>&1; then
  pg_dump -Fc -Z 6 "$DB_URL" > "$OUT_FILE"
else
  docker compose -f "$COMPOSE_FILE" exec -T "$DB_SERVICE" \
    pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc -Z 6 > "$OUT_FILE"
fi

if [ ! -s "$OUT_FILE" ]; then
  echo "[BACKUP ERROR] Plik kopii jest pusty: $OUT_FILE" >&2
  rm -f "$OUT_FILE"
  exit 1
fi

# Weryfikacja integralnosci archiwum pg_dump custom format
if command -v pg_restore >/dev/null 2>&1; then
  pg_restore --list "$OUT_FILE" >/dev/null
else
  docker compose -f "$COMPOSE_FILE" exec -T "$DB_SERVICE" \
    pg_restore --list < "$OUT_FILE" >/dev/null
fi

# Suma kontrolna SHA-256
if command -v sha256sum >/dev/null 2>&1; then
  sha256sum "$OUT_FILE" > "${OUT_FILE}.sha256"
elif command -v shasum >/dev/null 2>&1; then
  shasum -a 256 "$OUT_FILE" > "${OUT_FILE}.sha256"
fi

# Rotacja starych kopii
if [ "$RETENTION_DAYS" -gt 0 ] 2>/dev/null; then
  find "$BACKUP_DIR" -maxdepth 1 -type f \( -name 'nnaper_*.dump' -o -name 'nnaper_*.dump.sha256' \) -mtime +"$RETENTION_DAYS" -delete
fi

echo "[BACKUP] Zakonczono pomyslnie: ${OUT_FILE}"
