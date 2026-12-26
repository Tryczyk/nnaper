import maplibregl from 'maplibre-gl';
import { absoluteApiUrl, apiUrl } from '../../core/api.js';
import { events, EVENTS } from '../../core/events.js';
import { createAviationController } from './live-aviation.js';
import {
  ensurePointLayer,
  ensureTrailOverlays,
  LIVE_LAYERS,
  removeLayerAndSource,
  setGeoJSON
} from './live-layers-setup.js';
import { createMaritimeController } from './live-maritime.js';
import {
  buildAircraftPopup,
  buildAirQualityPopup,
  buildAirportPopup,
  buildCameraPopup,
  buildHydroPopup,
  buildIncidentPopup,
  buildPortPopup,
  buildShipPopup,
  buildStopDeparturePopup,
  buildTransitPopup,
  buildWeatherPopup
} from './live-popups.js';
import { vehicleKey } from '../../map/city/city-vehicles.js';
import { createFuelPricesController } from './live-fuel-prices.jsx';
import { mountLivePanelTab } from './LivePanelTab.jsx';
import { createLightningController } from './live-lightning.js';
import { createSatellitesController } from './live-satellites.jsx';
import { createLiveSearchController } from './live-search.js';
import { buildSorPopup } from './live-sor-popup.js';
import { createTransitController } from './live-transit.js';
import { createWeatherRadarController } from './live-weather-roads.js';

export function initLiveManager(map, { isStyleStudioOpen, wind, vehicles, vehicleFollow } = {}) {
  if (!map) return;

  const state = {
    aircraft: false, airports: false, ships: false, ports: false,
    rail: false, transit: false, virtual: false, stops: false,
    cameras: false, incidents: false, weather: false, aqi: false, sor: false, radar: false,
    hydro: false, lightning: false, wind: false, satellites: false
  };
  const counts = {};
  Object.keys(state).forEach((k) => { counts[k] = 0; });

  const filters = { airportTypes: new Set(['large', 'medium', 'small']), shipType: 'all', transitOperator: 'all', transitLine: '' };
  const timers = {};
  const aborters = {};
  let moveEndDebounce = null;
  let styleReady = Boolean(map.style?._loaded) || map.isStyleLoaded();

  const popup = new maplibregl.Popup({ closeButton: true, closeOnClick: true, maxWidth: '355px', offset: 12, className: 'nnaper-poi-click-popup' });
  events.on(EVENTS.MAP_POPUP_OPENED, (owner) => { if (owner !== 'live') popup.remove(); });

  const statusPill = document.createElement('div');
  statusPill.id = 'live-status-pill';
  statusPill.className = 'live-status-pill hidden';
  statusPill.setAttribute('aria-live', 'polite');
  document.body.appendChild(statusPill);

  const panelEl = document.getElementById('live-center-panel');
  if (panelEl && !panelEl.querySelector('#live-center-search')) {
    mountLivePanelTab(panelEl);
  }
  const menuEl = document.getElementById('menu');
  const btnOpenFromMenu = document.getElementById('btn-open-live-center');
  const btnOpenFromSearch = document.getElementById('btn-search-open-live');
  const btnClosePanel = document.getElementById('btn-live-center-close');
  const btnDisableAll = document.getElementById('btn-live-disable-all');
  const launcherBadge = document.getElementById('live-center-launcher-badge');
  const panelBadge = document.getElementById('live-center-active-badge');

  const isMapStyleReady = () => {
    if (styleReady || map.style?._loaded || map.isStyleLoaded()) { styleReady = true; return true; }
    return false;
  };
  const getBBoxParam = () => {
    const b = map.getBounds();
    return [b.getWest().toFixed(4), b.getSouth().toFixed(4), b.getEast().toFixed(4), b.getNorth().toFixed(4)].join(',');
  };
  const updateCountUI = (key) => { const el = document.getElementById(`live-count-${key}`); if (el) el.textContent = String(counts[key] || 0); };
  const syncButton = (key) => {
    const btn = document.getElementById(`btn-live-${key}`);
    if (!btn) return;
    btn.classList.toggle('active', state[key]);
    btn.setAttribute('aria-pressed', state[key] ? 'true' : 'false');
  };

  let radarCtrl = null;
  const isLivePanelOpen = () => Boolean(panelEl?.classList.contains('active'));
  function updateStatusPill() {
    const activeKeys = Object.keys(state).filter((k) => state[k]);
    const n = activeKeys.length;
    if (launcherBadge) { launcherBadge.textContent = n > 0 ? `LIVE · ${n}` : '0 aktywnych'; launcherBadge.classList.toggle('has-active', n > 0); }
    if (panelBadge) { panelBadge.textContent = String(n); panelBadge.classList.toggle('has-active', n > 0); }
    if (n === 0 || !isLivePanelOpen()) { statusPill.classList.add('hidden'); return; }
    statusPill.textContent = `LIVE · ${activeKeys.map((k) => (k === 'radar' ? `Radar: ${radarCtrl?.getTimeLabel() || 'aktywny'}` : k === 'lightning' ? `Burze: ${lightningCtrl.getTimeLabel()}` : k === 'wind' ? `Wiatr: ${wind.text()}` : `${LIVE_LAYERS[k].label}: ${counts[k] || 0}`)).join('  |  ')}`;
    statusPill.classList.remove('hidden');
  }

  const ensureOverlays = () => ensureTrailOverlays(map, isMapStyleReady);
  const ensureLayer = (key) => ensurePointLayer(map, key, { isMapStyleReady, absoluteApiUrl, shipTypeFilter: filters.shipType });

  radarCtrl = createWeatherRadarController({ map, state, isMapStyleReady, updateStatusPill });
  const lightningCtrl = createLightningController({ map, state, isMapStyleReady, updateStatusPill });
  const satellitesCtrl = createSatellitesController({
    map, state, ensureLayer, isMapStyleReady,
    onCount: (n) => { counts.satellites = n; updateCountUI('satellites'); updateStatusPill(); },
    passesEl: document.getElementById('live-satellite-passes')
  });
  const aviationCtrl = createAviationController({ map, ensureOverlays, state, filters, fetchLayer });
  const maritimeCtrl = createMaritimeController({ map, ensureOverlays, state, filters, counts, updateCountUI, updateStatusPill });

  let popupHooks = null;
  const transitCtrl = createTransitController({
    map, vehicles, ensureOverlays, ensureLayer, isMapStyleReady, getBBoxParam,
    state, filters, counts, updateCountUI, updateStatusPill, syncButton, toggleLayer, fetchLayer,
    popup, getPopupHooks: () => popupHooks
  });
  const searchCtrl = createLiveSearchController({ map, state, toggleLayer, popup, getPopupHooks: () => popupHooks });

  popupHooks = {
    getActiveFlightTrackKey: aviationCtrl.getActiveFlightTrackKey,
    clearFlightTrack: aviationCtrl.clearFlightTrack,
    showFlightTrack: aviationCtrl.showFlightTrack,
    fetchAircraftDetail: aviationCtrl.fetchAircraftDetail,
    getActiveShipTrackMmsi: maritimeCtrl.getActiveShipTrackMmsi,
    clearShipTrack: maritimeCtrl.clearShipTrack,
    showShipTrack: maritimeCtrl.showShipTrack,
    updateShipDestinationArc: maritimeCtrl.updateShipDestinationArc,
    fetchShipDetail: maritimeCtrl.fetchShipDetail,
    getActiveTransitTripKey: transitCtrl.getActiveTransitTripKey,
    clearTransitTrip: transitCtrl.clearTransitTrip,
    showTransitTrip: transitCtrl.showTransitTrip,
    locateTransitTrip: transitCtrl.locateTransitTrip,
    // Lot za pojazdem ma sens tylko tam, gdzie jest modelem 3D, a nie ikoną.
    canFollowVehicle: (props) => Boolean(vehicles?.isActive() && vehicles.locate(vehicleKey(props))),
    isFollowingVehicle: (props) => Boolean(vehicleFollow?.isFollowing(vehicleKey(props))),
    followVehicle(props) {
      popup.remove();
      if (this.isFollowingVehicle(props)) vehicleFollow.stop();
      else vehicleFollow.start(vehicleKey(props));
    }
  };

  async function fetchLayer(key) {
    if (!state[key]) return;
    if (key === 'transit' || key === 'virtual') return transitCtrl.fetchUrbanTransit();
    if (aborters[key]) { try { aborters[key].abort(); } catch {} }
    const controller = new AbortController();
    aborters[key] = controller;
    try {
      if (key === 'ships') { ensureLayer('ships'); maritimeCtrl.scheduleShipCountUpdate(350); return; }
      if (key === 'lightning') { lightningCtrl.refresh(); return; }
      if (key === 'wind') { wind.setOn(true); return; }
      if (key === 'satellites') { await satellitesCtrl.refresh(); return; }
      if (key === 'radar') { await radarCtrl.fetchRadar(controller.signal); return; }

      const bbox = getBBoxParam();
      const endpoints = {
        aircraft: `/api/live/aircraft?bbox=${bbox}`,
        airports: `/api/live/airports?bbox=${bbox}&types=${encodeURIComponent(Array.from(filters.airportTypes).join(','))}`,
        ports: `/api/live/ports?bbox=${bbox}`,
        rail: `/api/live/transit?${new URLSearchParams({ bbox, kind: 'rail', mode: 'all', line: filters.transitLine }).toString()}`,
        stops: `/api/live/transit/stops?bbox=${bbox}&kind=${state.rail && !state.transit && !state.virtual ? 'rail' : 'all'}`,
        cameras: `/api/live/cameras?bbox=${bbox}`,
        incidents: `/api/live/incidents?bbox=${bbox}`,
        weather: '/api/live/weather',
        aqi: '/api/live/air-quality',
        hydro: '/api/live/hydro',
        sor: `/api/live/sor?bbox=${bbox}`
      };
      const res = await fetch(apiUrl(endpoints[key]), { credentials: 'same-origin', signal: controller.signal });
      if (!res.ok) return;
      const geojson = await res.json();
      if (!state[key]) return;

      ensureLayer(key);
      if (key === 'rail') transitCtrl.handleRailGeoJSON(geojson);
      else setGeoJSON(map, LIVE_LAYERS[key].sourceId, geojson);
      counts[key] = Number(geojson.count ?? geojson.features?.length ?? 0);
      updateCountUI(key);
      updateStatusPill();
    } catch (err) {
      if (err?.name !== 'AbortError') console.warn(`Live layer (${key}) fetch warning:`, err?.message || err);
    }
  }

  function disableLayer(key) {
    state[key] = false; syncButton(key); clearInterval(timers[key]); timers[key] = null;
    if (aborters[key]) { try { aborters[key].abort(); } catch {} aborters[key] = null; }
    counts[key] = 0; updateCountUI(key);
    removeLayerAndSource(map, LIVE_LAYERS[key].layerId, LIVE_LAYERS[key].sourceId);
    if (key === 'radar') radarCtrl.resetRadarOnDisable();
    if (key === 'lightning') lightningCtrl.disable();
    if (key === 'satellites') satellitesCtrl.disable();
    if (key === 'wind') wind.setOn(false);
    if (key === 'ships') maritimeCtrl.clearShipTrack();
    if (key === 'aircraft') aviationCtrl.clearFlightTrack();
    if (key === 'transit' || key === 'virtual' || key === 'rail') transitCtrl.cleanupOnDisable(key);
    updateStatusPill();
  }

  function toggleLayer(key, forceState) {
    const next = typeof forceState === 'boolean' ? forceState : !state[key];
    if (!next) { disableLayer(key); return; }
    state[key] = true; syncButton(key); updateStatusPill(); fetchLayer(key);
    if (key === 'transit' || key === 'virtual') { transitCtrl.syncUrbanRefreshTimer(); transitCtrl.syncScheduleAnimTimer(); return; }
    clearInterval(timers[key]);
    const ms = LIVE_LAYERS[key].refreshMs;
    if (ms > 0) timers[key] = setInterval(() => { if (state[key] && !document.hidden) fetchLayer(key); }, ms);
  }

  // Wiatr ma też przełącznik w okienku nieba na globie.
  wind?.onChange(() => {
    if (wind.isOn() !== state.wind) toggleLayer('wind', wind.isOn());
    else if (state.wind) updateStatusPill();
  });

  const fuelPrices = createFuelPricesController(document.getElementById('live-fuel-prices'));

  const openLiveCenter = () => {
    fuelPrices.load();
    if (!panelEl) return;
    if (document.getElementById('route-planner-panel')?.classList.contains('active')) document.getElementById('btn-toggle-route-planner')?.click();
    panelEl.classList.add('active'); menuEl?.classList.add('live-center-open'); document.body.classList.add('live-center-open');
    events.emit(EVENTS.MENU_COLLAPSE_LEFT); btnOpenFromSearch?.classList.add('active');
    if (state.radar) radarCtrl.setPlayerVisible(true);
    updateStatusPill();
  };
  const closeLiveCenter = () => {
    if (!panelEl) return;
    panelEl.classList.remove('active'); menuEl?.classList.remove('live-center-open'); document.body.classList.remove('live-center-open');
    btnOpenFromSearch?.classList.remove('active'); searchCtrl.abortAndClose();
    statusPill.classList.add('hidden');
    radarCtrl.setPlayerVisible(false);
  };
  const toggleLiveCenter = () => (panelEl?.classList.contains('active') ? closeLiveCenter() : openLiveCenter());

  btnOpenFromMenu?.addEventListener('click', openLiveCenter);
  btnOpenFromSearch?.addEventListener('click', toggleLiveCenter);
  btnClosePanel?.addEventListener('click', closeLiveCenter);
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && panelEl?.classList.contains('active')) {
      if (searchCtrl.isOpen()) { searchCtrl.close(); return; }
      closeLiveCenter();
    }
  });

  Object.keys(LIVE_LAYERS).forEach((key) => document.getElementById(`btn-live-${key}`)?.addEventListener('click', () => toggleLayer(key)));
  btnDisableAll?.addEventListener('click', () => { Object.keys(LIVE_LAYERS).forEach((k) => { if (state[k]) disableLayer(k); }); popup.remove(); });

  const onStyleReady = () => {
    styleReady = true; let needUrban = false;
    for (const k of Object.keys(LIVE_LAYERS)) {
      if (state[k] && k !== 'wind' && !map.getLayer(LIVE_LAYERS[k].layerId)) { if (k === 'transit' || k === 'virtual') needUrban = true; else fetchLayer(k); }
    }
    if (needUrban) transitCtrl.fetchUrbanTransit();
  };
  map.on('style.load', onStyleReady);
  map.once('load', onStyleReady);
  let lastFollowFetch = 0;
  map.on('moveend', (e) => {
    // W locie za pojazdem mapa kończy ruch co sekundę; danych nie trzeba tak często.
    if (e.nnaperFollow) {
      if (Date.now() - lastFollowFetch < 12_000) return;
      lastFollowFetch = Date.now();
    }
    clearTimeout(moveEndDebounce);
    moveEndDebounce = setTimeout(() => {
      for (const k of ['aircraft', 'airports', 'ports', 'rail', 'stops', 'cameras', 'incidents', 'sor']) { if (state[k]) fetchLayer(k); }
      if (state.transit || state.virtual) transitCtrl.fetchUrbanTransit();
      if (state.ships) { ensureLayer('ships'); maritimeCtrl.updateRenderedShipCount(); }
    }, 650);
  });
  map.on('sourcedata', (e) => { if (state.ships && e.sourceId === LIVE_LAYERS.ships.sourceId && e.isSourceLoaded) maritimeCtrl.scheduleShipCountUpdate(250); });

  const CLICK_PRIORITY = ['aircraft', 'ships', 'rail', 'transit', 'virtual', 'stops', 'airports', 'ports', 'cameras', 'incidents', 'sor', 'weather', 'aqi', 'hydro', 'satellites'];
  let popupVehicle = null;
  function openVehiclePopup(e) {
    const hit = vehicles?.hit(e.point, window.matchMedia?.('(pointer: coarse)').matches ? 34 : 26);
    if (!hit) return false;
    e._nnaperPopupHandled = true;
    events.emit(EVENTS.MAP_POPUP_OPENED, 'live');
    popup.setLngLat(hit.coords).setDOMContent(buildTransitPopup(hit.props, hit.coords, popupHooks)).addTo(map);
    popupVehicle = hit.key;
    return true;
  }
  // Dymek jedzie razem z pojazdem.
  vehicles?.onFrame(() => {
    const at = popupVehicle && vehicles.locate(popupVehicle);
    if (at) popup.setLngLat(at.lngLat);
  });

  map.on('click', (e) => {
    if (e._nnaperPopupHandled || document.getElementById('route-planner-panel')?.classList.contains('active') || document.body.classList.contains('playback-mode') || document.body.classList.contains('measure-mode') || isStyleStudioOpen?.()) return;
    if (openVehiclePopup(e)) return;
    const activeLayers = CLICK_PRIORITY.filter((k) => state[k] && map.getLayer(LIVE_LAYERS[k].layerId)).map((k) => LIVE_LAYERS[k].layerId);
    if (activeLayers.length === 0) return;
    const feats = map.queryRenderedFeatures([[e.point.x - 8, e.point.y - 8], [e.point.x + 8, e.point.y + 8]], { layers: activeLayers });
    if (!feats?.length) return;
    const f = feats[0]; const props = f.properties || {}; const coords = f.geometry?.type === 'Point' ? f.geometry.coordinates : [e.lngLat.lng, e.lngLat.lat];
    const builders = {
      [LIVE_LAYERS.aircraft.layerId]: () => buildAircraftPopup(props, coords, popupHooks),
      [LIVE_LAYERS.ships.layerId]: () => buildShipPopup(props, coords, popupHooks),
      [LIVE_LAYERS.airports.layerId]: () => buildAirportPopup(props, coords),
      [LIVE_LAYERS.ports.layerId]: () => buildPortPopup(props, coords),
      [LIVE_LAYERS.rail.layerId]: () => buildTransitPopup(props, coords, popupHooks),
      [LIVE_LAYERS.transit.layerId]: () => buildTransitPopup(props, coords, popupHooks),
      [LIVE_LAYERS.virtual.layerId]: () => buildTransitPopup(props, coords, popupHooks),
      [LIVE_LAYERS.stops.layerId]: () => buildStopDeparturePopup(props, coords, popupHooks),
      [LIVE_LAYERS.cameras.layerId]: () => buildCameraPopup(props, coords),
      [LIVE_LAYERS.incidents.layerId]: () => buildIncidentPopup(props, coords),
      [LIVE_LAYERS.weather.layerId]: () => buildWeatherPopup(props, coords),
      [LIVE_LAYERS.aqi.layerId]: () => buildAirQualityPopup(props, coords),
      [LIVE_LAYERS.hydro.layerId]: () => buildHydroPopup(props),
      [LIVE_LAYERS.satellites.layerId]: () => satellitesCtrl.buildPopup(props),
      [LIVE_LAYERS.sor.layerId]: () => buildSorPopup(props)
    };
    const dom = builders[f.layer.id]?.();
    if (dom) { e._nnaperPopupHandled = true; events.emit(EVENTS.MAP_POPUP_OPENED, 'live'); popup.setLngLat(coords).setDOMContent(dom).addTo(map); }
  });
  popup.on('close', () => { popupVehicle = null; maritimeCtrl.abortShipDetail(); });
  window.addEventListener('pagehide', () => {
    radarCtrl.stopRadarAnimation(); clearTimeout(moveEndDebounce);
    maritimeCtrl.dispose(); transitCtrl.dispose(); searchCtrl.abortAndClose();
    Object.values(timers).forEach((t) => clearInterval(t));
  });

  return { openLiveCenter, closeLiveCenter, toggleLiveCenter, toggleLayer, getState: () => ({ ...state }) };
}
