import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('../../web/src/features/auth/session.js', () => ({
  getActiveProfileId: () => 'prof-1',
  isAuthenticated: () => true
}));

import { events, EVENTS } from '../../web/src/core/events.js';
import {
  extractTripDayUTC,
  formatTripDuration,
  initTripsJournal
} from '../../web/src/features/playback/trips-journal.js';

describe('playback/trips-journal', () => {
  beforeEach(() => {
    document.body.innerHTML = '';
  });

  afterEach(() => {
    vi.restoreAllMocks();
    document.body.innerHTML = '';
  });

  it('formats durations and extracts UTC day from timestamps', () => {
    expect(formatTripDuration(45)).toBe('1 min');
    expect(formatTripDuration(3900)).toBe('1 h 5 min');
    expect(extractTripDayUTC('2026-06-15T23:50:00Z')).toBe('2026-06-15');
  });

  it('renders fetched trips and wires zoom, replay and delete actions', async () => {
    const sampleTrip = {
      trip_id: 'prof-1_1',
      profile_id: 'prof-1',
      profile_name: 'Samochodowy',
      start_time: '2026-06-15T10:00:00Z',
      end_time: '2026-06-15T10:30:00Z',
      duration_s: 1800,
      distance_km: 18.4,
      avg_speed_kmh: 36.8,
      max_speed_kmh: 72.0,
      epochs_count: 120,
      bbox: [18.6, 54.3, 18.7, 54.4]
    };
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation((_url, init) => {
      if (init?.method === 'DELETE') {
        return Promise.resolve(new Response(JSON.stringify({ success: true, deleted_count: 120 }), { status: 200 }));
      }
      return Promise.resolve(new Response(JSON.stringify({ trips: [sampleTrip], total: 1 }), { status: 200 }));
    });

    const map = { fitBounds: vi.fn() };
    const replayListener = vi.fn();
    events.on(EVENTS.PLAYBACK_OPEN, replayListener);

    const ctrl = initTripsJournal(map);
    ctrl.open();
    await new Promise((r) => setTimeout(r, 10));

    const listEl = document.getElementById('trips-journal-list');
    expect(listEl.textContent).toContain('18.40 km');
    expect(listEl.textContent).toContain('Samochodowy');

    listEl.querySelector('.btn-trip-zoom').click();
    expect(map.fitBounds).toHaveBeenCalledWith([[18.6, 54.3], [18.7, 54.4]], expect.any(Object));

    listEl.querySelector('.btn-trip-replay').click();
    expect(replayListener).toHaveBeenCalledWith({
      day: '2026-06-15',
      startTime: '2026-06-15T10:00:00Z',
      endTime: '2026-06-15T10:30:00Z'
    });

    listEl.querySelector('.btn-trip-delete').click();
    await new Promise((r) => setTimeout(r, 10));
    expect(fetchSpy).toHaveBeenCalledWith('/api/trips', expect.objectContaining({ method: 'DELETE' }));

    events.off(EVENTS.PLAYBACK_OPEN, replayListener);
  });
});
