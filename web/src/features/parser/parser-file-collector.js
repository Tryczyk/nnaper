import { readJSON, writeJSON } from '../../core/storage.js';
import { classifyFileBatchType } from './nmea-filters.js';

const STORAGE_HISTORY_KEY = 'nnaper_parsed_files_registry';

export function formatBytes(bytes) {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB'];
  const i = Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024)));
  return `${(bytes / Math.pow(1024, i)).toFixed(1)} ${units[i]}`;
}

export function formatTime(seconds) {
  if (!seconds || seconds <= 0 || Number.isNaN(seconds)) return '00:00';
  const h = Math.floor(seconds / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  const s = Math.floor(seconds % 60);
  if (h > 0) return `${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
}

export function shouldIgnoreImportFile(name) {
  const clean = String(name || '');
  return !clean || clean.startsWith('.') || clean.toLowerCase() === 'thumbs.db';
}

export async function combineFilesIntoSingleBlob(items) {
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

export async function extractFilesFromDataTransfer(dataTransfer) {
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

export function createParserHistoryStore({ getUserId, getActiveProfileId, getTargetProfileId }) {
  const serverHistoryCache = {};

  function getLocalHistory() {
    const userKey = getUserId() || 'guest';
    return readJSON(`${STORAGE_HISTORY_KEY}_${userKey}`, {}) || {};
  }

  function saveLocalHistory(name, size, epochs, profileId, profileName) {
    const userKey = getUserId() || 'guest';
    const pid = profileId || getActiveProfileId() || '';
    const hist = getLocalHistory();
    const key = `${pid}::${name}`;
    hist[key] = { name, size, epochs: epochs || 0, profile_id: pid, profile_name: profileName || '', parsed_at: new Date().toISOString() };
    writeJSON(`${STORAGE_HISTORY_KEY}_${userKey}`, hist);
    serverHistoryCache[key] = hist[key];
  }

  function mergeServerHistory(historyMap, jobsList) {
    if (historyMap && typeof historyMap === 'object') Object.assign(serverHistoryCache, historyMap);
    (jobsList || []).forEach((j) => {
      if (j.status === 'done' && j.filename) {
        const key = `${j.profile_id || ''}::${j.filename}`;
        serverHistoryCache[key] = {
          name: j.filename, size: j.total_bytes || 0, epochs: j.epochs || 0,
          profile_id: j.profile_id || '', profile_name: j.profile_name || '',
          parsed_at: j.finished_at || j.created_at
        };
      }
    });
  }

  function getFileParseRecord(name, targetProfileId) {
    const pid = targetProfileId !== undefined ? targetProfileId : (getTargetProfileId() || getActiveProfileId() || '');
    const allRecords = [...Object.values(serverHistoryCache), ...Object.values(getLocalHistory())];
    const same = allRecords.find((r) => r && r.name === name && r.profile_id && r.profile_id === pid);
    if (same) return { ...same, sameProfile: true };
    const other = allRecords.find((r) => r && r.name === name && r.profile_id && r.profile_id !== pid);
    if (other) return { ...other, sameProfile: false, otherProfileName: other.profile_name || 'inny profil' };
    return null;
  }

  return { saveLocalHistory, mergeServerHistory, getFileParseRecord };
}
