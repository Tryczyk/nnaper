# Kluczowe decyzje architektoniczne

- **2026-12-09 (zastąpione 2026-12-23):** Kontekst między czatami i reguły projektu były pierwotnie przechowywane poza gitem w `C:\sync\napper\` i podpinane przez `setup_links.ps1` oraz `.git/info/exclude`.
- **2026-12-18:** Węzły komunikacyjne i graf drogowy dla całej Polski (`5,44 mln` krawędzi) w PostGIS muszą być indeksowane strumieniowo w małych porcjach i odpytywane przez routing wyłącznie przestrzennie (`ST_MakeEnvelope` + indeks GIST) zamiast ładowania całej tabeli do RAM.
- **2026-12-18:** Pełny offline `planet.osm.pbf` (~80 GB PBF, 128–256 GB RAM dla OSRM, ~1 TB PostGIS) nie mieści się w zasobach obecnego hosta (15.64 GB RAM / 10 GB WSL2 / ~269 GB dysku); w razie potrzeby pokrycia globalnego należy wdrożyć Global Hybrid Mode (OpenFreeMap + zdalny fallback geokodowania/OSRM poza Polską).
- **2026-12-18:** Publikacja webowa i natywne aplikacje Capacitor wymagają idempotentnego batchowego API telemetrii (`POST /api/v1/telemetry/ingest` z `mobile_ingest_batches`) umożliwiającego bezpieczne ponawianie paczek offline z lokalnego bufora SQLite bez duplikowania punktów GPS.
- **2026-12-18:** Dokumenty prawne w `web/public/legal/` używają jawnych placeholderów (`[NAZWA OPERATORA]`, `[ADRES]`, `[EMAIL KONTAKTOWY]`, `[DOMENA]`) i są serwowane jako statyczne zasoby niezależne od kontenera API.
- **2026-12-23:** Przeniesiono pliki agentowe (`AGENTS.md`, `.antigravity/rules.md`, `.agent_state.md`, `.agent_context/*.md`) z dowiązań Syncthinga do repozytorium git (usunięto je z `.gitignore` i `.git/info/exclude`), aby zasady, stan i kontekst były współdzielone bezpośrednio przez git; `graphify-out` pozostaje poza gitem.
- **2026-12-24:** Reset hasła wyłącznie z linii poleceń serwera, bo projekt nie ma wysyłki e-mail; hasło tymczasowe i unieważnienie sesji zamiast linku resetującego.
- **2026-12-24:** Dni w strefie aplikacji (`APP_TIMEZONE`), nie przeglądarki: jeden podział na dni dla statystyk, kafelków i eksportu.
- **2026-12-24:** Dane operatora w dokumentach prawnych pochodzą z `LEGAL_*` (zastępuje placeholdery z 2026-12-18).
- **2026-12-24:** Ceny paliw tylko ogólnokrajowe (maksymalne, CPN), nie przy stacjach: nie znaleziono otwartego źródła prawdziwych cen per stacja (BenzynaMAPA miała 9655/9655 rekordów `estimate`).
- **2026-12-24:** React tylko w panelach niezależnych od mapy, logowania i GPS; reszta zostaje w czystym JS, bez przepisywania całości.
- **2026-12-24:** Zakazy skrętu doczytywane osobno z PBF zamiast podbicia wersji parsera: pełny ponowny import Polski trwałby wielokrotnie dłużej.
- **2026-12-24:** Długi okres w eksporcie jest równomiernie przerzedzany z komunikatem, zamiast ucinania końca.
- **2026-12-24:** Przejazdy z telefonu dopasowywane do dróg w tle po zakończeniu jazdy, nie przy odbiorze paczki: krótkie paczki dają gorsze dopasowanie, a awaria OSRM nie może blokować zapisu.
- **2026-12-24:** Bez utrudnień GDDKiA: jedyne aktualne źródło to API Krajowego Punktu Dostępowego (`kpd.gddkia.gov.pl`), które wymaga wniosku użytkownika i certyfikatu; zbiór na dane.gov.pl nie był aktualizowany od 2024.
- **2026-12-24:** Wyładowania z EUMETSAT (CC BY 4.0), nie z Blitzortung: ten drugi nie pozwala na użycie w innych aplikacjach.
- **2026-12-24:** Open-Meteo jest darmowe tylko niekomercyjnie; przy zarabianiu na projekcie potrzebny płatny plan.
- **2026-12-25:** Bez przepisywania na Rust: ciężkie części są już w C/C++ (OSRM, PostGIS), a resztę przyspieszają zmiany algorytmów w Go.
