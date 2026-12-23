const SHELL_CACHE = 'nnaper-shell-v3';
const SHELL_URLS = ['/web/', '/web/manifest.webmanifest'];

self.addEventListener('install', (event) => {
  event.waitUntil(
    caches
      .open(SHELL_CACHE)
      .then((cache) => cache.addAll(SHELL_URLS))
      .catch(() => undefined)
      .then(() => self.skipWaiting())
  );
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) =>
        Promise.all(
          keys.filter((k) => k !== SHELL_CACHE).map((k) => caches.delete(k))
        )
      )
      .then(() => self.clients.claim())
  );
});

self.addEventListener('fetch', (event) => {
  const req = event.request;
  if (req.method !== 'GET') return;

  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;

  // Never cache dynamic API responses, vector tiles, or raw telemetry data.
  if (
    url.pathname.startsWith('/api/') ||
    url.pathname.startsWith('/osm_data/') ||
    url.pathname.startsWith('/tiles/')
  ) {
    return;
  }

  if (!url.pathname.startsWith('/web/') && !url.pathname.startsWith('/assets/')) {
    return;
  }

  // Network-first strategy for app shell & static assets; fall back to cache offline.
  event.respondWith(
    fetch(req)
      .then((response) => {
        if (response && response.ok && response.type === 'basic') {
          const copy = response.clone();
          caches.open(SHELL_CACHE).then((cache) => cache.put(req, copy)).catch(() => undefined);
        }
        return response;
      })
      .catch(async () => {
        const cached = await caches.match(req);
        if (cached) return cached;
        if (req.mode === 'navigate') {
          const shell = await caches.match('/web/');
          if (shell) return shell;
          return new Response(
            '<!doctype html><html lang="pl"><meta charset="utf-8"><title>NNAPER — Offline</title><body style="background:#0f172a;color:#e2e8f0;font-family:sans-serif;padding:24px"><h1>Brak połączenia z siecią</h1><p>Aplikacja NNAPER wymaga ponownego połączenia lub załadowanej powłoki offline.</p></body></html>',
            { status: 503, headers: { 'Content-Type': 'text/html; charset=utf-8' } }
          );
        }
        return new Response(JSON.stringify({ error: 'offline', detail: 'Zasób niedostępny w trybie offline' }), {
          status: 503,
          headers: { 'Content-Type': 'application/json; charset=utf-8' }
        });
      })
  );
});
