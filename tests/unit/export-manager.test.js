import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { mockApi, mountAppDom } from './helpers/app-dom.js';

const session = vi.hoisted(() => ({ authenticated: true }));
vi.mock('../../web/src/features/auth/session.js', () => ({
  getActiveProfileId: () => 'p1',
  isAuthenticated: () => session.authenticated
}));

import { events, EVENTS } from '../../web/src/core/events.js';
import { initExportManager } from '../../web/src/features/export/export-manager.js';

const $ = (id) => document.getElementById(id);
const POINTS = [0, 1, 2, 3].map((i) => ({ timestamp: `2026-06-15T10:00:0${i}Z`, lat: 54.35 + i * 0.0001, lon: 18.6, speed_kmh: 40 }));

describe('export/export-manager', () => {
  let calls;
  let downloads;
  let points;
  let activeDays;
  let manager;

  beforeEach(async () => {
    session.authenticated = true;
    mountAppDom();
    downloads = [];
    points = POINTS;
    activeDays = [];
    calls = mockApi({
      '/api/dates-tree': { 2025: { 12: ['31'] }, 2026: { '05': ['02'], '06': ['14', '15'] } },
      '/api/export-data': () => points
    });
    vi.stubGlobal('alert', vi.fn());
    URL.createObjectURL = (blob) => { downloads.push({ blob }); return 'blob:x'; };
    URL.revokeObjectURL = () => {};
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function click() { downloads[downloads.length - 1].name = this.download; });
    manager = initExportManager({ getActiveSelectedDays: () => activeDays });
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  const openWith = async (params) => {
    manager.open(params);
    await vi.waitFor(() => expect($('export-sel-day-year').value).not.toBe(''));
    await new Promise((r) => setTimeout(r, 0));
  };
  const run = async () => {
    $('btn-do-export').click();
    await vi.waitFor(() => expect($('btn-do-export').disabled).toBe(false));
  };
  const lastExport = () => calls.filter((c) => c.path === '/api/export-data').pop();

  it('does not open for a guest', () => {
    session.authenticated = false;
    manager.open();
    expect(window.alert).toHaveBeenCalled();
    expect(calls).toHaveLength(0);
  });

  it('preselects the given day, otherwise the newest one', async () => {
    await openWith({ day: '2026-05-02' });
    expect([$('export-sel-day-year').value, $('export-sel-day-month').value, $('export-sel-day-day').value]).toEqual(['2026', '05', '02']);
    $('export-sel-day-month').value = '06';
    $('export-sel-day-month').dispatchEvent(new Event('change'));
    expect($('export-sel-day-day').value).toBe('15');
  });

  it.each([
    [{ day: '2026-06-15' }, 'gpx', { scope: 'day', day: '2026-06-15' }, 'trasa_2026-06-15.gpx', '<gpx'],
    [{ year: '2026', month: '6', scope: 'month' }, 'csv', { scope: 'month', year: '2026', month: '06' }, 'trasa_2026-06.csv', '54.35'],
    [{ year: '2025', scope: 'year' }, 'geojson', { scope: 'year', year: '2025' }, 'trasa_2025.geojson', 'FeatureCollection'],
    [{ scope: 'all' }, 'kml', { scope: 'all' }, 'trasa_wszystko.kml', '<kml']
  ])('exports %o as %s', async (params, format, query, name, content) => {
    await openWith({ ...params, format });
    await run();
    expect(Object.fromEntries(lastExport().query)).toEqual({ ...query, profile_id: 'p1' });
    expect(downloads).toHaveLength(1);
    expect(downloads[0].name).toBe(name);
    const text = await new Promise((resolve) => {
      const reader = new FileReader();
      reader.onload = () => resolve(reader.result);
      reader.readAsText(downloads[0].blob);
    });
    expect(text).toContain(content);
  });

  it('exports days selected on the map and says when there are none', async () => {
    await openWith({ scope: 'active', format: 'gpx' });
    await run();
    expect($('export-status-text').textContent).toContain('Brak aktywnych dni');
    activeDays = ['2026-06-14', '2026-06-15'];
    await run();
    expect(lastExport().query.get('days')).toBe('2026-06-14,2026-06-15');
    expect(downloads[0].name).toBe('trasa_aktywne_2_dni.gpx');
  });

  it('reports missing or invalid points instead of saving an empty file', async () => {
    await openWith({ day: '2026-06-15', format: 'gpx' });
    points = [];
    await run();
    expect($('export-status-text').textContent).toContain('Brak punktów');
    points = [{ lat: 0, lon: 0 }, { lat: 'x', lon: 18 }, { lat: 95, lon: 18 }];
    await run();
    expect($('export-status-text').textContent).toContain('Brak prawidłowych');
    expect(downloads).toHaveLength(0);
  });

  it('says when a long period had to be thinned', async () => {
    await openWith({ scope: 'all', format: 'gpx' });
    const mocked = globalThis.fetch;
    vi.stubGlobal('fetch', vi.fn(async (...args) => {
      const res = await mocked(...args);
      res.headers.set('X-Export-Total', '1200000');
      res.headers.set('X-Export-Step', '3');
      return res;
    }));
    await run();
    expect(downloads).toHaveLength(1);
    expect($('export-status-text').textContent).toContain('co 3. punkt');
  });

  it('reports an interrupted download', async () => {
    await openWith({ day: '2026-06-15', format: 'gpx' });
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, status: 200, headers: new Headers(), text: async () => { throw new TypeError('network error'); } })));
    await run();
    expect($('export-status-text').textContent).toContain('Serwer przerwał');
    expect(downloads).toHaveLength(0);
  });

  it('reloads the list of days after new tracks arrive', async () => {
    await openWith({});
    await openWith({});
    const count = () => calls.filter((c) => c.path === '/api/dates-tree').length;
    expect(count()).toBe(1);
    events.emit(EVENTS.TRACKS_UPDATED);
    await openWith({});
    expect(count()).toBe(2);
  });
});
