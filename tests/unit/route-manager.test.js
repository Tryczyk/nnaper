import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createFakeMap, mockApi, mountAppDom } from './helpers/app-dom.js';

vi.mock('maplibre-gl', async () => (await import('./helpers/app-dom.js')).maplibreMock());

import { events, EVENTS } from '../../web/src/core/events.js';
import { initRouteManager } from '../../web/src/features/routing/route-manager.js';

const $ = (id) => document.getElementById(id);
const A = { lon: 18.6, lat: 54.35, name: 'A', display_name: 'A' };
const URL_AB = 'https://www.google.com/maps/dir/54.35,18.6/54.37,18.65';
const COORDS = [[18.6, 54.35], [18.62, 54.36], [18.65, 54.37]];
const PLAN = {
  status: 'ok', distance_m: 4200, duration_s: 420, coordinates: COORDS, steps: [{ instruction: 'Skręć' }],
  legs: [{ distance_m: 4200, duration_s: 420, coordinates: COORDS }], obstacles: { crossings: 2 }
};

describe('routing/route-manager', () => {
  let calls;
  let plan;
  let map;
  let manager;

  beforeEach(() => {
    vi.useFakeTimers();
    localStorage.clear();
    mountAppDom();
    plan = async () => PLAN;
    calls = mockApi({
      '/api/route/plan': (call) => plan(call),
      '/api/route/briefing': { cameras: [{ lat: 54.36, lon: 18.62 }], speed_cameras_count: 1 },
      '/api/live/fuel-prices': { current: { pb95: 5.93, pb98: 6.57, diesel: 6.97 } }
    });
    map = createFakeMap();
    manager = initRouteManager(map);
  });

  afterEach(() => {
    manager.closeInlineRoutePlanner();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  const settle = () => vi.advanceTimersByTimeAsync(1000);
  const planCalls = () => calls.filter((c) => c.path === '/api/route/plan');

  it('calculates a route loaded from a Google Maps link and hands it to navigation', async () => {
    expect(manager.loadRouteFromGoogleMapsUrl(URL_AB)).toBe(true);
    expect(manager.getActiveRouteForNavigation()).toBeNull();
    expect($('btn-route-start-nav').disabled).toBe(true);
    await settle();
    expect(planCalls()).toHaveLength(1);
    expect(planCalls()[0].body.points).toEqual([[18.6, 54.35], [18.65, 54.37]]);
    expect(manager.getActiveRouteForNavigation()).toMatchObject({ coordinates: COORDS, distanceM: 4200, durationS: 420, isAuto: false });
    expect(manager.getActiveRouteForNavigation().cameras).toHaveLength(1);
    expect($('btn-route-start-nav').disabled).toBe(false);
    expect($('route-planner-stats').textContent).toContain('4.2 km');
  });

  it('rejects a link without a route', () => {
    expect(manager.loadRouteFromGoogleMapsUrl('https://example.com')).toBe(false);
    expect($('route-import-feedback').classList.contains('error')).toBe(true);
  });

  it('merges quick changes into one request', async () => {
    manager.loadRouteFromGoogleMapsUrl(URL_AB);
    await vi.advanceTimersByTimeAsync(100);
    manager.loadRouteFromGoogleMapsUrl(URL_AB);
    await settle();
    expect(planCalls()).toHaveLength(1);
  });

  it('does not request a route with a single point', async () => {
    events.emit(EVENTS.ROUTE_DESTINATION_SELECTED, A);
    expect($('route-planner-panel').classList.contains('active')).toBe(true);
    await settle();
    expect(planCalls()).toHaveLength(0);
  });

  it('ignores a route that arrives after the planner was closed', async () => {
    let answer;
    plan = () => new Promise((resolve) => { answer = resolve; });
    manager.loadRouteFromGoogleMapsUrl(URL_AB);
    await settle();
    expect(planCalls()).toHaveLength(1);
    manager.closeInlineRoutePlanner();
    answer(PLAN);
    await settle();
    expect(manager.getActiveRouteForNavigation()).toBeNull();
    expect($('route-planner-stats').textContent).toBe('');
    expect(map.layers.size).toBe(0);
  });

  it('reroutes from the current position and keeps the destination', async () => {
    expect(await manager.recalculateFromCurrentPosition(18.61, 54.351)).toBeNull();
    manager.loadRouteFromGoogleMapsUrl(URL_AB);
    await settle();
    const updated = await manager.recalculateFromCurrentPosition(18.61, 54.351);
    expect(updated.coordinates).toEqual(COORDS);
    expect(planCalls()[1].body.points).toEqual([[18.61, 54.351], [18.65, 54.37]]);
  });

  it('opens a saved offline route without asking the server for a plan', async () => {
    const ok = manager.loadOfflineRouteDirect({ coordinates: COORDS, distance_m: 4200, duration_s: 420, start_label: 'Dom', end_label: 'Praca' });
    expect(ok).toBe(true);
    await settle();
    expect(planCalls()).toHaveLength(0);
    expect(manager.getActiveRouteForNavigation().distanceM).toBe(4200);
    expect(manager.loadOfflineRouteDirect({ coordinates: [] })).toBe(false);
  });

  describe('fuel calculator', () => {
    const show = async () => { manager.loadRouteFromGoogleMapsUrl(URL_AB); await settle(); };
    const pick = async (id, value, type) => { $(id).value = value; $(id).dispatchEvent(new Event(type)); await settle(); };
    const saved = () => JSON.parse(localStorage.getItem('nnaper_fuel_calc'));

    it('fills in the CPN price of the chosen fuel', async () => {
      await show();
      expect($('route-fuel-price').value).toBe('5.93');
      await pick('route-fuel-type', 'diesel', 'change');
      expect($('route-fuel-price').value).toBe('6.97');
      expect(saved()).toEqual({ burn: 7, price: 6.97, fuel: 'diesel' });
    });

    it('keeps an own price, also one saved before fuel types existed', async () => {
      localStorage.setItem('nnaper_fuel_calc', JSON.stringify({ burn: 5.5, price: 5.1 }));
      await show();
      expect([$('route-fuel-type').value, $('route-fuel-price').value]).toEqual(['own', '5.1']);
      await pick('route-fuel-type', 'pb98', 'change');
      await pick('route-fuel-price', '6.01', 'input');
      expect(saved()).toEqual({ burn: 5.5, price: 6.01, fuel: 'own' });
    });
  });
});
