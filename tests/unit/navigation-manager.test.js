import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createFakeMap, mountAppDom } from './helpers/app-dom.js';

const store = vi.hoisted(() => ({ session: null, load: 0, saved: [], cleared: 0 }));
vi.mock('maplibre-gl', async () => (await import('./helpers/app-dom.js')).maplibreMock());
vi.mock('../../web/src/mobile/offline-routes-store.js', () => ({
  getOfflineRoutesStore: () => ({
    loadActiveNavSession: async () => { store.load++; return store.session; },
    saveActiveNavSession: async (s) => { store.saved.push(s); },
    clearActiveNavSession: async () => { store.cleared++; }
  })
}));

import { events, EVENTS } from '../../web/src/core/events.js';
import { initNavigationManager } from '../../web/src/features/navigation/navigation-manager.js';

const $ = (id) => document.getElementById(id);
// 2 km prosto na północ
const COORDS = Array.from({ length: 21 }, (_, i) => [18.6, 54.35 + i * 0.0009]);
const ROUTE = { coordinates: COORDS, distanceM: 2000, durationS: 160, steps: [], points: [] };

describe('navigation/navigation-manager', () => {
  let map;
  let gps;
  let route;
  let routeManager;
  let nav;

  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-06-15T10:00:00Z'));
    localStorage.clear();
    mountAppDom();
    Object.assign(store, { session: null, load: 0, saved: [], cleared: 0 });
    gps = { watchPosition: vi.fn((ok, fail) => { gps.ok = ok; gps.fail = fail; return 7; }), clearWatch: vi.fn() };
    Object.defineProperty(navigator, 'geolocation', { value: gps, configurable: true });
    map = createFakeMap();
    route = ROUTE;
    routeManager = { getActiveRouteForNavigation: () => route, recalculateFromCurrentPosition: vi.fn(async () => ROUTE) };
    nav = initNavigationManager(map, { routeManager });
  });

  afterEach(async () => {
    await nav.stopNavigation();
    vi.useRealTimers();
  });

  const fix = async (lat, lon, seconds = 5) => {
    vi.setSystemTime(Date.now() + seconds * 1000);
    gps.ok({ coords: { latitude: lat, longitude: lon, accuracy: 5, speed: 12, heading: 0 }, timestamp: Date.now() });
    await vi.advanceTimersByTimeAsync(0);
  };
  const cameraCenter = () => map.easeTo.mock.lastCall[0].center;

  it('needs a planned route', async () => {
    route = null;
    expect(await nav.startNavigation()).toBe(false);
    expect(nav.isActive()).toBe(false);
  });

  it('follows GPS fixes and restores the camera when stopped', async () => {
    const stopped = vi.fn();
    const off = events.on(EVENTS.NAV_STOP, stopped);
    await nav.startNavigation();
    expect(store.saved).toHaveLength(1);
    await fix(COORDS[3][1], 18.6, 30);
    expect(cameraCenter()[1]).toBeCloseTo(COORDS[3][1], 4);

    await nav.stopNavigation();
    expect(gps.clearWatch).toHaveBeenCalledWith(7);
    expect(map.easeTo.mock.lastCall[0]).toMatchObject({ pitch: 10, bearing: 20 });
    expect(stopped).toHaveBeenCalledTimes(1);
    off();
  });

  it('ignores inaccurate fixes and impossible jumps', async () => {
    await nav.startNavigation();
    await fix(COORDS[3][1], 18.6, 30);
    const before = map.easeTo.mock.calls.length;
    gps.ok({ coords: { latitude: COORDS[5][1], longitude: 18.6, accuracy: 900 }, timestamp: Date.now() + 5000 });
    await fix(55.5, 18.6, 1);
    await fix(0, 0, 1);
    expect(map.easeTo.mock.calls.length).toBe(before);
  });

  it('recalculates after leaving the route, at most once per cooldown', async () => {
    await nav.startNavigation();
    await fix(COORDS[3][1], 18.6, 30);
    await fix(COORDS[4][1], 18.605, 20);
    expect(routeManager.recalculateFromCurrentPosition).not.toHaveBeenCalled(); // pojedynczy odczyt to za mało
    await fix(COORDS[5][1], 18.605, 5);
    expect(routeManager.recalculateFromCurrentPosition).toHaveBeenCalledTimes(1);
    await fix(COORDS[6][1], 18.605, 1.5);
    await fix(COORDS[6][1], 18.6052, 1.5);
    await fix(COORDS[6][1], 18.6054, 1.5);
    expect(routeManager.recalculateFromCurrentPosition).toHaveBeenCalledTimes(1);
  });

  it('keeps speed cameras after leaving the route and takes the new report when it arrives', async () => {
    const cam = (i, name) => ({ name, lat: COORDS[i][1], lon: 18.6, km_from_start: i * 0.1 });
    const hudCamera = () => $('nav-camera-alert')?.textContent || '';
    route = { ...ROUTE, cameras: [cam(12, 'Stary'), { ...cam(12, 'Obok'), lon: 18.7 }] };
    const detour = { ...ROUTE, coordinates: COORDS.slice(5), distanceM: 1500, cameras: [] };
    routeManager.recalculateFromCurrentPosition = vi.fn(async () => detour);
    await nav.startNavigation();
    await fix(COORDS[3][1], 18.6, 30);
    await fix(COORDS[4][1], 18.605, 20);
    await fix(COORDS[5][1], 18.605, 5);
    await vi.advanceTimersByTimeAsync(0);
    const carried = store.saved.at(-1).route.cameras;
    expect(carried.map((c) => c.name)).toEqual(['Stary']);
    expect(carried[0].km_from_start).toBeCloseTo(0.7, 1);
    await fix(COORDS[8][1], 18.6, 30);
    expect(hudCamera()).toContain('Stary');

    events.emit(EVENTS.ROUTE_CAMERAS_LOADED, { coordinates: COORDS, cameras: [] }); // raport starej trasy
    expect(store.saved.at(-1).route.cameras).toHaveLength(1);
    events.emit(EVENTS.ROUTE_CAMERAS_LOADED, { coordinates: detour.coordinates, cameras: [{ ...cam(10, 'Nowy'), km_from_start: 0.5 }] });
    await fix(COORDS[9][1], 18.6, 8);
    expect(hudCamera()).toContain('Nowy');
  });

  it('offers simulation when GPS access is denied', async () => {
    await nav.startNavigation();
    gps.fail({ code: 1 });
    expect($('nav-status-text').textContent).toContain('Brak uprawnień GPS');
    $('nav-btn-fallback-sim').click();
    await vi.advanceTimersByTimeAsync(1000);
    expect(gps.clearWatch).toHaveBeenCalled();
    expect(cameraCenter()[1]).toBeGreaterThan(COORDS[0][1]);
  });

  it('simulation reaches the destination and stops ticking', async () => {
    await nav.startNavigation({ simulate: true });
    await vi.advanceTimersByTimeAsync(150000);
    expect(cameraCenter()[1]).toBeCloseTo(COORDS[20][1], 3);
    expect(store.cleared).toBeGreaterThan(0);
    expect(store.load).toBe(1); // zapisana sesja czytana tylko przy starcie aplikacji
    const calls = map.easeTo.mock.calls.length;
    await vi.advanceTimersByTimeAsync(5000);
    expect(map.easeTo.mock.calls.length).toBe(calls);
  });

  it('offers to resume an interrupted navigation', async () => {
    store.session = { label: 'Do pracy', simulateMode: true, route: ROUTE };
    nav = initNavigationManager(map, { routeManager });
    await vi.advanceTimersByTimeAsync(0);
    expect($('nav-resume-banner').hidden).toBe(false);
    expect($('nav-resume-label').textContent).toContain('Do pracy');
    $('btn-nav-resume-yes').click();
    await vi.advanceTimersByTimeAsync(0);
    expect(nav.isActive()).toBe(true);
    expect($('nav-resume-banner').hidden).toBe(true);
  });
});
