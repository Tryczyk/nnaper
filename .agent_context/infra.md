# Kontekst tematyczny: Infrastruktura i testy

## Środowisko
- `docker compose up -d`: `nnaper_db` (PostGIS 16-3.4, port 5432, `shm_size: 1gb`), `nnaper_osrm` (`poland.osrm*`, port 5000), `nnaper_api` (Go API, port 8000), `nnaper_tiles_server` (Caddy same-origin, port 8080).
- Szablony produkcyjne i dokumentacja: `Caddyfile.prod`, `docker-compose.prod.yml`, `SECURITY.md`, `capacitor.config.ts`, `docs/openapi.yaml`, `docs/MOBILE_SETUP.md`.
- Host WSL2: `C:\Users\Krzysztof\.wslconfig` (`memory=10GB`, `swap=16GB`). Docker Desktop wymaga utrzymywania procesu w oknie niekończącym Job Object (`Start-Process -Wait`).
- Caddy CSP (`Caddyfile`): same-origin `/api/*` i `/api/geocode`, `img-src` zawiera m.in. `upload.wikimedia.org`, `commons.wikimedia.org`, `thumb.wikimedia.org`.
- Testy Go: `go test -count=1 ./...`
- Testy frontendowe: `npm run lint`, `npm run test:unit`, `npm run build`
- Testy E2E: `$env:NNAPER_REQUIRE_LIVE='1'; node tests/run_tests.js`

## Historia decyzji i ustaleń
- 2026-12-09: Skonfigurowano synchronizację kontekstu między komputerami przez `C:\sync\napper\` (junctions + hardlink + `.git/info/exclude`).
- 2026-12-18: Przełączono konfigurację i artefakty OSM/PMTiles/OSRM na całą Polskę (`poland.*`), naprawiono CSP pod same-origin Caddy oraz miniatury herbów Wikimedia, dodano szablony produkcyjne (`docker-compose.prod.yml`, `Caddyfile.prod`), PWA oraz konfigurację Capacitor i OpenAPI 3.1.
- 2026-12-23: Zastąpiono dowiązania Syncthinga (`.agent_state.md`, `.antigravity`, `.agent_context`) fizycznymi plikami śledzonymi w repozytorium git i dodano `AGENTS.md` w katalogu głównym (`graphify-out` pozostaje poza gitem w `.git/info/exclude`).
- 2026-12-24: obraz API na `debian:trixie-slim` z `pyosmium` (`internal/osm/updater_tool.go`); `osm_data` w prod zapisywalne. `osrm/entrypoint.sh` buduje nowy graf w tle i podmienia go po zmianie PBF. PMTiles tylko przez `PMTILES_REBUILD_IF_STALE=true`.
- 2026-12-24: CI: PostGIS z `NNAPER_REQUIRE_DB=1`, `gofmt`, `govulncheck`, `npm audit`, test aktualizacji OSM w obrazie, Playwright `@smoke` na `docker-compose.smoke.yml` (pusta baza). Dependabot wyłączony na życzenie użytkownika (zakładał gałąź na każdą aktualizację).
- 2026-12-24: `Caddyfile.prod` ma nagłówki cache jak `Caddyfile`; Compose przekazuje `GLOBAL_*`, `APP_TIMEZONE`, `LEGAL_*`. Usunięto `AISSTREAM_API_KEY`.
- 2026-12-24: pobieranie map w `docker-compose.yml` idzie do pliku `.part` i dopiero gotowy plik dostaje właściwą nazwę. `Caddyfile` kompresuje odpowiedzi (`zstd gzip`).
- 2026-12-25: PostgreSQL w `docker-compose.yml` ma własne ustawienia pamięci (`POSTGRES_SHARED_BUFFERS`, `POSTGRES_EFFECTIVE_CACHE_SIZE`, `POSTGRES_WORK_MEM`, `POSTGRES_RANDOM_PAGE_COST` w `.env`), dobrane dla Dockera z 8 GB. Zysk na pełnej bazie Polski niezmierzony.
- 2026-12-25: Przełączono `.env.example` i `docker-compose.yml` na domyślny tryb API-only (cała Ziemia: OpenFreeMap + Photon + publiczny OSRM; `OSM_FILE_NAME=`, `PMTILES_FILE=`, `LOCAL_REGION_BBOX=`; PostGIS `256MB/1GB/8MB`). Serwisy `osrm`, `tiles-downloader`, `tiles-generator` przeniesiono do `profiles: ["local-osm"]` pod przyszły self-hosting produkcyjny.
- 2026-12-25: Procedura „odpal projekt” zapisana w `AGENTS.md` i `.antigravity/rules.md`: `docker info` → w razie potrzeby start Docker Desktop i oczekiwanie na daemon → `docker compose up -d` + weryfikacja gotowości → podanie klikalnego linku `[http://localhost:8080](http://localhost:8080)` (bez otwierania przeglądarki z izolowanego `run_command`).
- 2026-12-25: graphify: skill `/graphify` w `.claude/skills/graphify/`, `graphify-out/` w `.gitignore` (dotąd tylko lokalne `.git/info/exclude`, którego nie ma po sklonowaniu). `CLAUDE.md` zawiera `@AGENTS.md`, bo Claude Code przy istniejącym `CLAUDE.md` nie czyta samego `AGENTS.md`. Hooki z instalatora (`.claude/settings.json`) celowo pominięte.
- 2026-12-26: `init: true` przy `db` w Compose jest konieczne. Bez niego `pg_isready` ubity po przekroczeniu czasu trafiał pod Postgresa (PID 1), a ten uznawał go za awarię własnego procesu i restartował bazę (tak padł import granic Polski w ostatnim etapie).
