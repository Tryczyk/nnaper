import maplibregl from 'maplibre-gl';
import 'maplibre-gl/dist/maplibre-gl.css';
import * as pmtiles from 'pmtiles';
import { getFetchCredentials } from '../core/api.js';
import { GLOBAL_BASEMAP_SOURCE_ID, getApiBaseUrl } from '../core/config.js';
import { events, EVENTS } from '../core/events.js';
import { formatMapHash, parseMapHash } from '../core/geo.js';
import { getBasemapMode, isCity3DWanted } from './basemap-state.js';
import { buildMapStyle, registerInfrastructureMapIcons } from './layers.js';

let protocolRegistered = false;

function registerPmTilesProtocol() {
  if (protocolRegistered) return;
  protocolRegistered = true;

  // Prevent Chromium ERR_CACHE_OPERATION_NOT_SUPPORTED on HTTP Range requests for PMTiles
  if (pmtiles.FetchSource && pmtiles.FetchSource.prototype.getBytes) {
    const origGetBytes = pmtiles.FetchSource.prototype.getBytes;
    pmtiles.FetchSource.prototype.getBytes = async function (offset, length, signal, etag) {
      const headers = new Headers(this.customHeaders);
      headers.set('Range', `bytes=${offset}-${offset + length - 1}`);
      if (etag) headers.set('If-Match', etag);
      const res = await fetch(this.url, {
        headers,
        signal,
        credentials: this.credentials,
        cache: 'no-store'
      });
      if (res.status === 416) {
        return origGetBytes.call(this, offset, length, signal, etag);
      }
      if (!res.ok) {
        throw new Error(`Błąd pobierania PMTiles: HTTP ${res.status} ${res.statusText}`);
      }
      const data = await res.arrayBuffer();
      return {
        data,
        etag: res.headers.get('ETag') || undefined,
        cacheControl: res.headers.get('Cache-Control') || undefined,
        expires: res.headers.get('Expires') || undefined
      };
    };
  }

  const protocol = new pmtiles.Protocol();
  maplibregl.addProtocol('pmtiles', protocol.tile);
}

class MapPaletteControl {
  constructor({ onToggleStyleStudio, onToggleMeasure }) {
    this._onToggleStyleStudio = onToggleStyleStudio;
    this._onToggleMeasure = onToggleMeasure;
  }

  onAdd(map) {
    this._map = map;
    this._container = document.createElement('div');
    this._container.className = 'maplibregl-ctrl maplibregl-ctrl-group';

    const btn = document.createElement('button');
    btn.type = 'button';
    btn.id = 'btn-map-palette-control';
    btn.className = 'map-custom-ctrl-btn';
    btn.title = 'Studio stylów i kolorów mapy';
    btn.setAttribute('aria-label', 'Studio stylów i kolorów mapy');
    btn.innerHTML = `<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <circle cx="13.5" cy="6.5" r=".5" fill="currentColor"/>
      <circle cx="17.5" cy="10.5" r=".5" fill="currentColor"/>
      <circle cx="8.5" cy="7.5" r=".5" fill="currentColor"/>
      <circle cx="6.5" cy="12.5" r=".5" fill="currentColor"/>
      <path d="M12 2C6.5 2 2 6.5 2 12s4.5 10 10 10c.926 0 1.648-.746 1.648-1.688 0-.437-.18-.835-.437-1.125-.29-.289-.438-.652-.438-1.125a1.64 1.64 0 0 1 1.668-1.668h1.996c3.051 0 5.555-2.503 5.555-5.554C21.965 6.012 17.461 2 12 2z"/>
    </svg>`;
    btn.addEventListener('click', () => {
      if (typeof this._onToggleStyleStudio === 'function') {
        this._onToggleStyleStudio();
      }
    });
    this._container.appendChild(btn);

    const measureBtn = document.createElement('button');
    measureBtn.type = 'button';
    measureBtn.id = 'btn-map-measure-control';
    measureBtn.className = 'map-custom-ctrl-btn';
    measureBtn.title = 'Miarka odległości i powierzchni';
    measureBtn.setAttribute('aria-label', 'Miarka odległości i powierzchni');
    measureBtn.setAttribute('aria-pressed', 'false');
    measureBtn.innerHTML = `<svg xmlns="http://www.w3.org/2000/svg" width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d="M21.3 15.3a2.4 2.4 0 0 1 0 3.4l-2.6 2.6a2.4 2.4 0 0 1-3.4 0L2.7 8.7a2.41 2.41 0 0 1 0-3.4l2.6-2.6a2.41 2.41 0 0 1 3.4 0Z"/>
      <path d="m14.5 12.5 2-2"/>
      <path d="m11.5 9.5 2-2"/>
      <path d="m8.5 6.5 2-2"/>
      <path d="m17.5 15.5 2-2"/>
    </svg>`;
    measureBtn.addEventListener('click', () => {
      if (typeof this._onToggleMeasure === 'function') {
        this._onToggleMeasure();
      }
    });
    this._container.appendChild(measureBtn);
    return this._container;
  }

  onRemove() {
    if (this._container && this._container.parentNode) {
      this._container.parentNode.removeChild(this._container);
    }
    this._map = undefined;
  }
}

export function createMap({ onToggleStyleStudio, onToggleMeasure } = {}) {
  registerPmTilesProtocol();

  const style = buildMapStyle(getBasemapMode(), { flat: !isCity3DWanted() });
  const apiBase = getApiBaseUrl();
  const credentialsMode = getFetchCredentials();
  const initialHash = typeof window !== 'undefined' ? parseMapHash(window.location.hash) : null;

  const map = new maplibregl.Map({
    container: 'map',
    center: initialHash ? [initialHash.lng, initialHash.lat] : [18.6466, 54.352],
    zoom: initialHash ? initialHash.zoom : 13,
    minZoom: 1,
    maxZoom: 18,
    pitch: initialHash ? initialHash.pitch : 0,
    bearing: initialHash ? initialHash.bearing : 0,
    maxPitch: 60,
    fadeDuration: 0,
    // Gładkie krawędzie budynków; na gęstych ekranach telefonów schodków i tak nie widać.
    canvasContextAttributes: { antialias: (window.devicePixelRatio || 1) < 1.75 },
    attributionControl: false,
    style,
    transformRequest: (url) => {
      let resolvedUrl = url;
      if (
        resolvedUrl.startsWith('/') &&
        typeof window !== 'undefined' &&
        window.location &&
        window.location.origin &&
        window.location.origin !== 'null'
      ) {
        resolvedUrl = `${window.location.origin}${resolvedUrl}`;
      }
      const isApiUrl =
        url.startsWith('/api/') ||
        (apiBase && resolvedUrl.startsWith(`${apiBase}/api/`)) ||
        (typeof window !== 'undefined' && resolvedUrl.startsWith(`${window.location.origin}/api/`));
      if (isApiUrl) {
        return { url: resolvedUrl, credentials: credentialsMode };
      }
      return { url: resolvedUrl };
    }
  });

  registerInfrastructureMapIcons(map);

  map.addControl(new MapPaletteControl({ onToggleStyleStudio, onToggleMeasure }), 'bottom-right');
  map.addControl(new maplibregl.NavigationControl({ showCompass: true }), 'bottom-right');
  map.addControl(new maplibregl.ScaleControl({ maxWidth: 120, unit: 'metric' }), 'bottom-left');

  if (typeof window !== 'undefined' && window.history && typeof window.history.replaceState === 'function') {
    let hashSyncTimer = null;
    let applyingExternalHash = false;
    map.on('moveend', () => {
      if (applyingExternalHash) return;
      clearTimeout(hashSyncTimer);
      hashSyncTimer = setTimeout(() => {
        const c = map.getCenter();
        const nextHash = formatMapHash({
          zoom: map.getZoom(),
          lat: c.lat,
          lng: c.lng,
          bearing: map.getBearing(),
          pitch: map.getPitch()
        });
        if (nextHash && window.location.hash !== nextHash) {
          try {
            window.history.replaceState(null, '', nextHash);
          } catch {
            // ignore history security restrictions
          }
        }
      }, 300);
    });

    window.addEventListener('hashchange', () => {
      const parsed = parseMapHash(window.location.hash);
      if (!parsed) return;
      applyingExternalHash = true;
      map.jumpTo({
        center: [parsed.lng, parsed.lat],
        zoom: parsed.zoom,
        bearing: parsed.bearing,
        pitch: parsed.pitch
      });
      setTimeout(() => {
        applyingExternalHash = false;
      }, 100);
    });
  }

  map.on('error', (e) => {
    const err = e?.error || e;
    const errMsg = String(err?.message || err?.statusText || '').toLowerCase();
    const errName = err?.name || '';
    const status = err?.status ?? e?.status;
    if (
      errName === 'AbortError' ||
      errMsg.includes('abort') ||
      errMsg.includes('canceled') ||
      errMsg.includes('cancelled') ||
      status === 0 ||
      (e?.sourceId === GLOBAL_BASEMAP_SOURCE_ID && typeof navigator !== 'undefined' && navigator.onLine === false)
    ) {
      return;
    }
    console.warn('MapLibre error:', err?.message || 'Nieznany błąd MapLibre', {
      status,
      sourceId: e?.sourceId
    });
  });

  return { map, baseStyle: style };
}

export function initDrawers({ isStyleStudioOpen, closeStyleStudio, closeLocationDetails }) {
  const menuEl = document.getElementById('menu');
  const btnToggleMenu = document.getElementById('btn-toggle-menu');
  const menuRightEl = document.getElementById('menu-right');
  const btnToggleMenuRight = document.getElementById('btn-toggle-menu-right');

  function collapseMenu() {
    if (!menuEl) return;
    menuEl.classList.add('collapsed');
    if (btnToggleMenu) {
      btnToggleMenu.setAttribute('title', 'Rozwiń wybierak warstw');
      btnToggleMenu.setAttribute('aria-label', 'Rozwiń wybierak warstw');
    }
  }

  function expandMenu() {
    if (!menuEl) return;
    menuEl.classList.remove('collapsed');
    if (btnToggleMenu) {
      btnToggleMenu.setAttribute('title', 'Zwiń wybierak warstw');
      btnToggleMenu.setAttribute('aria-label', 'Zwiń wybierak warstw');
    }
  }

  function toggleMenu() {
    if (!menuEl) return;
    if (menuEl.classList.contains('location-details-active')) {
      closeLocationDetails?.(true);
      return;
    }
    if (menuEl.classList.contains('collapsed')) {
      expandMenu();
    } else {
      if (isStyleStudioOpen?.()) {
        closeStyleStudio?.(false);
      }
      collapseMenu();
    }
  }

  function collapseRightMenu() {
    if (!menuRightEl) return;
    menuRightEl.classList.add('collapsed');
    if (btnToggleMenuRight) {
      btnToggleMenuRight.setAttribute('title', 'Rozwiń panel tras');
      btnToggleMenuRight.setAttribute('aria-label', 'Rozwiń panel tras');
    }
  }

  function expandRightMenu() {
    if (!menuRightEl) return;
    menuRightEl.classList.remove('collapsed');
    if (btnToggleMenuRight) {
      btnToggleMenuRight.setAttribute('title', 'Zwiń panel tras');
      btnToggleMenuRight.setAttribute('aria-label', 'Zwiń panel tras');
    }
  }

  function toggleRightMenu() {
    if (!menuRightEl) return;
    if (menuRightEl.classList.contains('collapsed')) expandRightMenu();
    else collapseRightMenu();
  }

  btnToggleMenu?.addEventListener('click', toggleMenu);
  btnToggleMenuRight?.addEventListener('click', toggleRightMenu);
  collapseMenu();
  collapseRightMenu();

  events.on(EVENTS.MENU_COLLAPSE_LEFT, collapseMenu);
  events.on(EVENTS.MENU_EXPAND_LEFT, expandMenu);
  events.on(EVENTS.MENU_COLLAPSE_RIGHT, collapseRightMenu);
  events.on(EVENTS.MENU_EXPAND_RIGHT, expandRightMenu);

  return {
    collapseMenu,
    expandMenu,
    toggleMenu,
    collapseRightMenu,
    expandRightMenu,
    toggleRightMenu
  };
}
