const SHELL_CACHE = 'nnaper-shell-v1';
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
      .catch(() => caches.match(req))
  );
});
