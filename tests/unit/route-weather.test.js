import { beforeEach, describe, expect, it, vi } from 'vitest';
import { describeWeather, mountRouteWeather, weatherHazard, weatherRowText } from '../../web/src/features/routing/route-weather.js';

const point = { km: 42.4, eta: '2026-07-01T12:30:00Z', temp_c: 18.4, precip_mm: 0, precip_probability: 5, wind_kmh: 12, gust_kmh: 30, weather_code: 1 };

describe('route-weather', () => {
  beforeEach(() => vi.unstubAllGlobals());

  it('warns only about weather that matters to a driver', () => {
    expect(weatherHazard(point)).toBe('');
    expect(weatherHazard({ ...point, weather_code: 95 })).toBe('burza');
    expect(weatherHazard({ ...point, weather_code: 66 })).toBe('marznący deszcz');
    expect(weatherHazard({ ...point, temp_c: 0, precip_mm: 0.5, weather_code: 61 })).toBe('śliska droga');
    expect(weatherHazard({ ...point, gust_kmh: 80 })).toBe('silne porywy wiatru');
    expect(weatherHazard({ km: 1, eta: point.eta, temp_c: null, precip_mm: null, wind_kmh: null, gust_kmh: null, weather_code: null })).toBe('');
  });

  it('leaves out values the forecast does not have', () => {
    expect(describeWeather(73)).toBe('śnieg');
    expect(weatherRowText(point)).toContain('42 km · częściowe zachmurzenie · 18°C');
    expect(weatherRowText({ ...point, temp_c: null, wind_kmh: null, precip_probability: null })).not.toMatch(/°C|wiatr|szansa/);
  });

  it('asks only after a click and sends the departure time', async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ source: 'Open-Meteo', points: [{ ...point, weather_code: 95 }] }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
    vi.stubGlobal('fetch', fetchMock);
    const box = document.createElement('div');
    mountRouteWeather(box, [[18.6, 54.3], [18.7, 54.4]], 1800);
    expect(fetchMock).not.toHaveBeenCalled();
    box.querySelector('button').click();
    await vi.waitFor(() => expect(box.textContent).toContain('⚠ burza'));
    const body = JSON.parse(fetchMock.mock.calls[0][1].body);
    expect(body.duration_s).toBe(1800);
    expect(Math.abs(new Date(body.depart_at) - Date.now())).toBeLessThan(120_000);
  });
});
