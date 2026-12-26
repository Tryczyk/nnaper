import { absoluteApiUrl } from '../core/api.js';
import {
  BASEMAP_SOURCE_ID,
  GLOBAL_BASEMAP_SOURCE_ID,
  getGlobalTilesUrl,
  getGlyphsUrl,
  getPmtilesUrl,
  getTerrainTilesUrl,
  isGlobalHybridEnabled
} from '../core/config.js';
import { applyBasemapTheme } from './basemap-theme.js';

// Poza Polską nazwy miejsc po polsku, a gdy ich nie ma, przynajmniej alfabetem łacińskim.
const POLISH_NAME = ['coalesce', ['get', 'name:pl'], ['get', 'name:latin'], ['get', 'name']];

function buildGlobalVectorLayers() {
  const specs = [
    ['global-roads-motorway', 'transportation', 'line', ['all', ['!=', 'surface', 'unpaved'], ['==', 'class', 'motorway'], ['!=', 'ramp', 1]], { 'line-color': '#ef4444', 'line-width': 3.2, 'line-opacity': 0.9 }, { 'line-join': 'round', 'line-cap': 'round' }],
    ['global-roads-expressway', 'transportation', 'line', ['all', ['!=', 'surface', 'unpaved'], ['!=', 'ramp', 1], ['any', ['==', 'class', 'trunk'], ['==', 'expressway', 1]]], { 'line-color': '#dc2626', 'line-width': 2.8, 'line-opacity': 0.9 }, { 'line-join': 'round', 'line-cap': 'round' }],
    ['global-roads-ramps', 'transportation', 'line', ['all', ['!=', 'surface', 'unpaved'], ['==', 'ramp', 1]], { 'line-color': '#f87171', 'line-width': 1.8, 'line-opacity': 0.85 }, { 'line-join': 'round', 'line-cap': 'round' }],
    ['global-roads-primary', 'transportation', 'line', ['all', ['!=', 'surface', 'unpaved'], ['!=', 'ramp', 1], ['==', 'class', 'primary']], { 'line-color': '#f97316', 'line-width': 2.4, 'line-opacity': 0.9 }, { 'line-join': 'round', 'line-cap': 'round' }],
    ['global-roads-secondary', 'transportation', 'line', ['all', ['!=', 'surface', 'unpaved'], ['==', 'class', 'secondary']], { 'line-color': '#fb923c', 'line-width': 2.0, 'line-opacity': 0.9 }, { 'line-join': 'round', 'line-cap': 'round' }],
    ['global-roads-tertiary', 'transportation', 'line', ['all', ['!=', 'surface', 'unpaved'], ['==', 'class', 'tertiary']], { 'line-color': '#facc15', 'line-width': 1.8, 'line-opacity': 0.88 }, { 'line-join': 'round', 'line-cap': 'round' }],
    ['global-roads-minor', 'transportation', 'line', ['all', ['!=', 'surface', 'unpaved'], ['!in', 'class', 'track', 'path', 'pedestrian', 'footway', 'steps', 'cycleway', 'motorway', 'trunk', 'primary', 'secondary', 'tertiary', 'service', 'rail', 'transit', 'ferry']], { 'line-color': '#94a3b8', 'line-width': 1.2, 'line-opacity': 0.85 }, { 'line-join': 'round', 'line-cap': 'round' }],
    ['global-roads-service', 'transportation', 'line', ['all', ['!=', 'surface', 'unpaved'], ['==', 'class', 'service']], { 'line-color': '#64748b', 'line-width': 1.0, 'line-opacity': 0.8 }, { 'line-join': 'round', 'line-cap': 'round' }],
    ['global-roads-track', 'transportation', 'line', ['all', ['!in', 'class', 'rail', 'transit', 'ferry'], ['any', ['==', 'class', 'track'], ['==', 'surface', 'unpaved']]], { 'line-color': '#f59e0b', 'line-width': 1.6, 'line-dasharray': [2, 1.5], 'line-opacity': 0.85 }, { 'line-join': 'round', 'line-cap': 'round' }],
    ['global-alt-cycle', 'transportation', 'line', ['any', ['==', 'subclass', 'cycleway'], ['==', 'class', 'cycleway'], ['==', 'bicycle', 'designated']], { 'line-color': '#10b981', 'line-width': 2.2, 'line-opacity': 0.85 }, { 'line-join': 'round', 'line-cap': 'round' }],
    ['global-alt-foot', 'transportation', 'line', ['in', 'class', 'path', 'pedestrian', 'footway', 'steps'], { 'line-color': '#a855f7', 'line-width': 1.4, 'line-dasharray': [1.5, 1.5], 'line-opacity': 0.8 }, { 'line-join': 'round', 'line-cap': 'round' }],
    ['global-alt-rail', 'transportation', 'line', ['in', 'class', 'rail', 'transit'], { 'line-color': '#cbd5e1', 'line-width': 1.6, 'line-dasharray': [3, 2], 'line-opacity': 0.85 }, { 'line-join': 'round', 'line-cap': 'round' }],
    ['global-alt-ferry', 'transportation', 'line', ['==', 'class', 'ferry'], { 'line-color': '#67e8f9', 'line-width': 1.4, 'line-dasharray': [3, 2], 'line-opacity': 0.85 }, { 'line-join': 'round', 'line-cap': 'round' }],
    ['global-boundary', 'boundary', 'line', null, { 'line-color': '#ec4899', 'line-width': 1.4, 'line-dasharray': [4, 2], 'line-opacity': 0.55 }, {}],
    ['global-labels-streets', 'transportation_name', 'symbol', null, { 'text-color': '#f8fafc', 'text-halo-color': '#090d16', 'text-halo-width': 2.2, 'text-halo-blur': 0.4 }, { 'symbol-placement': 'line', 'symbol-spacing': 320, 'text-max-angle': 30, 'text-field': ['get', 'name'], 'text-size': ['interpolate', ['linear'], ['zoom'], 11, 11.5, 13, 13, 15, 14.5, 18, 16.5], 'text-letter-spacing': 0.02, 'text-font': ['Overpass SemiBold'] }],
    ['global-labels-places', 'place', 'symbol', ['in', 'class', 'town', 'village', 'hamlet', 'suburb'], { 'text-color': '#f1f5f9', 'text-halo-color': '#020617', 'text-halo-width': 2.3, 'text-halo-blur': 0.45 }, { 'text-field': POLISH_NAME, 'text-size': ['interpolate', ['linear'], ['zoom'], 9, ['match', ['get', 'class'], 'town', 13.5, 'suburb', 12.5, 12], 12, ['match', ['get', 'class'], 'town', 16.5, 'suburb', 15, 14], 16, ['match', ['get', 'class'], 'town', 19, 'suburb', 16.5, 15.5]], 'text-letter-spacing': 0.02, 'text-max-width': 9, 'text-font': ['Overpass SemiBold'] }],
    ['global-labels-cities', 'place', 'symbol', ['==', 'class', 'city'], { 'text-color': '#ffffff', 'text-halo-color': '#020617', 'text-halo-width': 2.6, 'text-halo-blur': 0.5 }, { 'text-field': POLISH_NAME, 'text-size': ['interpolate', ['linear'], ['zoom'], 6, 14, 10, 18.5, 13, 22.5], 'text-letter-spacing': 0.04, 'text-padding': 4, 'text-font': ['Overpass Bold'] }]
  ];
  return specs.map(([id, sourceLayer, type, filter, paint, layout]) => {
    const def = { id, source: GLOBAL_BASEMAP_SOURCE_ID, 'source-layer': sourceLayer, type, layout, paint };
    if (filter) def.filter = filter;
    return def;
  });
}

/**
 * @param {'satellite'|'light'|'dark'} mode wygląd podkładu
 * @param {{flat?: boolean}} [options] flat: czysty plan także z bliska, bez kolorów miasta 3D
 */
export function buildMapStyle(mode = 'satellite', options) {
  return applyBasemapTheme(buildBaseStyle(), mode, options);
}

function buildBaseStyle() {
  const pmtilesUrl = getPmtilesUrl();
  const globalTilesUrl = isGlobalHybridEnabled() ? getGlobalTilesUrl() : '';
  const useOnlyGlobalBasemap = !pmtilesUrl && Boolean(globalTilesUrl);
  const globalLayers = (!useOnlyGlobalBasemap && globalTilesUrl) ? buildGlobalVectorLayers() : [];
  const sources = {
    [BASEMAP_SOURCE_ID]: {
      type: 'vector',
      url: pmtilesUrl || globalTilesUrl
    },
    ...(!useOnlyGlobalBasemap && globalTilesUrl
      ? {
          [GLOBAL_BASEMAP_SOURCE_ID]: {
            type: 'vector',
            url: globalTilesUrl
          }
        }
      : {}),
      'osm-infrastructure-source': {
        type: 'vector',
        tiles: [absoluteApiUrl('/api/infrastructure/{z}/{x}/{y}.pbf')],
        minzoom: 5,
        maxzoom: 18
      },
      'osm-pois-source': {
        type: 'vector',
        tiles: [absoluteApiUrl('/api/poi/{z}/{x}/{y}.pbf')],
        minzoom: 11,
        maxzoom: 18
      },
      'terrain-dem': {
        type: 'raster-dem',
        tiles: [getTerrainTilesUrl()],
        tileSize: 256,
        maxzoom: 15,
        encoding: 'terrarium'
      },
      'world-satellite-source': {
        type: 'raster',
        tiles: [
          'https://services.arcgisonline.com/ArcGIS/rest/services/World_Imagery/MapServer/tile/{z}/{y}/{x}'
        ],
        tileSize: 256,
        maxzoom: 19,
        attribution: 'Satelita: &copy; Esri, Maxar, Earthstar Geographics'
      }
  };
  return {
    version: 8,
    glyphs: getGlyphsUrl(),
    sources,
    layers: [
      { id: 'bg', type: 'background', paint: { 'background-color': '#090d16' } },
      {
        id: 'Podkłady/Satelita (Świat - ESRI)',
        source: 'world-satellite-source',
        type: 'raster',
        layout: { visibility: 'visible' },
        paint: { 'raster-opacity': 1.0 }
      },
      ...globalLayers,
      {
        id: 'Teren i Woda/Wody powierzchniowe',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'water',
        type: 'fill',
        layout: { visibility: 'none' },
        paint: { 'fill-color': '#0284c7', 'fill-opacity': 0.45 }
      },
      {
        id: 'Teren i Woda/Rzeki i cieki',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'waterway',
        type: 'line',
        layout: { visibility: 'none', 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#38bdf8', 'line-width': 1.4, 'line-opacity': 0.8 }
      },
      {
        id: 'Teren i Woda/Lasy i pokrycie terenu',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'landcover',
        type: 'fill',
        layout: { visibility: 'none' },
        paint: { 'fill-color': '#16a34a', 'fill-opacity': 0.3 }
      },
      {
        id: 'Teren i Woda/Zabudowa i tereny',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'landuse',
        type: 'fill',
        layout: { visibility: 'none' },
        paint: { 'fill-color': '#475569', 'fill-opacity': 0.25 }
      },
      {
        id: 'Teren i Woda/Parki i rezerwaty',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'park',
        type: 'fill',
        layout: { visibility: 'none' },
        paint: { 'fill-color': '#22c55e', 'fill-opacity': 0.32 }
      },
      {
        id: 'Lotnictwo i Góry/Pasy startowe',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'aeroway',
        type: 'line',
        layout: { visibility: 'none', 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#cbd5e1', 'line-width': 2.2, 'line-opacity': 0.85 }
      },
      {
        id: 'Drogi/Szybkiego ruchu/Autostrady',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'transportation',
        filter: ['all', ['!=', 'surface', 'unpaved'], ['==', 'class', 'motorway'], ['!=', 'ramp', 1]],
        type: 'line',
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#ef4444', 'line-width': 3.4 }
      },
      {
        id: 'Drogi/Szybkiego ruchu/Ekspresówki',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'transportation',
        filter: ['all', ['!=', 'surface', 'unpaved'], ['!=', 'ramp', 1], ['any', ['==', 'class', 'trunk'], ['==', 'expressway', 1]]],
        type: 'line',
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#dc2626', 'line-width': 3.0 }
      },
      {
        id: 'Drogi/Szybkiego ruchu/Węzły i łącznice',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'transportation',
        filter: ['all', ['!=', 'surface', 'unpaved'], ['==', 'ramp', 1]],
        type: 'line',
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#f87171', 'line-width': 1.9 }
      },
      {
        id: 'Drogi/Sieć podstawowa/Drogi krajowe',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'transportation',
        filter: ['all', ['!=', 'surface', 'unpaved'], ['!=', 'ramp', 1], ['==', 'class', 'primary']],
        type: 'line',
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#f97316', 'line-width': 2.6 }
      },
      {
        id: 'Drogi/Sieć podstawowa/Wojewódzkie',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'transportation',
        filter: ['all', ['!=', 'surface', 'unpaved'], ['==', 'class', 'secondary']],
        type: 'line',
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#fb923c', 'line-width': 2.2 }
      },
      {
        id: 'Drogi/Sieć podstawowa/Powiatowe',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'transportation',
        filter: ['all', ['!=', 'surface', 'unpaved'], ['==', 'class', 'tertiary']],
        type: 'line',
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#facc15', 'line-width': 1.9 }
      },
      {
        id: 'Drogi/Sieć lokalna/Osiedlowe i gminne',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'transportation',
        filter: [
          'all',
          ['!=', 'surface', 'unpaved'],
          [
            '!in',
            'class',
            'track', 'path', 'pedestrian', 'footway', 'steps', 'cycleway',
            'motorway', 'trunk', 'primary', 'secondary', 'tertiary', 'service', 'rail', 'transit', 'ferry'
          ]
        ],
        type: 'line',
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#94a3b8', 'line-width': 1.4 }
      },
      {
        id: 'Drogi/Sieć lokalna/Dojazdowe i parkingi',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'transportation',
        filter: ['all', ['!=', 'surface', 'unpaved'], ['==', 'class', 'service']],
        type: 'line',
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#64748b', 'line-width': 1.1 }
      },
      {
        id: 'Drogi/Sieć lokalna/Gruntowe',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'transportation',
        filter: [
          'all',
          ['!in', 'class', 'rail', 'transit', 'ferry'],
          ['any', ['==', 'class', 'track'], ['==', 'surface', 'unpaved']]
        ],
        type: 'line',
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#f59e0b', 'line-width': 1.7, 'line-dasharray': [2, 1.5] }
      },
      {
        id: 'Ruch alternatywny/Drogi rowerowe',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'transportation',
        filter: ['any', ['==', 'subclass', 'cycleway'], ['==', 'class', 'cycleway'], ['==', 'bicycle', 'designated']],
        type: 'line',
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#10b981', 'line-width': 2.5 }
      },
      {
        id: 'Ruch alternatywny/Chodniki i deptaki',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'transportation',
        filter: ['in', 'class', 'path', 'pedestrian', 'footway', 'steps'],
        type: 'line',
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#a855f7', 'line-width': 1.5, 'line-dasharray': [1.5, 1.5] }
      },
      {
        id: 'Ruch alternatywny/Kolej i tramwaje',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'transportation',
        filter: ['in', 'class', 'rail', 'transit'],
        type: 'line',
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#cbd5e1', 'line-width': 1.8, 'line-dasharray': [3, 2] }
      },
      {
        id: 'Ruch alternatywny/Szlaki morskie',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'transportation',
        filter: ['==', 'class', 'ferry'],
        type: 'line',
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#67e8f9', 'line-width': 1.5, 'line-dasharray': [3, 2] }
      },
      {
        id: 'Budynki/Bryły 3D',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'building',
        type: 'fill-extrusion',
        layout: { visibility: 'none' },
        paint: {
          'fill-extrusion-color': '#1e293b',
          'fill-extrusion-height': ['coalesce', ['get', 'render_height'], 6],
          'fill-extrusion-base': 0,
          'fill-extrusion-opacity': 0.92,
          'fill-extrusion-vertical-gradient': true
        }
      },
      {
        id: 'Punkty POI/Miejsca kultu',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'poi',
        filter: ['==', 'subclass', 'place_of_worship'],
        type: 'circle',
        paint: {
          'circle-color': '#facc15',
          'circle-radius': 4.5,
          'circle-stroke-width': 0,
          'circle-stroke-color': '#facc15',
          'circle-pitch-alignment': 'map',
          'circle-pitch-scale': 'viewport'
        }
      },
      {
        id: 'Punkty POI/Gastronomia',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'poi',
        filter: ['in', 'class', 'restaurant', 'cafe', 'fast_food', 'bar', 'pub'],
        type: 'circle',
        paint: {
          'circle-color': '#fb923c',
          'circle-radius': 4.0,
          'circle-stroke-width': 0,
          'circle-stroke-color': '#fb923c',
          'circle-pitch-alignment': 'map',
          'circle-pitch-scale': 'viewport'
        }
      },
      {
        id: 'Punkty POI/Opieka zdrowotna',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'poi',
        filter: ['in', 'class', 'hospital', 'pharmacy', 'doctors'],
        type: 'circle',
        paint: {
          'circle-color': '#f43f5e',
          'circle-radius': 4.5,
          'circle-stroke-width': 0,
          'circle-stroke-color': '#f43f5e',
          'circle-pitch-alignment': 'map',
          'circle-pitch-scale': 'viewport'
        }
      },
      {
        id: 'Punkty POI/Sklepy i usługi',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'poi',
        filter: ['in', 'class', 'shop', 'grocery', 'supermarket', 'convenience', 'bakery', 'clothes', 'fuel', 'bank', 'post', 'lodging'],
        type: 'circle',
        paint: {
          'circle-color': '#38bdf8',
          'circle-radius': 4.0,
          'circle-stroke-width': 0,
          'circle-stroke-color': '#38bdf8',
          'circle-pitch-alignment': 'map',
          'circle-pitch-scale': 'viewport'
        }
      },
      {
        id: 'Punkty POI/Kultura i rozrywka',
        source: 'osm-pois-source',
        'source-layer': 'osm-pois',
        minzoom: 11,
        filter: ['in', 'subclass', 'cinema', 'theatre', 'museum', 'library', 'arts_centre', 'gallery', 'nightclub'],
        type: 'circle',
        paint: {
          'circle-color': '#a855f7',
          'circle-radius': 4.5,
          'circle-stroke-width': 1,
          'circle-stroke-color': '#090d16',
          'circle-pitch-alignment': 'map',
          'circle-pitch-scale': 'viewport'
        }
      },
      {
        id: 'Punkty POI/Edukacja',
        source: 'osm-pois-source',
        'source-layer': 'osm-pois',
        minzoom: 11,
        filter: ['in', 'subclass', 'school', 'university', 'college', 'kindergarten'],
        type: 'circle',
        paint: {
          'circle-color': '#eab308',
          'circle-radius': 4.2,
          'circle-stroke-width': 1,
          'circle-stroke-color': '#090d16',
          'circle-pitch-alignment': 'map',
          'circle-pitch-scale': 'viewport'
        }
      },
      {
        id: 'Punkty POI/Paliwo i ładowarki EV',
        source: 'osm-pois-source',
        'source-layer': 'osm-pois',
        minzoom: 11,
        filter: ['in', 'subclass', 'fuel', 'charging_station', 'car_wash'],
        type: 'circle',
        paint: {
          'circle-color': '#22c55e',
          'circle-radius': 4.6,
          'circle-stroke-width': 1,
          'circle-stroke-color': '#090d16',
          'circle-pitch-alignment': 'map',
          'circle-pitch-scale': 'viewport'
        }
      },
      {
        id: 'Punkty POI/Turystyka i noclegi',
        source: 'osm-pois-source',
        'source-layer': 'osm-pois',
        minzoom: 11,
        filter: ['in', 'subclass', 'tourism', 'hotel', 'motel', 'hostel', 'guest_house', 'camp_site', 'viewpoint', 'attraction', 'castle', 'monument', 'memorial'],
        type: 'circle',
        paint: {
          'circle-color': '#f97316',
          'circle-radius': 4.5,
          'circle-stroke-width': 1,
          'circle-stroke-color': '#090d16',
          'circle-pitch-alignment': 'map',
          'circle-pitch-scale': 'viewport'
        }
      },
      {
        id: 'Punkty POI/Pozostałe (OSM)',
        source: 'osm-pois-source',
        'source-layer': 'osm-pois',
        minzoom: 12,
        filter: ['!in', 'subclass', 'cinema', 'theatre', 'museum', 'library', 'arts_centre', 'gallery', 'nightclub', 'school', 'university', 'college', 'kindergarten', 'fuel', 'charging_station', 'car_wash', 'tourism', 'hotel', 'motel', 'hostel', 'guest_house', 'camp_site', 'viewpoint', 'attraction', 'castle', 'monument', 'memorial'],
        type: 'circle',
        paint: {
          'circle-color': '#94a3b8',
          'circle-radius': 3.5,
          'circle-stroke-width': 0.8,
          'circle-stroke-color': '#090d16',
          'circle-pitch-alignment': 'map',
          'circle-pitch-scale': 'viewport'
        }
      },
      {
        id: 'Infrastruktura drogowa/Odcinkowe pomiary prędkości',
        source: 'osm-infrastructure-source',
        'source-layer': 'osm-infrastructure',
        filter: ['==', 'category', 'average_speed'],
        type: 'line',
        minzoom: 5,
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: {
          'line-color': '#d946ef',
          'line-width': ['interpolate', ['linear'], ['zoom'], 5, 3.0, 11, 4.5, 16, 6.0],
          'line-opacity': 0.96
        }
      },
      {
        id: 'Infrastruktura drogowa/Odcinkowe pomiary prędkości - znaki',
        source: 'osm-infrastructure-source',
        'source-layer': 'osm-infrastructure',
        filter: ['==', 'category', 'average_speed_point'],
        type: 'circle',
        minzoom: 5,
        paint: {
          'circle-color': '#d946ef',
          'circle-radius': ['interpolate', ['linear'], ['zoom'], 5, 3.0, 10, 4.5, 13, 6.0, 16, 7.5],
          'circle-stroke-width': 1.5,
          'circle-stroke-color': '#ffffff',
          'circle-opacity': 0.95
        }
      },
      {
        id: 'Infrastruktura drogowa/Przejścia dla pieszych',
        source: 'osm-infrastructure-source',
        'source-layer': 'osm-infrastructure',
        filter: ['==', 'category', 'crossing'],
        type: 'circle',
        minzoom: 14,
        paint: {
          'circle-color': '#38bdf8',
          'circle-radius': ['interpolate', ['linear'], ['zoom'], 14, 3.5, 16, 4.5, 18, 6.0],
          'circle-stroke-width': 1.5,
          'circle-stroke-color': '#ffffff',
          'circle-opacity': 0.95
        }
      },
      {
        id: 'Infrastruktura drogowa/Progi zwalniające',
        source: 'osm-infrastructure-source',
        'source-layer': 'osm-infrastructure',
        filter: ['==', 'category', 'speed_bump'],
        type: 'symbol',
        minzoom: 13,
        layout: {
          'icon-image': 'icon-infra-speed-bump',
          'icon-size': ['interpolate', ['linear'], ['zoom'], 13, 0.55, 15, 0.8, 17, 1.0, 18, 1.15],
          'icon-allow-overlap': false,
          'icon-padding': 1,
          'icon-pitch-alignment': 'viewport'
        },
        paint: {
          'icon-opacity': 0.98,
          'text-color': '#f59e0b'
        }
      },
      {
        id: 'Infrastruktura drogowa/Sygnalizacja drogowa',
        source: 'osm-infrastructure-source',
        'source-layer': 'osm-infrastructure',
        filter: ['==', 'category', 'traffic_signals'],
        type: 'circle',
        minzoom: 11,
        paint: {
          'circle-color': '#22c55e',
          'circle-radius': ['interpolate', ['linear'], ['zoom'], 11, 3.5, 13, 5.0, 16, 6.5],
          'circle-stroke-width': 1.5,
          'circle-stroke-color': '#ffffff',
          'circle-opacity': 0.95
        }
      },
      {
        id: 'Infrastruktura drogowa/Fotoradary',
        source: 'osm-infrastructure-source',
        'source-layer': 'osm-infrastructure',
        filter: ['==', 'category', 'speed_camera'],
        type: 'circle',
        minzoom: 5,
        paint: {
          'circle-color': '#ef4444',
          'circle-radius': ['interpolate', ['linear'], ['zoom'], 5, 3.5, 10, 5.0, 14, 7.5, 17, 9.0],
          'circle-stroke-width': 2.0,
          'circle-stroke-color': '#ffffff',
          'circle-opacity': 1.0
        }
      },
      {
        id: 'Infrastruktura drogowa/Kamery RedLight',
        source: 'osm-infrastructure-source',
        'source-layer': 'osm-infrastructure',
        filter: ['==', 'category', 'red_light'],
        type: 'circle',
        minzoom: 5,
        paint: {
          'circle-color': '#f59e0b',
          'circle-radius': ['interpolate', ['linear'], ['zoom'], 5, 3.5, 10, 5.0, 14, 7.5, 17, 9.0],
          'circle-stroke-width': 2.0,
          'circle-stroke-color': '#ffffff',
          'circle-opacity': 1.0
        }
      },
      {
        id: 'Teren i Woda/Nazwy akwenów',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'water_name',
        type: 'symbol',
        layout: {
          visibility: 'none',
          'text-field': POLISH_NAME,
          'text-size': 11,
          'text-font': ['Overpass Regular']
        },
        paint: { 'text-color': '#7dd3fc', 'text-halo-color': '#090d16', 'text-halo-width': 2.2 }
      },
      {
        id: 'Lotnictwo i Góry/Lotniska (etykiety)',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'aerodrome_label',
        type: 'symbol',
        layout: {
          visibility: 'none',
          'text-field': ['get', 'name'],
          'text-size': 11,
          'text-font': ['Overpass SemiBold']
        },
        paint: { 'text-color': '#e0f2fe', 'text-halo-color': '#090d16', 'text-halo-width': 2.2 }
      },
      {
        id: 'Lotnictwo i Góry/Szczyty górskie',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'mountain_peak',
        type: 'symbol',
        layout: {
          visibility: 'none',
          'text-field': ['get', 'name'],
          'text-size': 10.5,
          'text-font': ['Overpass Regular']
        },
        paint: { 'text-color': '#fde68a', 'text-halo-color': '#090d16', 'text-halo-width': 2.2 }
      },
      {
        id: 'Granice i Etykiety/Numery budynków',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'housenumber',
        type: 'symbol',
        minzoom: 15,
        layout: {
          visibility: 'none',
          'text-field': ['get', 'housenumber'],
          'text-size': 10,
          'text-font': ['Overpass Regular']
        },
        paint: { 'text-color': '#cbd5e1', 'text-halo-color': '#090d16', 'text-halo-width': 2.2 }
      },
      {
        id: 'Granice i Etykiety/Granice administracyjne',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'boundary',
        type: 'line',
        paint: { 'line-color': '#ec4899', 'line-width': 1.5, 'line-dasharray': [4, 2], 'line-opacity': 0.6 }
      },
      {
        id: 'Granice i Etykiety/Nazwy ulic',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'transportation_name',
        type: 'symbol',
        layout: {
          'symbol-placement': 'line',
          'symbol-spacing': 320,
          'text-max-angle': 30,
          'text-field': ['get', 'name'],
          'text-size': ['interpolate', ['linear'], ['zoom'], 11, 11.5, 13, 13, 15, 14.5, 18, 16.5],
          'text-letter-spacing': 0.02,
          'text-font': ['Overpass SemiBold']
        },
        paint: { 'text-color': '#f8fafc', 'text-halo-color': '#090d16', 'text-halo-width': 2.2, 'text-halo-blur': 0.4 }
      },
      {
        id: 'Granice i Etykiety/Miejscowości',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'place',
        filter: ['in', 'class', 'town', 'village', 'hamlet', 'suburb'],
        type: 'symbol',
        layout: {
          'text-field': POLISH_NAME,
          'text-size': ['interpolate', ['linear'], ['zoom'], 9, ['match', ['get', 'class'], 'town', 13.5, 'suburb', 12.5, 12], 12, ['match', ['get', 'class'], 'town', 16.5, 'suburb', 15, 14], 16, ['match', ['get', 'class'], 'town', 19, 'suburb', 16.5, 15.5]],
          'text-letter-spacing': 0.02,
          'text-max-width': 9,
          'text-font': ['Overpass SemiBold']
        },
        paint: { 'text-color': '#f1f5f9', 'text-halo-color': '#020617', 'text-halo-width': 2.3, 'text-halo-blur': 0.45 }
      },
      {
        id: 'Granice i Etykiety/Miasta',
        source: BASEMAP_SOURCE_ID,
        'source-layer': 'place',
        filter: ['==', 'class', 'city'],
        type: 'symbol',
        layout: {
          'text-field': POLISH_NAME,
          'text-size': ['interpolate', ['linear'], ['zoom'], 6, 14, 10, 18.5, 13, 22.5],
          'text-letter-spacing': 0.04,
          'text-padding': 4,
          'text-font': ['Overpass Bold']
        },
        paint: { 'text-color': '#ffffff', 'text-halo-color': '#020617', 'text-halo-width': 2.6, 'text-halo-blur': 0.5 }
      }
    ]
  };
}

const SVG_SPEED_BUMP = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100" width="64" height="64">
  <path d="M 14 64 L 30 64 C 38 64, 41 46, 50 46 C 59 46, 62 64, 70 64 L 86 64 A 6 6 0 0 1 86 76 L 14 76 A 6 6 0 0 1 14 64 Z" fill="#F97316" stroke="#ffffff" stroke-width="10" stroke-linejoin="round" paint-order="stroke fill" />
</svg>`;

const ICON_DEFS = {
  'icon-infra-speed-bump': { svg: SVG_SPEED_BUMP, w: 28, h: 28 }
};

function loadSvgIcon(map, iconId, svgMarkup, width, height) {
  if (!map || !map.style) return;
  if (map.hasImage && map.hasImage(iconId)) return;
  if (!map._infraIconsLoading) map._infraIconsLoading = new Set();
  if (map._infraIconsLoading.has(iconId)) return;
  map._infraIconsLoading.add(iconId);

  const ratio = Math.max(4, Math.ceil((window.devicePixelRatio || 1) * 2));
  const img = new Image();
  img.crossOrigin = 'anonymous';
  img.onload = () => {
    map._infraIconsLoading.delete(iconId);
    try {
      if (!map.style || (map.hasImage && map.hasImage(iconId))) return;
      const pad = Math.round(2 * ratio);
      const cw = Math.round(width * ratio) + pad * 2;
      const ch = Math.round(height * ratio) + pad * 2;
      const canvas = document.createElement('canvas');
      canvas.width = cw;
      canvas.height = ch;
      const ctx = canvas.getContext('2d');
      ctx.clearRect(0, 0, cw, ch);
      ctx.imageSmoothingEnabled = true;
      ctx.imageSmoothingQuality = 'high';
      ctx.shadowColor = 'rgba(0, 0, 0, 0.55)';
      ctx.shadowBlur = 1.6 * ratio;
      ctx.shadowOffsetY = 0.6 * ratio;
      const sw = width * ratio;
      const sh = height * ratio;
      ctx.drawImage(img, (cw - sw) / 2, (ch - sh) / 2, sw, sh);
      const imgData = ctx.getImageData(0, 0, cw, ch);
      map.addImage(iconId, imgData, { pixelRatio: ratio });
      if (typeof map.triggerRepaint === 'function') map.triggerRepaint();
    } catch (err) {
      console.warn('Nie udało się zarejestrować ikony:', iconId, err);
    }
  };
  img.onerror = () => {
    map._infraIconsLoading.delete(iconId);
  };
  img.src = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svgMarkup)}`;
}

export function registerInfrastructureMapIcons(map) {
  if (!map || map._infraIconsRegistered) return;
  map._infraIconsRegistered = true;

  const registerOne = (id) => {
    const def = ICON_DEFS[id];
    if (def) loadSvgIcon(map, id, def.svg, def.w, def.h);
  };
  const registerAll = () => {
    Object.keys(ICON_DEFS).forEach(registerOne);
  };

  registerAll();
  map.on('load', registerAll);
  map.on('styledata', registerAll);
  map.on('styleimagemissing', (e) => {
    if (e && ICON_DEFS[e.id]) registerOne(e.id);
  });
}
