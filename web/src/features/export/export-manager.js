import { apiJson } from '../../core/api.js';
import { downloadBlob, setModalOpen } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import { MONTH_NAMES, sanitizeDatesTree } from '../../core/geo.js';
import { getActiveProfileId, isAuthenticated } from '../auth/session.js';
import {
  cleanAndSanitizeSpeeds,
  computeLocationSpeeds,
  computeRouteStats,
  generateCsvString,
  generateGeoJsonString,
  generateGpxString,
  generateHtmlString,
  generateKmlString,
  generatePngBlob,
  generateSvgString,
  getTrackColor,
  optimizePointsForExport,
  splitIntoContiguousSegments
} from './formatters.js';

async function generateGifBlob(points, segments, stats, titleText, scopeName, options = {}, onProgress = null) {
  if (!segments?.length) throw new Error('Brak segmentów trasy do wygenerowania animacji GIF.');

  const W = 640;
  const H = 400;
  const canvas = document.createElement('canvas');
  canvas.width = W;
  canvas.height = H;
  const ctx = canvas.getContext('2d', { willReadFrequently: true });

  const [minLon, minLat, maxLon, maxLat] = stats.bounds;
  const cosLat = Math.max(0.1, Math.cos((((minLat + maxLat) / 2) * Math.PI) / 180));
  const mapX = 30;
  const mapY = 70;
  const mapW = W - 60;
  const mapH = H - 100;
  const spanLon = Math.max(0.0001, (maxLon - minLon) * cosLat);
  const spanLat = Math.max(0.0001, maxLat - minLat);
  const scale = Math.min((mapW - 40) / spanLon, (mapH - 40) / spanLat);
  const offsetX = mapX + (mapW - spanLon * scale) / 2;
  const offsetY = mapY + (mapH - spanLat * scale) / 2;
  const toScreen = (lon, lat) => [offsetX + (lon - minLon) * cosLat * scale, offsetY + (maxLat - lat) * scale];

  const allLines = [];
  for (const seg of segments) {
    if (seg.length < 2) continue;
    let [lastX, lastY] = toScreen(seg[0].lon, seg[0].lat);
    let lastPt = seg[0];
    for (let i = 1; i < seg.length; i++) {
      const [sx, sy] = toScreen(seg[i].lon, seg[i].lat);
      if (i === seg.length - 1 || (sx - lastX) ** 2 + (sy - lastY) ** 2 >= 0.55) {
        allLines.push({ p0: lastPt, p1: seg[i], x0: lastX, y0: lastY, x1: sx, y1: sy, color: getTrackColor(seg[i], options, stats) });
        lastX = sx;
        lastY = sy;
        lastPt = seg[i];
      }
    }
  }

  const durSec = Math.max(0.5, Math.min(60, parseFloat(options.gifDurationSec) || 4.0));
  const maxMb = parseFloat(options.gifMaxMb ?? 5.0);
  const maxBytes = !Number.isNaN(maxMb) && maxMb > 0 ? Math.round(maxMb * 1024 * 1024) : 0;
  let totalFrames = Math.max(20, Math.min(180, Math.round(durSec * (durSec <= 4.0 ? 24 : 20))));
  if (maxBytes > 0) totalFrames = Math.min(totalFrames, Math.max(16, Math.floor((maxBytes * 0.92) / 24000)));
  const delayHund = Math.max(2, Math.round((durSec * 100) / totalFrames));

  const framePayloads = [];
  const transferables = [];

  for (let f = 0; f < totalFrames; f++) {
    const progress = f / Math.max(1, totalFrames - 1);
    const linesToDraw = Math.round(progress * allLines.length);

    ctx.fillStyle = '#090d16';
    ctx.fillRect(0, 0, W, H);
    ctx.fillStyle = '#0f172a';
    ctx.strokeStyle = '#1e293b';
    ctx.lineWidth = 1;
    ctx.beginPath();
    ctx.roundRect(mapX, mapY, mapW, mapH, 6);
    ctx.fill();
    ctx.stroke();

    ctx.lineWidth = 3.5;
    ctx.lineCap = 'round';
    ctx.lineJoin = 'round';
    for (let i = 0; i < linesToDraw; i++) {
      const l = allLines[i];
      ctx.strokeStyle = l.color;
      ctx.beginPath();
      ctx.moveTo(l.x0, l.y0);
      ctx.lineTo(l.x1, l.y1);
      ctx.stroke();
    }

    const currPt = linesToDraw > 0 ? allLines[linesToDraw - 1].p1 : points[0];
    if (currPt) {
      const [carX, carY] = toScreen(currPt.lon, currPt.lat);
      ctx.fillStyle = 'rgba(56, 189, 248, 0.35)';
      ctx.beginPath(); ctx.arc(carX, carY, 8, 0, Math.PI * 2); ctx.fill();
      ctx.fillStyle = '#38bdf8';
      ctx.beginPath(); ctx.arc(carX, carY, 4.5, 0, Math.PI * 2); ctx.fill();
      ctx.strokeStyle = '#ffffff'; ctx.lineWidth = 1.5; ctx.stroke();
    }

    ctx.fillStyle = '#1e293b';
    ctx.fillRect(0, H - 6, W, 6);
    ctx.fillStyle = '#38bdf8';
    ctx.fillRect(0, H - 6, W * progress, 6);

    ctx.fillStyle = 'rgba(15, 23, 42, 0.92)';
    ctx.strokeStyle = 'rgba(56, 189, 248, 0.35)';
    ctx.beginPath();
    ctx.roundRect(mapX, 10, mapW, 48, 6);
    ctx.fill();
    ctx.stroke();
    ctx.fillStyle = '#94a3b8';
    ctx.font = '600 11px system-ui, sans-serif';
    ctx.fillText(`NNAPER REPLAY • ${String(titleText || '').toUpperCase()}`, mapX + 14, 29);

    const imgData = ctx.getImageData(0, 0, W, H);
    const copyBuf = imgData.data.buffer.slice(0);
    framePayloads.push({ buffer: copyBuf, delay: delayHund });
    transferables.push(copyBuf);

    if (onProgress) onProgress(Math.round(((f + 1) / (totalFrames + 1)) * 65));
    if (f % 4 === 0) await new Promise((r) => setTimeout(r, 0));
  }

  // Final hold frame (750ms)
  const holdImg = ctx.getImageData(0, 0, W, H);
  const holdBuf = holdImg.data.buffer.slice(0);
  framePayloads.push({ buffer: holdBuf, delay: 75 });
  transferables.push(holdBuf);

  if (onProgress) onProgress(70);

  return new Promise((resolve, reject) => {
    const worker = new Worker(new URL('./gif-worker.js', import.meta.url), { type: 'module' });
    worker.onmessage = (ev) => {
      worker.terminate();
      if (ev.data?.ok) {
        if (onProgress) onProgress(100);
        resolve(new Blob([ev.data.buffer], { type: 'image/gif' }));
      } else {
        reject(new Error(ev.data?.error || 'Błąd kodowania GIF'));
      }
    };
    worker.onerror = (err) => {
      worker.terminate();
      reject(new Error(err.message || 'Błąd Web Workera GIF'));
    };
    worker.postMessage({ width: W, height: H, frames: framePayloads, maxBytes, durSec }, transferables);
  });
}

export function initExportManager({ getSelectedPlaybackDay, getActiveSelectedDays } = {}) {
  const modalBackdrop = document.getElementById('export-modal-backdrop');
  const btnClose = document.getElementById('btn-close-export');
  const btnCancel = document.getElementById('btn-cancel-export');
  const btnDoExport = document.getElementById('btn-do-export');

  const selDayYear = document.getElementById('export-sel-day-year');
  const selDayMonth = document.getElementById('export-sel-day-month');
  const selDayDay = document.getElementById('export-sel-day-day');
  const selYear = document.getElementById('export-sel-year');
  const selYearM = document.getElementById('export-sel-year-m');
  const selMonth = document.getElementById('export-sel-month');

  const exportOptionsBox = document.getElementById('export-options-box');
  const colorModeRow = document.getElementById('opt-color-mode-row');
  const selColorMode = document.getElementById('export-opt-color-mode');
  const inSingleColor = document.getElementById('export-opt-single-color');
  const selSpeedOverlap = document.getElementById('export-opt-speed-overlap');
  const speedOverlapRow = document.getElementById('opt-speed-overlap-row');
  const selGifPreset = document.getElementById('export-opt-gif-preset');
  const inGifDuration = document.getElementById('export-opt-gif-duration');
  const inGifMaxMb = document.getElementById('export-opt-gif-max-mb');
  const gifSpeedRow = document.getElementById('opt-gif-speed-row');
  const statusBox = document.getElementById('export-status-box');
  const statusText = document.getElementById('export-status-text');
  const progressFill = document.getElementById('export-progress-fill');

  let cachedDatesTree = null;
  let activeScope = 'day';
  let activeFormat = 'html';

  async function loadDatesTree(force = false) {
    if (cachedDatesTree && !force && Object.keys(cachedDatesTree).length > 0) return cachedDatesTree;
    try {
      const params = new URLSearchParams();
      const profId = getActiveProfileId();
      if (profId) params.set('profile_id', profId);
      const raw = await apiJson(`/api/dates-tree${params.toString() ? `?${params.toString()}` : ''}`, { cache: 'no-store' });
      cachedDatesTree = sanitizeDatesTree(raw);
    } catch {
      cachedDatesTree = {};
    }
    return cachedDatesTree;
  }

  function getSelectedDay() {
    const y = selDayYear?.value || '';
    const m = selDayMonth?.value || '';
    const d = selDayDay?.value || '';
    if (!y || !m || !d) return '';
    return `${y}-${String(m).padStart(2, '0')}-${String(d).padStart(2, '0')}`;
  }

  function updateDayDays(preDay = null) {
    if (!selDayYear || !selDayMonth || !selDayDay || !cachedDatesTree) return;
    const days = cachedDatesTree[selDayYear.value]?.[selDayMonth.value] ? [...cachedDatesTree[selDayYear.value][selDayMonth.value]].sort().reverse() : [];
    selDayDay.innerHTML = days.length ? '' : '<option value="">Brak dni</option>';
    days.forEach((d) => { const o = document.createElement('option'); o.value = d; o.textContent = d; selDayDay.appendChild(o); });
    const dPad = preDay ? String(preDay).padStart(2, '0') : '';
    if (dPad && days.includes(dPad)) selDayDay.value = dPad;
    else if (days.length) selDayDay.value = days[0];
  }

  function updateDayMonths(preMonth = null, preDay = null) {
    if (!selDayYear || !selDayMonth || !cachedDatesTree) return;
    const months = cachedDatesTree[selDayYear.value] ? Object.keys(cachedDatesTree[selDayYear.value]).sort().reverse() : [];
    selDayMonth.innerHTML = months.length ? '' : '<option value="">Brak miesięcy</option>';
    months.forEach((m) => { const o = document.createElement('option'); o.value = m; o.textContent = `${m} - ${MONTH_NAMES[m] || m}`; selDayMonth.appendChild(o); });
    const mPad = preMonth ? String(preMonth).padStart(2, '0') : '';
    if (mPad && months.includes(mPad)) selDayMonth.value = mPad;
    else if (months.length) selDayMonth.value = months[0];
    updateDayDays(preDay);
  }

  function updateMonthSelect(preMonth = null) {
    if (!selYearM || !selMonth || !cachedDatesTree) return;
    const months = cachedDatesTree[selYearM.value] ? Object.keys(cachedDatesTree[selYearM.value]).sort().reverse() : [];
    selMonth.innerHTML = months.length ? '' : '<option value="">Brak miesięcy</option>';
    months.forEach((m) => { const o = document.createElement('option'); o.value = m; o.textContent = `${m} - ${MONTH_NAMES[m] || m}`; selMonth.appendChild(o); });
    const mPad = preMonth ? String(preMonth).padStart(2, '0') : '';
    if (mPad && months.includes(mPad)) selMonth.value = mPad;
    else if (months.length) selMonth.value = months[0];
  }

  async function populateScopeControls(preselect = {}) {
    const tree = await loadDatesTree();
    const years = Object.keys(tree).sort().reverse();
    let preY = null;
    let preM = null;
    let preD = null;
    const sourceDay = preselect.day || getSelectedPlaybackDay?.();
    if (sourceDay && /^\d{4}-\d{2}-\d{2}$/.test(String(sourceDay))) {
      [preY, preM, preD] = String(sourceDay).split('-');
    }

    const fillYears = (sel, prefix = '', targetY = null) => {
      if (!sel) return;
      sel.innerHTML = years.length ? '' : '<option value="">Brak lat</option>';
      years.forEach((y) => { const o = document.createElement('option'); o.value = y; o.textContent = `${prefix}${y}`; sel.appendChild(o); });
      if (targetY && years.includes(String(targetY))) sel.value = String(targetY);
      else if (years.length) sel.value = years[0];
    };

    fillYears(selDayYear, '', preY);
    updateDayMonths(preM, preD);
    fillYears(selYear, 'Rok ', preselect.year);
    fillYears(selYearM, '', preselect.year);
    updateMonthSelect(preselect.month);
  }

  function updateOptionVisibility() {
    const isStaticVisual = activeFormat === 'png' || activeFormat === 'svg' || activeFormat === 'gif';
    if (colorModeRow) colorModeRow.style.display = isStaticVisual ? 'flex' : 'none';
    if (inSingleColor) inSingleColor.style.display = isStaticVisual && selColorMode?.value === 'single' ? 'inline-block' : 'none';
    if (speedOverlapRow) speedOverlapRow.style.display = isStaticVisual && selColorMode?.value === 'speed' ? 'flex' : 'none';
    if (gifSpeedRow) gifSpeedRow.style.display = activeFormat === 'gif' ? 'flex' : 'none';
    if (exportOptionsBox) exportOptionsBox.style.display = isStaticVisual ? 'block' : 'none';
  }

  function setScope(scope) {
    activeScope = scope;
    document.querySelectorAll('.scope-tab').forEach((t) => t.classList.toggle('active', t.getAttribute('data-scope') === scope));
    ['day', 'month', 'year', 'all', 'active'].forEach((k) => {
      const box = document.getElementById(`export-scope-${k}-box`);
      if (box) box.style.display = k === scope ? 'block' : 'none';
    });
    updateOptionVisibility();
  }

  function setFormat(fmt) {
    activeFormat = fmt;
    document.querySelectorAll('.format-card').forEach((c) => c.classList.toggle('active', c.getAttribute('data-format') === fmt));
    updateOptionVisibility();
  }

  function openExportModal(params = {}) {
    if (!isAuthenticated()) {
      window.alert('Musisz być zalogowany, aby eksportować zarejestrowane trasy.');
      return;
    }
    setModalOpen(modalBackdrop, true);
    if (statusBox) statusBox.style.display = 'none';
    populateScopeControls(params).then(() => {
      setScope(params.scope || (params.day ? 'day' : params.month ? 'month' : params.year ? 'year' : activeScope));
    });
    setFormat(params.format || activeFormat || 'html');
  }

  function closeExportModal() {
    setModalOpen(modalBackdrop, false);
  }

  async function performExport() {
    if (!isAuthenticated()) return;
    if (btnDoExport) btnDoExport.disabled = true;
    if (statusBox) statusBox.style.display = 'block';
    if (progressFill) progressFill.style.width = '15%';
    if (statusText) statusText.textContent = 'Pobieranie punktów trasy z bazy...';

    const options = {
      colorMode: activeFormat === 'html' ? 'speed' : (selColorMode?.value || 'speed'),
      singleColor: activeFormat === 'html' ? '#06b6d4' : (inSingleColor?.value || '#06b6d4'),
      speedOverlap: activeFormat === 'html' ? 'max' : (selSpeedOverlap?.value || 'max'),
      gifDurationSec: parseFloat(inGifDuration?.value || '4.0') || 4.0,
      gifMaxMb: parseFloat(inGifMaxMb?.value || '5.0') || 5.0
    };

    try {
      const queryParams = new URLSearchParams({ scope: activeScope === 'active' ? 'days' : activeScope });
      const profileId = getActiveProfileId();
      if (profileId) queryParams.set('profile_id', profileId);

      let title = 'Trasa';
      let scopeFilename = 'trasa';
      if (activeScope === 'day') {
        const d = getSelectedDay();
        if (!d) throw new Error('Nie wybrano dnia do eksportu.');
        queryParams.set('day', d);
        title = `Dzień: ${d}`;
        scopeFilename = d;
      } else if (activeScope === 'month') {
        const y = selYearM?.value;
        const m = selMonth?.value;
        if (!y || !m) throw new Error('Nie wybrano roku lub miesiąca.');
        queryParams.set('year', y);
        queryParams.set('month', m);
        title = `Miesiąc: ${MONTH_NAMES[m] || m} ${y}`;
        scopeFilename = `${y}-${m}`;
      } else if (activeScope === 'year') {
        const y = selYear?.value;
        if (!y) throw new Error('Nie wybrano roku.');
        queryParams.set('year', y);
        title = `Rok: ${y}`;
        scopeFilename = y;
      } else if (activeScope === 'active') {
        const activeDays = getActiveSelectedDays?.() || [];
        if (!activeDays.length) throw new Error('Brak aktywnych dni w filtrze mapy. Zaznacz dni w lewym panelu.');
        queryParams.set('days', activeDays.join(','));
        title = `Aktywne filtry (${activeDays.length} dni)`;
        scopeFilename = `aktywne_${activeDays.length}_dni`;
      } else {
        title = 'Wszystkie zarejestrowane trasy';
        scopeFilename = 'wszystko';
      }

      if (progressFill) progressFill.style.width = '35%';
      let thinned = '';
      const rawPoints = await apiJson(`/api/export-data?${queryParams.toString()}`, {
        method: 'GET',
        timeoutMs: 120000,
        onResponse: (res) => {
          const step = Number(res.headers.get('X-Export-Step')) || 1;
          const total = Number(res.headers.get('X-Export-Total')) || 0;
          if (step > 1) thinned = `Okres ma ${total.toLocaleString('pl-PL')} punktów, więc plik zawiera co ${step}. punkt z całego okresu. Pełny zapis uzyskasz, eksportując krótsze okresy.`;
        }
      });
      if (!Array.isArray(rawPoints) || !rawPoints.length) throw new Error('Brak punktów telemetrycznych w wybranym okresie.');

      let points = rawPoints
        .map((p) => ({ ...p, lat: Number(p.lat), lon: Number(p.lon), speed_kmh: Number(p.speed_kmh) || 0 }))
        .filter((p) => Number.isFinite(p.lat) && Number.isFinite(p.lon) && p.lat >= -90 && p.lat <= 90 && p.lon >= -180 && p.lon <= 180 && !(Math.abs(p.lat) < 1 && Math.abs(p.lon) < 1));
      if (!points.length) throw new Error('Brak prawidłowych współrzędnych GPS w wybranym okresie.');

      if (statusText) statusText.textContent = `Przetwarzanie ${points.length} punktów...`;
      if (progressFill) progressFill.style.width = '55%';

      cleanAndSanitizeSpeeds(points);
      points = optimizePointsForExport(points, activeScope);
      if (options.colorMode === 'speed') computeLocationSpeeds(points, options.speedOverlap);

      const segments = splitIntoContiguousSegments(points);
      const stats = computeRouteStats(points, segments);
      if (statusText) statusText.textContent = `Generowanie formatu ${activeFormat.toUpperCase()}...`;

      let blob;
      if (activeFormat === 'html') blob = new Blob([generateHtmlString(points, segments, stats, title, activeScope, options)], { type: 'text/html;charset=utf-8' });
      else if (activeFormat === 'svg') blob = new Blob([generateSvgString(points, segments, stats, title, options)], { type: 'image/svg+xml;charset=utf-8' });
      else if (activeFormat === 'png') blob = await generatePngBlob(points, segments, stats, title, options);
      else if (activeFormat === 'gif') {
        blob = await generateGifBlob(points, segments, stats, title, activeScope, options, (pct) => {
          if (progressFill) progressFill.style.width = `${55 + pct * 0.4}%`;
          if (statusText) statusText.textContent = `Renderowanie klatek GIF (${pct}%)...`;
        });
      } else if (activeFormat === 'gpx') blob = new Blob([generateGpxString(points, segments, title)], { type: 'application/gpx+xml;charset=utf-8' });
      else if (activeFormat === 'csv') blob = new Blob([generateCsvString(points)], { type: 'text/csv;charset=utf-8' });
      else if (activeFormat === 'geojson') blob = new Blob([generateGeoJsonString(points, segments, stats, title)], { type: 'application/geo+json;charset=utf-8' });
      else if (activeFormat === 'kml') blob = new Blob([generateKmlString(points, segments, title, options)], { type: 'application/vnd.google-earth.kml+xml;charset=utf-8' });
      else throw new Error(`Nieznany format: ${activeFormat}`);

      if (progressFill) progressFill.style.width = '100%';
      if (statusText) statusText.textContent = 'Pobieranie pliku...';
      downloadBlob(blob, `trasa_${scopeFilename}.${activeFormat}`);
      if (thinned) {
        if (statusText) statusText.textContent = thinned;
      } else {
        setTimeout(closeExportModal, 1000);
      }
    } catch (err) {
      if (statusText) statusText.textContent = `Błąd: ${err.message}`;
      if (progressFill) progressFill.style.width = '0%';
    } finally {
      if (btnDoExport) btnDoExport.disabled = false;
    }
  }

  selDayYear?.addEventListener('change', () => updateDayMonths());
  selDayMonth?.addEventListener('change', () => updateDayDays());
  selYearM?.addEventListener('change', () => updateMonthSelect());
  selColorMode?.addEventListener('change', updateOptionVisibility);
  selGifPreset?.addEventListener('change', () => {
    const mapPreset = { 'auto-5mb': ['5.0', '4.0'], 'messenger-2mb': ['2.0', '3.0'], 'discord-8mb': ['8.0', '5.0'], 'hq-15mb': ['15.0', '6.0'] };
    const vals = mapPreset[selGifPreset.value];
    if (vals) {
      if (inGifMaxMb) inGifMaxMb.value = vals[0];
      if (inGifDuration) inGifDuration.value = vals[1];
    }
  });

  document.querySelectorAll('.scope-tab').forEach((tab) => tab.addEventListener('click', () => setScope(tab.getAttribute('data-scope'))));
  document.querySelectorAll('.format-card').forEach((card) => card.addEventListener('click', () => setFormat(card.getAttribute('data-format'))));
  btnClose?.addEventListener('click', closeExportModal);
  btnCancel?.addEventListener('click', closeExportModal);
  btnDoExport?.addEventListener('click', performExport);
  modalBackdrop?.addEventListener('click', (e) => { if (e.target === modalBackdrop) closeExportModal(); });
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && modalBackdrop && modalBackdrop.style.display !== 'none') closeExportModal();
  });

  const clearCache = () => { cachedDatesTree = null; };
  events.on(EVENTS.EXPORT_OPEN, openExportModal);
  events.on(EVENTS.AUTH_CHANGED, clearCache);
  events.on(EVENTS.PROFILE_CHANGED, clearCache);
  events.on(EVENTS.TRACKS_UPDATED, clearCache);

  return { open: openExportModal, close: closeExportModal };
}
