import maplibregl from 'maplibre-gl';
import { apiJson } from '../../core/api.js';
import { events, EVENTS } from '../../core/events.js';
import { haversineKm, MONTH_NAMES, sanitizeDatesTree } from '../../core/geo.js';
import { getActiveProfileId, getCurrentUser, isAuthenticated } from '../auth/session.js';
import { getStoredConfig } from '../../map/layer-config.js';
import { clearSatelliteLayers, ensureSatelliteLayers, renderSatellitesForPoint } from '../../map/satellites.js';

function getGColor(absVal) {
  if (absVal < 0.35) return '#38bdf8';
  if (absVal < 0.75) return '#f59e0b';
  return '#ef4444';
}

export function initPlaybackManager(map, { getTrackBaseColor } = {}) {
  const topBarEl = document.getElementById('playback-top-bar');
  const hudPanelEl = document.getElementById('playback-hud-panel');
  const bottomControlsEl = document.getElementById('playback-bottom-controls');
  const btnClosePlayback = document.getElementById('btn-close-playback');
  const selYear = document.getElementById('playback-sel-year');
  const selMonth = document.getElementById('playback-sel-month');
  const selDay = document.getElementById('playback-sel-day');
  const satViewSelect = document.getElementById('playback-sat-view');

  const hudTime = document.getElementById('playback-hud-time');
  const hudSpeed = document.getElementById('playback-hud-speed');
  const hudAltitude = document.getElementById('playback-hud-altitude');
  const hudDist = document.getElementById('playback-hud-dist');
  const hudAvgSpeed = document.getElementById('playback-hud-avg-speed');
  const hudUniqueKm = document.getElementById('playback-hud-unique-km');
  const hudMaxSpeed = document.getElementById('playback-hud-max-speed');
  const hudMaxAltitude = document.getElementById('playback-hud-max-altitude');
  const hudMaxG = document.getElementById('playback-hud-max-g');
  const hudMaxGxyz = document.getElementById('playback-hud-max-gxyz');
  const hudProgressInfo = document.getElementById('playback-hud-progress-info');
  const loadingBanner = document.getElementById('playback-loading-banner');
  const chkDropPoints = document.getElementById('chk-playback-drop-points');

  const hudGgCanvas = document.getElementById('playback-hud-gg-canvas');
  const gCircleWrapper = document.getElementById('g-circle-wrapper');
  const gTrackX = document.getElementById('g-track-x');
  const gFillX = document.getElementById('g-fill-x');
  const gCursorX = document.getElementById('g-cursor-x');
  const gTrackY = document.getElementById('g-track-y');
  const gFillY = document.getElementById('g-fill-y');
  const gCursorY = document.getElementById('g-cursor-y');
  const gTrackZ = document.getElementById('g-track-z');
  const gFillZ = document.getElementById('g-fill-z');
  const gCursorZ = document.getElementById('g-cursor-z');

  const slider = document.getElementById('playback-timeline-slider');
  const btnPlay = document.getElementById('btn-playback-play');
  const speedMultiplier = document.getElementById('playback-speed-multiplier');
  const chkFollow = document.getElementById('chk-playback-follow');

  let trackData = [];
  let trackTimestamps = new Float64Array(0);
  let availableDates = [];
  let datesTree = null;
  let currentIndex = 0;
  let isPlaying = false;
  let isPlaybackActive = false;
  let isUserSeeking = false;
  let cumDistKm = new Float64Array(0);
  let cumSpeedSum = new Float64Array(0);
  let cumUniqueKm = new Float64Array(0);

  let virtualTime = 0;
  let lastWallClockTime = 0;
  let animFrameId = null;
  let activeFetchController = null;
  let seekAbortController = null;
  let seekDebounceTimer = null;
  let loadedDatesContextKey = null;

  let dayCoordsCache = [];
  let streamCoordsHistory = [];
  let lastTrailUpdatedIndex = -1;
  let lastTrailUpdateTime = 0;
  let trailThrottleTimer = null;
  let lastWheelScrollTime = 0;
  let lastKnownPlaybackSats = [];

  let isStreamMode = false;
  let streamTotalCount = 0;
  let streamWindowOffset = 0;
  let streamFetchingNext = false;
  let streamTrailBackfilling = false;
  let currentLoadedDayStr = '';
  let pendingTripSeek = null;

  let chartStats = { maxLatG: 0, maxLonG: 0 };
  let ggBgCanvas = null;

  const getLocalIndex = (globalIdx = currentIndex) => (isStreamMode ? globalIdx - streamWindowOffset : globalIdx);
  const getCurrentTrackPoint = () => {
    const lIdx = getLocalIndex();
    return lIdx >= 0 && lIdx < trackData.length ? trackData[lIdx] : null;
  };

  function buildTimestampsArray(data) {
    const arr = new Float64Array(data.length);
    for (let i = 0; i < data.length; i++) {
      arr[i] = data[i]?.timestamp ? Date.parse(data[i].timestamp) : NaN;
    }
    return arr;
  }

  function recomputeWindowCumulativeStats() {
    const n = trackData.length;
    cumDistKm = new Float64Array(n);
    cumSpeedSum = new Float64Array(n);
    cumUniqueKm = new Float64Array(n);
    const visitedGrid = new Set();
    let dist = 0;
    let speedSum = 0;
    let maxSpeed = 0;
    let maxAlt = -Infinity;
    let hasAlt = false;
    let maxGTotal = 0;
    let maxGx = 0;
    let maxGy = 0;
    let maxGz = 0;
    let hasG = false;

    for (let i = 0; i < n; i++) {
      const pt = trackData[i];
      const spd = Number(pt.speed_kmh) || 0;
      speedSum += spd;
      if (spd > maxSpeed) maxSpeed = spd;

      if (pt.altitude !== null && pt.altitude !== undefined && !Number.isNaN(Number(pt.altitude))) {
        const alt = Number(pt.altitude);
        if (alt > maxAlt) maxAlt = alt;
        hasAlt = true;
      }

      const gxRaw = pt.g_x != null ? Number(pt.g_x) : NaN;
      const gyRaw = pt.g_y != null ? Number(pt.g_y) : NaN;
      const gzRaw = pt.g_z != null ? Number(pt.g_z) : NaN;
      if (!Number.isNaN(gxRaw) || !Number.isNaN(gyRaw) || !Number.isNaN(gzRaw)) {
        hasG = true;
        const gx = Number.isNaN(gxRaw) ? 0 : Math.abs(gxRaw);
        const gy = Number.isNaN(gyRaw) ? 0 : Math.abs(gyRaw);
        const gz = Number.isNaN(gzRaw) ? 0 : Math.abs(gzRaw);
        if (gx > maxGx) maxGx = gx;
        if (gy > maxGy) maxGy = gy;
        if (gz > maxGz) maxGz = gz;
        const mag = Math.hypot(gx, gy, gz);
        if (mag > maxGTotal) maxGTotal = mag;
      }

      if (i > 0) {
        dist += haversineKm(trackData[i - 1].lat, trackData[i - 1].lon, pt.lat, pt.lon);
      }
      cumDistKm[i] = dist;
      cumSpeedSum[i] = speedSum;
      visitedGrid.add(`${Math.floor(pt.lon * 4000)},${Math.floor(pt.lat * 4000)}`);
      cumUniqueKm[i] = visitedGrid.size * 0.0235;
    }

    chartStats = { maxLatG: maxGy, maxLonG: maxGx };
    buildGgBackgroundCache();

    if (hudMaxSpeed) hudMaxSpeed.textContent = `${maxSpeed.toFixed(1)} km/h`;
    if (hudMaxAltitude) hudMaxAltitude.textContent = hasAlt ? `${maxAlt.toFixed(1)} m` : '-- m';
    if (hudMaxG) hudMaxG.textContent = hasG ? `${maxGTotal.toFixed(3)} G` : '--';
    if (hudMaxGxyz) hudMaxGxyz.textContent = hasG ? `${maxGx.toFixed(2)} / ${maxGy.toFixed(2)} / ${maxGz.toFixed(2)} G` : '--';
  }

  function buildGgBackgroundCache() {
    if (!hudGgCanvas) return;
    const W = hudGgCanvas.width;
    const H = hudGgCanvas.height;
    const cx = W / 2;
    const cy = H / 2;
    const r = 46;

    if (!ggBgCanvas) {
      ggBgCanvas = document.createElement('canvas');
      ggBgCanvas.width = W;
      ggBgCanvas.height = H;
    }
    const ctx = ggBgCanvas.getContext('2d');
    ctx.clearRect(0, 0, W, H);

    ctx.fillStyle = '#090d16';
    ctx.beginPath();
    ctx.arc(cx, cy, cx, 0, Math.PI * 2);
    ctx.fill();

    const maxScale = Math.max(1.0, Math.ceil(Math.max(chartStats.maxLatG || 0, chartStats.maxLonG || 0) * 2) / 2);

    ctx.strokeStyle = '#1e293b';
    ctx.lineWidth = 1;
    ctx.setLineDash([3, 2]);
    ctx.beginPath();
    ctx.arc(cx, cy, (0.5 / maxScale) * r, 0, Math.PI * 2);
    ctx.stroke();
    ctx.setLineDash([]);

    const r10 = (1.0 / maxScale) * r;
    if (r10 <= r + 4) {
      ctx.strokeStyle = '#334155';
      ctx.lineWidth = 1.2;
      ctx.beginPath();
      ctx.arc(cx, cy, r10, 0, Math.PI * 2);
      ctx.stroke();
    }

    ctx.strokeStyle = '#1e293b';
    ctx.lineWidth = 1;
    ctx.beginPath();
    ctx.moveTo(cx - r, cy);
    ctx.lineTo(cx + r, cy);
    ctx.moveTo(cx, cy - r);
    ctx.lineTo(cx, cy + r);
    ctx.stroke();

    ctx.fillStyle = '#64748b';
    ctx.font = 'bold 7.5px ui-monospace, SFMono-Regular, monospace';
    ctx.textAlign = 'center';
    ctx.textBaseline = 'top';
    ctx.fillText('ACC', cx, 2);
    ctx.textBaseline = 'bottom';
    ctx.fillText('BRK', cx, H - 2);
    ctx.textBaseline = 'middle';
    ctx.textAlign = 'left';
    ctx.fillText('L', 3, cy);
    ctx.textAlign = 'right';
    ctx.fillText('R', W - 3, cy);

    if (trackData.length) {
      ctx.fillStyle = 'rgba(56, 189, 248, 0.28)';
      const step = Math.max(1, Math.floor(trackData.length / 2000));
      for (let i = 0; i < trackData.length; i += step) {
        const p = trackData[i];
        if (p.g_x != null && p.g_y != null) {
          const dotX = cx + (Number(p.g_y) / maxScale) * r;
          const dotY = cy - (Number(p.g_x) / maxScale) * r;
          ctx.fillRect(dotX - 1, dotY - 1, 2, 2);
        }
      }
    }
  }

  function drawPlaybackHudGG(pt) {
    if (!hudGgCanvas) return;
    const ctx = hudGgCanvas.getContext('2d');
    const W = hudGgCanvas.width;
    const H = hudGgCanvas.height;
    const cx = W / 2;
    const cy = H / 2;
    const r = 46;

    ctx.clearRect(0, 0, W, H);
    if (!ggBgCanvas) buildGgBackgroundCache();
    if (ggBgCanvas) ctx.drawImage(ggBgCanvas, 0, 0);

    const maxScale = Math.max(1.0, Math.ceil(Math.max(chartStats.maxLatG || 0, chartStats.maxLonG || 0) * 2) / 2);

    if (pt && pt.g_x != null && pt.g_y != null) {
      const gx = Number(pt.g_x);
      const gy = Number(pt.g_y);
      const dotX = Math.max(3, Math.min(W - 3, cx + (gy / maxScale) * r));
      const dotY = Math.max(3, Math.min(H - 3, cy - (gx / maxScale) * r));

      ctx.strokeStyle = 'rgba(56, 189, 248, 0.6)';
      ctx.lineWidth = 1.5;
      ctx.beginPath();
      ctx.moveTo(cx, cy);
      ctx.lineTo(dotX, dotY);
      ctx.stroke();

      const g2D = Math.hypot(gx, gy);
      const color = getGColor(g2D);
      const grad = ctx.createRadialGradient(dotX, dotY, 1, dotX, dotY, 6);
      grad.addColorStop(0, color);
      grad.addColorStop(1, 'rgba(239, 68, 68, 0)');
      ctx.fillStyle = grad;
      ctx.beginPath();
      ctx.arc(dotX, dotY, 6, 0, Math.PI * 2);
      ctx.fill();

      ctx.fillStyle = '#ffffff';
      ctx.beginPath();
      ctx.arc(dotX, dotY, 2.5, 0, Math.PI * 2);
      ctx.fill();

      if (gCircleWrapper) {
        gCircleWrapper.title = `Diagram G-G: ${g2D.toFixed(3)} G (X: ${gx >= 0 ? '+' : ''}${gx.toFixed(2)}G, Y: ${gy >= 0 ? '+' : ''}${gy.toFixed(2)}G)`;
      }
    } else {
      ctx.fillStyle = '#38bdf8';
      ctx.beginPath();
      ctx.arc(cx, cy, 3, 0, Math.PI * 2);
      ctx.fill();
    }
  }

  function updateBarAxis(val, fillEl, cursorEl, trackEl, axisLabel) {
    if (!fillEl || !cursorEl) return;
    if (val === null || val === undefined || Number.isNaN(Number(val))) {
      fillEl.style.width = '0%';
      fillEl.style.left = '50%';
      cursorEl.style.left = '50%';
      if (trackEl) trackEl.title = `Przeciążenie ${axisLabel}: brak danych`;
      return;
    }
    const num = Number(val);
    const clamped = Math.max(-1.5, Math.min(1.5, num));
    const offsetPct = (clamped / 1.5) * 50;
    const absOffset = Math.abs(offsetPct);
    const color = getGColor(Math.abs(num));
    fillEl.style.left = offsetPct >= 0 ? '50%' : `${(50 - absOffset).toFixed(1)}%`;
    fillEl.style.width = `${absOffset.toFixed(1)}%`;
    fillEl.style.backgroundColor = color;
    cursorEl.style.left = `${Math.max(2, Math.min(98, 50 + offsetPct)).toFixed(1)}%`;
    cursorEl.style.boxShadow = `0 0 6px ${color}`;
    if (trackEl) trackEl.title = `Przeciążenie ${axisLabel}: ${num > 0 ? '+' : ''}${num.toFixed(3)} G`;
  }

  function updateGraphicalGForces(gxRaw, gyRaw, gzRaw, localIdx) {
    updateBarAxis(gxRaw != null ? Number(gxRaw) : NaN, gFillX, gCursorX, gTrackX, 'X');
    updateBarAxis(gyRaw != null ? Number(gyRaw) : NaN, gFillY, gCursorY, gTrackY, 'Y');
    updateBarAxis(gzRaw != null ? Number(gzRaw) : NaN, gFillZ, gCursorZ, gTrackZ, 'Z');
    drawPlaybackHudGG(localIdx != null && trackData[localIdx] ? trackData[localIdx] : null);
  }

  function ensurePlaybackCarLayers() {
    if (!map) return;
    if (!map.getSource('playback-car-source')) {
      map.addSource('playback-car-source', {
        type: 'geojson',
        data: { type: 'FeatureCollection', features: [] }
      });
    }
    if (!map.getLayer('playback-car-pulse')) {
      map.addLayer({
        id: 'playback-car-pulse',
        source: 'playback-car-source',
        type: 'circle',
        paint: {
          'circle-radius': 13,
          'circle-color': '#38bdf8',
          'circle-opacity': 0.25,
          'circle-stroke-width': 1.5,
          'circle-stroke-color': '#38bdf8',
          'circle-stroke-opacity': 0.7
        }
      });
    }
    if (!map.getLayer('playback-car-body')) {
      map.addLayer({
        id: 'playback-car-body',
        source: 'playback-car-source',
        type: 'circle',
        paint: {
          'circle-radius': 7.5,
          'circle-color': '#38bdf8',
          'circle-stroke-width': 2,
          'circle-stroke-color': '#0f172a'
        }
      });
    }
    if (!map.getLayer('playback-car-core')) {
      map.addLayer({
        id: 'playback-car-core',
        source: 'playback-car-source',
        type: 'circle',
        paint: { 'circle-radius': 3.2, 'circle-color': '#ffffff' }
      });
    }
  }

  function ensurePlaybackTrailLayers() {
    if (!map) return;
    if (!map.getSource('playback-trail-source')) {
      map.addSource('playback-trail-source', {
        type: 'geojson',
        data: { type: 'FeatureCollection', features: [] }
      });
    }
    const circleRef = map.getLayer('GPS / Ślad trasy');
    const baseColor = (circleRef && map.getPaintProperty('GPS / Ślad trasy', 'circle-color')) || getTrackBaseColor?.() || '#06b6d4';
    const baseRadius = (circleRef && map.getPaintProperty('GPS / Ślad trasy', 'circle-radius')) || 4.5;
    const strokeWidth = (circleRef && map.getPaintProperty('GPS / Ślad trasy', 'circle-stroke-width')) || 0;
    const strokeColor = (circleRef && map.getPaintProperty('GPS / Ślad trasy', 'circle-stroke-color')) || baseColor;

    if (!map.getLayer('playback-trail-layer')) {
      const beforeLayer = map.getLayer('playback-car-pulse') ? 'playback-car-pulse' : undefined;
      map.addLayer({
        id: 'playback-trail-layer',
        type: 'circle',
        source: 'playback-trail-source',
        paint: {
          'circle-color': baseColor,
          'circle-radius': baseRadius,
          'circle-stroke-width': strokeWidth,
          'circle-stroke-color': strokeColor,
          'circle-pitch-alignment': 'map',
          'circle-pitch-scale': 'viewport'
        }
      }, beforeLayer);
    } else {
      map.setPaintProperty('playback-trail-layer', 'circle-color', baseColor);
      map.setPaintProperty('playback-trail-layer', 'circle-radius', baseRadius);
      map.setPaintProperty('playback-trail-layer', 'circle-stroke-width', strokeWidth);
      map.setPaintProperty('playback-trail-layer', 'circle-stroke-color', strokeColor);
    }
  }

  async function fetchStreamChunk(dayStr, offset, limit = 5000, afterTs = '', signal = undefined) {
    const params = new URLSearchParams({ day: dayStr, limit: String(limit), offset: String(offset) });
    const profId = getActiveProfileId();
    if (profId) params.set('profile_id', profId);
    if (afterTs) params.set('after_ts', afterTs);
    return apiJson(`/api/playback-day?${params.toString()}`, { method: 'GET', signal });
  }

  async function fetchNextStreamChunk() {
    if (!isStreamMode || streamFetchingNext) return;
    const nextOffset = streamWindowOffset + trackData.length;
    if (nextOffset >= streamTotalCount) return;
    streamFetchingNext = true;
    try {
      const lastPt = trackData[trackData.length - 1];
      const chunk = await fetchStreamChunk(currentLoadedDayStr, nextOffset, 5000, lastPt?.timestamp || '');
      if (Array.isArray(chunk) && chunk.length > 0) {
        for (let i = 0; i < chunk.length; i++) {
          streamCoordsHistory[nextOffset + i] = [chunk[i].lon, chunk[i].lat];
        }
        trackData = trackData.concat(chunk);
        const curLocal = currentIndex - streamWindowOffset;
        if (trackData.length > 25000 && curLocal > 6000) {
          const pruneCount = curLocal - 3000;
          trackData.splice(0, pruneCount);
          streamWindowOffset += pruneCount;
        }
        trackTimestamps = buildTimestampsArray(trackData);
        recomputeWindowCumulativeStats();
      }
    } catch (err) {
      if (err.name !== 'AbortError') console.warn('Błąd prefetchingu bufora GPS:', err);
    } finally {
      streamFetchingNext = false;
    }
  }

  async function ensureStreamTrailHistoryUpTo(targetIdx) {
    if (!isStreamMode || streamTrailBackfilling || targetIdx <= 0) return;
    let firstMissing = -1;
    for (let i = 0; i <= targetIdx; i++) {
      if (!streamCoordsHistory[i]) { firstMissing = i; break; }
    }
    if (firstMissing === -1) return;
    streamTrailBackfilling = true;
    const dayStr = currentLoadedDayStr;
    try {
      let offset = firstMissing;
      while (offset <= targetIdx && isStreamMode && currentLoadedDayStr === dayStr) {
        if (streamCoordsHistory[offset]) { offset++; continue; }
        let gapEnd = offset;
        while (gapEnd < targetIdx && !streamCoordsHistory[gapEnd + 1] && gapEnd - offset + 1 < 5000) gapEnd++;
        const chunk = await fetchStreamChunk(dayStr, offset, gapEnd - offset + 1);
        if (!Array.isArray(chunk) || chunk.length === 0) break;
        for (let i = 0; i < chunk.length; i++) {
          streamCoordsHistory[offset + i] = [chunk[i].lon, chunk[i].lat];
        }
        offset += chunk.length;
      }
      if (isStreamMode && currentLoadedDayStr === dayStr) updatePlaybackTrail(true);
    } catch {} finally {
      streamTrailBackfilling = false;
    }
  }

  function updatePlaybackTrail(force = false) {
    if (!map) return;
    ensurePlaybackTrailLayers();
    const trailSrc = map.getSource('playback-trail-source');
    if (!trailSrc) return;

    if (!chkDropPoints?.checked) {
      if (lastTrailUpdatedIndex !== -1) {
        trailSrc.setData({ type: 'FeatureCollection', features: [] });
        lastTrailUpdatedIndex = -1;
      }
      return;
    }

    const currentGlobalIdx = isStreamMode ? currentIndex : getLocalIndex();
    if (currentGlobalIdx < 0) {
      trailSrc.setData({ type: 'FeatureCollection', features: [] });
      lastTrailUpdatedIndex = -1;
      return;
    }
    if (!force && currentGlobalIdx === lastTrailUpdatedIndex) return;

    const now = performance.now();
    if (!force && now - lastTrailUpdateTime < 80) {
      if (!trailThrottleTimer) {
        trailThrottleTimer = setTimeout(() => {
          trailThrottleTimer = null;
          updatePlaybackTrail(false);
        }, 80);
      }
      return;
    }

    if (trailThrottleTimer) { clearTimeout(trailThrottleTimer); trailThrottleTimer = null; }
    lastTrailUpdateTime = now;
    lastTrailUpdatedIndex = currentGlobalIdx;

    let coords = [];
    if (isStreamMode) {
      coords = streamCoordsHistory.slice(0, currentGlobalIdx + 1).filter(Boolean);
      if (coords.length <= currentGlobalIdx && !streamTrailBackfilling) {
        ensureStreamTrailHistoryUpTo(currentGlobalIdx);
      }
    } else {
      if (!dayCoordsCache.length && trackData.length) {
        dayCoordsCache = trackData.map((pt) => [pt.lon, pt.lat]);
      }
      coords = dayCoordsCache.slice(0, currentGlobalIdx + 1);
    }

    trailSrc.setData({
      type: 'FeatureCollection',
      features: coords.length ? [{ type: 'Feature', geometry: { type: 'MultiPoint', coordinates: coords } }] : []
    });
  }

  async function seekStreamBufferTo(targetGlobalIndex) {
    if (!isStreamMode) return;
    pausePlayback();
    if (seekAbortController) seekAbortController.abort();
    seekAbortController = new AbortController();
    if (loadingBanner) loadingBanner.style.display = 'inline-flex';
    try {
      const chunk = await fetchStreamChunk(currentLoadedDayStr, targetGlobalIndex, 5000, '', seekAbortController.signal);
      if (Array.isArray(chunk) && chunk.length > 0) {
        for (let i = 0; i < chunk.length; i++) {
          streamCoordsHistory[targetGlobalIndex + i] = [chunk[i].lon, chunk[i].lat];
        }
        trackData = chunk;
        trackTimestamps = buildTimestampsArray(trackData);
        streamWindowOffset = targetGlobalIndex;
        currentIndex = targetGlobalIndex;
        virtualTime = trackTimestamps[0] || 0;
        recomputeWindowCumulativeStats();
        renderCarAt(0, true);
        updatePlaybackTrail(true);
      }
    } catch (err) {
      if (err.name !== 'AbortError') console.error('Błąd przewijania bufora GPS:', err);
    } finally {
      if (loadingBanner) loadingBanner.style.display = 'none';
    }
  }

  function updateSatellites(point) {
    if (!map) return;
    if (point?.satellites?.length > 0) lastKnownPlaybackSats = point.satellites;
    renderSatellitesForPoint(map, point, lastKnownPlaybackSats, satViewSelect?.value || 'local');
  }

  function renderCarAt(localIdx, centerCamera = false) {
    if (!trackData[localIdx] || !map) return;
    const pt = trackData[localIdx];
    ensurePlaybackCarLayers();
    map.getSource('playback-car-source')?.setData({
      type: 'FeatureCollection',
      features: [{ type: 'Feature', geometry: { type: 'Point', coordinates: [pt.lon, pt.lat] } }]
    });

    if (centerCamera || chkFollow?.checked) {
      const isZooming = (performance.now() - lastWheelScrollTime < 1000) || (typeof map.isZooming === 'function' && map.isZooming());
      if (isZooming && map.transform) {
        map.transform.center = maplibregl.LngLat.convert([pt.lon, pt.lat]);
        map.triggerRepaint();
      } else {
        map.jumpTo({ center: [pt.lon, pt.lat] });
      }
    }

    updatePlaybackTrail(false);

    if (hudDist) hudDist.textContent = `${(cumDistKm[localIdx] || 0).toFixed(2)} km`;
    if (hudAvgSpeed) {
      const curAvg = localIdx >= 0 && cumSpeedSum[localIdx] > 0 ? cumSpeedSum[localIdx] / (localIdx + 1) : 0;
      hudAvgSpeed.textContent = `${curAvg.toFixed(1)} km/h`;
    }
    if (hudUniqueKm) hudUniqueKm.textContent = `${(cumUniqueKm[localIdx] || 0).toFixed(2)} km`;

    const d = new Date(pt.timestamp);
    const validDate = !Number.isNaN(d.getTime());
    const dateStr = validDate ? d.toISOString().split('T')[0] : '';
    const timeStr = validDate ? d.toTimeString().split(' ')[0] : (pt.timestamp || '--:--:--');
    if (hudTime) {
      hudTime.textContent = dateStr && (isStreamMode || currentLoadedDayStr === '0' || selDay?.value === '0')
        ? `${timeStr} | ${dateStr}`
        : timeStr;
    }
    if (hudSpeed) hudSpeed.textContent = `${(Number(pt.speed_kmh) || 0).toFixed(1)} km/h`;
    if (hudAltitude) hudAltitude.textContent = pt.altitude != null && !Number.isNaN(Number(pt.altitude)) ? `${Number(pt.altitude).toFixed(1)} m` : '-- m';

    updateGraphicalGForces(pt.g_x, pt.g_y, pt.g_z, localIdx);
    updateSatellites(pt);

    if (slider && !isUserSeeking) {
      const maxIdx = Math.max(0, isStreamMode ? streamTotalCount - 1 : trackData.length - 1);
      if (Number(slider.max) !== maxIdx) slider.max = String(maxIdx);
      slider.value = String(currentIndex);
    }
    if (hudProgressInfo) {
      hudProgressInfo.textContent = isStreamMode
        ? `${currentIndex + 1} / ${streamTotalCount} epok (buforowane)`
        : `${currentIndex + 1} / ${trackData.length} epok`;
    }
  }

  function getSelectedPlaybackDay() {
    if (!selYear || !selMonth || !selDay || !selYear.value) return '';
    const y = selYear.value.trim();
    if (y === '0' || y === 'all') return '0';
    const m = (selMonth.value || '0').trim().padStart(2, '0');
    if (m === '00' || m === '0' || m === 'all') return y;
    const d = (selDay.value || '0').trim().padStart(2, '0');
    if (d === '00' || d === '0' || d === 'all') return `${y}-${m}`;
    if (/^\d{4}$/.test(y) && /^\d{2}$/.test(m) && /^\d{2}$/.test(d)) return `${y}-${m}-${d}`;
    return '';
  }

  function updatePlaybackDays(preselectDay = null) {
    if (!selYear || !selMonth || !selDay || !datesTree) return;
    const y = selYear.value;
    const m = selMonth.value;
    if (y === '0' || m === '0') {
      selDay.innerHTML = '<option value="0">Wszystkie dni - cały miesiąc</option>';
      selDay.disabled = true;
      return;
    }
    selDay.disabled = false;
    const days = y && m && datesTree[y]?.[m] ? [...datesTree[y][m]].sort().reverse() : [];
    selDay.innerHTML = days.length ? '' : '<option value="">Brak dni</option>';
    if (days.length > 0) {
      const allOpt = document.createElement('option');
      allOpt.value = '0';
      allOpt.textContent = 'Wszystkie dni - cały miesiąc';
      selDay.appendChild(allOpt);
    }
    days.forEach((d) => {
      const opt = document.createElement('option');
      opt.value = d;
      opt.textContent = d;
      selDay.appendChild(opt);
    });
    if (preselectDay === '0') selDay.value = '0';
    else if (preselectDay && days.includes(String(preselectDay).padStart(2, '0'))) selDay.value = String(preselectDay).padStart(2, '0');
    else if (days.length > 0) selDay.value = days[0];
  }

  function updatePlaybackMonths(preselectMonth = null, preselectDay = null) {
    if (!selYear || !selMonth || !datesTree) return;
    const y = selYear.value;
    if (y === '0') {
      selMonth.innerHTML = '<option value="0">Wszystkie miesiące - cały rok</option>';
      selMonth.disabled = true;
      updatePlaybackDays(preselectDay);
      return;
    }
    selMonth.disabled = false;
    const months = y && datesTree[y] ? Object.keys(datesTree[y]).sort().reverse() : [];
    selMonth.innerHTML = months.length ? '' : '<option value="">Brak</option>';
    if (months.length > 0) {
      const allOpt = document.createElement('option');
      allOpt.value = '0';
      allOpt.textContent = 'Wszystkie miesiące - cały rok';
      selMonth.appendChild(allOpt);
    }
    months.forEach((m) => {
      const opt = document.createElement('option');
      opt.value = m;
      opt.textContent = `${m} - ${MONTH_NAMES[m] || m}`;
      selMonth.appendChild(opt);
    });
    if (preselectMonth === '0') selMonth.value = '0';
    else if (preselectMonth && months.includes(String(preselectMonth).padStart(2, '0'))) selMonth.value = String(preselectMonth).padStart(2, '0');
    else if (months.length > 0) selMonth.value = months[0];
    updatePlaybackDays(preselectDay);
  }

  function updatePlaybackYears(preselectYear = null, preselectMonth = null, preselectDay = null) {
    if (!selYear || !datesTree) return;
    const years = Object.keys(datesTree).sort().reverse();
    selYear.innerHTML = years.length ? '' : '<option value="">Brak lat</option>';
    if (years.length > 0) {
      const allOpt = document.createElement('option');
      allOpt.value = '0';
      allOpt.textContent = 'Cała historia';
      selYear.appendChild(allOpt);
    }
    years.forEach((y) => {
      const opt = document.createElement('option');
      opt.value = y;
      opt.textContent = y;
      selYear.appendChild(opt);
    });
    if (preselectYear === '0') selYear.value = '0';
    else if (preselectYear && years.includes(String(preselectYear))) selYear.value = String(preselectYear);
    else if (years.length > 0) selYear.value = years[0];
    updatePlaybackMonths(preselectMonth, preselectDay);
  }

  async function loadDates() {
    if (!isAuthenticated()) {
      datesTree = {};
      availableDates = [];
      if (selYear) selYear.innerHTML = '<option value="">--</option>';
      if (selMonth) selMonth.innerHTML = '<option value="">--</option>';
      if (selDay) selDay.innerHTML = '<option value="">Wymagane logowanie</option>';
      if (hudProgressInfo) hudProgressInfo.textContent = 'Zaloguj się w prawym panelu, aby odtworzyć trasy';
      return;
    }

    if (hudProgressInfo) hudProgressInfo.textContent = 'Pobieranie listy dat...';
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
      datesTree = cleanTree;
      availableDates = [];
      Object.keys(cleanTree).forEach((y) => {
        Object.keys(cleanTree[y]).forEach((m) => {
          cleanTree[y][m].forEach((d) => availableDates.push(`${y}-${m}-${d}`));
        });
      });
      availableDates = Array.from(new Set(availableDates)).sort().reverse();
      loadedDatesContextKey = `${getCurrentUser()?.user_id || ''}:${profileId}`;

      if (availableDates.length === 0) {
        if (selYear) selYear.innerHTML = '<option value="">Brak</option>';
        if (selMonth) selMonth.innerHTML = '<option value="">Brak</option>';
        if (selDay) selDay.innerHTML = '<option value="">Brak tras</option>';
        if (hudProgressInfo) hudProgressInfo.textContent = 'Brak zarejestrowanych tras dla tego profilu';
        return;
      }

      const urlDay = new URLSearchParams(window.location.search).get('day');
      const requestedDay = pendingTripSeek?.day || urlDay;
      const defaultDay = requestedDay && availableDates.includes(requestedDay) ? requestedDay : availableDates[0];
      const [initY, initM, initD] = defaultDay.split('-');
      updatePlaybackYears(initY, initM, initD);
      await loadTrackForDay(defaultDay);
    } catch (e) {
      if (hudProgressInfo) {
        hudProgressInfo.textContent = e.name === 'AbortError' ? 'Przekroczono limit czasu połączenia z serwerem' : `Błąd API: ${e.message}`;
      }
    } finally {
      clearTimeout(timeout);
    }
  }

  async function loadTrackForDay(dayStr) {
    if (!dayStr) return;
    pausePlayback();
    lastKnownPlaybackSats = [];
    if (activeFetchController) activeFetchController.abort();
    activeFetchController = new AbortController();
    const signal = activeFetchController.signal;

    if (loadingBanner) loadingBanner.style.display = 'inline-flex';
    if (hudProgressInfo) hudProgressInfo.textContent = `Ładowanie trasy dla ${dayStr}...`;
    if (btnPlay) btnPlay.disabled = true;

    try {
      const profileId = getActiveProfileId();
      const baseParams = new URLSearchParams({ day: dayStr });
      if (profileId) baseParams.set('profile_id', profileId);
      currentLoadedDayStr = dayStr;

      if (dayStr === '0' || dayStr === 'all' || dayStr === 'all-history') {
        isStreamMode = true;
        streamWindowOffset = 0;
        const meta = await apiJson(`/api/playback-day?${baseParams.toString()}&meta_only=true`, { signal });
        streamTotalCount = Number(meta.total) || 0;
        if (streamTotalCount === 0) {
          trackData = [];
          streamCoordsHistory = [];
        } else {
          trackData = await apiJson(`/api/playback-day?${baseParams.toString()}&limit=5000&offset=0`, { signal });
          streamCoordsHistory = trackData.map((pt) => [pt.lon, pt.lat]);
        }
      } else {
        isStreamMode = false;
        streamTotalCount = 0;
        streamWindowOffset = 0;
        trackData = await apiJson(`/api/playback-day?${baseParams.toString()}`, { signal });
        dayCoordsCache = Array.isArray(trackData) ? trackData.map((pt) => [pt.lon, pt.lat]) : [];
      }

      currentIndex = 0;
      lastTrailUpdatedIndex = -1;
      if (trailThrottleTimer) { clearTimeout(trailThrottleTimer); trailThrottleTimer = null; }
      map.getSource('playback-trail-source')?.setData({ type: 'FeatureCollection', features: [] });

      if (!Array.isArray(trackData) || trackData.length === 0) {
        trackTimestamps = new Float64Array(0);
        if (hudProgressInfo) hudProgressInfo.textContent = `0 epok (brak danych dla ${dayStr})`;
        if (hudDist) hudDist.textContent = '0.00 km';
        if (hudAvgSpeed) hudAvgSpeed.textContent = '0.0 km/h';
        if (hudUniqueKm) hudUniqueKm.textContent = '0.00 km';
        if (hudSpeed) hudSpeed.textContent = '0.0 km/h';
        if (hudAltitude) hudAltitude.textContent = '-- m';
        if (hudTime) hudTime.textContent = '--:--:--';
        updateGraphicalGForces(null, null, null, null);
        if (slider) { slider.max = '0'; slider.value = '0'; }
        map.getSource('playback-car-source')?.setData({ type: 'FeatureCollection', features: [] });
        clearSatelliteLayers(map);
        return;
      }

      trackTimestamps = buildTimestampsArray(trackData);
      recomputeWindowCumulativeStats();
      let startIdx = 0;
      if (pendingTripSeek && pendingTripSeek.day === currentLoadedDayStr && pendingTripSeek.startTime) {
        const targetMs = Date.parse(pendingTripSeek.startTime);
        if (Number.isFinite(targetMs)) {
          const foundIdx = trackTimestamps.findIndex((ts) => ts >= targetMs);
          if (foundIdx >= 0) startIdx = foundIdx;
        }
        pendingTripSeek = null;
      }
      currentIndex = startIdx;
      if (slider) {
        slider.max = String(isStreamMode ? streamTotalCount - 1 : trackData.length - 1);
        slider.value = String(startIdx);
      }
      virtualTime = trackTimestamps[startIdx] || 0;

      const startPt = trackData[startIdx] || trackData[0];
      map.flyTo({ center: [startPt.lon, startPt.lat], zoom: 16, pitch: 50, essential: true });
      renderCarAt(startIdx, true);
      updatePlaybackTrail(true);
    } catch (err) {
      if (err.name === 'AbortError') return;
      if (hudProgressInfo) hudProgressInfo.textContent = `Błąd API: ${err.message}`;
    } finally {
      if (loadingBanner) loadingBanner.style.display = 'none';
      if (btnPlay) btnPlay.disabled = false;
    }
  }

  function playbackLoop(now) {
    if (!isPlaying) return;
    const deltaWall = Math.min(250, now - lastWallClockTime);
    lastWallClockTime = now;

    const parsedMult = speedMultiplier ? parseFloat(speedMultiplier.value) : 60;
    const mult = !Number.isNaN(parsedMult) && parsedMult > 0 ? parsedMult : 60;
    virtualTime += deltaWall * mult;

    let localIdx = getLocalIndex();
    let advanced = false;

    while (localIdx < trackData.length - 1) {
      const nextPtTime = trackTimestamps[localIdx + 1];
      const currPtTime = trackTimestamps[localIdx];
      if (!Number.isNaN(nextPtTime) && !Number.isNaN(currPtTime) && (nextPtTime - currPtTime) > 5 * 60 * 1000 && virtualTime < nextPtTime) {
        virtualTime = nextPtTime;
      }
      if (!Number.isNaN(nextPtTime) && virtualTime >= nextPtTime) {
        localIdx++;
        currentIndex++;
        advanced = true;
      } else {
        break;
      }
    }

    if (advanced && localIdx >= 0 && localIdx < trackData.length) {
      renderCarAt(localIdx);
    }

    if (isStreamMode && !streamFetchingNext) {
      const remaining = (streamWindowOffset + trackData.length) - currentIndex;
      if (remaining < 1500 && (streamWindowOffset + trackData.length) < streamTotalCount) {
        fetchNextStreamChunk();
      }
    }

    const maxGlobal = isStreamMode ? streamTotalCount - 1 : trackData.length - 1;
    if (currentIndex >= maxGlobal) {
      pausePlayback();
      if (hudProgressInfo) hudProgressInfo.textContent = `Koniec trasy (${isStreamMode ? streamTotalCount : trackData.length} epok)`;
      return;
    }

    animFrameId = requestAnimationFrame(playbackLoop);
  }

  async function startPlayback() {
    if (!trackData.length) return;
    const maxGlobal = isStreamMode ? streamTotalCount - 1 : trackData.length - 1;
    if (currentIndex >= maxGlobal) {
      if (isStreamMode) {
        await seekStreamBufferTo(0);
      } else {
        currentIndex = 0;
        virtualTime = trackTimestamps[0] || 0;
        renderCarAt(0, true);
      }
    }
    isPlaying = true;
    lastWallClockTime = performance.now();
    if (btnPlay) btnPlay.textContent = 'Pauza';
    animFrameId = requestAnimationFrame(playbackLoop);
  }

  function pausePlayback() {
    isPlaying = false;
    if (animFrameId) {
      cancelAnimationFrame(animFrameId);
      animFrameId = null;
    }
    if (btnPlay) btnPlay.textContent = 'Odtwarzaj';
    const pt = getCurrentTrackPoint();
    if (pt) updateSatellites(pt);
    updatePlaybackTrail(true);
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
      pendingTripSeek = { day: opts.day, startTime: opts.startTime || '' };
    }
    if (isPlaybackActive) {
      if (pendingTripSeek?.day) {
        const [y, m, d] = pendingTripSeek.day.split('-');
        if (y && m && d) updatePlaybackYears(y, m, d);
        loadTrackForDay(pendingTripSeek.day);
      }
      return;
    }
    isPlaybackActive = true;

    events.emit(EVENTS.MENU_COLLAPSE_RIGHT);
    events.emit(EVENTS.MENU_COLLAPSE_LEFT);
    events.emit(EVENTS.ROUTE_CLOSE);
    updatePlaybackButtonState(true);

    document.body.classList.add('playback-mode');
    if (topBarEl) topBarEl.style.display = 'flex';
    if (hudPanelEl) {
      hudPanelEl.style.display = 'flex';
      hudPanelEl.classList.remove('hud-collapsed');
      const btnToggleHud = document.getElementById('btn-toggle-hud');
      if (btnToggleHud) btnToggleHud.textContent = '▾';
    }
    if (bottomControlsEl) bottomControlsEl.style.display = 'flex';

    ensureSatelliteLayers(map);
    ensurePlaybackTrailLayers();
    ensurePlaybackCarLayers();

    if (chkFollow?.checked) map.scrollZoom?.enable({ around: 'center' });
    const container = map.getContainer();
    if (container && !container._nnaperPlaybackWheel) {
      container._nnaperPlaybackWheel = true;
      container.addEventListener('wheel', () => {
        if (isPlaybackActive) lastWheelScrollTime = performance.now();
      }, { passive: true });
    }

    if (map.getPitch() < 30) map.easeTo({ pitch: 50, duration: 600 });

    const currentKey = `${getCurrentUser()?.user_id || ''}:${getActiveProfileId()}`;
    if (availableDates.length === 0 || currentKey !== loadedDatesContextKey) {
      loadDates();
    } else {
      const selectedDay = (pendingTripSeek?.day && availableDates.includes(pendingTripSeek.day))
        ? pendingTripSeek.day
        : getSelectedPlaybackDay();
      if (pendingTripSeek?.day && selectedDay === pendingTripSeek.day) {
        const [y, m, d] = selectedDay.split('-');
        if (y && m && d) updatePlaybackYears(y, m, d);
      }
      if (selectedDay) loadTrackForDay(selectedDay);
      else if (trackData.length > 0) drawPlaybackHudGG(trackData[getLocalIndex()]);
    }
  }

  function closePlaybackMode() {
    if (!isPlaybackActive) return;
    isPlaybackActive = false;
    pausePlayback();
    lastKnownPlaybackSats = [];
    if (loadingBanner) loadingBanner.style.display = 'none';
    document.body.classList.remove('playback-mode');
    updatePlaybackButtonState(false);

    if (topBarEl) topBarEl.style.display = 'none';
    if (hudPanelEl) hudPanelEl.style.display = 'none';
    if (bottomControlsEl) bottomControlsEl.style.display = 'none';

    lastTrailUpdatedIndex = -1;
    dayCoordsCache = [];
    streamCoordsHistory = [];
    if (trailThrottleTimer) { clearTimeout(trailThrottleTimer); trailThrottleTimer = null; }

    map.scrollZoom?.enable();
    clearSatelliteLayers(map);
    map.getSource('playback-trail-source')?.setData({ type: 'FeatureCollection', features: [] });
    map.getSource('playback-car-source')?.setData({ type: 'FeatureCollection', features: [] });

    const cfg = getStoredConfig();
    if (!cfg.settings3D?.map3D && map.getPitch() > 0) {
      map.easeTo({ pitch: 0, duration: 600 });
    }
  }

  btnClosePlayback?.addEventListener('click', closePlaybackMode);
  btnPlay?.addEventListener('click', () => (isPlaying ? pausePlayback() : startPlayback()));

  if (slider) {
    slider.addEventListener('mousedown', () => { isUserSeeking = true; });
    slider.addEventListener('touchstart', () => { isUserSeeking = true; }, { passive: true });
    slider.addEventListener('input', (e) => {
      isUserSeeking = true;
      pausePlayback();
      currentIndex = parseInt(e.target.value, 10) || 0;
      if (!isStreamMode) {
        if (trackData[currentIndex]) {
          virtualTime = trackTimestamps[currentIndex] || 0;
          renderCarAt(currentIndex, true);
          updatePlaybackTrail(true);
        }
      } else {
        const localIdx = currentIndex - streamWindowOffset;
        if (localIdx >= 0 && localIdx < trackData.length) {
          virtualTime = trackTimestamps[localIdx] || 0;
          renderCarAt(localIdx, true);
          updatePlaybackTrail(true);
        } else {
          if (seekDebounceTimer) clearTimeout(seekDebounceTimer);
          const targetIdx = currentIndex;
          seekDebounceTimer = setTimeout(() => seekStreamBufferTo(targetIdx), 120);
        }
      }
    });
    const endSeek = () => { isUserSeeking = false; updatePlaybackTrail(true); };
    slider.addEventListener('change', endSeek);
    slider.addEventListener('mouseup', endSeek);
    slider.addEventListener('touchend', endSeek);
  }

  selYear?.addEventListener('change', () => {
    updatePlaybackMonths();
    const d = getSelectedPlaybackDay();
    if (d) loadTrackForDay(d);
  });
  selMonth?.addEventListener('change', () => {
    updatePlaybackDays();
    const d = getSelectedPlaybackDay();
    if (d) loadTrackForDay(d);
  });
  selDay?.addEventListener('change', () => {
    const d = getSelectedPlaybackDay();
    if (d) loadTrackForDay(d);
  });

  if (speedMultiplier) {
    const onSpeedChange = () => {
      lastWallClockTime = performance.now();
      const lIdx = getLocalIndex();
      if (lIdx >= 0 && lIdx < trackTimestamps.length && !Number.isNaN(trackTimestamps[lIdx])) {
        virtualTime = trackTimestamps[lIdx];
      }
    };
    speedMultiplier.addEventListener('input', onSpeedChange);
    speedMultiplier.addEventListener('change', onSpeedChange);
  }

  satViewSelect?.addEventListener('change', () => {
    const pt = getCurrentTrackPoint();
    if (pt) updateSatellites(pt);
  });

  document.getElementById('btn-toggle-hud')?.addEventListener('click', (e) => {
    if (!hudPanelEl) return;
    hudPanelEl.classList.toggle('hud-collapsed');
    e.currentTarget.textContent = hudPanelEl.classList.contains('hud-collapsed') ? '▸' : '▾';
  });

  document.getElementById('btn-playback-export-day')?.addEventListener('click', () => {
    const curDay = getSelectedPlaybackDay();
    if (!curDay || curDay === '0') events.emit(EVENTS.EXPORT_OPEN, { scope: 'all' });
    else if (/^\d{4}$/.test(curDay)) events.emit(EVENTS.EXPORT_OPEN, { scope: 'year', year: curDay });
    else if (/^\d{4}-\d{2}$/.test(curDay)) {
      const [y, m] = curDay.split('-');
      events.emit(EVENTS.EXPORT_OPEN, { scope: 'month', year: y, month: m });
    } else {
      events.emit(EVENTS.EXPORT_OPEN, { scope: 'day', day: curDay });
    }
  });

  chkDropPoints?.addEventListener('change', () => {
    if (!chkDropPoints.checked) {
      map.getSource('playback-trail-source')?.setData({ type: 'FeatureCollection', features: [] });
      lastTrailUpdatedIndex = -1;
    } else {
      ensurePlaybackTrailLayers();
      updatePlaybackTrail(true);
    }
  });

  chkFollow?.addEventListener('change', () => {
    if (chkFollow.checked) {
      map.scrollZoom?.enable({ around: 'center' });
      if (getCurrentTrackPoint()) renderCarAt(getLocalIndex(), true);
    } else {
      map.scrollZoom?.enable();
    }
  });

  bottomControlsEl?.addEventListener('wheel', (e) => {
    if (e.target.tagName === 'SELECT' || e.target.type === 'range') return;
    if (!isPlaybackActive) return;
    lastWheelScrollTime = performance.now();
    const targetZoom = Math.min(map.getMaxZoom(), Math.max(map.getMinZoom(), map.getZoom() + (e.deltaY < 0 ? 0.35 : -0.35)));
    map.easeTo({ zoom: targetZoom, duration: 200 });
    e.preventDefault();
  }, { passive: false });

  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && isPlaybackActive) {
      e.preventDefault();
      closePlaybackMode();
    }
  });

  const resetAndReload = () => {
    availableDates = [];
    datesTree = null;
    loadedDatesContextKey = null;
    if (isPlaybackActive) loadDates();
  };

  events.on(EVENTS.PLAYBACK_OPEN, openPlaybackMode);
  events.on(EVENTS.PLAYBACK_CLOSE, closePlaybackMode);
  events.on(EVENTS.AUTH_CHANGED, resetAndReload);
  events.on(EVENTS.PROFILE_CHANGED, resetAndReload);
  events.on(EVENTS.TRACKS_UPDATED, resetAndReload);

  const params = new URLSearchParams(window.location.search);
  if (params.get('mode') === 'playback' || params.get('playback') === '1') {
    openPlaybackMode();
  }

  return { openPlaybackMode, closePlaybackMode, getSelectedPlaybackDay };
}
