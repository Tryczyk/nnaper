import { apiUrl } from '../../core/api.js';
import { formatRadarTime } from './live-helpers.js';
import { LIVE_LAYERS, removeLayerAndSource } from './live-layers-setup.js';

export function createWeatherRadarController({ map, state, isMapStyleReady, updateStatusPill }) {
  let radarTimeLabel = '';
  let radarFrames = [];
  let radarFrameIdx = 0;
  let radarMaxZoom = 7;
  let radarAnimTimer = null;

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
    if (btnRadarPlay) {
      btnRadarPlay.classList.remove('playing');
      btnRadarPlay.innerHTML = '&#9658;';
    }
  }

  function applyRadarFrame(index) {
    if (!state.radar || radarFrames.length === 0 || !isMapStyleReady()) return;
    const clamped = ((index % radarFrames.length) + radarFrames.length) % radarFrames.length;
    radarFrameIdx = clamped;
    const frame = radarFrames[clamped];
    if (!frame?.tile_url) return;

    radarTimeLabel = formatRadarTime(frame.time);
    if (radarSlider) {
      radarSlider.max = String(Math.max(0, radarFrames.length - 1));
      radarSlider.value = String(clamped);
    }
    if (radarTimeEl) radarTimeEl.textContent = radarTimeLabel;

    const cfg = LIVE_LAYERS.radar;
    const existingSrc = map.getSource(cfg.sourceId);
    if (existingSrc && typeof existingSrc.setTiles === 'function') {
      existingSrc.setTiles([frame.tile_url]);
    } else {
      removeLayerAndSource(map, cfg.layerId, cfg.sourceId);
      map.addSource(cfg.sourceId, { type: 'raster', tiles: [frame.tile_url], tileSize: 256, minzoom: 0, maxzoom: radarMaxZoom });
      const beforeLayer = map.getLayer('Drogi/Autostrady i ekspresówki') ? 'Drogi/Autostrady i ekspresówki' : undefined;
      map.addLayer({ id: cfg.layerId, type: 'raster', source: cfg.sourceId, paint: { 'raster-opacity': 0.58, 'raster-fade-duration': 0 } }, beforeLayer);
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
    }, 850);
  }

  async function fetchRadar(signal) {
    const res = await fetch(apiUrl('/api/live/radar'), { credentials: 'same-origin', signal });
    if (!res.ok) return;
    const data = await res.json();
    if (!state.radar) return;
    radarFrames = Array.isArray(data.frames) && data.frames.length > 0
      ? data.frames
      : (data.tile_url ? [{ time: data.latest_time, tile_url: data.tile_url }] : []);
    radarMaxZoom = Number(data.maxzoom) > 0 ? Number(data.maxzoom) : 7;
    if (radarFrames.length === 0) return;
    if (document.getElementById('live-center-panel')?.classList.contains('active')) {
      radarPlayer.classList.remove('hidden');
    }
    applyRadarFrame(radarFrames.length - 1);
  }

  function resetRadarOnDisable() {
    stopRadarAnimation();
    radarFrames = [];
    radarPlayer.classList.add('hidden');
    radarTimeLabel = '';
  }

  btnRadarPrev?.addEventListener('click', () => { stopRadarAnimation(); applyRadarFrame(radarFrameIdx - 1); });
  btnRadarNext?.addEventListener('click', () => { stopRadarAnimation(); applyRadarFrame(radarFrameIdx + 1); });
  btnRadarPlay?.addEventListener('click', toggleRadarPlay);
  radarSlider?.addEventListener('input', () => { stopRadarAnimation(); applyRadarFrame(Number(radarSlider.value)); });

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
