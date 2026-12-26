import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { getBasemapChoice, getBasemapMode, modeForSun, setAutoMode, storeBasemapMode, storeGlobeWanted } from '../../web/src/map/basemap-state.js';
import { cityLight } from '../../web/src/map/city/city-light.js';
import { CLEAR, weatherAt, weatherEffects } from '../../web/src/map/city/city-weather.js';
import { courseBetween, createGlobeFollow, followZoom } from '../../web/src/map/globe/globe-follow.js';
import { auroraText } from '../../web/src/map/globe/globe-weather-data.js';
import { mapTime } from '../../web/src/map/map-time.js';
import { subsolarPoint, sunAt, sunTimes } from '../../web/src/map/sun.js';

const GDANSK = [18.65, 54.35];

describe('położenie Słońca', () => {
  it('zgadza się z przesileniami i równonocą', () => {
    expect(subsolarPoint(new Date('2026-06-21T12:00:00Z')).lat).toBeCloseTo(23.44, 1);
    expect(subsolarPoint(new Date('2026-12-21T12:00:00Z')).lat).toBeCloseTo(-23.44, 1);
    const equinox = subsolarPoint(new Date('2026-03-20T14:46:00Z'));
    expect(Math.abs(equinox.lat)).toBeLessThan(0.05);
    // Równanie czasu 20 marca: Słońce spóźnia się o ok. 7,5 minuty, czyli 1,9 stopnia.
    expect(equinox.lon).toBeCloseTo((12 - 14 - 46 / 60) * 15 + 1.9, 0);
  });

  it('w południe w Gdańsku świeci z południa, rano ze wschodu', () => {
    const noon = sunAt(new Date('2026-06-21T10:47:00Z'), ...GDANSK);
    expect(noon.altitude).toBeCloseTo(90 - 54.35 + 23.44, 0);
    expect(noon.azimuth).toBeGreaterThan(178);
    expect(noon.azimuth).toBeLessThan(182);
    expect(sunAt(new Date('2026-06-21T05:00:00Z'), ...GDANSK).azimuth).toBeLessThan(100);
  });

  it('podaje wschód i zachód oraz noc polarną', () => {
    const { sunrise, sunset } = sunTimes(new Date('2026-12-25T23:00:00Z'), ...GDANSK);
    const minutes = (d) => d.getUTCHours() * 60 + d.getUTCMinutes();
    expect(Math.abs(minutes(sunrise) - (7 * 60 + 7))).toBeLessThan(4);
    expect(Math.abs(minutes(sunset) - (14 * 60 + 25))).toBeLessThan(4);
    expect(sunTimes(new Date('2026-12-25T23:00:00Z'), 18.95, 75)).toEqual({ sunrise: null, sunset: null });
  });
});

describe('zegar mapy', () => {
  beforeEach(() => vi.useFakeTimers({ now: new Date('2026-12-26T10:00:00Z') }));
  afterEach(() => {
    mapTime.reset();
    vi.useRealTimers();
  });

  it('po przesunięciu idzie dalej, a przyspieszony nie przeskakuje', () => {
    mapTime.set(new Date('2026-12-26T18:00:00Z'));
    vi.advanceTimersByTime(60_000);
    expect(mapTime.now().toISOString()).toBe('2026-12-26T18:01:00.000Z');
    mapTime.reset();
    expect(mapTime.isLive()).toBe(true);
    mapTime.setRate(30);
    vi.advanceTimersByTime(10_000);
    expect(mapTime.now().toISOString()).toBe('2026-12-26T10:06:00.000Z');
    mapTime.setRate(10);
    vi.advanceTimersByTime(1000);
    expect(mapTime.now().toISOString()).toBe('2026-12-26T10:06:10.000Z');
  });
});

describe('wygląd według godziny', () => {
  beforeEach(() => {
    localStorage.clear();
    storeGlobeWanted(false);
  });

  it('nie miga na granicy zachodu', () => {
    expect(modeForSun(10)).toBe('light');
    expect(modeForSun(-10)).toBe('dark');
    expect(modeForSun(-2.2, 'light')).toBe('light');
    expect(modeForSun(-1.8, 'dark')).toBe('dark');
  });

  it('podaje jasny albo ciemny plan, a glob ma swój wygląd', () => {
    storeBasemapMode('auto');
    setAutoMode('light');
    expect([getBasemapChoice(), getBasemapMode()]).toEqual(['auto', 'light']);
    storeGlobeWanted(true);
    expect(getBasemapMode()).toBe('dark');
    storeGlobeWanted(false);
    expect(getBasemapChoice()).toBe('auto');
  });
});

describe('światło miasta', () => {
  const light = (over) => cityLight({ altitude: 30, azimuth: 180, mode: 'light', followTime: true, ...over });

  it('kładzie cień po przeciwnej stronie Słońca i wydłuża go pod wieczór', () => {
    const noon = light();
    expect(noon.shadow[0]).toBeCloseTo(0, 5);
    expect(noon.shadow[1]).toBeCloseTo(-1 / Math.tan(Math.PI / 6), 2);
    const evening = light({ altitude: 8, azimuth: 270 });
    expect(evening.shadow[0]).toBeGreaterThan(4);
    expect(Math.hypot(...light({ altitude: 1 }).shadow)).toBeLessThanOrEqual(6.001);
  });

  it('po zachodzie i pod chmurami nie ma ostrych cieni', () => {
    expect(light({ altitude: -2 }).shadowStrength).toBeLessThan(0.02);
    expect(light({ clouds: 1 }).shadowStrength).toBeLessThan(noonStrength() * 0.3);
    function noonStrength() { return light().shadowStrength; }
  });

  it('na stale jasnej mapie w nocy nadal świeci słońce', () => {
    const fixed = light({ altitude: -30, followTime: false });
    expect(fixed.shadowStrength).toBeGreaterThan(0.3);
    expect(fixed.night).toBe(0);
  });

  it('śnieg i deszcz zmieniają ziemię', () => {
    expect(light().ground[3]).toBeLessThan(0.01);
    expect(light({ snow: 1 }).ground[0]).toBeGreaterThan(0.8);
    expect(light({ rain: 1 }).ground[0]).toBeLessThan(0.3);
  });
});

describe('pogoda w mieście', () => {
  const t0 = Date.UTC(2026, 11, 26, 10) / 1000;
  const hourly = {
    time: [t0, t0 + 3600, t0 + 7200], temperature_2m: [1, 2, 3], precipitation: [0, 3, 0], snowfall: [0, 0, 0],
    weather_code: [3, 61, 3], cloud_cover: [100, 100, 20], visibility: [9000, 9000, 9000], wind_speed_10m: [5, 6, 7]
  };
  const at = (min) => new Date((t0 + min * 60) * 1000);

  it('opad bierze z godziny, która właśnie trwa', () => {
    expect(weatherAt(hourly, at(20))).toMatchObject({ temp: 1, precip: 3 });
    expect(weatherAt(hourly, at(40))).toMatchObject({ temp: 2, precip: 3 });
    expect(weatherAt(hourly, at(80))).toMatchObject({ temp: 2, precip: 0 });
    expect(weatherAt(hourly, at(60))).toMatchObject({ temp: 2, precip: 3 });
    expect(weatherAt(hourly, at(-1))).toBeNull();
    expect(weatherAt(hourly, at(121))).toBeNull();
    expect(weatherAt(null, at(0))).toBeNull();
  });

  it('rozróżnia deszcz, śnieg i mgłę', () => {
    const base = { precip: 0, snowfall: 0, code: 3, clouds: 100, visibility: 20000, snowDepth: 0, windKmh: 10, windFrom: 90 };
    expect(weatherEffects(null)).toBe(CLEAR);
    expect(weatherEffects({ ...base, precip: 2 })).toMatchObject({ snowing: 0, fog: 0 });
    expect(weatherEffects({ ...base, precip: 2 }).rain).toBeGreaterThan(0.4);
    // 0,7 cm śniegu to 1 mm wody: samego śniegu nie pokazujemy jako deszczu.
    const snow = weatherEffects({ ...base, precip: 1, snowfall: 0.7, snowDepth: 0.2 });
    expect(snow.rain).toBe(0);
    expect(snow.snowing).toBeGreaterThan(0.5);
    expect(snow.snow).toBe(1);
    expect(weatherEffects({ ...base, code: 45, visibility: 3000 }).fog).toBe(0.6);
  });
});

describe('lot za ISS', () => {
  beforeEach(() => vi.useFakeTimers({ toFake: ['Date', 'performance'] }));
  afterEach(() => vi.useRealTimers());

  function fakeMap() {
    const handlers = {};
    return {
      moves: [],
      on: (type, fn) => { (handlers[type] ||= new Set()).add(fn); },
      off: (type, fn) => handlers[type]?.delete(fn),
      once(type, fn) {
        const one = () => { handlers[type].delete(one); fn(); };
        this.on(type, one);
      },
      fire: (type, e = {}) => [...(handlers[type] || [])].forEach((fn) => fn(e)),
      getCenter() { return { lng: this.moves.at(-1)?.center[0] ?? 179 }; },
      easeTo(options) { this.moves.push(options); }
    };
  }

  const flight = () => {
    const map = fakeMap();
    let lon = 178;
    const onChange = vi.fn();
    return { map, onChange, follow: createGlobeFollow(map, { positionAt: () => ({ lat: 10, lon: ((++lon + 180) % 360) - 180 }), onChange }) };
  };

  it('leci odcinkami przez 180. południk i kończy po ruchu użytkownika', () => {
    const { map, onChange, follow } = flight();
    follow.start();
    expect(typeof map.moves[0].easing).toBe('function');
    expect(map.moves[0].center[0]).toBeCloseTo(179, 5);
    vi.advanceTimersByTime(3200);
    map.fire('moveend');
    vi.advanceTimersByTime(10_000);
    map.fire('moveend');
    expect(map.moves).toHaveLength(3);
    expect(map.moves[2].center[0]).toBeGreaterThan(180);
    map.fire('movestart');
    expect(follow.isActive()).toBe(true);
    map.fire('dragstart', { originalEvent: {} });
    expect(follow.isActive()).toBe(false);
    map.fire('moveend');
    expect(map.moves).toHaveLength(3);
    expect(onChange).toHaveBeenCalledTimes(2);
  });

  it('nie zaczyna kolejnego odcinka, gdy użytkownik przerwał ruch', () => {
    const { map, follow } = flight();
    follow.start();
    vi.advanceTimersByTime(1000);
    map.fire('moveend');
    expect(follow.isActive()).toBe(false);
    expect(map.moves).toHaveLength(1);
  });

  it('liczy kurs i zbliżenie', () => {
    expect(courseBetween({ lat: 0, lon: 0 }, { lat: 0, lon: 1 })).toBeCloseTo(90, 5);
    expect(courseBetween({ lat: 0, lon: 0 }, { lat: -1, lon: 0 })).toBeCloseTo(180, 5);
    expect(followZoom(0)).toBeCloseTo(followZoom(60) + 1, 5);
  });
});

it('opis zorzy nie obiecuje niczego bez prognozy', () => {
  expect(auroraText(null)).toContain('wczytuję');
  expect(auroraText({ in_poland: 'unknown', max_kp_24h: null })).toContain('brak prognozy');
  expect(auroraText({ in_poland: 'north', max_kp_24h: 5.33 })).toContain('na północy Polski (Kp do 5,3)');
});
