import { absoluteApiUrl } from '../core/api.js';
import { showToast } from '../core/dom.js';
import { events, EVENTS } from '../core/events.js';
import { getActiveProfileId, isAuthenticated } from '../features/auth/session.js';
import { hasCityBuildings } from './basemap-state.js';
import { applySavedStyleToLayer } from './layer-config.js';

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
      filter_stops: 'false',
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

    // W mieście 3D nazwy ulic leżą pod budynkami, a mapa ciepła ma zostać nad nimi.
    const anchor = hasCityBuildings() ? 'Granice i Etykiety/Miejscowości' : 'Granice i Etykiety/Nazwy ulic';
    const beforeLabelLayer = map.getLayer(anchor) ? anchor : undefined;

    if (!map.getLayer('nnaper-heatmap-raster-layer')) {
      map.addLayer(
        {
          id: 'nnaper-heatmap-raster-layer',
          type: 'raster',
          source: 'nnaper-heatmap-raster-source',
          paint: {
            'raster-opacity': 0.9,
            'raster-resampling': 'linear',
            'raster-fade-duration': 150
          }
        },
        beforeLabelLayer
      );
      applySavedStyleToLayer(map, 'nnaper-heatmap-raster-layer');
    } else {
      map.setLayoutProperty('nnaper-heatmap-raster-layer', 'visibility', 'visible');
      map.setPaintProperty('nnaper-heatmap-raster-layer', 'raster-opacity', 0.9);
      if (beforeLabelLayer) {
        try { map.moveLayer('nnaper-heatmap-raster-layer', beforeLabelLayer); } catch {}
      }
    }
  }

  function toggle(forceState) {
    const nextState = typeof forceState === 'boolean' ? forceState : !active;
    if (nextState && !isAuthenticated()) {
      showToast('Zaloguj się, aby wyświetlić heatmapę swoich tras.');
      active = false;
      const btn = document.getElementById('btn-toggle-heatmap');
      if (btn) {
        btn.classList.remove('active');
        btn.setAttribute('aria-pressed', 'false');
      }
      return;
    }

    active = nextState;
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
    if (!isAuthenticated()) {
      toggle(false);
      return;
    }
    clearTimeout(refreshTimer);
    refreshTimer = setTimeout(() => {
      if (active) toggle(true);
    }, 50);
  };

  map?.on?.('style.load', () => {
    if (active) applyLayers();
  });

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
