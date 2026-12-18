import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const mockSyncNow = vi.fn().mockResolvedValue({ sentPoints: 2 });
const mockRefreshPendingCount = vi.fn().mockResolvedValue(0);
let recorderListener = null;
let mockRecorderState = { status: 'idle', distanceM: 0, recordedCount: 0, pendingCount: 0, error: '' };
let onlineGetter = true;
let networkListener = null;

vi.mock('../../web/src/mobile/native-bridge.js', () => ({
  getNetworkOnline: vi.fn(async () => onlineGetter),
  onNetworkStatusChange: vi.fn((cb) => {
    networkListener = cb;
    return () => {
      networkListener = null;
    };
  })
}));

vi.mock('../../web/src/mobile/recorder-ui.js', () => ({
  getSharedGpsRecorder: () => ({
    getState: () => mockRecorderState,
    syncNow: mockSyncNow,
    refreshPendingCount: mockRefreshPendingCount
  }),
  subscribeGpsRecorderState: (cb) => {
    recorderListener = cb;
    cb(mockRecorderState);
    return () => {
      recorderListener = null;
    };
  }
}));

import { initNetworkIndicator } from '../../web/src/mobile/network-indicator.js';

describe('mobile/network-indicator', () => {
  beforeEach(() => {
    document.body.innerHTML = '<button type="button" id="network-status-pill" hidden></button>';
    onlineGetter = true;
    mockRecorderState = { status: 'idle', distanceM: 0, recordedCount: 0, pendingCount: 0, error: '' };
    mockSyncNow.mockClear();
  });

  afterEach(() => {
    vi.useRealTimers();
    document.body.innerHTML = '';
  });

  it('shows offline pill and pending GPS queue count, then triggers sync when online and clicked', async () => {
    const ctrl = initNetworkIndicator();
    const pill = document.getElementById('network-status-pill');

    expect(pill.hidden).toBe(true);

    mockRecorderState = { ...mockRecorderState, pendingCount: 3 };
    recorderListener?.(mockRecorderState);
    networkListener?.(false);

    expect(pill.hidden).toBe(false);
    expect(pill.classList.contains('is-offline')).toBe(true);
    expect(pill.textContent).toBe('Offline · 3 pkt GPS');

    networkListener?.(true);
    expect(pill.classList.contains('is-pending')).toBe(true);
    expect(pill.textContent).toBe('Online · 3 pkt do synch.');

    await pill.click();
    expect(mockSyncNow).toHaveBeenCalled();

    ctrl.destroy();
  });

  it('shows temporary recovery banner and auto-hides when no points remain queued', () => {
    vi.useFakeTimers();
    const ctrl = initNetworkIndicator();
    const pill = document.getElementById('network-status-pill');

    networkListener?.(false);
    expect(pill.hidden).toBe(false);
    expect(pill.textContent).toBe('Offline');

    networkListener?.(true);
    expect(pill.hidden).toBe(false);
    expect(pill.classList.contains('is-recovery')).toBe(true);
    expect(pill.textContent).toContain('Online');

    vi.advanceTimersByTime(3100);
    expect(pill.hidden).toBe(true);

    ctrl.destroy();
  });
});
