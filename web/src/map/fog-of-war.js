import { absoluteApiUrl } from '../core/api.js';
import { showToast } from '../core/dom.js';
import { events, EVENTS } from '../core/events.js';
import { getActiveProfileId, isAuthenticated } from '../features/auth/session.js';

export function createFogOfWarController(map, { getActiveSelectedDays } = {}) {
  let active = false;
  let version = Date.now();
  let refreshTimer = null;

  function buildFogUrl() {
    const profileId = getActiveProfileId();
    const selectedDays = typeof getActiveSelectedDays === 'function' ? getActiveSelectedDays() : [];
    const daysParam = Array.isArray(selectedDays) && selectedDays.length > 0 ? selectedDays.join(',') : 'all';
    const params = new URLSearchParams({
      days: daysParam,
      v: String(version)
    });
    if (profileId) params.set('profile_id', profileId);
    return `${absoluteApiUrl('/api/fog/tiles/{z}/{x}/{y}.png')}?${params.toString()}`;
  }

  function applyLayer() {
    if (!map || !active) return;
    const fogUrl = buildFogUrl();
    const existingSrc = map.getSource('nnaper-fog-raster-source');
    if (existingSrc && typeof existingSrc.setTiles === 'function') {
      existingSrc.setTiles([fogUrl]);
    } else {
      if (map.getLayer('nnaper-fog-raster-layer')) {
        try { map.removeLayer('nnaper-fog-raster-layer'); } catch {}
      }
      if (map.getSource('nnaper-fog-raster-source')) {
        try { map.removeSource('nnaper-fog-raster-source'); } catch {}
      }
      map.addSource('nnaper-fog-raster-source', {
        type: 'raster',
        tiles: [fogUrl],
        tileSize: 256,
        minzoom: 0,
        maxzoom: 18
      });
    }

    if (!map.getLayer('nnaper-fog-raster-layer')) {
      map.addLayer({
        id: 'nnaper-fog-raster-layer',
        type: 'raster',
        source: 'nnaper-fog-raster-source',
        paint: {
          'raster-opacity': 0.92,
          'raster-resampling': 'linear',
          'raster-fade-duration': 120
        }
      });
    } else {
      map.setLayoutProperty('nnaper-fog-raster-layer', 'visibility', 'visible');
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
      showToast('Zaloguj się, aby włączyć warstwę Mgła wojny.');
      return;
    }

    active = nextState;
    version = Date.now();
    syncButtonUI();

    if (!map) return;

    if (!active) {
      if (map.getLayer('nnaper-fog-raster-layer')) {
        map.setLayoutProperty('nnaper-fog-raster-layer', 'visibility', 'none');
      }
      return;
    }
    applyLayer();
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
