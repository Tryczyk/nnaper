# NNAPER Mobile App (Android & iOS / Capacitor)

Dokument opisuje architekturę i budowanie aplikacji mobilnych **Android** i **iOS** opartych o wspólny frontend (`web/src/` -> `dist-mobile/`), konfigurację [`capacitor.config.ts`](../capacitor.config.ts), mostek natywny (`web/src/mobile/`) oraz API z [`docs/openapi.yaml`](./openapi.yaml).

---

## 1. Struktura projektu (jedne repozytorium)

- **`vite.config.mjs` (`build:mobile`)**: generuje paczkę `dist-mobile/` z relatywnym `base: './'`, zaktualizowanymi ścieżkami zasobów (`./assets/`, `./manifest.webmanifest`) oraz `runtime-config.mobile.js`, bez naruszania webowego buildu `/web/` w `dist/`.
- **`web/src/mobile/native-bridge.js`**: wykrywanie platformy (`android` / `ios` / `web`), konfiguracja `StatusBar`, obsługa sprzętowego przycisku `Back` na Androidzie, przechowywanie `Server URL` oraz tokena Bearer w `@capacitor/preferences`.
- **`web/src/mobile/offline-queue.js`, `gps-recorder.js`, `recorder-ui.js`**: rejestrator śladów GPS z filtrem dokładności (`<= 100 m`) i skoków (`<= 300 km/h`), trwałym buforem `IndexedDB` (`client_batch_id` UUID) i automatyczną idempotentną synchronizacją do `POST /api/v1/telemetry/ingest`.
- **`android/`**: natywny projekt Gradle (Capacitor 9) z uprawnieniami lokalizacji i usługi pierwszoplanowej w `AndroidManifest.xml`.
- **`ios/`**: natywny projekt Xcode (Capacitor 9 z Swift Package Manager `CapApp-SPM`) z opisami prywatności GPS i trybem tła w `Info.plist`.
- **`.github/workflows/mobile-build.yml`**: automatyczne budowanie `app-debug.apk` na `ubuntu-latest` oraz weryfikacja kompilacji iOS na `macos-14`.

---

## 2. Lokalne budowanie i synchronizacja

```bash
# Instalacja zależności JS / Capacitor
npm install

# Zbuduj bundel mobilny (dist-mobile/) i zsynchronizuj z projektem Android
npm run build:mobile
npx cap sync android
npx cap open android
```

> **Uwaga dotycząca systemu Windows i iOS (`CapApp-SPM`):** Capacitor 9 zarządza wtyczkami iOS przez Swift Package Manager i tworzy dowiązania symboliczne w `ios/App/CapApp-SPM/symlinks/`. Na Windows bez trybu deweloperskiego polecenie `npx cap sync ios` może zgłosić błąd `EPERM: operation not permitted, symlink` (na macOS i w pipeline CI `macos-14` wykonuje się bez błędów). Do lokalnej synchronizacji iOS użyj macOS lub trybu deweloperskiego Windows; na co dzień do prac nad Androidem uruchamiaj `npx cap sync android`.

---

## 3. Autoryzacja i konfiguracja serwera w aplikacji

1. **Konfigurowalny adres serwera (`Server URL`):**
   - Na ekranie logowania (oraz w `Ustawienia konta`) w trybie natywnym dostępny jest zapis adresu serwera NNAPER (np. `https://nnaper.example.com`), przekierowujący żądania API, kafelki `/osm_data/*.pmtiles` i geokoder `/api/geocode`.
   - Backend wymaga `CORS_ALLOW_MOBILE_SCHEMES=true` (domyślnie aktywne dla `https://localhost`, `capacitor://localhost`, `ionic://localhost`).
2. **Bearer Token + sesje urządzeń:**
   - Przy logowaniu/rejestracji z aplikacji mobilnej wysyłane są pola `platform` (`android`/`ios`) oraz `device_name`.
   - Backend zwraca token w JSON; aplikacja przechowuje go natywnie w `@capacitor/preferences` i wysyła w nagłówku `Authorization: Bearer <token>`.
   - Aktywne sesje urządzeń można przeglądać i zdalnie wylogowywać w oknie `Ustawienia konta -> Aktywne sesje urządzeń` (`GET /api/auth/sessions`, `DELETE /api/auth/sessions/{session_id}`).

---

## 4. Checklista uprawnień przed publikacją w sklepach

### Google Play (`android/app/src/main/AndroidManifest.xml`)
- `ACCESS_FINE_LOCATION`, `ACCESS_COARSE_LOCATION` — odczyt GPS podczas nagrywania trasy.
- `ACCESS_BACKGROUND_LOCATION`, `FOREGROUND_SERVICE`, `FOREGROUND_SERVICE_LOCATION`, `POST_NOTIFICATIONS`, `WAKE_LOCK` — ciągłe nagrywanie śladu w tle poprzez `@capacitor-community/background-geolocation` (z powiadomieniem Foreground Service i automatycznym fallbackiem do `@capacitor/geolocation`).
- **Data Safety Form**: zadeklaruj precyzyjną lokalizację oraz konto użytkownika; zapewniono eksport RODO Art. 20 (`GET /api/auth/account/export`) i usunięcie konta (`DELETE /api/auth/account`, potwierdzane hasłem i kodem 2FA).

### Apple App Store (`ios/App/App/Info.plist`)
- `NSLocationWhenInUseUsageDescription`, `NSLocationAlwaysAndWhenInUseUsageDescription` oraz `NSMotionUsageDescription`.
- `UIBackgroundModes`: `location`.
- **App Privacy Details**: wskaż linki `legal/privacy.html` oraz `legal/terms.html` na domenie serwera.

---

## 5. Wydania produkcyjne Android (Signed Release CI)

Workflow [`.github/workflows/mobile-build.yml`](../.github/workflows/mobile-build.yml) zawiera opcjonalny job `android-release` uruchamiany przy ręcznym `workflow_dispatch` lub tagu `v*`, gdy skonfigurowane są poniższe sekrety GitHub:
- `ANDROID_KEYSTORE_BASE64` — zakodowany w Base64 plik `.jks` / `.keystore`,
- `ANDROID_KEYSTORE_PASSWORD` — hasło do keystore,
- `ANDROID_KEY_ALIAS` — alias klucza podpisywania,
- `ANDROID_KEY_PASSWORD` — hasło klucza.

W [`android/app/build.gradle`](../android/app/build.gradle) konfiguracja `release` automatycznie korzysta ze zmiennych `ANDROID_KEYSTORE_PATH`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`, bezpiecznie pomijając podpisywanie, gdy zmienne nie są ustawione.
