import { LIVE_LAYERS, removeLayerAndSource } from './live-layers-setup.js';

const WMS = 'https://view.eumetsat.int/geoserver/wms';
const FRAME_MS = 5 * 60_000;
const DELAY_MS = 15 * 60_000; // tyle trwa opublikowanie obrazu
// Od najświeższych wyładowań do sprzed 10 minut: starsze bledną.
const FRAME_OPACITY = [0.95, 0.6, 0.35];

export function lightningFrames(now = Date.now()) {
  const latest = Math.floor((now - DELAY_MS) / FRAME_MS) * FRAME_MS;
  return FRAME_OPACITY.map((opacity, i) => ({ time: new Date(latest - i * FRAME_MS), opacity }));
}

export function lightningTileUrl(time) {
  const params = new URLSearchParams({
    service: 'WMS', version: '1.3.0', request: 'GetMap', layers: 'mtg_fd:li_afa', styles: '', format: 'image/png',
    transparent: 'true', crs: 'EPSG:3857', width: '512', height: '512', time: time.toISOString()
  });
  return `${WMS}?${params}&bbox={bbox-epsg-3857}`;
}

/** Wyładowania z satelity Meteosat (EUMETSAT, CC BY 4.0), siatka ok. 2 km. */
export function createLightningController({ map, state, isMapStyleReady, updateStatusPill }) {
  const base = LIVE_LAYERS.lightning;
  const ids = FRAME_OPACITY.map((_, i) => ({ layerId: i ? `${base.layerId}-${i}` : base.layerId, sourceId: i ? `${base.sourceId}-${i}` : base.sourceId }));
  let shown = null;

  const clear = () => ids.forEach(({ layerId, sourceId }) => removeLayerAndSource(map, layerId, sourceId));

  function refresh() {
    if (!state.lightning || !isMapStyleReady()) return;
    const frames = lightningFrames();
    if (shown === frames[0].time.getTime() && map.getLayer(base.layerId)) return;
    clear();
    frames.forEach((frame, i) => {
      map.addSource(ids[i].sourceId, { type: 'raster', tiles: [lightningTileUrl(frame.time)], tileSize: 512, maxzoom: 7, attribution: `EUMETSAT Meteosat ${frame.time.getUTCFullYear()}` });
      map.addLayer({ id: ids[i].layerId, type: 'raster', source: ids[i].sourceId, paint: { 'raster-opacity': frame.opacity, 'raster-fade-duration': 0 } });
    });
    shown = frames[0].time.getTime();
    updateStatusPill();
  }

  return {
    refresh,
    disable: () => { clear(); shown = null; },
    getTimeLabel: () => (shown ? new Date(shown).toLocaleTimeString('pl-PL', { hour: '2-digit', minute: '2-digit' }) : '')
  };
}
