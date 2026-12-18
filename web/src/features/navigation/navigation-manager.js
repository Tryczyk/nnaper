import { Geolocation } from '@capacitor/geolocation';
import { showToast } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import { haversineMeters } from '../../core/geo.js';
import { readString, writeString } from '../../core/storage.js';
import { getActiveProfileId, isAuthenticated } from '../auth/session.js';
import { isNativePlatform, onNetworkStatusChange } from '../../mobile/native-bridge.js';
import { getOfflineRoutesStore } from '../../mobile/offline-routes-store.js';
import { getSharedGpsRecorder } from '../../mobile/recorder-ui.js';
import { createNavHud } from './nav-hud.js';
import {
  buildUpcomingTurnList,
  computeBearingDeg,
  computeRouteCumDist,
  normalizeRouteSteps,
  resolveNavTheme,
  resolveNavigationState
} from './nav-math.js';
import { createNavVoiceController, createWakeLockController } from './nav-voice.js';

const SIM_TICK_MS = 250;
const REROUTE_COOLDOWN_MS = 8000;
const REROUTE_OFF_STREAK = 2;
const NAV_THEME_KEY = 'nnaper_nav_theme';

export function initNavigationManager(map, { routeManager, mobileNav, drawers } = {}) {
  const voice = createNavVoiceController();
  const wakeLock = createWakeLockController();

  let active = false;
  let simulateMode = false;
  let simSpeedMult = 1;
  let simTimer = null;
  let simAlongM = 0;
  let gpsWatchId = null;
  let navRoute = null;
  let prevState = null;
  let lastValidFix = null;
  let cameraMode = '3d';
  let followCamera = true;
  let offRouteStreak = 0;
  let rerouteInFlight = false;
  let lastRerouteAt = 0;
  let arrivalAnnounced = false;
  let savedCamera = null;
  let turnListOpen = false;
  let recordingDuringNav = false;
  let isOnline = typeof navigator !== 'undefined' ? navigator.onLine !== false : true;
  let themePref = readString(NAV_THEME_KEY, 'auto') || 'auto';
  if (!['auto', 'day', 'night'].includes(themePref)) themePref = 'auto';

  function updateCamera(st, forceImmediate = false) {
    if (!map || !followCamera || !st) return;
    const is3d = cameraMode === '3d';
    const zoom = is3d
      ? (st.speedKmh > 90 ? 15.6 : st.speedKmh > 55 ? 16.4 : 17.2)
      : 15.6;
    map.easeTo({
      center: [st.snappedLon, st.snappedLat],
      bearing: is3d ? st.displayHeading : 0,
      pitch: is3d ? 58 : 0,
      zoom,
      padding: { top: 135, bottom: 185, left: 0, right: 0 },
      duration: forceImmediate ? 300 : (simulateMode ? 240 : 450)
    });
  }

  const hud = createNavHud(map, {
    onToggleVoice: () => {
      voice.toggleMute();
      hud.syncVoice(voice.isMuted());
    },
    onToggleViewMode: () => {
      cameraMode = cameraMode === '3d' ? '2d' : '3d';
      hud.syncViewMode(cameraMode);
      followCamera = true;
      hud.syncRecenter(followCamera);
      if (prevState) updateCamera(prevState, true);
    },
    onCycleSimSpeed: () => {
      simSpeedMult = simSpeedMult === 1 ? 2 : simSpeedMult === 2 ? 4 : 1;
      hud.syncSimSpeed(simSpeedMult);
    },
    onRecenter: () => {
      followCamera = true;
      hud.syncRecenter(followCamera);
      if (prevState) updateCamera(prevState, true);
    },
    onFallbackSim: () => {
      if (active) startNavigation({ simulate: true });
    },
    onStop: () => {
      stopNavigation();
    },
    onToggleTurnList: () => {
      setTurnListOpen(!turnListOpen);
    },
    onCloseTurnList: () => {
      setTurnListOpen(false);
    },
    onCycleTheme: () => {
      const order = ['auto', 'day', 'night'];
      themePref = order[(order.indexOf(themePref) + 1) % order.length];
      writeString(NAV_THEME_KEY, themePref);
      hud.syncTheme(themePref, resolveNavTheme(themePref));
    },
    onToggleRecord: () => {
      toggleNavRecording().catch(() => {});
    }
  });

  function refreshTurnList() {
    if (!turnListOpen || !navRoute) return;
    const list = buildUpcomingTurnList(
      navRoute.steps,
      prevState?.nextStepIndex ?? 0,
      prevState?.alongRouteM ?? 0
    );
    hud.renderTurnList(list);
  }

  function setTurnListOpen(open) {
    turnListOpen = Boolean(open);
    hud.setTurnListOpen(turnListOpen);
    if (turnListOpen) refreshTurnList();
  }

  async function toggleNavRecording() {
    if (simulateMode) {
      showToast('Nagrywanie GPS jest niedostępne w trybie symulacji.');
      return;
    }
    const rec = getSharedGpsRecorder();
    if (recordingDuringNav) {
      recordingDuringNav = false;
      await rec.stopExternal();
      hud.syncRecord(false, !simulateMode);
      events.emit(EVENTS.TRACKS_UPDATED);
      showToast('Zatrzymano nagrywanie śladu GPS.');
      return;
    }
    if (!isAuthenticated()) {
      showToast('Zaloguj się, aby nagrywać ślad GPS podczas nawigacji.');
      return;
    }
    const profileId = getActiveProfileId();
    if (!profileId) {
      showToast('Wybierz konkretny profil (nie "Wszystkie profile"), aby nagrywać ślad.');
      return;
    }
    await rec.startExternal(profileId);
    recordingDuringNav = true;
    hud.syncRecord(true, !simulateMode);
    showToast('Nagrywanie śladu GPS uruchomione.');
  }

  function hydrateNavRoute(rawRoute) {
    if (!rawRoute?.coordinates?.length || rawRoute.coordinates.length < 2) return null;
    const cumDist = computeRouteCumDist(rawRoute.coordinates);
    const totalM = Number(rawRoute.distanceM) || cumDist[cumDist.length - 1] || 0;
    const totalS = Number(rawRoute.durationS) || totalM / 12.5;
    const steps = normalizeRouteSteps(rawRoute.steps, rawRoute.coordinates, cumDist, totalM, totalS);
    getOfflineRoutesStore().loadActiveNavSession().then((sess) => {
    if (!sess || active || typeof document === 'undefined') return;
    const banner = document.getElementById('nav-resume-banner');
    if (!banner) return;
    const labelEl = banner.querySelector('#nav-resume-label');
    if (labelEl) labelEl.textContent = `Wznów nawigację: ${sess.label || 'Zapisana trasa'}`;
    banner.hidden = false;
    const btnResume = banner.querySelector('#btn-nav-resume-yes');
    const btnDismiss = banner.querySelector('#btn-nav-resume-no');
    if (btnResume) {
      btnResume.onclick = () => {
        banner.hidden = true;
        startNavigation({ simulate: sess.simulateMode, routeOverride: sess.route });
      };
    }
    if (btnDismiss) {
      btnDismiss.onclick = () => {
        banner.hidden = true;
        getOfflineRoutesStore().clearActiveNavSession().catch(() => {});
      };
    }
  }).catch(() => {});

  return {
      coords: rawRoute.coordinates,
      cumDist,
      distanceM: totalM,
      durationS: totalS,
      steps,
      cameras: Array.isArray(rawRoute.cameras) ? rawRoute.cameras : []
    };
  }

  async function tryAutoReroute(lon, lat) {
    if (rerouteInFlight || simulateMode || !routeManager?.recalculateFromCurrentPosition) return;
    if (Date.now() - lastRerouteAt < REROUTE_COOLDOWN_MS) return;

    rerouteInFlight = true;
    lastRerouteAt = Date.now();
    offRouteStreak = 0;
    hud.setStatusBanner('Zjechano z trasy — przeliczanie...', false);
    hud.setModeBadge('PRZELICZANIE');
    voice.announceReroute();

    try {
      const updated = await routeManager.recalculateFromCurrentPosition(lon, lat);
      if (!active) return;
      const hydrated = hydrateNavRoute(updated);
      if (hydrated) {
        navRoute = hydrated;
        prevState = null;
        voice.resetAnnouncements();
        hud.setStatusBanner('', false);
        hud.setModeBadge('GPS');
      }
    } catch {
      if (active) hud.setStatusBanner('Brak zasięgu przy przeliczaniu trasy.', false);
    } finally {
      rerouteInFlight = false;
    }
  }

  function handlePositionFix(rawFix) {
    if (!active || !navRoute) return;
    const lat = Number(rawFix?.lat ?? rawFix?.coords?.latitude);
    const lon = Number(rawFix?.lon ?? rawFix?.coords?.longitude);
    const accuracyM = Number(rawFix?.accuracy ?? rawFix?.coords?.accuracy);
    if (!Number.isFinite(lat) || !Number.isFinite(lon) || (lat === 0 && lon === 0)) return;
    if (Number.isFinite(accuracyM) && accuracyM > 150) return;

    const tsMs = Number.isFinite(rawFix?.timestampMs)
      ? rawFix.timestampMs
      : (Number.isFinite(rawFix?.timestamp) ? rawFix.timestamp : Date.now());

    if (lastValidFix && tsMs > lastValidFix.tsMs) {
      const dt = (tsMs - lastValidFix.tsMs) / 1000;
      if (dt > 0 && dt <= 30) {
        const kmh = (haversineMeters(lastValidFix.lat, lastValidFix.lon, lat, lon) / dt) * 3.6;
        if (kmh > 320) return;
      }
    }
    lastValidFix = { lat, lon, tsMs };

    const st = resolveNavigationState(
      {
        lat,
        lon,
        speedMs: Number(rawFix?.speedMs ?? rawFix?.coords?.speed),
        headingDeg: Number(rawFix?.headingDeg ?? rawFix?.coords?.heading),
        accuracyM,
        timestampMs: tsMs
      },
      navRoute,
      prevState
    );
    if (!st) return;
    prevState = st;
    if (!rerouteInFlight && !st.offRoute && isOnline) hud.setStatusBanner('', false);

    if (recordingDuringNav && !simulateMode) {
      getSharedGpsRecorder().ingestExternalFix(rawFix).catch(() => {});
    }

    hud.updateMapVisuals(navRoute.coords, st);
    refreshTurnList();
    updateCamera(st);

    if (st.arrived) {
      if (!arrivalAnnounced) {
        arrivalAnnounced = true;
        voice.announceArrival();
        getOfflineRoutesStore().clearActiveNavSession().catch(() => {});
        if (simulateMode && simTimer) {
          clearInterval(simTimer);
          simTimer = null;
        }
      }
      return;
    }

    voice.announceStep(st.nextStepIndex, st.nextStep, st.distToManeuverM);

    if (!simulateMode && st.offRoute) {
      offRouteStreak++;
      if (offRouteStreak >= REROUTE_OFF_STREAK) {
        tryAutoReroute(lon, lat);
      }
    } else {
      offRouteStreak = 0;
    }
  }

  function interpolateAtDistance(alongM) {
    const cum = navRoute.cumDist;
    const coords = navRoute.coords;
    const total = cum[cum.length - 1] || 0;
    const clamped = Math.max(0, Math.min(total, alongM));

    for (let i = 0; i < cum.length - 1; i++) {
      if (clamped <= cum[i + 1] || i === cum.length - 2) {
        const segLen = Math.max(0.01, cum[i + 1] - cum[i]);
        const t = Math.max(0, Math.min(1, (clamped - cum[i]) / segLen));
        getOfflineRoutesStore().loadActiveNavSession().then((sess) => {
    if (!sess || active || typeof document === 'undefined') return;
    const banner = document.getElementById('nav-resume-banner');
    if (!banner) return;
    const labelEl = banner.querySelector('#nav-resume-label');
    if (labelEl) labelEl.textContent = `Wznów nawigację: ${sess.label || 'Zapisana trasa'}`;
    banner.hidden = false;
    const btnResume = banner.querySelector('#btn-nav-resume-yes');
    const btnDismiss = banner.querySelector('#btn-nav-resume-no');
    if (btnResume) {
      btnResume.onclick = () => {
        banner.hidden = true;
        startNavigation({ simulate: sess.simulateMode, routeOverride: sess.route });
      };
    }
    if (btnDismiss) {
      btnDismiss.onclick = () => {
        banner.hidden = true;
        getOfflineRoutesStore().clearActiveNavSession().catch(() => {});
      };
    }
  }).catch(() => {});

  return {
          lon: coords[i][0] + t * (coords[i + 1][0] - coords[i][0]),
          lat: coords[i][1] + t * (coords[i + 1][1] - coords[i][1]),
          headingDeg: computeBearingDeg(coords[i][1], coords[i][0], coords[i + 1][1], coords[i + 1][0])
        };
      }
    }
    getOfflineRoutesStore().loadActiveNavSession().then((sess) => {
    if (!sess || active || typeof document === 'undefined') return;
    const banner = document.getElementById('nav-resume-banner');
    if (!banner) return;
    const labelEl = banner.querySelector('#nav-resume-label');
    if (labelEl) labelEl.textContent = `Wznów nawigację: ${sess.label || 'Zapisana trasa'}`;
    banner.hidden = false;
    const btnResume = banner.querySelector('#btn-nav-resume-yes');
    const btnDismiss = banner.querySelector('#btn-nav-resume-no');
    if (btnResume) {
      btnResume.onclick = () => {
        banner.hidden = true;
        startNavigation({ simulate: sess.simulateMode, routeOverride: sess.route });
      };
    }
    if (btnDismiss) {
      btnDismiss.onclick = () => {
        banner.hidden = true;
        getOfflineRoutesStore().clearActiveNavSession().catch(() => {});
      };
    }
  }).catch(() => {});

  return { lat: coords[0][1], lon: coords[0][0], headingDeg: 0 };
  }

  function startSimulationLoop() {
    simAlongM = 0;
    const baseSpeedMs = 16.5;
    const stepTick = () => {
      if (!active || !navRoute) return;
      const total = navRoute.cumDist[navRoute.cumDist.length - 1] || 0;
      const speedMs = baseSpeedMs * simSpeedMult;
      const pt = interpolateAtDistance(simAlongM);
      handlePositionFix({
        lat: pt.lat,
        lon: pt.lon,
        speedMs,
        headingDeg: pt.headingDeg,
        accuracyM: 5,
        timestampMs: Date.now()
      });
      if (simAlongM >= total) {
        clearInterval(simTimer);
        simTimer = null;
        return;
      }
      simAlongM = Math.min(total, simAlongM + speedMs * (SIM_TICK_MS / 1000));
    };
    stepTick();
    simTimer = setInterval(stepTick, SIM_TICK_MS);
  }

  async function startGpsWatch() {
    const startPt = navRoute.coords[0];
    const startHeading = computeBearingDeg(startPt[1], startPt[0], navRoute.coords[1][1], navRoute.coords[1][0]);
    handlePositionFix({ lat: startPt[1], lon: startPt[0], speedMs: 0, headingDeg: startHeading, accuracyM: 10 });
    hud.setStatusBanner('Oczekiwanie na sygnał GPS...', true);

    const onError = (err) => {
      const denied = err && err.code === 1;
      hud.setStatusBanner(denied ? 'Brak uprawnień GPS. Możesz włączyć symulację.' : 'Brak sygnału GPS.', true);
    };

    if (isNativePlatform()) {
      try {
        await Geolocation.requestPermissions();
        gpsWatchId = await Geolocation.watchPosition(
          { enableHighAccuracy: true, timeout: 10000, maximumAge: 1500 },
          (pos, err) => {
            if (err) onError(err);
            else if (pos) handlePositionFix(pos);
          }
        );
      } catch (err) {
        onError(err);
      }
      return;
    }

    if (typeof navigator === 'undefined' || !navigator.geolocation) {
      onError({ code: 2 });
      return;
    }

    gpsWatchId = navigator.geolocation.watchPosition(
      (pos) => handlePositionFix(pos),
      (err) => onError(err),
      { enableHighAccuracy: true, timeout: 10000, maximumAge: 1500 }
    );
  }

  async function stopWatches() {
    if (simTimer) {
      clearInterval(simTimer);
      simTimer = null;
    }
    if (gpsWatchId !== null) {
      const id = gpsWatchId;
      gpsWatchId = null;
      if (isNativePlatform()) {
        await Geolocation.clearWatch({ id: String(id) }).catch(() => {});
      } else if (typeof navigator !== 'undefined' && navigator.geolocation) {
        navigator.geolocation.clearWatch(id);
      }
    }
  }

  async function startNavigation({ simulate = false, routeOverride = null } = {}) {
    const raw = routeOverride || routeManager?.getActiveRouteForNavigation?.();
    const hydrated = hydrateNavRoute(raw);
    if (!hydrated) {
      showToast('Najpierw wyznacz trasę w planerze.');
      return false;
    }

    getOfflineRoutesStore().saveActiveNavSession({
      route: { ...raw, points: hydrated.points || raw.points || [] },
      simulateMode: Boolean(simulate),
      cameraMode
    }).catch(() => {});
    const resumeBanner = document.getElementById('nav-resume-banner');
    if (resumeBanner) resumeBanner.hidden = true;

    await stopWatches();
    active = true;
    simulateMode = Boolean(simulate);
    simSpeedMult = 1;
    navRoute = hydrated;
    prevState = null;
    lastValidFix = null;
    followCamera = true;
    offRouteStreak = 0;
    rerouteInFlight = false;
    arrivalAnnounced = false;
    turnListOpen = false;
    recordingDuringNav = false;

    if (!savedCamera && map) {
      savedCamera = { pitch: map.getPitch?.() ?? 0, bearing: map.getBearing?.() ?? 0 };
    }

    mobileNav?.closeAllDrawers?.();
    drawers?.collapseMenu?.();
    drawers?.collapseRightMenu?.();

    hud.open(simulateMode);
    hud.setTurnListOpen(false);
    hud.syncVoice(voice.isMuted());
    hud.syncViewMode(cameraMode);
    hud.syncTheme(themePref, resolveNavTheme(themePref));
    hud.syncRecord(false, !simulateMode);
    hud.syncRecenter(followCamera);
    voice.resetAnnouncements();
    wakeLock.acquire();

    if (simulateMode) startSimulationLoop();
    else await startGpsWatch();

    return true;
  }

  async function stopNavigation() {
    if (!active) return;
    active = false;
    turnListOpen = false;
    if (recordingDuringNav) {
      recordingDuringNav = false;
      await getSharedGpsRecorder().stopExternal().catch(() => {});
      events.emit(EVENTS.TRACKS_UPDATED);
    }
    await stopWatches();
    voice.stopSpeaking();
    await wakeLock.release();
    hud.close();
    getOfflineRoutesStore().clearActiveNavSession().catch(() => {});

    if (map) {
      map.easeTo({
        pitch: savedCamera?.pitch ?? 0,
        bearing: savedCamera?.bearing ?? 0,
        padding: { top: 0, bottom: 0, left: 0, right: 0 },
        duration: 400
      });
    }
    savedCamera = null;
    navRoute = null;
    prevState = null;
    events.emit(EVENTS.NAV_STOP);
  }

  map?.on('dragstart', (e) => {
    if (!active || !e?.originalEvent || !followCamera) return;
    followCamera = false;
    hud.syncRecenter(followCamera);
  });

  events.on(EVENTS.NAV_START, (opts) => {
    startNavigation(opts || {});
  });

  onNetworkStatusChange((online) => {
    isOnline = Boolean(online);
    if (!active) return;
    if (!isOnline) {
      hud.setStatusBanner('Tryb offline — prowadzenie po załadowanej trasie aktywne.', false);
    } else if (!rerouteInFlight) {
      hud.setStatusBanner('', false);
    }
  });

  if (typeof document !== 'undefined') {
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape' && active && turnListOpen) {
        e.preventDefault();
        setTurnListOpen(false);
      }
    });
  }

  getOfflineRoutesStore().loadActiveNavSession().then((sess) => {
    if (!sess || active || typeof document === 'undefined') return;
    const banner = document.getElementById('nav-resume-banner');
    if (!banner) return;
    const labelEl = banner.querySelector('#nav-resume-label');
    if (labelEl) labelEl.textContent = `Wznów nawigację: ${sess.label || 'Zapisana trasa'}`;
    banner.hidden = false;
    const btnResume = banner.querySelector('#btn-nav-resume-yes');
    const btnDismiss = banner.querySelector('#btn-nav-resume-no');
    if (btnResume) {
      btnResume.onclick = () => {
        banner.hidden = true;
        startNavigation({ simulate: sess.simulateMode, routeOverride: sess.route });
      };
    }
    if (btnDismiss) {
      btnDismiss.onclick = () => {
        banner.hidden = true;
        getOfflineRoutesStore().clearActiveNavSession().catch(() => {});
      };
    }
  }).catch(() => {});

  return {
    startNavigation,
    stopNavigation,
    isActive: () => active,
    isTurnListOpen: () => active && turnListOpen,
    closeTurnList: () => setTurnListOpen(false)
  };
}
