import { registerPlugin } from '@capacitor/core';
import { Geolocation } from '@capacitor/geolocation';
import { haversineMeters } from '../core/geo.js';
import { getNetworkOnline, isNativePlatform, onNetworkStatusChange } from './native-bridge.js';
import { createOfflineTelemetryQueue } from './offline-queue.js';

const BackgroundGeolocation = registerPlugin('BackgroundGeolocation');

const MAX_ACCURACY_M = 100;
const MAX_TELEPORT_KMH = 300;
const CHUNK_FLUSH_SIZE = 10;
const AUTO_SYNC_INTERVAL_MS = 30000;

export function filterAndNormalizeFix(rawFix, prevAccepted = null) {
  const lat = Number(rawFix?.lat ?? rawFix?.coords?.latitude ?? rawFix?.latitude);
  const lon = Number(rawFix?.lon ?? rawFix?.coords?.longitude ?? rawFix?.longitude);
  if (!Number.isFinite(lat) || !Number.isFinite(lon)) {
    return { accepted: false, reason: 'non_finite' };
  }
  if ((lat === 0 && lon === 0) || lat < -90 || lat > 90 || lon < -180 || lon > 180) {
    return { accepted: false, reason: 'out_of_range' };
  }

  const accuracyM = Number(rawFix?.accuracy ?? rawFix?.coords?.accuracy);
  if (Number.isFinite(accuracyM) && accuracyM > MAX_ACCURACY_M) {
    return { accepted: false, reason: 'low_accuracy' };
  }

  const tsMs = Number.isFinite(rawFix?.timestamp)
    ? rawFix.timestamp
    : (Number.isFinite(rawFix?.time) ? rawFix.time : Date.now());
  const point = {
    timestamp: new Date(tsMs).toISOString(),
    lat: Math.round(lat * 1e6) / 1e6,
    lon: Math.round(lon * 1e6) / 1e6
  };

  const alt = Number(rawFix?.altitude ?? rawFix?.coords?.altitude);
  if (Number.isFinite(alt)) {
    point.altitude_m = Math.round(alt * 10) / 10;
  }

  let distM = 0;
  let speedKmh = 0;
  const rawSpeedMs = Number(rawFix?.speed ?? rawFix?.coords?.speed);

  if (prevAccepted) {
    const dtSec = (tsMs - prevAccepted.tsMs) / 1000;
    if (dtSec > 0) {
      distM = haversineMeters(prevAccepted.lat, prevAccepted.lon, point.lat, point.lon);
      if (dtSec <= 30) {
        const calcKmh = (distM / dtSec) * 3.6;
        if (calcKmh > MAX_TELEPORT_KMH) {
          return { accepted: false, reason: 'teleport_spike' };
        }
        speedKmh = calcKmh;
      }
    }
  }

  if (speedKmh <= 0 && Number.isFinite(rawSpeedMs) && rawSpeedMs >= 0) {
    speedKmh = rawSpeedMs * 3.6;
  }
  point.speed_kmh = Math.round(speedKmh * 10) / 10;

  return {
    accepted: true,
    point,
    distM,
    tsMs
  };
}

export function createGpsRecorder({
  getOwnerId = () => '',
  queue = createOfflineTelemetryQueue({ getOwnerId }),
  onStateChange,
  backgroundPlugin = BackgroundGeolocation,
  geolocationPlugin = Geolocation,
  nativeCheck = isNativePlatform
} = {}) {
  let status = 'idle'; // 'idle' | 'recording' | 'paused'
  let activeProfileId = '';
  let activeOwnerId = '';
  let watchId = null;
  let watchBackend = null; // 'background' | 'geolocation' | 'web' | null
  let syncTimer = null;
  let unsubscribeNetwork = null;
  let chunk = [];
  // Porcje czekające na zapis w telefonie, razem z profilem i kontem, dla których je nagrano.
  const unsaved = [];
  let prevFix = null;
  let recordedCount = 0;
  let pendingCount = 0;
  let failedCount = 0;
  let distanceM = 0;
  let lastFix = null;
  let lastSyncAt = null;
  let errorMsg = '';
  let externalMode = false;
  let pausedBeforeExternal = null; // profil i konto ręcznego nagrania wstrzymanego przed nawigacją

  function notify() {
    if (typeof onStateChange === 'function') {
      onStateChange(getState());
    }
  }

  function getState() {
    return {
      status,
      profileId: activeProfileId,
      recordedCount,
      pendingCount: pendingCount + chunk.length + unsaved.reduce((n, item) => n + item.points.length, 0),
      failedCount,
      distanceM: Math.round(distanceM),
      lastFix,
      lastSyncAt,
      error: errorMsg
    };
  }

  async function refreshPendingCount() {
    pendingCount = await queue.getPendingCount();
    failedCount = await queue.getFailedCount();
    notify();
  }

  async function commitChunk() {
    if (chunk.length > 0 && activeProfileId) {
      unsaved.push({ profileId: activeProfileId, ownerId: activeOwnerId, points: chunk });
      chunk = [];
    }
    if (unsaved.length === 0) return;
    while (unsaved.length > 0) {
      const item = unsaved.shift();
      try {
        await queue.enqueuePoints(item.profileId, item.points, item.ownerId);
      } catch (err) {
        unsaved.unshift(item); // ponowi kolejna porcja, synchronizacja albo następne nagranie
        errorMsg = 'Nie udało się zapisać punktów w telefonie. Zwolnij miejsce i nie zamykaj aplikacji.';
        notify();
        throw err;
      }
    }
    await refreshPendingCount();
  }

  async function syncNow() {
    await commitChunk();
    const online = await getNetworkOnline();
    if (!online) {
      await refreshPendingCount();
      return { sentPoints: 0, remainingPoints: pendingCount };
    }
    const res = await queue.flush();
    pendingCount = res.remainingPoints;
    failedCount = res.failedPoints;
    if (res.sentPoints > 0) {
      lastSyncAt = new Date().toISOString();
      errorMsg = '';
    }
    notify();
    return res;
  }

  async function retryFailed(profileId) {
    await queue.retryFailed(profileId);
    return syncNow();
  }

  async function discardFailed() {
    await queue.discardFailed();
    await refreshPendingCount();
  }

  async function handleFix(position, err) {
    if (err) {
      errorMsg = err.message || 'Błąd odczytu GPS.';
      notify();
      return;
    }
    if (status !== 'recording' || !position) return;

    const checked = filterAndNormalizeFix(position, prevFix);
    if (!checked.accepted) return;

    errorMsg = '';
    prevFix = { lat: checked.point.lat, lon: checked.point.lon, tsMs: checked.tsMs };
    lastFix = checked.point;
    distanceM += checked.distM;
    recordedCount++;
    chunk.push(checked.point);

    if (chunk.length >= CHUNK_FLUSH_SIZE) {
      await commitChunk().catch(() => {});
    } else {
      notify();
    }
  }

  async function startWatch() {
    if (nativeCheck()) {
      if (backgroundPlugin && typeof backgroundPlugin.addWatcher === 'function') {
        try {
          watchId = await backgroundPlugin.addWatcher(
            {
              backgroundMessage: 'NNAPER rejestruje Twój ślad GPS w tle.',
              backgroundTitle: 'Nagrywanie trasy NNAPER',
              requestPermissions: true,
              stale: false,
              distanceFilter: 5
            },
            (location, error) => {
              handleFix(location, error);
            }
          );
          watchBackend = 'background';
          return;
        } catch {
          // Fallback to foreground @capacitor/geolocation
        }
      }
      await geolocationPlugin.requestPermissions();
      watchId = await geolocationPlugin.watchPosition(
        { enableHighAccuracy: true, timeout: 10000, maximumAge: 2000 },
        (pos, err) => {
          handleFix(pos, err);
        }
      );
      watchBackend = 'geolocation';
      return;
    }
    if (typeof navigator === 'undefined' || !navigator.geolocation) {
      throw new Error('Brak obsługi GPS w tym urządzeniu.');
    }
    watchId = navigator.geolocation.watchPosition(
      (pos) => handleFix(pos, null),
      (err) => handleFix(null, err),
      { enableHighAccuracy: true, timeout: 10000, maximumAge: 2000 }
    );
    watchBackend = 'web';
  }

  async function stopWatch() {
    if (watchId === null) return;
    const id = watchId;
    const backend = watchBackend;
    watchId = null;
    watchBackend = null;
    if (backend === 'background' && backgroundPlugin && typeof backgroundPlugin.removeWatcher === 'function') {
      await backgroundPlugin.removeWatcher({ id: String(id) }).catch(() => {});
    } else if (backend === 'geolocation' || (backend === null && nativeCheck())) {
      await geolocationPlugin.clearWatch({ id: String(id) }).catch(() => {});
    } else if (typeof navigator !== 'undefined' && navigator.geolocation) {
      navigator.geolocation.clearWatch(id);
    }
  }

  async function start(profileId) {
    if (!profileId) {
      throw new Error('Wybierz konkretny profil przed rozpoczęciem nagrywania.');
    }
    externalMode = false;
    pausedBeforeExternal = null;
    if (chunk.length > 0) await commitChunk().catch(() => {});
    activeProfileId = profileId;
    activeOwnerId = getOwnerId() || '';
    errorMsg = '';
    if (status === 'idle') {
      recordedCount = 0;
      distanceM = 0;
      prevFix = null;
    }
    const resumeTo = status === 'paused' ? 'paused' : 'idle';
    status = 'recording'; // pierwszy odczyt może przyjść przed końcem startWatch
    try {
      await startWatch();
    } catch (err) {
      status = resumeTo;
      errorMsg = err?.message || 'Nie udało się uruchomić GPS.';
      notify();
      throw err;
    }
    if (!syncTimer) {
      syncTimer = setInterval(() => {
        syncNow().catch(() => {});
      }, AUTO_SYNC_INTERVAL_MS);
    }
    if (!unsubscribeNetwork) {
      unsubscribeNetwork = onNetworkStatusChange((online) => {
        if (online) syncNow().catch(() => {});
      });
    }
    await refreshPendingCount();
  }

  /** Nagrywanie punktami z nawigacji. Zwraca false, gdy trwa już ręczne nagranie: wtedy go nie przejmuje. */
  async function startExternal(profileId) {
    if (!profileId) {
      throw new Error('Wybierz konkretny profil przed rozpoczęciem nagrywania.');
    }
    if (status === 'recording' && !externalMode) return false;
    if (status === 'paused') {
      pausedBeforeExternal = { profileId: activeProfileId, ownerId: activeOwnerId };
    }
    await commitChunk().catch(() => {});
    await stopWatch();
    externalMode = true;
    activeProfileId = profileId;
    activeOwnerId = getOwnerId() || '';
    errorMsg = '';
    if (status === 'idle') {
      recordedCount = 0;
      distanceM = 0;
      prevFix = null;
    }
    status = 'recording';
    if (!syncTimer) {
      syncTimer = setInterval(() => {
        syncNow().catch(() => {});
      }, AUTO_SYNC_INTERVAL_MS);
    }
    if (!unsubscribeNetwork) {
      unsubscribeNetwork = onNetworkStatusChange((online) => {
        if (online) syncNow().catch(() => {});
      });
    }
    await refreshPendingCount();
    return true;
  }

  async function ingestExternalFix(rawFix) {
    if (!externalMode || status !== 'recording') return;
    await handleFix(rawFix, null);
  }

  async function stopExternal() {
    if (!externalMode) return;
    externalMode = false;
    const resumed = pausedBeforeExternal;
    pausedBeforeExternal = null;
    status = resumed ? 'paused' : 'idle';
    if (!resumed) {
      if (syncTimer) {
        clearInterval(syncTimer);
        syncTimer = null;
      }
      if (unsubscribeNetwork) {
        unsubscribeNetwork();
        unsubscribeNetwork = null;
      }
    }
    await syncNow().catch(() => {});
    if (resumed && status === 'paused') {
      activeProfileId = resumed.profileId;
      activeOwnerId = resumed.ownerId;
      prevFix = null;
    }
    notify();
  }

  async function pause() {
    if (status !== 'recording') return;
    status = 'paused';
    await stopWatch();
    await commitChunk().catch(() => {});
    notify();
  }

  async function stop() {
    status = 'idle';
    externalMode = false;
    pausedBeforeExternal = null;
    await stopWatch();
    if (syncTimer) {
      clearInterval(syncTimer);
      syncTimer = null;
    }
    if (unsubscribeNetwork) {
      unsubscribeNetwork();
      unsubscribeNetwork = null;
    }
    await syncNow().catch(() => {});
    notify();
  }

  refreshPendingCount().catch(() => {});

  return {
    start,
    startExternal,
    stopExternal,
    ingestExternalFix,
    isExternalMode: () => externalMode,
    pause,
    stop,
    syncNow,
    retryFailed,
    discardFailed,
    getState,
    refreshPendingCount
  };
}
