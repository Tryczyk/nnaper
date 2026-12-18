# Security Policy — NNAPER

## Reporting a Vulnerability
Jeśli odkryjesz podatność bezpieczeństwa w aplikacji NNAPER (backend Go, API, baza PostGIS, kontenery Docker lub interfejs WWW), **nie publikuj jej publicznie przed naprawą**.

Wyślij zgłoszenie prywatnie na adres:
- **Kontakt bezpieczeństwa:** `[EMAIL KONTAKTOWY]`
- W zgłoszeniu opisz: kroki odtworzenia, endpoint/komponent, wpływ oraz (opcjonalnie) propozycję poprawki.

## Model bezpieczeństwa
- **Uwierzytelnianie:** ciasteczka `HttpOnly; SameSite=Lax` (`nnaper_session`, opcjonalnie `Secure` za HTTPS) lub nagłówek `Authorization: Bearer <token>` dla klientów natywnych; hasła haszowane algorytmem PBKDF2-SHA256 (`600 000` iteracji), tokeny sesji przechowywane wyłącznie w postaci skrótu SHA-256.
- **Ochrona przed CSRF:** podwójne sprawdzenie `X-CSRF-Token` dla żądań modyfikujących z ciasteczek przeglądarkowych.
- **Ochrona przed nadużyciami:** `TrustedRealIP` weryfikujący nagłówki proxy wyłącznie ze skonfigurowanej listy `TRUSTED_PROXIES` oraz limitery żądań dla logowania, rejestracji, routingu, uploadów i eksportów.
- **Ochrona przed SSRF i XSS:** ścisłe listy dozwolonych hostów dla proxy obrazów/kamer oraz restrykcyjny nagłówek `Content-Security-Policy` (`script-src 'self'`).
