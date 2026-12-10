import maplibregl from 'maplibre-gl';
import { absoluteApiUrl, apiUrl } from '../../core/api.js';
import { events, EVENTS } from '../../core/events.js';
import { formatRadarTime } from './live-helpers.js';
import { ensureLiveIcons } from './live-icons.js';
import {
  buildAircraftPopup,
  buildAirQualityPopup,
  buildAirportPopup,
  buildCameraPopup,
  buildIncidentPopup,
  buildPortPopup,
  buildShipPopup,
  buildStopDeparturePopup,
  buildTransitPopup,
  buildWeatherPopup
} from './live-popups.js';

const LIVE_LAYERS = {
  aircraft:  { sourceId: 'live-aircraft-src',  layerId: 'live-aircraft-layer',  label: 'Samoloty',     refreshMs: 15000 },
  airports:  { sourceId: 'live-airports-src',  layerId: 'live-airports-layer',  label: 'Lotniska',     refreshMs: 0 },
  ships:     { sourceId: 'live-ships-src',     layerId: 'live-ships-layer',     label: 'Statki',       refreshMs: 30000 },
  ports:     { sourceId: 'live-ports-src',     layerId: 'live-ports-layer',     label: 'Porty',        refreshMs: 0 },
  rail:      { sourceId: 'live-rail-src',      layerId: 'live-rail-layer',      label: 'Kolej PKP',    refreshMs: 15000 },
  transit:   { sourceId: 'live-transit-src',   layerId: 'live-transit-layer',   label: 'Komunikacja',  refreshMs: 15000 },
  stops:     { sourceId: 'live-stops-src',     layerId: 'live-stops-layer',     label: 'Przystanki',   refreshMs: 0 },
  cameras:   { sourceId: 'live-cameras-src',   layerId: 'live-cameras-layer',   label: 'Kamery',       refreshMs: 180000 },
  incidents: { sourceId: 'live-incidents-src', layerId: 'live-incidents-layer', label: 'Utrudnienia',  refreshMs: 180000 },
  weather:   { sourceId: 'live-weather-src',   layerId: 'live-weather-layer',   label: 'Pogoda IMGW',  refreshMs: 300000 },
  aqi:       { sourceId: 'live-aqi-src',       layerId: 'live-aqi-layer',       label: 'GIOŚ AQI',     refreshMs: 600000 },
  radar:     { sourceId: 'live-radar-src',     layerId: 'live-radar-layer',     label: 'Radar opadów', refreshMs: 300000 }
};

const OVERLAY_IDS = {
  flightFlownSrc:   'live-flight-flown-src',
  flightPlannedSrc: 'live-flight-planned-src',
  flightPtsSrc:     'live-flight-pts-src',
  shipTrailSrc:     'live-ship-track-src',
  shipDestSrc:      'live-ship-dest-src',
  transitTripSrc:   'live-transit-trip-src',
  transitStopsSrc:  'live-transit-trip-stops-src'
};

function emptyFC() {
  return { type: 'FeatureCollection', features: [] };
}

function getShipTypeFilterExpr(kind) {
  switch (kind) {
    case 'cargo':
      return ['all', ['>=', ['coalesce', ['to-number', ['get', 'type']], 0], 70], ['<=', ['coalesce', ['to-number', ['get', 'type']], 0], 79]];
    case 'tanker':
      return ['all', ['>=', ['coalesce', ['to-number', ['get', 'type']], 0], 80], ['<=', ['coalesce', ['to-number', ['get', 'type']], 0], 89]];
    case 'passenger':
      return ['all', ['>=', ['coalesce', ['to-number', ['get', 'type']], 0], 60], ['<=', ['coalesce', ['to-number', ['get', 'type']], 0], 69]];
    case 'fishing':
      return ['==', ['coalesce', ['to-number', ['get', 'type']], 0], 30];
    default:
      return null;
  }
}

export function initLiveManager(map, { isStyleStudioOpen } = {}) {
  if (!map) return;

  const state = {
    aircraft: false,
    airports: false,
    ships: false,
    ports: false,
    rail: false,
    transit: false,
    stops: false,
    cameras: false,
    incidents: false,
    weather: false,
    aqi: false,
    radar: false
  };

  const counts = {};
  Object.keys(state).forEach((k) => { counts[k] = 0; });

  const filters = {
    airportTypes: new Set(['large', 'medium', 'small']),
    shipType: 'all',
    transitMode: 'all',
    transitOperator: 'all',
    transitLine: ''
  };

  const timers = {};
  const aborters = {};
  const loadingRetryTimers = {};
  const telemetryByLayer = {
    rail: { gps: 0, sched: 0 },
    transit: { gps: 0, sched: 0 }
  };
  let moveEndDebounce = null;
  let shipCountDebounce = null;
  let searchDebounce = null;
  let radarTimeLabel = '';
  let radarFrames = [];
  let radarFrameIdx = 0;
  let radarMaxZoom = 7;
  let radarAnimTimer = null;

  let activeShipTrackMmsi = null;
  let activeFlightTrackKey = null;
  let activeTransitTripKey = null;
  let shipDetailAborter = null;

  const popup = new maplibregl.Popup({
    closeButton: true,
    closeOnClick: true,
    maxWidth: '355px',
    offset: 12,
    className: 'nnaper-poi-click-popup'
  });

  events.on(EVENTS.MAP_POPUP_OPENED, (owner) => {
    if (owner !== 'live') popup.remove();
  });

  // Floating status pill
  const statusPill = document.createElement('div');
  statusPill.id = 'live-status-pill';
  statusPill.className = 'live-status-pill hidden';
  statusPill.setAttribute('aria-live', 'polite');
  document.body.appendChild(statusPill);

  // Floating 2h RainViewer Radar Timeline Player
  const radarPlayer = document.createElement('div');
  radarPlayer.id = 'live-radar-player';
  radarPlayer.className = 'live-radar-player hidden';
  radarPlayer.innerHTML = `
    <button type="button" id="btn-radar-prev" class="live-radar-btn" title="Poprzednia klatka (10 min wcześniej)" aria-label="Poprzednia klatka">&#9664;</button>
    <button type="button" id="btn-radar-play" class="live-radar-btn live-radar-play-btn" title="Odtwarzaj / Wstrzymaj animację opadów (2h)" aria-label="Odtwarzaj animację">&#9658;</button>
    <button type="button" id="btn-radar-next" class="live-radar-btn" title="Następna klatka (10 min później)" aria-label="Następna klatka">&#9654;</button>
    <input type="range" id="radar-frame-slider" class="live-radar-slider" min="0" max="0" value="0" aria-label="Oś czasu radaru opadów" />
    <span id="radar-frame-time" class="live-radar-time">--:--</span>
  `;
  document.body.appendChild(radarPlayer);

  const btnRadarPrev = radarPlayer.querySelector('#btn-radar-prev');
  const btnRadarPlay = radarPlayer.querySelector('#btn-radar-play');
  const btnRadarNext = radarPlayer.querySelector('#btn-radar-next');
  const radarSlider = radarPlayer.querySelector('#radar-frame-slider');
  const radarTimeEl = radarPlayer.querySelector('#radar-frame-time');

  // Centrum Live Drawer UI refs
  const panelEl = document.getElementById('live-center-panel');
  const menuEl = document.getElementById('menu');
  const btnOpenFromMenu = document.getElementById('btn-open-live-center');
  const btnOpenFromSearch = document.getElementById('btn-search-open-live');
  const btnClosePanel = document.getElementById('btn-live-center-close');
  const btnDisableAll = document.getElementById('btn-live-disable-all');
  const launcherBadge = document.getElementById('live-center-launcher-badge');
  const panelBadge = document.getElementById('live-center-active-badge');
  const searchInput = document.getElementById('live-center-search');
  const searchResultsEl = document.getElementById('live-center-search-results');

  function openLiveCenter() {
    if (!panelEl) return;
    const rp = document.getElementById('route-planner-panel');
    if (rp && rp.classList.contains('active')) {
      document.getElementById('btn-close-route-planner')?.click();
    }
    panelEl.classList.add('active');
    menuEl?.classList.add('live-center-open');
    document.body.classList.add('live-center-open');
    events.emit(EVENTS.MENU_COLLAPSE_LEFT);
    btnOpenFromSearch?.classList.add('active');
  }

  function closeLiveCenter() {
    if (!panelEl) return;
    panelEl.classList.remove('active');
    menuEl?.classList.remove('live-center-open');
    document.body.classList.remove('live-center-open');
    btnOpenFromSearch?.classList.remove('active');
    searchResultsEl?.classList.remove('open');
  }

  function toggleLiveCenter() {
    if (panelEl?.classList.contains('active')) closeLiveCenter();
    else openLiveCenter();
  }

  btnOpenFromMenu?.addEventListener('click', openLiveCenter);
  btnOpenFromSearch?.addEventListener('click', toggleLiveCenter);
  btnClosePanel?.addEventListener('click', closeLiveCenter);
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && panelEl?.classList.contains('active')) {
      closeLiveCenter();
    }
  });

  function getBBoxParam() {
    const b = map.getBounds();
    return [
      b.getWest().toFixed(4),
      b.getSouth().toFixed(4),
      b.getEast().toFixed(4),
      b.getNorth().toFixed(4)
    ].join(',');
  }

  function updateCountUI(key) {
    const el = document.getElementById(`live-count-${key}`);
    if (el) el.textContent = String(counts[key] || 0);
  }

  function updateStatusPill() {
    const activeKeys = Object.keys(state).filter((k) => state[k]);
    const n = activeKeys.length;

    if (launcherBadge) {
      launcherBadge.textContent = n > 0 ? `LIVE · ${n}` : '0 aktywnych';
      launcherBadge.classList.toggle('has-active', n > 0);
    }
    if (panelBadge) {
      panelBadge.textContent = String(n);
      panelBadge.classList.toggle('has-active', n > 0);
    }

    if (n === 0) {
      statusPill.classList.add('hidden');
      return;
    }

    const parts = [];
    for (const k of activeKeys) {
      if (k === 'radar') {
        parts.push(`Radar: ${radarTimeLabel || 'aktywny'}`);
      } else {
        parts.push(`${LIVE_LAYERS[k].label}: ${counts[k] || 0}`);
      }
    }
    statusPill.textContent = `LIVE · ${parts.join('  |  ')}`;
    statusPill.classList.remove('hidden');
  }

  function setGeoJSON(sourceId, data) {
    const src = map.getSource(sourceId);
    if (src && typeof src.setData === 'function') {
      src.setData(data || emptyFC());
    }
  }

  function removeLayerAndSource(layerId, sourceId) {
    try { if (map.getLayer(layerId)) map.removeLayer(layerId); } catch {}
    try { if (map.getSource(sourceId)) map.removeSource(sourceId); } catch {}
  }

  // ---- Dynamic Route / Trail Overlays (Flight, Ship, Transit Trip) ----
  function ensureTrailOverlays() {
    if (!map.isStyleLoaded()) return;

    // 1. Flight flown path (solid amber) + planned route (dashed sky-blue) + airport endpoints
    if (!map.getSource(OVERLAY_IDS.flightFlownSrc)) {
      map.addSource(OVERLAY_IDS.flightFlownSrc, { type: 'geojson', data: emptyFC() });
      map.addLayer({
        id: 'live-flight-flown-casing',
        type: 'line',
        source: OVERLAY_IDS.flightFlownSrc,
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#090d16', 'line-width': 5.5, 'line-opacity': 0.75 }
      });
      map.addLayer({
        id: 'live-flight-flown-line',
        type: 'line',
        source: OVERLAY_IDS.flightFlownSrc,
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#f59e0b', 'line-width': 3.2, 'line-opacity': 0.96 }
      });
    }
    if (!map.getSource(OVERLAY_IDS.flightPlannedSrc)) {
      map.addSource(OVERLAY_IDS.flightPlannedSrc, { type: 'geojson', data: emptyFC() });
      map.addLayer({
        id: 'live-flight-planned-line',
        type: 'line',
        source: OVERLAY_IDS.flightPlannedSrc,
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#38bdf8', 'line-width': 2.5, 'line-dasharray': [3, 2], 'line-opacity': 0.9 }
      });
    }
    if (!map.getSource(OVERLAY_IDS.flightPtsSrc)) {
      map.addSource(OVERLAY_IDS.flightPtsSrc, { type: 'geojson', data: emptyFC() });
      map.addLayer({
        id: 'live-flight-pts-layer',
        type: 'circle',
        source: OVERLAY_IDS.flightPtsSrc,
        paint: {
          'circle-radius': 6,
          'circle-color': ['case', ['==', ['get', 'role'], 'origin'], '#10b981', '#38bdf8'],
          'circle-stroke-color': '#ffffff',
          'circle-stroke-width': 2
        }
      });
      map.addLayer({
        id: 'live-flight-pts-label',
        type: 'symbol',
        source: OVERLAY_IDS.flightPtsSrc,
        layout: {
          'text-field': ['get', 'code'],
          'text-font': ['Open Sans Bold'],
          'text-size': 11,
          'text-offset': [0, -1.2],
          'text-allow-overlap': true
        },
        paint: { 'text-color': '#ffffff', 'text-halo-color': '#090d16', 'text-halo-width': 2 }
      });
    }

    // 2. Ship 24h AIS trail (emerald) + projected destination port line (dashed teal)
    if (!map.getSource(OVERLAY_IDS.shipTrailSrc)) {
      map.addSource(OVERLAY_IDS.shipTrailSrc, { type: 'geojson', data: emptyFC() });
      map.addLayer({
        id: 'live-ship-track-casing',
        type: 'line',
        source: OVERLAY_IDS.shipTrailSrc,
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#022c22', 'line-width': 5.5, 'line-opacity': 0.8 }
      });
      map.addLayer({
        id: 'live-ship-track-line',
        type: 'line',
        source: OVERLAY_IDS.shipTrailSrc,
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#34d399', 'line-width': 3, 'line-opacity': 0.96 }
      });
    }
    if (!map.getSource(OVERLAY_IDS.shipDestSrc)) {
      map.addSource(OVERLAY_IDS.shipDestSrc, { type: 'geojson', data: emptyFC() });
      map.addLayer({
        id: 'live-ship-dest-line',
        type: 'line',
        source: OVERLAY_IDS.shipDestSrc,
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#2dd4bf', 'line-width': 2.2, 'line-dasharray': [2.5, 2], 'line-opacity': 0.85 }
      });
    }

    // 3. Transit / PKP trip route + stops
    if (!map.getSource(OVERLAY_IDS.transitTripSrc)) {
      map.addSource(OVERLAY_IDS.transitTripSrc, { type: 'geojson', data: emptyFC() });
      map.addLayer({
        id: 'live-transit-trip-casing',
        type: 'line',
        source: OVERLAY_IDS.transitTripSrc,
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#090d16', 'line-width': 6, 'line-opacity': 0.8 }
      });
      map.addLayer({
        id: 'live-transit-trip-line',
        type: 'line',
        source: OVERLAY_IDS.transitTripSrc,
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: { 'line-color': '#f59e0b', 'line-width': 3.5, 'line-opacity': 0.96 }
      });
    }
    if (!map.getSource(OVERLAY_IDS.transitStopsSrc)) {
      map.addSource(OVERLAY_IDS.transitStopsSrc, { type: 'geojson', data: emptyFC() });
      map.addLayer({
        id: 'live-transit-trip-stops',
        type: 'circle',
        source: OVERLAY_IDS.transitStopsSrc,
        paint: {
          'circle-radius': 4.5,
          'circle-color': '#fef3c7',
          'circle-stroke-color': '#d97706',
          'circle-stroke-width': 2
        }
      });
    }
  }

  function clearFlightTrack() {
    activeFlightTrackKey = null;
    setGeoJSON(OVERLAY_IDS.flightFlownSrc, emptyFC());
    setGeoJSON(OVERLAY_IDS.flightPlannedSrc, emptyFC());
    setGeoJSON(OVERLAY_IDS.flightPtsSrc, emptyFC());
  }

  function showFlightTrack(key, detail) {
    ensureTrailOverlays();
    const flown = Array.isArray(detail?.flown_track) && detail.flown_track.length >= 2
      ? detail.flown_track
      : (Array.isArray(detail?.origin_arc) && detail.origin_arc.length >= 2 ? detail.origin_arc : null);
    const planned = Array.isArray(detail?.planned_arc) && detail.planned_arc.length >= 2
      ? detail.planned_arc
      : null;

    if (!flown && !planned) return false;
    activeFlightTrackKey = key;

    setGeoJSON(OVERLAY_IDS.flightFlownSrc, flown ? {
      type: 'FeatureCollection',
      features: [{ type: 'Feature', geometry: { type: 'LineString', coordinates: flown }, properties: {} }]
    } : emptyFC());

    setGeoJSON(OVERLAY_IDS.flightPlannedSrc, planned ? {
      type: 'FeatureCollection',
      features: [{ type: 'Feature', geometry: { type: 'LineString', coordinates: planned }, properties: {} }]
    } : emptyFC());

    const ptFeatures = [];
    if (detail?.route?.origin) {
      const o = detail.route.origin;
      ptFeatures.push({
        type: 'Feature',
        geometry: { type: 'Point', coordinates: [o.lon, o.lat] },
        properties: { role: 'origin', code: o.iata || o.icao || 'START' }
      });
    }
    if (detail?.route?.destination) {
      const d = detail.route.destination;
      ptFeatures.push({
        type: 'Feature',
        geometry: { type: 'Point', coordinates: [d.lon, d.lat] },
        properties: { role: 'destination', code: d.iata || d.icao || 'CEL' }
      });
    }
    setGeoJSON(OVERLAY_IDS.flightPtsSrc, { type: 'FeatureCollection', features: ptFeatures });
    return true;
  }

  function clearShipTrack() {
    activeShipTrackMmsi = null;
    setGeoJSON(OVERLAY_IDS.shipTrailSrc, emptyFC());
    setGeoJSON(OVERLAY_IDS.shipDestSrc, emptyFC());
  }

  function updateShipDestinationArc(shipData) {
    if (!shipData?.destination_arc || shipData.destination_arc.length < 2) return;
    ensureTrailOverlays();
    setGeoJSON(OVERLAY_IDS.shipDestSrc, {
      type: 'FeatureCollection',
      features: [{ type: 'Feature', geometry: { type: 'LineString', coordinates: shipData.destination_arc }, properties: {} }]
    });
  }

  function showShipTrack(mmsi, trackGeoJSON, shipData) {
    ensureTrailOverlays();
    let hasAny = false;
    if (trackGeoJSON && (trackGeoJSON.geometry || trackGeoJSON.features)) {
      const fc = trackGeoJSON.type === 'FeatureCollection'
        ? trackGeoJSON
        : { type: 'FeatureCollection', features: [trackGeoJSON] };
      setGeoJSON(OVERLAY_IDS.shipTrailSrc, fc);
      hasAny = true;
    } else {
      setGeoJSON(OVERLAY_IDS.shipTrailSrc, emptyFC());
    }
    if (shipData?.destination_arc && shipData.destination_arc.length >= 2) {
      updateShipDestinationArc(shipData);
      hasAny = true;
    } else {
      setGeoJSON(OVERLAY_IDS.shipDestSrc, emptyFC());
    }
    if (hasAny) activeShipTrackMmsi = mmsi;
    return hasAny;
  }

  function clearTransitTrip() {
    activeTransitTripKey = null;
    setGeoJSON(OVERLAY_IDS.transitTripSrc, emptyFC());
    setGeoJSON(OVERLAY_IDS.transitStopsSrc, emptyFC());
  }

  async function showTransitTrip(feedId, tripId) {
    ensureTrailOverlays();
    const qs = new URLSearchParams({ feed: feedId, trip_id: tripId });
    const res = await fetch(apiUrl(`/api/live/transit/trip?${qs.toString()}`), { credentials: 'same-origin' });
    if (!res.ok) return false;
    const data = await res.json();
    if (!Array.isArray(data.coordinates) || data.coordinates.length < 2) return false;

    activeTransitTripKey = `${feedId}:${tripId}`;
    setGeoJSON(OVERLAY_IDS.transitTripSrc, {
      type: 'FeatureCollection',
      features: [{ type: 'Feature', geometry: { type: 'LineString', coordinates: data.coordinates }, properties: {} }]
    });
    const stopFeats = (data.stops || []).map((st) => ({
      type: 'Feature',
      geometry: { type: 'Point', coordinates: [st.lon, st.lat] },
      properties: { name: st.name, time: st.time }
    }));
    setGeoJSON(OVERLAY_IDS.transitStopsSrc, { type: 'FeatureCollection', features: stopFeats });
    return true;
  }

  // ---- Ensure Core MapLibre Layers ----
  function ensurePointLayer(key) {
    const cfg = LIVE_LAYERS[key];
    if (!cfg || !map.isStyleLoaded()) return false;
    ensureLiveIcons(map);

    if (key === 'ships') {
      if (!map.getSource(cfg.sourceId)) {
        map.addSource(cfg.sourceId, {
          type: 'vector',
          tiles: [absoluteApiUrl('/api/live/ships/tiles/{z}/{x}/{y}.pbf')],
          minzoom: 0,
          maxzoom: 14
        });
      }
      if (!map.getLayer(cfg.layerId)) {
        const layerDef = {
          id: cfg.layerId,
          type: 'symbol',
          source: cfg.sourceId,
          'source-layer': 'vessels',
          layout: {
            'icon-image': 'icon-live-ship',
            'icon-size': ['interpolate', ['linear'], ['zoom'], 2, 0.34, 6, 0.55, 10, 0.78, 14, 0.95],
            'icon-rotate': [
              'case',
              ['all', ['has', 'heading'], ['<=', ['coalesce', ['to-number', ['get', 'heading']], 511], 360]],
              ['to-number', ['get', 'heading']],
              ['coalesce', ['to-number', ['get', 'cog']], 0]
            ],
            'icon-rotation-alignment': 'map',
            'icon-allow-overlap': true,
            'icon-ignore-placement': true
          }
        };
        const filterExpr = getShipTypeFilterExpr(filters.shipType);
        if (filterExpr) layerDef.filter = filterExpr;
        map.addLayer(layerDef);
      }
      return true;
    }

    if (!map.getSource(cfg.sourceId)) {
      map.addSource(cfg.sourceId, { type: 'geojson', data: emptyFC() });
    }
    if (map.getLayer(cfg.layerId)) return true;

    if (key === 'aircraft') {
      map.addLayer({
        id: cfg.layerId,
        type: 'symbol',
        source: cfg.sourceId,
        layout: {
          'icon-image': 'icon-live-aircraft',
          'icon-size': ['interpolate', ['linear'], ['zoom'], 3, 0.5, 8, 0.85, 13, 1.05],
          'icon-rotate': ['coalesce', ['get', 'heading'], 0],
          'icon-rotation-alignment': 'map',
          'icon-allow-overlap': true,
          'icon-ignore-placement': true
        }
      });
    } else if (key === 'airports') {
      map.addLayer({
        id: cfg.layerId,
        type: 'symbol',
        source: cfg.sourceId,
        layout: {
          'icon-image': ['case', ['<=', ['coalesce', ['get', 'priority'], 2], 1], 'icon-live-airport-large', 'icon-live-airport-small'],
          'icon-size': ['interpolate', ['linear'], ['zoom'], 4, 0.55, 9, 0.82, 13, 1.0],
          'icon-allow-overlap': true,
          'text-field': ['get', 'label'],
          'text-font': ['Open Sans Bold'],
          'text-size': 10,
          'text-offset': [0, 1.35],
          'text-optional': true
        },
        paint: { 'text-color': '#bae6fd', 'text-halo-color': '#090d16', 'text-halo-width': 1.8 }
      });
    } else if (key === 'ports') {
      map.addLayer({
        id: cfg.layerId,
        type: 'symbol',
        source: cfg.sourceId,
        layout: {
          'icon-image': 'icon-live-port',
          'icon-size': ['interpolate', ['linear'], ['zoom'], 4, 0.55, 9, 0.8, 13, 0.98],
          'icon-allow-overlap': true,
          'text-field': ['get', 'name'],
          'text-font': ['Open Sans Bold'],
          'text-size': 10,
          'text-offset': [0, 1.35],
          'text-optional': true
        },
        paint: { 'text-color': '#a7f3d0', 'text-halo-color': '#090d16', 'text-halo-width': 1.8 }
      });
    } else if (key === 'rail') {
      map.addLayer({
        id: cfg.layerId,
        type: 'symbol',
        source: cfg.sourceId,
        layout: {
          'icon-image': 'icon-live-train',
          'icon-size': ['interpolate', ['linear'], ['zoom'], 5, 0.55, 9, 0.8, 13, 0.98],
          'icon-allow-overlap': true,
          'icon-ignore-placement': true,
          'text-field': ['get', 'route'],
          'text-font': ['Open Sans Bold'],
          'text-size': 9.5,
          'text-offset': [0, 1.4],
          'text-optional': true
        },
        paint: { 'text-color': '#7dd3fc', 'text-halo-color': '#090d16', 'text-halo-width': 1.8 }
      });
    } else if (key === 'transit') {
      map.addLayer({
        id: cfg.layerId,
        type: 'symbol',
        source: cfg.sourceId,
        layout: {
          'icon-image': ['case', ['==', ['get', 'data_source'], 'gps'], 'icon-live-transit-gps', 'icon-live-transit-sched'],
          'icon-size': ['interpolate', ['linear'], ['zoom'], 9, 0.52, 13, 0.8, 16, 1.0],
          'icon-rotate': ['coalesce', ['get', 'heading'], 0],
          'icon-rotation-alignment': 'map',
          'icon-allow-overlap': true,
          'icon-ignore-placement': true,
          'text-field': ['get', 'route'],
          'text-font': ['Open Sans Bold'],
          'text-size': 10,
          'text-offset': [0, 1.3],
          'text-optional': true
        },
        paint: { 'text-color': '#fde68a', 'text-halo-color': '#090d16', 'text-halo-width': 1.8 }
      });
    } else if (key === 'stops') {
      map.addLayer({
        id: cfg.layerId,
        type: 'circle',
        source: cfg.sourceId,
        paint: {
          'circle-radius': [
            'interpolate', ['linear'], ['zoom'],
            7, ['case', ['==', ['get', 'is_rail'], true], 5.5, 2.5],
            12, ['case', ['==', ['get', 'is_rail'], true], 7.0, 4.2],
            16, ['case', ['==', ['get', 'is_rail'], true], 8.5, 6.2]
          ],
          'circle-color': ['case', ['==', ['get', 'is_rail'], true], '#2563eb', '#f59e0b'],
          'circle-stroke-color': '#ffffff',
          'circle-stroke-width': ['case', ['==', ['get', 'is_rail'], true], 2, 1.4],
          'circle-opacity': 0.96
        }
      });
    } else if (key === 'cameras') {
      map.addLayer({
        id: cfg.layerId,
        type: 'symbol',
        source: cfg.sourceId,
        layout: {
          'icon-image': 'icon-live-camera',
          'icon-size': ['interpolate', ['linear'], ['zoom'], 5, 0.65, 10, 0.85, 14, 1.0],
          'icon-allow-overlap': false,
          'icon-padding': 2
        }
      });
    } else if (key === 'incidents') {
      map.addLayer({
        id: cfg.layerId,
        type: 'symbol',
        source: cfg.sourceId,
        layout: {
          'icon-image': 'icon-live-incident',
          'icon-size': ['interpolate', ['linear'], ['zoom'], 5, 0.65, 10, 0.85, 14, 1.0],
          'icon-allow-overlap': true
        }
      });
    } else if (key === 'weather') {
      map.addLayer({
        id: cfg.layerId,
        type: 'symbol',
        source: cfg.sourceId,
        layout: {
          'icon-image': ['case', ['>', ['coalesce', ['get', 'warning_level'], 0], 0], 'icon-live-weather-warn', 'icon-live-weather'],
          'icon-size': ['interpolate', ['linear'], ['zoom'], 5, 0.72, 9, 0.92, 12, 1.05],
          'icon-allow-overlap': true,
          'text-field': ['get', 'temp_label'],
          'text-font': ['Open Sans Bold'],
          'text-size': 11,
          'text-offset': [0, 1.45],
          'text-allow-overlap': false
        },
        paint: { 'text-color': '#f8fafc', 'text-halo-color': '#090d16', 'text-halo-width': 2 }
      });
    } else if (key === 'aqi') {
      map.addLayer({
        id: cfg.layerId,
        type: 'circle',
        source: cfg.sourceId,
        paint: {
          'circle-radius': ['interpolate', ['linear'], ['zoom'], 5, 5, 9, 7.5, 13, 10],
          'circle-color': ['coalesce', ['get', 'index_color'], '#64748b'],
          'circle-stroke-color': '#090d16',
          'circle-stroke-width': 2,
          'circle-opacity': 0.94
        }
      });
    }
    return true;
  }

  function updateRenderedShipCount() {
    if (!state.ships || !map.getLayer(LIVE_LAYERS.ships.layerId)) return;
    try {
      const rendered = map.queryRenderedFeatures({ layers: [LIVE_LAYERS.ships.layerId] });
      const seen = new Set();
      for (const f of rendered) {
        const id = f.properties?.mmsi ?? f.id;
        if (id != null) seen.add(String(id));
      }
      counts.ships = seen.size;
      updateCountUI('ships');
      updateStatusPill();
    } catch {
      // ignore while style mutates
    }
  }

  // ---- RainViewer 2h Radar Player ----
  function stopRadarAnimation() {
    if (radarAnimTimer) {
      clearInterval(radarAnimTimer);
      radarAnimTimer = null;
    }
    if (btnRadarPlay) {
      btnRadarPlay.classList.remove('playing');
      btnRadarPlay.innerHTML = '&#9658;';
    }
  }

  function applyRadarFrame(index) {
    if (!state.radar || radarFrames.length === 0) return;
    const clamped = ((index % radarFrames.length) + radarFrames.length) % radarFrames.length;
    radarFrameIdx = clamped;
    const frame = radarFrames[clamped];
    const tileUrl = frame.tile_url;
    if (!tileUrl) return;

    radarTimeLabel = formatRadarTime(frame.time);
    if (radarSlider) {
      radarSlider.max = String(Math.max(0, radarFrames.length - 1));
      radarSlider.value = String(clamped);
    }
    if (radarTimeEl) radarTimeEl.textContent = radarTimeLabel;

    const cfg = LIVE_LAYERS.radar;
    const existingSrc = map.getSource(cfg.sourceId);
    if (existingSrc && typeof existingSrc.setTiles === 'function') {
      existingSrc.setTiles([tileUrl]);
    } else {
      removeLayerAndSource(cfg.layerId, cfg.sourceId);
      map.addSource(cfg.sourceId, {
        type: 'raster',
        tiles: [tileUrl],
        tileSize: 256,
        minzoom: 0,
        maxzoom: radarMaxZoom
      });
      const beforeLayer = map.getLayer('Drogi/Autostrady i ekspresówki') ? 'Drogi/Autostrady i ekspresówki' : undefined;
      map.addLayer(
        { id: cfg.layerId, type: 'raster', source: cfg.sourceId, paint: { 'raster-opacity': 0.58, 'raster-fade-duration': 0 } },
        beforeLayer
      );
    }
    updateStatusPill();
  }

  function toggleRadarPlay() {
    if (radarAnimTimer) {
      stopRadarAnimation();
      return;
    }
    if (radarFrames.length < 2) return;
    btnRadarPlay?.classList.add('playing');
    if (btnRadarPlay) btnRadarPlay.innerHTML = '&#10074;&#10074;';
    radarAnimTimer = setInterval(() => {
      if (!state.radar || radarFrames.length < 2) {
        stopRadarAnimation();
        return;
      }
      applyRadarFrame(radarFrameIdx + 1);
    }, 850);
  }

  btnRadarPrev?.addEventListener('click', () => { stopRadarAnimation(); applyRadarFrame(radarFrameIdx - 1); });
  btnRadarNext?.addEventListener('click', () => { stopRadarAnimation(); applyRadarFrame(radarFrameIdx + 1); });
  btnRadarPlay?.addEventListener('click', toggleRadarPlay);
  radarSlider?.addEventListener('input', () => { stopRadarAnimation(); applyRadarFrame(Number(radarSlider.value)); });

  // ---- Fetch Layer Data ----
  async function fetchLayer(key) {
    if (!state[key]) return;
    if (aborters[key]) {
      try { aborters[key].abort(); } catch {}
    }
    const controller = new AbortController();
    aborters[key] = controller;

    try {
      if (key === 'ships') {
        ensurePointLayer('ships');
        clearTimeout(shipCountDebounce);
        shipCountDebounce = setTimeout(updateRenderedShipCount, 350);
        return;
      }

      if (key === 'radar') {
        const res = await fetch(apiUrl('/api/live/radar'), { credentials: 'same-origin', signal: controller.signal });
        if (!res.ok) return;
        const data = await res.json();
        if (!state.radar) return;
        radarFrames = Array.isArray(data.frames) && data.frames.length > 0
          ? data.frames
          : (data.tile_url ? [{ time: data.latest_time, tile_url: data.tile_url }] : []);
        radarMaxZoom = Number(data.maxzoom) > 0 ? Number(data.maxzoom) : 7;
        if (radarFrames.length === 0) return;
        radarPlayer.classList.remove('hidden');
        applyRadarFrame(radarFrames.length - 1);
        return;
      }

      const bbox = getBBoxParam();
      let endpoint = '';
      if (key === 'aircraft') {
        endpoint = `/api/live/aircraft?bbox=${bbox}`;
      } else if (key === 'airports') {
        const types = Array.from(filters.airportTypes).join(',');
        endpoint = `/api/live/airports?bbox=${bbox}&types=${encodeURIComponent(types)}`;
      } else if (key === 'ports') {
        endpoint = `/api/live/ports?bbox=${bbox}`;
      } else if (key === 'rail') {
        const qs = new URLSearchParams({ bbox, kind: 'rail', mode: 'all', line: filters.transitLine });
        endpoint = `/api/live/transit?${qs.toString()}`;
      } else if (key === 'transit') {
        const qs = new URLSearchParams({
          bbox,
          kind: 'urban',
          mode: filters.transitMode,
          operator: filters.transitOperator,
          line: filters.transitLine
        });
        endpoint = `/api/live/transit?${qs.toString()}`;
      } else if (key === 'stops') {
        const stopKind = state.rail && !state.transit ? 'rail' : 'all';
        endpoint = `/api/live/transit/stops?bbox=${bbox}&kind=${stopKind}`;
      } else if (key === 'cameras') {
        endpoint = `/api/live/cameras?bbox=${bbox}`;
      } else if (key === 'incidents') {
        endpoint = `/api/live/incidents?bbox=${bbox}`;
      } else if (key === 'weather') {
        endpoint = '/api/live/weather';
      } else if (key === 'aqi') {
        endpoint = '/api/live/air-quality';
      }

      const res = await fetch(apiUrl(endpoint), { credentials: 'same-origin', signal: controller.signal });
      if (!res.ok) return;
      const geojson = await res.json();
      if (!state[key]) return;

      ensurePointLayer(key);
      setGeoJSON(LIVE_LAYERS[key].sourceId, geojson);
      counts[key] = Number(geojson.count ?? geojson.features?.length ?? 0);
      updateCountUI(key);
      updateStatusPill();

      // Update transit GPS vs GTFS telemetry counters & background-loading status
      if (key === 'transit' || key === 'rail') {
        telemetryByLayer[key] = {
          gps: Number(geojson.gps_count || 0),
          sched: Number(geojson.schedule_count || 0)
        };
        updateTransitTelemetryUI();
        const hintEl = document.getElementById('live-transit-loading-hint');
        const loading = Array.isArray(geojson.loading_feeds) ? geojson.loading_feeds : [];
        clearTimeout(loadingRetryTimers[key]);
        loadingRetryTimers[key] = null;
        if (hintEl) {
          if (loading.length > 0) {
            hintEl.style.display = 'block';
            hintEl.textContent = `Pobieranie rozkładów GTFS w tle (${loading.slice(0, 6).join(', ')}${loading.length > 6 ? ` +${loading.length - 6}` : ''}) — odświeży się automatycznie...`;
            loadingRetryTimers[key] = setTimeout(() => {
              if (state[key]) fetchLayer(key);
              if (state.stops) fetchLayer('stops');
            }, 4500);
          } else {
            hintEl.style.display = 'none';
          }
        }
      }
    } catch (err) {
      if (err?.name !== 'AbortError') {
        console.warn(`Live layer (${key}) fetch warning:`, err?.message || err);
      }
    }
  }

  function updateTransitTelemetryUI() {
    const gpsEl = document.getElementById('live-telemetry-gps');
    const schedEl = document.getElementById('live-telemetry-sched');
    const totalGps = (state.transit ? telemetryByLayer.transit.gps : 0) + (state.rail ? telemetryByLayer.rail.gps : 0);
    const totalSched = (state.transit ? telemetryByLayer.transit.sched : 0) + (state.rail ? telemetryByLayer.rail.sched : 0);
    if (gpsEl) gpsEl.textContent = String(totalGps);
    if (schedEl) schedEl.textContent = String(totalSched);
  }

  function syncButton(key) {
    const btn = document.getElementById(`btn-live-${key}`);
    if (!btn) return;
    btn.classList.toggle('active', state[key]);
    btn.setAttribute('aria-pressed', state[key] ? 'true' : 'false');
  }

  function disableLayer(key) {
    state[key] = false;
    syncButton(key);
    clearInterval(timers[key]);
    timers[key] = null;
    clearTimeout(loadingRetryTimers[key]);
    loadingRetryTimers[key] = null;
    if (aborters[key]) {
      try { aborters[key].abort(); } catch {}
      aborters[key] = null;
    }
    counts[key] = 0;
    updateCountUI(key);
    removeLayerAndSource(LIVE_LAYERS[key].layerId, LIVE_LAYERS[key].sourceId);
    if (key === 'radar') {
      stopRadarAnimation();
      radarFrames = [];
      radarPlayer.classList.add('hidden');
      radarTimeLabel = '';
    }
    if (key === 'ships') clearShipTrack();
    if (key === 'aircraft') clearFlightTrack();
    if (key === 'transit' || key === 'rail') {
      clearTransitTrip();
      telemetryByLayer[key] = { gps: 0, sched: 0 };
      updateTransitTelemetryUI();
      if (!state.transit && !state.rail) {
        const hintEl = document.getElementById('live-transit-loading-hint');
        if (hintEl) hintEl.style.display = 'none';
      }
    }
    updateStatusPill();
  }

  function toggleLayer(key, forceState) {
    const next = typeof forceState === 'boolean' ? forceState : !state[key];
    if (!next) {
      disableLayer(key);
      return;
    }
    state[key] = true;
    syncButton(key);
    updateStatusPill();
    fetchLayer(key);
    clearInterval(timers[key]);
    const ms = LIVE_LAYERS[key].refreshMs;
    if (ms > 0) {
      timers[key] = setInterval(() => {
        if (state[key] && !document.hidden) fetchLayer(key);
      }, ms);
    }
  }

  Object.keys(LIVE_LAYERS).forEach((key) => {
    const btn = document.getElementById(`btn-live-${key}`);
    btn?.addEventListener('click', () => toggleLayer(key));
  });

  btnDisableAll?.addEventListener('click', () => {
    Object.keys(LIVE_LAYERS).forEach((key) => {
      if (state[key]) disableLayer(key);
    });
    popup.remove();
  });

  // ---- Centrum Live Filter Controls ----
  document.getElementById('live-airport-type-chips')?.addEventListener('click', (e) => {
    const btn = e.target.closest('[data-airport-type]');
    if (!btn) return;
    const t = btn.getAttribute('data-airport-type');
    if (filters.airportTypes.has(t)) {
      if (filters.airportTypes.size === 1) return; // keep at least 1 active
      filters.airportTypes.delete(t);
      btn.classList.remove('active');
    } else {
      filters.airportTypes.add(t);
      btn.classList.add('active');
    }
    if (state.airports) fetchLayer('airports');
  });

  document.getElementById('live-ship-type-chips')?.addEventListener('click', (e) => {
    const btn = e.target.closest('[data-ship-filter]');
    if (!btn) return;
    filters.shipType = btn.getAttribute('data-ship-filter') || 'all';
    document.querySelectorAll('#live-ship-type-chips .live-chip').forEach((c) => c.classList.remove('active'));
    btn.classList.add('active');
    if (state.ships && map.getLayer(LIVE_LAYERS.ships.layerId)) {
      map.setFilter(LIVE_LAYERS.ships.layerId, getShipTypeFilterExpr(filters.shipType));
      clearTimeout(shipCountDebounce);
      shipCountDebounce = setTimeout(updateRenderedShipCount, 250);
    }
  });

  document.getElementById('live-transit-mode-chips')?.addEventListener('click', (e) => {
    const btn = e.target.closest('[data-transit-mode]');
    if (!btn) return;
    filters.transitMode = btn.getAttribute('data-transit-mode') || 'all';
    document.querySelectorAll('#live-transit-mode-chips .live-chip').forEach((c) => c.classList.remove('active'));
    btn.classList.add('active');
    if (state.transit) fetchLayer('transit');
  });

  const operatorSelect = document.getElementById('live-transit-operator');
  operatorSelect?.addEventListener('change', () => {
    filters.transitOperator = operatorSelect.value || 'all';
    const opt = operatorSelect.selectedOptions?.[0];
    const fly = opt?.getAttribute('data-fly');
    if (fly) {
      const [lon, lat, zoom] = fly.split(',').map(Number);
      if (Number.isFinite(lon) && Number.isFinite(lat)) {
        map.flyTo({ center: [lon, lat], zoom: zoom || 12, duration: 900 });
      }
    }
    if (!state.transit) toggleLayer('transit', true);
    else fetchLayer('transit');
  });

  const lineFilterInput = document.getElementById('live-transit-line-filter');
  let lineFilterDebounce = null;
  lineFilterInput?.addEventListener('input', () => {
    clearTimeout(lineFilterDebounce);
    lineFilterDebounce = setTimeout(() => {
      filters.transitLine = (lineFilterInput.value || '').trim();
      if (state.transit) fetchLayer('transit');
      if (state.rail) fetchLayer('rail');
    }, 350);
  });

  // ---- Instant Live Search (Airports, Seaports, PKP Stations & Stops) ----
  searchInput?.addEventListener('input', () => {
    clearTimeout(searchDebounce);
    const q = (searchInput.value || '').trim();
    if (q.length < 2) {
      searchResultsEl?.classList.remove('open');
      return;
    }
    searchDebounce = setTimeout(async () => {
      try {
        const [aRes, pRes, sRes] = await Promise.all([
          fetch(apiUrl(`/api/live/airports?q=${encodeURIComponent(q)}`), { credentials: 'same-origin' }).then((r) => (r.ok ? r.json() : null)).catch(() => null),
          fetch(apiUrl(`/api/live/ports?q=${encodeURIComponent(q)}`), { credentials: 'same-origin' }).then((r) => (r.ok ? r.json() : null)).catch(() => null),
          fetch(apiUrl(`/api/live/transit/stops?q=${encodeURIComponent(q)}`), { credentials: 'same-origin' }).then((r) => (r.ok ? r.json() : null)).catch(() => null)
        ]);
        const items = [];
        (aRes?.features || []).slice(0, 5).forEach((f) => items.push({
          kind: 'Lotnisko',
          title: `${f.properties.name} (${f.properties.icao || f.properties.iata || ''})`,
          coords: f.geometry.coordinates,
          props: f.properties,
          zoom: 12,
          layer: 'airports'
        }));
        (pRes?.features || []).slice(0, 4).forEach((f) => items.push({
          kind: 'Port',
          title: `${f.properties.name} (${f.properties.country || ''})`,
          coords: f.geometry.coordinates,
          props: f.properties,
          zoom: 12,
          layer: 'ports'
        }));
        (sRes?.features || []).slice(0, 6).forEach((f) => items.push({
          kind: f.properties.is_rail ? 'PKP' : 'Przystanek',
          title: `${f.properties.name} · ${f.properties.city || ''}`,
          coords: f.geometry.coordinates,
          props: f.properties,
          zoom: f.properties.is_rail ? 13 : 15,
          layer: 'stops'
        }));

        if (!searchResultsEl) return;
        searchResultsEl.innerHTML = '';
        if (items.length === 0) {
          searchResultsEl.innerHTML = '<div class="led-empty">Brak wyników (włącz warstwę Kolej/Komunikacja, aby załadować lokalne przystanki).</div>';
        } else {
          items.forEach((it) => {
            const btn = document.createElement('button');
            btn.type = 'button';
            btn.className = 'live-search-item';
            const lbl = document.createElement('span');
            lbl.textContent = it.title;
            const badge = document.createElement('span');
            badge.className = 'live-search-kind';
            badge.textContent = it.kind;
            btn.append(lbl, badge);
            btn.addEventListener('click', () => {
              if (!state[it.layer]) toggleLayer(it.layer, true);
              map.flyTo({ center: it.coords, zoom: it.zoom, duration: 750 });
              searchResultsEl.classList.remove('open');
              let dom = null;
              if (it.layer === 'stops') dom = buildStopDeparturePopup(it.props, it.coords, popupHooks);
              else if (it.layer === 'airports') dom = buildAirportPopup(it.props, it.coords);
              else if (it.layer === 'ports') dom = buildPortPopup(it.props, it.coords);
              if (dom) {
                events.emit(EVENTS.MAP_POPUP_OPENED, 'live');
                popup.setLngLat(it.coords).setDOMContent(dom).addTo(map);
              }
            });
            searchResultsEl.appendChild(btn);
          });
        }
        searchResultsEl.classList.add('open');
      } catch {
        // ignore search abort
      }
    }, 320);
  });

  // ---- Map Movement Refresh ----
  map.on('moveend', () => {
    clearTimeout(moveEndDebounce);
    moveEndDebounce = setTimeout(() => {
      for (const k of ['aircraft', 'airports', 'ports', 'rail', 'transit', 'stops', 'cameras', 'incidents']) {
        if (state[k]) fetchLayer(k);
      }
      if (state.ships) updateRenderedShipCount();
    }, 650);
  });

  map.on('sourcedata', (e) => {
    if (state.ships && e.sourceId === LIVE_LAYERS.ships.sourceId && e.isSourceLoaded) {
      clearTimeout(shipCountDebounce);
      shipCountDebounce = setTimeout(updateRenderedShipCount, 250);
    }
  });

  // ---- Popup Hooks & Click Dispatch ----
  const popupHooks = {
    getActiveFlightTrackKey: () => activeFlightTrackKey,
    clearFlightTrack,
    showFlightTrack,
    async fetchAircraftDetail(icao24, callsign, coords) {
      const qs = new URLSearchParams({
        icao24: icao24 || '',
        callsign: callsign || '',
        lon: String(coords[0]),
        lat: String(coords[1])
      });
      const res = await fetch(apiUrl(`/api/live/aircraft/details?${qs.toString()}`), { credentials: 'same-origin' });
      return res.ok ? res.json() : null;
    },
    getActiveShipTrackMmsi: () => activeShipTrackMmsi,
    clearShipTrack,
    showShipTrack,
    updateShipDestinationArc,
    async fetchShipDetail(mmsi, coords) {
      if (shipDetailAborter) {
        try { shipDetailAborter.abort(); } catch {}
      }
      shipDetailAborter = new AbortController();
      const qs = new URLSearchParams({ lon: String(coords[0]), lat: String(coords[1]) });
      const res = await fetch(apiUrl(`/api/live/ships/vessel/${encodeURIComponent(mmsi)}?${qs.toString()}`), {
        credentials: 'same-origin',
        signal: shipDetailAborter.signal
      });
      return res.ok ? res.json() : null;
    },
    getActiveTransitTripKey: () => activeTransitTripKey,
    clearTransitTrip,
    showTransitTrip
  };

  const CLICK_PRIORITY = [
    'aircraft', 'ships', 'rail', 'transit', 'stops',
    'airports', 'ports', 'cameras', 'incidents', 'weather', 'aqi'
  ];

  map.on('click', (e) => {
    if (e._nnaperPopupHandled) return;
    const routePlanner = document.getElementById('route-planner-panel');
    if (routePlanner && routePlanner.classList.contains('active')) return;
    if (document.body.classList.contains('playback-mode')) return;
    if (document.body.classList.contains('measure-mode')) return;
    if (isStyleStudioOpen?.()) return;

    const activeLayers = CLICK_PRIORITY
      .filter((k) => state[k] && map.getLayer(LIVE_LAYERS[k].layerId))
      .map((k) => LIVE_LAYERS[k].layerId);
    if (activeLayers.length === 0) return;

    const bbox = [[e.point.x - 8, e.point.y - 8], [e.point.x + 8, e.point.y + 8]];
    const feats = map.queryRenderedFeatures(bbox, { layers: activeLayers });
    if (!feats || feats.length === 0) return;

    const f = feats[0];
    const props = f.properties || {};
    const coords = f.geometry?.type === 'Point' ? f.geometry.coordinates : [e.lngLat.lng, e.lngLat.lat];

    let dom = null;
    switch (f.layer.id) {
      case LIVE_LAYERS.aircraft.layerId:  dom = buildAircraftPopup(props, coords, popupHooks); break;
      case LIVE_LAYERS.ships.layerId:     dom = buildShipPopup(props, coords, popupHooks); break;
      case LIVE_LAYERS.airports.layerId:  dom = buildAirportPopup(props, coords); break;
      case LIVE_LAYERS.ports.layerId:     dom = buildPortPopup(props, coords); break;
      case LIVE_LAYERS.rail.layerId:
      case LIVE_LAYERS.transit.layerId:   dom = buildTransitPopup(props, coords, popupHooks); break;
      case LIVE_LAYERS.stops.layerId:     dom = buildStopDeparturePopup(props, coords, popupHooks); break;
      case LIVE_LAYERS.cameras.layerId:   dom = buildCameraPopup(props, coords); break;
      case LIVE_LAYERS.incidents.layerId: dom = buildIncidentPopup(props, coords); break;
      case LIVE_LAYERS.weather.layerId:   dom = buildWeatherPopup(props, coords); break;
      case LIVE_LAYERS.aqi.layerId:       dom = buildAirQualityPopup(props, coords); break;
      default: break;
    }

    if (dom) {
      e._nnaperPopupHandled = true;
      events.emit(EVENTS.MAP_POPUP_OPENED, 'live');
      popup.setLngLat(coords).setDOMContent(dom).addTo(map);
    }
  });

  popup.on('close', () => {
    if (shipDetailAborter) {
      try { shipDetailAborter.abort(); } catch {}
      shipDetailAborter = null;
    }
  });

  window.addEventListener('pagehide', () => {
    stopRadarAnimation();
    clearTimeout(moveEndDebounce);
    clearTimeout(shipCountDebounce);
    clearTimeout(searchDebounce);
    Object.values(timers).forEach((t) => clearInterval(t));
  });

  return {
    openLiveCenter,
    closeLiveCenter,
    toggleLiveCenter,
    toggleLayer,
    getState: () => ({ ...state })
  };
}
