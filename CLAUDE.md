@AGENTS.md

## Graf kodu (graphify)

- Graf jest w `graphify-out/` (poza gitem). Brak grafu lub zmiany w kodzie: `graphify update .` (ok. 15 s, bez LLM).
- Zanim zaczniesz przeszukiwać kod, zapytaj graf:
  - `graphify def NAZWA`: gdzie jest zdefiniowane
  - `graphify callers NAZWA` / `graphify callees NAZWA`: kto woła / co woła
  - `graphify outline PLIK`: spis funkcji w pliku
  - `graphify query "pytanie"`: szersze pytanie o działanie funkcji w wielu plikach
- Wynik `callers` może być niepełny, więc przed usunięciem lub zmianą nazwy sprawdź też zwykłym wyszukiwaniem.
- `/graphify` buduje pełny graf razem z dokumentami i obrazami. Zużywa dużo tokenów (subagenci), więc tylko na prośbę użytkownika.
