import { escapeHtml } from '../../core/dom.js';
import { isAuthenticated } from '../auth/session.js';
import { formatBytes } from './parser-file-collector.js';

const SUCCESS_CHECK_SVG = '<svg width="32" height="32" viewBox="0 0 24 24" fill="none" stroke="#22c55e" stroke-width="2.5" aria-hidden="true"><polyline points="20 6 9 17 4 12"></polyline></svg>';
const ERROR_ICON_SVG = '<svg width="32" height="32" viewBox="0 0 24 24" fill="none" stroke="#ef4444" stroke-width="2.5" aria-hidden="true"><circle cx="12" cy="12" r="10"/><line x1="15" y1="9" x2="9" y2="15"/><line x1="9" y1="9" x2="15" y2="15"/></svg>';

export function getBadgeForItem(item) {
  if (item.status === 'reading' || item.status === 'uploading') return { cls: 'badge-uploading', text: 'Wysyłanie...' };
  if (item.status === 'writing') return { cls: 'badge-writing', text: 'Zapis na dysku...' };
  if (item.status === 'parsing') return { cls: 'badge-running', text: 'Parsowanie...' };
  if (item.status === 'matching') return { cls: 'badge-matching', text: 'OSRM Match...' };
  if (item.status === 'saving') return { cls: 'badge-saving', text: 'Zapis DB...' };
  if (item.status === 'done') return { cls: 'badge-done', text: `${item.epochs || 0} pkt` };
  if (item.status === 'error') return { cls: 'badge-error', text: 'Błąd' };
  if (item.prevParsed && item.status === 'queued') return { cls: 'badge-parsed', text: 'W bazie' };
  return { cls: 'badge-queued', text: 'W kolejce' };
}

export function updateMenuButtonRunningState(isRunning, job) {
  document.querySelectorAll('#btn-open-parser, .btn-trigger-parser').forEach((btn) => {
    if (isRunning && job) {
      const pct = Math.max(0, Math.min(100, Number(job.percent) || 0));
      btn.innerHTML = `<span class="parser-running-btn-wrap"><span class="running-dot"></span>Parsowanie (${pct}%)</span>`;
    } else {
      btn.innerHTML = '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="17 8 12 3 7 8"/><line x1="12" y1="3" x2="12" y2="15"/></svg><span>Parsowanie plików</span>';
    }
  });
}

export function createParserProgressUI(dom) {
  const {
    queueSection, queueCountBadge, fileListContainer, btnStart, btnViewMap,
    csvInfoCard, dropzoneEl, currentStageEl, overallPercentEl, overallFillEl,
    metricFiles, metricEta, successBox, successDetails
  } = dom;

  function updateCsvInfoCardVisibility(queue, isProcessing) {
    if (!csvInfoCard) return;
    if (queue.some((q) => q.status === 'error' && q.name?.toLowerCase().endsWith('.csv'))) { csvInfoCard.style.display = 'block'; return; }
    if (isProcessing || (queue.length > 0 && queue.every((q) => q.status === 'done')) || (dropzoneEl && dropzoneEl.style.display === 'none')) {
      csvInfoCard.style.display = 'none';
      return;
    }
    csvInfoCard.style.display = 'block';
  }

  function updateFileRow(item) {
    const row = document.getElementById(`row-${item.id}`);
    const badge = document.getElementById(`badge-${item.id}`);
    const msg = document.getElementById(`msg-${item.id}`);
    const fill = document.getElementById(`fill-${item.id}`);
    if (row) row.className = `parser-file-row status-${item.status}`;
    if (msg) msg.textContent = item.message;
    if (fill) fill.style.width = `${Math.min(100, Math.max(0, Number(item.percent) || 0))}%`;
    if (badge) {
      const b = getBadgeForItem(item);
      badge.className = `file-badge ${b.cls}`;
      badge.textContent = b.text;
    }
  }

  function renderQueueUI(queue, isProcessing) {
    if (!queueSection || !fileListContainer) return;
    const filtersEl = document.getElementById('parser-col-filters');
    if (filtersEl) filtersEl.style.display = queue.some((item) => /\.(nmea|txt|log)$/i.test(item.name)) ? '' : 'none';
    const csvInfoEl = document.getElementById('parser-col-csv');
    if (csvInfoEl) csvInfoEl.style.display = queue.some((item) => /\.csv$/i.test(item.name)) ? '' : 'none';

    if (queue.length === 0) {
      queueSection.style.display = 'none';
      if (btnStart) btnStart.disabled = true;
      return;
    }

    queueSection.style.display = 'block';
    const totalBytes = queue.reduce((acc, q) => acc + (q.size || 0), 0);
    if (queueCountBadge) {
      const noun = queue.length === 1 ? 'plik' : (queue.length < 5 ? 'pliki' : 'plików');
      queueCountBadge.textContent = `${queue.length} ${noun} (${formatBytes(totalBytes)})`;
    }
    if (btnStart && !isProcessing) btnStart.disabled = !isAuthenticated();

    fileListContainer.innerHTML = '';
    queue.forEach((item) => {
      const row = document.createElement('div');
      row.className = `parser-file-row status-${item.status}`;
      row.id = `row-${item.id}`;
      const badge = getBadgeForItem(item);
      const pct = Math.min(100, Math.max(0, Number(item.percent) || 0));
      row.innerHTML = `
        <div class="file-row-main">
          <div class="file-icon"><svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/></svg></div>
          <div class="file-info-block">
            <div class="file-name" title="${escapeHtml(item.name)}">${escapeHtml(item.name)}</div>
            <div class="file-meta"><span class="file-size">${escapeHtml(formatBytes(item.size))}</span><span class="file-step-msg" id="msg-${escapeHtml(item.id)}">${escapeHtml(item.message)}</span></div>
          </div>
          <div class="file-badge ${badge.cls}" id="badge-${escapeHtml(item.id)}">${escapeHtml(badge.text)}</div>
        </div>
        <div class="file-row-progress"><div class="file-progress-bar" id="fill-${escapeHtml(item.id)}" style="width: ${pct}%;"></div></div>
      `;
      fileListContainer.appendChild(row);
    });
  }

  function updateOverallProgress(queue, currentFilePct = 0) {
    if (!queue.length) return;
    const overallPct = Math.min(100, Math.max(0, Math.round(currentFilePct)));
    if (overallFillEl) overallFillEl.style.width = `${overallPct}%`;
    if (overallPercentEl) overallPercentEl.textContent = `${overallPct}%`;
    if (metricFiles) metricFiles.textContent = `${queue.filter((q) => q.status === 'done').length} / ${queue.length}`;
  }

  function renderFinishedSummary(queue, totalEpochs) {
    const okCnt = queue.filter((q) => q.status === 'done').length;
    const errCnt = queue.filter((q) => q.status === 'error').length;
    if (currentStageEl) {
      if (okCnt > 0 && errCnt === 0) currentStageEl.textContent = 'Wszystkie zadania zostały ukończone sukcesem.';
      else if (okCnt === 0 && errCnt > 0) currentStageEl.textContent = 'Wystąpił błąd podczas przetwarzania plików.';
      else currentStageEl.textContent = 'Przetwarzanie zakończone (część plików z błędami).';
    }
    if (overallFillEl) overallFillEl.style.width = '100%';
    if (overallPercentEl) overallPercentEl.textContent = '100%';
    if (metricEta) metricEta.textContent = '00:00';

    if (successBox && successDetails) {
      successBox.style.display = 'block';
      successBox.classList.toggle('is-error', okCnt === 0 && errCnt > 0);
      successBox.classList.toggle('is-warn', okCnt > 0 && errCnt > 0);
      const iconEl = successBox.querySelector('.success-icon');
      const titleEl = successBox.querySelector('.success-title');
      if (okCnt === 0 && errCnt > 0) {
        if (iconEl) iconEl.innerHTML = ERROR_ICON_SVG;
        if (titleEl) { titleEl.textContent = 'Błąd przetwarzania plików'; titleEl.classList.add('is-error'); titleEl.classList.remove('is-warn'); }
        const firstErr = queue.find((q) => q.error)?.error || 'Szczegóły błędu w liście plików powyżej.';
        successDetails.innerHTML = `<span class="parser-err-title">Nie udało się zaimportować żadnego pliku.</span><br><span class="parser-err-detail">Powód: ${escapeHtml(firstErr)}</span>`;
      } else {
        if (iconEl) iconEl.innerHTML = SUCCESS_CHECK_SVG;
        if (titleEl) { titleEl.textContent = errCnt > 0 ? 'Zakończono z ostrzeżeniami' : 'Parsowanie zakończone sukcesem!'; titleEl.classList.remove('is-error'); titleEl.classList.toggle('is-warn', errCnt > 0); }
        let html = `Pomyślnie przetworzono <strong>${okCnt}</strong> z ${queue.length} plików. Zapisano łącznie <strong>${totalEpochs.toLocaleString('pl-PL')}</strong> nowych punktów telemetrycznych GPS.`;
        if (errCnt > 0) html += ` <span class="parser-err-title">(${errCnt} z błędami)</span>.`;
        successDetails.innerHTML = html;
      }
    }
    if (btnViewMap) btnViewMap.style.display = 'inline-flex';
    updateCsvInfoCardVisibility(queue, false);
  }

  return { updateCsvInfoCardVisibility, updateFileRow, renderQueueUI, updateOverallProgress, renderFinishedSummary };
}
