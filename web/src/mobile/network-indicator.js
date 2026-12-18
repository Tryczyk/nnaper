import { getNetworkOnline, onNetworkStatusChange } from './native-bridge.js';
import { getSharedGpsRecorder, subscribeGpsRecorderState } from './recorder-ui.js';

export function initNetworkIndicator({ el } = {}) {
  let pill = el || (typeof document !== 'undefined' ? document.getElementById('network-status-pill') : null);
  if (!pill && typeof document !== 'undefined' && document.body) {
    pill = document.createElement('button');
    pill.type = 'button';
    pill.id = 'network-status-pill';
    pill.className = 'network-status-pill';
    pill.hidden = true;
    pill.setAttribute('aria-live', 'polite');
    document.body.appendChild(pill);
  }

  let online = typeof navigator !== 'undefined' ? navigator.onLine !== false : true;
  let pendingCount = 0;
  let recoveryVisible = false;
  let recoveryTimer = null;
  let syncing = false;

  function clearRecoveryTimer() {
    if (recoveryTimer) {
      clearTimeout(recoveryTimer);
      recoveryTimer = null;
    }
  }

  function render() {
    if (!pill) return;
    pill.dataset.online = online ? 'true' : 'false';
    pill.dataset.pending = String(pendingCount);
    pill.classList.remove('is-offline', 'is-pending', 'is-online', 'is-recovery');

    if (!online) {
      pill.hidden = false;
      pill.classList.add('is-offline');
      pill.textContent = pendingCount > 0 ? `Offline · ${pendingCount} pkt GPS` : 'Offline';
      return;
    }

    if (pendingCount > 0) {
      pill.hidden = false;
      pill.classList.add('is-pending');
      pill.textContent = syncing
        ? `Synchronizacja ${pendingCount} pkt...`
        : `Online · ${pendingCount} pkt do synch.`;
      return;
    }

    if (recoveryVisible) {
      pill.hidden = false;
      pill.classList.add('is-online', 'is-recovery');
      pill.textContent = 'Online — połączenie przywrócone';
      return;
    }

    pill.classList.add('is-online');
    pill.textContent = 'Online';
    pill.hidden = true;
  }

  function handleNetworkUpdate(nextOnline, { initial = false } = {}) {
    const normalized = Boolean(nextOnline);
    const recovered = !initial && !online && normalized;
    online = normalized;
    if (!online) {
      recoveryVisible = false;
      clearRecoveryTimer();
    } else if (recovered) {
      if (pendingCount > 0) {
        getSharedGpsRecorder().syncNow().catch(() => {});
      } else {
        recoveryVisible = true;
        clearRecoveryTimer();
        recoveryTimer = setTimeout(() => {
          recoveryVisible = false;
          render();
        }, 3000);
      }
    }
    render();
  }

  const unsubRecorder = subscribeGpsRecorderState((st) => {
    pendingCount = Number(st?.pendingCount || 0);
    render();
  });

  const unsubNetwork = onNetworkStatusChange((nextOnline) => {
    handleNetworkUpdate(nextOnline);
  });

  const onClick = async () => {
    if (!online || pendingCount <= 0 || syncing) return;
    syncing = true;
    render();
    try {
      await getSharedGpsRecorder().syncNow();
    } catch {
      // Recorder updates its own state
    } finally {
      syncing = false;
      render();
    }
  };

  pill?.addEventListener('click', onClick);

  Promise.resolve(getNetworkOnline())
    .then((initialOnline) => handleNetworkUpdate(initialOnline, { initial: true }))
    .catch(() => render());

  Promise.resolve(getSharedGpsRecorder().refreshPendingCount?.()).catch(() => {});
  render();

  return {
    refresh: render,
    getState: () => ({ online, pendingCount, syncing }),
    destroy: () => {
      clearRecoveryTimer();
      unsubRecorder();
      unsubNetwork();
      pill?.removeEventListener('click', onClick);
    }
  };
}
