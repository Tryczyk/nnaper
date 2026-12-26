import { apiUrl } from '../../core/api.js';
import { events, EVENTS } from '../../core/events.js';
import { advanceScheduledFeatures } from './live-helpers.js';
import { VEHICLE_MIN_ZOOM } from '../../map/city/city-vehicles.js';
import { emptyFC, LIVE_LAYERS, OVERLAY_IDS, setGeoJSON } from './live-layers-setup.js';
import { buildScheduledTripStatusPopup, buildTransitPopup } from './live-popups.js';

const GPS_OPERATORS = new Set(['all', 'gdansk', 'gdynia', 'krakow', 'poznan', 'szczecin', 'torun', 'legnica']);

export function createTransitController({
  map, vehicles, ensureOverlays, ensureLayer, isMapStyleReady, getBBoxParam,
  state, filters, counts, updateCountUI, updateStatusPill, syncButton, toggleLayer, fetchLayer, popup, getPopupHooks
}) {
  const telemetryByLayer = { rail: { gps: 0, sched: 0 }, transit: { gps: 0, sched: 0 } };
  const scheduledSnapshots = { rail: null, virtual: null };
  const loadingRetryTimers = {};
  let urbanAborter = null;
  let scheduleAnimTimer = null;
  let urbanRefreshTimer = null;
  let activeTransitTripKey = null;

  /** W mieście 3D z bliska ikony ustępują miejsca modelom pojazdów. */
  function syncIconRange() {
    const max = vehicles?.isActive() ? VEHICLE_MIN_ZOOM : 24;
    for (const key of ['transit', 'virtual']) if (map.getLayer(LIVE_LAYERS[key].layerId)) map.setLayerZoomRange(LIVE_LAYERS[key].layerId, 0, max);
  }
  vehicles?.onActiveChange(syncIconRange);

  function updateTransitTelemetryUI() {
    const gpsEl = document.getElementById('live-telemetry-gps');
    const schedEl = document.getElementById('live-telemetry-sched');
    if (gpsEl) gpsEl.textContent = String((state.transit ? telemetryByLayer.transit.gps : 0) + (state.rail ? telemetryByLayer.rail.gps : 0));
    if (schedEl) schedEl.textContent = String((state.virtual ? telemetryByLayer.transit.sched : 0) + (state.rail ? telemetryByLayer.rail.sched : 0));
  }

  function updateTransitLoadingHint(key, loading) {
    const hintEl = document.getElementById('live-transit-loading-hint');
    clearTimeout(loadingRetryTimers[key]);
    loadingRetryTimers[key] = null;
    if (!hintEl) return;
    if (loading.length > 0) {
      hintEl.style.display = 'block';
      hintEl.textContent = `Pobieranie rozkładów GTFS w tle (${loading.slice(0, 6).join(', ')}${loading.length > 6 ? ` +${loading.length - 6}` : ''}) — odświeży się automatycznie...`;
      loadingRetryTimers[key] = setTimeout(() => {
        if (key === 'urban' && (state.transit || state.virtual)) fetchUrbanTransit();
        else if (key !== 'urban' && state[key]) fetchLayer(key);
        if (state.stops) fetchLayer('stops');
      }, 4500);
    } else if (!loadingRetryTimers.urban && !loadingRetryTimers.rail) {
      hintEl.style.display = 'none';
    }
  }

  function syncScheduleAnimTimer() {
    if (!state.virtual && !state.rail) {
      if (scheduleAnimTimer) { clearInterval(scheduleAnimTimer); scheduleAnimTimer = null; }
      return;
    }
    if (scheduleAnimTimer) return;
    scheduleAnimTimer = setInterval(() => {
      if (document.hidden || !isMapStyleReady()) return;
      const nowMs = performance.now();
      for (const key of ['virtual', 'rail']) {
        const snap = scheduledSnapshots[key];
        if (!state[key] || !snap?.features?.length) continue;
        setGeoJSON(map, LIVE_LAYERS[key].sourceId, { type: 'FeatureCollection', features: advanceScheduledFeatures(snap.features, (nowMs - snap.fetchedAtMs) / 1000) });
      }
    }, 1000);
  }

  function syncUrbanRefreshTimer() {
    if (!state.transit && !state.virtual) {
      if (urbanRefreshTimer) { clearInterval(urbanRefreshTimer); urbanRefreshTimer = null; }
      return;
    }
    if (urbanRefreshTimer) return;
    urbanRefreshTimer = setInterval(() => { if ((state.transit || state.virtual) && !document.hidden) fetchUrbanTransit(); }, LIVE_LAYERS.transit.refreshMs);
  }

  async function fetchUrbanTransit() {
    if (!state.transit && !state.virtual) return;
    if (urbanAborter) { try { urbanAborter.abort(); } catch {} }
    const controller = new AbortController();
    urbanAborter = controller;
    const mode = state.transit && state.virtual ? 'all' : (state.transit ? 'gps' : 'schedule');
    const qs = new URLSearchParams({ bbox: getBBoxParam(), kind: 'urban', mode, operator: filters.transitOperator, line: filters.transitLine });
    try {
      const res = await fetch(apiUrl(`/api/live/transit?${qs.toString()}`), { credentials: 'same-origin', signal: controller.signal });
      if (!res.ok) return;
      const geojson = await res.json();
      if (controller.signal.aborted || (!state.transit && !state.virtual)) return;

      const allFeats = Array.isArray(geojson.features) ? geojson.features : [];
      const gpsFeats = []; const virtualFeats = [];
      for (const f of allFeats) {
        if (f?.properties?.data_source === 'gps') gpsFeats.push(f); else virtualFeats.push(f);
      }
      vehicles?.setGroup('transit', state.transit ? gpsFeats : null);
      vehicles?.setGroup('virtual', state.virtual ? virtualFeats : null);
      if (state.transit) {
        ensureLayer('transit');
        setGeoJSON(map, LIVE_LAYERS.transit.sourceId, { type: 'FeatureCollection', features: gpsFeats });
        counts.transit = gpsFeats.length; updateCountUI('transit');
      }
      if (state.virtual) {
        ensureLayer('virtual');
        scheduledSnapshots.virtual = { fetchedAtMs: performance.now(), features: virtualFeats };
        setGeoJSON(map, LIVE_LAYERS.virtual.sourceId, { type: 'FeatureCollection', features: advanceScheduledFeatures(virtualFeats, 0) });
        counts.virtual = virtualFeats.length; updateCountUI('virtual'); syncScheduleAnimTimer();
      }
      syncIconRange();
      telemetryByLayer.transit = { gps: state.transit ? gpsFeats.length : 0, sched: state.virtual ? virtualFeats.length : 0 };
      updateTransitTelemetryUI(); updateStatusPill();
      updateTransitLoadingHint('urban', Array.isArray(geojson.loading_feeds) ? geojson.loading_feeds : []);
    } catch (err) {
      if (err?.name !== 'AbortError') console.warn('Live layer (urban transit) fetch warning:', err?.message || err);
    }
  }

  function handleRailGeoJSON(geojson) {
    const railFeats = Array.isArray(geojson.features) ? geojson.features : [];
    scheduledSnapshots.rail = { fetchedAtMs: performance.now(), features: railFeats };
    setGeoJSON(map, LIVE_LAYERS.rail.sourceId, { type: 'FeatureCollection', features: advanceScheduledFeatures(railFeats, 0) });
    syncScheduleAnimTimer();
    telemetryByLayer.rail = { gps: Number(geojson.gps_count || 0), sched: Number(geojson.schedule_count || 0) };
    updateTransitTelemetryUI();
    updateTransitLoadingHint('rail', Array.isArray(geojson.loading_feeds) ? geojson.loading_feeds : []);
  }

  function clearTransitTrip() {
    activeTransitTripKey = null;
    setGeoJSON(map, OVERLAY_IDS.transitTripSrc, emptyFC());
    setGeoJSON(map, OVERLAY_IDS.transitStopsSrc, emptyFC());
    setGeoJSON(map, OVERLAY_IDS.transitFocusSrc, emptyFC());
  }

  async function showTransitTrip(feedId, tripId, opts = {}) {
    ensureOverlays();
    const qs = new URLSearchParams({ feed: feedId || '' });
    if (tripId) qs.set('trip_id', tripId);
    if (opts.vehicleCode) qs.set('vehicle_code', opts.vehicleCode);
    if (opts.line) qs.set('line', opts.line);
    if (opts.headsign) qs.set('headsign', opts.headsign);
    if (opts.delaySec != null && Number.isFinite(Number(opts.delaySec))) qs.set('delay_sec', String(opts.delaySec));
    if (Array.isArray(opts.stopCoords) && opts.stopCoords.length >= 2) { qs.set('stop_lon', String(opts.stopCoords[0])); qs.set('stop_lat', String(opts.stopCoords[1])); }
    const res = await fetch(apiUrl(`/api/live/transit/trip?${qs.toString()}`), { credentials: 'same-origin' });
    if (!res.ok) return null;
    const data = await res.json();
    const hasCoords = Array.isArray(data.coordinates) && data.coordinates.length >= 2;
    const hasFocus = Array.isArray(data.focus_coords) && data.focus_coords.length >= 2;
    if (!hasCoords && !hasFocus) return null;
    activeTransitTripKey = `${feedId}:${tripId || opts.vehicleCode || opts.line || ''}`;
    setGeoJSON(map, OVERLAY_IDS.transitTripSrc, hasCoords ? { type: 'FeatureCollection', features: [{ type: 'Feature', geometry: { type: 'LineString', coordinates: data.coordinates }, properties: {} }] } : emptyFC());
    setGeoJSON(map, OVERLAY_IDS.transitStopsSrc, { type: 'FeatureCollection', features: (data.stops || []).map((st) => ({ type: 'Feature', geometry: { type: 'Point', coordinates: [st.lon, st.lat] }, properties: { name: st.name, time: st.time } })) });
    return data;
  }

  async function locateTransitTrip(dep, stopCoords) {
    const data = await showTransitTrip(dep.feed_id, dep.trip_id, { vehicleCode: dep.vehicle_code, line: dep.line, headsign: dep.headsign, delaySec: dep.delay_sec, stopCoords });
    if (!data) return false;
    const focusCoords = data.vehicle?.geometry?.coordinates || data.focus_coords;
    if (Array.isArray(focusCoords) && focusCoords.length >= 2 && Number.isFinite(focusCoords[0]) && Number.isFinite(focusCoords[1])) {
      ensureOverlays();
      const vProps = data.vehicle?.properties || {};
      const route = vProps.route || data.route || dep.line || '';
      const vCode = vProps.vehicle_code || data.vehicle_code || dep.vehicle_code || '';
      setGeoJSON(map, OVERLAY_IDS.transitFocusSrc, { type: 'FeatureCollection', features: [{ type: 'Feature', geometry: { type: 'Point', coordinates: focusCoords }, properties: { data_source: vProps.data_source || (data.vehicle_status === 'gps' ? 'gps' : 'schedule'), heading: vProps.heading || 0, focus_label: vCode ? `${route} #${vCode}` : route } }] });
      map.flyTo({ center: focusCoords, zoom: Math.max(map.getZoom(), 15), duration: 850 });
      const carrier = vProps.carrier || data.carrier || dep.carrier || '';
      const hooks = getPopupHooks();
      const dom = data.vehicle ? buildTransitPopup({ ...vProps, vehicle_code: vCode, carrier }, focusCoords, hooks) : buildScheduledTripStatusPopup({ ...data, vehicle_code: vCode, carrier }, hooks);
      events.emit(EVENTS.MAP_POPUP_OPENED, 'live');
      popup.setLngLat(focusCoords).setDOMContent(dom).addTo(map);
    }
    return true;
  }

  function cleanupOnDisable(key) {
    if (key !== 'rail') vehicles?.setGroup(key, null);
    clearTimeout(loadingRetryTimers[key]); loadingRetryTimers[key] = null;
    if (key === 'virtual') { scheduledSnapshots.virtual = null; telemetryByLayer.transit.sched = 0; syncScheduleAnimTimer(); }
    else if (key === 'transit') telemetryByLayer.transit.gps = 0;
    else if (key === 'rail') { scheduledSnapshots.rail = null; telemetryByLayer.rail = { gps: 0, sched: 0 }; syncScheduleAnimTimer(); }
    if (key === 'transit' || key === 'virtual') syncUrbanRefreshTimer();
    if (!state.transit && !state.virtual && !state.rail) {
      clearTransitTrip(); clearTimeout(loadingRetryTimers.urban); loadingRetryTimers.urban = null;
      const hintEl = document.getElementById('live-transit-loading-hint');
      if (hintEl) hintEl.style.display = 'none';
    }
    updateTransitTelemetryUI();
    if (key === 'transit' && state.virtual) fetchUrbanTransit();
    if (key === 'virtual' && state.transit) fetchUrbanTransit();
  }

  const operatorSelect = document.getElementById('live-transit-operator');
  operatorSelect?.addEventListener('change', () => {
    filters.transitOperator = operatorSelect.value || 'all';
    const fly = operatorSelect.selectedOptions?.[0]?.getAttribute('data-fly');
    if (fly) { const [lon, lat, zoom] = fly.split(',').map(Number); if (Number.isFinite(lon) && Number.isFinite(lat)) map.flyTo({ center: [lon, lat], zoom: zoom || 12, duration: 900 }); }
    if (!GPS_OPERATORS.has(filters.transitOperator)) { if (!state.virtual) toggleLayer('virtual', true); else fetchUrbanTransit(); }
    else if (!state.transit && !state.virtual) { state.transit = true; state.virtual = true; syncButton('transit'); syncButton('virtual'); syncUrbanRefreshTimer(); syncScheduleAnimTimer(); updateStatusPill(); fetchUrbanTransit(); }
    else fetchUrbanTransit();
  });

  const lineFilterInput = document.getElementById('live-transit-line-filter');
  let lineFilterDebounce = null;
  lineFilterInput?.addEventListener('input', () => {
    clearTimeout(lineFilterDebounce);
    lineFilterDebounce = setTimeout(() => { filters.transitLine = (lineFilterInput.value || '').trim(); if (state.transit || state.virtual) fetchUrbanTransit(); if (state.rail) fetchLayer('rail'); }, 350);
  });

  return {
    getActiveTransitTripKey: () => activeTransitTripKey,
    clearTransitTrip, showTransitTrip, locateTransitTrip, fetchUrbanTransit, handleRailGeoJSON,
    syncScheduleAnimTimer, syncUrbanRefreshTimer, cleanupOnDisable,
    dispose: () => { if (scheduleAnimTimer) clearInterval(scheduleAnimTimer); if (urbanRefreshTimer) clearInterval(urbanRefreshTimer); Object.values(loadingRetryTimers).forEach((t) => clearTimeout(t)); clearTimeout(lineFilterDebounce); }
  };
}
