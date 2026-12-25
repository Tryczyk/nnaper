# Plan Działania NNAPER (`P1`–`P14`)

Plan zoptymalizowany pod wykonywanie paczkami w świeżych czatach przez modele **Gemini Neon Low** oraz **Carbon Medium**. Każdy krok modyfikuje wyłącznie wskazane pliki (`Global Rule 2`), kończy się weryfikacją i atomowym `git commit` (`Global Rule 5`).

---

## Zatwierdzone decyzje i zasady wykonania

1. **Autobusy GPS + Wirtualne (`P3`):** przy włączeniu obu naraz **usuwamy deduplikację** (`seenGPSTrips` + filtr `< 0.9 km`) — pokazujemy równolegle zarówno pojazdy GPS, jak i wirtualne wg rozkładu, z wyraźnym **rozróżnieniem wizualnym** obu typów (ikona / obwódka / badge). Limit odpowiedzi (`maxTransitResponse`) i próg `span` zostają podniesione.
2. **Migracja na React 19 (`P10`–`P14`):** **Wariant 1 etapowo** — wszystkie główne panele UI (`Warstwy | Live | Styl`, `Planer trasy`) przenosimy do komponentów React 19, natomiast rdzeń `MapLibre GL JS` i tracker GPS zostają w czystym JS poza Reactem.
3. **Kolejność wdrożenia i podział na modele:**
   - **Etap I (szybkie wygrane — `[Neon Low]`):** `P1` → `P2` → `P5` → `P3`
   - **Etap II (baza, cache, migracje — `[Carbon Medium]`):** `P4` → `P6`
   - **Etap III (kamery i warstwy PBF/kafelki — `[Neon Low]`):** `P7` → `P8` → `P9`
   - **Etap IV (panele React — pojedynczo na końcu):** `P10` `[Neon Low]` → `P11` `[Neon Low]` → `P12` `[Neon Low]` → `P13` `[Carbon Medium]` → `P14` `[Carbon Medium]`

### Zasada przebudowy kontenerów Docker przy weryfikacji (`http://localhost:8080`)
- Zmiany w `web/` wymagają `npm run lint && npm run test:unit && npm run build`, a do przetestowania na działającym `http://localhost:8080`: `docker compose up -d --build tiles-server`.
- Zmiany w `internal/` / `migrations/` / `main.go` wymagają `go test ./...` oraz `docker compose up -d --build api`.

---

## Etap I — Szybkie wygrane (`Neon Low`: `P1` → `P2` → `P5` → `P3`)

### Paczka P1 `[Neon Low]`: Ustawienia konta, przyciski 2FA/hasła i Strefy prywatności
- **Pliki do zmiany:**
  - `web/src/features/auth/security-settings-ui.js`
  - `web/src/features/auth/privacy-share-ui.js`
  - `web/src/features/auth/settings-modal.js`
  - `web/src/styles/panel-settings.css`
- **Zadania:**
  1. Dodać brakującą klasę `.settings-btn-primary` w `web/src/styles/panel-settings.css` (spójną ze stylem `.export-btn-primary` w `web/src/styles/export.css`), aby przyciski `#btn-change-password-only`, `#btn-2fa-setup`, `#btn-2fa-enable`, `#btn-add-privacy-zone` i `#btn-create-share-link` były poprawnie ostylowane.
  2. Usunąć duplikat formularza hasła: w `settings-modal.js` zostawić tylko pola `Nazwa użytkownika` + `Adres e-mail` + przycisk `Zapisz konto`, a pola zmiany hasła zachować wyłącznie w sekcji `Zmiana hasła i bezpieczeństwo` w `security-settings-ui.js` (z checkboxem `#settings-revoke-other-sessions`).
  3. W `privacy-share-ui.js` poprawić atrybuty `#privacy-zone-radius` na `min="100" max="5000"` zgodnie z backendem (`MinZoneRadiusM=100`, `MaxZoneRadiusM=5000` w `internal/share/types.go`).
  4. Rozszerzyć tekst pomocniczy w `#settings-privacy-zones-section` (wyjaśnić wprost, że strefy ukrywają np. okolicę domu/pracy wyłącznie w publicznych linkach udostępnianych innym i rozcinają ślad wokół strefy, nie usuwając danych z własnego konta/mapy) oraz dodać przycisk `"Wskaż na mapie"` wypełniający `lat`/`lon` kliknięciem.
- **Weryfikacja:** `npm run lint && npm run test:unit && npm run build`, przebudowa `tiles-server` lub dev server + sprawdzenie modalu Ustawienia w przeglądarce (przyciski `Zmień hasło`, `Konfiguruj 2FA`, `Dodaj strefę` ostylowane, jeden formularz hasła, zero błędów w Console/Network).
- **Commit:** `fix(auth): style security/privacy buttons, deduplicate password form, clarify privacy zones`

---

### Paczka P2 `[Neon Low]`: Centrum Live — odchudzenie widoku Cen paliw (CPN)
- **Pliki do zmiany:**
  - `web/src/features/live/live-fuel-prices.jsx`
  - `web/src/features/live/live-fuel-chart.jsx`
- **Zadania:**
  1. W `live-fuel-prices.jsx` usunąć element `source` (`Źródło: ...`) oraz akapit `Najwyższe dozwolone ceny za litr w całej Polsce od ...`. Zostawić kafelki cen, ewentualną zapowiedź `upcoming` i wykres `<FuelChart />`.
  2. W `live-fuel-chart.jsx` usunąć zwijaną tabelę `<details className="fuel-chart-table"><summary>Tabela zmian</summary>...</details>`.
- **Weryfikacja:** `npm run lint && npm run test:unit && npm run build` + weryfikacja wizualna zakładki/karty `Ceny paliw` w przeglądarce (zero błędów konsoli).
- **Commit:** `refactor(live): remove fuel legal note, source footer and collapsible changes table`

---

### Paczka P5 `[Neon Low]`: Heatmapa — pojedynczy przejazd zielony, brak niebieskiej otoczki
- **Plik do zmiany:**
  - `internal/features/features.go`
- **Zadania:**
  1. W `features.go` (render kafelków PNG heatmapy, okolice linii `478–556`) zawęzić lub wyeliminować szeroką niebieską otoczkę rozmycia wokół osi drogi (`pad`/`sigma=1.65` dające halo przy niskiej gęstości brzegowej — ograniczyć zasięg rozmycia do rdzenia linii i podnieść próg odcięcia alfa dla brzegów pojedynczego śladu).
  2. W `heatmapColorForDensity()` (okolice `L114–159`) i obliczaniu `effectiveMax` (`L468–470`) skalibrować progi tak, aby drogi przejechane 1 raz wpadały jednoznacznie w **kolor zielony** (`#10b981`), średnia częstość w żółto-pomarańczowy, a wielokrotne powtórzenia (np. dom/miasto bazowe) w czerwony.
- **Weryfikacja:** `go test ./internal/features/...` + `docker compose up -d --build api` + test w przeglądarce na trasie z 1 przejazdem (czysta zieleń bez niebieskiego halo) oraz częstej trasie (czerwony), czysta konsola.
- **Commit:** `fix(heatmap): calibrate single-pass tracks to green and remove blue edge halo`

---

### Paczka P3 `[Neon Low]`: Autobusy GPS + Wirtualne naraz (bez deduplikacji, wizualne rozróżnienie)
- **Pliki do zmiany:**
  - `internal/live/transit_cache.go`
  - `internal/live/transit_multi.go`
  - `internal/live/gtfs_queries.go`
  - `web/src/features/live/live-transit.js`
  - `web/src/features/live/live-layers-setup.js` (i ewent. ikony w `live-icons.js`)
- **Zadania:**
  1. W `transit_multi.go` (`mode == "all"`, okolice `L228–252`) **usunąć pomijanie kursów rozkładowych** po `seenGPSTrips` oraz po odległości `< 0.9 km` — zwracać jednocześnie oba zestawy (`gps` i `schedule`) bez deduplikacji.
  2. W `transit_cache.go:28` podnieść `maxTransitResponse` (`2500` → np. `6000`) i w `transit_multi.go` pilnować uczciwego limitowania per źródło (`gps` + `schedule`), tak aby pojazdy GPS nie ucinały całej puli wirtualnych autobusów w tablicy odpowiedzi.
  3. W `gtfs_queries.go:99` podnieść limit `span > 4.5` dla `sp.Kind == "urban"` (np. do `8.5` lub wybierać feedy najbliższe środka widoku).
  4. W `live-layers-setup.js` / `live-icons.js` wyraźnie wizualnie rozróżnić warstwę GPS (`live-transit-layer`) i warstwę wirtualną (`live-virtual-layer`), np. innym odcieniem/obwódką lub stylem ikony/etykiety, a w `live-transit.js` zweryfikować równoczesne włączanie i odświeżanie obu warstw w dowolnej kolejności.
- **Weryfikacja:** `go test ./internal/live/...` + `npm run lint && npm run test:unit && npm run build` + `GET /api/live/transit?bbox=18.3,54.2,19.0,54.6&kind=urban&mode=all` zwraca zarówno pojazdy `gps`, jak i `schedule`; test obu przełączników naraz w przeglądarce.
- **Commit:** `feat(live): render GPS and virtual schedule buses simultaneously without deduplication`

---

## Etap II — Wydajność, baza i rozdzielczość Mgły (`Carbon Medium`: `P4` → `P6`)

### Paczka P4 `[Carbon Medium]`: Eliminacja timeoutów 15 s (Odznaki, Statystyki odkrycia, Podsumowania, Mgła stats)
- **Pliki do zmiany:**
  - `internal/foggrid/sync.go` & `internal/foggrid/osm_roads.go`
  - `internal/badges/badges.go`
  - `internal/epochs/summary.go`
  - `internal/discovery/service_overview.go` & `internal/discovery/service_units_street.go`
  - `internal/profilestats/profilestats.go`
  - `main.go` (asynchroniczny warm-up przy starcie)
  - `web/src/core/api.js` / wywołania w `stats-modal.jsx` i `fog-of-war.js`
- **Przyczyna z logów:**
  - `apiFetch()` w `web/src/core/api.js:68` ma sztywne `timeoutMs = 15000`, powodując `500 context canceled` na `/api/stats/badges`, `/api/fog/stats` i `/api/discovery/overview`.
  - `foggrid/sync.go` przez `ensureOSMData()` uruchamia ciężkie `BuildOSMRoadData()` (`5,45 mln` krawędzi `osm_road_edges`), mimo że `osm_discovery_grid_chunks` (`9 025` wierszy) leży już gotowe w PostGIS.
  - `badges.go` (`daysSQL`) za każdym razem liczy oknowe `ST_DistanceSphere(LAG(pt) OVER ...)` na wszystkich epokach użytkownika.
- **Zadania:**
  1. W `foggrid`: rozdzielić wczytywanie samych masek chunków z `osm_discovery_grid_chunks` / zapisanych chunków użytkownika od pełnego grafu krawędzi do dopasowania luk GPS; dodać asynchroniczny warm-up w `main.go` przy starcie oraz cache dla `GetStats` inwalidowany w `InvalidateUser`.
  2. W `badges.go`: oprzeć `daysSQL` o gotową długość `geom_line` (bez kosztownego oknowego `ST_DistanceSphere` gdy linia istnieje) oraz dodać pamięć podręczną odpowiedzi per `(userID, maxEpochID)` z krótkim TTL / inwalidacją przy uploadzie.
  3. W `epochs/summary.go` i `discovery/`: dodać lekki cache wyników per `userID+profileID+latestEpoch` i sprawdzać czystość pokrycia bez zbędnego blokowania równoległych żądań.
  4. Dla pierwszego wyliczenia w `stats-modal.jsx` i `fog-of-war.js` podać wyższy `timeoutMs` (np. `45000`) lub nie rzucać błędu 500 przy jeszcze trwającej synchronizacji w tle.
- **Weryfikacja:** `go test ./internal/foggrid/... ./internal/badges/... ./internal/discovery/... ./internal/epochs/...` + test HTTP i w przeglądarce po cold-start kontenera `api`: `Odznaki`, `Statystyki odkrycia`, `Podsumowanie miesiąca/roku` i `Mgła wojny` ładują się z kodem `200` bez wiszenia na `Liczenie...`.
- **Commit:** `perf(api): optimize fog grid chunk loading, badges SQL and stats caching`

---

### Paczka P6 `[Carbon Medium]`: Mgła wojny — 100% krycia na wierzchu + ~10 m rozdzielczość (`ZCell=21`) + migracja DB
- **Pliki do zmiany:**
  - `web/src/map/fog-of-war.js`
  - `internal/foggrid/coords.go`
  - `internal/foggrid/sync_workers.go`, `sync_helpers.go`, `floodfill.go`, `dissolve_mvt.go`
  - Nowa migracja SQL w `migrations/` (czyszcząca/wersjonująca stare chunki `Z=20`)
- **Zadania:**
  1. W `fog-of-war.js`:
     - Ustawić `'fill-opacity': 1.0` na warstwie `nnaper-fog-fill-layer` (`#060b17`).
     - Zmienić `getInsertBeforeLayerId()` tak, aby warstwa `nnaper-fog-fill-layer` i `nnaper-fog-edge-layer` były dodawane **nad etykietami miast/ulic, POI i warstwami mapy** (pod nieodkrytą mgłą nie widać nic z mapy pod spodem; opcjonalnie zostawić powyżej tylko aktualną linię nawigacji/śladu GPS).
  2. W `internal/foggrid/`:
     - Zmienić `ZCell` z `20` (~25 m) na **`21`** (~11–12 m w Polsce) oraz `ZChunk` z `12` na **`13`** (utrzymując `ChunkShift = 8`, czyli `256×256` komórek i `8192` bajtów na chunk w bazie).
     - Zweryfikować promień rysowania śladów (w metrach/komórkach przy `Z=21`) w `sync_workers.go` oraz przeliczniki powierzchni w `coords.go`.
     - Dodać migrację czyszczącą stare przeliczenia chunków (`osm_discovery_grid_chunks`, `user_discovery_grid_chunks`, `profile_discovery_grid_chunks` + `osm_discovery_grid_meta`), aby serwer wyliczył spójne chunki `Z=21`.
  3. Kafelki MVT i statystyki w `fog-of-war.js` nie blokują interfejsu w nieskończoność przy włączaniu (natychmiastowe renderowanie dostępnych chunków).
- **Weryfikacja:** `go test ./internal/foggrid/...` + restart `api` z nową migracją -> włączenie `Mgły wojny` w przeglądarce: nieodkryty teren całkowicie zasłonięty (`opacity 1.0`), cienkie korytarze ok. 10 m wzdłuż dróg.
- **Commit:** `feat(fog): upgrade discovery grid to zoom 21 (~11m) and make fog opaque above map layers`

---

## Etap III — Kamery, pełne POI i rozbicie warstw PBF (`Neon Low`: `P7` → `P8` → `P9`)

### Paczka P7 `[Neon Low]`: Kamery drogowe — rozbudowa źródeł PL + Świat
- **Plik do zmiany:**
  - `internal/live/cameras.go` (+ testy w `internal/live/`)
- **Zadania:**
  1. W `fetchOSMWebcams()` (`cameras.go:716-789`) podnieść `LIMIT 500` na `5000` z filtrem `bbox` w SQL i rozszerzyć `resolveOSMWebcamPreview()` o dodatkowe obsługiwane formaty bezpiecznych podglądów z OSM.
  2. Dodać nowe publiczne, darmowe źródła kamer drogowych/ruchu w Polsce i Europie/świecie (w miarę dostępności otwartych, bezpłatnych feedów ITS/GDDKiA/zagranicznych API krajowych) przy zachowaniu ścisłej białej listy hostów w `isAllowedCameraImageURL()` przeciw SSRF.
  3. Zwiększyć limit zwrotu `maxCams` z `600` do `1500` i upewnić się, że kafelki/klastry działają płynnie.
- **Weryfikacja:** `go test ./internal/live/...` + wywołanie `/api/live/cameras?bbox=14,49,24.2,55` -> widoczny przyrost liczby kamer z działającymi podglądami w popupie.
- **Commit:** `feat(live): expand road camera sources in Poland and globally`

---

### Paczka P8 `[Neon Low]`: Katalog warstw z PBF/DB + wszystkie POI na mapie
- **Pliki do zmiany:**
  - `internal/osm/service.go`, `main.go`
  - `web/src/map/layers.js`
  - `web/src/map/poi-popup.js`
- **Zadania:**
  1. Dodać lekki endpoint `GET /api/osm/layers-catalog` zwracający z cache/metadanych listę rzeczywistych `category -> subclass` i typów `highway` obecnych w `osm_pois`, `osm_infrastructure` i `osm_road_edges` (z liczbą obiektów; budowane w tle przy indeksacji/starcie, zero skanu przy zapytaniu HTTP).
  2. W `layers.js` podpiąć zarejestrowane źródło `osm-pois-source` (`/api/poi/{z}/{x}/{y}.pbf`) pod osobne warstwy pokrywające wszystkie kategorie POI (`cinema`, `theatre`, `museum`, `library`, `school`, `university`, `fuel`, `charging_station`, `tourism`, `hotel`, `viewpoint`, `attraction`, sklepy, gastronomia, zdrowie, kult).
  3. Upewnić się, że `poi-popup.js` otwiera szczegóły dla każdej z nowych warstw `osm-pois-source`.
- **Weryfikacja:** `go test ./internal/osm/...` + `npm run lint && npm run build` + kliknięcie w przeglądarce m.in. kina, hotelu i stacji ładowania EV.
- **Commit:** `feat(map): add /api/osm/layers-catalog and render all osm-pois categories on map`

---

### Paczka P9 `[Neon Low]`: Rozbicie dróg (Autostrady vs Ekspresówki) + wszystkie warstwy OpenMapTiles
- **Pliki do zmiany:**
  - `web/src/map/layers.js`
  - `web/src/map/layer-config.js`
- **Zadania:**
  1. Rozbić zbitą warstwę `'Drogi/Autostrady i ekspresówki'` (`motorway`, `trunk`, `primary`) na niezależne warstwy zarówno dla lokalnych PMTiles, jak i `buildGlobalVectorLayers()` + zaktualizować `GLOBAL_LAYER_MIRROR`:
     - `Drogi/Szybkiego ruchu/Autostrady` (`class == 'motorway'`, bez łącznic `ramp != 1`)
     - `Drogi/Szybkiego ruchu/Ekspresówki` (`class == 'trunk'` lub `expressway == 1`)
     - `Drogi/Szybkiego ruchu/Węzły i łącznice` (`ramp == 1`)
     - `Drogi/Sieć podstawowa/Drogi krajowe` (`primary`), `Wojewódzkie` (`secondary`), `Powiatowe` (`tertiary`)
     - `Drogi/Sieć lokalna/Osiedlowe i gminne` (`minor`), `Dojazdowe i parkingi` (`service`), `Gruntowe` (`track`/`unpaved`)
  2. Dodać warstwy dla pozostałych dotąd nieużywanych warstw OpenMapTiles (`water`, `waterway`, `water_name`, `landcover`, `landuse`, `park`, `aeroway`, `aerodrome_label`, `mountain_peak`, `housenumber`).
- **Weryfikacja:** `npm run lint && npm run test:unit && npm run build` + w przeglądarce osobne włączanie samych autostrad bez ekspresówek.
- **Commit:** `feat(map): split motorway/expressway/primary roads and enable missing OpenMapTiles layers`

---

## Etap IV — Przebudowa głównych paneli w React 19 (`P10`–`P14`)

> [!IMPORTANT]
> Rdzeń `MapLibre GL JS` i rejestrator GPS zostają poza Reactem (`Wariant 1`). Komponenty Reacta komunikują się przez cienkie kontrolery/eventy.

### Paczka P10 `[Neon Low]`: React — zunifikowany lewy panel (`Warstwy` | `Live` | `Styl`) + Przystanki
- **Pliki do zmiany:**
  - Nowe `web/src/features/panel/LeftPanelShell.jsx` (+ dedykowany plik CSS)
  - `web/index.html` (zastąpienie podwójnych kontenerów `#menu` i `#live-center-panel` wspólnym punktem montowania)
  - `web/src/main.js`
- **Zadania:** Połączyć `#menu` (`Sterowanie Warstwami`) i `#live-center-panel` (`Centrum Live`) w jeden spójny lewy panel z 3 zakładkami (`Warstwy`, `Live`, `Styl`), stałym paskiem przełączników (`Heatmapa`, `Mgła wojny`, `Mapa 3D`, `Budynki 3D`) oraz włączyć przystanki (`Przystanki & Dworce`) w spójną stylistykę panelu.
- **Weryfikacja:** `npm run lint && npm run build` + sprawdzenie zwijania/rozwijania i przełączania 3 zakładek na desktopie i mobile w przeglądarce.
- **Commit:** `feat(ui): unify left drawer into React LeftPanelShell with Warstwy, Live and Styl tabs`

---

### Paczka P11 `[Neon Low]`: React — wielopoziomowe N-poziomowe drzewo warstw z drążeniem
- **Pliki do zmiany:**
  - Nowe `web/src/features/panel/LayerTreeTab.jsx`, `web/src/features/panel/layerTreeData.js`
  - `web/src/map/layer-tree-builder.js`
- **Zadania:**
  1. Zastąpić płaskie 2-poziomowe drzewo rekurencyjnym drzewem o dowolnej głębokości (`Drogi -> Szybkiego ruchu -> Autostrady` / `POI -> Usługi -> Ładowarki EV`), z obsługą `indeterminate` i licznikiem aktywnych podwarstw.
  2. Zasilać gałęzie POI/Infrastruktury danymi z `/api/osm/layers-catalog` (paczka P8).
  3. Dodać opcję **"Rozbij z widocznych kafelków"** (`map.querySourceFeatures()`), pozwalającą w trybie globalnym zejść do najniższych podklas widocznych na ekranie.
- **Weryfikacja:** `npm run lint && npm run test:unit && npm run build` + rozwijanie 3–4 poziomów w głąb w przeglądarce.
- **Commit:** `feat(layers): implement recursive multi-level React layer tree with PBF and viewport drilldown`

---

### Paczka P12 `[Neon Low]`: React — migracja Centrum Live do zakładki `Live`
- **Pliki do zmiany:**
  - Nowe `web/src/features/live/LivePanelTab.jsx`, `LiveSearchBar.jsx`, `LiveTransitControls.jsx`
  - `web/src/features/live/live-manager.js`, `web/index.html`
- **Zadania:** Przenieść akordeony z `#live-center-panel` do komponentów Reacta w zakładce `Live` (w jednej stylistyce z `Warstwy` i `Styl`). Przy ISS dopisać zwięzłą wskazówkę skąd brana jest pozycja (GPS przeglądarki lub środek mapy). Usunąć statyczny HTML `#live-center-panel` z `index.html`.
- **Weryfikacja:** `npm run lint && npm run build` + test w przeglądarce wszystkich przełączników Live, liczników i wyszukiwarki.
- **Commit:** `refactor(live): migrate Live Center UI into React LivePanelTab`

---

### Paczka P13 `[Carbon Medium]`: React — nowy Panel Kolorowania (`Styl`) dla wszystkich warstw, Live i Analiz
- **Pliki do zmiany:**
  - Nowe `web/src/features/panel/StyleStudioTab.jsx`, `web/src/features/panel/styleLayerCatalog.js`
  - `web/src/map/layer-config.js`, `web/src/map/style-studio.js`
  - `web/src/features/live/live-layers-setup.js`
  - `web/src/map/fog-of-war.js`, `web/src/map/heatmap.js`
- **Zadania:**
  1. Zastąpić `<select>` wyszukiwalną listą z podglądem koloru/ikony, obejmującą również **wszystkie warstwy Live (nawet wyłączone)**, `Heatmapę` i `Mgłę wojny` (odblokować `nnaper-` w filtrze wykluczeń; ukryć techniczne `-casing` i `-focus`).
  2. Dodać kontrolki pasujące do typów: `icon-size` + `icon-opacity` + kolor SDF/obwódka dla `symbol` Live; zabezpieczenie wyrażeń data-driven (`SOR`, `AQI`, `Hydro`) przed fałszywym `#38bdf8` z opcjonalnym przełącznikiem na jednolity kolor własny; `raster-opacity`/`contrast`/`saturation` dla rastrów.
  3. Podpiąć automatyczne nakładanie zapisanych stylów z `LAYER_STORAGE_KEY` w `ensurePointLayer()`, `fog-of-war.js` i `heatmap.js` przy każdym włączeniu warstwy. Pipeta wyłączona na starcie (aktywowana świadomie przyciskiem).
- **Weryfikacja:** `npm run lint && npm run test:unit && npm run build` + w przeglądarce zmiana stylu Samolotów/Autobusów (działa po wyłączeniu i ponownym włączeniu) oraz Mgły wojny + reset do domyślnych.
- **Commit:** `feat(style): rebuild Style Studio in React with Live, Heatmap and Fog layer styling`

---

### Paczka P14 `[Carbon Medium]`: React — 3-etapowy Planer Trasy + Punkt startowy trasy rekreacyjnej
- **Pliki do zmiany:**
  - Nowe `web/src/features/routing/RoutePlannerPanel.jsx`, `Step1Places.jsx`, `Step2Weights.jsx`, `Step3Actions.jsx`
  - `web/src/features/routing/route-manager.js`, `web/src/features/routing/route-avoid-controls.js`
  - `web/index.html` (usunięcie starego `#route-planner-panel`)
- **Zadania:**
  1. Usunąć `#btn-route-unknown` (`"Zabierz mnie w nieznane"`).
  2. Wprowadzić czytelny **kreator 3-etapowy** (`1. Miejsca / Tryb` → `2. Wagi i przeszkody` → `3. Wynik i akcje` z możliwością powrotu między krokami):
     - **Krok 1:** Przełącznik trybu `Trasa A → B` vs `Trasa rekreacyjna`. W trybie rekreacyjnym dodać wyraźny **Punkt startowy do wpisania** (autouzupełnianie, zapisane miejsca, `Moja lokalizacja`, wskazanie z mapy), pola `Długość km`, `Czas min`, `Pętla powrotna` i checkbox `Preferuj nieodkryte drogi`.
     - **Krok 2:** Suwaki wag (`0–9`) i punkty unikania.
     - **Krok 3:** Dystans/czas, alternatywy i klarownie opisane przyciski: `Nawiguj`, `Symuluj`, `Otwórz w Google`, `Pobierz GPX (1:1)` (plik na dysk), `Zapisz na koncie` (chmura profilu) i `Zapisz w pamięci aplikacji (offline)` (lokalna pamięć IndexedDB bez sieci, z wyraźnym podpisem różnicy).
- **Weryfikacja:** `npm run lint && npm run test:unit && npm run build` + w przeglądarce pełny przejazd kreatora w obu trybach (w tym wpisanie startu trasy rekreacyjnej w innym mieście) i sprawdzenie czystości konsoli.
- **Commit:** `feat(routing): redesign Route Planner into 3-step React wizard with recreational start point`
