import { apiJson } from '../core/api.js';

const DB_NAME = 'nnaper_mobile_telemetry';
const STORE_NAME = 'batches';
const DB_VERSION = 1;

export function generateClientBatchId() {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID();
  }
  const rnd = () => Math.floor((1 + Math.random()) * 0x10000).toString(16).slice(1);
  return `${rnd()}${rnd()}-${rnd()}-4${rnd().slice(1)}-a${rnd().slice(1)}-${rnd()}${rnd()}${rnd()}`;
}

function openTelemetryDB() {
  if (typeof indexedDB === 'undefined') {
    return Promise.resolve(null);
  }
  return new Promise((resolve, reject) => {
    try {
      const req = indexedDB.open(DB_NAME, DB_VERSION);
      req.onupgradeneeded = () => {
        const db = req.result;
        if (!db.objectStoreNames.contains(STORE_NAME)) {
          db.createObjectStore(STORE_NAME, { keyPath: 'client_batch_id' });
        }
      };
      req.onsuccess = () => resolve(req.result);
      req.onerror = () => reject(req.error || new Error('IndexedDB open failed'));
    } catch (err) {
      reject(err);
    }
  });
}

function createMemoryBackingStore() {
  const map = new Map();
  return {
    async put(batch) {
      map.set(batch.client_batch_id, structuredClone ? structuredClone(batch) : { ...batch, points: [...batch.points] });
    },
    async delete(id) {
      map.delete(id);
    },
    async getAll() {
      return Array.from(map.values()).sort((a, b) => a.created_at - b.created_at);
    }
  };
}

function createIdbBackingStore() {
  const fallback = createMemoryBackingStore();
  let dbPromise = null;

  async function getDb() {
    if (!dbPromise) {
      dbPromise = openTelemetryDB().catch(() => null);
    }
    return dbPromise;
  }

  return {
    async put(batch) {
      const db = await getDb();
      if (!db) return fallback.put(batch);
      return new Promise((resolve, reject) => {
        const tx = db.transaction(STORE_NAME, 'readwrite');
        tx.objectStore(STORE_NAME).put(batch);
        tx.oncomplete = () => resolve();
        tx.onerror = () => reject(tx.error);
      });
    },
    async delete(id) {
      const db = await getDb();
      if (!db) return fallback.delete(id);
      return new Promise((resolve, reject) => {
        const tx = db.transaction(STORE_NAME, 'readwrite');
        tx.objectStore(STORE_NAME).delete(id);
        tx.oncomplete = () => resolve();
        tx.onerror = () => reject(tx.error);
      });
    },
    async getAll() {
      const db = await getDb();
      if (!db) return fallback.getAll();
      return new Promise((resolve, reject) => {
        const tx = db.transaction(STORE_NAME, 'readonly');
        const req = tx.objectStore(STORE_NAME).getAll();
        req.onsuccess = () => {
          const rows = Array.isArray(req.result) ? req.result : [];
          rows.sort((a, b) => (a.created_at || 0) - (b.created_at || 0));
          resolve(rows);
        };
        req.onerror = () => reject(req.error);
      });
    }
  };
}

async function defaultSendBatch(batch) {
  return apiJson('/api/v1/telemetry/ingest', {
    method: 'POST',
    json: {
      profile_id: batch.profile_id,
      client_batch_id: batch.client_batch_id,
      points: batch.points
    }
  });
}

export function createOfflineTelemetryQueue({ maxBatchSize = 500, sendBatch = defaultSendBatch } = {}) {
  const store = createIdbBackingStore();
  let flushing = false;

  async function enqueuePoints(profileId, points) {
    if (!profileId || !Array.isArray(points) || points.length === 0) return [];
    const safeLimit = Math.max(1, Math.min(5000, Number(maxBatchSize) || 500));
    const created = [];
    for (let i = 0; i < points.length; i += safeLimit) {
      const slice = points.slice(i, i + safeLimit);
      const batch = {
        client_batch_id: generateClientBatchId(),
        profile_id: profileId,
        created_at: Date.now() + i,
        points: slice
      };
      await store.put(batch);
      created.push(batch);
    }
    return created;
  }

  async function listBatches() {
    return store.getAll();
  }

  async function getPendingCount() {
    const batches = await listBatches();
    return batches.reduce((acc, b) => acc + (Array.isArray(b.points) ? b.points.length : 0), 0);
  }

  async function flush() {
    if (flushing) {
      return { sentBatches: 0, sentPoints: 0, droppedBatches: 0, remainingPoints: await getPendingCount() };
    }
    flushing = true;
    let sentBatches = 0;
    let sentPoints = 0;
    let droppedBatches = 0;

    try {
      const batches = await listBatches();
      for (const batch of batches) {
        try {
          await sendBatch(batch);
          await store.delete(batch.client_batch_id);
          sentBatches++;
          sentPoints += Array.isArray(batch.points) ? batch.points.length : 0;
        } catch (err) {
          // Permanent validation error (400/422) drops only the broken batch; 401/5xx/network stops & keeps client_batch_id for idempotent retry.
          if (err?.status === 400 || err?.status === 422) {
            await store.delete(batch.client_batch_id);
            droppedBatches++;
            continue;
          }
          break;
        }
      }
      const remainingPoints = await getPendingCount();
      return { sentBatches, sentPoints, droppedBatches, remainingPoints };
    } finally {
      flushing = false;
    }
  }

  return { enqueuePoints, listBatches, getPendingCount, flush };
}
