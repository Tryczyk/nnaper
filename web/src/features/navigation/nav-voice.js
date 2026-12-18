import { readString, writeString } from '../../core/storage.js';

const NAV_MUTED_STORAGE_KEY = 'nnaper_nav_muted';

function lowerFirst(str) {
  if (!str) return '';
  return str.charAt(0).toLowerCase() + str.slice(1);
}

export function createNavVoiceController() {
  let muted = readString(NAV_MUTED_STORAGE_KEY, '0') === '1';
  const announcedStages = new Map();

  function isSupported() {
    return typeof window !== 'undefined' && 'speechSynthesis' in window && typeof window.SpeechSynthesisUtterance === 'function';
  }

  function stopSpeaking() {
    if (!isSupported()) return;
    try {
      window.speechSynthesis.cancel();
    } catch {}
  }

  function speak(text) {
    if (muted || !text || !isSupported()) return;
    try {
      window.speechSynthesis.cancel();
      const utt = new window.SpeechSynthesisUtterance(text);
      utt.lang = 'pl-PL';
      utt.rate = 1.05;
      window.speechSynthesis.speak(utt);
    } catch {}
  }

  function markAndCheckStage(stepIndex, stage) {
    let set = announcedStages.get(stepIndex);
    if (!set) {
      set = new Set();
      announcedStages.set(stepIndex, set);
    }
    if (set.has(stage)) return false;
    set.add(stage);
    return true;
  }

  function announceStep(stepIndex, step, distToManeuverM) {
    if (muted || !step || !step.instruction) return;
    const d = Number(distToManeuverM);
    if (!Number.isFinite(d)) return;

    const phrased = lowerFirst(step.instruction);
    if (step.maneuver === 'arrive') {
      if (d <= 150 && d > 35 && markAndCheckStage(stepIndex, 'mid')) {
        speak(`Za 100 metrów cel podróży`);
      }
      return;
    }

    if (d <= 40) {
      if (markAndCheckStage(stepIndex, 'now')) {
        speak(step.instruction);
      }
    } else if (d <= 180) {
      if (markAndCheckStage(stepIndex, 'mid')) {
        const rounded = Math.max(50, Math.round(d / 50) * 50);
        speak(`Za ${rounded} metrów ${phrased}`);
      }
    } else if (d <= 550 && (Number(step.distance_m) || 0) >= 600) {
      if (markAndCheckStage(stepIndex, 'far')) {
        speak(`Za 500 metrów ${phrased}`);
      }
    }
  }

  function announceReroute() {
    announcedStages.clear();
    speak('Przeliczanie trasy');
  }

  function announceArrival() {
    speak('Dojechałeś do celu');
  }

  function resetAnnouncements() {
    announcedStages.clear();
  }

  function setMuted(next) {
    muted = Boolean(next);
    writeString(NAV_MUTED_STORAGE_KEY, muted ? '1' : '0');
    if (muted) stopSpeaking();
    return muted;
  }

  function toggleMute() {
    return setMuted(!muted);
  }

  return {
    speak,
    announceStep,
    announceReroute,
    announceArrival,
    resetAnnouncements,
    stopSpeaking,
    isMuted: () => muted,
    setMuted,
    toggleMute
  };
}

export function createWakeLockController() {
  let sentinel = null;
  let wantActive = false;

  async function requestLock() {
    if (!wantActive || typeof navigator === 'undefined' || !navigator.wakeLock?.request) return;
    try {
      sentinel = await navigator.wakeLock.request('screen');
      sentinel.addEventListener?.('release', () => {
        sentinel = null;
      });
    } catch {}
  }

  function onVisibilityChange() {
    if (typeof document !== 'undefined' && document.visibilityState === 'visible' && wantActive && !sentinel) {
      requestLock();
    }
  }

  return {
    async acquire() {
      wantActive = true;
      if (typeof document !== 'undefined') {
        document.addEventListener('visibilitychange', onVisibilityChange);
      }
      await requestLock();
    },
    async release() {
      wantActive = false;
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', onVisibilityChange);
      }
      if (sentinel) {
        try {
          await sentinel.release();
        } catch {}
        sentinel = null;
      }
    }
  };
}
