import { apiJson } from '../../core/api.js';
import { getActiveProfileId } from '../auth/session.js';
import { clearSatelliteLayers } from '../../map/satellites.js';
import { buildTimestampsArray } from './playback-hud.js';

export function createPlaybackStream(state, dom, { map, hud, layers, pausePlayback }) {
  async function fetchStreamChunk(dayStr, offset, limit = 5000, afterTs = '', signal = undefined) {
    const params = new URLSearchParams({ day: dayStr, limit: String(limit), offset: String(offset) });
    const profId = getActiveProfileId();
    if (profId) params.set('profile_id', profId);
    if (afterTs) params.set('after_ts', afterTs);
    return apiJson(`/api/playback-day?${params.toString()}`, { method: 'GET', signal });
  }

  async function fetchNextStreamChunk() {
    if (!state.isStreamMode || state.streamFetchingNext) return;
    const nextOffset = state.streamWindowOffset + state.trackData.length;
    if (nextOffset >= state.streamTotalCount) return;
    state.streamFetchingNext = true;
    try {
      const lastPt = state.trackData[state.trackData.length - 1];
      const chunk = await fetchStreamChunk(state.currentLoadedDayStr, nextOffset, 5000, lastPt?.timestamp || '');
      if (Array.isArray(chunk) && chunk.length > 0) {
        for (let i = 0; i < chunk.length; i++) {
          state.streamCoordsHistory[nextOffset + i] = [chunk[i].lon, chunk[i].lat];
        }
        state.trackData = state.trackData.concat(chunk);
        const curLocal = state.currentIndex - state.streamWindowOffset;
        if (state.trackData.length > 25000 && curLocal > 6000) {
          const pruneCount = curLocal - 3000;
          state.trackData.splice(0, pruneCount);
          state.streamWindowOffset += pruneCount;
        }
        state.trackTimestamps = buildTimestampsArray(state.trackData);
        hud.recomputeWindowCumulativeStats();
      }
    } catch (err) {
      if (err.name !== 'AbortError') console.warn('Błąd prefetchingu bufora GPS:', err);
    } finally {
      state.streamFetchingNext = false;
    }
  }

  async function ensureStreamTrailHistoryUpTo(targetIdx) {
    if (!state.isStreamMode || state.streamTrailBackfilling || targetIdx <= 0) return;
    let firstMissing = -1;
    for (let i = 0; i <= targetIdx; i++) {
      if (!state.streamCoordsHistory[i]) { firstMissing = i; break; }
    }
    if (firstMissing === -1) return;
    state.streamTrailBackfilling = true;
    const dayStr = state.currentLoadedDayStr;
    try {
      let offset = firstMissing;
      while (offset <= targetIdx && state.isStreamMode && state.currentLoadedDayStr === dayStr) {
        if (state.streamCoordsHistory[offset]) { offset++; continue; }
        let gapEnd = offset;
        while (gapEnd < targetIdx && !state.streamCoordsHistory[gapEnd + 1] && gapEnd - offset + 1 < 5000) gapEnd++;
        const chunk = await fetchStreamChunk(dayStr, offset, gapEnd - offset + 1);
        if (!Array.isArray(chunk) || chunk.length === 0) break;
        for (let i = 0; i < chunk.length; i++) {
          state.streamCoordsHistory[offset + i] = [chunk[i].lon, chunk[i].lat];
        }
        offset += chunk.length;
      }
      if (state.isStreamMode && state.currentLoadedDayStr === dayStr) layers.updatePlaybackTrail(true);
    } catch {} finally {
      state.streamTrailBackfilling = false;
    }
  }

  async function seekStreamBufferTo(targetGlobalIndex) {
    if (!state.isStreamMode) return;
    pausePlayback();
    if (state.seekAbortController) state.seekAbortController.abort();
    state.seekAbortController = new AbortController();
    if (dom.loadingBanner) dom.loadingBanner.style.display = 'inline-flex';
    try {
      const chunk = await fetchStreamChunk(state.currentLoadedDayStr, targetGlobalIndex, 5000, '', state.seekAbortController.signal);
      if (Array.isArray(chunk) && chunk.length > 0) {
        for (let i = 0; i < chunk.length; i++) {
          state.streamCoordsHistory[targetGlobalIndex + i] = [chunk[i].lon, chunk[i].lat];
        }
        state.trackData = chunk;
        state.trackTimestamps = buildTimestampsArray(state.trackData);
        state.streamWindowOffset = targetGlobalIndex;
        state.currentIndex = targetGlobalIndex;
        state.virtualTime = state.trackTimestamps[0] || 0;
        hud.recomputeWindowCumulativeStats();
        layers.renderCarAt(0, true);
        layers.updatePlaybackTrail(true);
      }
    } catch (err) {
      if (err.name !== 'AbortError') console.error('Błąd przewijania bufora GPS:', err);
    } finally {
      if (dom.loadingBanner) dom.loadingBanner.style.display = 'none';
    }
  }

  async function loadTrackForDay(dayStr) {
    if (!dayStr) return;
    pausePlayback();
    state.lastKnownPlaybackSats = [];
    if (state.activeFetchController) state.activeFetchController.abort();
    state.activeFetchController = new AbortController();
    const signal = state.activeFetchController.signal;

    if (dom.loadingBanner) dom.loadingBanner.style.display = 'inline-flex';
    if (dom.hudProgressInfo) dom.hudProgressInfo.textContent = `Ładowanie trasy dla ${dayStr}...`;
    if (dom.btnPlay) dom.btnPlay.disabled = true;

    try {
      const profileId = getActiveProfileId();
      const baseParams = new URLSearchParams({ day: dayStr });
      if (profileId) baseParams.set('profile_id', profileId);
      state.currentLoadedDayStr = dayStr;

      if (dayStr === '0' || dayStr === 'all' || dayStr === 'all-history') {
        state.isStreamMode = true;
        state.streamWindowOffset = 0;
        const meta = await apiJson(`/api/playback-day?${baseParams.toString()}&meta_only=true`, { signal });
        state.streamTotalCount = Number(meta.total) || 0;
        if (state.streamTotalCount === 0) {
          state.trackData = [];
          state.streamCoordsHistory = [];
        } else {
          state.trackData = await apiJson(`/api/playback-day?${baseParams.toString()}&limit=5000&offset=0`, { signal });
          state.streamCoordsHistory = state.trackData.map((pt) => [pt.lon, pt.lat]);
        }
      } else {
        state.isStreamMode = false;
        state.streamTotalCount = 0;
        state.streamWindowOffset = 0;
        state.trackData = await apiJson(`/api/playback-day?${baseParams.toString()}`, { signal });
        state.dayCoordsCache = Array.isArray(state.trackData) ? state.trackData.map((pt) => [pt.lon, pt.lat]) : [];
      }

      state.currentIndex = 0;
      state.lastTrailUpdatedIndex = -1;
      if (state.trailThrottleTimer) {
        clearTimeout(state.trailThrottleTimer);
        state.trailThrottleTimer = null;
      }
      map.getSource('playback-trail-source')?.setData({ type: 'FeatureCollection', features: [] });

      if (!Array.isArray(state.trackData) || state.trackData.length === 0) {
        state.trackTimestamps = new Float64Array(0);
        if (dom.hudProgressInfo) dom.hudProgressInfo.textContent = `0 epok (brak danych dla ${dayStr})`;
        hud.clearHudTelemetry();
        if (dom.slider) { dom.slider.max = '0'; dom.slider.value = '0'; }
        map.getSource('playback-car-source')?.setData({ type: 'FeatureCollection', features: [] });
        clearSatelliteLayers(map);
        return;
      }

      state.trackTimestamps = buildTimestampsArray(state.trackData);
      hud.recomputeWindowCumulativeStats();
      let startIdx = 0;
      if (state.pendingTripSeek && state.pendingTripSeek.day === state.currentLoadedDayStr && state.pendingTripSeek.startTime) {
        const targetMs = Date.parse(state.pendingTripSeek.startTime);
        if (Number.isFinite(targetMs)) {
          const foundIdx = state.trackTimestamps.findIndex((ts) => ts >= targetMs);
          if (foundIdx >= 0) startIdx = foundIdx;
        }
        state.pendingTripSeek = null;
      }
      state.currentIndex = startIdx;
      if (dom.slider) {
        dom.slider.max = String(state.isStreamMode ? state.streamTotalCount - 1 : state.trackData.length - 1);
        dom.slider.value = String(startIdx);
      }
      state.virtualTime = state.trackTimestamps[startIdx] || 0;

      const startPt = state.trackData[startIdx] || state.trackData[0];
      map.flyTo({ center: [startPt.lon, startPt.lat], zoom: 16, pitch: 50, essential: true });
      layers.renderCarAt(startIdx, true);
      layers.updatePlaybackTrail(true);
    } catch (err) {
      if (err.name === 'AbortError') return;
      if (dom.hudProgressInfo) dom.hudProgressInfo.textContent = `Błąd API: ${err.message}`;
    } finally {
      if (dom.loadingBanner) dom.loadingBanner.style.display = 'none';
      if (dom.btnPlay) dom.btnPlay.disabled = false;
    }
  }

  return {
    fetchNextStreamChunk,
    ensureStreamTrailHistoryUpTo,
    seekStreamBufferTo,
    loadTrackForDay
  };
}
