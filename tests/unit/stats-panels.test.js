import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createElement } from 'react';
import { mockApi } from './helpers/app-dom.js';

vi.mock('../../web/src/features/auth/session.js', () => ({
  getActiveProfileId: () => 'p1',
  fetchUserProfiles: async () => [{ profile_id: 'p1', name: 'Auto' }, { profile_id: 'p2', name: 'Motocykl' }],
  getCachedProfiles: () => [{ profile_id: 'p1', name: 'Auto' }, { profile_id: 'p2', name: 'Motocykl' }],
  isAuthenticated: () => true
}));

import { events, EVENTS } from '../../web/src/core/events.js';
import { renderInto } from '../../web/src/core/react-root.jsx';
import { FuelChart, sliceFuelHistory } from '../../web/src/features/live/live-fuel-chart.jsx';
import { initBadges } from '../../web/src/features/stats/badges.jsx';
import { changeText, initPeriodSummary, periodTitle, shiftPeriod } from '../../web/src/features/stats/period-summary.jsx';
import { initRefuelLog, refuelPayload, refuelsCsv } from '../../web/src/features/stats/refuel-log.jsx';

const HISTORY = [
  { valid_from: '2026-03-31', pb95: 6.16, pb98: 6.76, diesel: 7.6 },
  { valid_from: '2026-06-01', pb95: 6, pb98: 6.6, diesel: 7 },
  { valid_from: '2026-06-20', pb95: 5.9, pb98: 6.5, diesel: 6.9 }
];
const setInput = (el, value) => {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(el, value);
  el.dispatchEvent(new Event('input', { bubbles: true }));
};

describe('statistics panels', () => {
  beforeEach(() => { document.body.innerHTML = ''; });
  afterEach(() => { vi.unstubAllGlobals(); });

  it('cuts fuel history to a range and keeps the price in force at its start', () => {
    const { points, from, to } = sliceFuelHistory(HISTORY, 10, '2026-06-25');
    expect(to - from).toBe(10);
    expect(points.map((p) => [p.day - from, p.pb95])).toEqual([[0, 6], [5, 5.9]]);
    expect(sliceFuelHistory([], 30, '2026-06-25').points).toEqual([]);
  });

  it('draws the chart and reads values by keyboard without collapsible table', () => {
    const el = document.createElement('div');
    renderInto(el, createElement(FuelChart, { history: HISTORY, today: '2026-06-25' }));
    expect(el.querySelectorAll('path')).toHaveLength(3);
    expect(el.innerHTML).not.toContain('NaN');
    el.querySelector('svg').dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft', bubbles: true }));
    renderInto(el, createElement(FuelChart, { history: HISTORY, today: '2026-06-25' }));
    expect(el.querySelector('.fuel-chart-readout').textContent).toContain('24.06.2026');
    expect(el.querySelector('.fuel-chart-readout').textContent).toContain('5,90');
    expect(el.querySelector('.fuel-chart-table')).toBeNull();
  });

  it('moves between periods and describes changes', () => {
    expect(shiftPeriod('month', '2026-01-15', -1)).toBe('2025-12-01');
    expect(shiftPeriod('year', '2026-01-15', 1)).toBe('2027-01-01');
    expect(periodTitle('year', '2026-05-01')).toBe('2026');
    expect([changeText(150, 100), changeText(50, 100), changeText(100, 100), changeText(5, 0)]).toEqual(['+50%', '−50%', 'bez zmian', '']);
  });

  it('shows a period, switches it and changes the profile', async () => {
    const totals = { trips: 3, distance_km: 120, new_roads_km: 30, duration_s: 7200, active_days: 2, max_speed_kmh: 90 };
    const calls = mockApi({
      '/api/trips/summary': (c) => ({
        period: c.query.get('period'), partial: false, current: totals, previous: { ...totals, distance_km: 100 },
        longest_trip: { start_time: '2026-06-05T10:00:00Z', end_time: '2026-06-05T11:00:00Z', distance_km: 70.5, profile_name: '<b>Auto</b>' },
        buckets: [{ start: '2026-06-01', distance_km: 100, new_roads_km: 30 }, { start: '2026-06-02', distance_km: 20, new_roads_km: 0 }]
      })
    });
    initPeriodSummary();
    events.emit(EVENTS.SUMMARY_OPEN);
    const modal = document.getElementById('period-summary-modal');
    await vi.waitFor(() => expect(modal.textContent).toContain('120 km'));
    expect(modal.textContent).toContain('+20%');
    expect(modal.textContent).toContain('70,5 km');
    expect(modal.querySelector('b')).toBeNull();
    expect(calls[0].query.get('profile_id')).toBe('p1');

    [...modal.querySelectorAll('button')].find((b) => b.textContent === 'Rok').click();
    await vi.waitFor(() => expect(calls.length).toBe(2));
    expect(calls[1].query.get('period')).toBe('year');
    expect(calls[1].query.get('date')).toMatch(/-01-01$/);
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    expect(modal.style.display).toBe('none');
  });

  it('shows badges, the next goal and unfinished regions', async () => {
    mockApi({
      '/api/stats/badges': () => ({
        badges: [{ key: 'communes', value: 27, goal: 50, reached: [10, 25] }, { key: 'voivodeships', value: 16, goal: null, reached: [2, 4, 8, 12, 16] }],
        drive_streak: { current: 1, longest: 9, longest_until: '2026-06-09' }, new_roads_streak: { current: 0, longest: 0 },
        regions: [{ name: 'pomorskie', visited: 20, total: 20 }], map_indexing: false, has_admin_units: true
      })
    });
    initBadges();
    events.emit(EVENTS.BADGES_OPEN);
    const modal = document.getElementById('badges-modal');
    await vi.waitFor(() => expect(modal.textContent).toContain('Zdobyte: 25. Następna: 50'));
    expect(modal.textContent).toContain('1 dzień');
    expect(modal.textContent).toContain('rekord 9, do 9.06.2026');
    expect(modal.textContent).toContain('Wszystkie progi zdobyte');
    expect(modal.querySelector('.badge-regions .is-earned').textContent).toContain('20 z 20');
  });

  it('edits a refuel, keeping its exact time, and exports CSV', async () => {
    const refuel = { refuel_id: 'r1', profile_id: 'p1', refueled_at: '2026-06-15T10:00:37Z', fuel_type: 'diesel', liters: 40, cost_pln: 280, odometer_km: 1000.5, full_tank: false, note: '=1+1;"x"', measured: null };
    const csv = refuelsCsv([refuel, { ...refuel, refueled_at: '2026-06-01T10:00:00Z', note: '', odometer_km: null }]);
    const lines = csv.split('\r\n');
    expect(csv.startsWith('\uFEFFData;')).toBe(true);
    expect(lines[1]).toContain('2026-06-01');
    expect(lines[2]).toContain('Diesel (ON);40,00;280,00;7,00;1000,5;nie;;;"\'=1+1;""x"""');

    let list = [refuel];
    const calls = mockApi({
      '/api/refuels': () => ({ refuels: list, total_liters: 40, total_cost: 280, measured: null }),
      '/api/refuels/r1': (c) => { list = [{ ...refuel, ...c.body }]; return { refuel: list[0] }; }
    });
    initRefuelLog();
    events.emit(EVENTS.REFUELS_OPEN);
    const modal = document.getElementById('refuel-log-modal');
    const button = (label) => [...modal.querySelectorAll('button')].find((b) => b.textContent === label);
    await vi.waitFor(() => expect(button('Edytuj')).toBeTruthy());
    button('Edytuj').click();
    await vi.waitFor(() => expect(button('Zapisz zmiany')).toBeTruthy());
    expect(modal.querySelector('[name=liters]').value).toBe('40');
    setInput(modal.querySelector('[name=liters]'), '42');
    modal.querySelector('form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
    await vi.waitFor(() => expect(button('Dodaj tankowanie')).toBeTruthy());
    expect(calls.find((c) => c.method === 'PUT').body).toMatchObject({ liters: 42, refueled_at: '2026-06-15T10:00:37Z', odometer_km: 1000.5, full_tank: false });
    expect(modal.querySelector('[name=liters]').value).toBe('');
  });

  it('adds a refuel and shows measured consumption', async () => {
    expect(refuelPayload({ at: '2026-06-15T10:00', fuel: 'pb95', liters: '40.5', cost: '250', odometer: '', full: true, note: '' }, 'p1'))
      .toMatchObject({ profile_id: 'p1', liters: 40.5, cost_pln: 250, odometer_km: null, full_tank: true });

    const measured = { distance_km: 500, distance_source: 'gps', liters: 35, cost_pln: 210, liters_per_100km: 7, cost_per_km: 0.42 };
    let list = [];
    const calls = mockApi({
      '/api/refuels': (c) => {
        if (c.method === 'POST') { list = [{ ...c.body, refuel_id: 'r1', measured }]; return { refuel: list[0] }; }
        return { refuels: list, total_liters: 35, total_cost: 210, measured: list.length ? measured : null };
      }
    });
    initRefuelLog();
    events.emit(EVENTS.REFUELS_OPEN);
    const modal = document.getElementById('refuel-log-modal');
    await vi.waitFor(() => expect(modal.textContent).toContain('Brak zapisanych tankowań'));
    setInput(modal.querySelector('[name=liters]'), '35');
    setInput(modal.querySelector('[name=cost]'), '210');
    await vi.waitFor(() => expect(modal.textContent).toContain('6,00 zł/l'));
    modal.querySelector('form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
    await vi.waitFor(() => expect(modal.textContent).toContain('7,0 l/100 km'));
    expect(calls.find((c) => c.method === 'POST').body).toMatchObject({ profile_id: 'p1', liters: 35, cost_pln: 210, odometer_km: null });
    modal.querySelector('.stats-link').click();
    expect(JSON.parse(localStorage.getItem('nnaper_fuel_calc')).burn).toBe(7);
  });
});
