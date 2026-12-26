import { getGlobalTilesUrl, getPmtilesUrl, isGlobalHybridEnabled } from '../core/config.js';
import { events, EVENTS } from '../core/events.js';
import {
  AUTO_MODE, getBasemapChoice, getBasemapMode, hasCityBuildings, isCity3DWanted, isGlobeWanted, modeForSun, setAutoMode, setCityBuildings,
  storeBasemapMode, storeCity3DWanted, storeGlobeWanted
} from './basemap-state.js';
import { createAnimOverlay } from './anim-overlay.js';
import { BASEMAP_MODES, isVectorMode } from './basemap-theme.js';
import { createCityLayer } from './city/city-layer.js';
import { createCitySky } from './city/city-sky.js';
import { createCityVehicles } from './city/city-vehicles.js';
import { createVehicleFollow } from './city/vehicle-follow.js';
import { createGlobeView } from './globe/globe-view.js';
import { applyCustomizationsToMap, setBaseStyleRef } from './layer-config.js';
import { buildMapStyle } from './layers.js';
import { mapTime } from './map-time.js';
import { createWind } from './wind/wind.js';

const BUILDINGS_LAYER_ID = 'Budynki/Bryły 3D';
const TILT_ZOOM = 15.4;
const FLAT_ZOOM = 14.8;
const TILT_PITCH = 55;

// Napisy i punkty leżące na ziemi: w mieście 3D budynki mają je zasłaniać, a nie odwrotnie.
const GROUND_LAYERS = /^(Punkty POI\/|Granice i Etykiety\/(Nazwy ulic|Numery budynków)$|Infrastruktura drogowa\/(Przejścia dla pieszych|Progi zwalniające)$)/;

// Te cechy może ustawić także Studio stylów, więc czyścimy je niezależnie od poprzedniego stylu.
const OPACITY = { line: ['line-opacity', 'line-dasharray'], fill: ['fill-opacity'], symbol: ['text-opacity'], circle: ['circle-opacity'] };

const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);

/** Zmienia tylko różniące się ustawienia warstw: bez przeładowania stylu zostają trasy, ślady i warstwy na żywo. */
export function applyStyleDiff(map, style, previous = null) {
  const before = new Map(previous?.layers.map((l) => [l.id, l]));
  for (const layer of style.layers) {
    if (!map.getLayer(layer.id)) continue;
    const min = layer.minzoom ?? 0;
    const max = layer.maxzoom ?? 24;
    const live = map.getLayer(layer.id);
    if ((live.minzoom ?? 0) !== min || (live.maxzoom ?? 24) !== max) map.setLayerZoomRange(layer.id, min, max);
    for (const [kind, get, set] of [
      ['layout', 'getLayoutProperty', 'setLayoutProperty'],
      ['paint', 'getPaintProperty', 'setPaintProperty']
    ]) {
      for (const [key, value] of Object.entries(layer[kind] || {})) {
        if (!same(map[get](layer.id, key), value)) map[set](layer.id, key, value);
      }
      // Cechy, których nowy wygląd nie ustawia, wracają do wartości domyślnych.
      const leftovers = new Set(Object.keys(before.get(layer.id)?.[kind] || {}));
      if (kind === 'paint' && OPACITY[layer.type]) OPACITY[layer.type].forEach((key) => leftovers.add(key));
      for (const key of leftovers) {
        if (layer[kind]?.[key] === undefined && map[get](layer.id, key) != null) map[set](layer.id, key, null);
      }
    }
  }
}

function addPillImages(map) {
  const ratio = 2;
  const r = 9 * ratio;
  const size = r * 2 + 2;
  for (const [name, fill, border] of [['base-pill-light', '#fbf8f3', 'rgba(90,70,50,0.35)'], ['base-pill-dark', '#1b1715', 'rgba(255,220,180,0.25)']]) {
    if (map.hasImage(name)) continue;
    const canvas = document.createElement('canvas');
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    ctx.beginPath();
    ctx.arc(size / 2, size / 2, r - 1, 0, Math.PI * 2);
    ctx.fillStyle = fill;
    ctx.fill();
    ctx.lineWidth = ratio;
    ctx.strokeStyle = border;
    ctx.stroke();
    const c = size / 2;
    map.addImage(name, ctx.getImageData(0, 0, size, size), {
      pixelRatio: ratio,
      stretchX: [[c - 1, c + 1]],
      stretchY: [[c - 1, c + 1]],
      content: [r * 0.6, r * 0.5, size - r * 0.6, size - r * 0.5]
    });
  }
}

/** Przenosi napisy i punkty z ziemi pod budynki albo z powrotem na ich miejsce w stylu. */
export function placeGroundLayers(map, style, cityLayerId, underCity) {
  const ids = style.layers.map((l) => l.id).filter((id) => map.getLayer(id));
  if (underCity) {
    ids.filter((id) => GROUND_LAYERS.test(id)).forEach((id) => map.moveLayer(id, cityLayerId));
    return;
  }
  for (let i = ids.length - 2; i >= 0; i--) if (GROUND_LAYERS.test(ids[i])) map.moveLayer(ids[i], ids[i + 1]);
}

/** Czy inny tryb aplikacji steruje teraz kamerą (nawigacja, odtwarzanie). */
function isCameraBusy() {
  const c = document.body.classList;
  return c.contains('navigation-active') || c.contains('playback-mode');
}

export function createBasemapController(map) {
  const listeners = new Set();
  let current = null;
  let cityAvailable = true;
  let ready = false;
  let lastZoom = map.getZoom();
  let tilted = false;

  const pmtiles = getPmtilesUrl().replace(/^pmtiles:\/\//, '');
  const lowPower = window.matchMedia?.('(pointer: coarse)').matches || (navigator.hardwareConcurrency || 8) <= 4;
  const vehicles = createCityVehicles({ lowPower });
  const vehicleFollow = createVehicleFollow(map, vehicles);
  const city = createCityLayer({
    vehicles,
    sources: { pmtilesUrl: pmtiles, tileJsonUrl: isGlobalHybridEnabled() ? new URL(getGlobalTilesUrl(), window.location.href).href : '' },
    lowPower,
    onUnavailable: () => {
      cityAvailable = false;
      if (ready) syncCity();
    }
  });

  const overlay = createAnimOverlay(map);
  const globe = createGlobeView(map, { overlay, onChange: notify });
  const wind = createWind(map, { overlay, lowPower });
  wind.onChange(notify);
  const sky = createCitySky(map, {
    city,
    lowPower,
    getState: () => ({ active: ready && hasCityBuildings(), mode: getBasemapMode(), followTime: ready && getBasemapChoice() === AUTO_MODE }),
    onAltitude: followSun,
    onChange: notify
  });

  /** Tryb „według godziny”: jasna mapa w dzień, ciemna po zachodzie. Zwraca true, gdy wygląd się zmienił. */
  function followSun(altitude) {
    const before = getBasemapMode();
    const next = modeForSun(altitude, before);
    setAutoMode(next);
    if (next === before) return false;
    applyMode();
    notify();
    return true;
  }

  const hasTerrain = () => Boolean(map.getTerrain?.());

  function syncCity() {
    const mode = getBasemapMode();
    const wanted = isVectorMode(mode) && isCity3DWanted();
    // Miasto 3D stoi na płaskim terenie, więc przy włączonej rzeźbie terenu zastępują je zwykłe bryły.
    const custom = wanted && cityAvailable && !hasTerrain();
    if (custom !== hasCityBuildings()) placeGroundLayers(map, buildMapStyle(mode), city.id, custom);
    setCityBuildings(custom);
    city.configure({ enabled: custom, nightMode: mode === 'dark' });
    applyCustomizationsToMap(map);
    if (wanted && !custom && map.getLayer(BUILDINGS_LAYER_ID)) map.setLayoutProperty(BUILDINGS_LAYER_ID, 'visibility', 'visible');
    sky.refresh();
  }

  function notify() {
    document.body.dataset.basemap = getBasemapMode();
    listeners.forEach((fn) => fn());
  }

  function tilt(on) {
    if (isCameraBusy()) return;
    tilted = on;
    map.easeTo({ pitch: on ? TILT_PITCH : 0, duration: 700 });
  }

  const isCityMode = () => isVectorMode(getBasemapMode()) && isCity3DWanted();

  function setMode(mode) {
    if (!(BASEMAP_MODES.includes(mode) || mode === AUTO_MODE) || mode === getBasemapChoice()) return;
    const before = getBasemapMode();
    storeBasemapMode(mode);
    if (mode !== AUTO_MODE && !isGlobeWanted()) mapTime.reset();
    if (ready && getBasemapMode() !== before) applyMode();
    else if (ready) sky.refresh();
    notify();
    if (isCityMode() && map.getZoom() >= TILT_ZOOM && map.getPitch() < 5) tilt(true);
    else if (!isCityMode() && tilted) tilt(false);
  }

  function applyMode() {
    const style = buildMapStyle(getBasemapMode(), { flat: !isCity3DWanted() });
    setBaseStyleRef(style);
    applyStyleDiff(map, style, current);
    current = style;
    syncCity();
    globe.setMode(getBasemapMode());
    wind.setMode(getBasemapMode());
  }

  /** Glob ma domyślnie wygląd ciemny; po wyłączeniu wraca wygląd zwykłej mapy. */
  function setGlobe(on) {
    if (on === isGlobeWanted()) return;
    const before = getBasemapMode();
    mapTime.reset();
    storeGlobeWanted(on);
    if (ready) {
      if (getBasemapMode() !== before) applyMode();
      globe.setActive(on, { moveCamera: !isCameraBusy() });
    }
    tilted = false;
    notify();
  }

  /** Suwak godziny; null wraca do bieżącej chwili. */
  function setTime(date) {
    if (!date) {
      mapTime.reset();
      return;
    }
    setMode(AUTO_MODE);
    mapTime.set(date);
  }

  /** Które ustawienia nieba mają teraz sens: globu, miasta 3D albo żadne. */
  function skyPart() {
    if (isGlobeWanted()) return 'globe';
    return isCityMode() ? 'city' : null;
  }

  function setCity3D(on) {
    storeCity3DWanted(on);
    if (ready) applyMode();
    notify();
    if (on && map.getZoom() < TILT_ZOOM) return;
    tilt(on);
  }

  map.on('zoomend', (e) => {
    const zoom = map.getZoom();
    const before = lastZoom;
    lastZoom = zoom;
    if (!e.originalEvent || !isCityMode()) return;
    if (zoom >= TILT_ZOOM && before < TILT_ZOOM && map.getPitch() < 5) setTimeout(() => tilt(true), 0);
    else if (zoom < FLAT_ZOOM && tilted) setTimeout(() => tilt(false), 0);
  });
  let terrainOn = false;
  map.on('terrain', () => {
    if (hasTerrain() === terrainOn) return;
    terrainOn = !terrainOn;
    if (ready) syncCity();
  });

  function start() {
    ready = true;
    addPillImages(map);
    if (!map.getLayer(city.id)) map.addLayer(city, map.getLayer(BUILDINGS_LAYER_ID) ? BUILDINGS_LAYER_ID : undefined);
    globe.addLayers();
    applyMode();
    if (isGlobeWanted()) globe.setActive(true, { moveCamera: false });
    notify();
  }
  map.on('styleimagemissing', (e) => { if (String(e.id).startsWith('base-pill-')) addPillImages(map); });
  if (map.isStyleLoaded()) start();
  else map.once('style.load', start);

  // Presety i reset ustawień przywracają widoczność warstw, a bryły zależą też od wybranego wyglądu.
  events.on(EVENTS.LAYER_CONFIG_CHANGED, () => { if (ready && isVectorMode(getBasemapMode()) && !cityAvailable) syncCity(); });

  return {
    getMode: getBasemapMode,
    getChoice: getBasemapChoice,
    setMode,
    isCity3D: isCity3DWanted,
    setCity3D,
    isGlobe: isGlobeWanted,
    setGlobe,
    globe,
    wind,
    vehicles,
    vehicleFollow,
    sky,
    skyPart,
    setTime,
    getCenter: () => map.getCenter(),
    onChange: (fn) => listeners.add(fn),
    city
  };
}
