import { apiJson, apiUrl, getCsrfToken } from '../../core/api.js';
import { writeString } from '../../core/storage.js';
import { getActiveProfileId } from '../auth/session.js';
import { buildNmeaFilterParams } from './nmea-filters.js';
import { getNmeaFilterValues } from './parser-csv-mapping.js';
import { formatBytes, formatTime } from './parser-file-collector.js';
import { updateMenuButtonRunningState } from './parser-progress-ui.js';

export function createUploadAndPollRunner({
  dom, stateRef, ui, historyStore, onJobDone, onStateSync
}) {
  const { btnClose, activeFilePctEl, activeFillEl, metricEta, metricSpeed, metricEpochs, metricData, metricDataLabel, currentStageEl } = dom;
  let pollingInterval = null;

  function stopPolling() {
    if (pollingInterval) { clearInterval(pollingInterval); pollingInterval = null; }
  }

  function pollServerJobUntilDone(jobId, items, combinedTotalBytes) {
    const itemList = Array.isArray(items) ? items : [items];
    stopPolling();

    return new Promise((resolve, reject) => {
      let inFlight = false;
      const check = async () => {
        if (!stateRef.isProcessing) { stopPolling(); return; }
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
          const processedBytes = job.processed_bytes !== undefined ? Number(job.processed_bytes) : Math.round(fileTotalBytes * (srvPct / 100));

          if (job.speed_mb_s && job.speed_mb_s > 0.2 && job.speed_mb_s < 50) {
            stateRef.estimatedParsingSpeedMBs = job.speed_mb_s;
            writeString('nnaper_measured_parse_speed_mbs', stateRef.estimatedParsingSpeedMBs.toFixed(2));
          }
          const serverSec = Number(job.eta_seconds) || Math.max(1, Math.round(((fileTotalBytes - processedBytes) / (1024 * 1024)) / Math.max(0.5, stateRef.estimatedParsingSpeedMBs)));
          stateRef.liveRemainingSec = stateRef.liveRemainingSec <= 0 ? serverSec : Math.round(stateRef.liveRemainingSec * 0.3 + serverSec * 0.7);

          itemList.forEach((it) => {
            it.percent = actualPct;
            it.status = job.status === 'running' ? (job.stage || 'parsing') : job.status;
            it.message = job.message || 'Przetwarzanie na serwerze...';
            it.epochs = job.epochs || it.epochs || 0;
            if (job.status === 'error') it.error = job.error || job.message;
            ui.updateFileRow(it);
          });

          if (activeFilePctEl) activeFilePctEl.textContent = `${actualPct}%`;
          if (activeFillEl) activeFillEl.style.width = `${actualPct}%`;
          if (metricEta) metricEta.textContent = formatTime(stateRef.liveRemainingSec);
          const displaySpeed = job.speed_mb_s > 0 ? job.speed_mb_s : stateRef.estimatedParsingSpeedMBs;
          if (metricSpeed) metricSpeed.textContent = `${displaySpeed} MB/s`;
          if (metricEpochs) metricEpochs.textContent = (stateRef.totalEpochsAccumulator + (job.epochs || 0)).toLocaleString('pl-PL');
          if (metricDataLabel) metricDataLabel.textContent = job.status === 'done' ? 'Przetworzono:' : 'Sparsowano:';
          if (metricData) metricData.textContent = `${(processedBytes / (1024 * 1024)).toFixed(1)} / ${(fileTotalBytes / (1024 * 1024)).toFixed(1)} MB`;

          if (currentStageEl) {
            const stageMap = { matching: 'Dopasowywanie dróg OSRM', saving: 'Zapis do bazy danych PostgreSQL', done: 'Zakończono pomyślnie' };
            const stageDesc = job.status === 'queued' ? 'Oczekiwanie w kolejce serwera' : (stageMap[job.stage] || stageMap[job.status] || 'Odczyt i parsowanie telemetrii GPS');
            const filesLabel = itemList.length > 1 ? `Zbiorcza paczka (${itemList.length} plików)` : itemList[0].name;
            currentStageEl.textContent = `${filesLabel} — ${stageDesc} (${srvPct}%, ${(processedBytes / (1024 * 1024)).toFixed(1)}/${(fileTotalBytes / (1024 * 1024)).toFixed(1)} MB, ${displaySpeed} MB/s, ETA: ~${formatTime(stateRef.liveRemainingSec)})`;
          }
          updateMenuButtonRunningState(job.status === 'running' || job.status === 'queued', { percent: actualPct });
          ui.updateOverallProgress(stateRef.queue, actualPct);

          if (job.status === 'done') {
            stopPolling();
            stateRef.totalEpochsAccumulator += job.epochs || 0;
            stateRef.processedFilesCount += itemList.length;
            itemList.forEach((it) => {
              it.status = 'done'; it.percent = 100; it.message = 'Pomyślnie zaimportowano';
              ui.updateFileRow(it);
              historyStore.saveLocalHistory(it.name, it.size, job.epochs || 0, job.profile_id, job.profile_name);
            });
            ui.updateOverallProgress(stateRef.queue, 100);
            updateMenuButtonRunningState(false);
            onJobDone(job);
            resolve();
          } else if (job.status === 'error') {
            stopPolling();
            updateMenuButtonRunningState(false);
            itemList.forEach((it) => {
              it.status = 'error'; it.error = job.error || job.message; it.message = `Błąd: ${job.error || job.message}`;
              ui.updateFileRow(it);
            });
            if (job.epochs > 0) onJobDone(job); // część pliku jest już w bazie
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
      params.set('snap', 'true'); params.set('filename', combinedName);
      if (targetProfileId) params.set('profile_id', targetProfileId);

      const xhr = new XMLHttpRequest();
      stateRef.activeXhr = xhr; stateRef.isUploading = true; onStateSync?.();
      items.forEach((it) => {
        it.status = 'uploading'; it.percent = 1;
        it.message = items.length > 1 ? `Wysyłanie połączonej paczki (${items.length} plików)...` : 'Wysyłanie na serwer...';
        ui.updateFileRow(it);
      });
      if (btnClose) { btnClose.disabled = true; btnClose.title = 'Nie można zamknąć okna w trakcie wysyłania plików na serwer'; }

      const uploadStartTime = Date.now();
      xhr.upload.onprogress = (e) => {
        if (!e.lengthComputable || e.total <= 0) return;
        const uploadPct = Math.min(100, Math.round((e.loaded / e.total) * 100));
        const uploadSpeed = e.loaded / Math.max(0.1, (Date.now() - uploadStartTime) / 1000);
        const mappedPct = Math.max(1, Math.min(15, Math.round(uploadPct * 0.15)));
        const remainingSec = Math.max(1, Math.round((e.total - e.loaded) / Math.max(1, uploadSpeed) + (e.total / (1024 * 1024)) / Math.max(0.5, stateRef.estimatedParsingSpeedMBs)));
        stateRef.isUploading = uploadPct < 100;
        items.forEach((it) => {
          it.status = uploadPct < 100 ? 'uploading' : 'writing';
          it.percent = uploadPct < 100 ? mappedPct : 15;
          it.message = uploadPct < 100 ? `Wysyłanie na serwer: ${formatBytes(e.loaded)} / ${formatBytes(e.total)} (${uploadPct}%)` : 'Transfer 100% zakończony. Zapisywanie na dysku serwera i kolejkowanie...';
          ui.updateFileRow(it);
        });
        if (activeFilePctEl) activeFilePctEl.textContent = `${mappedPct}%`;
        if (activeFillEl) activeFillEl.style.width = `${mappedPct}%`;
        if (metricSpeed) metricSpeed.textContent = uploadPct < 100 ? `${(uploadSpeed / (1024 * 1024)).toFixed(1)} MB/s (upload)` : 'Zapis na dysku...';
        stateRef.liveRemainingSec = remainingSec;
        if (metricEta) metricEta.textContent = formatTime(remainingSec);
        if (metricDataLabel) metricDataLabel.textContent = uploadPct < 100 ? 'Wysyłanie:' : 'Zapis na dysku:';
        if (metricData) metricData.textContent = `${(e.loaded / (1024 * 1024)).toFixed(1)} / ${(e.total / (1024 * 1024)).toFixed(1)} MB`;
        if (currentStageEl) {
          const lbl = items.length > 1 ? `Połączona paczka (${items.length} plików)` : items[0].name;
          currentStageEl.textContent = uploadPct < 100 ? `${lbl} — Wysyłanie: ${(e.loaded / (1024 * 1024)).toFixed(1)}/${(e.total / (1024 * 1024)).toFixed(1)} MB (${uploadPct}%) — ETA: ~${formatTime(remainingSec)}` : 'Paczka przesłana w 100%. Trwa zapisywanie i uruchamianie parsowania w tle...';
        }
        ui.updateOverallProgress(stateRef.queue, mappedPct);
      };

      const finishXhrFlags = () => {
        stateRef.activeXhr = null; stateRef.isUploading = false;
        if (btnClose) { btnClose.disabled = false; btnClose.removeAttribute('title'); }
      };
      xhr.onload = async () => {
        finishXhrFlags();
        if (xhr.status >= 200 && xhr.status < 300) {
          try {
            const resp = JSON.parse(xhr.responseText);
            stateRef.activeServerJobId = resp.job_id;
            items.forEach((it) => { it.status = 'queued'; it.percent = 18; it.message = 'Pliki zapisane na serwerze. Uruchamianie parsowania w tle...'; ui.updateFileRow(it); });
            if (activeFilePctEl) activeFilePctEl.textContent = '18%';
            if (activeFillEl) activeFillEl.style.width = '18%';
            if (metricSpeed) metricSpeed.textContent = 'Inicjalizacja...';
            ui.updateOverallProgress(stateRef.queue, 18);
            await pollServerJobUntilDone(resp.job_id, items, combinedBlob.size);
            resolve();
          } catch (err) { reject(err); }
        } else {
          let errDetail = `Błąd serwera (HTTP ${xhr.status})`;
          try { const ej = JSON.parse(xhr.responseText); if (ej.detail || ej.error) errDetail = ej.detail || ej.error; } catch {}
          reject(new Error(errDetail));
        }
      };
      xhr.onerror = () => { finishXhrFlags(); reject(new Error('Błąd połączenia z serwerem')); };
      xhr.onabort = () => { finishXhrFlags(); const err = new Error('Przerwano'); err.name = 'AbortError'; reject(err); };

      xhr.open('POST', `${apiUrl('/api/parser/upload')}?${params.toString()}`, true);
      xhr.withCredentials = true;
      xhr.setRequestHeader('Content-Type', 'application/octet-stream');
      xhr.setRequestHeader('X-Filename', encodeURIComponent(combinedName));
      const csrf = getCsrfToken();
      if (csrf) xhr.setRequestHeader('X-CSRF-Token', csrf);
      xhr.send(combinedBlob);
    });
  }

  return { stopPolling, pollServerJobUntilDone, processCombinedFilesOnServer };
}
