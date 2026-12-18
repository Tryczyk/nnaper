import { getServerUrlOverride } from '../mobile/native-bridge.js';

export const BASEMAP_SOURCE_ID = 'basemap-tiles';
export const GLOBAL_BASEMAP_SOURCE_ID = 'global-basemap-tiles';

const DEFAULT_CONFIG = Object.freeze({
  API_BASE_URL: '',
  TILES_BASE_URL: '',
  OSRM_URL: 'http://localhost:5000',
  PHOTON_URL: '/api/geocode',
  PHOTON_BBOX: '',
  PHOTON_SEARCH_LIMIT: 50,
  PMTILES_FILE: 'poland.pmtiles',
  GLOBAL_HYBRID_ENABLED: true,
  GLOBAL_TILES_URL: 'https://tiles.openfreemap.org/planet',
  GLYPHS_URL: 'https://fonts.openmaptiles.org/{fontstack}/{range}.pbf',
  TERRAIN_TILES_URL: 'https://s3.amazonaws.com/elevation-tiles-prod/terrarium/{z}/{x}/{y}.png'
});

function trimTrailingSlash(url) {
  return String(url || '').trim().replace(/\/+$/, '');
}

export function getRuntimeConfig() {
  const winCfg = (typeof window !== 'undefined' && window.NNAPER_CONFIG && typeof window.NNAPER_CONFIG === 'object')
    ? window.NNAPER_CONFIG
    : {};
  return { ...DEFAULT_CONFIG, ...winCfg };
}

export function getApiBaseUrl() {
  const override = getServerUrlOverride();
  if (override) return override;
  const raw = trimTrailingSlash(getRuntimeConfig().API_BASE_URL);
  if (!raw) return '';
  if (typeof window !== 'undefined' && window.location && raw === window.location.origin) {
    return '';
  }
  return raw;
}

export function isCrossOriginApi() {
  const base = getApiBaseUrl();
  if (!base) return false;
  if (typeof window === 'undefined' || !window.location) return false;
  try {
    return new URL(base, window.location.origin).origin !== window.location.origin;
  } catch {
    return false;
  }
}

export function getTilesBaseUrl() {
  const override = getServerUrlOverride();
  if (override) return override;
  const raw = trimTrailingSlash(getRuntimeConfig().TILES_BASE_URL);
  if (raw) return raw;
  if (typeof window !== 'undefined' && window.location && window.location.origin && window.location.origin !== 'null') {
    return window.location.origin;
  }
  return 'http://localhost:8080';
}

export function getPmtilesUrl() {
  const cfg = getRuntimeConfig();
  const file = String(cfg.PMTILES_FILE || DEFAULT_CONFIG.PMTILES_FILE).replace(/^\/+/, '');
  return `pmtiles://${getTilesBaseUrl()}/osm_data/${file}`;
}

export function getPhotonUrl() {
  const raw = trimTrailingSlash(getRuntimeConfig().PHOTON_URL);
  if (!raw) return `${getApiBaseUrl()}/api/geocode`;
  if (raw.startsWith('/')) {
    return `${getApiBaseUrl()}${raw}`;
  }
  if (typeof window !== 'undefined' && window.location && raw.startsWith(window.location.origin + '/')) {
    const rel = raw.slice(window.location.origin.length);
    const apiBase = getApiBaseUrl();
    return apiBase ? `${apiBase}${rel}` : rel;
  }
  return raw;
}

export function getPhotonBbox() {
  return String(getRuntimeConfig().PHOTON_BBOX || '').trim();
}

export function getPhotonSearchLimit() {
  const n = Number(getRuntimeConfig().PHOTON_SEARCH_LIMIT);
  return Number.isFinite(n) && n > 0 ? Math.min(100, Math.round(n)) : 50;
}

export function getOsrmUrl() {
  return trimTrailingSlash(getRuntimeConfig().OSRM_URL || DEFAULT_CONFIG.OSRM_URL);
}

export function getGlyphsUrl() {
  return String(getRuntimeConfig().GLYPHS_URL || DEFAULT_CONFIG.GLYPHS_URL);
}

export function getTerrainTilesUrl() {
  return String(getRuntimeConfig().TERRAIN_TILES_URL || DEFAULT_CONFIG.TERRAIN_TILES_URL);
}

export function isGlobalHybridEnabled() {
  const val = getRuntimeConfig().GLOBAL_HYBRID_ENABLED;
  if (typeof val === 'boolean') return val;
  const s = String(val ?? '').trim().toLowerCase();
  if (!s) return true;
  return s !== 'false' && s !== '0' && s !== 'no';
}

export function getGlobalTilesUrl() {
  return String(getRuntimeConfig().GLOBAL_TILES_URL || DEFAULT_CONFIG.GLOBAL_TILES_URL).trim();
}
