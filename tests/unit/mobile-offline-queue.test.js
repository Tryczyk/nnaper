import { describe, expect, it } from 'vitest';
import { createGpsRecorder, filterAndNormalizeFix } from '../../web/src/mobile/gps-recorder.js';
import { createOfflineTelemetryQueue } from '../../web/src/mobile/offline-queue.js';

describe('mobile/offline-queue', () => {
  it('chunks large point arrays and preserves client_batch_id across transient retry', async () => {
    const sentBatches = [];
    let failFirst = true;

    const queue = createOfflineTelemetryQueue({
      maxBatchSize: 2,
      sendBatch: async (batch) => {
        sentBatches.push(batch.client_batch_id);
        if (failFirst) {
          failFirst = false;
          const err = new Error('Offline timeout');
          err.status = 503;
          throw err;
        }
        return { duplicate: false, inserted: batch.points.length };
      }
    });

    await queue.enqueuePoints('prof-uuid-1', [
      { timestamp: '2026-12-18T10:00:00Z', lat: 54.35, lon: 18.64 },
      { timestamp: '2026-12-18T10:00:01Z', lat: 54.351, lon: 18.641 },
      { timestamp: '2026-12-18T10:00:02Z', lat: 54.352, lon: 18.642 }
    ]);

    expect(await queue.getPendingCount()).toBe(3);

    const firstFlush = await queue.flush();
    expect(firstFlush.sentBatches).toBe(0);
    expect(firstFlush.remainingPoints).toBe(3);

    const secondFlush = await queue.flush();
    expect(secondFlush.sentBatches).toBe(2);
    expect(secondFlush.sentPoints).toBe(3);
    expect(secondFlush.remainingPoints).toBe(0);
    // Retried first batch MUST reuse exact same client_batch_id for backend idempotency.
    expect(sentBatches[0]).toBe(sentBatches[1]);
    expect(sentBatches[1]).not.toBe(sentBatches[2]);
  });

  it('drops permanent 400 validation batch so remaining queue continues', async () => {
    const queue = createOfflineTelemetryQueue({
      maxBatchSize: 1,
      sendBatch: async (batch) => {
        if (batch.points[0].lat === 999) {
          const err = new Error('Invalid coords');
          err.status = 400;
          throw err;
        }
        return { duplicate: true, inserted: 0 };
      }
    });

    await queue.enqueuePoints('prof-uuid-1', [
      { timestamp: '2026-12-18T10:00:00Z', lat: 999, lon: 18.64 },
      { timestamp: '2026-12-18T10:00:05Z', lat: 54.35, lon: 18.64 }
    ]);

    const res = await queue.flush();
    expect(res.droppedBatches).toBe(1);
    expect(res.sentBatches).toBe(1);
    expect(res.remainingPoints).toBe(0);
    expect(res.failedPoints).toBe(1);
  });

  const pt = (i) => ({ timestamp: new Date(Date.UTC(2026, 11, 18, 10, 0, i)).toISOString(), lat: 54.35, lon: 18.64 });
  const httpError = (status, data) => Object.assign(new Error(`HTTP ${status}`), { status, data });

  it('merges small chunks recorded offline into few large batches', async () => {
    const sent = [];
    const queue = createOfflineTelemetryQueue({ sendBatch: async (b) => { sent.push(b); } });
    for (let i = 0; i < 120; i++) {
      await queue.enqueuePoints('prof', Array.from({ length: 10 }, (_, j) => pt(i * 10 + j)));
    }
    const res = await queue.flush();
    expect(sent.map((b) => b.points.length)).toEqual([500, 500, 200]);
    expect(sent.flatMap((b) => b.points.map((p) => p.timestamp))).toEqual(Array.from({ length: 1200 }, (_, i) => pt(i).timestamp));
    expect(res).toMatchObject({ sentPoints: 1200, remainingPoints: 0 });
  });

  it('sets aside a batch for a deleted profile without blocking others, then resends it to a chosen profile', async () => {
    const sent = [];
    const queue = createOfflineTelemetryQueue({
      sendBatch: async (b) => {
        if (b.profile_id === 'deleted') throw httpError(404);
        sent.push(b.profile_id);
      }
    });
    await queue.enqueuePoints('deleted', [pt(0), pt(1)]);
    await queue.enqueuePoints('alive', [pt(2)]);
    expect(await queue.flush()).toMatchObject({ sentPoints: 1, remainingPoints: 0, failedPoints: 2 });
    expect(await queue.flush()).toMatchObject({ sentBatches: 0, failedPoints: 2 });

    expect(await queue.retryFailed('alive')).toBe(2);
    expect(await queue.flush()).toMatchObject({ sentPoints: 2, failedPoints: 0 });
    expect(sent).toEqual(['alive', 'alive']);
  });

  it('drops only the points the server reports as invalid', async () => {
    const sent = [];
    const queue = createOfflineTelemetryQueue({
      sendBatch: async (b) => {
        const invalid = b.points.flatMap((p, i) => (p.lat === 999 ? [i] : []));
        if (invalid.length) throw httpError(400, { invalid_points: invalid });
        sent.push(...b.points);
      }
    });
    await queue.enqueuePoints('prof', [pt(0), { ...pt(1), lat: 999 }, pt(2)]);
    expect(await queue.flush()).toMatchObject({ sentPoints: 2, droppedPoints: 1, remainingPoints: 0, failedPoints: 0 });
    expect(sent).toHaveLength(2);
  });

  it('stops on 429 and never sends points of another account', async () => {
    let owner = 'user-a';
    let status = 429;
    const sent = [];
    const queue = createOfflineTelemetryQueue({
      getOwnerId: () => owner,
      sendBatch: async (b) => {
        if (status) throw httpError(status);
        sent.push(b);
      }
    });
    await queue.enqueuePoints('prof-a', [pt(0)]);
    expect(await queue.flush()).toMatchObject({ remainingPoints: 1, failedPoints: 0 });

    status = 0;
    owner = 'user-b';
    expect(await queue.flush()).toMatchObject({ sentPoints: 0, remainingPoints: 0 });
    owner = 'user-a';
    expect(await queue.flush()).toMatchObject({ sentPoints: 1, remainingPoints: 0 });
    expect(sent).toHaveLength(1);
  });
});

describe('mobile/gps-recorder filterAndNormalizeFix', () => {
  it('rejects null island, low accuracy, and teleport spikes while keeping valid motion', () => {
    const t0 = Date.UTC(2026, 11, 18, 10, 0, 0);

    expect(filterAndNormalizeFix({ coords: { latitude: 0, longitude: 0, accuracy: 5 }, timestamp: t0 }).accepted).toBe(false);
    expect(filterAndNormalizeFix({ coords: { latitude: 54.35, longitude: 18.64, accuracy: 250 }, timestamp: t0 }).accepted).toBe(false);

    const first = filterAndNormalizeFix({ coords: { latitude: 54.35, longitude: 18.64, accuracy: 8 }, timestamp: t0 });
    expect(first.accepted).toBe(true);

    const prev = { lat: first.point.lat, lon: first.point.lon, tsMs: first.tsMs };
    // 1-second jump to lon=0 (> 4000 km/h) must be rejected.
    expect(filterAndNormalizeFix({ coords: { latitude: 54.35, longitude: 0, accuracy: 8 }, timestamp: t0 + 1000 }, prev).accepted).toBe(false);

    // Realistic ~50 km/h movement over 10s (~139m north) must be accepted.
    const next = filterAndNormalizeFix({ coords: { latitude: 54.3512, longitude: 18.64, accuracy: 6 }, timestamp: t0 + 10000 }, prev);
    expect(next.accepted).toBe(true);
    expect(next.point.speed_kmh).toBeGreaterThan(30);
    expect(next.point.speed_kmh).toBeLessThan(80);
  });

  it('supports external fix ingestion during navigation without starting duplicate watchPosition', async () => {
    const queue = createOfflineTelemetryQueue({
      maxBatchSize: 10,
      sendBatch: async (batch) => ({ duplicate: false, inserted: batch.points.length })
    });
    const rec = createGpsRecorder({ queue });
    await rec.startExternal('prof-nav-1');
    expect(rec.getState().status).toBe('recording');
    expect(rec.isExternalMode()).toBe(true);

    const t0 = Date.UTC(2026, 11, 18, 12, 0, 0);
    await rec.ingestExternalFix({ coords: { latitude: 54.35, longitude: 18.64, accuracy: 5 }, timestamp: t0 });
    await rec.ingestExternalFix({ coords: { latitude: 54.351, longitude: 18.64, accuracy: 5 }, timestamp: t0 + 10000 });
    expect(rec.getState().recordedCount).toBe(2);

    await rec.stopExternal();
    expect(rec.getState().status).toBe('idle');
    expect(rec.isExternalMode()).toBe(false);
    expect(rec.getState().pendingCount).toBe(0);
  });

  it('leaves a manual recording alone when navigation wants to record', async () => {
    const queue = createOfflineTelemetryQueue({ sendBatch: async () => ({}) });
    let fix;
    let removed = 0;
    const rec = createGpsRecorder({
      queue,
      nativeCheck: () => true,
      backgroundPlugin: { addWatcher: async (_o, cb) => { fix = cb; return '1'; }, removeWatcher: async () => { removed++; } }
    });
    await rec.start('manual');
    expect(await rec.startExternal('nav')).toBe(false);
    await rec.stopExternal();
    expect(removed).toBe(0);
    expect(rec.getState()).toMatchObject({ status: 'recording', profileId: 'manual' });
    fix({ latitude: 54.35, longitude: 18.64, accuracy: 5, time: Date.UTC(2026, 5, 1) });
    expect(rec.getState().recordedCount).toBe(1);

    await rec.pause();
    expect(await rec.startExternal('nav')).toBe(true);
    await rec.stopExternal();
    expect(rec.getState()).toMatchObject({ status: 'paused', profileId: 'manual' });
    await rec.stop();
    expect(rec.getState().status).toBe('idle');
  });

  it('keeps points when the phone storage refuses a write and saves them later under the same profile', async () => {
    let broken = true;
    const saved = [];
    const queue = {
      enqueuePoints: async (profileId, points) => { if (broken) throw new Error('QuotaExceededError'); saved.push([profileId, points.length]); },
      getPendingCount: async () => 0,
      getFailedCount: async () => 0,
      flush: async () => ({ sentPoints: 0, remainingPoints: 0, failedPoints: 0 })
    };
    const rec = createGpsRecorder({ queue, nativeCheck: () => false });
    await rec.startExternal('p1');
    for (let i = 0; i < 12; i++) {
      await rec.ingestExternalFix({ coords: { latitude: 54.35 + i * 0.0005, longitude: 18.64, accuracy: 5 }, timestamp: Date.UTC(2026, 5, 1) + i * 5000 });
    }
    await rec.stopExternal();
    expect(rec.getState()).toMatchObject({ status: 'idle', pendingCount: 12 });
    expect(rec.getState().error).toContain('Nie udało się zapisać');

    broken = false;
    await rec.startExternal('p2');
    await rec.stopExternal();
    expect(saved.every(([id]) => id === 'p1')).toBe(true);
    expect(saved.reduce((n, [, count]) => n + count, 0)).toBe(12);
    expect(rec.getState().pendingCount).toBe(0);
  });

  it('does not stay in recording when GPS cannot start', async () => {
    const queue = { getPendingCount: async () => 0, getFailedCount: async () => 0, flush: async () => ({ sentPoints: 0, remainingPoints: 0, failedPoints: 0 }) };
    const rec = createGpsRecorder({
      queue,
      backgroundPlugin: null,
      geolocationPlugin: { requestPermissions: async () => { throw new Error('Lokalizacja jest wyłączona'); } },
      nativeCheck: () => true
    });
    await expect(rec.start('p1')).rejects.toThrow('Lokalizacja jest wyłączona');
    expect(rec.getState()).toMatchObject({ status: 'idle', error: 'Lokalizacja jest wyłączona' });
  });

  it('normalizes background-geolocation fixes and removes native watcher on stop', async () => {
    const t0 = Date.UTC(2026, 11, 18, 14, 0, 0);
    const bgNorm = filterAndNormalizeFix({
      latitude: 54.3555,
      longitude: 18.6444,
      accuracy: 4,
      altitude: 12.3,
      speed: 10,
      time: t0
    });
    expect(bgNorm.accepted).toBe(true);
    expect(bgNorm.point.altitude_m).toBe(12.3);
    expect(bgNorm.point.speed_kmh).toBe(36);
    expect(bgNorm.tsMs).toBe(t0);

    let removedId = null;
    let cbRef = null;
    const queue = createOfflineTelemetryQueue({
      maxBatchSize: 10,
      sendBatch: async (batch) => ({ duplicate: false, inserted: batch.points.length })
    });
    const rec = createGpsRecorder({
      queue,
      nativeCheck: () => true,
      backgroundPlugin: {
        addWatcher: async (_opts, cb) => {
          cbRef = cb;
          return 'bg-watch-42';
        },
        removeWatcher: async ({ id }) => {
          removedId = id;
        }
      }
    });

    await rec.start('prof-bg-1');
    cbRef({ latitude: 54.3555, longitude: 18.6444, accuracy: 5, time: t0 }, null);
    await new Promise((r) => setTimeout(r, 10));
    expect(rec.getState().recordedCount).toBe(1);

    await rec.stop();
    expect(removedId).toBe('bg-watch-42');
    expect(rec.getState().status).toBe('idle');
  });
});
