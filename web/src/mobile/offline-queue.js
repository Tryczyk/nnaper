import { apiJson } from '../core/api.js';

const DB_NAME = 'nnaper_mobile_telemetry';
const STORE_NAME = 'batches';
const DB_VERSION = 1;

// Statusy, których ponawianie tej samej paczki nie naprawi. Paczka jest odkładana (failed), nie kasowana.
const PERMANENT_STATUSES = new Set([400, 404, 409, 413, 422]);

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

function byCreatedAt(a, b) {
  return (a.created_at || 0) - (b.created_at || 0);
}

function createMemoryBackingStore() {
  const map = new Map();
  return {
    async replace(removeIds, putBatches) {
      removeIds.forEach((id) => map.delete(id));
      putBatches.forEach((b) => map.set(b.client_batch_id, { ...b, points: b.points.map((p) => ({ ...p })) }));
    },
    async getAll() {
      return Array.from(map.values()).sort(byCreatedAt);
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
    // Jedna transakcja: scalenie lub podział paczki nigdy nie gubi punktów przy zamknięciu aplikacji.
    async replace(removeIds, putBatches) {
      const db = await getDb();
      if (!db) return fallback.replace(removeIds, putBatches);
      return new Promise((resolve, reject) => {
        const tx = db.transaction(STORE_NAME, 'readwrite');
        const store = tx.objectStore(STORE_NAME);
        removeIds.forEach((id) => store.delete(id));
        putBatches.forEach((b) => store.put(b));
        tx.oncomplete = () => resolve();
        tx.onerror = () => reject(tx.error);
        tx.onabort = () => reject(tx.error);
      });
    },
    async getAll() {
      const db = await getDb();
      if (!db) return fallback.getAll();
      return new Promise((resolve, reject) => {
        const tx = db.transaction(STORE_NAME, 'readonly');
        const req = tx.objectStore(STORE_NAME).getAll();
        req.onsuccess = () => resolve((Array.isArray(req.result) ? req.result : []).sort(byCreatedAt));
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

function countPoints(batches) {
  return batches.reduce((acc, b) => acc + (Array.isArray(b.points) ? b.points.length : 0), 0);
}

export function createOfflineTelemetryQueue({
  maxBatchSize = 500,
  sendBatch = defaultSendBatch,
  getOwnerId = () => ''
} = {}) {
  const store = createIdbBackingStore();
  const batchLimit = Math.max(1, Math.min(5000, Number(maxBatchSize) || 500));
  let flushing = false;

  // Paczki sprzed wprowadzenia user_id traktujemy jako należące do bieżącego konta.
  const isOwn = (b) => !b.user_id || b.user_id === (getOwnerId() || '');

  async function enqueuePoints(profileId, points, ownerId = getOwnerId()) {
    if (!profileId || !Array.isArray(points) || points.length === 0) return [];
    const created = [];
    for (let i = 0; i < points.length; i += batchLimit) {
      created.push({
        client_batch_id: generateClientBatchId(),
        user_id: ownerId || '',
        profile_id: profileId,
        created_at: Date.now() + i,
        points: points.slice(i, i + batchLimit)
      });
    }
    await store.replace([], created);
    return created;
  }

  async function listBatches() {
    return store.getAll();
  }

  async function listReady() {
    return (await listBatches()).filter((b) => isOwn(b) && !b.failed);
  }

  async function listFailed() {
    return (await listBatches()).filter((b) => isOwn(b) && b.failed);
  }

  async function getPendingCount() {
    return countPoints(await listReady());
  }

  async function getFailedCount() {
    return countPoints(await listFailed());
  }

  // Scala drobne paczki. Paczka już raz wysyłana zachowuje client_batch_id (idempotentne ponowienie).
  async function coalesce() {
    const groups = new Map();
    for (const b of await listReady()) {
      if (b.attempted) continue;
      const key = `${b.user_id || ''}|${b.profile_id}`;
      const list = groups.get(key) || [];
      const last = list[list.length - 1];
      if (last && last.size + b.points.length <= batchLimit) {
        last.items.push(b);
        last.size += b.points.length;
      } else {
        list.push({ items: [b], size: b.points.length });
      }
      groups.set(key, list);
    }
    for (const list of groups.values()) {
      for (const { items } of list) {
        if (items.length < 2) continue;
        await store.replace(
          items.map((b) => b.client_batch_id),
          [{ ...items[0], client_batch_id: generateClientBatchId(), points: items.flatMap((b) => b.points) }]
        );
      }
    }
  }

  async function flush() {
    const result = { sentBatches: 0, sentPoints: 0, droppedBatches: 0, droppedPoints: 0 };
    if (!flushing) {
      flushing = true;
      try {
        await coalesce();
        for (const queued of await listReady()) {
          if (!(await sendOne(queued, result))) break;
        }
      } finally {
        flushing = false;
      }
    }
    return { ...result, remainingPoints: await getPendingCount(), failedPoints: await getFailedCount() };
  }

  // Zwraca false, gdy błąd jest przejściowy (sieć, 401, 429, 5xx) i trzeba przerwać wysyłkę.
  async function sendOne(queued, result) {
    let batch = { ...queued, attempted: true };
    if (!queued.attempted) await store.replace([], [batch]);

    for (;;) {
      try {
        await sendBatch(batch);
        await store.replace([batch.client_batch_id], []);
        result.sentBatches++;
        result.sentPoints += batch.points.length;
        return true;
      } catch (err) {
        if (!PERMANENT_STATUSES.has(err?.status)) return false;

        const invalid = new Set(Array.isArray(err?.data?.invalid_points) ? err.data.invalid_points : []);
        const valid = batch.points.filter((_, i) => !invalid.has(i));
        if (valid.length > 0 && valid.length < batch.points.length) {
          // Serwer wskazał wadliwe punkty: usuwamy tylko je i wysyłamy resztę.
          result.droppedPoints += batch.points.length - valid.length;
          const next = { ...batch, client_batch_id: generateClientBatchId(), points: valid };
          await store.replace([batch.client_batch_id], [next]);
          batch = next;
          continue;
        }
        await store.replace([], [{ ...batch, failed: true, error: String(err?.message || ''), status: err.status }]);
        result.droppedBatches++;
        return true;
      }
    }
  }

  // Przenosi odłożone paczki do wskazanego profilu i przywraca je do wysyłki.
  async function retryFailed(profileId, ownerId = getOwnerId()) {
    const failed = await listFailed();
    if (!profileId || failed.length === 0) return 0;
    await store.replace(
      failed.map((b) => b.client_batch_id),
      failed.map((b) => ({
        client_batch_id: generateClientBatchId(),
        user_id: ownerId || '',
        profile_id: profileId,
        created_at: b.created_at,
        points: b.points
      }))
    );
    return countPoints(failed);
  }

  async function discardFailed() {
    const failed = await listFailed();
    await store.replace(failed.map((b) => b.client_batch_id), []);
    return countPoints(failed);
  }

  return {
    enqueuePoints, listBatches, getPendingCount, getFailedCount, flush, retryFailed, discardFailed
  };
}
