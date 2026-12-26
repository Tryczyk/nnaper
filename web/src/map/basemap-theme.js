import { BASEMAP_SOURCE_ID, GLOBAL_BASEMAP_SOURCE_ID } from '../core/config.js';

export const BASEMAP_MODES = Object.freeze(['satellite', 'light', 'dark']);
export const SATELLITE_LAYER_ID = 'Podkłady/Satelita (Świat - ESRI)';
export const CITY_LAYER_ID = 'base-city-3d';
/** Od tego zbliżenia mapa rysuje miasto 3D zamiast płaskiego planu. */
export const CITY_MIN_ZOOM = 15;

/** Szerokość jezdni w metrach; z tych samych wartości korzysta miasto 3D (latarnie, auta). */
export const ROAD_WIDTH_M = Object.freeze({
  motorway: 12, trunk: 11, ramp: 6, primary: 10, secondary: 9, tertiary: 7.5, minor: 6, service: 4, track: 3, path: 2.2, rail: 2.4
});

// Kolory: `far` widać z daleka, `near` po mocnym przybliżeniu (ulice miasta 3D).
const PALETTES = {
  light: {
    land: { far: '#f4f2ee', near: '#b9b2a0' },
    residential: { far: '#ebe7e2', near: '#b3ac9c' },
    industrial: { far: '#e9e4df', near: '#aea89b' },
    grass: { far: '#dfe9d3', near: '#a8ab80' },
    wood: { far: '#d4e3cc', near: '#8f9a6c' },
    park: { far: '#d8e8cb', near: '#a2a97a' },
    sand: { far: '#f3ead2', near: '#d6c8a2' },
    pitch: { far: '#d3e4c6', near: '#8fae84' },
    water: { far: '#b2d3e8', near: '#7f9fb4' },
    road: {
      motorway: ['#f5dc90', '#8f8c87'], trunk: ['#f5e3a9', '#8f8c87'], ramp: ['#f5e3a9', '#8f8c87'],
      primary: ['#f7ebc4', '#93908b'], secondary: ['#e6e1d6', '#96938d'], tertiary: ['#e6e1d8', '#989590'],
      minor: ['#e3ded6', '#9b9892'], service: ['#e6e2db', '#a39f97'], track: ['#ddd3bf', '#a5977b'],
      path: ['#e3dccf', '#c2b8a6'], cycle: ['#cfe0cc', '#b58f80'], rail: ['#c9c6cc', '#6f6a66'], ferry: ['#8fb6d3', '#7d9cb3']
    },
    boundary: '#b9b2c4',
    street: { text: '#5b5f78', halo: '#f7f5f1' },
    place: { text: '#5b5f82', halo: '#f7f5f1' },
    city: { text: '#1b1f33', halo: '#f7f5f1' },
    waterName: { text: '#4a7fa3', halo: '#d5e7f2' },
    building: '#cfc8bc',
    landmark: { text: '#2b2622', pill: '#fbf8f3' }
  },
  dark: {
    // `world`: barwa globu, na którym ląd ma być jaśniejszy od oceanu.
    land: { world: '#121d35', far: '#0f1322', near: '#17171a' },
    residential: { far: '#121728', near: '#1b1a1c' },
    industrial: { far: '#131827', near: '#1a1a1d' },
    grass: { far: '#0e1a20', near: '#151a12' },
    wood: { far: '#0e1b1f', near: '#10150f' },
    park: { far: '#0e1b1f', near: '#141a12' },
    sand: { far: '#1a1c28', near: '#26221b' },
    pitch: { far: '#10211f', near: '#17231a' },
    water: { world: '#050d1e', far: '#0c1d33', near: '#0a1420' },
    road: {
      motorway: ['#4b5275', '#54483a'], trunk: ['#474d6f', '#54483a'], ramp: ['#3d4363', '#4b4134'],
      primary: ['#363c5a', '#4f4437'], secondary: ['#2b3049', '#473d32'], tertiary: ['#262b42', '#40382f'],
      minor: ['#20253a', '#38322b'], service: ['#1b2032', '#2f2b27'], track: ['#1f2333', '#2a261f'],
      path: ['#1d2233', '#2d2925'], cycle: ['#1c2b33', '#33291f'], rail: ['#2b3047', '#2b2a2d'], ferry: ['#1d3a57', '#16293d']
    },
    boundary: '#3b3f63',
    street: { text: '#9aa1bd', halo: '#0f1322' },
    place: { text: '#8f96b3', halo: '#0f1322' },
    city: { text: '#ffffff', halo: '#0f1322' },
    waterName: { text: '#5f8fb8', halo: '#0c1d33' },
    building: '#262733',
    landmark: { text: '#f5efe6', pill: '#1b1715' }
  }
};

// Plan 2D z bliska: bez kolorów miasta 3D, za to z ulicami wyraźniejszymi niż z daleka.
const FLAT = {
  light: { building: '#d9d2c8', road: { secondary: '#fbf6e6', tertiary: '#ffffff', minor: '#ffffff', service: '#faf8f5', path: '#f7f2e8' } },
  dark: { building: '#1d2236', road: { secondary: '#39405f', tertiary: '#343a58', minor: '#2d3350', service: '#262b45', path: '#232840' } }
};

function flatPalette(mode) {
  const p = PALETTES[mode];
  const out = { ...p, building: FLAT[mode].building, road: {} };
  for (const [key, c] of Object.entries(p)) if (c?.far) out[key] = { ...c, near: c.far };
  for (const [key, [far]] of Object.entries(p.road)) out.road[key] = [far, FLAT[mode].road[key] || far];
  return out;
}

export function isVectorMode(mode) {
  return mode === 'light' || mode === 'dark';
}

function zoomColor(pair) {
  const [far, near] = Array.isArray(pair) ? pair : [pair.far, pair.near];
  const world = pair.world ? [4, pair.world, 6.5, far] : [];
  return ['interpolate', ['linear'], ['zoom'], ...world, 14.4, far, 15.8, near];
}

/** Szerokość drogi: z daleka stała w pikselach, z bliska rzeczywista w metrach (dla szerokości geogr. ok. 52°). */
function roadWidth(px, meters) {
  const at = (zoom) => (meters * 512 * 2 ** zoom) / (40075016 * Math.cos((52 * Math.PI) / 180));
  return [
    'interpolate', ['exponential', 2], ['zoom'],
    6, Math.max(0.4, px * 0.35), 10, px * 0.6, 13, px,
    15.5, Math.max(px, at(15.5)), 18, Math.max(px, at(18))
  ];
}

const ROAD_LAYERS = [
  // [klucz palety, warstwa lokalna, odpowiednik światowy, piksele na z13, metry, najmniejszy zoom]
  ['motorway', 'Drogi/Szybkiego ruchu/Autostrady', 'global-roads-motorway', 2.8, ROAD_WIDTH_M.motorway, 5],
  ['trunk', 'Drogi/Szybkiego ruchu/Ekspresówki', 'global-roads-expressway', 2.6, ROAD_WIDTH_M.trunk, 5],
  ['ramp', 'Drogi/Szybkiego ruchu/Węzły i łącznice', 'global-roads-ramps', 1.4, ROAD_WIDTH_M.ramp, 10],
  ['primary', 'Drogi/Sieć podstawowa/Drogi krajowe', 'global-roads-primary', 2.2, ROAD_WIDTH_M.primary, 7],
  ['secondary', 'Drogi/Sieć podstawowa/Wojewódzkie', 'global-roads-secondary', 1.7, ROAD_WIDTH_M.secondary, 9],
  ['tertiary', 'Drogi/Sieć podstawowa/Powiatowe', 'global-roads-tertiary', 1.4, ROAD_WIDTH_M.tertiary, 10],
  ['minor', 'Drogi/Sieć lokalna/Osiedlowe i gminne', 'global-roads-minor', 1.1, ROAD_WIDTH_M.minor, 12],
  ['service', 'Drogi/Sieć lokalna/Dojazdowe i parkingi', 'global-roads-service', 0.8, ROAD_WIDTH_M.service, 14],
  ['track', 'Drogi/Sieć lokalna/Gruntowe', 'global-roads-track', 0.8, ROAD_WIDTH_M.track, 13],
  ['cycle', 'Ruch alternatywny/Drogi rowerowe', 'global-alt-cycle', 0.8, ROAD_WIDTH_M.path, 13.5],
  ['path', 'Ruch alternatywny/Chodniki i deptaki', 'global-alt-foot', 0.7, ROAD_WIDTH_M.path, 14],
  ['rail', 'Ruch alternatywny/Kolej i tramwaje', 'global-alt-rail', 1, ROAD_WIDTH_M.rail, 10],
  ['ferry', 'Ruch alternatywny/Szlaki morskie', 'global-alt-ferry', 0.9, 2, 8]
];

const PLACE_LABELS = ['Granice i Etykiety/Miejscowości', 'global-labels-places'];
const CITY_LABELS = ['Granice i Etykiety/Miasta', 'global-labels-cities'];
const STREET_LABELS = ['Granice i Etykiety/Nazwy ulic', 'global-labels-streets'];
const BOUNDARIES = ['Granice i Etykiety/Granice administracyjne', 'global-boundary'];

function buildThemeOverrides(p) {
  const out = new Map();
  const label = (ids, { text, halo }, layout, paint = {}) => {
    for (const id of ids) {
      out.set(id, { paint: { 'text-color': text, 'text-halo-color': halo, 'text-halo-width': 1.5, 'text-halo-blur': 0.3, ...paint }, layout });
    }
  };

  out.set('bg', { paint: { 'background-color': zoomColor(p.land) } });
  out.set(SATELLITE_LAYER_ID, { layout: { visibility: 'none' } });
  for (const [key, local, global, px, meters, minzoom] of ROAD_LAYERS) {
    for (const id of [local, global]) {
      const paint = { 'line-color': zoomColor(p.road[key]), 'line-width': roadWidth(px, meters), 'line-opacity': 1 };
      if (key === 'path' || key === 'track') paint['line-dasharray'] = null;
      out.set(id, { minzoom, paint });
    }
  }
  for (const id of BOUNDARIES) {
    out.set(id, { paint: { 'line-color': p.boundary, 'line-width': 0.8, 'line-opacity': ['interpolate', ['linear'], ['zoom'], 13, 0.55, 15.5, 0] } });
  }
  label(STREET_LABELS, p.street, { 'text-size': ['interpolate', ['linear'], ['zoom'], 13, 10.5, 16, 12, 18, 14], 'text-font': ['Overpass Regular'] });
  for (const id of STREET_LABELS) out.get(id).minzoom = 13;
  label(PLACE_LABELS, p.place, {
    'text-size': ['interpolate', ['linear'], ['zoom'], 8, 11, 12, ['match', ['get', 'class'], 'town', 15, 12.5], 16, 14],
    'text-font': ['Overpass Regular']
  });
  label(CITY_LABELS, p.city, { 'text-size': ['interpolate', ['linear'], ['zoom'], 5, 12, 10, 15, 13, 19], 'text-font': ['Overpass SemiBold'] });
  label(['Teren i Woda/Nazwy akwenów'], p.waterName, {});
  out.set('Budynki/Bryły 3D', { minzoom: 14, paint: { 'fill-extrusion-color': p.building, 'fill-extrusion-opacity': 0.95 } });

  // Kropki POI zasłaniałyby plan, dlatego pojawiają się dopiero przy największym zbliżeniu.
  for (const name of ['Miejsca kultu', 'Gastronomia', 'Opieka zdrowotna', 'Sklepy i usługi', 'Kultura i rozrywka', 'Edukacja', 'Paliwo i ładowarki EV', 'Turystyka i noclegi', 'Pozostałe (OSM)']) {
    out.set(`Punkty POI/${name}`, { minzoom: name === 'Pozostałe (OSM)' ? 17.5 : 17, paint: { 'circle-radius': 3 } });
  }
  out.set('Infrastruktura drogowa/Przejścia dla pieszych', { minzoom: 17 });
  out.set('Infrastruktura drogowa/Progi zwalniające', { minzoom: 16 });
  out.set('Infrastruktura drogowa/Sygnalizacja drogowa', { minzoom: 16 });
  return out;
}

/** Tło planu (ląd, zieleń, woda, budynki). Osobne warstwy: nie ma ich w drzewie warstw ani w studiu stylów. */
function buildGroundLayers(source, prefix, palette, visible) {
  const p = palette;
  const layout = { visibility: visible ? 'visible' : 'none' };
  const fill = (name, sourceLayer, color, filter, extra = {}) => ({
    id: `base-${prefix}-${name}`,
    source,
    'source-layer': sourceLayer,
    type: 'fill',
    layout: { ...layout },
    paint: { 'fill-color': zoomColor(color), 'fill-antialias': false },
    ...(filter ? { filter } : {}),
    ...extra
  });
  return [
    fill('residential', 'landuse', p.residential, ['in', 'class', 'residential', 'suburb', 'neighbourhood', 'retail', 'commercial'], { minzoom: 6 }),
    fill('industrial', 'landuse', p.industrial, ['in', 'class', 'industrial', 'railway', 'garages', 'quarry', 'military'], { minzoom: 9 }),
    fill('grass', 'landcover', p.grass, ['in', 'class', 'grass', 'farmland', 'wetland'], { minzoom: 11 }),
    fill('park', 'landuse', p.park, ['in', 'class', 'cemetery', 'park', 'zoo'], { minzoom: 11 }),
    fill('sand', 'landcover', p.sand, ['==', 'class', 'sand'], { minzoom: 9 }),
    fill('wood', 'landcover', p.wood, ['==', 'class', 'wood']),
    fill('pitch', 'landuse', p.pitch, ['in', 'class', 'pitch', 'playground', 'stadium', 'track'], { minzoom: 13 }),
    fill('water', 'water', p.water, ['!=', 'brunnel', 'tunnel'], { paint: { 'fill-color': zoomColor(p.water), 'fill-antialias': true } }),
    {
      id: `base-${prefix}-waterway`,
      source,
      'source-layer': 'waterway',
      type: 'line',
      minzoom: 9,
      filter: ['!=', 'brunnel', 'tunnel'],
      layout: { ...layout, 'line-cap': 'round', 'line-join': 'round' },
      paint: { 'line-color': zoomColor(p.water), 'line-width': ['interpolate', ['exponential', 1.5], ['zoom'], 9, 0.5, 14, 1.8, 18, 9] }
    },
    {
      id: `base-${prefix}-building`,
      source,
      'source-layer': 'building',
      type: 'fill',
      minzoom: 13.5,
      layout: { ...layout },
      paint: { 'fill-color': p.building, 'fill-opacity': ['interpolate', ['linear'], ['zoom'], 13.5, 0, 14.5, 0.6] }
    }
  ];
}

function buildLandmarkLayer(palette, mode, visible) {
  return {
    id: 'base-landmarks',
    source: BASEMAP_SOURCE_ID,
    'source-layer': 'poi',
    type: 'symbol',
    minzoom: 15,
    filter: [
      'all',
      ['has', 'name'],
      ['in', 'subclass', 'place_of_worship', 'christian', 'museum', 'castle', 'monument', 'theatre', 'stadium', 'townhall', 'station', 'marketplace', 'tower', 'city_gate']
    ],
    layout: {
      visibility: visible ? 'visible' : 'none',
      'text-field': ['get', 'name'],
      'text-font': ['Overpass SemiBold'],
      'text-size': 11.5,
      'text-max-width': 16,
      'text-anchor': 'bottom',
      'text-offset': [0, -1.6],
      'text-padding': 14,
      'symbol-sort-key': ['get', 'rank'],
      'icon-image': `base-pill-${mode === 'dark' ? 'dark' : 'light'}`,
      'icon-text-fit': 'both',
      'icon-text-fit-padding': [4, 9, 3, 9]
    },
    paint: { 'text-color': palette.landmark.text, 'text-halo-color': palette.landmark.pill, 'text-halo-width': 2.2 }
  };
}

/** Nakłada wybrany wygląd na styl bazowy. Zestaw warstw jest zawsze ten sam, zmieniają się tylko ich ustawienia. */
export function applyBasemapTheme(style, mode, { flat = false } = {}) {
  const vector = isVectorMode(mode);
  const palette = vector && flat ? flatPalette(mode) : PALETTES[vector ? mode : 'light'];
  const overrides = vector ? buildThemeOverrides(palette) : new Map();
  const layers = [];

  for (const layer of style.layers) {
    const o = overrides.get(layer.id);
    const next = o
      ? { ...layer, ...(o.minzoom !== undefined ? { minzoom: o.minzoom } : {}), layout: { ...layer.layout, ...o.layout }, paint: { ...layer.paint, ...o.paint } }
      : layer;
    if (o) {
      for (const [k, v] of Object.entries(next.paint)) if (v === null) delete next.paint[k];
    }
    if (layer.id === 'Granice i Etykiety/Nazwy ulic') layers.push(buildLandmarkLayer(palette, mode, vector));
    layers.push(next);
    if (layer.id === SATELLITE_LAYER_ID) {
      if (style.sources[GLOBAL_BASEMAP_SOURCE_ID]) layers.push(...buildGroundLayers(GLOBAL_BASEMAP_SOURCE_ID, 'global', palette, vector));
      layers.push(...buildGroundLayers(BASEMAP_SOURCE_ID, 'local', palette, vector));
    }
  }
  return { ...style, layers };
}
