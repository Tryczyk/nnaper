import { apiJson, apiUrl, getCsrfToken } from '../../core/api.js';
import { escapeHtml, setModalOpen } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import {
  readJSON,
  readSessionJSON,
  readString,
  writeJSON,
  writeSessionJSON,
  writeString
} from '../../core/storage.js';
import { showCreateProfileModal } from '../auth/auth-panel.js';
import {
  createUserProfile,
  fetchUserProfiles,
  getActiveProfileId,
  getCurrentUser,
  isAuthenticated,
  setActiveProfileId
} from '../auth/session.js';
import {
  buildNmeaFilterParams,
  classifyFileBatchType,
  DEFAULT_NMEA_FILTERS,
  detectMatchingPreset,
  FILTER_PRESETS,
  NMEA_FILTER_STORAGE_KEY
} from './nmea-filters.js';

const STORAGE_HISTORY_KEY = 'nnaper_parsed_files_registry';
const NOTIFIED_JOBS_STORAGE_KEY = 'nnaper_parser_notified_jobs';
const SUCCESS_CHECK_SVG = '<svg width="32" height="32" viewBox="0 0 24 24" fill="none" stroke="#22c55e" stroke-width="2.5" aria-hidden="true"><polyline points="20 6 9 17 4 12"></polyline></svg>';
const ERROR_ICON_SVG = '<svg width="32" height="32" viewBox="0 0 24 24" fill="none" stroke="#ef4444" stroke-width="2.5" aria-hidden="true"><circle cx="12" cy="12" r="10"/><line x1="15" y1="9" x2="9" y2="15"/><line x1="9" y1="9" x2="15" y2="15"/></svg>';

function formatBytes(bytes) {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB'];
  const i = Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024)));
  return `${(bytes / Math.pow(1024, i)).toFixed(1)} ${units[i]}`;
}

function formatTime(seconds) {
  if (!seconds || seconds <= 0 || Number.isNaN(seconds)) return '00:00';
  const h = Math.floor(seconds / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  const s = Math.floor(seconds % 60);
  if (h > 0) return `${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
}

function getBadgeForItem(item) {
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

export function initParserManager() {
  const modalEl = document.getElementById('parser-modal');
  const btnClose = document.getElementById('btn-close-parser');
  const btnAbort = document.getElementById('btn-abort-parser');
  const btnStart = document.getElementById('btn-start-parser');
  const btnViewMap = document.getElementById('btn-view-map-parser');

  const dropzoneEl = document.getElementById('parser-dropzone');
  const fileInput = document.getElementById('parser-file-input');
  const folderInput = document.getElementById('parser-folder-input');
  const btnChooseFiles = document.getElementById('btn-choose-files');
  const btnChooseFolder = document.getElementById('btn-choose-folder');

  const authWarningEl = document.getElementById('parser-auth-warning');
  const dupPromptEl = document.getElementById('parser-duplicates-prompt');
  const dupListEl = document.getElementById('parser-duplicates-list');
  const btnDupSkip = document.getElementById('btn-dup-skip');
  const btnDupReparse = document.getElementById('btn-dup-reparse');
  const btnDupCancel = document.getElementById('btn-dup-cancel');

  const queueSection = document.getElementById('parser-queue-section');
  const queueCountBadge = document.getElementById('queue-count-badge');
  const btnClearQueue = document.getElementById('btn-clear-queue');
  const fileListContainer = document.getElementById('parser-file-list');

  const progressSection = document.getElementById('parser-progress-section');
  const currentStageEl = document.getElementById('parser-current-stage');
  const overallPercentEl = document.getElementById('parser-overall-percent');
  const overallFillEl = document.getElementById('parser-overall-fill');
  const activeFileNameEl = document.getElementById('parser-active-file-name');
  const activeFilePctEl = document.getElementById('parser-active-file-pct');
  const activeFillEl = document.getElementById('parser-active-fill');

  const metricFiles = document.getElementById('metric-files-progress');
  const metricElapsed = document.getElementById('metric-elapsed-time');
  const metricEta = document.getElementById('metric-eta-time');
  const metricSpeed = document.getElementById('metric-speed');
  const metricEpochs = document.getElementById('metric-epochs-count');
  const metricData = document.getElementById('metric-data-progress');
  const metricDataLabel = document.getElementById('metric-data-label');

  const successBox = document.getElementById('parser-success-box');
  const successDetails = document.getElementById('parser-success-details');
  const csvInfoCard = document.getElementById('parser-csv-info-card');

  let queue = [];
  let isProcessing = false;
  let isUploading = false;
  let activeXhr = null;
  let activeServerJobId = null;
  let timerInterval = null;
  let pollingInterval = null;
  let startTime = 0;
  let liveRemainingSec = 0;
  let totalEpochsAccumulator = 0;
  let processedFilesCount = 0;
  const serverHistoryCache = {};
  const notifiedFinishedJobIds = new Set(readSessionJSON(NOTIFIED_JOBS_STORAGE_KEY, []) || []);
  const restoredFinishedJobIds = new Set();
  let isSyncingServerJobs = false;

  const savedSpeed = parseFloat(readString('nnaper_measured_parse_speed_mbs', '1.0'));
  let estimatedParsingSpeedMBs = Number.isFinite(savedSpeed) && savedSpeed >= 0.2 && savedSpeed <= 50 ? savedSpeed : 1.0;

  function getLocalHistory() {
    const user = getCurrentUser();
    const userKey = user?.user_id || 'guest';
    return readJSON(`${STORAGE_HISTORY_KEY}_${userKey}`, {}) || {};
  }

  function saveLocalHistory(name, size, epochs, profileId, profileName) {
    const user = getCurrentUser();
    const userKey = user?.user_id || 'guest';
    const pid = profileId || getActiveProfileId() || '';
    const hist = getLocalHistory();
    const key = `${pid}::${name}`;
    hist[key] = {
      name,
      size,
      epochs: epochs || 0,
      profile_id: pid,
      profile_name: profileName || '',
      parsed_at: new Date().toISOString()
    };
    writeJSON(`${STORAGE_HISTORY_KEY}_${userKey}`, hist);
    serverHistoryCache[key] = hist[key];
  }

  function getFileParseRecord(name, targetProfileId) {
    const pid = targetProfileId !== undefined
      ? targetProfileId
      : (document.getElementById('parser-target-profile-select')?.value || getActiveProfileId() || '');
    const local = getLocalHistory();
    const allRecords = [];
    Object.values(serverHistoryCache).forEach((r) => { if (r && r.name === name) allRecords.push(r); });
    Object.values(local).forEach((r) => { if (r && r.name === name) allRecords.push(r); });
    const same = allRecords.find((r) => r.profile_id && r.profile_id === pid);
    if (same) return { ...same, sameProfile: true };
    const other = allRecords.find((r) => r.profile_id && r.profile_id !== pid);
    if (other) return { ...other, sameProfile: false, otherProfileName: other.profile_name || 'inny profil' };
    return null;
  }

  function updateCsvInfoCardVisibility() {
    if (!csvInfoCard) return;
    const hasCsvError = queue.some((q) => q.status === 'error' && q.name?.toLowerCase().endsWith('.csv'));
    if (hasCsvError) { csvInfoCard.style.display = 'block'; return; }
    if (isProcessing) { csvInfoCard.style.display = 'none'; return; }
    if (queue.length > 0 && queue.every((q) => q.status === 'done')) { csvInfoCard.style.display = 'none'; return; }
    if (dropzoneEl && dropzoneEl.style.display === 'none') { csvInfoCard.style.display = 'none'; return; }
    csvInfoCard.style.display = 'block';
  }

  function updateMenuButtonRunningState(isRunning, job) {
    const btns = document.querySelectorAll('#btn-open-parser, .btn-trigger-parser');
    btns.forEach((btn) => {
      if (isRunning && job) {
        const pct = Math.max(0, Math.min(100, Number(job.percent) || 0));
        btn.innerHTML = `<span class="parser-running-btn-wrap"><span class="running-dot"></span>Parsowanie (${pct}%)</span>`;
      } else {
        btn.innerHTML = '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="17 8 12 3 7 8"/><line x1="12" y1="3" x2="12" y2="15"/></svg><span>Parsowanie plików</span>';
      }
    });
  }

  function checkAuthStatus() {
    const loggedIn = isAuthenticated();
    if (authWarningEl) authWarningEl.style.display = loggedIn ? 'none' : 'block';
    if (btnStart && !isProcessing) btnStart.disabled = !loggedIn || queue.length === 0;
  }

  async function loadProfilesIntoParserSelect() {
    const select = document.getElementById('parser-target-profile-select');
    if (!select) return;
    const subNote = document.querySelector('.parser-profile-sub');
    try {
      let profiles = await fetchUserProfiles();
      if (isAuthenticated() && (!profiles || profiles.length === 0)) {
        try {
          const created = await createUserProfile('Główny');
          const createdId = created?.profile?.profile_id || created?.profile_id;
          if (createdId) {
            profiles = await fetchUserProfiles(true);
            if (!getActiveProfileId()) setActiveProfileId(createdId);
          }
        } catch (err) {
          console.warn('Nie udało się utworzyć profilu domyślnego:', err);
        }
      }
      select.innerHTML = '';
      if (!profiles || profiles.length === 0) {
        select.innerHTML = '<option value="">Profil Główny (domyślny)</option>';
        if (subNote) subNote.textContent = 'Trasy zostaną automatycznie przypisane do Twojego profilu domyślnego w bazie danych.';
        return;
      }
      const activeId = getActiveProfileId();
      profiles.forEach((p) => {
        const opt = document.createElement('option');
        opt.value = p.profile_id;
        opt.textContent = p.name;
        if (p.profile_id === activeId) opt.selected = true;
        select.appendChild(opt);
      });
      if (!select.value && profiles.length > 0) select.value = profiles[0].profile_id;
      if (subNote) {
        const selName = select.options[select.selectedIndex]?.text || '';
        subNote.textContent = `Wgrywane trasy zostaną przypisane do profilu: ${selName}`;
      }
    } catch {
      select.innerHTML = '<option value="">Profil Główny (domyślny)</option>';
    }
  }

  function updateFilterCardStates() {
    const mappings = [
      { toggleId: 'flt-enable-fix-quality', cardId: 'card-flt-fix-quality', inputIds: ['flt-min-fix-quality'] },
      { toggleId: 'flt-enable-satellites', cardId: 'card-flt-satellites', inputIds: ['flt-min-satellites'] },
      { toggleId: 'flt-enable-hdop', cardId: 'card-flt-hdop', inputIds: ['flt-max-hdop'] },
      { toggleId: 'flt-enable-pdop', cardId: 'card-flt-pdop', inputIds: ['flt-max-pdop'] },
      { toggleId: 'flt-enable-max-speed', cardId: 'card-flt-speed', inputIds: ['flt-max-speed'] },
      { toggleId: 'flt-enable-altitude', cardId: 'card-flt-altitude', inputIds: ['flt-min-altitude', 'flt-max-altitude'] },
      { toggleId: 'flt-require-rmc-valid', cardId: 'card-flt-rmc', inputIds: [] }
    ];
    mappings.forEach((m) => {
      const toggle = document.getElementById(m.toggleId);
      const card = document.getElementById(m.cardId);
      const isEnabled = toggle ? toggle.checked : true;
      if (card) {
        card.classList.toggle('active', isEnabled);
        card.classList.toggle('disabled', !isEnabled);
      }
      m.inputIds.forEach((inpId) => {
        const inp = document.getElementById(inpId);
        if (inp) inp.disabled = !isEnabled;
      });
    });
  }

  function getNmeaFilterValues() {
    const g = (id) => document.getElementById(id);
    return {
      enable_fix_quality: g('flt-enable-fix-quality')?.checked ?? DEFAULT_NMEA_FILTERS.enable_fix_quality,
      min_fix_quality: g('flt-min-fix-quality') ? parseInt(g('flt-min-fix-quality').value, 10) : DEFAULT_NMEA_FILTERS.min_fix_quality,
      enable_satellites: g('flt-enable-satellites')?.checked ?? DEFAULT_NMEA_FILTERS.enable_satellites,
      min_satellites: g('flt-min-satellites') ? parseInt(g('flt-min-satellites').value, 10) : DEFAULT_NMEA_FILTERS.min_satellites,
      enable_hdop: g('flt-enable-hdop')?.checked ?? DEFAULT_NMEA_FILTERS.enable_hdop,
      max_hdop: g('flt-max-hdop') ? parseFloat(g('flt-max-hdop').value) : DEFAULT_NMEA_FILTERS.max_hdop,
      enable_pdop: g('flt-enable-pdop')?.checked ?? DEFAULT_NMEA_FILTERS.enable_pdop,
      max_pdop: g('flt-max-pdop') ? parseFloat(g('flt-max-pdop').value) : DEFAULT_NMEA_FILTERS.max_pdop,
      enable_altitude: g('flt-enable-altitude')?.checked ?? DEFAULT_NMEA_FILTERS.enable_altitude,
      min_altitude: g('flt-min-altitude') ? parseFloat(g('flt-min-altitude').value) : DEFAULT_NMEA_FILTERS.min_altitude,
      max_altitude: g('flt-max-altitude') ? parseFloat(g('flt-max-altitude').value) : DEFAULT_NMEA_FILTERS.max_altitude,
      enable_max_speed: g('flt-enable-max-speed')?.checked ?? DEFAULT_NMEA_FILTERS.enable_max_speed,
      max_speed_kmh: g('flt-max-speed') ? parseFloat(g('flt-max-speed').value) : DEFAULT_NMEA_FILTERS.max_speed_kmh,
      require_valid_rmc: g('flt-require-rmc-valid')?.checked ?? DEFAULT_NMEA_FILTERS.require_valid_rmc
    };
  }

  function applyNmeaFiltersToDom(d) {
    const g = (id) => document.getElementById(id);
    if (g('flt-enable-fix-quality') && d.enable_fix_quality !== undefined) g('flt-enable-fix-quality').checked = Boolean(d.enable_fix_quality);
    if (g('flt-min-fix-quality') && d.min_fix_quality !== undefined) g('flt-min-fix-quality').value = String(d.min_fix_quality);
    if (g('flt-enable-satellites') && d.enable_satellites !== undefined) g('flt-enable-satellites').checked = Boolean(d.enable_satellites);
    if (g('flt-min-satellites') && d.min_satellites !== undefined) g('flt-min-satellites').value = String(d.min_satellites);
    if (g('flt-enable-hdop') && d.enable_hdop !== undefined) g('flt-enable-hdop').checked = Boolean(d.enable_hdop);
    if (g('flt-max-hdop') && d.max_hdop !== undefined) g('flt-max-hdop').value = String(d.max_hdop);
    if (g('flt-enable-pdop') && d.enable_pdop !== undefined) g('flt-enable-pdop').checked = Boolean(d.enable_pdop);
    if (g('flt-max-pdop') && d.max_pdop !== undefined) g('flt-max-pdop').value = String(d.max_pdop);
    if (g('flt-enable-altitude') && d.enable_altitude !== undefined) g('flt-enable-altitude').checked = Boolean(d.enable_altitude);
    if (g('flt-min-altitude') && d.min_altitude !== undefined) g('flt-min-altitude').value = String(d.min_altitude);
    if (g('flt-max-altitude') && d.max_altitude !== undefined) g('flt-max-altitude').value = String(d.max_altitude);
    if (g('flt-enable-max-speed') && d.enable_max_speed !== undefined) g('flt-enable-max-speed').checked = Boolean(d.enable_max_speed);
    if (g('flt-max-speed') && d.max_speed_kmh !== undefined) g('flt-max-speed').value = String(d.max_speed_kmh);
    if (g('flt-require-rmc-valid') && d.require_valid_rmc !== undefined) g('flt-require-rmc-valid').checked = Boolean(d.require_valid_rmc);
    updateFilterCardStates();
    const selPreset = g('flt-preset-select');
    if (selPreset) selPreset.value = detectMatchingPreset(d);
  }

  function saveNmeaFilters() {
    writeJSON(NMEA_FILTER_STORAGE_KEY, getNmeaFilterValues());
  }

  function markJobNotified(jobId) {
    if (!jobId) return;
    notifiedFinishedJobIds.add(jobId);
    writeSessionJSON(NOTIFIED_JOBS_STORAGE_KEY, Array.from(notifiedFinishedJobIds).slice(-50));
  }

  async function notifyDataAndProfilesUpdated(targetProfileId) {
    try {
      await fetchUserProfiles(true);
      if (targetProfileId && getActiveProfileId() && getActiveProfileId() !== targetProfileId) {
        setActiveProfileId(targetProfileId);
      }
      events.emit(EVENTS.TRACKS_UPDATED, { profile_id: targetProfileId });
    } catch (err) {
      console.warn('Błąd odświeżania profili/mapy po parsowaniu:', err);
    }
  }

  function openParserModal() {
    if (!modalEl) return;
    setModalOpen(modalEl, true);
    checkAuthStatus();
    loadProfilesIntoParserSelect();
    if (isProcessing) {
      if (dropzoneEl) dropzoneEl.style.display = 'none';
      const profBox = document.getElementById('parser-profile-box');
      if (profBox) profBox.style.display = 'none';
      if (btnStart) btnStart.style.display = 'none';
      if (btnAbort) btnAbort.style.display = 'inline-flex';
      if (progressSection) progressSection.style.display = 'block';
      if (queueSection) queueSection.style.display = 'block';
    }
    updateCsvInfoCardVisibility();
    syncWithServerJobs();
  }

  function closeParserModal() {
    if (!modalEl) return;
    if (isUploading) {
      window.alert('Trwa przesyłanie plików na serwer. Nie można zamknąć okna dopóki wszystkie pliki nie zostaną przesłane!');
      return;
    }
    setModalOpen(modalEl, false);
  }

  function renderQueueUI() {
    if (!queueSection || !fileListContainer) return;

    const filtersEl = document.getElementById('parser-col-filters');
    if (filtersEl) {
      filtersEl.style.display = queue.some((item) => /\.(nmea|txt|log)$/i.test(item.name)) ? '' : 'none';
    }
    const csvInfoEl = document.getElementById('parser-col-csv');
    if (csvInfoEl) {
      csvInfoEl.style.display = queue.some((item) => /\.csv$/i.test(item.name)) ? '' : 'none';
    }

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
            <div class="file-meta">
              <span class="file-size">${escapeHtml(formatBytes(item.size))}</span>
              <span class="file-step-msg" id="msg-${escapeHtml(item.id)}">${escapeHtml(item.message)}</span>
            </div>
          </div>
          <div class="file-badge ${badge.cls}" id="badge-${escapeHtml(item.id)}">${escapeHtml(badge.text)}</div>
        </div>
        <div class="file-row-progress">
          <div class="file-progress-bar" id="fill-${escapeHtml(item.id)}" style="width: ${pct}%;"></div>
        </div>
      `;
      fileListContainer.appendChild(row);
    });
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

  function addFilesToQueue(newFiles) {
    if (!newFiles || newFiles.length === 0) return;
    let added = 0;
    for (const file of newFiles) {
      if (file.name.startsWith('.') || file.name.toLowerCase() === 'thumbs.db') continue;
      if (queue.some((q) => q.name === file.name && q.size === file.size)) continue;
      const prevRecord = getFileParseRecord(file.name);
      queue.push({
        id: `file_${Math.random().toString(36).slice(2, 9)}`,
        file,
        name: file.name,
        size: file.size,
        status: 'queued',
        percent: 0,
        message: prevRecord ? `Już w bazie (${prevRecord.epochs} pkt)` : 'Oczekuje w kolejce',
        prevParsed: prevRecord,
        epochs: prevRecord ? prevRecord.epochs : 0,
        error: null
      });
      added++;
    }
    if (added > 0) renderQueueUI();
  }

  function clearQueue() {
    if (isProcessing) return;
    queue = [];
    renderQueueUI();
    if (dupPromptEl) dupPromptEl.style.display = 'none';
    if (progressSection) progressSection.style.display = 'none';
    if (successBox) {
      successBox.style.display = 'none';
      successBox.classList.remove('is-error', 'is-warn');
    }
    if (btnViewMap) btnViewMap.style.display = 'none';
    if (dropzoneEl) dropzoneEl.style.display = 'block';
    const profBox = document.getElementById('parser-profile-box');
    if (profBox) profBox.style.display = 'block';
    if (btnStart) {
      btnStart.style.display = 'inline-flex';
      btnStart.disabled = true;
    }
    updateMenuButtonRunningState(false);
    updateCsvInfoCardVisibility();
  }

  function startTimer() {
    clearInterval(timerInterval);
    let writingPulse = 0;
    timerInterval = setInterval(() => {
      const elapsedSec = Math.floor((Date.now() - startTime) / 1000);
      if (metricElapsed) metricElapsed.textContent = formatTime(elapsedSec);
      if (liveRemainingSec > 0) {
        liveRemainingSec--;
        if (metricEta) metricEta.textContent = formatTime(liveRemainingSec);
      }
      const currentItem = queue[Math.min(processedFilesCount, queue.length - 1)];
      if (currentItem && currentItem.status === 'writing') {
        writingPulse = (writingPulse + 1) % 4;
        const dots = '.'.repeat(writingPulse);
        if (currentStageEl) {
          currentStageEl.textContent = `Plik (${Math.min(queue.length, processedFilesCount + 1)}/${queue.length}): ${currentItem.name} — Zapisywanie na dysku serwera i kolejkowanie zadania${dots}`;
        }
        if (metricSpeed) metricSpeed.textContent = `Zapis na dysku${dots}`;
      }
    }, 1000);
  }

  function updateOverallProgress(currentFilePct = 0) {
    if (!queue.length) return;
    const overallPct = Math.min(100, Math.max(0, Math.round(currentFilePct)));
    if (overallFillEl) overallFillEl.style.width = `${overallPct}%`;
    if (overallPercentEl) overallPercentEl.textContent = `${overallPct}%`;
    if (metricFiles) {
      const doneCount = queue.filter((q) => q.status === 'done').length;
      metricFiles.textContent = `${doneCount} / ${queue.length}`;
    }
  }

  async function combineFilesIntoSingleBlob(items) {
    if (items.length === 1) {
      return { blob: items[0].file, name: items[0].name, count: 1 };
    }

    const batchCheck = classifyFileBatchType(items.map((it) => it.name));
    if (!batchCheck.ok) {
      throw new Error(batchCheck.error);
    }

    if (batchCheck.kind === 'gpx') {
      let combinedTracksXml = '';
      for (const it of items) {
        const text = await it.file.text();
        const trkMatches = text.match(/<trk[\s\S]*?<\/trk>/gi) || [];
        const wptMatches = text.match(/<wpt[\s\S]*?<\/wpt>/gi) || [];
        combinedTracksXml += `${trkMatches.join('\n')}\n${wptMatches.join('\n')}\n`;
      }
      const fullGpx = `<?xml version="1.0" encoding="UTF-8"?>\n<gpx version="1.1" creator="NNAPER">\n${combinedTracksXml}\n</gpx>`;
      return {
        blob: new Blob([fullGpx], { type: 'application/gpx+xml' }),
        name: `zbiorczy_import_${items.length}_tras_${Date.now()}.gpx`,
        count: items.length
      };
    }

    if (batchCheck.kind === 'csv') {
      const parts = [];
      for (let i = 0; i < items.length; i++) {
        const file = items[i].file;
        if (i === 0) {
          parts.push(file);
        } else {
          // Byte-accurate UTF-8 newline lookup so multi-byte header chars do not offset slice
          const headerBuf = await file.slice(0, 4096).arrayBuffer();
          const headerBytes = new Uint8Array(headerBuf);
          const firstNlByte = headerBytes.indexOf(0x0a);
          parts.push('\n');
          parts.push(firstNlByte !== -1 ? file.slice(firstNlByte + 1) : file);
        }
      }
      return {
        blob: new Blob(parts, { type: 'text/csv' }),
        name: `zbiorczy_import_${items.length}_plikow_${Date.now()}.csv`,
        count: items.length
      };
    }

    const parts = [];
    for (const it of items) {
      parts.push(it.file);
      parts.push('\n');
    }
    return {
      blob: new Blob(parts, { type: 'text/plain' }),
      name: `zbiorczy_import_${items.length}_plikow_${Date.now()}.txt`,
      count: items.length
    };
  }

  function pollServerJobUntilDone(jobId, items, combinedTotalBytes) {
    const itemList = Array.isArray(items) ? items : [items];
    if (pollingInterval) {
      clearInterval(pollingInterval);
      pollingInterval = null;
    }

    return new Promise((resolve, reject) => {
      let inFlight = false;
      const check = async () => {
        if (!isProcessing) {
          clearInterval(pollingInterval);
          pollingInterval = null;
          return;
        }
        if (inFlight) return;
        inFlight = true;
        try {
          const data = await apiJson('/api/parser/jobs', { method: 'GET', cache: 'no-store' });
          const jobsList = Array.isArray(data) ? data : (Array.isArray(data?.jobs) ? data.jobs : []);
          const job = jobsList.find((j) => j.job_id === jobId);
          if (!job) return;
          const srvPct = Math.max(0, Math.min(100, Number(job.percent) || 0));
          const actualPct = Math.min(100, Math.round(18 + srvPct * 0.82));
          const fileTotalBytes = combinedTotalBytes || job.total_bytes || itemList.reduce((acc, it) => acc + (it.size || 0), 0);
          const processedBytes = job.processed_bytes !== undefined
            ? Number(job.processed_bytes)
            : Math.round(fileTotalBytes * (srvPct / 100));

          if (job.speed_mb_s && job.speed_mb_s > 0.2 && job.speed_mb_s < 50) {
            estimatedParsingSpeedMBs = job.speed_mb_s;
            writeString('nnaper_measured_parse_speed_mbs', estimatedParsingSpeedMBs.toFixed(2));
          }

          const serverSec = Number(job.eta_seconds) || Math.max(1, Math.round(((fileTotalBytes - processedBytes) / (1024 * 1024)) / Math.max(0.5, estimatedParsingSpeedMBs)));
          liveRemainingSec = liveRemainingSec <= 0 ? serverSec : Math.round(liveRemainingSec * 0.3 + serverSec * 0.7);

          itemList.forEach((it) => {
            it.percent = actualPct;
            it.status = job.status === 'running' ? (job.stage || 'parsing') : job.status;
            it.message = job.message || 'Przetwarzanie na serwerze...';
            it.epochs = job.epochs || it.epochs || 0;
            if (job.status === 'error') it.error = job.error || job.message;
            updateFileRow(it);
          });

          if (activeFilePctEl) activeFilePctEl.textContent = `${actualPct}%`;
          if (activeFillEl) activeFillEl.style.width = `${actualPct}%`;
          if (metricEta) metricEta.textContent = formatTime(liveRemainingSec);
          const displaySpeed = job.speed_mb_s > 0 ? job.speed_mb_s : estimatedParsingSpeedMBs;
          if (metricSpeed) metricSpeed.textContent = `${displaySpeed} MB/s`;
          if (metricEpochs) metricEpochs.textContent = (totalEpochsAccumulator + (job.epochs || 0)).toLocaleString('pl-PL');
          if (metricDataLabel) metricDataLabel.textContent = job.status === 'done' ? 'Przetworzono:' : 'Sparsowano:';
          if (metricData) {
            metricData.textContent = `${(processedBytes / (1024 * 1024)).toFixed(1)} / ${(fileTotalBytes / (1024 * 1024)).toFixed(1)} MB`;
          }

          if (currentStageEl) {
            let stageDesc = 'Odczyt i parsowanie telemetrii GPS';
            if (job.status === 'queued') stageDesc = 'Oczekiwanie w kolejce serwera';
            else if (job.stage === 'matching') stageDesc = 'Dopasowywanie dróg OSRM';
            else if (job.stage === 'saving') stageDesc = 'Zapis do bazy danych PostgreSQL';
            else if (job.stage === 'done' || job.status === 'done') stageDesc = 'Zakończono pomyślnie';
            const filesLabel = itemList.length > 1 ? `Zbiorcza paczka (${itemList.length} plików)` : itemList[0].name;
            currentStageEl.textContent = `${filesLabel} — ${stageDesc} (${srvPct}%, ${(processedBytes / (1024 * 1024)).toFixed(1)}/${(fileTotalBytes / (1024 * 1024)).toFixed(1)} MB, ${displaySpeed} MB/s, ETA: ~${formatTime(liveRemainingSec)})`;
          }

          updateMenuButtonRunningState(job.status === 'running' || job.status === 'queued', { percent: actualPct });
          updateOverallProgress(actualPct);

          if (job.status === 'done') {
            clearInterval(pollingInterval);
            pollingInterval = null;
            restoredFinishedJobIds.add(job.job_id);
            markJobNotified(job.job_id);
            totalEpochsAccumulator += job.epochs || 0;
            processedFilesCount += itemList.length;
            itemList.forEach((it) => {
              it.status = 'done';
              it.percent = 100;
              it.message = 'Pomyślnie zaimportowano';
              updateFileRow(it);
              saveLocalHistory(it.name, it.size, job.epochs || 0, job.profile_id, job.profile_name);
            });
            updateOverallProgress(100);
            updateMenuButtonRunningState(false);
            notifyDataAndProfilesUpdated(job.profile_id);
            resolve();
          } else if (job.status === 'error') {
            clearInterval(pollingInterval);
            pollingInterval = null;
            updateMenuButtonRunningState(false);
            itemList.forEach((it) => {
              it.status = 'error';
              it.error = job.error || job.message;
              it.message = `Błąd: ${job.error || job.message}`;
              updateFileRow(it);
            });
            reject(new Error(job.error || job.message || 'Błąd zadania serwera'));
          }
        } catch (err) {
          console.warn('Błąd odpytywania serwera:', err);
        } finally {
          inFlight = false;
        }
      };

      check();
      pollingInterval = setInterval(check, 1000);
    });
  }

  function processCombinedFilesOnServer(combinedBlob, combinedName, items) {
    return new Promise((resolve, reject) => {
      const targetProfileId = document.getElementById('parser-target-profile-select')?.value || getActiveProfileId() || '';
      const params = buildNmeaFilterParams(getNmeaFilterValues());
      params.set('snap', 'true');
      params.set('filename', combinedName);
      if (targetProfileId) params.set('profile_id', targetProfileId);
      const url = `${apiUrl('/api/parser/upload')}?${params.toString()}`;

      const xhr = new XMLHttpRequest();
      activeXhr = xhr;
      isUploading = true;

      items.forEach((it) => {
        it.status = 'uploading';
        it.percent = 1;
        it.message = items.length > 1 ? `Wysyłanie połączonej paczki (${items.length} plików)...` : 'Wysyłanie na serwer...';
        updateFileRow(it);
      });

      if (btnClose) {
        btnClose.disabled = true;
        btnClose.title = 'Nie można zamknąć okna w trakcie wysyłania plików na serwer';
      }

      const uploadStartTime = Date.now();
      xhr.upload.onprogress = (e) => {
        if (!e.lengthComputable || e.total <= 0) return;
        const uploadPct = Math.min(100, Math.round((e.loaded / e.total) * 100));
        const elapsedSec = Math.max(0.1, (Date.now() - uploadStartTime) / 1000);
        const uploadSpeed = e.loaded / elapsedSec;
        const mappedPct = Math.max(1, Math.min(15, Math.round(uploadPct * 0.15)));
        const remainingSec = Math.max(1, Math.round((e.total - e.loaded) / Math.max(1, uploadSpeed) + (e.total / (1024 * 1024)) / Math.max(0.5, estimatedParsingSpeedMBs)));

        if (uploadPct < 100) {
          isUploading = true;
          items.forEach((it) => {
            it.status = 'uploading';
            it.percent = mappedPct;
            it.message = `Wysyłanie na serwer: ${formatBytes(e.loaded)} / ${formatBytes(e.total)} (${uploadPct}%)`;
            updateFileRow(it);
          });
        } else {
          isUploading = false;
          items.forEach((it) => {
            it.status = 'writing';
            it.percent = 15;
            it.message = 'Transfer 100% zakończony. Zapisywanie na dysku serwera i kolejkowanie...';
            updateFileRow(it);
          });
        }

        if (activeFilePctEl) activeFilePctEl.textContent = `${mappedPct}%`;
        if (activeFillEl) activeFillEl.style.width = `${mappedPct}%`;
        if (metricSpeed) metricSpeed.textContent = uploadPct < 100 ? `${(uploadSpeed / (1024 * 1024)).toFixed(1)} MB/s (upload)` : 'Zapis na dysku...';
        liveRemainingSec = remainingSec;
        if (metricEta) metricEta.textContent = formatTime(liveRemainingSec);
        if (metricDataLabel) metricDataLabel.textContent = uploadPct < 100 ? 'Wysyłanie:' : 'Zapis na dysku:';
        if (metricData) metricData.textContent = `${(e.loaded / (1024 * 1024)).toFixed(1)} / ${(e.total / (1024 * 1024)).toFixed(1)} MB`;
        if (currentStageEl) {
          const filesLabel = items.length > 1 ? `Połączona paczka (${items.length} plików)` : items[0].name;
          currentStageEl.textContent = uploadPct < 100
            ? `${filesLabel} — Wysyłanie: ${(e.loaded / (1024 * 1024)).toFixed(1)}/${(e.total / (1024 * 1024)).toFixed(1)} MB (${uploadPct}%) — ETA: ~${formatTime(remainingSec)}`
            : 'Paczka przesłana w 100%. Trwa zapisywanie i uruchamianie parsowania w tle...';
        }
        updateOverallProgress(mappedPct);
      };

      const finishXhrFlags = () => {
        activeXhr = null;
        isUploading = false;
        if (btnClose) {
          btnClose.disabled = false;
          btnClose.removeAttribute('title');
        }
      };

      xhr.onload = async () => {
        finishXhrFlags();
        if (xhr.status >= 200 && xhr.status < 300) {
          try {
            const resp = JSON.parse(xhr.responseText);
            activeServerJobId = resp.job_id;
            items.forEach((it) => {
              it.status = 'queued';
              it.percent = 18;
              it.message = 'Pliki zapisane na serwerze. Uruchamianie parsowania w tle...';
              updateFileRow(it);
            });
            if (activeFilePctEl) activeFilePctEl.textContent = '18%';
            if (activeFillEl) activeFillEl.style.width = '18%';
            if (metricSpeed) metricSpeed.textContent = 'Inicjalizacja...';
            updateOverallProgress(18);
            await pollServerJobUntilDone(resp.job_id, items, combinedBlob.size);
            resolve();
          } catch (err) {
            reject(err);
          }
        } else {
          let errDetail = `Błąd serwera (HTTP ${xhr.status})`;
          try {
            const errJson = JSON.parse(xhr.responseText);
            if (errJson.detail || errJson.error) errDetail = errJson.detail || errJson.error;
          } catch {}
          reject(new Error(errDetail));
        }
      };

      xhr.onerror = () => {
        finishXhrFlags();
        reject(new Error('Błąd połączenia z serwerem'));
      };
      xhr.onabort = () => {
        finishXhrFlags();
        const err = new Error('Przerwano');
        err.name = 'AbortError';
        reject(err);
      };

      xhr.open('POST', url, true);
      xhr.withCredentials = true;
      xhr.setRequestHeader('Content-Type', 'application/octet-stream');
      xhr.setRequestHeader('X-Filename', encodeURIComponent(combinedName));
      const csrf = getCsrfToken();
      if (csrf) xhr.setRequestHeader('X-CSRF-Token', csrf);
      xhr.send(combinedBlob);
    });
  }

  function cleanupProcessingState() {
    isProcessing = false;
    isUploading = false;
    clearInterval(timerInterval);
    clearInterval(pollingInterval);
    timerInterval = null;
    pollingInterval = null;
    activeXhr = null;
    activeServerJobId = null;

    if (btnClose) {
      btnClose.disabled = false;
      btnClose.removeAttribute('title');
    }
    if (btnStart) {
      btnStart.style.display = 'inline-flex';
      btnStart.disabled = queue.length === 0 || !isAuthenticated();
    }
    if (btnAbort) btnAbort.style.display = 'none';
    if (btnClearQueue) btnClearQueue.disabled = false;
    updateMenuButtonRunningState(false);
  }

  function finishAllSuccess() {
    cleanupProcessingState();
    const successfulFiles = queue.filter((q) => q.status === 'done').length;
    const failedFiles = queue.filter((q) => q.status === 'error').length;

    if (currentStageEl) {
      if (successfulFiles > 0 && failedFiles === 0) currentStageEl.textContent = 'Wszystkie zadania zostały ukończone sukcesem.';
      else if (successfulFiles === 0 && failedFiles > 0) currentStageEl.textContent = 'Wystąpił błąd podczas przetwarzania plików.';
      else currentStageEl.textContent = 'Przetwarzanie zakończone (część plików z błędami).';
    }
    if (overallFillEl) overallFillEl.style.width = '100%';
    if (overallPercentEl) overallPercentEl.textContent = '100%';
    if (metricEta) metricEta.textContent = '00:00';

    if (successBox && successDetails) {
      successBox.style.display = 'block';
      const isAllError = successfulFiles === 0 && failedFiles > 0;
      const isPartialWarn = successfulFiles > 0 && failedFiles > 0;
      successBox.classList.toggle('is-error', isAllError);
      successBox.classList.toggle('is-warn', isPartialWarn);
      const iconEl = successBox.querySelector('.success-icon');
      const titleEl = successBox.querySelector('.success-title');

      if (successfulFiles === 0 && failedFiles > 0) {
        if (iconEl) iconEl.innerHTML = ERROR_ICON_SVG;
        if (titleEl) {
          titleEl.textContent = 'Błąd przetwarzania plików';
          titleEl.classList.add('is-error');
          titleEl.classList.remove('is-warn');
        }
        const firstErr = queue.find((q) => q.error)?.error || 'Szczegóły błędu w liście plików powyżej.';
        successDetails.innerHTML = `<span class="parser-err-title">Nie udało się zaimportować żadnego pliku.</span><br><span class="parser-err-detail">Powód: ${escapeHtml(firstErr)}</span>`;
      } else {
        if (iconEl) iconEl.innerHTML = SUCCESS_CHECK_SVG;
        if (titleEl) {
          titleEl.textContent = failedFiles > 0 ? 'Zakończono z ostrzeżeniami' : 'Parsowanie zakończone sukcesem!';
          titleEl.classList.remove('is-error');
          titleEl.classList.toggle('is-warn', failedFiles > 0);
        }
        let summaryHtml = `Pomyślnie przetworzono <strong>${successfulFiles}</strong> z ${queue.length} plików. Zapisano łącznie <strong>${totalEpochsAccumulator.toLocaleString('pl-PL')}</strong> nowych punktów telemetrycznych GPS.`;
        if (failedFiles > 0) {
          summaryHtml += ` <span class="parser-err-title">(${failedFiles} z błędami)</span>.`;
        }
        successDetails.innerHTML = summaryHtml;
      }
    }

    if (btnViewMap) btnViewMap.style.display = 'inline-flex';
    updateCsvInfoCardVisibility();
  }

  async function startSequentialProcessing() {
    if (!isAuthenticated()) {
      window.alert('Musisz być zalogowany, aby importować trasy GPS.');
      return;
    }

    const itemsToProcess = queue.filter((q) => q.status !== 'done');
    if (itemsToProcess.length === 0) {
      finishAllSuccess();
      return;
    }

    const batchCheck = classifyFileBatchType(itemsToProcess.map((it) => it.name));
    if (!batchCheck.ok) {
      window.alert(batchCheck.error);
      return;
    }

    totalEpochsAccumulator = 0;
    processedFilesCount = queue.length - itemsToProcess.length;
    isProcessing = true;
    isUploading = true;
    startTime = Date.now();
    startTimer();

    const totalRemainingBytes = itemsToProcess.reduce((acc, q) => acc + (q.size || q.file?.size || 0), 0);
    const initialEtaSec = Math.max(1, Math.round((totalRemainingBytes / (1024 * 1024)) / estimatedParsingSpeedMBs));
    if (metricEta) metricEta.textContent = formatTime(initialEtaSec);
    if (metricSpeed) metricSpeed.textContent = '-- MB/s';

    if (btnStart) btnStart.style.display = 'none';
    if (btnAbort) btnAbort.style.display = 'inline-flex';
    if (btnClearQueue) btnClearQueue.disabled = true;
    if (btnViewMap) btnViewMap.style.display = 'none';
    if (successBox) {
      successBox.style.display = 'none';
      successBox.classList.remove('is-error', 'is-warn');
    }
    if (progressSection) progressSection.style.display = 'block';
    if (dropzoneEl) dropzoneEl.style.display = 'none';
    const profBox = document.getElementById('parser-profile-box');
    if (profBox) profBox.style.display = 'none';
    updateCsvInfoCardVisibility();

    try {
      if (itemsToProcess.length > 1) {
        if (currentStageEl) currentStageEl.textContent = `Pobieranie i łączenie ${itemsToProcess.length} plików w jedną całość przed wysłaniem...`;
        if (activeFileNameEl) activeFileNameEl.textContent = `Zbiorcza paczka (${itemsToProcess.length} plików)`;
        itemsToProcess.forEach((it) => {
          it.status = 'reading';
          it.percent = 1;
          it.message = 'Łączenie w jedną całość...';
          updateFileRow(it);
        });
      } else if (activeFileNameEl) {
        activeFileNameEl.textContent = itemsToProcess[0].name;
      }

      const combined = await combineFilesIntoSingleBlob(itemsToProcess);
      await processCombinedFilesOnServer(combined.blob, combined.name, itemsToProcess);
    } catch (err) {
      itemsToProcess.forEach((it) => {
        if (it.status !== 'done') {
          it.status = 'error';
          it.error = err.name === 'AbortError' ? 'Przerwano przez użytkownika' : err.message;
          it.message = err.name === 'AbortError' ? 'Przerwano przez użytkownika' : `Błąd: ${err.message}`;
          updateFileRow(it);
        }
      });
    } finally {
      isUploading = false;
    }

    finishAllSuccess();
  }

  function checkForDuplicatesBeforeStart() {
    const duplicates = queue.filter((item) => getFileParseRecord(item.name) !== null && item.status !== 'done');
    if (duplicates.length === 0 || !dupPromptEl || !dupListEl) {
      startSequentialProcessing();
      return;
    }

    dupListEl.innerHTML = '';
    const targetPid = document.getElementById('parser-target-profile-select')?.value || getActiveProfileId() || '';
    duplicates.forEach((d) => {
      const rec = getFileParseRecord(d.name, targetPid);
      const parsedDate = rec?.parsed_at ? new Date(rec.parsed_at).toLocaleString('pl-PL') : 'wcześniej';
      const metaText = rec && !rec.sameProfile
        ? `Już parsowano w profilu "${rec.otherProfileName}" (${parsedDate} • ${rec?.epochs || 0} pkt)`
        : `Zapisano: ${parsedDate} • ${rec?.epochs || 0} pkt`;
      const itemEl = document.createElement('div');
      itemEl.className = 'dup-item';
      itemEl.innerHTML = `
        <span class="dup-item-name">${escapeHtml(d.name)} (${escapeHtml(formatBytes(d.size))})</span>
        <span class="dup-item-meta">${escapeHtml(metaText)}</span>
      `;
      dupListEl.appendChild(itemEl);
    });

    dupPromptEl.style.display = 'block';
    if (btnDupSkip) {
      btnDupSkip.onclick = () => {
        dupPromptEl.style.display = 'none';
        duplicates.forEach((d) => {
          d.status = 'done';
          d.percent = 100;
          d.message = 'Pominięto (już w bazie danych)';
          updateFileRow(d);
        });
        startSequentialProcessing();
      };
    }
    if (btnDupReparse) {
      btnDupReparse.onclick = () => {
        dupPromptEl.style.display = 'none';
        startSequentialProcessing();
      };
    }
    if (btnDupCancel) {
      btnDupCancel.onclick = () => { dupPromptEl.style.display = 'none'; };
    }
  }

  function abortProcessing() {
    isProcessing = false;
    clearInterval(pollingInterval);
    clearInterval(timerInterval);
    pollingInterval = null;
    timerInterval = null;
    if (activeXhr) {
      try { activeXhr.abort(); } catch {}
      activeXhr = null;
    }
    if (activeServerJobId) {
      const jobId = activeServerJobId;
      activeServerJobId = null;
      apiJson(`/api/parser/job/${encodeURIComponent(jobId)}/abort`, { method: 'POST' }).catch(() => {});
    }
    if (currentStageEl) currentStageEl.textContent = 'Przetwarzanie zostało przerwane.';
    cleanupProcessingState();
    updateCsvInfoCardVisibility();
  }

  async function syncWithServerJobs() {
    if (!isAuthenticated() || isSyncingServerJobs || isProcessing) return;
    isSyncingServerJobs = true;
    try {
      const data = await apiJson('/api/parser/jobs', { method: 'GET', cache: 'no-store' });
      if (data?.history && typeof data.history === 'object') {
        Object.assign(serverHistoryCache, data.history);
      }
      const jobs = Array.isArray(data) ? data : (Array.isArray(data?.jobs) ? data.jobs : []);
      jobs.forEach((j) => {
        if (j.status === 'done' && j.filename) {
          const key = `${j.profile_id || ''}::${j.filename}`;
          serverHistoryCache[key] = {
            name: j.filename,
            size: j.total_bytes || 0,
            epochs: j.epochs || 0,
            profile_id: j.profile_id || '',
            profile_name: j.profile_name || '',
            parsed_at: j.finished_at || j.created_at
          };
        }
      });

      const activeJob = jobs.find((j) => j.status === 'running' || j.status === 'queued');
      if (activeJob) {
        updateMenuButtonRunningState(true, activeJob);
        isProcessing = true;
        activeServerJobId = activeJob.job_id;
        startTime = Date.now();
        totalEpochsAccumulator = 0;
        processedFilesCount = 0;
        queue = [{
          id: `restored_${activeJob.job_id}`,
          file: null,
          name: activeJob.filename || 'Zadanie w tle',
          size: activeJob.total_bytes || 0,
          status: activeJob.stage || 'parsing',
          percent: activeJob.percent || 0,
          message: activeJob.message || 'Przetwarzanie na serwerze...',
          epochs: activeJob.epochs || 0,
          error: null
        }];
        renderQueueUI();
        startTimer();
        pollServerJobUntilDone(activeJob.job_id, queue, activeJob.total_bytes || 0)
          .then(() => finishAllSuccess())
          .catch(() => cleanupProcessingState());
      } else {
        updateMenuButtonRunningState(false);
        const unnotifiedDone = jobs.find((j) => j.status === 'done' && !notifiedFinishedJobIds.has(j.job_id) && !restoredFinishedJobIds.has(j.job_id));
        if (unnotifiedDone) {
          restoredFinishedJobIds.add(unnotifiedDone.job_id);
          markJobNotified(unnotifiedDone.job_id);
          notifyDataAndProfilesUpdated(unnotifiedDone.profile_id);
        }
      }
    } catch {
      // Ignore transient poll errors
    } finally {
      isSyncingServerJobs = false;
    }
  }

  async function scanEntry(entry) {
    if (entry.isFile) {
      return new Promise((resolve) => entry.file((f) => resolve([f]), () => resolve([])));
    }
    if (entry.isDirectory) {
      const reader = entry.createReader();
      const allEntries = [];
      const readAll = () => new Promise((resolve) => {
        reader.readEntries(async (batch) => {
          if (!batch.length) { resolve(allEntries); return; }
          allEntries.push(...batch);
          resolve(await readAll());
        }, () => resolve(allEntries));
      });
      const children = await readAll();
      const nested = await Promise.all(children.map(scanEntry));
      return nested.flat();
    }
    return [];
  }

  async function extractFilesFromDataTransfer(dataTransfer) {
    const items = dataTransfer.items;
    if (items && items.length > 0 && typeof items[0].webkitGetAsEntry === 'function') {
      const entries = [];
      for (let i = 0; i < items.length; i++) {
        const entry = items[i].webkitGetAsEntry();
        if (entry) entries.push(entry);
      }
      const nested = await Promise.all(entries.map(scanEntry));
      return nested.flat();
    }
    return Array.from(dataTransfer.files || []);
  }

  // Init filters & event listeners
  window.addEventListener('beforeunload', (e) => {
    if (isUploading || (isProcessing && activeXhr)) {
      e.preventDefault();
      e.returnValue = 'Trwa przesyłanie plików GPS na serwer.';
    }
  });

  applyNmeaFiltersToDom(readJSON(NMEA_FILTER_STORAGE_KEY, DEFAULT_NMEA_FILTERS) || DEFAULT_NMEA_FILTERS);

  const selPreset = document.getElementById('flt-preset-select');
  selPreset?.addEventListener('change', () => {
    if (FILTER_PRESETS[selPreset.value]) {
      applyNmeaFiltersToDom(FILTER_PRESETS[selPreset.value]);
      saveNmeaFilters();
    }
  });

  ['flt-enable-fix-quality', 'flt-enable-satellites', 'flt-enable-hdop', 'flt-enable-pdop', 'flt-enable-max-speed', 'flt-enable-altitude', 'flt-require-rmc-valid'].forEach((id) => {
    document.getElementById(id)?.addEventListener('change', () => {
      updateFilterCardStates();
      if (selPreset) selPreset.value = detectMatchingPreset(getNmeaFilterValues());
      saveNmeaFilters();
    });
  });

  ['flt-min-fix-quality', 'flt-min-satellites', 'flt-max-hdop', 'flt-max-pdop', 'flt-min-altitude', 'flt-max-altitude', 'flt-max-speed'].forEach((id) => {
    const el = document.getElementById(id);
    if (!el) return;
    const sync = () => {
      if (selPreset) selPreset.value = detectMatchingPreset(getNmeaFilterValues());
      saveNmeaFilters();
    };
    el.addEventListener('input', sync);
    el.addEventListener('change', sync);
  });

  document.getElementById('btn-flt-reset-defaults')?.addEventListener('click', (e) => {
    e.preventDefault();
    applyNmeaFiltersToDom(FILTER_PRESETS.recommended);
    saveNmeaFilters();
  });

  const selTargetProfile = document.getElementById('parser-target-profile-select');
  selTargetProfile?.addEventListener('change', () => {
    const subNote = document.querySelector('.parser-profile-sub');
    if (subNote) {
      const selName = selTargetProfile.options[selTargetProfile.selectedIndex]?.text || '';
      subNote.textContent = `Wgrywane trasy zostaną przypisane do profilu: ${selName}`;
    }
  });

  btnClose?.addEventListener('click', closeParserModal);
  btnAbort?.addEventListener('click', abortProcessing);
  btnStart?.addEventListener('click', checkForDuplicatesBeforeStart);
  btnClearQueue?.addEventListener('click', clearQueue);
  btnViewMap?.addEventListener('click', closeParserModal);

  btnChooseFiles?.addEventListener('click', (e) => { e.stopPropagation(); fileInput?.click(); });
  fileInput?.addEventListener('change', (e) => {
    if (e.target.files?.length) { addFilesToQueue(Array.from(e.target.files)); fileInput.value = ''; }
  });
  btnChooseFolder?.addEventListener('click', (e) => { e.stopPropagation(); folderInput?.click(); });
  folderInput?.addEventListener('change', (e) => {
    if (e.target.files?.length) { addFilesToQueue(Array.from(e.target.files)); folderInput.value = ''; }
  });

  document.getElementById('btn-parser-new-profile')?.addEventListener('click', (e) => {
    e.stopPropagation();
    e.preventDefault();
    showCreateProfileModal((newP) => {
      loadProfilesIntoParserSelect().then(() => {
        const sel = document.getElementById('parser-target-profile-select');
        if (sel && newP?.profile_id) sel.value = newP.profile_id;
      });
    });
  });

  if (dropzoneEl) {
    dropzoneEl.addEventListener('click', (e) => {
      if (e.target?.closest?.('#parser-csv-info-card')) return;
      fileInput?.click();
    });
    ['dragenter', 'dragover'].forEach((ev) => {
      dropzoneEl.addEventListener(ev, (e) => { e.preventDefault(); e.stopPropagation(); dropzoneEl.classList.add('dragover'); });
    });
    ['dragleave', 'dragend'].forEach((ev) => {
      dropzoneEl.addEventListener(ev, (e) => { e.preventDefault(); e.stopPropagation(); dropzoneEl.classList.remove('dragover'); });
    });
    dropzoneEl.addEventListener('drop', async (e) => {
      e.preventDefault();
      e.stopPropagation();
      dropzoneEl.classList.remove('dragover');
      if (e.dataTransfer) {
        const files = await extractFilesFromDataTransfer(e.dataTransfer);
        if (files.length) addFilesToQueue(files);
      }
    });
  }

  modalEl?.addEventListener('click', (e) => {
    if (e.target === modalEl) closeParserModal();
  });

  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && modalEl && modalEl.style.display !== 'none') {
      if (isUploading) {
        e.preventDefault();
        window.alert('Trwa przesyłanie plików na serwer. Nie można zamknąć okna dopóki wszystkie pliki nie zostaną przesłane!');
        return;
      }
      closeParserModal();
    }
  });

  document.querySelectorAll('.parser-filters-body input[type="number"]').forEach((inp) => {
    inp.addEventListener('wheel', () => { if (document.activeElement === inp) inp.blur(); }, { passive: true });
  });

  window.addEventListener('dragover', (e) => e.preventDefault());
  window.addEventListener('drop', async (e) => {
    if (e.target?.closest?.('#parser-dropzone')) return;
    if (e.dataTransfer?.types?.includes('Files')) {
      e.preventDefault();
      openParserModal();
      const files = await extractFilesFromDataTransfer(e.dataTransfer);
      if (files.length) addFilesToQueue(files);
    }
  });

  events.on(EVENTS.PARSER_OPEN, openParserModal);
  events.on(EVENTS.AUTH_CHANGED, () => {
    checkAuthStatus();
    syncWithServerJobs();
  });

  syncWithServerJobs();
  return { open: openParserModal, close: closeParserModal, addFiles: addFilesToQueue };
}
