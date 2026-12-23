import { events, EVENTS } from '../core/events.js';
import { getActiveProfileId, getCurrentUser, isAuthenticated } from '../features/auth/session.js';
import { createGpsRecorder } from './gps-recorder.js';

let singletonRecorder = null;

const stateListeners = new Set();

export function subscribeGpsRecorderState(listener) {
  if (typeof listener !== 'function') return () => {};
  stateListeners.add(listener);
  try {
    listener(getSharedGpsRecorder().getState());
  } catch {
    // Ignore listener bootstrap error
  }
  return () => {
    stateListeners.delete(listener);
  };
}

export function getSharedGpsRecorder() {
  if (!singletonRecorder) {
    singletonRecorder = createGpsRecorder({
      getOwnerId: () => getCurrentUser()?.user_id || '',
      onStateChange: (state) => {
        renderActiveContainer();
        stateListeners.forEach((fn) => {
          try {
            fn(state);
          } catch {
            // Ignore listener error
          }
        });
      }
    });
  }
  return singletonRecorder;
}

let mountedEl = null;

function renderActiveContainer() {
  if (!mountedEl || !mountedEl.isConnected) return;
  const rec = getSharedGpsRecorder();
  const st = rec.getState();

  const badge = mountedEl.querySelector('#recorder-status-badge');
  const distEl = mountedEl.querySelector('#recorder-distance-val');
  const bufEl = mountedEl.querySelector('#recorder-buffer-val');
  const feedbackEl = mountedEl.querySelector('#recorder-feedback');
  const btnStart = mountedEl.querySelector('#btn-recorder-start');
  const btnPause = mountedEl.querySelector('#btn-recorder-pause');
  const btnStop = mountedEl.querySelector('#btn-recorder-stop');
  const btnSync = mountedEl.querySelector('#btn-recorder-sync');
  const failedBox = mountedEl.querySelector('#recorder-failed-box');
  const failedEl = mountedEl.querySelector('#recorder-failed-val');

  const statusLabels = {
    idle: 'Gotowy',
    recording: 'Nagrywanie',
    paused: 'Pauza'
  };

  if (badge) {
    badge.textContent = statusLabels[st.status] || 'Gotowy';
    badge.className = `recorder-status-badge is-${st.status}`;
  }
  if (distEl) {
    distEl.textContent = `${(st.distanceM / 1000).toFixed(2)} km (${st.recordedCount} pkt)`;
  }
  if (bufEl) {
    bufEl.textContent = `${st.pendingCount} pkt`;
  }
  if (feedbackEl) {
    feedbackEl.textContent = st.error || (st.lastSyncAt ? `Ostatnia synch.: ${new Date(st.lastSyncAt).toLocaleTimeString('pl-PL')}` : '');
    feedbackEl.classList.toggle('is-error', Boolean(st.error));
  }
  if (btnStart) {
    btnStart.disabled = st.status === 'recording';
    btnStart.textContent = st.status === 'paused' ? 'Wznów' : 'Nagrywaj';
  }
  if (btnPause) btnPause.disabled = st.status !== 'recording';
  if (btnStop) btnStop.disabled = st.status === 'idle';
  if (btnSync) btnSync.disabled = st.pendingCount === 0;
  if (failedBox) failedBox.hidden = !st.failedCount;
  if (failedEl) failedEl.textContent = `${st.failedCount || 0} pkt`;
}

export function mountGpsRecorderCard(parentEl) {
  if (!parentEl) return null;
  const card = document.createElement('div');
  card.id = 'mobile-gps-recorder-card';
  card.className = 'recorder-card-box';
  card.innerHTML = `
    <div class="recorder-card-header">
      <span class="auth-stats-title">Rejestrator trasy (GPS Offline)</span>
      <span id="recorder-status-badge" class="recorder-status-badge is-idle">Gotowy</span>
    </div>
    <div class="auth-stat-row"><span>Bieżący zapis:</span><strong id="recorder-distance-val">0.00 km (0 pkt)</strong></div>
    <div class="auth-stat-row"><span>Bufor offline:</span><strong id="recorder-buffer-val">0 pkt</strong></div>
    <div class="recorder-actions-grid">
      <button type="button" id="btn-recorder-start" class="recorder-btn recorder-btn-primary">Nagrywaj</button>
      <button type="button" id="btn-recorder-pause" class="recorder-btn" disabled>Pauza</button>
      <button type="button" id="btn-recorder-stop" class="recorder-btn recorder-btn-danger" disabled>Stop</button>
      <button type="button" id="btn-recorder-sync" class="recorder-btn" disabled>Synchronizuj</button>
    </div>
    <div id="recorder-failed-box" hidden>
      <div class="auth-stat-row"><span>Odrzucone przez serwer:</span><strong id="recorder-failed-val">0 pkt</strong></div>
      <div class="recorder-actions-grid">
        <button type="button" id="btn-recorder-retry-failed" class="recorder-btn">Wyślij do aktywnego profilu</button>
        <button type="button" id="btn-recorder-discard-failed" class="recorder-btn recorder-btn-danger">Usuń odrzucone</button>
      </div>
    </div>
    <div id="recorder-feedback" class="recorder-feedback"></div>
  `;

  parentEl.appendChild(card);
  mountedEl = card;
  const rec = getSharedGpsRecorder();

  card.querySelector('#btn-recorder-start')?.addEventListener('click', async () => {
    const feedbackEl = card.querySelector('#recorder-feedback');
    if (!isAuthenticated()) {
      if (feedbackEl) feedbackEl.textContent = 'Wymagane logowanie.';
      return;
    }
    const profileId = getActiveProfileId();
    if (!profileId) {
      if (feedbackEl) {
        feedbackEl.textContent = 'Wybierz konkretny profil (nie "Wszystkie profile").';
        feedbackEl.classList.add('is-error');
      }
      return;
    }
    try {
      await rec.start(profileId);
    } catch (err) {
      if (feedbackEl) {
        feedbackEl.textContent = err.message || 'Nie udało się uruchomić GPS.';
        feedbackEl.classList.add('is-error');
      }
    }
  });

  card.querySelector('#btn-recorder-pause')?.addEventListener('click', () => {
    rec.pause().catch(() => {});
  });

  card.querySelector('#btn-recorder-stop')?.addEventListener('click', async () => {
    await rec.stop();
    events.emit(EVENTS.TRACKS_UPDATED);
  });

  card.querySelector('#btn-recorder-sync')?.addEventListener('click', async () => {
    const res = await rec.syncNow();
    if (res?.sentPoints > 0) {
      events.emit(EVENTS.TRACKS_UPDATED);
    }
  });

  card.querySelector('#btn-recorder-retry-failed')?.addEventListener('click', async () => {
    const profileId = getActiveProfileId();
    if (!profileId) {
      const feedbackEl = card.querySelector('#recorder-feedback');
      if (feedbackEl) {
        feedbackEl.textContent = 'Wybierz konkretny profil (nie "Wszystkie profile").';
        feedbackEl.classList.add('is-error');
      }
      return;
    }
    const res = await rec.retryFailed(profileId);
    if (res?.sentPoints > 0) events.emit(EVENTS.TRACKS_UPDATED);
  });

  card.querySelector('#btn-recorder-discard-failed')?.addEventListener('click', () => {
    if (!window.confirm('Usunąć z telefonu punkty GPS odrzucone przez serwer? Tej operacji nie można cofnąć.')) return;
    rec.discardFailed().catch(() => {});
  });

  rec.refreshPendingCount().then(() => renderActiveContainer()).catch(() => renderActiveContainer());
  return card;
}
