import { readString, writeString } from '../core/storage.js';
import { BASEMAP_MODES, isVectorMode } from './basemap-theme.js';
import { sunAt } from './sun.js';

const MODE_KEY = 'nnaper_basemap_mode';
const CITY_KEY = 'nnaper_basemap_city3d';
const GLOBE_KEY = 'nnaper_basemap_globe';
const GLOBE_MODE_KEY = 'nnaper_basemap_globe_mode';
const THEMED_PREFIXES = ['Drogi/', 'Ruch alternatywny/', 'Teren i Woda/', 'Lotnictwo i Góry/', 'Granice i Etykiety/', 'Punkty POI/'];

export const AUTO_MODE = 'auto';
/** Słońce niżej niż 2° pod horyzontem: zapalają się latarnie, a mapa przechodzi na ciemną. */
const NIGHT_BELOW = -2;

let choice = null;
let autoMode = null;
let cityBuildings = false;

/** Wygląd dla wybranej pory dnia; w okolicy zachodu mapa nie przeskakuje tam i z powrotem. */
export function modeForSun(altitude, current = null) {
  if (Math.abs(altitude - NIGHT_BELOW) < 0.4 && current) return current;
  return altitude > NIGHT_BELOW ? 'light' : 'dark';
}

export function setAutoMode(next) {
  autoMode = next;
}

/** Wybór użytkownika: jeden z wyglądów albo `auto`, czyli jasny w dzień i ciemny w nocy. */
export function getBasemapChoice() {
  if (!choice) {
    // Glob ma własny wygląd, więc wyłączenie go przywraca to, co było na zwykłej mapie.
    const fallback = isGlobeWanted() ? 'dark' : 'satellite';
    const saved = readString(isGlobeWanted() ? GLOBE_MODE_KEY : MODE_KEY, fallback);
    choice = BASEMAP_MODES.includes(saved) || (saved === AUTO_MODE && !isGlobeWanted()) ? saved : fallback;
  }
  return choice;
}

/** Wygląd, który widać na mapie. */
export function getBasemapMode() {
  if (getBasemapChoice() !== AUTO_MODE) return choice;
  // Zanim mapa poda swoje położenie, decyduje pora dnia w środku Polski.
  autoMode ||= modeForSun(sunAt(new Date(), 19.4, 52).altitude);
  return autoMode;
}

export function storeBasemapMode(next) {
  choice = next;
  writeString(isGlobeWanted() ? GLOBE_MODE_KEY : MODE_KEY, next);
}

export const isGlobeWanted = () => readString(GLOBE_KEY, 'off') === 'on';
export function storeGlobeWanted(on) {
  writeString(GLOBE_KEY, on ? 'on' : 'off');
  choice = null;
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
