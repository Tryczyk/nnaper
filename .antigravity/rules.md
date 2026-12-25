# Reguły projektu NNAPER

> Kanoniczny, automatycznie ładowany plik reguł repozytorium to `AGENTS.md` w katalogu głównym. Poniższa kopia zachowuje spójność dla narzędzi odczytujących `.antigravity/rules.md`.

1. **Kontekst między czatami i agentami (`.agent_state.md` + `.agent_context/`):**
   - Pliki agentowe projektu (`AGENTS.md`, `.antigravity/rules.md`, `.agent_state.md`, `.agent_context/*.md`) znajdują się bezpośrednio w repozytorium i są śledzone przez git. Nie wykluczaj ich w `.gitignore` ani `.git/info/exclude` i nie zastępuj dowiązaniami do Syncthinga.
   - Na początku zadania przeczytaj z repozytorium `.agent_state.md` oraz odpowiedni plik tematyczny z `.agent_context/` (`backend.md`, `frontend.md`, `infra.md`, `decisions.md`) w zależności od obszaru prac.
   - Na końcu zadania zaktualizuj w repozytorium `.agent_state.md` oraz odpowiedni plik tematyczny o podjęte decyzje, zmiany i nowe ograniczenia.
   - Nie duplikuj treści między plikami — w plikach tematycznych zapisuj zwięzłe fakty (data, decyzja, powód, dotknięte pliki).

2. **Artefakty lokalne poza gitem:**
   - Wygenerowany katalog `graphify-out/`, lokalny plik `.env` oraz dane mapowe (`osm_data/`, `data/`) pozostają poza repozytorium git.

3. **Styl odpowiedzi (Caveman / ultra-zwięzły):**
   - Odpowiadaj skrajnie telegraficznie. Zero wstępów, zero podsumowań opisowych, same fakty, ścieżki, komendy i wyniki.

4. **Weryfikacja środowiska i zależności (na nowym komputerze):**
   - Po `git clone` / `git pull` zasady, stan i kontekst projektu są dostępne bezpośrednio z repozytorium.
   - Sprawdź dostępność narzędzi: `docker`, `go`, `node`, `graphify` (z `tree_sitter_sql` / `graphifyy[sql]`). Jeśli któregoś brakuje, zainstaluj je przed rozpoczęciem pracy (np. `uv tool install "graphifyy[sql]"` / `pip install "graphifyy[sql]"` lub `winget`).

5. **Uruchamianie projektu („odpal projekt”):**
   - Sprawdź, czy Docker działa (`docker info`). Jeśli nie działa — uruchom Docker Desktop (Windows: `Start-Process "C:\Program Files\Docker\Docker\Docker Desktop.exe"`) i odczekaj na gotowość daemona.
   - Uruchom kontenery (`docker compose up -d`) i sprawdź gotowość serwisu.
   - Nie próbuj otwierać przeglądarki z `run_command` (terminal jest odizolowany od pulpitu). Podaj użytkownikowi klikalny link `[http://localhost:8080](http://localhost:8080)` (lub zaproponuj podgląd we wbudowanej przeglądarce `browser`).
