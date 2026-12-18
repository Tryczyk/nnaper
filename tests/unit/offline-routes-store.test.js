import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import {
  createOfflineRoutesStore,
  resetOfflineRoutesStoreForTests
} from '../../web/src/mobile/offline-routes-store.js';

describe('mobile/offline-routes-store', () => {
  beforeEach(() => {
    resetOfflineRoutesStoreForTests();
  });

  afterEach(() => {
    resetOfflineRoutesStoreForTests();
  });

  it('stores offline routes up to maxRoutes limit and keeps newest entries', async () => {
    const store = createOfflineRoutesStore({ maxRoutes: 3 });

    for (let i = 1; i <= 4; i++) {
      await store.saveRoute({
        id: `rt-${i}`,
        label: `Trasa ${i}`,
        coordinates: [[18.6, 54.35], [18.7, 54.45]],
        distance_m: 1000 * i,
        duration_s: 120 * i,
        saved_at: 1000 + i
      });
    }

    const list = await store.listRoutes();
    expect(list).toHaveLength(3);
    expect(list.map((r) => r.id)).toEqual(['rt-4', 'rt-3', 'rt-2']);
    expect(await store.getRoute('rt-1')).toBeNull();

    await store.deleteRoute('rt-3');
    expect((await store.listRoutes()).map((r) => r.id)).toEqual(['rt-4', 'rt-2']);
  });

  it('saves, loads and clears active navigation session with TTL check', async () => {
    const store = createOfflineRoutesStore();
    await store.saveActiveNavSession({
      route: {
        coordinates: [[18.6, 54.35], [18.65, 54.4]],
        steps: [{ instruction: 'Prosto', coord_index: 0 }],
        points: [{ name: 'Gdańsk' }, { name: 'Sopot' }],
        distanceM: 5000,
        durationS: 400
      },
      simulateMode: false,
      cameraMode: '3d',
      savedAt: Date.now()
    });

    const loaded = await store.loadActiveNavSession();
    expect(loaded).not.toBeNull();
    expect(loaded.label).toBe('Gdańsk -> Sopot');
    expect(loaded.route.steps).toHaveLength(1);

    await store.saveActiveNavSession({
      route: { coordinates: [[18.6, 54.35], [18.65, 54.4]] },
      savedAt: Date.now() - 24 * 3600 * 1000
    });
    expect(await store.loadActiveNavSession({ maxAgeMs: 12 * 3600 * 1000 })).toBeNull();

    await store.saveActiveNavSession({ route: { coordinates: [[18.6, 54.35], [18.65, 54.4]] } });
    await store.clearActiveNavSession();
    expect(await store.loadActiveNavSession()).toBeNull();
  });
});
