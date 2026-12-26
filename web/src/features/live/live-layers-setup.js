import { applySavedStyleToLayer } from '../../map/layer-config.js';
import { ensureLiveIcons } from './live-icons.js';

export const LIVE_LAYERS = {
  aircraft:  { sourceId: 'live-aircraft-src',  layerId: 'live-aircraft-layer',  label: 'Samoloty',     refreshMs: 15000 },
  airports:  { sourceId: 'live-airports-src',  layerId: 'live-airports-layer',  label: 'Lotniska',     refreshMs: 0 },
  ships:     { sourceId: 'live-ships-src',     layerId: 'live-ships-layer',     label: 'Statki',       refreshMs: 30000 },
  ports:     { sourceId: 'live-ports-src',     layerId: 'live-ports-layer',     label: 'Porty',        refreshMs: 0 },
  rail:      { sourceId: 'live-rail-src',      layerId: 'live-rail-layer',      label: 'Kolej PKP',          refreshMs: 15000 },
  transit:   { sourceId: 'live-transit-src',   layerId: 'live-transit-layer',   label: 'Komunikacja GPS',    refreshMs: 15000 },
  virtual:   { sourceId: 'live-virtual-src',   layerId: 'live-virtual-layer',   label: 'Wirtualne autobusy', refreshMs: 15000 },
  stops:     { sourceId: 'live-stops-src',     layerId: 'live-stops-layer',     label: 'Przystanki',         refreshMs: 0 },
  cameras:   { sourceId: 'live-cameras-src',   layerId: 'live-cameras-layer',   label: 'Kamery',       refreshMs: 180000 },
  incidents: { sourceId: 'live-incidents-src', layerId: 'live-incidents-layer', label: 'Utrudnienia',  refreshMs: 180000 },
  weather:   { sourceId: 'live-weather-src',   layerId: 'live-weather-layer',   label: 'Pogoda IMGW',  refreshMs: 300000 },
  aqi:       { sourceId: 'live-aqi-src',       layerId: 'live-aqi-layer',       label: 'GIOŚ AQI',     refreshMs: 600000 },
  sor:       { sourceId: 'live-sor-src',       layerId: 'live-sor-layer',       label: 'Kolejki SOR',  refreshMs: 300000 },
  hydro:     { sourceId: 'live-hydro-src',     layerId: 'live-hydro-layer',     label: 'Stany rzek',   refreshMs: 600000 },
  lightning: { sourceId: 'live-lightning-src', layerId: 'live-lightning-layer', label: 'Burze',        refreshMs: 60000 },
  wind:      { sourceId: 'live-wind-src',      layerId: 'live-wind-layer',      label: 'Wiatr',        refreshMs: 0 },
  satellites: { sourceId: 'live-satellites-src', layerId: 'live-satellites-layer', label: 'Satelity', refreshMs: 0 },
  radar:     { sourceId: 'live-radar-src',     layerId: 'live-radar-layer',     label: 'Radar opadów', refreshMs: 300000 }
};

export const OVERLAY_IDS = {
  flightFlownSrc:   'live-flight-flown-src',
  flightPlannedSrc: 'live-flight-planned-src',
  flightPtsSrc:     'live-flight-pts-src',
  shipTrailSrc:     'live-ship-track-src',
  shipDestSrc:      'live-ship-dest-src',
  transitTripSrc:   'live-transit-trip-src',
  transitStopsSrc:  'live-transit-trip-stops-src',
  transitFocusSrc:  'live-transit-focus-src'
};

export function emptyFC() {
  return { type: 'FeatureCollection', features: [] };
}

export function setGeoJSON(map, sourceId, data) {
  const src = map.getSource(sourceId);
  if (src && typeof src.setData === 'function') src.setData(data || emptyFC());
}

export function removeLayerAndSource(map, layerId, sourceId) {
  try { if (map.getLayer(layerId)) map.removeLayer(layerId); } catch {}
  try { if (map.getSource(sourceId)) map.removeSource(sourceId); } catch {}
}

export function getShipTypeFilterExpr(kind) {
  const ranges = { cargo: [70, 79], tanker: [80, 89], passenger: [60, 69] };
  if (ranges[kind]) {
    const [lo, hi] = ranges[kind];
    return ['all', ['>=', ['coalesce', ['to-number', ['get', 'type']], 0], lo], ['<=', ['coalesce', ['to-number', ['get', 'type']], 0], hi]];
  }
  if (kind === 'fishing') return ['==', ['coalesce', ['to-number', ['get', 'type']], 0], 30];
  return null;
}

export function ensureTrailOverlays(map, isMapStyleReady) {
  if (!isMapStyleReady()) return;
  ensureLiveIcons(map);

  if (!map.getSource(OVERLAY_IDS.flightFlownSrc)) {
    map.addSource(OVERLAY_IDS.flightFlownSrc, { type: 'geojson', data: emptyFC() });
    map.addLayer({ id: 'live-flight-flown-casing', type: 'line', source: OVERLAY_IDS.flightFlownSrc, layout: { 'line-join': 'round', 'line-cap': 'round' }, paint: { 'line-color': '#090d16', 'line-width': 5.5, 'line-opacity': 0.75 } });
    map.addLayer({ id: 'live-flight-flown-line', type: 'line', source: OVERLAY_IDS.flightFlownSrc, layout: { 'line-join': 'round', 'line-cap': 'round' }, paint: { 'line-color': '#f59e0b', 'line-width': 3.2, 'line-opacity': 0.96 } });
  }
  if (!map.getSource(OVERLAY_IDS.flightPlannedSrc)) {
    map.addSource(OVERLAY_IDS.flightPlannedSrc, { type: 'geojson', data: emptyFC() });
    map.addLayer({ id: 'live-flight-planned-line', type: 'line', source: OVERLAY_IDS.flightPlannedSrc, layout: { 'line-join': 'round', 'line-cap': 'round' }, paint: { 'line-color': '#38bdf8', 'line-width': 2.5, 'line-dasharray': [3, 2], 'line-opacity': 0.9 } });
  }
  if (!map.getSource(OVERLAY_IDS.flightPtsSrc)) {
    map.addSource(OVERLAY_IDS.flightPtsSrc, { type: 'geojson', data: emptyFC() });
    map.addLayer({ id: 'live-flight-pts-layer', type: 'circle', source: OVERLAY_IDS.flightPtsSrc, paint: { 'circle-radius': 6, 'circle-color': ['case', ['==', ['get', 'role'], 'origin'], '#10b981', '#38bdf8'], 'circle-stroke-color': '#ffffff', 'circle-stroke-width': 2 } });
    map.addLayer({ id: 'live-flight-pts-label', type: 'symbol', source: OVERLAY_IDS.flightPtsSrc, layout: { 'text-field': ['get', 'code'], 'text-font': ['Overpass Regular'], 'text-size': 11, 'text-offset': [0, -1.2], 'text-allow-overlap': true }, paint: { 'text-color': '#ffffff', 'text-halo-color': '#090d16', 'text-halo-width': 2 } });
  }
  if (!map.getSource(OVERLAY_IDS.shipTrailSrc)) {
    map.addSource(OVERLAY_IDS.shipTrailSrc, { type: 'geojson', data: emptyFC() });
    map.addLayer({ id: 'live-ship-track-casing', type: 'line', source: OVERLAY_IDS.shipTrailSrc, layout: { 'line-join': 'round', 'line-cap': 'round' }, paint: { 'line-color': '#022c22', 'line-width': 5.5, 'line-opacity': 0.8 } });
    map.addLayer({ id: 'live-ship-track-line', type: 'line', source: OVERLAY_IDS.shipTrailSrc, layout: { 'line-join': 'round', 'line-cap': 'round' }, paint: { 'line-color': '#34d399', 'line-width': 3, 'line-opacity': 0.96 } });
  }
  if (!map.getSource(OVERLAY_IDS.shipDestSrc)) {
    map.addSource(OVERLAY_IDS.shipDestSrc, { type: 'geojson', data: emptyFC() });
    map.addLayer({ id: 'live-ship-dest-line', type: 'line', source: OVERLAY_IDS.shipDestSrc, layout: { 'line-join': 'round', 'line-cap': 'round' }, paint: { 'line-color': '#2dd4bf', 'line-width': 2.2, 'line-dasharray': [2.5, 2], 'line-opacity': 0.85 } });
  }
  if (!map.getSource(OVERLAY_IDS.transitTripSrc)) {
    map.addSource(OVERLAY_IDS.transitTripSrc, { type: 'geojson', data: emptyFC() });
    map.addLayer({ id: 'live-transit-trip-casing', type: 'line', source: OVERLAY_IDS.transitTripSrc, layout: { 'line-join': 'round', 'line-cap': 'round' }, paint: { 'line-color': '#090d16', 'line-width': 6, 'line-opacity': 0.8 } });
    map.addLayer({ id: 'live-transit-trip-line', type: 'line', source: OVERLAY_IDS.transitTripSrc, layout: { 'line-join': 'round', 'line-cap': 'round' }, paint: { 'line-color': '#f59e0b', 'line-width': 3.5, 'line-opacity': 0.96 } });
  }
  if (!map.getSource(OVERLAY_IDS.transitStopsSrc)) {
    map.addSource(OVERLAY_IDS.transitStopsSrc, { type: 'geojson', data: emptyFC() });
    map.addLayer({ id: 'live-transit-trip-stops', type: 'circle', source: OVERLAY_IDS.transitStopsSrc, paint: { 'circle-radius': 4.5, 'circle-color': '#fef3c7', 'circle-stroke-color': '#d97706', 'circle-stroke-width': 2 } });
  }
  if (!map.getSource(OVERLAY_IDS.transitFocusSrc)) {
    map.addSource(OVERLAY_IDS.transitFocusSrc, { type: 'geojson', data: emptyFC() });
    map.addLayer({ id: 'live-transit-focus-halo', type: 'circle', source: OVERLAY_IDS.transitFocusSrc, paint: { 'circle-radius': 18, 'circle-color': ['case', ['==', ['get', 'data_source'], 'gps'], '#10b981', '#f59e0b'], 'circle-opacity': 0.24, 'circle-stroke-width': 2.5, 'circle-stroke-color': ['case', ['==', ['get', 'data_source'], 'gps'], '#34d399', '#fbbf24'] } });
    map.addLayer({
      id: 'live-transit-focus-icon',
      type: 'symbol',
      source: OVERLAY_IDS.transitFocusSrc,
      layout: { 'icon-image': ['case', ['==', ['get', 'data_source'], 'gps'], 'icon-live-transit-gps', 'icon-live-transit-sched'], 'icon-size': 1.0, 'icon-rotate': ['coalesce', ['get', 'heading'], 0], 'icon-rotation-alignment': 'map', 'icon-allow-overlap': true, 'icon-ignore-placement': true, 'text-field': ['get', 'focus_label'], 'text-font': ['Overpass Regular'], 'text-size': 11, 'text-offset': [0, 1.55], 'text-allow-overlap': true },
      paint: { 'text-color': '#ffffff', 'text-halo-color': '#090d16', 'text-halo-width': 2 }
    });
  }
}

export function ensurePointLayer(map, key, { isMapStyleReady, absoluteApiUrl, shipTypeFilter }) {
  const cfg = LIVE_LAYERS[key];
  if (!cfg || !isMapStyleReady()) return false;
  ensureLiveIcons(map);

  if (key === 'ships') {
    if (!map.getSource(cfg.sourceId)) {
      map.addSource(cfg.sourceId, { type: 'vector', tiles: [absoluteApiUrl('/api/live/ships/tiles/{z}/{x}/{y}.pbf')], minzoom: 0, maxzoom: 14 });
    }
    if (!map.getLayer(cfg.layerId)) {
      const def = {
        id: cfg.layerId, type: 'symbol', source: cfg.sourceId, 'source-layer': 'vessels',
        layout: {
          'icon-image': 'icon-live-ship', 'icon-size': ['interpolate', ['linear'], ['zoom'], 2, 0.34, 6, 0.55, 10, 0.78, 14, 0.95],
          'icon-rotate': ['case', ['all', ['has', 'heading'], ['<=', ['coalesce', ['to-number', ['get', 'heading']], 511], 360]], ['to-number', ['get', 'heading']], ['coalesce', ['to-number', ['get', 'cog']], 0]],
          'icon-rotation-alignment': 'map', 'icon-allow-overlap': true, 'icon-ignore-placement': true
        }
      };
      const expr = getShipTypeFilterExpr(shipTypeFilter);
      if (expr) def.filter = expr;
      map.addLayer(def);
    }
    return true;
  }

  if (!map.getSource(cfg.sourceId)) map.addSource(cfg.sourceId, { type: 'geojson', data: emptyFC() });
  if (map.getLayer(cfg.layerId)) return true;

  const layerSpecs = {
    aircraft: { type: 'symbol', layout: { 'icon-image': 'icon-live-aircraft', 'icon-size': ['interpolate', ['linear'], ['zoom'], 3, 0.5, 8, 0.85, 13, 1.05], 'icon-rotate': ['coalesce', ['get', 'heading'], 0], 'icon-rotation-alignment': 'map', 'icon-allow-overlap': true, 'icon-ignore-placement': true } },
    airports: { type: 'symbol', layout: { 'icon-image': ['case', ['<=', ['coalesce', ['get', 'priority'], 2], 1], 'icon-live-airport-large', 'icon-live-airport-small'], 'icon-size': ['interpolate', ['linear'], ['zoom'], 4, 0.55, 9, 0.82, 13, 1.0], 'icon-allow-overlap': true, 'text-field': ['get', 'label'], 'text-font': ['Overpass Regular'], 'text-size': 10, 'text-offset': [0, 1.35], 'text-optional': true }, paint: { 'text-color': '#bae6fd', 'text-halo-color': '#090d16', 'text-halo-width': 1.8 } },
    ports: { type: 'symbol', layout: { 'icon-image': 'icon-live-port', 'icon-size': ['interpolate', ['linear'], ['zoom'], 4, 0.55, 9, 0.8, 13, 0.98], 'icon-allow-overlap': true, 'text-field': ['get', 'name'], 'text-font': ['Overpass Regular'], 'text-size': 10, 'text-offset': [0, 1.35], 'text-optional': true }, paint: { 'text-color': '#a7f3d0', 'text-halo-color': '#090d16', 'text-halo-width': 1.8 } },
    rail: { type: 'symbol', layout: { 'icon-image': 'icon-live-train', 'icon-size': ['interpolate', ['linear'], ['zoom'], 5, 0.55, 9, 0.8, 13, 0.98], 'icon-allow-overlap': true, 'icon-ignore-placement': true, 'text-field': ['get', 'route'], 'text-font': ['Overpass Regular'], 'text-size': 9.5, 'text-offset': [0, 1.4], 'text-optional': true }, paint: { 'text-color': '#7dd3fc', 'text-halo-color': '#090d16', 'text-halo-width': 1.8 } },
    transit: { type: 'symbol', layout: { 'icon-image': 'icon-live-transit-gps', 'icon-size': ['interpolate', ['linear'], ['zoom'], 8, 0.45, 11, 0.68, 13, 0.85, 16, 1.0], 'icon-rotate': ['coalesce', ['get', 'heading'], 0], 'icon-rotation-alignment': 'map', 'icon-allow-overlap': true, 'icon-ignore-placement': true, 'symbol-sort-key': 2, 'text-field': ['get', 'route'], 'text-font': ['Overpass Regular'], 'text-size': 10, 'text-offset': [0, 1.3], 'text-optional': true }, paint: { 'text-color': '#6ee7b7', 'text-halo-color': '#052e16', 'text-halo-width': 2 } },
    virtual: { type: 'symbol', layout: { 'icon-image': 'icon-live-transit-sched', 'icon-size': ['interpolate', ['linear'], ['zoom'], 8, 0.45, 11, 0.68, 13, 0.85, 16, 1.0], 'icon-rotate': ['coalesce', ['get', 'heading'], 0], 'icon-rotation-alignment': 'map', 'icon-allow-overlap': true, 'icon-ignore-placement': true, 'symbol-sort-key': 1, 'text-field': ['concat', '⏱ ', ['coalesce', ['get', 'route'], '']], 'text-font': ['Overpass Regular'], 'text-size': 9.5, 'text-offset': [0, 1.35], 'text-optional': true }, paint: { 'icon-opacity': 0.85, 'text-color': '#fde68a', 'text-halo-color': '#451a03', 'text-halo-width': 2 } },
    stops: { type: 'circle', paint: { 'circle-radius': ['interpolate', ['linear'], ['zoom'], 7, ['case', ['==', ['get', 'is_rail'], true], 5.5, 2.5], 12, ['case', ['==', ['get', 'is_rail'], true], 7.0, 4.2], 16, ['case', ['==', ['get', 'is_rail'], true], 8.5, 6.2]], 'circle-color': ['case', ['==', ['get', 'is_rail'], true], '#2563eb', '#f59e0b'], 'circle-stroke-color': '#ffffff', 'circle-stroke-width': ['case', ['==', ['get', 'is_rail'], true], 2, 1.4], 'circle-opacity': 0.96 } },
    cameras: { type: 'symbol', layout: { 'icon-image': 'icon-live-camera', 'icon-size': ['interpolate', ['linear'], ['zoom'], 5, 0.65, 10, 0.85, 14, 1.0], 'icon-allow-overlap': false, 'icon-padding': 2 } },
    incidents: { type: 'symbol', layout: { 'icon-image': 'icon-live-incident', 'icon-size': ['interpolate', ['linear'], ['zoom'], 5, 0.65, 10, 0.85, 14, 1.0], 'icon-allow-overlap': true } },
    weather: { type: 'symbol', layout: { 'icon-image': ['case', ['>', ['coalesce', ['get', 'warning_level'], 0], 0], 'icon-live-weather-warn', 'icon-live-weather'], 'icon-size': ['interpolate', ['linear'], ['zoom'], 5, 0.72, 9, 0.92, 12, 1.05], 'icon-allow-overlap': true, 'text-field': ['get', 'temp_label'], 'text-font': ['Overpass Regular'], 'text-size': 11, 'text-offset': [0, 1.45], 'text-allow-overlap': false }, paint: { 'text-color': '#f8fafc', 'text-halo-color': '#090d16', 'text-halo-width': 2 } },
    aqi: { type: 'circle', paint: { 'circle-radius': ['interpolate', ['linear'], ['zoom'], 5, 5, 9, 7.5, 13, 10], 'circle-color': ['coalesce', ['get', 'index_color'], '#64748b'], 'circle-stroke-color': '#090d16', 'circle-stroke-width': 2, 'circle-opacity': 0.94 } },
    hydro: { type: 'circle', layout: { 'circle-sort-key': ['match', ['get', 'status'], 'alarm', 3, 'warning', 2, 'normal', 1, 0] }, paint: { 'circle-radius': ['interpolate', ['linear'], ['zoom'], 5, ['match', ['get', 'status'], ['alarm', 'warning'], 6.5, 3], 9, ['match', ['get', 'status'], ['alarm', 'warning'], 9.5, 6], 13, ['match', ['get', 'status'], ['alarm', 'warning'], 12, 9]], 'circle-color': ['match', ['get', 'status'], 'alarm', '#ef4444', 'warning', '#f59e0b', 'normal', '#38bdf8', 'unrated', '#a5b4fc', '#64748b'], 'circle-stroke-color': '#090d16', 'circle-stroke-width': 1.5, 'circle-opacity': 0.94 } },
    satellites: { type: 'symbol', layout: { 'icon-image': 'icon-live-satellite', 'icon-size': ['interpolate', ['linear'], ['zoom'], 1, ['case', ['get', 'station'], 0.75, 0.42], 6, ['case', ['get', 'station'], 1, 0.65]], 'icon-allow-overlap': true, 'icon-ignore-placement': true, 'symbol-sort-key': ['case', ['get', 'station'], 1, 0], 'text-field': ['case', ['get', 'station'], ['get', 'name'], ''], 'text-font': ['Overpass Regular'], 'text-size': 12, 'text-offset': [0, 1.5], 'text-allow-overlap': true }, paint: { 'text-color': '#f3e8ff', 'text-halo-color': '#090d16', 'text-halo-width': 2 } },
    sor: { type: 'circle', paint: { 'circle-radius': ['interpolate', ['linear'], ['zoom'], 5, 5.5, 9, 8, 13, 11], 'circle-color': ['coalesce', ['get', 'wait_color'], '#64748b'], 'circle-stroke-color': '#ffffff', 'circle-stroke-width': 2, 'circle-opacity': 0.95 } }
  };

  const spec = layerSpecs[key];
  if (spec) {
    map.addLayer({ id: cfg.layerId, source: cfg.sourceId, ...spec });
    applySavedStyleToLayer(map, cfg.layerId);
  }
  return true;
}
