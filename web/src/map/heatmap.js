import { absoluteApiUrl } from '../core/api.js';
import { events, EVENTS } from '../core/events.js';
import { getActiveProfileId } from '../features/auth/session.js';

export function createHeatmapController(map, { onHeatmapDisabled, getActiveSelectedDays } = {}) {
  let active = false;
  let version = Date.now();
  let refreshTimer = null;

  function buildHeatmapUrl() {
    const profileId = getActiveProfileId();
    const selectedDays = typeof getActiveSelectedDays === 'function' ? getActiveSelectedDays() : [];
    const daysParam = Array.isArray(selectedDays) && selectedDays.length > 0 ? selectedDays.join(',') : 'all';
    const params = new URLSearchParams({
      days: daysParam,
      filter_stops: 'true',
      v: String(version)
    });
    if (profileId) params.set('profile_id', profileId);
    return `${absoluteApiUrl('/api/heatmap/tiles/{z}/{x}/{y}.png')}?${params.toString()}`;
  }

  function applyLayers() {
    if (!map || !active) return;

    const rasterUrl = buildHeatmapUrl();
    const existingSrc = map.getSource('nnaper-heatmap-raster-source');
    if (existingSrc && typeof existingSrc.setTiles === 'function') {
      existingSrc.setTiles([rasterUrl]);
    } else {
      if (map.getLayer('nnaper-heatmap-raster-layer')) {
        try { map.removeLayer('nnaper-heatmap-raster-layer'); } catch {}
      }
      if (map.getSource('nnaper-heatmap-raster-source')) {
        try { map.removeSource('nnaper-heatmap-raster-source'); } catch {}
      }
      map.addSource('nnaper-heatmap-raster-source', {
        type: 'raster',
        tiles: [rasterUrl],
        tileSize: 256,
        minzoom: 0,
        maxzoom: 18
      });
    }

    if (!map.getLayer('nnaper-heatmap-raster-layer')) {
      map.addLayer({
        id: 'nnaper-heatmap-raster-layer',
        type: 'raster',
        source: 'nnaper-heatmap-raster-source',
        paint: {
          'raster-opacity': 0.88,
          'raster-resampling': 'linear',
          'raster-fade-duration': 150
        }
      });
    } else {
      map.setLayoutProperty('nnaper-heatmap-raster-layer', 'visibility', 'visible');
      map.setPaintProperty('nnaper-heatmap-raster-layer', 'raster-opacity', 0.88);
    }
  }

  function toggle(forceState) {
    active = typeof forceState === 'boolean' ? forceState : !active;
    version = Date.now();

    const btn = document.getElementById('btn-toggle-heatmap');
    if (btn) {
      btn.classList.toggle('active', active);
      btn.setAttribute('aria-pressed', active ? 'true' : 'false');
    }

    if (!map) return;

    if (!active) {
      if (map.getLayer('nnaper-heatmap-raster-layer')) {
        map.setLayoutProperty('nnaper-heatmap-raster-layer', 'visibility', 'none');
      }
      onHeatmapDisabled?.();
      return;
    }

    if (map.getLayer('GPS / Ślad trasy / linie')) {
      map.setLayoutProperty('GPS / Ślad trasy / linie', 'visibility', 'none');
    }
    if (map.getLayer('GPS / Ślad trasy')) {
      map.setLayoutProperty('GPS / Ślad trasy', 'visibility', 'none');
    }
    applyLayers();
  }

  const btn = document.getElementById('btn-toggle-heatmap');
  if (btn) {
    btn.addEventListener('click', () => toggle());
  }

  const refreshIfActive = () => {
    if (!active) return;
    clearTimeout(refreshTimer);
    refreshTimer = setTimeout(() => {
      if (active) toggle(true);
    }, 50);
  };

  events.on(EVENTS.AUTH_CHANGED, refreshIfActive);
  events.on(EVENTS.PROFILE_CHANGED, refreshIfActive);
  events.on(EVENTS.EPOCHS_DELETED, refreshIfActive);
  events.on(EVENTS.TRACKS_UPDATED, refreshIfActive);
  events.on(EVENTS.TRACK_FILTER_CHANGED, refreshIfActive);

  return {
    toggle,
    isActive: () => active
  };
}
