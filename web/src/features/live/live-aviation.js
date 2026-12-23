import { apiUrl } from '../../core/api.js';
import { emptyFC, OVERLAY_IDS, setGeoJSON } from './live-layers-setup.js';

export function createAviationController({ map, ensureOverlays, state, filters, fetchLayer }) {
  let activeFlightTrackKey = null;

  function clearFlightTrack() {
    activeFlightTrackKey = null;
    setGeoJSON(map, OVERLAY_IDS.flightFlownSrc, emptyFC());
    setGeoJSON(map, OVERLAY_IDS.flightPlannedSrc, emptyFC());
    setGeoJSON(map, OVERLAY_IDS.flightPtsSrc, emptyFC());
  }

  function showFlightTrack(key, detail) {
    ensureOverlays();
    const flown = Array.isArray(detail?.flown_track) && detail.flown_track.length >= 2
      ? detail.flown_track
      : (Array.isArray(detail?.origin_arc) && detail.origin_arc.length >= 2 ? detail.origin_arc : null);
    const planned = Array.isArray(detail?.planned_arc) && detail.planned_arc.length >= 2 ? detail.planned_arc : null;
    if (!flown && !planned) return false;
    activeFlightTrackKey = key;

    setGeoJSON(map, OVERLAY_IDS.flightFlownSrc, flown ? {
      type: 'FeatureCollection',
      features: [{ type: 'Feature', geometry: { type: 'LineString', coordinates: flown }, properties: {} }]
    } : emptyFC());
    setGeoJSON(map, OVERLAY_IDS.flightPlannedSrc, planned ? {
      type: 'FeatureCollection',
      features: [{ type: 'Feature', geometry: { type: 'LineString', coordinates: planned }, properties: {} }]
    } : emptyFC());

    const ptFeatures = [];
    if (detail?.route?.origin) {
      const o = detail.route.origin;
      ptFeatures.push({ type: 'Feature', geometry: { type: 'Point', coordinates: [o.lon, o.lat] }, properties: { role: 'origin', code: o.iata || o.icao || 'START' } });
    }
    if (detail?.route?.destination) {
      const d = detail.route.destination;
      ptFeatures.push({ type: 'Feature', geometry: { type: 'Point', coordinates: [d.lon, d.lat] }, properties: { role: 'destination', code: d.iata || d.icao || 'CEL' } });
    }
    setGeoJSON(map, OVERLAY_IDS.flightPtsSrc, { type: 'FeatureCollection', features: ptFeatures });
    return true;
  }

  async function fetchAircraftDetail(icao24, callsign, coords, heading) {
    const qs = new URLSearchParams({
      icao24: icao24 || '', callsign: callsign || '', lon: String(coords[0]), lat: String(coords[1])
    });
    if (Number.isFinite(Number(heading))) {
      qs.set('heading', String(Number(heading)));
    }
    const res = await fetch(apiUrl(`/api/live/aircraft/details?${qs.toString()}`), { credentials: 'same-origin' });
    return res.ok ? res.json() : null;
  }

  document.getElementById('live-airport-type-chips')?.addEventListener('click', (e) => {
    const btn = e.target.closest('[data-airport-type]');
    if (!btn) return;
    const t = btn.getAttribute('data-airport-type');
    if (filters.airportTypes.has(t)) {
      if (filters.airportTypes.size === 1) return;
      filters.airportTypes.delete(t);
      btn.classList.remove('active');
    } else {
      filters.airportTypes.add(t);
      btn.classList.add('active');
    }
    if (state.airports) fetchLayer('airports');
  });

  return {
    getActiveFlightTrackKey: () => activeFlightTrackKey,
    clearFlightTrack,
    showFlightTrack,
    fetchAircraftDetail
  };
}
