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
