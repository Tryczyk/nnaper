import { readFileSync } from 'node:fs';
import { vi } from 'vitest';

const html = readFileSync('web/index.html', 'utf8');

/** Wstawia prawdziwy układ aplikacji (web/index.html) bez skryptów. */
export function mountAppDom() {
  const doc = new DOMParser().parseFromString(html, 'text/html');
  doc.querySelectorAll('script').forEach((el) => el.remove());
  document.body.innerHTML = doc.body.innerHTML;
}

/** Atrapa mapy: pamięta źródła i warstwy, reszta metod nic nie robi. */
export function createFakeMap() {
  const sources = new Map();
  const layers = new Map();
  const map = {
    sources,
    layers,
    addSource: (id, def) => sources.set(id, { ...def, setData: vi.fn() }),
    getSource: (id) => sources.get(id),
    removeSource: (id) => sources.delete(id),
    addLayer: (def) => layers.set(def.id, def),
    getLayer: (id) => layers.get(id),
    removeLayer: (id) => layers.delete(id),
    getCanvas: () => document.createElement('canvas'),
    getCenter: () => ({ lng: 18.6, lat: 54.35 }),
    getZoom: () => 12,
    getPitch: () => 10,
    getBearing: () => 20,
    isStyleLoaded: () => true,
    dragPan: { enable: vi.fn(), disable: vi.fn() }
  };
  for (const name of ['on', 'off', 'once', 'easeTo', 'flyTo', 'fitBounds', 'moveLayer', 'setPaintProperty', 'setLayoutProperty', 'setFilter']) {
    map[name] = vi.fn();
  }
  return map;
}

export function maplibreMock() {
  class Marker {
    constructor(opts) { this.el = opts?.element || document.createElement('div'); }
    setLngLat(c) { this.c = Array.isArray(c) ? { lng: c[0], lat: c[1] } : c; return this; }
    getLngLat() { return this.c; }
    addTo() { return this; }
    setRotation() { return this; }
    setPopup() { return this; }
    getElement() { return this.el; }
    on() { return this; }
    remove() { return this; }
  }
  class LngLatBounds { extend() { return this; } }
  return { default: { Marker, LngLatBounds, Popup: Marker } };
}

/** fetch odpowiadający z mapy ścieżka → dane (funkcja dostaje URL i opcje); zapisuje wywołania. */
export function mockApi(routes) {
  const calls = [];
  vi.stubGlobal('fetch', vi.fn(async (input, options = {}) => {
    const url = new URL(typeof input === 'string' ? input : input.url, 'http://localhost');
    const call = { path: url.pathname, query: url.searchParams, method: options.method || 'GET', body: options.body ? JSON.parse(options.body) : null };
    calls.push(call);
    let data = routes[url.pathname];
    if (typeof data === 'function') data = await data(call);
    return new Response(JSON.stringify(data ?? { detail: 'brak' }), { status: data ? 200 : 404, headers: { 'Content-Type': 'application/json' } });
  }));
  return calls;
}
