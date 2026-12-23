import { apiUrl } from '../../core/api.js';
import { formatRadarTime } from './live-helpers.js';
import { LIVE_LAYERS, removeLayerAndSource } from './live-layers-setup.js';

export function createWeatherRadarController({ map, state, isMapStyleReady, updateStatusPill }) {
  let radarTimeLabel = '';
  let radarFrames = [];
  let radarFrameIdx = 0;
  let radarMaxZoom = 7;
  let radarTileSize = 512;
  let radarAnimTimer = null;
  let sliderDebounceTimer = null;
  const mountedFrameIds = new Map(); // tile_url -> { sourceId, layerId }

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

  function stopRadarAnimation() {
    if (radarAnimTimer) {
      clearInterval(radarAnimTimer);
      radarAnimTimer = null;
    }
    if (sliderDebounceTimer) {
      clearTimeout(sliderDebounceTimer);
      sliderDebounceTimer = null;
    }
    if (btnRadarPlay) {
      btnRadarPlay.classList.remove('playing');
      btnRadarPlay.innerHTML = '&#9658;';
    }
  }

  function clearMountedRadarFrames() {
    const cfg = LIVE_LAYERS.radar;
    removeLayerAndSource(map, cfg.layerId, cfg.sourceId);
    for (const { layerId, sourceId } of mountedFrameIds.values()) {
      removeLayerAndSource(map, layerId, sourceId);
    }
    mountedFrameIds.clear();
  }

  function ensureFrameLayer(frame, idx) {
    const existing = mountedFrameIds.get(frame.tile_url);
    if (existing && map.getLayer(existing.layerId) && map.getSource(existing.sourceId)) {
      return existing;
    }
    const suffix = `${frame.time || idx}`;
    const sourceId = `${LIVE_LAYERS.radar.sourceId}-${suffix}`;
    const layerId = `${LIVE_LAYERS.radar.layerId}-${suffix}`;
    removeLayerAndSource(map, layerId, sourceId);
    map.addSource(sourceId, {
      type: 'raster',
      tiles: [frame.tile_url],
      tileSize: radarTileSize,
      minzoom: 0,
      maxzoom: radarMaxZoom
    });
    const beforeLayer = map.getLayer('Drogi/Autostrady i ekspresówki') ? 'Drogi/Autostrady i ekspresówki' : undefined;
    map.addLayer(
      {
        id: layerId,
        type: 'raster',
        source: sourceId,
        paint: { 'raster-opacity': 0, 'raster-fade-duration': 0 }
      },
      beforeLayer
    );
    const entry = { sourceId, layerId };
    mountedFrameIds.set(frame.tile_url, entry);
    return entry;
  }

  function formatFrameLabel(frame, idx) {
    const base = formatRadarTime(frame.time);
    if (radarFrames.length <= 1 || idx === radarFrames.length - 1) return base;
    const latestTime = Number(radarFrames[radarFrames.length - 1]?.time || 0);
    const curTime = Number(frame.time || 0);
    if (latestTime > curTime) {
      const diffMin = Math.round((latestTime - curTime) / 60);
      if (diffMin >= 60) {
        const h = Math.floor(diffMin / 60);
        const m = diffMin % 60;
        return `${base} (-${h}h${m > 0 ? `${m}m` : ''})`;
      }
      if (diffMin > 0) return `${base} (-${diffMin}m)`;
    }
    return base;
  }

  function applyRadarFrame(index) {
    if (!state.radar || radarFrames.length === 0 || !isMapStyleReady()) return;
    const clamped = ((index % radarFrames.length) + radarFrames.length) % radarFrames.length;
    radarFrameIdx = clamped;
    const frame = radarFrames[clamped];
    if (!frame?.tile_url) return;

    radarTimeLabel = formatFrameLabel(frame, clamped);
    if (radarSlider) {
      radarSlider.max = String(Math.max(0, radarFrames.length - 1));
      radarSlider.value = String(clamped);
    }
    if (radarTimeEl) radarTimeEl.textContent = radarTimeLabel;

    const activeEntry = ensureFrameLayer(frame, clamped);
    for (const [url, entry] of mountedFrameIds.entries()) {
      if (!map.getLayer(entry.layerId)) continue;
      const targetOpacity = url === frame.tile_url ? 0.58 : 0;
      try {
        map.setPaintProperty(entry.layerId, 'raster-opacity', targetOpacity);
      } catch {}
    }
    // Keep active frame layer visible even if map style reloaded
    if (map.getLayer(activeEntry.layerId)) {
      try { map.setPaintProperty(activeEntry.layerId, 'raster-opacity', 0.58); } catch {}
    }
    updateStatusPill();
  }

  function toggleRadarPlay() {
    if (radarAnimTimer) { stopRadarAnimation(); return; }
    if (radarFrames.length < 2) return;
    btnRadarPlay?.classList.add('playing');
    if (btnRadarPlay) btnRadarPlay.innerHTML = '&#10074;&#10074;';
    radarAnimTimer = setInterval(() => {
      if (!state.radar || radarFrames.length < 2) { stopRadarAnimation(); return; }
      applyRadarFrame(radarFrameIdx + 1);
    }, 950);
  }

  async function fetchRadar(signal) {
    const res = await fetch(apiUrl('/api/live/radar'), { credentials: 'same-origin', signal });
    if (!res.ok) return;
    const data = await res.json();
    if (!state.radar) return;
    const fallbackUrl = data.latest_tile_url || data.tile_url || '';
    const nextFrames = Array.isArray(data.frames) && data.frames.length > 0
      ? data.frames.filter((f) => f && typeof f.tile_url === 'string' && f.tile_url.length > 0)
      : (fallbackUrl ? [{ time: data.latest_time, tile_url: fallbackUrl }] : []);
    radarMaxZoom = Math.min(7, Number(data.maxzoom) > 0 ? Number(data.maxzoom) : 7);
    radarTileSize = Number(data.tile_size) > 0 ? Number(data.tile_size) : 512;
    if (nextFrames.length === 0) return;

    // Prune stale frame layers no longer returned by RainViewer
    const nextUrls = new Set(nextFrames.map((f) => f.tile_url));
    for (const [url, entry] of Array.from(mountedFrameIds.entries())) {
      if (!nextUrls.has(url)) {
        removeLayerAndSource(map, entry.layerId, entry.sourceId);
        mountedFrameIds.delete(url);
      }
    }

    radarFrames = nextFrames;
    const hasHistory = radarFrames.length >= 2;
    if (btnRadarPrev) btnRadarPrev.hidden = !hasHistory;
    if (btnRadarPlay) btnRadarPlay.hidden = !hasHistory;
    if (btnRadarNext) btnRadarNext.hidden = !hasHistory;
    if (radarSlider) radarSlider.hidden = !hasHistory;

    if (document.getElementById('live-center-panel')?.classList.contains('active')) {
      radarPlayer.classList.remove('hidden');
    }
    applyRadarFrame(radarFrames.length - 1);
  }

  function resetRadarOnDisable() {
    stopRadarAnimation();
    clearMountedRadarFrames();
    radarFrames = [];
    radarPlayer.classList.add('hidden');
    radarTimeLabel = '';
  }

  btnRadarPrev?.addEventListener('click', () => { stopRadarAnimation(); applyRadarFrame(radarFrameIdx - 1); });
  btnRadarNext?.addEventListener('click', () => { stopRadarAnimation(); applyRadarFrame(radarFrameIdx + 1); });
  btnRadarPlay?.addEventListener('click', toggleRadarPlay);
  radarSlider?.addEventListener('input', () => {
    stopRadarAnimation();
    const targetIdx = Number(radarSlider.value);
    const frame = radarFrames[targetIdx];
    if (frame && radarTimeEl) radarTimeEl.textContent = formatFrameLabel(frame, targetIdx);
    sliderDebounceTimer = setTimeout(() => {
      sliderDebounceTimer = null;
      applyRadarFrame(targetIdx);
    }, 120);
  });

  return {
    fetchRadar,
    resetRadarOnDisable,
    stopRadarAnimation,
    setPlayerVisible: (visible) => {
      if (!visible) {
        stopRadarAnimation();
        radarPlayer.classList.add('hidden');
      } else if (state.radar && radarFrames.length > 0) {
        radarPlayer.classList.remove('hidden');
      }
    },
    getTimeLabel: () => radarTimeLabel
  };
}
