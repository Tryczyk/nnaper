import { apiJson } from '../../core/api.js';
import { escapeHtml, setModalOpen } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import { readSessionJSON, readString, writeSessionJSON } from '../../core/storage.js';
import { fetchUserProfiles, getActiveProfileId, getCurrentUser, isAuthenticated, setActiveProfileId } from '../auth/session.js';
import { classifyFileBatchType } from './nmea-filters.js';
import { bindFilterAndProfileControls, loadProfilesIntoParserSelect } from './parser-csv-mapping.js';
import { combineFilesIntoSingleBlob, createParserHistoryStore, extractFilesFromDataTransfer, formatBytes, formatTime, shouldIgnoreImportFile } from './parser-file-collector.js';
import { createParserProgressUI, updateMenuButtonRunningState } from './parser-progress-ui.js';
import { createUploadAndPollRunner } from './parser-upload-runner.js';

const NOTIFIED_JOBS_STORAGE_KEY = 'nnaper_parser_notified_jobs';

export function initParserManager() {
  const g = (id) => document.getElementById(id);
  const dom = {
    modalEl: g('parser-modal'), btnClose: g('btn-close-parser'), btnAbort: g('btn-abort-parser'),
    btnStart: g('btn-start-parser'), btnViewMap: g('btn-view-map-parser'), dropzoneEl: g('parser-dropzone'),
    fileInput: g('parser-file-input'), folderInput: g('parser-folder-input'), btnChooseFiles: g('btn-choose-files'),
    btnChooseFolder: g('btn-choose-folder'), authWarningEl: g('parser-auth-warning'), dupPromptEl: g('parser-duplicates-prompt'),
    dupListEl: g('parser-duplicates-list'), btnDupSkip: g('btn-dup-skip'), btnDupReparse: g('btn-dup-reparse'),
    btnDupCancel: g('btn-dup-cancel'), queueSection: g('parser-queue-section'), queueCountBadge: g('queue-count-badge'),
    btnClearQueue: g('btn-clear-queue'), fileListContainer: g('parser-file-list'), progressSection: g('parser-progress-section'),
    currentStageEl: g('parser-current-stage'), overallPercentEl: g('parser-overall-percent'), overallFillEl: g('parser-overall-fill'),
    activeFileNameEl: g('parser-active-file-name'), activeFilePctEl: g('parser-active-file-pct'), activeFillEl: g('parser-active-fill'),
    metricFiles: g('metric-files-progress'), metricElapsed: g('metric-elapsed-time'), metricEta: g('metric-eta-time'),
    metricSpeed: g('metric-speed'), metricEpochs: g('metric-epochs-count'), metricData: g('metric-data-progress'),
    metricDataLabel: g('metric-data-label'), successBox: g('parser-success-box'), successDetails: g('parser-success-details'),
    csvInfoCard: g('parser-csv-info-card')
  };

  const savedSpeed = parseFloat(readString('nnaper_measured_parse_speed_mbs', '1.0'));
  const stateRef = {
    queue: [], isProcessing: false, isUploading: false, activeXhr: null, activeServerJobId: null,
    startTime: 0, liveRemainingSec: 0, totalEpochsAccumulator: 0, processedFilesCount: 0,
    estimatedParsingSpeedMBs: Number.isFinite(savedSpeed) && savedSpeed >= 0.2 && savedSpeed <= 50 ? savedSpeed : 1.0
  };
  let timerInterval = null;
  let isSyncingServerJobs = false;
  const notifiedFinishedJobIds = new Set(readSessionJSON(NOTIFIED_JOBS_STORAGE_KEY, []) || []);
  const restoredFinishedJobIds = new Set();

  const historyStore = createParserHistoryStore({
    getUserId: () => getCurrentUser()?.user_id,
    getActiveProfileId,
    getTargetProfileId: () => document.getElementById('parser-target-profile-select')?.value
  });
  const ui = createParserProgressUI(dom);

  const markJobNotified = (jobId) => {
    if (!jobId) return;
    notifiedFinishedJobIds.add(jobId);
    writeSessionJSON(NOTIFIED_JOBS_STORAGE_KEY, Array.from(notifiedFinishedJobIds).slice(-50));
  };

  async function notifyDataAndProfilesUpdated(targetProfileId) {
    try {
      await fetchUserProfiles(true);
      if (targetProfileId && getActiveProfileId() && getActiveProfileId() !== targetProfileId) setActiveProfileId(targetProfileId);
      events.emit(EVENTS.TRACKS_UPDATED, { profile_id: targetProfileId });
    } catch (err) {
      console.warn('Błąd odświeżania profili/mapy po parsowaniu:', err);
    }
  }

  const runner = createUploadAndPollRunner({
    dom, stateRef, ui, historyStore,
    onJobDone: (job) => { restoredFinishedJobIds.add(job.job_id); markJobNotified(job.job_id); notifyDataAndProfilesUpdated(job.profile_id); }
  });

  function checkAuthStatus() {
    const loggedIn = isAuthenticated();
    if (dom.authWarningEl) dom.authWarningEl.style.display = loggedIn ? 'none' : 'block';
    if (dom.btnStart && !stateRef.isProcessing) dom.btnStart.disabled = !loggedIn || stateRef.queue.length === 0;
  }

  function startTimer() {
    clearInterval(timerInterval);
    let writingPulse = 0;
    timerInterval = setInterval(() => {
      if (dom.metricElapsed) dom.metricElapsed.textContent = formatTime(Math.floor((Date.now() - stateRef.startTime) / 1000));
      if (stateRef.liveRemainingSec > 0) {
        stateRef.liveRemainingSec--;
        if (dom.metricEta) dom.metricEta.textContent = formatTime(stateRef.liveRemainingSec);
      }
      const cur = stateRef.queue[Math.min(stateRef.processedFilesCount, stateRef.queue.length - 1)];
      if (cur?.status === 'writing') {
        writingPulse = (writingPulse + 1) % 4;
        const dots = '.'.repeat(writingPulse);
        if (dom.currentStageEl) dom.currentStageEl.textContent = `Plik (${Math.min(stateRef.queue.length, stateRef.processedFilesCount + 1)}/${stateRef.queue.length}): ${cur.name} — Zapisywanie na dysku serwera i kolejkowanie zadania${dots}`;
        if (dom.metricSpeed) dom.metricSpeed.textContent = `Zapis na dysku${dots}`;
      }
    }, 1000);
  }

  function cleanupProcessingState() {
    stateRef.isProcessing = false; stateRef.isUploading = false; stateRef.activeXhr = null; stateRef.activeServerJobId = null;
    clearInterval(timerInterval); timerInterval = null; runner.stopPolling();
    if (dom.btnClose) { dom.btnClose.disabled = false; dom.btnClose.removeAttribute('title'); }
    if (dom.btnStart) { dom.btnStart.style.display = 'inline-flex'; dom.btnStart.disabled = stateRef.queue.length === 0 || !isAuthenticated(); }
    if (dom.btnAbort) dom.btnAbort.style.display = 'none';
    if (dom.btnClearQueue) dom.btnClearQueue.disabled = false;
    updateMenuButtonRunningState(false);
  }

  const finishAllSuccess = () => { cleanupProcessingState(); ui.renderFinishedSummary(stateRef.queue, stateRef.totalEpochsAccumulator); };

  function addFilesToQueue(newFiles) {
    if (!newFiles?.length) return;
    let added = 0;
    for (const file of newFiles) {
      if (shouldIgnoreImportFile(file.name) || stateRef.queue.some((q) => q.name === file.name && q.size === file.size)) continue;
      const prev = historyStore.getFileParseRecord(file.name);
      stateRef.queue.push({
        id: `file_${Math.random().toString(36).slice(2, 9)}`, file, name: file.name, size: file.size,
        status: 'queued', percent: 0, message: prev ? `Już w bazie (${prev.epochs} pkt)` : 'Oczekuje w kolejce',
        prevParsed: prev, epochs: prev ? prev.epochs : 0, error: null
      });
      added++;
    }
    if (added > 0) ui.renderQueueUI(stateRef.queue, stateRef.isProcessing);
  }

  function clearQueue() {
    if (stateRef.isProcessing) return;
    stateRef.queue = []; ui.renderQueueUI(stateRef.queue, false);
    if (dom.dupPromptEl) dom.dupPromptEl.style.display = 'none';
    if (dom.progressSection) dom.progressSection.style.display = 'none';
    if (dom.successBox) { dom.successBox.style.display = 'none'; dom.successBox.classList.remove('is-error', 'is-warn'); }
    if (dom.btnViewMap) dom.btnViewMap.style.display = 'none';
    if (dom.dropzoneEl) dom.dropzoneEl.style.display = 'block';
    const profBox = document.getElementById('parser-profile-box');
    if (profBox) profBox.style.display = 'block';
    if (dom.btnStart) { dom.btnStart.style.display = 'inline-flex'; dom.btnStart.disabled = true; }
    updateMenuButtonRunningState(false); ui.updateCsvInfoCardVisibility(stateRef.queue, false);
  }

  async function startSequentialProcessing() {
    if (!isAuthenticated()) { window.alert('Musisz być zalogowany, aby importować trasy GPS.'); return; }
    const items = stateRef.queue.filter((q) => q.status !== 'done');
    if (items.length === 0) { finishAllSuccess(); return; }
    const batchCheck = classifyFileBatchType(items.map((it) => it.name));
    if (!batchCheck.ok) { window.alert(batchCheck.error); return; }

    stateRef.totalEpochsAccumulator = 0; stateRef.processedFilesCount = stateRef.queue.length - items.length;
    stateRef.isProcessing = true; stateRef.isUploading = true; stateRef.startTime = Date.now(); startTimer();

    const totalBytes = items.reduce((acc, q) => acc + (q.size || q.file?.size || 0), 0);
    if (dom.metricEta) dom.metricEta.textContent = formatTime(Math.max(1, Math.round((totalBytes / (1024 * 1024)) / stateRef.estimatedParsingSpeedMBs)));
    if (dom.metricSpeed) dom.metricSpeed.textContent = '-- MB/s';
    if (dom.btnStart) dom.btnStart.style.display = 'none';
    if (dom.btnAbort) dom.btnAbort.style.display = 'inline-flex';
    if (dom.btnClearQueue) dom.btnClearQueue.disabled = true;
    if (dom.btnViewMap) dom.btnViewMap.style.display = 'none';
    if (dom.successBox) { dom.successBox.style.display = 'none'; dom.successBox.classList.remove('is-error', 'is-warn'); }
    if (dom.progressSection) dom.progressSection.style.display = 'block';
    if (dom.dropzoneEl) dom.dropzoneEl.style.display = 'none';
    const profBox = document.getElementById('parser-profile-box');
    if (profBox) profBox.style.display = 'none';
    ui.updateCsvInfoCardVisibility(stateRef.queue, true);

    try {
      if (items.length > 1) {
        if (dom.currentStageEl) dom.currentStageEl.textContent = `Pobieranie i łączenie ${items.length} plików w jedną całość przed wysłaniem...`;
        if (dom.activeFileNameEl) dom.activeFileNameEl.textContent = `Zbiorcza paczka (${items.length} plików)`;
        items.forEach((it) => { it.status = 'reading'; it.percent = 1; it.message = 'Łączenie w jedną całość...'; ui.updateFileRow(it); });
      } else if (dom.activeFileNameEl) dom.activeFileNameEl.textContent = items[0].name;

      const combined = await combineFilesIntoSingleBlob(items);
      await runner.processCombinedFilesOnServer(combined.blob, combined.name, items);
    } catch (err) {
      items.forEach((it) => {
        if (it.status !== 'done') {
          it.status = 'error'; it.error = err.name === 'AbortError' ? 'Przerwano przez użytkownika' : err.message;
          it.message = err.name === 'AbortError' ? 'Przerwano przez użytkownika' : `Błąd: ${err.message}`; ui.updateFileRow(it);
        }
      });
    } finally { stateRef.isUploading = false; }
    finishAllSuccess();
  }

  function checkForDuplicatesBeforeStart() {
    const dups = stateRef.queue.filter((item) => historyStore.getFileParseRecord(item.name) !== null && item.status !== 'done');
    if (dups.length === 0 || !dom.dupPromptEl || !dom.dupListEl) { startSequentialProcessing(); return; }
    dom.dupListEl.innerHTML = '';
    const targetPid = document.getElementById('parser-target-profile-select')?.value || getActiveProfileId() || '';
    dups.forEach((d) => {
      const rec = historyStore.getFileParseRecord(d.name, targetPid);
      const dt = rec?.parsed_at ? new Date(rec.parsed_at).toLocaleString('pl-PL') : 'wcześniej';
      const meta = rec && !rec.sameProfile ? `Już parsowano w profilu "${rec.otherProfileName}" (${dt} • ${rec?.epochs || 0} pkt)` : `Zapisano: ${dt} • ${rec?.epochs || 0} pkt`;
      const el = document.createElement('div'); el.className = 'dup-item';
      el.innerHTML = `<span class="dup-item-name">${escapeHtml(d.name)} (${escapeHtml(formatBytes(d.size))})</span><span class="dup-item-meta">${escapeHtml(meta)}</span>`;
      dom.dupListEl.appendChild(el);
    });
    dom.dupPromptEl.style.display = 'block';
    if (dom.btnDupSkip) dom.btnDupSkip.onclick = () => {
      dom.dupPromptEl.style.display = 'none';
      dups.forEach((d) => { d.status = 'done'; d.percent = 100; d.message = 'Pominięto (już w bazie danych)'; ui.updateFileRow(d); });
      startSequentialProcessing();
    };
    if (dom.btnDupReparse) dom.btnDupReparse.onclick = () => { dom.dupPromptEl.style.display = 'none'; startSequentialProcessing(); };
    if (dom.btnDupCancel) dom.btnDupCancel.onclick = () => { dom.dupPromptEl.style.display = 'none'; };
  }

  // Serwer kończy bieżącą paczkę po przerwaniu, więc liczbę zapisanych punktów zna dopiero po chwili.
  async function reportAbortedJob(jobId) {
    for (let i = 0; i < 30; i++) {
      await new Promise((resolve) => { setTimeout(resolve, 1000); });
      const data = await apiJson('/api/parser/jobs', { method: 'GET', cache: 'no-store' });
      const job = (Array.isArray(data) ? data : data?.jobs || []).find((j) => j.job_id === jobId);
      if (!job) return;
      if (job.stage === 'aborting') continue;
      if (dom.currentStageEl && !stateRef.isProcessing) dom.currentStageEl.textContent = job.message || 'Przetwarzanie zostało przerwane.';
      if (job.epochs > 0) notifyDataAndProfilesUpdated(job.profile_id);
      return;
    }
  }

  function abortProcessing() {
    stateRef.isProcessing = false; clearInterval(timerInterval); timerInterval = null; runner.stopPolling();
    if (stateRef.activeXhr) { try { stateRef.activeXhr.abort(); } catch {} stateRef.activeXhr = null; }
    if (stateRef.activeServerJobId) {
      const jid = stateRef.activeServerJobId; stateRef.activeServerJobId = null;
      apiJson(`/api/parser/job/${encodeURIComponent(jid)}/abort`, { method: 'POST' }).then(() => reportAbortedJob(jid)).catch(() => {});
    }
    if (dom.currentStageEl) dom.currentStageEl.textContent = 'Przetwarzanie zostało przerwane.';
    cleanupProcessingState(); ui.updateCsvInfoCardVisibility(stateRef.queue, false);
  }

  async function syncWithServerJobs() {
    if (!isAuthenticated() || isSyncingServerJobs || stateRef.isProcessing) return;
    isSyncingServerJobs = true;
    try {
      const data = await apiJson('/api/parser/jobs', { method: 'GET', cache: 'no-store' });
      const jobs = Array.isArray(data) ? data : (Array.isArray(data?.jobs) ? data.jobs : []);
      historyStore.mergeServerHistory(data?.history, jobs);
      const activeJob = jobs.find((j) => j.status === 'running' || j.status === 'queued');
      if (activeJob) {
        updateMenuButtonRunningState(true, activeJob);
        stateRef.isProcessing = true; stateRef.activeServerJobId = activeJob.job_id;
        stateRef.startTime = Date.now(); stateRef.totalEpochsAccumulator = 0; stateRef.processedFilesCount = 0;
        stateRef.queue = [{ id: `restored_${activeJob.job_id}`, file: null, name: activeJob.filename || 'Zadanie w tle', size: activeJob.total_bytes || 0, status: activeJob.stage || 'parsing', percent: activeJob.percent || 0, message: activeJob.message || 'Przetwarzanie na serwerze...', epochs: activeJob.epochs || 0, error: null }];
        ui.renderQueueUI(stateRef.queue, true); startTimer();
        runner.pollServerJobUntilDone(activeJob.job_id, stateRef.queue, activeJob.total_bytes || 0).then(finishAllSuccess).catch(cleanupProcessingState);
      } else {
        updateMenuButtonRunningState(false);
        const done = jobs.find((j) => j.status === 'done' && !notifiedFinishedJobIds.has(j.job_id) && !restoredFinishedJobIds.has(j.job_id));
        if (done) { restoredFinishedJobIds.add(done.job_id); markJobNotified(done.job_id); notifyDataAndProfilesUpdated(done.profile_id); }
      }
    } catch {} finally { isSyncingServerJobs = false; }
  }

  function openParserModal() {
    if (!dom.modalEl) return;
    setModalOpen(dom.modalEl, true); checkAuthStatus(); loadProfilesIntoParserSelect();
    if (stateRef.isProcessing) {
      if (dom.dropzoneEl) dom.dropzoneEl.style.display = 'none';
      const profBox = document.getElementById('parser-profile-box'); if (profBox) profBox.style.display = 'none';
      if (dom.btnStart) dom.btnStart.style.display = 'none'; if (dom.btnAbort) dom.btnAbort.style.display = 'inline-flex';
      if (dom.progressSection) dom.progressSection.style.display = 'block'; if (dom.queueSection) dom.queueSection.style.display = 'block';
    }
    ui.updateCsvInfoCardVisibility(stateRef.queue, stateRef.isProcessing); syncWithServerJobs();
  }
  function closeParserModal() {
    if (!dom.modalEl) return;
    if (stateRef.isUploading) { window.alert('Trwa przesyłanie plików na serwer. Nie można zamknąć okna dopóki wszystkie pliki nie zostaną przesłane!'); return; }
    setModalOpen(dom.modalEl, false);
  }

  window.addEventListener('beforeunload', (e) => { if (stateRef.isUploading || (stateRef.isProcessing && stateRef.activeXhr)) { e.preventDefault(); e.returnValue = 'Trwa przesyłanie plików GPS na serwer.'; } });
  bindFilterAndProfileControls();
  dom.btnClose?.addEventListener('click', closeParserModal);
  dom.btnAbort?.addEventListener('click', abortProcessing);
  dom.btnStart?.addEventListener('click', checkForDuplicatesBeforeStart);
  dom.btnClearQueue?.addEventListener('click', clearQueue);
  dom.btnViewMap?.addEventListener('click', closeParserModal);
  dom.btnChooseFiles?.addEventListener('click', (e) => { e.stopPropagation(); dom.fileInput?.click(); });
  dom.fileInput?.addEventListener('change', (e) => { if (e.target.files?.length) { addFilesToQueue(Array.from(e.target.files)); dom.fileInput.value = ''; } });
  dom.btnChooseFolder?.addEventListener('click', (e) => { e.stopPropagation(); dom.folderInput?.click(); });
  dom.folderInput?.addEventListener('change', (e) => { if (e.target.files?.length) { addFilesToQueue(Array.from(e.target.files)); dom.folderInput.value = ''; } });
  if (dom.dropzoneEl) {
    dom.dropzoneEl.addEventListener('click', (e) => { if (!e.target?.closest?.('#parser-csv-info-card')) dom.fileInput?.click(); });
    ['dragenter', 'dragover'].forEach((ev) => dom.dropzoneEl.addEventListener(ev, (e) => { e.preventDefault(); e.stopPropagation(); dom.dropzoneEl.classList.add('dragover'); }));
    ['dragleave', 'dragend'].forEach((ev) => dom.dropzoneEl.addEventListener(ev, (e) => { e.preventDefault(); e.stopPropagation(); dom.dropzoneEl.classList.remove('dragover'); }));
    dom.dropzoneEl.addEventListener('drop', async (e) => {
      e.preventDefault(); e.stopPropagation(); dom.dropzoneEl.classList.remove('dragover');
      if (e.dataTransfer) { const files = await extractFilesFromDataTransfer(e.dataTransfer); if (files.length) addFilesToQueue(files); }
    });
  }
  dom.modalEl?.addEventListener('click', (e) => { if (e.target === dom.modalEl) closeParserModal(); });
  document.addEventListener('keydown', (e) => { if (e.key === 'Escape' && dom.modalEl && dom.modalEl.style.display !== 'none') { if (stateRef.isUploading) { e.preventDefault(); window.alert('Trwa przesyłanie plików na serwer. Nie można zamknąć okna dopóki wszystkie pliki nie zostaną przesłane!'); return; } closeParserModal(); } });
  window.addEventListener('dragover', (e) => e.preventDefault());
  window.addEventListener('drop', async (e) => { if (!e.target?.closest?.('#parser-dropzone') && e.dataTransfer?.types?.includes('Files')) { e.preventDefault(); openParserModal(); const files = await extractFilesFromDataTransfer(e.dataTransfer); if (files.length) addFilesToQueue(files); } });
  events.on(EVENTS.PARSER_OPEN, openParserModal);
  events.on(EVENTS.AUTH_CHANGED, () => { checkAuthStatus(); syncWithServerJobs(); });
  syncWithServerJobs();

  return { open: openParserModal, close: closeParserModal, addFiles: addFilesToQueue };
}
