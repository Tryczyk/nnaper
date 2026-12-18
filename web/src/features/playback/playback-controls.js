import { apiJson } from '../../core/api.js';
import { events, EVENTS } from '../../core/events.js';
import { MONTH_NAMES, sanitizeDatesTree } from '../../core/geo.js';
import { getActiveProfileId, getCurrentUser, isAuthenticated } from '../auth/session.js';
import { getStoredConfig } from '../../map/layer-config.js';
import { clearSatelliteLayers, ensureSatelliteLayers } from '../../map/satellites.js';

export function createPlaybackControls(state, dom, { map, hud, layers, stream, pauseRef }) {
  function getSelectedPlaybackDay() {
    if (!dom.selYear || !dom.selMonth || !dom.selDay || !dom.selYear.value) return '';
    const y = dom.selYear.value.trim();
    if (y === '0' || y === 'all') return '0';
    const m = (dom.selMonth.value || '0').trim().padStart(2, '0');
    if (m === '00' || m === '0' || m === 'all') return y;
    const d = (dom.selDay.value || '0').trim().padStart(2, '0');
    if (d === '00' || d === '0' || d === 'all') return `${y}-${m}`;
    if (/^\d{4}$/.test(y) && /^\d{2}$/.test(m) && /^\d{2}$/.test(d)) return `${y}-${m}-${d}`;
    return '';
  }

  function updatePlaybackDays(preselectDay = null) {
    if (!dom.selYear || !dom.selMonth || !dom.selDay || !state.datesTree) return;
    const y = dom.selYear.value;
    const m = dom.selMonth.value;
    if (y === '0' || m === '0') {
      dom.selDay.innerHTML = '<option value="0">Wszystkie dni - cały miesiąc</option>';
      dom.selDay.disabled = true;
      return;
    }
    dom.selDay.disabled = false;
    const days = y && m && state.datesTree[y]?.[m] ? [...state.datesTree[y][m]].sort().reverse() : [];
    dom.selDay.innerHTML = days.length ? '' : '<option value="">Brak dni</option>';
    if (days.length > 0) {
      const allOpt = document.createElement('option');
      allOpt.value = '0';
      allOpt.textContent = 'Wszystkie dni - cały miesiąc';
      dom.selDay.appendChild(allOpt);
    }
    days.forEach((d) => {
      const opt = document.createElement('option');
      opt.value = d;
      opt.textContent = d;
      dom.selDay.appendChild(opt);
    });
    if (preselectDay === '0') dom.selDay.value = '0';
    else if (preselectDay && days.includes(String(preselectDay).padStart(2, '0'))) dom.selDay.value = String(preselectDay).padStart(2, '0');
    else if (days.length > 0) dom.selDay.value = days[0];
  }

  function updatePlaybackMonths(preselectMonth = null, preselectDay = null) {
    if (!dom.selYear || !dom.selMonth || !state.datesTree) return;
    const y = dom.selYear.value;
    if (y === '0') {
      dom.selMonth.innerHTML = '<option value="0">Wszystkie miesiące - cały rok</option>';
      dom.selMonth.disabled = true;
      updatePlaybackDays(preselectDay);
      return;
    }
    dom.selMonth.disabled = false;
    const months = y && state.datesTree[y] ? Object.keys(state.datesTree[y]).sort().reverse() : [];
    dom.selMonth.innerHTML = months.length ? '' : '<option value="">Brak</option>';
    if (months.length > 0) {
      const allOpt = document.createElement('option');
      allOpt.value = '0';
      allOpt.textContent = 'Wszystkie miesiące - cały rok';
      dom.selMonth.appendChild(allOpt);
    }
    months.forEach((m) => {
      const opt = document.createElement('option');
      opt.value = m;
      opt.textContent = `${m} - ${MONTH_NAMES[m] || m}`;
      dom.selMonth.appendChild(opt);
    });
    if (preselectMonth === '0') dom.selMonth.value = '0';
    else if (preselectMonth && months.includes(String(preselectMonth).padStart(2, '0'))) dom.selMonth.value = String(preselectMonth).padStart(2, '0');
    else if (months.length > 0) dom.selMonth.value = months[0];
    updatePlaybackDays(preselectDay);
  }

  function updatePlaybackYears(preselectYear = null, preselectMonth = null, preselectDay = null) {
    if (!dom.selYear || !state.datesTree) return;
    const years = Object.keys(state.datesTree).sort().reverse();
    dom.selYear.innerHTML = years.length ? '' : '<option value="">Brak lat</option>';
    if (years.length > 0) {
      const allOpt = document.createElement('option');
      allOpt.value = '0';
      allOpt.textContent = 'Cała historia';
      dom.selYear.appendChild(allOpt);
    }
    years.forEach((y) => {
      const opt = document.createElement('option');
      opt.value = y;
      opt.textContent = y;
      dom.selYear.appendChild(opt);
    });
    if (preselectYear === '0') dom.selYear.value = '0';
    else if (preselectYear && years.includes(String(preselectYear))) dom.selYear.value = String(preselectYear);
    else if (years.length > 0) dom.selYear.value = years[0];
    updatePlaybackMonths(preselectMonth, preselectDay);
  }

  async function loadDates() {
    if (!isAuthenticated()) {
      state.datesTree = {};
      state.availableDates = [];
      if (dom.selYear) dom.selYear.innerHTML = '<option value="">--</option>';
      if (dom.selMonth) dom.selMonth.innerHTML = '<option value="">--</option>';
      if (dom.selDay) dom.selDay.innerHTML = '<option value="">Wymagane logowanie</option>';
      if (dom.hudProgressInfo) dom.hudProgressInfo.textContent = 'Zaloguj się w prawym panelu, aby odtworzyć trasy';
      return;
    }

    if (dom.hudProgressInfo) dom.hudProgressInfo.textContent = 'Pobieranie listy dat...';
    const profileId = getActiveProfileId();
    const params = new URLSearchParams();
    if (profileId) params.set('profile_id', profileId);
    const fetchCtrl = new AbortController();
    const timeout = setTimeout(() => fetchCtrl.abort(), 15000);
    try {
      const rawTree = await apiJson(`/api/dates-tree${params.toString() ? `?${params.toString()}` : ''}`, {
        method: 'GET',
        cache: 'no-store',
        signal: fetchCtrl.signal
      });
      const cleanTree = sanitizeDatesTree(rawTree);
      state.datesTree = cleanTree;
      state.availableDates = [];
      Object.keys(cleanTree).forEach((y) => {
        Object.keys(cleanTree[y]).forEach((m) => {
          cleanTree[y][m].forEach((d) => state.availableDates.push(`${y}-${m}-${d}`));
        });
      });
      state.availableDates = Array.from(new Set(state.availableDates)).sort().reverse();
      state.loadedDatesContextKey = `${getCurrentUser()?.user_id || ''}:${profileId}`;

      if (state.availableDates.length === 0) {
        if (dom.selYear) dom.selYear.innerHTML = '<option value="">Brak</option>';
        if (dom.selMonth) dom.selMonth.innerHTML = '<option value="">Brak</option>';
        if (dom.selDay) dom.selDay.innerHTML = '<option value="">Brak tras</option>';
        if (dom.hudProgressInfo) dom.hudProgressInfo.textContent = 'Brak zarejestrowanych tras dla tego profilu';
        return;
      }

      const urlDay = new URLSearchParams(window.location.search).get('day');
      const requestedDay = state.pendingTripSeek?.day || urlDay;
      const defaultDay = requestedDay && state.availableDates.includes(requestedDay) ? requestedDay : state.availableDates[0];
      const [initY, initM, initD] = defaultDay.split('-');
      updatePlaybackYears(initY, initM, initD);
      await stream.loadTrackForDay(defaultDay);
    } catch (e) {
      if (dom.hudProgressInfo) {
        dom.hudProgressInfo.textContent = e.name === 'AbortError' ? 'Przekroczono limit czasu połączenia z serwerem' : `Błąd API: ${e.message}`;
      }
    } finally {
      clearTimeout(timeout);
    }
  }

  function playbackLoop(now) {
    if (!state.isPlaying) return;
    const deltaWall = Math.min(250, now - state.lastWallClockTime);
    state.lastWallClockTime = now;

    const parsedMult = dom.speedMultiplier ? parseFloat(dom.speedMultiplier.value) : 60;
    const mult = !Number.isNaN(parsedMult) && parsedMult > 0 ? parsedMult : 60;
    state.virtualTime += deltaWall * mult;

    let localIdx = layers.getLocalIndex();
    let advanced = false;

    while (localIdx < state.trackData.length - 1) {
      const nextPtTime = state.trackTimestamps[localIdx + 1];
      const currPtTime = state.trackTimestamps[localIdx];
      if (!Number.isNaN(nextPtTime) && !Number.isNaN(currPtTime) && (nextPtTime - currPtTime) > 5 * 60 * 1000 && state.virtualTime < nextPtTime) {
        state.virtualTime = nextPtTime;
      }
      if (!Number.isNaN(nextPtTime) && state.virtualTime >= nextPtTime) {
        localIdx++;
        state.currentIndex++;
        advanced = true;
      } else {
        break;
      }
    }

    if (advanced && localIdx >= 0 && localIdx < state.trackData.length) {
      layers.renderCarAt(localIdx);
    }

    if (state.isStreamMode && !state.streamFetchingNext) {
      const remaining = (state.streamWindowOffset + state.trackData.length) - state.currentIndex;
      if (remaining < 1500 && (state.streamWindowOffset + state.trackData.length) < state.streamTotalCount) {
        stream.fetchNextStreamChunk();
      }
    }

    const maxGlobal = state.isStreamMode ? state.streamTotalCount - 1 : state.trackData.length - 1;
    if (state.currentIndex >= maxGlobal) {
      pauseRef.fn();
      if (dom.hudProgressInfo) {
        dom.hudProgressInfo.textContent = `Koniec trasy (${state.isStreamMode ? state.streamTotalCount : state.trackData.length} epok)`;
      }
      return;
    }

    state.animFrameId = requestAnimationFrame(playbackLoop);
  }

  async function startPlayback() {
    if (!state.trackData.length) return;
    const maxGlobal = state.isStreamMode ? state.streamTotalCount - 1 : state.trackData.length - 1;
    if (state.currentIndex >= maxGlobal) {
      if (state.isStreamMode) {
        await stream.seekStreamBufferTo(0);
      } else {
        state.currentIndex = 0;
        state.virtualTime = state.trackTimestamps[0] || 0;
        layers.renderCarAt(0, true);
      }
    }
    state.isPlaying = true;
    state.lastWallClockTime = performance.now();
    if (dom.btnPlay) dom.btnPlay.textContent = 'Pauza';
    state.animFrameId = requestAnimationFrame(playbackLoop);
  }

  function updatePlaybackButtonState(active) {
    document.querySelectorAll('#btn-open-playback, .btn-trigger-playback').forEach((btn) => {
      const span = btn.querySelector('span');
      if (span) span.textContent = active ? 'Zakończ replay' : 'Replay trasy';
      else btn.textContent = active ? 'Zakończ replay' : 'Replay trasy';
      btn.classList.toggle('playback-active', active);
    });
  }

  function openPlaybackMode(opts = {}) {
    if (opts && typeof opts === 'object' && opts.day) {
      state.pendingTripSeek = { day: opts.day, startTime: opts.startTime || '' };
    }
    if (state.isPlaybackActive) {
      if (state.pendingTripSeek?.day) {
        const [y, m, d] = state.pendingTripSeek.day.split('-');
        if (y && m && d) updatePlaybackYears(y, m, d);
        stream.loadTrackForDay(state.pendingTripSeek.day);
      }
      return;
    }
    state.isPlaybackActive = true;

    events.emit(EVENTS.MENU_COLLAPSE_RIGHT);
    events.emit(EVENTS.MENU_COLLAPSE_LEFT);
    events.emit(EVENTS.ROUTE_CLOSE);
    updatePlaybackButtonState(true);

    document.body.classList.add('playback-mode');
    if (dom.topBarEl) dom.topBarEl.style.display = 'flex';
    if (dom.hudPanelEl) {
      dom.hudPanelEl.style.display = 'flex';
      dom.hudPanelEl.classList.remove('hud-collapsed');
      const btnToggleHud = document.getElementById('btn-toggle-hud');
      if (btnToggleHud) btnToggleHud.textContent = '▾';
    }
    if (dom.bottomControlsEl) dom.bottomControlsEl.style.display = 'flex';

    ensureSatelliteLayers(map);
    layers.ensurePlaybackTrailLayers();
    layers.ensurePlaybackCarLayers();

    if (dom.chkFollow?.checked) map.scrollZoom?.enable({ around: 'center' });
    const container = map.getContainer();
    if (container && !container._nnaperPlaybackWheel) {
      container._nnaperPlaybackWheel = true;
      container.addEventListener('wheel', () => {
        if (state.isPlaybackActive) state.lastWheelScrollTime = performance.now();
      }, { passive: true });
    }

    if (map.getPitch() < 30) map.easeTo({ pitch: 50, duration: 600 });

    const currentKey = `${getCurrentUser()?.user_id || ''}:${getActiveProfileId()}`;
    if (state.availableDates.length === 0 || currentKey !== state.loadedDatesContextKey) {
      loadDates();
    } else {
      const selectedDay = (state.pendingTripSeek?.day && state.availableDates.includes(state.pendingTripSeek.day))
        ? state.pendingTripSeek.day
        : getSelectedPlaybackDay();
      if (state.pendingTripSeek?.day && selectedDay === state.pendingTripSeek.day) {
        const [y, m, d] = selectedDay.split('-');
        if (y && m && d) updatePlaybackYears(y, m, d);
      }
      if (selectedDay) stream.loadTrackForDay(selectedDay);
      else if (state.trackData.length > 0) hud.drawPlaybackHudGG(state.trackData[layers.getLocalIndex()]);
    }
  }

  function closePlaybackMode() {
    if (!state.isPlaybackActive) return;
    state.isPlaybackActive = false;
    pauseRef.fn();
    state.lastKnownPlaybackSats = [];
    if (dom.loadingBanner) dom.loadingBanner.style.display = 'none';
    document.body.classList.remove('playback-mode');
    updatePlaybackButtonState(false);

    if (dom.topBarEl) dom.topBarEl.style.display = 'none';
    if (dom.hudPanelEl) dom.hudPanelEl.style.display = 'none';
    if (dom.bottomControlsEl) dom.bottomControlsEl.style.display = 'none';

    state.lastTrailUpdatedIndex = -1;
    state.dayCoordsCache = [];
    state.streamCoordsHistory = [];
    if (state.trailThrottleTimer) {
      clearTimeout(state.trailThrottleTimer);
      state.trailThrottleTimer = null;
    }

    map.scrollZoom?.enable();
    clearSatelliteLayers(map);
    map.getSource('playback-trail-source')?.setData({ type: 'FeatureCollection', features: [] });
    map.getSource('playback-car-source')?.setData({ type: 'FeatureCollection', features: [] });

    const cfg = getStoredConfig();
    if (!cfg.settings3D?.map3D && map.getPitch() > 0) {
      map.easeTo({ pitch: 0, duration: 600 });
    }
  }

  return {
    getSelectedPlaybackDay,
    updatePlaybackDays,
    updatePlaybackMonths,
    loadDates,
    startPlayback,
    openPlaybackMode,
    closePlaybackMode
  };
}
