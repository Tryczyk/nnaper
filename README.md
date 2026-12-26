<p align="center">
  <img src="assets/header.svg" alt="NNAPER Header" width="100%" />
</p>

# NNAPER — Self-Hosted Platforma Telemetrii GPS, Analizy OSM, CANARD i Warstw Na Żywo

Wysokowydajna, self-hosted platforma kartograficzna i telemetryczna zbudowana w **Go 1.26**, **PostgreSQL 16 + PostGIS 3.4**, **OSRM**, **MapLibre GL + PMTiles**, **Vite 8** i **Caddy 2**.

Łączy strumieniowy parser śladów GPS (`NMEA`, `GPX`, `CSV`), dociąganie tras do dróg (**Map Matching OSRM**), pełną 9-poziomową statystykę odkrycia dróg OSM (**Ziemia → Ulica**), inteligentny grafowy planer tras z kalkulatorem paliwa, pełną bazę **fotoradarów, odcinkowych pomiarów prędkości (OPP) i kamer RedLight (CANARD GITD + OSM)** oraz warstwy na żywo z otwartych darmowych API (**samoloty ADS-B, statki AIS, kamery drogowe, utrudnienia drogowe i radar opadów RainViewer**).

---

## Główne możliwości

### 1. Centrum Live — Warstwy na żywo (100% darmowe, otwarte API — zero kluczy)
Dedykowany, szeroki panel **Centrum Live** (`360 px`) z 5 sekcjami akordeonowymi, licznikami, filtrami i natychmiastową wyszukiwarką lotnisk, portów, dworców PKP i przystanków (`/api/live/*`):
* **Lotnictwo PRO (ADS-B + Lotniska + Trasy i Ślady)** (`/api/live/aircraft`, `/api/live/aircraft/details`, `/api/live/airports`):
  * Wielokomórkowe kafelkowanie `adsb.lol`/`adsb.fi` + buforowany globalny snapshot `OpenSky Network`.
  * **Lotniska świata i Polski (`OurAirports`, Public Domain)** z filtrami kategorii (`Duże / Średnie / Małe / Heliporty`), kodami ICAO/IATA i elewacją.
  * Kliknięcie dowolnego samolotu pokazuje **zdjęcie maszyny** (bezpieczne proxy), **trasę `Origin → Cel` (`adsbdb.com`)** oraz rysuje **przebyty ślad lotu (`OpenSky /tracks`)** i **łuk ortodromiczny do lotniska docelowego**.
* **Żegluga Morska PRO (Global AIS + 5410 Portów WPI)** (`/api/live/ships`, `/api/live/ships/tiles/{z}/{x}/{y}.pbf`, `/api/live/ships/vessel/{mmsi}/track`, `/api/live/ports`):
  * Globalne kafelki wektorowe `Open Waters AIS` (fallback `Digitraffic Marine AIS`) z filtrem typu jednostki (`Towarowe / Tankowce / Pasażerskie / Rybackie`).
  * Warstwa **5410 portów morskich (`NGA World Port Index`)** z głębokościami toru wodnego i nabrzeży; kliknięcie statku rysuje **24h ślad rejsu AIS** oraz **kurs do dopasowanego portu docelowego**.
* **Transport Publiczny & Kolej PKP (Cała Polska: GPS + GTFS + Tablice LED)** (`/api/live/transit`, `/api/live/transit/stops`, `/api/live/transit/departures`, `/api/live/transit/trip`, `/api/live/transit/catalog`):
  * **Wielomiejski GPS na żywo**: **Gdańsk (ZTM)**, **Kraków (ZTP — 3 strumienie GTFS-RT Protobuf: tramwaje, MPK, Mobilis)**, **Poznań (ZTM — GTFS-RT Protobuf)**, **Szczecin (ZDiTM API v1)**.
  * **Ogólnopolski silnik GTFS i interpolacja pojazdów bez GPS**: **Kolej PKP Intercity, Polregio, SKM, KM, WKD, Koleje Śląskie i regionalne (`polish_trains.zip`)** oraz miasta (**Warszawa, Śląsk GZM, Bydgoszcz, Toruń, Lublin, Rzeszów, Białystok, Kielce, Radom, Elbląg, Wejherowo, Gorzów Wlkp.**) z rozróżnieniem `GPS na żywo` vs `Wg rozkładu GTFS`, filtrami linii/miasta i rysowaniem trasy kursu na mapie.
  * **Przystanki & Dworce PKP + Tablice odjazdów LED na żywo**: kliknięcie dowolnego przystanku lub dworca PKP otwiera tablicę odjazdów (real-time dla Gdańska, Szczecina i Krakowa + rozkłady GTFS z agregacją peronów `parent_station` dla całej Polski).
* **Ceny paliw (CPN)** (`/api/live/fuel-prices`): maksymalne ceny Pb95, Pb98 i ON w Polsce z obwieszczeń Ministra Energii (`finwire.pl`, CC BY 4.0), ze zmianą względem poprzednich i wykresem od marca 2026. Kalkulator paliwa w planerze trasy sam wstawia cenę wybranego paliwa.
* **Dziennik tankowań** (`/api/refuels`): litry, koszty, rzeczywiste spalanie i koszt kilometra liczone od pełna do pełna (dystans z licznika albo z nagranych przejazdów), edycja i eksport CSV. Dziennik podróży pokazuje na tej podstawie szacunkowy koszt paliwa każdego przejazdu.
* **ISS i satelity** (`/api/live/satellites`): pozycje na żywo, tor lotu i godziny przelotów nad użytkownikiem z informacją, czy będzie je widać.
* **Odznaki i serie** (`/api/stats/badges`): progi kilometrów, gmin, powiatów i województw, dni jazdy i dni z nową drogą z rzędu.
* **Zabierz mnie w nieznane**: pętla o zadanym czasie przez jak najwięcej nieprzejechanych dróg (`prefer_new_roads` w `/api/route/plan`).
* **Podsumowanie miesiąca i roku** (`/api/trips/summary`): kilometry, nowe drogi, najdłuższy przejazd i porównanie z poprzednim okresem.
* **Pogoda & Środowisko**:
  * **Animowany radar opadów (`RainViewer`, 2h / 13 klatek)** z odtwarzaczem osi czasu.
  * **Stany rzek IMGW-PIB** (`/api/live/hydro`): ok. 880 wodowskazów, kolor według stanu ostrzegawczego i alarmowego.
  * **Burze**: wyładowania z satelity Meteosat (EUMETSAT, obraz co 5 min, opóźnienie ok. 15 min).
  * **Pogoda na trasie** (`/api/route/weather`): temperatura, opad i wiatr na godzinę dojazdu, z ostrzeżeniami (Open-Meteo; darmowe tylko do użytku niekomercyjnego).
  * **Pogoda i ostrzeżenia IMGW-PIB** (`/api/live/weather` — 62 stacje synoptyczne + alerty st. 1–3).
  * **Jakość powietrza GIOŚ** (`/api/live/air-quality` — ~288 stacji w całej Polsce: indeks AQI, PM10, PM2.5, NO₂, O₃, SO₂).
* **Drogi & Kamery na żywo** (`/api/live/cameras`, `/api/live/camera-image`, `/api/live/incidents`): aktywne kamery `EismoInfo LT (LKS-94)`, `Fintraffic Digitraffic FI`, `Vegagerðin IS`, filtrowane `TRISTAR Gdynia`, `OSM` oraz utrudnienia drogowe (`Autobahn.de`, `Digitraffic`, `Gdańsk ZTM`).

### 2. Pełna baza Fotoradarów, OPP i RedLight (OSM + CANARD GITD)
* **Ulepszony indeksator `.osm.pbf` (`internal/osm`)**:
  * Wyciąga zarówno węzły `highway=speed_camera` / `enforcement=*`, jak i pełne relacje `type=enforcement` dla `maxspeed`, `average_speed` (**zarówno relacje drogowe, jak i węzłowe `from`/`to`/`device`**) oraz `traffic_signals` (**RedLight**).
  * Automatycznie generuje spójne bramki początkowe i końcowe OPP (`ST_LineMerge`), ignoruje tagi negatywne (`crossing=no`, `traffic_calming=no`) oraz indeksuje publiczne kamery `webcam`.
* **Moduł CANARD (`internal/canard`)**:
  * Dedykowana tabela `canard_devices` (migracja `00008`) łączona w locie z `osm_infrastructure` w kafelkach MVT (`/api/infrastructure/{z}/{x}/{y}.pbf`) z deduplikacją przestrzenną (80 m) i priorytetem metadanych CANARD.
  * Wbudowany zestaw bazowy głównych odcinków OPP i skrzyżowań RedLight (działa nawet w trybie 100% offline), automatyczna synchronizacja Overpass (`CANARD_AUTO_SYNC=true`) z rotacją mirrorów oraz endpointy:
    * `GET /api/canard/status` — liczniki fotoradarów, OPP i RedLight,
    * `POST /api/canard/sync` (admin) — synchronizacja w tle,
    * `POST /api/canard/import` (admin) — bezpośredni import własnego pliku GeoJSON CANARD.
* **Klikalne popupy infrastruktury**: kliknięcie dowolnego fotoradaru, odcinka OPP lub kamery RedLight pokazuje znak ograniczenia prędkości (B-33), numer drogi, miejscowość, kierunek, model urządzenia i źródło (`CANARD GITD` / `OpenStreetMap`).

### 3. Strumieniowy parser GPS, Map Matching OSRM i Playback HUD
* **Obsługiwane formaty**: `NMEA 0183` (`.txt`, `.log`, `.nmea` — `$GPRMC`, `$GPGGA`, `$GPGSV`, `$GSENSORD`), `GPX` oraz `CSV` (automatyczne wykrywanie nagłówków, UTF-8 byte-safe chunking dużych plików).
* **Filtry jakości NMEA**: profile (Samochodowy, Rowerowy/Pieszy, Lotniczy/Dron, Ścisły/Geodezyjny, Brak filtrów, Własny).
* **Wygląd mapy**: satelita, plan jasny lub ciemny; w planach po przybliżeniu miasto 3D (w dzień i w nocy), z przełącznikiem 2D/3D. Kształty dachów, drzewa, auta i latarnie są poglądowe.
* **Widok globu**: cała Ziemia z gwiazdami, światłami miast i satelitami na ich prawdziwych wysokościach; kliknięcie satelity pokazuje jego orbitę, wysokość i prędkość.
* **Niebo na globie**: prawdziwa granica dnia i nocy, chmury z satelitów pogodowych, zorza polarna z prognozą dla Polski oraz lot kamery za ISS (także 30× szybciej).
* **Trzęsienia ziemi**: koła na globie według siły, pulsujące z ostatniej doby; kliknięcie pokazuje miejsce, głębokość i czas.
* **Wiatr na żywo**: smugi płynące z wiatrem na całej Ziemi, na globie i na zwykłej mapie.
* **Autobusy i tramwaje w 3D**: pojazdy na żywo jako modele jadące ulicami miasta 3D, z numerem linii i lotem kamery za wybranym. Między odczytami GPS trasa i wygląd pojazdu są przybliżone.
* **Słońce i pogoda w mieście 3D**: cienie i zmierzch według godziny (suwak czasu), a do tego deszcz, śnieg i mgła z prognozy dla oglądanego miejsca.
* **Odtwarzacz trasy (Playback)**: płynny WebGL replay, diagram G-G na offscreen canvas, profil wysokości, satelity GNSS (Skyplot / orbita MEO) oraz eksport wybranego dnia do **HTML offline**, **PNG**, **SVG**, **GIF** (kodowanie LZW w Web Workerze), **GPX**, **CSV**, **GeoJSON** i **KML**.

### 4. Statystyki odkrycia sieci drogowej (9 poziomów: Ziemia → Ulica)
* Indeksowanie granic administracyjnych i sieci ulic bezpośrednio z `.osm.pbf` (globalna kompatybilność dla dowolnego regionu świata; domyślnie `pomorskie.osm.pbf`).
* Izolowane per profil i per użytkownik wyliczanie pokrycia dróg (`/api/discovery/overview`, `/units`, `/search`, `/map-streets`, `/refresh`).

### 5. Zaawansowany Planer Tras + Raport Trasy (CANARD + IMGW) + Kalkulator Paliwa
* Grafowy silnik A* w RAM (`internal/routing`) podzielony na moduły (`types`, `graph`, `planner`, `autoroute`, `waypoints`, `handlers`):
  * Strefy unikania z indywidualnym promieniem, wagi przeszkód (progi, przejścia, sygnalizacja, ronda, skrzyżowania, autostrady, już przebyte drogi), generator tras rekreacyjnych (pętle i otwarte), eksport **GPX 1:1** i linki **Google Maps**.
  * **Raport trasy (CANARD + IMGW)** (`POST /api/route/briefing`): po wyznaczeniu dowolnej trasy PostGIS skanuje korytarz 75 m wzdłuż polilinii pod kątem fotoradarów, odcinków OPP i kamer RedLight (posortowanych kilometrażem od startu, klikalne — natychmiastowy przelot mapy) oraz pobiera aktualną pogodę i aktywne ostrzeżenia IMGW-PIB na starcie, w połowie trasy i u celu.
  * **Kalkulator paliwa i kosztu przejazdu**: konfigurowalne spalanie (`L/100 km`) i cena paliwa (`zł/L`) wyliczane natychmiast pod statystykami każdej trasy.
  * **Narzędzia kartograficzne**: interaktywna **miarka odległości i powierzchni** (dystans, obwód, pole geodezyjne, etykiety odcinków, `Backspace`/`Esc`, kopiowanie współrzędnych) oraz trwała synchronizacja pozycji kamery z **hashem URL** (`#zoom/lat/lng[/bearing/pitch]`).

### 6. Bezpieczeństwo i Architektura
* **Sesje i CSRF**: tokeny sesji przechowywane wyłącznie w ciasteczku **`HttpOnly; SameSite=Lax`** (`nnaper_session`, opcjonalnie `Secure` przez `COOKIE_SECURE=true`) oraz nagłówku `Authorization: Bearer` dla klientów API. Mutujące żądania przeglądarki chronione wzorcem double-submit CSRF (`nnaper_csrf` + `X-CSRF-Token`). Zero tokenów w `localStorage` i zero `?token=` w URL.
* **RBAC i izolacja Gościa**: kolumna `users.role` (`user`/`admin`, bootstrap przez `ADMIN_BOOTSTRAP_USERNAME`), operacje administracyjne (`/api/osm/update/trigger`, `/api/canard/sync`, `/api/canard/import`) chronione przez `RequireAdmin()`. Tryb Gościa nigdy nie ujawnia danych prywatnych kont.
* **Migracje bazy danych (Goose)**: cały schemat PostgreSQL/PostGIS zarządzany deterministycznie przez wbudowane migracje w [`migrations/`](migrations/).
* **Frontend: ES Modules + React w wybranych panelach**: modułowa struktura (`web/src/core/`, `web/src/map/`, `web/src/features/`, `web/src/styles/`) budowana przez **Vite** bez globalnych `window.*` i bez zewnętrznych CDN (`maplibre-gl` oraz `pmtiles` w bundlu).
* **Twardy Caddyfile**: proxy same-origin `/api/*`, ścisłe nagłówki CSP (`script-src 'self'`), blokada dostępu do surowych plików `.pbf`/`.osrm`/`.env` (udostępniane wyłącznie `*.pmtiles`).

---

## Struktura projektu

```text
nnaper/
├── assets/                     # Logo, ikony i grafiki SVG
├── cmd/nnaper-parser/          # Narzędzie CLI parsera
├── internal/                   # Backend Go 1.26:
│   ├── auth/                   # Sesje HttpOnly, CSRF, RBAC, profile, presety, statystyki (N/S/E/W)
│   ├── cache/                  # Wspólna, ograniczona pamięciowo pamięć podręczna LRU z TTL
│   ├── canard/                 # Baza CANARD GITD (seed + Overpass sync + import GeoJSON)
│   ├── config/                 # Ładowanie i walidacja zmiennych środowiskowych
│   ├── dates/                  # Drzewo dat i przedziałów czasowych
│   ├── db/                     # Pula pgxpool + automatyczne migracje Goose
│   ├── discovery/              # 9-poziomowe statystyki odkrycia dróg OSM
│   ├── epochs/                 # CRUD epok, box-select, batch delete/translate, playback
│   ├── export/                 # Eksport punktów telemetrycznych
│   ├── features/               # Kafelkowa heatmapa PNG / MVT
│   ├── httpx/                  # Wspólne helpery JSON/błędów, walidacja UUID/dat, rate limiter
│   ├── jobs/                   # Kolejka zadań parsowania w tle z atomic state persistence
│   ├── live/                   # Proxy na żywo: ADS-B, globalny AIS + ślady, kamery, IMGW, ZTM, radar, Route Briefing
│   ├── osm/                    # Indeksator .osm.pbf, kafelki MVT infra/POI, lokalny geokoder, auto-updater
│   ├── parser/                 # Strumieniowy parser NMEA/GPX/CSV + OSRM map matching
│   ├── routing/                # Modułowy silnik grafowy A*, auto-route, waypoints
│   └── tiles/                  # Dynamiczne kafelki MVT śladów GPS
├── migrations/                 # Wbudowane migracje SQL (Goose 00001–00023)
├── web/
│   ├── index.html              # Główny szablon SPA
│   └── src/
│       ├── core/               # api, config, dom, drag-drop, events, geo, storage
│       ├── map/                # map-init (+ hash sync), layers, layer-config, layer-tree, style-studio, heatmap, poi-popup, search-bar, satellites, geolocation
│       ├── features/           # auth/, discovery/, export/ (+ gif-worker), live/, measure/, parser/, playback/, routing/
│       ├── styles/             # Modularny CSS (tokens, base, panels, route-planner, playback, style-studio, export, parser, discovery, responsive)
│       └── main.js             # Czysty punkt wejścia (zero window.*)
├── tests/
│   ├── unit/                   # Testy jednostkowe Vitest (jsdom)
│   ├── run_tests.js            # Kontrakty statyczne + testy integracyjne E2E API (ESM)
│   └── discovery_tests.js      # Testy akceptacyjne 9-poziomowego Discovery (ESM)
├── Dockerfile                  # Obraz backendu Go 1.26 + HEALTHCHECK
├── Dockerfile.web              # Wieloetapowy build Vite (Node 22) -> Caddy 2
├── docker-compose.yml          # Pełny stos: PostGIS, Go API, OSRM, downloader, Planetiler, Caddy
├── Caddyfile                   # Reverse proxy same-origin, CSP, cache i ochrona .pbf
└── .github/workflows/ci.yml    # GitHub Actions CI (Go -race, ESLint, Vitest, Vite, Docker)
```

---

## Szybkie uruchomienie (Docker Compose)

1. Skopiuj konfigurację przykładową i dostosuj hasła (szczególnie poza localhostem):
   ```bash
   cp .env.example .env
   ```
2. Uruchom pełny stos (PostGIS + Go API + OSRM + generator PMTiles + Caddy z bundlem Vite):
   ```bash
   docker compose up -d --build
   ```
3. Otwórz aplikację w przeglądarce:
   ```text
   http://localhost:8080/web/
   ```

> **Inny region świata niż Pomorskie?** Ustaw w `.env` własne `OSM_FILE_NAME`, `PMTILES_FILE`, `OSM_DOWNLOAD_BASE_URL` oraz opcjonalnie `CANARD_SYNC_BBOX`. Cała aplikacja (geokoder, statystyki N/S/E/W, discovery, routing, warstwy na żywo) działa globalnie.

---

## Tryb deweloperski (Lokalny frontend Vite z HMR)

Przy działającym backendzie API (`localhost:8000`) i serwerze kafelków PMTiles (`localhost:8080`):

```bash
npm install
npm run dev
```

Vite uruchomi serwer na `http://localhost:5173/web/` z proxy `/api` → `:8000` oraz `/osm_data` → `:8080`.

---

## Testy i weryfikacja

```bash
# Backend Go (vet, race detector, build)
go vet ./internal/... .
go test -race -count=1 ./internal/... .
CGO_ENABLED=0 go build .

# Frontend (ESLint, testy jednostkowe Vitest, build produkcyjny Vite)
npm run lint
npm run test:unit
npm run build

# Testy kontraktowe i E2E (testy na żywo uruchamiają się automatycznie gdy API działa na :8000)
npm run test:e2e

# Testy integracyjne z PostGIS (osobna baza testowa; bez TEST_DATABASE_URL testy DB łączą się z lokalną bazą lub są pomijane)
TEST_DATABASE_URL=postgresql://nnaper:nnaper@localhost:55432/nnaper_test NNAPER_REQUIRE_DB=1 go test ./...

# Smoke w przeglądarce na jednorazowym, pustym stosie (port 8080 musi być wolny)
node tests/e2e-browser/fixtures/make-pmtiles.mjs
docker compose -p nnaper_smoke -f docker-compose.smoke.yml up -d --build --wait
npm run test:browser:smoke
docker compose -p nnaper_smoke -f docker-compose.smoke.yml down

# Walidacja konfiguracji Docker
docker compose config -q
```

---

## Kluczowe zmienne środowiskowe (`.env`)

| Zmienna | Domyślna wartość | Opis |
| :--- | :--- | :--- |
| `POSTGRES_USER` / `POSTGRES_PASSWORD` / `POSTGRES_DB` | `nnaper` / `nnaper` / `nnaper_db` | Dane dostępowe PostgreSQL + PostGIS (zmień w produkcji!) |
| `COOKIE_SECURE` | `false` | Ustaw `true` za reverse proxy HTTPS |
| `ADMIN_BOOTSTRAP_USERNAME` | *(puste)* | Nazwa konta promowanego automatycznie do roli `admin` |
| `SESSION_TTL_DAYS` | `30` | Czas życia sesji w dniach |
| `MAX_UPLOAD_MB` | `100` | Limit rozmiaru przesyłanych plików GPS (MB) |
| `OSM_FILE_NAME` / `PMTILES_FILE` | `pomorskie.osm.pbf` / `pomorskie.pmtiles` | Nazwy plików mapy w katalogu `osm_data/` |
| `APP_TIMEZONE` | `Europe/Warsaw` | Strefa IANA, w której ślady są dzielone na dni i godziny |
| `OSM_AUTO_UPDATE_ENABLED` / `OSM_UPDATE_BASE_URL` | `false` / *(puste)* | Nocne diffy OSM (np. `https://download.geofabrik.de/europe/poland/updates`) |
| `PMTILES_REBUILD_IF_STALE` | `false` | Przebudowa kafelków przy starcie Compose, gdy PBF jest nowszy |
| `GLOBAL_HYBRID_ENABLED` | `true` | Dane spoza lokalnego regionu z publicznych serwerów (`GLOBAL_TILES_URL`, `GLOBAL_GEOCODER_URL`, `GLOBAL_OSRM_URL`, granice: `LOCAL_REGION_BBOX`) |
| `LEGAL_OPERATOR_NAME` / `LEGAL_OPERATOR_ADDRESS` / `LEGAL_CONTACT_EMAIL` | *(puste)* | Dane operatora na stronach `/web/legal/` |
| `CANARD_AUTO_SYNC` | `true` | Automatyczna synchronizacja fotoradarów/OPP/RedLight z Overpass |
| `CANARD_SYNC_BBOX` | `49.0,14.1,54.9,24.2` | Obszar synchronizacji urządzeń CANARD (`minLat,minLon,maxLat,maxLon`) |
| `WINDY_WEBCAMS_API_KEY` | *(puste)* | Opcjonalny klucz Windy Webcams v3 dla globalnych kamer |
