# Kontekst tematyczny: Frontend (Web UI)

## Kluczowe moduły
- Modułowy JavaScript (ES modules, Vite z podziałem `vendor-map`) + MapLibre GL JS + CSS w `web/src/`.
- PWA & dokumenty prawne: `web/public/manifest.webmanifest`, `web/public/sw.js` (tylko app shell `/web/` i `/assets/`), `assets/icon-{192,512}.png`, `web/public/legal/{terms,privacy,cookies,attributions}.html`.
- `web/src/features/auth/{auth-panel,session,settings-modal}.js`: checkbox akceptacji regulaminu przy rejestracji, stopka `.auth-legal-footer` z linkami prawnymi oraz przycisk eksportu danych konta `#btn-export-account-data` w ustawieniach.
- `web/src/map/mobile-nav.js` + `web/src/styles/responsive.css`: dolny pasek nawigacji mobilnej `#mobile-bottom-nav` (5 kart), wzajemnie wykluczające się szuflady i pełnoekranowe arkusze modali z obsługą `100dvh` i `env(safe-area-inset-*)`.
- `web/src/features/discovery/{discovery-manager,discovery-ui}.js` + `web/src/styles/discovery.css`: modal statystyk odkrycia (9 poziomów) oraz eksport odwiedzonych segmentów OSM (`#discovery-export-format`, `#btn-discovery-export`).
- `web/src/features/parser/parser-manager.js` + `web/src/styles/parser.css`: import GPS, polling `GET /api/parser/jobs` (`{jobs, active_jobs, history}`), wariant błędu `.parser-success-box.is-error`.
- `web/src/styles/{panels,route-planner,discovery}.css`: pełny zestaw klas przywróconych po modularnym refaktorze `7315deb`.
- `web/src/map/layers.js`: konfiguracja warstw MVT/PMTiles i ikon SVG.

## Historia decyzji i ustaleń
- 2026-12-09: Utworzenie kontekstu bazowego.
- 2026-12-18: Przywrócono 69 brakujących klas CSS z sprzed refaktoru (`a1fd082`), usunięto zduplikowane elementy Live DOM (`2796d2c`), naprawiono polling `/api/parser/jobs` (`1a5da35`), wdrożono responsywny tryb mobilny (`f4fc5f1`), PWA oraz dokumenty prawne/RODO (`bb449f7`, `36fb72b`).
- 2026-12-23: Naprawiono cofanie radaru 2h (`live-weather-roads.js`: 512px warstwy per klatka + debounce), zawijanie tabel popupów statków (`panel-poi-popups.css`) i link Wikipedii w portach (`live-popups.js`), przekazywanie `heading` samolotów (`live-aviation.js`), widoczność heatmapy i komunikat dla gościa (`heatmap.js`) oraz eksport scalonych linii OSM (`discovery-manager.js`, `web/index.html`).
- 2026-12-24: `offline-queue.js` scala paczki do 500 pkt, przypisuje je do konta, odkłada odrzucone (400/404/409/413/422) zamiast blokować kolejkę; panel nagrywania pozwala wysłać je do innego profilu lub usunąć. Raz wysyłana paczka zachowuje `client_batch_id`.
- 2026-12-24: linki `day`/`trip` wysyłały złe nazwy pól (zawsze 400) — `buildShareParams`. Data lokalna: `core/local-date.js`, nie `toISOString()`.
- 2026-12-24: `body { overflow: clip }` w `responsive.css`: zwinięty prawy panel poszerzał dokument i fokus przewijał stronę w bok.
- 2026-12-24: strony `web/public/legal/` wypełnia `legal.js` z `LEGAL_*` (runtime-config).
- 2026-12-24: karta „Ceny paliw — maksymalne (CPN)” na górze Centrum Live (`live-fuel-prices.js`), ładowana przy otwarciu panelu; to nie jest warstwa mapy.
- 2026-12-24: React 19 w wybranych panelach (lista w `.agent_state.md`, Zadanie 15), osadzany przez `core/react-root.jsx`; chunk `vendor-react` (~68 kB gzip). ESLint ma własną regułę `jsx/uses-vars` w `eslint.config.mjs`.
- 2026-12-24: `features/stats/` (React): dziennik tankowań i podsumowanie okresu, wspólne okno `stats-modal.jsx`, otwierane z panelu konta (`REFUELS_OPEN`, `SUMMARY_OPEN`). Wykres cen paliw: `features/live/live-fuel-chart.jsx` (SVG bez biblioteki), wspólne dane paliw w `fuel-prices-api.js`.
- 2026-12-24: kalkulator paliwa (`route-briefing.js`): klucz `nnaper_fuel_calc` ma pole `fuel` (`pb95`/`pb98`/`diesel`/`own`); ręczna zmiana ceny przełącza na `own`.
- 2026-12-24: testy managerów (`parser`, `export`, `navigation`, `route`) na prawdziwym `web/index.html` przez `tests/unit/helpers/app-dom.js`. Poprawione przy okazji: blok wznawiania sesji wklejony 3 razy w `navigation-manager.js` (odczyt IndexedDB przy każdym przeliczeniu), trasa pojawiająca się na mapie po zamknięciu planera.
- 2026-12-24: `gps-recorder.js`: punkty, których nie udało się zapisać w telefonie, czekają w pamięci (`unsaved`) z profilem, do którego należą. `startExternal()` zwraca `false`, gdy trwa ręczne nagrywanie; wstrzymane nagranie wraca po nawigacji. `capacitor.config.ts`: `android.useLegacyBridge` jest potrzebne wtyczce GPS w tle.
- 2026-12-24: `apiJson` ma `onResponse` (nagłówki) i zgłasza przerwane pobieranie (`INTERRUPTED`). `downloadBlob` jest w `core/dom.js`.
- 2026-12-24: koszt przejazdu: `features/stats/trip-cost.js`, liczony w przeglądarce z `/api/refuels`; bez zmierzonego spalania nic nie pokazuje.
- 2026-12-24: `satellite.js` przypięte do 6.0.2: wersja 7 ciąga WASM i psuje build Vite. `sunPos().rsun` to tam tablica, cień Ziemi liczony własną funkcją (`satellite-math.js`, ładowany dopiero po włączeniu warstwy).
- 2026-12-24: burze (`live-lightning.js`): kafelki WMS EUMETSAT prosto z przeglądarki, zawsze z jawnym `time` (odpowiedź jest cache'owana 7 dni); host w CSP obu Caddyfile.
- 2026-12-24: `route-weather.js`: prognoza pobierana dopiero po kliknięciu, żeby nie odpytywać Open-Meteo przy każdym przeliczeniu trasy.
- 2026-12-24: `gps-recorder.js` `start()`: nieudany start wraca do poprzedniego stanu i zgłasza błąd.
- 2026-12-25: wygląd mapy Satelita / Jasna / Ciemna (`map/basemap-{theme,state,mode,control}.js`). Każdy wygląd ma te same warstwy, przełączenie zmienia tylko właściwości (`applyStyleDiff`), więc trasy i warstwy na żywo zostają. Nie używać `setStyle`. Warstwy planu mają prefiks `base-` i są pomijane w drzewie warstw i Studiu stylów. Kolory ze Studia zapisują się osobno: `cfg.layers[id].light` / `.dark`.
- 2026-12-25: miasto 3D od z15 (`map/city/`): geometria z kafelków z14 w workerze, własna warstwa WebGL2 `base-city-3d`. Dachy, drzewa, auta, latarnie i okna są dorysowane (nie ma ich w danych). Bez WebGL2 lub przy włączonym terenie 3D wracają bryły `Budynki/Bryły 3D`. Wolne klatki (>30 ms) same wyłączają kolejne ozdoby (`economy`), telefon rysuje najwyżej 4 kafelki. W mieście 3D napisy z ziemi leżą pod budynkami (`placeGroundLayers`).
- 2026-12-26: widok globu (`map/globe/`), przycisk w `basemap-control.js`: rzut `globe` z MapLibre (od z12 sam przechodzi w płaską mapę, więc miasto 3D działa dalej). Dwie własne warstwy: `base-globe-sky` (gwiazdy, poświata, światła miast) i `base-globe-satellites`. Glob ma osobno zapamiętany wygląd, domyślnie ciemny (`nnaper_basemap_globe_mode`). Położenie kamery liczymy z `mainMatrix`, nie z prywatnych pól `map.transform`.
- 2026-12-26: satelity na globie: `/api/live/satellites`, prawdziwa wysokość, pozycje co 1 s (0,25 s z bliska), tylko do z5,5. `city-lights.bin` (14 kB) tworzy `scripts/map/generuj-swiatla-miast.mjs` z OpenFreeMap; mniejsze światła wokół miast są dorysowane.
- 2026-12-26: nazwy miejsc na mapie: `name:pl`, potem `name:latin`, potem `name`.
- 2026-12-26: `map/map-time.js`: jeden zegar mapy (suwak godziny, przyspieszony lot za ISS). Efekty nieba biorą czas stąd, nie z `Date`. `map/sun.js`: własny wzór na Słońce, bez ładowania satellite.js.
- 2026-12-26: glob: granica dnia i nocy, chmury i zorza to osobne przebiegi na cały ekran (`globe-earth-passes.js`), znikają przy zbliżeniu (z4–6,5). Wyglądy różnią się w `LOOK` w `globe-sky-layer.js`. Światła miast tylko po stronie nocnej, we wszystkich wyglądach.
- 2026-12-26: lot za ISS (`globe-follow.js`): odcinki `easeTo` po 10 s; ruch skończony przed czasem = przerwał użytkownik, więc lot się kończy. Do `easeTo` nie przekazywać `easing: undefined`: MapLibre rzuca wyjątek i mapa przestaje się rysować.
- 2026-12-26: wygląd `auto` („Według godziny”): jasny w dzień, ciemny, gdy Słońce jest niżej niż 2° pod horyzontem. `getBasemapChoice` = wybór, `getBasemapMode` = to, co widać. Na globie niedostępny.
- 2026-12-26: miasto 3D: kolory i cienie z `cityLight` (`city/city-light.js`), pogoda w `city/city-weather.js`. Deszcz, śnieg i mgła są na osobnym płótnie nad mapą (`weather-overlay.js`, 30 kl./s), więc nieruchoma mapa dalej nic nie rysuje.
- 2026-12-26: fotoradary po przeliczeniu trasy w nawigacji: znane przechodzą na nową trasę (`carryCamerasToRoute`), a pełny raport dochodzi zdarzeniem `ROUTE_CAMERAS_LOADED`.
