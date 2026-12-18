# NNAPER Mobile App Setup (Android & iOS / Capacitor)

Dokument opisuje inicjalizację natywnych projektów mobilnych **Android** i **iOS** na bazie zbudowanego frontendu webowego (`dist/`), konfiguracji [`capacitor.config.ts`](../capacitor.config.ts) oraz dedykowanych endpointów API z [`docs/openapi.yaml`](./openapi.yaml).

---

## 1. Wymagania wstępne

- Node.js >= 20 i npm
- Zbudowany pakiet produkcyjny frontendu: `npm run build` (katalog `dist/`)
- **Android**: Android Studio (SDK 34+), JDK 17+
- **iOS**: macOS + Xcode 15+ + CocoaPods (`sudo gem install cocoapods`)
- Produkcyjny backend HTTPS z poprawną konfiguracją `CORS_ALLOW_MOBILE_SCHEMES=true` (domyślnie włączone w `internal/config/config.go` — dopuszcza `capacitor://localhost`, `https://localhost`, `ionic://localhost`).

---

## 2. Inicjalizacja projektów Capacitor

Katalogi `android/` oraz `ios/` nie są domyślnie commitowane do repozytorium. Aby wygenerować projekty natywne:

```bash
# 1. Zbuduj produkcyjny bundle webowy
npm run build

# 2. Zainstaluj pakiety Capacitor (jednorazowo w środowisku mobilnym)
npm install @capacitor/core @capacitor/cli @capacitor/android @capacitor/ios

# 3. Dodaj platformy natywne zgodnie z capacitor.config.ts
npx cap add android
npx cap add ios

# 4. Zsynchronizuj dist/ i zasoby natywne po każdej zmianie frontendu
npm run build && npx cap sync
```

Otwarcie IDE natywnych:
- Android Studio: `npx cap open android`
- Xcode: `npx cap open ios`

---

## 3. Architektura offline-first i kolejka SQLite

Aplikacje mobilne powinny rejestrować punkty GPS w tle nawet przy utracie zasięgu sieci komórkowej i synchronizować je idempotentnie z backendem:

1. **Autoryzacja natywna (Bearer Token + identyfikacja urządzenia):**
   - Podczas wywołania `POST /api/auth/login` lub `POST /api/auth/register` przekaż opcjonalne pola `device_name` (np. `"Pixel 9 Pro"`) oraz `platform` (`"android"` lub `"ios"`).
   - Otrzymany `token` zapisz w bezpiecznym magazynie systemu (Android Keystore / iOS Keychain) i dołączaj jako nagłówek `Authorization: Bearer <token>`.
   - Użytkownik może przeglądać aktywne urządzenia i zdalnie wylogować wybrane sesje przez `GET /api/auth/sessions` oraz `DELETE /api/auth/sessions/{session_id}`.

2. **Lokalna kolejka SQLite (`@capacitor-community/sqlite` lub natywny worker):**
   - Zbieraj punkty z `@capacitor-community/background-geolocation` do lokalnej tabeli bufora z wygenerowanym lokalnie identyfikatorem paczki UUID `client_batch_id` (maks. 5000 punktów na paczkę).

3. **Idempotentna synchronizacja (`POST /api/v1/telemetry/ingest`):**
   - Wysyłaj paczki w tle po odzyskaniu połączenia:
     ```json
     {
       "profile_id": "<UUID profilu>",
       "client_batch_id": "<UUID paczki wygenerowany na urządzeniu>",
       "points": [
         {
           "timestamp": "2026-12-18T10:15:30Z",
           "lat": 54.352025,
           "lon": 18.646638,
           "speed_kmh": 48.5,
           "altitude_m": 14.2,
           "hdop": 0.9,
           "num_satellites": 12
         }
       ]
     }
     ```
   - Backend gwarantuje idempotentność poprzez tabelę `mobile_ingest_batches (user_id, batch_id)`:
     - Pierwsze dostarczenie zwraca HTTP `201` (`{"duplicate": false, "inserted": N}`).
     - Ponowna próba tej samej paczki (timeout/retry sieciowy) zwraca HTTP `200` (`{"duplicate": true, "inserted": 0}`) bez duplikacji epok w bazie.

---

## 4. Checklista uprawnień i prywatności przed publikacją w sklepach

### Google Play (Android `AndroidManifest.xml`)
- `ACCESS_FINE_LOCATION` i `ACCESS_COARSE_LOCATION` — rejestracja śladów GPS na żądanie użytkownika.
- `ACCESS_BACKGROUND_LOCATION` — wymagane **wyłącznie** przy ciągłym nagrywaniu trasy w tle (Google Play wymaga uzasadnienia i nagrania wideo funkcji w Konsoli Play).
- `FOREGROUND_SERVICE` oraz `FOREGROUND_SERVICE_LOCATION` — powiadomienie systemowe informujące użytkownika o aktywnym zapisie trasy.
- `POST_NOTIFICATIONS` (Android 13+) — powiadomienie usługi pierwszoplanowej.
- **Data Safety Form**: zadeklaruj zbieranie lokalizacji (precyzyjnej), adresu e-mail i danych konta; użytkownik ma dostęp do eksportu danych (RODO Art. 20: `GET /api/auth/account/export`) oraz usunięcia konta (`DELETE /api/auth/account`).

### Apple App Store (iOS `Info.plist`)
- `NSLocationWhenInUseUsageDescription` — jasny opis po polsku/angielsku, dlaczego aplikacja potrzebuje dostępu do GPS podczas używania.
- `NSLocationAlwaysAndWhenInUseUsageDescription` — opis wymagany do zapisu śladu przy zablokowanym ekranie.
- `UIBackgroundModes`: `location` (tylko jeśli włączone jest śledzenie w tle).
- **App Privacy Details**: zadeklaruj powiązanie danych lokalizacji oraz identyfikatora konta z tożsamością użytkownika; wskaż URL do `/web/legal/privacy.html` i `/web/legal/terms.html`.
