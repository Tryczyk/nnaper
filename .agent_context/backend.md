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
- 2026-12-24: `internal/jobs`: `Shutdown` czeka na zadania, potem zamyka `persistCh` (wcześniej panic); upload w trakcie zamykania = 503.
- 2026-12-24: 2FA w `internal/auth/second_factor.go`: kod TOTP (`users.totp_last_step`) i kod zapasowy zużywane jednym warunkowym `UPDATE`. `DELETE /auth/account` wymaga hasła i kodu 2FA. Złe hasło przy aktywnej sesji = 403 (401 wylogowuje klienta).
- 2026-12-24: `nnaper-server reset-password [--disable-2fa] <login>` (`main.go`, `admin_reset.go`).
- 2026-12-24: `APP_TIMEZONE` (`internal/apptz`): w SQL dni i godziny zawsze przez `nnaper_tz()` (migracja `00016`), `'UTC'` tylko dla znaczników kończących się na `Z`. `/api/trips` zwraca `day`.
- 2026-12-24: publiczny share `discovery` z cache 5 min (suma sieci 1 h, `discovery_stats.go`); ślad powyżej 50 000 pkt ma `truncated: true`.
- 2026-12-24: ingest mobilny ma własny limiter 60/min i zwraca `invalid_points`. Testy DB przez `internal/testdb`.
- 2026-12-24: `GET /api/live/fuel-prices` (`internal/live/fuel_prices.go`): finwire.pl, cache w pamięci 30 min, ostatnie dobre dane przy awarii. Źródło publikuje ceny dzień wcześniej, więc `current` wybiera data w Europe/Warsaw; wpis starszy niż 7 dni nie jest `current`.
- 2026-12-24: zakazy i nakazy skrętu: `internal/osm/turn_restrictions.go` (tabela `osm_turn_restrictions`, migracja `00017`), jednorazowe uzupełnienie istniejącej bazy przy starcie (`turns_backfilled`, bez pełnego importu), `internal/routing/turns.go` (`turnAllowed` w A*, także na punktach pośrednich). Pomijane: `via` będące drogą, zakazy czasowe (`restriction:conditional`), droga przechodząca przez węzeł zakazu (niejednoznaczna).
- 2026-12-24: `internal/refuels` (tabela `profile_refuels`, migracja `00018`): spalanie od pełna do pełna, dystans z licznika, a bez niego z GPS; poniżej 20 km brak wyniku. Tankowania są w eksporcie konta.
- 2026-12-24: `GET /api/trips/summary` (`internal/epochs/summary.go`): te same reguły podziału na przejazdy co `SegmentEpochsIntoTrips` (przerwa 15 min, skok 50 km), zmieniać razem, także w `internal/refuels`. Nowe drogi = ruch w kratkach ok. 100 m w ciągu 2 min od pierwszej wizyty. 3 mln punktów: miesiąc ok. 3 s, rok ok. 6 s, bez cache.
- 2026-12-24: `GET /api/live/fuel-prices?history=1` dodaje całą historię zmian.
- 2026-12-24: przejazdy z telefonu: `ingest_mobile.go` wpisuje zakres czasu do `mobile_snap_queue` (migracja `00019`), `internal/epochs/mobile_snap.go` dopasowuje do dróg po 2 min ciszy (najpóźniej 30 min), przy braku OSRM czeka. `geom` zostaje surowe. Punkty z telefonu rozpoznawane po `satellites = '[]'`: nie zmieniać tej wartości domyślnej.
- 2026-12-24: pokrycie dróg przyrostowo: wyzwalacze `epochs` zapisują zmienione komórki 0,005° do `profile_coverage_deltas`, `UpdateProfileCoverage` liczy tylko drogi wokół nich. Od zera: `needs_full`, ponad 3000 komórek, przycisk odświeżania, przebudowa dróg OSM. Pomiar (600 tys. punktów, sztuczna siatka ulic): całość 65 s, przejazd 26 km 3–13 s, 30 s jazdy 0,5 s. Zmiana SQL pokrycia lub odległości (22 m, 150 m) wymaga sprawdzenia marginesu 0,0017° w `updateChangedCells`.
- 2026-12-24: `SET LOCAL nnaper.snap_update = 'on'` sprawia, że wyzwalacz mgły dopisuje odcinek zamiast pełnej przebudowy. Tylko dla małych przesunięć punktów.
- 2026-12-24: OSRM `nearest` odrzuca drogi dalsze niż 50 m (dotyczy też importu plików).
- 2026-12-24: błąd w trakcie wysyłania strumienia: `httpx.AbortStream` zrywa połączenie, żeby klient nie dostał uciętego pliku jako poprawnego. `/api/export-data` ponad 500 tys. punktów przerzedza równomiernie (`X-Export-Total`, `X-Export-Step`).
- 2026-12-24: sesja przedłuża się przy używaniu (`touchSession`, zapis najwyżej co 10 min), limit rok od zalogowania; `/api/auth/me` odnawia ciasteczka.
- 2026-12-24: `PUT /api/refuels/{refuel_id}`: podmienia wszystkie pola, profil bez zmian.
- 2026-12-24: `internal/profilestats` to jedyne miejsce liczenia kilometrów profilu (`DistanceSQL`: długość `geom_line`, a bez dopasowania odcinek między punktami). Migracja `00020` wymusza przeliczenie.
- 2026-12-24: przerwany import odświeża statystyki i pokrycie, gdy cokolwiek zapisał (`worker.go`, `savedBeforeStop`). `ParseFile` zwraca statystyki także z błędem.
- 2026-12-24: `/api/trips` wyznacza granice przejazdów w SQL i wczytuje punkty tylko najnowszych (`newestTrips`).
- 2026-12-24: eksport konta: sekcje w `accountExportSections` (`legal_export.go`). Nowa tabela z danymi użytkownika musi tam trafić. Wcześniej eksport presetów czytał nieistniejącą tabelę `user_presets`.
- 2026-12-24: `internal/live/feed.go`: jeden zbiór w pamięci, przy awarii źródła ostatnia dobra kopia i ponowna próba po 2 min. Używają go `hydro.go` i `satellites.go` (orbity także na dysku, 6 h: CelesTrak blokuje częste pobieranie).
- 2026-12-24: czas pomiaru w danych hydro IMGW jest w UTC.
- 2026-12-24: `prefer_new_roads` w `/api/route/plan`: spośród pętli w granicach 15% od celu wygrywa ta z największą długością nowych dróg, limit liczenia 8 s (`autoroute.go`).
- 2026-12-24: GEOS 3.9 zwraca puste przecięcie dla linii biegnącej dokładnie N-S albo E-W; `coverageInsertSQL` używa dla nich siatki 1 mm. Stare pokrycie takich dróg poprawi dopiero pełne przeliczenie.
- 2026-12-24: `internal/badges`: odznaki liczone na żywo, bez zapisu w bazie. Nowa droga liczona jak w podsumowaniu miesiąca.
- 2026-12-25: trasy: stan A* w tablicach (indeks = stan+1), kopiec na wartościach, graf z rezerwacją miejsca (`dijkstra.go`, `newGraphSized`). Gdy graf okolicy jest w pamięci: ok. 128 → 66 ms i 134 → 49 MB na trasę. Pierwsza trasa w okolicy nadal czeka głównie na odczyt krawędzi z bazy jako GeoJSON (`loadEdgesInBBox`), to następne miejsce do przyspieszenia (WKB).
- 2026-12-25: `ReadPBFFromReader` rozpakowuje bloki równolegle (do 8 naraz), ale callbacki idą nadal w jednym wątku i w kolejności pliku. Cała Polska: 90 → 55 s na przebieg z wszystkimi callbackami, dane identyczne.
