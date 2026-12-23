# Kontekst tematyczny: Backend (Go)

## Kluczowe moduły
- `internal/auth/`: rejestracja z wymogiem `terms_accepted` (`CurrentTermsVersion = "2026-12-18"`), sesje wielourządzeniowe (`sessions_mobile.go`: `GET /api/auth/sessions`, `DELETE /api/auth/sessions/{session_id}`), eksport danych RODO Art. 20 (`legal_export.go`: `GET /api/auth/account/export`).
- `internal/httpx/`: `TrustedRealIP` (`realip.go`) odporny na spoofing nagłówków proxy, rate limitery.
- `internal/epochs/`: punkty telemetryczne oraz idempotentny ingest batchowy dla klientów mobilnych `POST /api/v1/telemetry/ingest` (`ingest_mobile.go`, tabela `mobile_ingest_batches`).
- `migrations/00009_legal_and_mobile_sessions.sql`: kolumny akceptacji regulaminu w `users`, metadane sesji w `user_sessions` (`session_id`, `device_name`, `platform`, `last_seen_at`) oraz tabela `mobile_ingest_batches`.
- `main.go`: routing HTTP/API, `/api/health/ready`, inicjalizacja serwisów.
- `internal/config/`: zmienne środowiskowe (`.env`), domyślne artefakty `poland.osm.pbf`/`poland.pmtiles`, `TrustedProxies`, `CORS_ALLOW_MOBILE_SCHEMES`, `UPLOAD_DIR` i `ensureWritableDir` fallback na `os.TempDir()/nnaper-uploads` przy braku praw zapisu.
- `internal/osm/`: 3-przebiegowy strumieniowy indekser PBF niskiego zużycia RAM (`nodestore.go`, `indexer_stager.go`, `indexer.go`) + wsadowe przypisywanie granic i ulic (`boundaries.go`, `boundaries_helpers.go`, `boundaries_villages.go`) dla całej Polski (`32 380` granic, `5 444 256` krawędzi, `284 657` ulic).
- `internal/discovery/`: silnik pokrycia sieci drogowej (`ST_Union(ST_Buffer(..., 'quad_segs=3'))`, `singleflight` + `pg_advisory_xact_lock`) oraz strumieniowy eksport odwiedzonych segmentów OSM `GET /api/discovery/export-segments` (`csv`, `json`, `geojson` w `service_export.go`).
- `internal/routing/`: A* / Dijkstra z przestrzennym ładowaniem podgrafu `WHERE r.geom && ST_MakeEnvelope(...)` po indeksie `idx_osm_road_edges_geom` i cache LRU 16×bbox (`cache.go`, `types.go`).
- `internal/parser/`: strumieniowy parser NMEA (`HaversineMeters / dtSec`, flaga `A`), GPX, CSV.
- `internal/jobs/`: kolejka zadań uploadu GPS (`POST /api/parser/upload`, `GET /api/parser/jobs`, `POST /api/parser/job/{job_id}/abort`).

## Historia decyzji i ustaleń
- 2026-12-09: Utworzenie kontekstu bazowego.
- 2026-12-18: Zastąpiono ładowanie całej tabeli `osm_road_edges` do RAM zapytaniem przestrzennym bbox (`a7d92db`), dodano nisko-RAM indeksowanie całej Polski (`7d44fc1`) i fallback katalogu uploadów (`1bade09`), wdrożono TrustedRealIP, zgody RODO/eksport konta, sesje mobilne oraz idempotentny ingest `/api/v1/telemetry/ingest`.
- 2026-12-23: Wdrożono orientację kierunku lotu po `heading`/śladzie i guard trójkątów (`internal/live/aviation_aircraft_details.go`), radialny splatting Gaussa `pad=4` dla kafelków heatmapy (`internal/features/features.go`) oraz scalony eksport przejechanych segmentów OSM `geojson_line` / `gpx_line` przez `ST_LineMerge(ST_Collect(geom))` (`internal/discovery/service_export.go`).
