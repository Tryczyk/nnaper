import { readString, writeString } from '../core/storage.js';
import { BASEMAP_MODES, isVectorMode } from './basemap-theme.js';

const MODE_KEY = 'nnaper_basemap_mode';
const CITY_KEY = 'nnaper_basemap_city3d';
const THEMED_PREFIXES = ['Drogi/', 'Ruch alternatywny/', 'Teren i Woda/', 'Lotnictwo i Góry/', 'Granice i Etykiety/', 'Punkty POI/'];

let mode = null;
let cityBuildings = false;

export function getBasemapMode() {
  if (!mode) {
    const saved = readString(MODE_KEY, 'satellite');
    mode = BASEMAP_MODES.includes(saved) ? saved : 'satellite';
  }
  return mode;
}

export function storeBasemapMode(next) {
  mode = next;
  writeString(MODE_KEY, next);
}

export const isCity3DWanted = () => readString(CITY_KEY, 'on') !== 'off';
export const storeCity3DWanted = (on) => writeString(CITY_KEY, on ? 'on' : 'off');

/** Czy budynki rysuje miasto 3D; wtedy zwykłe bryły MapLibre są zbędne. */
export const hasCityBuildings = () => cityBuildings;
export const setCityBuildings = (on) => { cityBuildings = Boolean(on); };

/**
 * Kolory i grubości ze Studia stylów zapisujemy osobno dla satelity, planu jasnego i ciemnego:
 * barwa dobrana do zdjęć satelitarnych psułaby plan. Widoczność warstwy jest wspólna.
 */
export function savedLayerStyle(saved, layerId, current = getBasemapMode()) {
  if (!saved || !isVectorMode(current) || !isThemedLayer(layerId)) return saved;
  return { ...(saved.visibility !== undefined ? { visibility: saved.visibility } : {}), ...(saved[current] || {}) };
}

export function mergeLayerStyle(saved, layerId, patch, current = getBasemapMode()) {
  if (!isVectorMode(current) || !isThemedLayer(layerId)) return { ...saved, ...patch };
  const { visibility, ...style } = patch;
  const next = { ...saved };
  if (visibility !== undefined) next.visibility = visibility;
  if (Object.keys(style).length) next[current] = { ...(saved?.[current] || {}), ...style };
  return next;
}

/** Ustawienia warstwy po przywróceniu stylu fabrycznego w bieżącym wyglądzie mapy; null, gdy nic nie zostaje. */
export function resetLayerStyle(saved, layerId, current = getBasemapMode()) {
  const next = {};
  if (saved && isThemedLayer(layerId)) {
    for (const key of ['light', 'dark']) if (saved[key] && key !== current) next[key] = saved[key];
    if (isVectorMode(current)) {
      for (const [key, value] of Object.entries(saved)) if (key !== 'light' && key !== 'dark') next[key] = value;
    }
  }
  return Object.keys(next).length ? next : null;
}

function isThemedLayer(layerId) {
  return THEMED_PREFIXES.some((prefix) => layerId.startsWith(prefix));
}
