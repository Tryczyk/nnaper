# Wdrożenie produkcyjne NNAPER (VPS / Docker Compose)

## 1. Wymagane zmienne środowiskowe (`.env`)

Przed uruchomieniem stosu produkcyjnego ustaw silne wartości w pliku `.env`:
- `APP_DOMAIN` — domena publiczna (np. `map.example.com`) używana przez Caddy do automatycznego TLS (Let's Encrypt).
- `POSTGRES_USER` — użytkownik bazy danych (domyślnie `nnaper`).
- `POSTGRES_PASSWORD` — silne hasło PostgreSQL (wymagane przez `docker-compose.prod.yml`).
- `POSTGRES_DB` — nazwa bazy danych (domyślnie `nnaper_db`).
- `DIAGNOSTICS_TOKEN` — opcjonalny token Bearer/nagłówkowy do odpytywania wewnętrznego endpointu `GET /api/internal/diagnostics`.
- `LOG_FORMAT` — w produkcji ustawiane automatycznie na `json` (ustrukturyzowane logi `log/slog`).

Uruchomienie / aktualizacja:

```bash
docker compose -f docker-compose.yml -f docker-compose.prod.yml up -d --build
```

Weryfikacja poprawności konfiguracji Compose:

```bash
docker compose -f docker-compose.yml -f docker-compose.prod.yml config -q
```

---

## 2. Automatyczne kopie zapasowe PostgreSQL (`scripts/backup_db.sh`)

Skrypt [`scripts/backup_db.sh`](../scripts/backup_db.sh) wykonuje skompresowany zrzut bazy `pg_dump -Fc -Z 6`, weryfikuje poprawność archiwum (`pg_restore --list`), zapisuje sumę kontrolną SHA-256 i usuwa kopie starsze niż `RETENTION_DAYS` (domyślnie 14 dni).

Ręczne wykonanie backupu:

```bash
chmod +x scripts/backup_db.sh
./scripts/backup_db.sh
```

Przykładowy wpis `cron` (codziennie o 03:15 UTC):

```cron
15 3 * * * cd /opt/nnaper && /opt/nnaper/scripts/backup_db.sh >> /var/log/nnaper-backup.log 2>&1
```

---

## 3. Odtwarzanie bazy danych z kopii zapasowej

1. Zweryfikuj sumę kontrolną i listę obiektów archiwum:

```bash
sha256sum -c backups/nnaper_nnaper_db_YYYYMMDDTHHMMSSZ.dump.sha256
```

2. Zatrzymaj zapisujący serwis `api`, aby uniknąć blokad na tabelach:

```bash
docker compose -f docker-compose.yml -f docker-compose.prod.yml stop api
```

3. Odtwórz zrzut do bazy `nnaper_db`:

```bash
docker compose -f docker-compose.yml -f docker-compose.prod.yml exec -T db \
  pg_restore -U nnaper -d nnaper_db --clean --if-exists --no-owner \
  < backups/nnaper_nnaper_db_YYYYMMDDTHHMMSSZ.dump
```

4. Uruchom ponownie serwis `api` (automatyczne migracje `goose` zweryfikują stan schematu):

```bash
docker compose -f docker-compose.yml -f docker-compose.prod.yml start api
```

---

## 4. Logowanie i endpoint diagnostyczny

- API loguje żądania przez `log/slog` (`LOG_FORMAT=json` w `docker-compose.prod.yml`) wraz z `request_id`, `method`, `path`, `status` i `duration_ms`, bez rejestrowania query parametrów ani nagłówków autoryzacyjnych.
- Wewnętrzny endpoint `GET /api/internal/diagnostics` zwraca statystyki puli połączeń PostgreSQL (`pgxpool`), rozmiary cache LRU (`routing`, `tiles`, `features`) oraz liczniki kolejki jobów parsera.
- W [`Caddyfile.prod`](../Caddyfile.prod) prefiks `/api/internal/*` jest publicznie zablokowany kodem `404`. Dostęp jest możliwy wyłącznie wewnętrznie z kontenera lub po podaniu `DIAGNOSTICS_TOKEN`.
