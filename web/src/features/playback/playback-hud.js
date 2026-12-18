import { haversineKm } from '../../core/geo.js';

function getGColor(absVal) {
  if (absVal < 0.35) return '#38bdf8';
  if (absVal < 0.75) return '#f59e0b';
  return '#ef4444';
}

export function buildTimestampsArray(data) {
  const arr = new Float64Array(data.length);
  for (let i = 0; i < data.length; i++) {
    arr[i] = data[i]?.timestamp ? Date.parse(data[i].timestamp) : NaN;
  }
  return arr;
}

export function createPlaybackHud(state, dom) {
  function buildGgBackgroundCache() {
    if (!dom.hudGgCanvas) return;
    const W = dom.hudGgCanvas.width;
    const H = dom.hudGgCanvas.height;
    const cx = W / 2;
    const cy = H / 2;
    const r = 46;

    if (!state.ggBgCanvas) {
      state.ggBgCanvas = document.createElement('canvas');
      state.ggBgCanvas.width = W;
      state.ggBgCanvas.height = H;
    }
    const ctx = state.ggBgCanvas.getContext('2d');
    ctx.clearRect(0, 0, W, H);

    ctx.fillStyle = '#090d16';
    ctx.beginPath();
    ctx.arc(cx, cy, cx, 0, Math.PI * 2);
    ctx.fill();

    const maxScale = Math.max(1.0, Math.ceil(Math.max(state.chartStats.maxLatG || 0, state.chartStats.maxLonG || 0) * 2) / 2);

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

    if (state.trackData.length) {
      ctx.fillStyle = 'rgba(56, 189, 248, 0.28)';
      const step = Math.max(1, Math.floor(state.trackData.length / 2000));
      for (let i = 0; i < state.trackData.length; i += step) {
        const p = state.trackData[i];
        if (p.g_x != null && p.g_y != null) {
          const dotX = cx + (Number(p.g_y) / maxScale) * r;
          const dotY = cy - (Number(p.g_x) / maxScale) * r;
          ctx.fillRect(dotX - 1, dotY - 1, 2, 2);
        }
      }
    }
  }

  function drawPlaybackHudGG(pt) {
    if (!dom.hudGgCanvas) return;
    const ctx = dom.hudGgCanvas.getContext('2d');
    const W = dom.hudGgCanvas.width;
    const H = dom.hudGgCanvas.height;
    const cx = W / 2;
    const cy = H / 2;
    const r = 46;

    ctx.clearRect(0, 0, W, H);
    if (!state.ggBgCanvas) buildGgBackgroundCache();
    if (state.ggBgCanvas) ctx.drawImage(state.ggBgCanvas, 0, 0);

    const maxScale = Math.max(1.0, Math.ceil(Math.max(state.chartStats.maxLatG || 0, state.chartStats.maxLonG || 0) * 2) / 2);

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

      if (dom.gCircleWrapper) {
        dom.gCircleWrapper.title = `Diagram G-G: ${g2D.toFixed(3)} G (X: ${gx >= 0 ? '+' : ''}${gx.toFixed(2)}G, Y: ${gy >= 0 ? '+' : ''}${gy.toFixed(2)}G)`;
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
    updateBarAxis(gxRaw != null ? Number(gxRaw) : NaN, dom.gFillX, dom.gCursorX, dom.gTrackX, 'X');
    updateBarAxis(gyRaw != null ? Number(gyRaw) : NaN, dom.gFillY, dom.gCursorY, dom.gTrackY, 'Y');
    updateBarAxis(gzRaw != null ? Number(gzRaw) : NaN, dom.gFillZ, dom.gCursorZ, dom.gTrackZ, 'Z');
    drawPlaybackHudGG(localIdx != null && state.trackData[localIdx] ? state.trackData[localIdx] : null);
  }

  function recomputeWindowCumulativeStats() {
    const n = state.trackData.length;
    state.cumDistKm = new Float64Array(n);
    state.cumSpeedSum = new Float64Array(n);
    state.cumUniqueKm = new Float64Array(n);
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
      const pt = state.trackData[i];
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
        dist += haversineKm(state.trackData[i - 1].lat, state.trackData[i - 1].lon, pt.lat, pt.lon);
      }
      state.cumDistKm[i] = dist;
      state.cumSpeedSum[i] = speedSum;
      visitedGrid.add(`${Math.floor(pt.lon * 4000)},${Math.floor(pt.lat * 4000)}`);
      state.cumUniqueKm[i] = visitedGrid.size * 0.0235;
    }

    state.chartStats = { maxLatG: maxGy, maxLonG: maxGx };
    buildGgBackgroundCache();

    if (dom.hudMaxSpeed) dom.hudMaxSpeed.textContent = `${maxSpeed.toFixed(1)} km/h`;
    if (dom.hudMaxAltitude) dom.hudMaxAltitude.textContent = hasAlt ? `${maxAlt.toFixed(1)} m` : '-- m';
    if (dom.hudMaxG) dom.hudMaxG.textContent = hasG ? `${maxGTotal.toFixed(3)} G` : '--';
    if (dom.hudMaxGxyz) dom.hudMaxGxyz.textContent = hasG ? `${maxGx.toFixed(2)} / ${maxGy.toFixed(2)} / ${maxGz.toFixed(2)} G` : '--';
  }

  function clearHudTelemetry() {
    if (dom.hudDist) dom.hudDist.textContent = '0.00 km';
    if (dom.hudAvgSpeed) dom.hudAvgSpeed.textContent = '0.0 km/h';
    if (dom.hudUniqueKm) dom.hudUniqueKm.textContent = '0.00 km';
    if (dom.hudSpeed) dom.hudSpeed.textContent = '0.0 km/h';
    if (dom.hudAltitude) dom.hudAltitude.textContent = '-- m';
    if (dom.hudTime) dom.hudTime.textContent = '--:--:--';
    updateGraphicalGForces(null, null, null, null);
  }

  return {
    drawPlaybackHudGG,
    updateGraphicalGForces,
    recomputeWindowCumulativeStats,
    clearHudTelemetry
  };
}
