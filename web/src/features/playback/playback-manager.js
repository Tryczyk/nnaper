import { events, EVENTS } from '../../core/events.js';
import { createPlaybackHud } from './playback-hud.js';
import { createPlaybackMapLayers } from './playback-map-layers.js';
import { createPlaybackStream } from './playback-stream.js';
import { createPlaybackControls } from './playback-controls.js';

function collectPlaybackDom() {
  return {
    topBarEl: document.getElementById('playback-top-bar'),
    hudPanelEl: document.getElementById('playback-hud-panel'),
    bottomControlsEl: document.getElementById('playback-bottom-controls'),
    btnClosePlayback: document.getElementById('btn-close-playback'),
    selYear: document.getElementById('playback-sel-year'),
    selMonth: document.getElementById('playback-sel-month'),
    selDay: document.getElementById('playback-sel-day'),
    satViewSelect: document.getElementById('playback-sat-view'),
    hudTime: document.getElementById('playback-hud-time'),
    hudSpeed: document.getElementById('playback-hud-speed'),
    hudAltitude: document.getElementById('playback-hud-altitude'),
    hudDist: document.getElementById('playback-hud-dist'),
    hudAvgSpeed: document.getElementById('playback-hud-avg-speed'),
    hudUniqueKm: document.getElementById('playback-hud-unique-km'),
    hudMaxSpeed: document.getElementById('playback-hud-max-speed'),
    hudMaxAltitude: document.getElementById('playback-hud-max-altitude'),
    hudMaxG: document.getElementById('playback-hud-max-g'),
    hudMaxGxyz: document.getElementById('playback-hud-max-gxyz'),
    hudProgressInfo: document.getElementById('playback-hud-progress-info'),
    loadingBanner: document.getElementById('playback-loading-banner'),
    chkDropPoints: document.getElementById('chk-playback-drop-points'),
    hudGgCanvas: document.getElementById('playback-hud-gg-canvas'),
    gCircleWrapper: document.getElementById('g-circle-wrapper'),
    gTrackX: document.getElementById('g-track-x'),
    gFillX: document.getElementById('g-fill-x'),
    gCursorX: document.getElementById('g-cursor-x'),
    gTrackY: document.getElementById('g-track-y'),
    gFillY: document.getElementById('g-fill-y'),
    gCursorY: document.getElementById('g-cursor-y'),
    gTrackZ: document.getElementById('g-track-z'),
    gFillZ: document.getElementById('g-fill-z'),
    gCursorZ: document.getElementById('g-cursor-z'),
    slider: document.getElementById('playback-timeline-slider'),
    btnPlay: document.getElementById('btn-playback-play'),
    speedMultiplier: document.getElementById('playback-speed-multiplier'),
    chkFollow: document.getElementById('chk-playback-follow')
  };
}

export function initPlaybackManager(map, { getTrackBaseColor } = {}) {
  const dom = collectPlaybackDom();
  const state = {
    trackData: [],
    trackTimestamps: new Float64Array(0),
    availableDates: [],
    datesTree: null,
    currentIndex: 0,
    isPlaying: false,
    isPlaybackActive: false,
    isUserSeeking: false,
    cumDistKm: new Float64Array(0),
    cumSpeedSum: new Float64Array(0),
    cumUniqueKm: new Float64Array(0),
    virtualTime: 0,
    lastWallClockTime: 0,
    animFrameId: null,
    activeFetchController: null,
    seekAbortController: null,
    seekDebounceTimer: null,
    loadedDatesContextKey: null,
    dayCoordsCache: [],
    streamCoordsHistory: [],
    lastTrailUpdatedIndex: -1,
    lastTrailUpdateTime: 0,
    trailThrottleTimer: null,
    lastWheelScrollTime: 0,
    lastKnownPlaybackSats: [],
    isStreamMode: false,
    streamTotalCount: 0,
    streamWindowOffset: 0,
    streamFetchingNext: false,
    streamTrailBackfilling: false,
    currentLoadedDayStr: '',
    pendingTripSeek: null,
    chartStats: { maxLatG: 0, maxLonG: 0 },
    ggBgCanvas: null
  };

  const hud = createPlaybackHud(state, dom);
  let stream = null;
  const layers = createPlaybackMapLayers(state, dom, {
    map,
    getTrackBaseColor,
    hud,
    onBackfillNeeded: (idx) => stream?.ensureStreamTrailHistoryUpTo(idx)
  });

  function pausePlayback() {
    state.isPlaying = false;
    if (state.animFrameId) {
      cancelAnimationFrame(state.animFrameId);
      state.animFrameId = null;
    }
    if (dom.btnPlay) dom.btnPlay.textContent = 'Odtwarzaj';
    const pt = layers.getCurrentTrackPoint();
    if (pt) layers.updateSatellites(pt);
    layers.updatePlaybackTrail(true);
  }

  stream = createPlaybackStream(state, dom, { map, hud, layers, pausePlayback });
  const controls = createPlaybackControls(state, dom, { map, hud, layers, stream, pauseRef: { fn: pausePlayback } });

  dom.btnClosePlayback?.addEventListener('click', controls.closePlaybackMode);
  dom.btnPlay?.addEventListener('click', () => (state.isPlaying ? pausePlayback() : controls.startPlayback()));

  if (dom.slider) {
    dom.slider.addEventListener('mousedown', () => { state.isUserSeeking = true; });
    dom.slider.addEventListener('touchstart', () => { state.isUserSeeking = true; }, { passive: true });
    dom.slider.addEventListener('input', (e) => {
      state.isUserSeeking = true;
      pausePlayback();
      state.currentIndex = parseInt(e.target.value, 10) || 0;
      if (!state.isStreamMode) {
        if (state.trackData[state.currentIndex]) {
          state.virtualTime = state.trackTimestamps[state.currentIndex] || 0;
          layers.renderCarAt(state.currentIndex, true);
          layers.updatePlaybackTrail(true);
        }
      } else {
        const localIdx = state.currentIndex - state.streamWindowOffset;
        if (localIdx >= 0 && localIdx < state.trackData.length) {
          state.virtualTime = state.trackTimestamps[localIdx] || 0;
          layers.renderCarAt(localIdx, true);
          layers.updatePlaybackTrail(true);
        } else {
          if (state.seekDebounceTimer) clearTimeout(state.seekDebounceTimer);
          const targetIdx = state.currentIndex;
          state.seekDebounceTimer = setTimeout(() => stream.seekStreamBufferTo(targetIdx), 120);
        }
      }
    });
    const endSeek = () => { state.isUserSeeking = false; layers.updatePlaybackTrail(true); };
    dom.slider.addEventListener('change', endSeek);
    dom.slider.addEventListener('mouseup', endSeek);
    dom.slider.addEventListener('touchend', endSeek);
  }

  dom.selYear?.addEventListener('change', () => {
    controls.updatePlaybackMonths();
    const d = controls.getSelectedPlaybackDay();
    if (d) stream.loadTrackForDay(d);
  });
  dom.selMonth?.addEventListener('change', () => {
    controls.updatePlaybackDays();
    const d = controls.getSelectedPlaybackDay();
    if (d) stream.loadTrackForDay(d);
  });
  dom.selDay?.addEventListener('change', () => {
    const d = controls.getSelectedPlaybackDay();
    if (d) stream.loadTrackForDay(d);
  });

  if (dom.speedMultiplier) {
    const onSpeedChange = () => {
      state.lastWallClockTime = performance.now();
      const lIdx = layers.getLocalIndex();
      if (lIdx >= 0 && lIdx < state.trackTimestamps.length && !Number.isNaN(state.trackTimestamps[lIdx])) {
        state.virtualTime = state.trackTimestamps[lIdx];
      }
    };
    dom.speedMultiplier.addEventListener('input', onSpeedChange);
    dom.speedMultiplier.addEventListener('change', onSpeedChange);
  }

  dom.satViewSelect?.addEventListener('change', () => {
    const pt = layers.getCurrentTrackPoint();
    if (pt) layers.updateSatellites(pt);
  });

  document.getElementById('btn-toggle-hud')?.addEventListener('click', (e) => {
    if (!dom.hudPanelEl) return;
    dom.hudPanelEl.classList.toggle('hud-collapsed');
    e.currentTarget.textContent = dom.hudPanelEl.classList.contains('hud-collapsed') ? '▸' : '▾';
  });

  document.getElementById('btn-playback-export-day')?.addEventListener('click', () => {
    const curDay = controls.getSelectedPlaybackDay();
    if (!curDay || curDay === '0') events.emit(EVENTS.EXPORT_OPEN, { scope: 'all' });
    else if (/^\d{4}$/.test(curDay)) events.emit(EVENTS.EXPORT_OPEN, { scope: 'year', year: curDay });
    else if (/^\d{4}-\d{2}$/.test(curDay)) {
      const [y, m] = curDay.split('-');
      events.emit(EVENTS.EXPORT_OPEN, { scope: 'month', year: y, month: m });
    } else {
      events.emit(EVENTS.EXPORT_OPEN, { scope: 'day', day: curDay });
    }
  });

  dom.chkDropPoints?.addEventListener('change', () => {
    if (!dom.chkDropPoints.checked) {
      map.getSource('playback-trail-source')?.setData({ type: 'FeatureCollection', features: [] });
      state.lastTrailUpdatedIndex = -1;
    } else {
      layers.ensurePlaybackTrailLayers();
      layers.updatePlaybackTrail(true);
    }
  });

  dom.chkFollow?.addEventListener('change', () => {
    if (dom.chkFollow.checked) {
      map.scrollZoom?.enable({ around: 'center' });
      if (layers.getCurrentTrackPoint()) layers.renderCarAt(layers.getLocalIndex(), true);
    } else {
      map.scrollZoom?.enable();
    }
  });

  dom.bottomControlsEl?.addEventListener('wheel', (e) => {
    if (e.target.tagName === 'SELECT' || e.target.type === 'range') return;
    if (!state.isPlaybackActive) return;
    state.lastWheelScrollTime = performance.now();
    const targetZoom = Math.min(map.getMaxZoom(), Math.max(map.getMinZoom(), map.getZoom() + (e.deltaY < 0 ? 0.35 : -0.35)));
    map.easeTo({ zoom: targetZoom, duration: 200 });
    e.preventDefault();
  }, { passive: false });

  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && state.isPlaybackActive) {
      e.preventDefault();
      controls.closePlaybackMode();
    }
  });

  const resetAndReload = () => {
    state.availableDates = [];
    state.datesTree = null;
    state.loadedDatesContextKey = null;
    if (state.isPlaybackActive) controls.loadDates();
  };

  events.on(EVENTS.PLAYBACK_OPEN, controls.openPlaybackMode);
  events.on(EVENTS.PLAYBACK_CLOSE, controls.closePlaybackMode);
  events.on(EVENTS.AUTH_CHANGED, resetAndReload);
  events.on(EVENTS.PROFILE_CHANGED, resetAndReload);
  events.on(EVENTS.TRACKS_UPDATED, resetAndReload);

  const params = new URLSearchParams(window.location.search);
  if (params.get('mode') === 'playback' || params.get('playback') === '1') {
    controls.openPlaybackMode();
  }

  return {
    openPlaybackMode: controls.openPlaybackMode,
    closePlaybackMode: controls.closePlaybackMode,
    getSelectedPlaybackDay: controls.getSelectedPlaybackDay
  };
}
