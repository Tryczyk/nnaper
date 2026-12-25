import { absoluteApiUrl, apiJson } from '../core/api.js';
import { showToast } from '../core/dom.js';
import { events, EVENTS } from '../core/events.js';
import { getActiveProfileId, isAuthenticated } from '../features/auth/session.js';
import { applySavedStyleToLayer } from './layer-config.js';

const FOG_SOURCE_ID = 'nnaper-fog-source';
const FOG_FILL_LAYER_ID = 'nnaper-fog-fill-layer';
const FOG_EDGE_LAYER_ID = 'nnaper-fog-edge-layer';
const MAX_FOG_DAY_TOKENS = 360;

export function createFogOfWarController(map, { getActiveSelectedDays } = {}) {
  let active = false;
  let version = Date.now();
  let refreshTimer = null;
  let statsAbort = null;

  function resolveDaysParam() {
    const selectedDays = typeof getActiveSelectedDays === 'function' ? getActiveSelectedDays() : [];
    if (!Array.isArray(selectedDays) || selectedDays.length === 0 || selectedDays.length > MAX_FOG_DAY_TOKENS) {
      return 'all';
    }
    return selectedDays.join(',');
  }

  function buildFogQueryParams() {
    const profileId = getActiveProfileId();
    const params = new URLSearchParams({
      days: resolveDaysParam(),
      v: String(version)
    });
    if (profileId) params.set('profile_id', profileId);
    return params;
  }

  function buildFogUrl() {
    return `${absoluteApiUrl('/api/fog/tiles/{z}/{x}/{y}.pbf')}?${buildFogQueryParams().toString()}`;
  }

  function renderStatsUI(text, visible) {
    const el = document.getElementById('fog-discovery-stats');
    if (!el) return;
    el.style.display = visible ? 'block' : 'none';
    el.textContent = text || '';
  }

  async function refreshFogStats() {
    if (!active || !isAuthenticated()) {
      renderStatsUI('', false);
      return;
    }
    if (statsAbort) {
      try { statsAbort.abort(); } catch {}
    }
    statsAbort = new AbortController();
    renderStatsUI('Obliczanie odkrytego obszaru...', true);
    try {
      const data = await apiJson(`/api/fog/stats?${buildFogQueryParams().toString()}`, {
        method: 'GET',
        signal: statsAbort.signal,
        timeoutMs: 45000,
        skipAuthEvent: true
      });
      if (!active) return;
      const total = Number(data?.total_area_km2 || 0).toFixed(2);
      const route = Number(data?.route_area_km2 || 0).toFixed(2);
      const enclosed = Number(data?.enclosed_area_km2 || 0).toFixed(2);
      renderStatsUI(`Odkryto: ${total} km² (trasy: ${route} km² • okrążenia: ${enclosed} km²)`, true);
    } catch (err) {
      if (err?.name !== 'AbortError') {
        renderStatsUI('', false);
      }
    }
  }

  function getInsertBeforeLayerId() {
    return undefined;
  }

  function applyLayer() {
    if (!map || !active) return;
    const fogUrl = buildFogUrl();
    const existingSrc = map.getSource(FOG_SOURCE_ID);
    if (existingSrc && typeof existingSrc.setTiles === 'function') {
      existingSrc.setTiles([fogUrl]);
    } else {
      for (const lid of [FOG_EDGE_LAYER_ID, FOG_FILL_LAYER_ID]) {
        if (map.getLayer(lid)) {
          try { map.removeLayer(lid); } catch {}
        }
      }
      if (map.getSource(FOG_SOURCE_ID)) {
        try { map.removeSource(FOG_SOURCE_ID); } catch {}
      }
      map.addSource(FOG_SOURCE_ID, {
        type: 'vector',
        tiles: [fogUrl],
        minzoom: 0,
        maxzoom: 16
      });
    }

    const beforeId = getInsertBeforeLayerId();
    if (!map.getLayer(FOG_FILL_LAYER_ID)) {
      map.addLayer(
        {
          id: FOG_FILL_LAYER_ID,
          type: 'fill',
          source: FOG_SOURCE_ID,
          'source-layer': 'fog',
          paint: {
            'fill-color': '#060b17',
            'fill-opacity': 1.0,
            'fill-antialias': false
          }
        },
        beforeId
      );
      applySavedStyleToLayer(map, FOG_FILL_LAYER_ID);
    } else {
      map.setLayoutProperty(FOG_FILL_LAYER_ID, 'visibility', 'visible');
    }

    if (!map.getLayer(FOG_EDGE_LAYER_ID)) {
      map.addLayer(
        {
          id: FOG_EDGE_LAYER_ID,
          type: 'line',
          source: FOG_SOURCE_ID,
          'source-layer': 'fog',
          paint: {
            'line-color': '#38bdf8',
            'line-opacity': ['interpolate', ['linear'], ['zoom'], 6, 0.16, 12, 0.30, 16, 0.44],
            'line-width': ['interpolate', ['linear'], ['zoom'], 6, 0.6, 13, 1.1, 16, 1.5]
          }
        },
        beforeId
      );
      applySavedStyleToLayer(map, FOG_FILL_LAYER_ID);
    } else {
      map.setLayoutProperty(FOG_EDGE_LAYER_ID, 'visibility', 'visible');
    }
  }

  function syncButtonUI() {
    const btn = document.getElementById('btn-toggle-fog');
    if (btn) {
      btn.classList.toggle('active', active);
      btn.setAttribute('aria-pressed', active ? 'true' : 'false');
    }
  }

  function toggle(forceState) {
    const nextState = typeof forceState === 'boolean' ? forceState : !active;
    if (nextState && !isAuthenticated()) {
      active = false;
      syncButtonUI();
      renderStatsUI('', false);
      showToast('Zaloguj się, aby włączyć warstwę Mgła wojny.');
      return;
    }

    active = nextState;
    version = Date.now();
    syncButtonUI();

    if (!map) return;

    if (!active) {
      if (statsAbort) {
        try { statsAbort.abort(); } catch {}
      }
      renderStatsUI('', false);
      for (const lid of [FOG_FILL_LAYER_ID, FOG_EDGE_LAYER_ID]) {
        if (map.getLayer(lid)) {
          map.setLayoutProperty(lid, 'visibility', 'none');
        }
      }
      return;
    }
    applyLayer();
    refreshFogStats();
  }

  const btn = document.getElementById('btn-toggle-fog');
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
    }, 60);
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
