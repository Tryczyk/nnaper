import { apiUrl } from '../../core/api.js';
import { emptyFC, getShipTypeFilterExpr, LIVE_LAYERS, OVERLAY_IDS, setGeoJSON } from './live-layers-setup.js';

export function createMaritimeController({ map, ensureOverlays, state, filters, counts, updateCountUI, updateStatusPill }) {
  let activeShipTrackMmsi = null;
  let shipDetailAborter = null;
  let shipCountDebounce = null;

  function clearShipTrack() {
    activeShipTrackMmsi = null;
    setGeoJSON(map, OVERLAY_IDS.shipTrailSrc, emptyFC());
    setGeoJSON(map, OVERLAY_IDS.shipDestSrc, emptyFC());
  }

  function updateShipDestinationArc(shipData) {
    if (!shipData?.destination_arc || shipData.destination_arc.length < 2) return;
    ensureOverlays();
    setGeoJSON(map, OVERLAY_IDS.shipDestSrc, {
      type: 'FeatureCollection',
      features: [{ type: 'Feature', geometry: { type: 'LineString', coordinates: shipData.destination_arc }, properties: {} }]
    });
  }

  function showShipTrack(mmsi, trackGeoJSON, shipData) {
    ensureOverlays();
    let hasAny = false;
    if (trackGeoJSON && (trackGeoJSON.geometry || trackGeoJSON.features)) {
      const fc = trackGeoJSON.type === 'FeatureCollection' ? trackGeoJSON : { type: 'FeatureCollection', features: [trackGeoJSON] };
      setGeoJSON(map, OVERLAY_IDS.shipTrailSrc, fc);
      hasAny = true;
    } else {
      setGeoJSON(map, OVERLAY_IDS.shipTrailSrc, emptyFC());
    }
    if (shipData?.destination_arc && shipData.destination_arc.length >= 2) {
      updateShipDestinationArc(shipData);
      hasAny = true;
    } else {
      setGeoJSON(map, OVERLAY_IDS.shipDestSrc, emptyFC());
    }
    if (hasAny) activeShipTrackMmsi = mmsi;
    return hasAny;
  }

  async function fetchShipDetail(mmsi, coords) {
    abortShipDetail();
    shipDetailAborter = new AbortController();
    const qs = new URLSearchParams({ lon: String(coords[0]), lat: String(coords[1]) });
    const res = await fetch(apiUrl(`/api/live/ships/vessel/${encodeURIComponent(mmsi)}?${qs.toString()}`), {
      credentials: 'same-origin',
      signal: shipDetailAborter.signal
    });
    return res.ok ? res.json() : null;
  }

  function abortShipDetail() {
    if (shipDetailAborter) {
      try { shipDetailAborter.abort(); } catch {}
      shipDetailAborter = null;
    }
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
    } catch {}
  }

  function scheduleShipCountUpdate(delayMs = 250) {
    clearTimeout(shipCountDebounce);
    shipCountDebounce = setTimeout(updateRenderedShipCount, delayMs);
  }

  document.getElementById('live-ship-type-chips')?.addEventListener('click', (e) => {
    const btn = e.target.closest('[data-ship-filter]');
    if (!btn) return;
    filters.shipType = btn.getAttribute('data-ship-filter') || 'all';
    document.querySelectorAll('#live-ship-type-chips .live-chip').forEach((c) => c.classList.remove('active'));
    btn.classList.add('active');
    if (state.ships && map.getLayer(LIVE_LAYERS.ships.layerId)) {
      map.setFilter(LIVE_LAYERS.ships.layerId, getShipTypeFilterExpr(filters.shipType));
      scheduleShipCountUpdate(250);
    }
  });

  return {
    getActiveShipTrackMmsi: () => activeShipTrackMmsi,
    clearShipTrack,
    showShipTrack,
    updateShipDestinationArc,
    fetchShipDetail,
    abortShipDetail,
    updateRenderedShipCount,
    scheduleShipCountUpdate,
    dispose: () => { clearTimeout(shipCountDebounce); abortShipDetail(); }
  };
}
