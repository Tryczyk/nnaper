import { describe, expect, it, vi } from 'vitest';
import { createView, mapPoint } from '../../web/src/map/anim-overlay.js';
import { unitsToLngLat, vehicleKey } from '../../web/src/map/city/city-vehicles.js';
import { createStreetGraph, packStreet, STREET } from '../../web/src/map/city/street-graph.js';
import { buildBus, buildPoles, buildTramCab, buildTramMiddle } from '../../web/src/map/city/vehicle-mesh.js';
import { createMotion } from '../../web/src/map/city/vehicle-motion.js';
import { ageText, placeText, quakeRadius } from '../../web/src/map/globe/globe-quakes.js';
import { createWindField, windText } from '../../web/src/map/wind/wind-field.js';
import { particleCount } from '../../web/src/map/wind/wind-particles.js';

vi.mock('maplibre-gl', () => ({ default: { Popup: class {} } }));

const b64 = (values) => btoa(String.fromCharCode(...new Uint8Array(Int8Array.from(values).buffer)));
const line = (...pts) => pts.map(([x, y]) => ({ x, y }));
const street = (kind, oneway, ...pts) => { const out = []; packStreet(out, line(...pts), kind, oneway, 4096); return out; };

describe('wiatr', () => {
  // Cztery kolumny co 90° i trzy wiersze: biegun, równik, biegun.
  const field = createWindField({ cols: 4, rows: 3, step: 0.5, valid_at: '2026-12-26T12:00:00Z', u: b64([0, 0, 0, 0, 10, 20, -10, -20, 0, 0, 0, 0]), v: b64([0, 0, 0, 0, 4, 4, 4, 4, 0, 0, 0, 0]) });

  it('wygładza siatkę także przez południk 0° i czyta długości zachodnie', () => {
    expect(field.at(0, 0, [])).toEqual([5, 2]);
    expect(field.at(45, 0, [])).toEqual([7.5, 2]);
    expect(field.at(-90, 0, [])).toEqual([-10, 2]);
    expect(field.at(-45, 0, [])).toEqual([-2.5, 2]);
    expect(field.at(0, 45, [])).toEqual([2.5, 1]);
    expect(field.at(10, -90, [])).toEqual([0, 0]);
  });

  it('odrzuca niepełną siatkę', () => {
    expect(() => createWindField({ cols: 4, rows: 3, step: 0.5, u: b64([1]), v: b64([1]) })).toThrow();
  });

  it('podaje, skąd wieje, a nie dokąd', () => {
    expect(windText([10, 0])).toBe('36 km/h z zachodu');
    expect(windText([0, -5])).toBe('18 km/h z północy');
    expect(windText([0.1, 0])).toBe('cisza');
  });

  it('na małym globie rysuje mniej smug niż na całym ekranie', () => {
    const flat = { globe: false, width: 1000, height: 800 };
    const far = { ...flat, globe: true, cam: [0, 0, 6] };
    expect(particleCount(far, 1200, false)).toBeLessThan(particleCount(flat, 1200, false) / 3);
    expect(particleCount(flat, 1200, true)).toBeLessThan(particleCount(flat, 1200, false));
  });
});

describe('płótno nad mapą', () => {
  // Kamera na osi z w odległości 3 promieni, patrzy na środek kuli.
  const matrix = [1, 0, 0, 0, 0, 1, 0, 0, 0, 0, -1, -1, 0, 0, 2, 3];
  const view = createView({ matrix, globe: true, width: 200, height: 100, center: { lng: 0, lat: 0 }, zoom: 1 });

  it('nie pokazuje punktów z drugiej strony Ziemi', () => {
    const out = [0, 0];
    expect(view.project(...mapPoint(true, 0, 0), out)).toBe(true);
    expect(out.map(Math.round)).toEqual([100, 50]);
    expect(view.project(...mapPoint(true, 180, 0), out)).toBe(false);
    expect(view.project(...mapPoint(true, 85, 0), out)).toBe(false);
  });
});

describe('trzęsienia ziemi', () => {
  it('opisuje miejsce i czas po polsku', () => {
    expect(placeText('199 km N of Palu, Indonesia')).toBe('199 km na pn. od Palu, Indonesia');
    expect(placeText('2 km SSE of Ridgely')).toBe('2 km na pd.-pd.-wsch. od Ridgely');
    expect(placeText('Mid-Indian Ridge')).toBe('Mid-Indian Ridge');
    expect(placeText('')).toBe('nieznane miejsce');
    expect(ageText(5 * 60_000)).toBe('5 min temu');
    expect(ageText(26 * 3_600_000)).toBe('26 godz. temu');
    expect(ageText(4 * 86_400_000)).toBe('4 dni temu');
  });

  it('silniejszy wstrząs ma wyraźnie większe koło', () => {
    expect(quakeRadius(7)).toBeGreaterThan(quakeRadius(4.5) * 1.8);
  });
});

describe('sieć ulic', () => {
  it('przycina ulicę do kafelka', () => {
    expect(street(STREET.road, 1, [-50, 10], [100, 10], [100, 5000])).toEqual([0, 1, 3, 0, 10, 100, 10, 100, 4096]);
    expect(street(STREET.road, 0, [-50, 10], [-20, 90])).toEqual([]);
  });

  it('prowadzi przez granicę kafelków i skrzyżowanie bez wspólnego punktu', () => {
    const graph = createStreetGraph([
      { x: 0, y: 0, streets: street(STREET.road, 0, [3000, 1000], [4200, 1000]) },
      // Przecznica kończy się na środku odcinka głównej ulicy.
      { x: 1, y: 0, streets: [...street(STREET.road, 0, [-60, 1001], [900, 1001]), ...street(STREET.road, 0, [500, 1002], [500, 1600])] }
    ], 4096);
    const from = graph.snap(3500, 1010, { reach: 80 });
    const to = graph.snap(4096 + 505, 1500, { reach: 80 });
    const path = graph.route(from, to, { limit: 3000 });
    expect(path.slice(0, 2)).toEqual([3500, 1000]);
    expect(path.slice(-2)).toEqual([4596, 1500]);
    // Zakręt jest na skrzyżowaniu, a nie na skos przez domy.
    expect(path.some((x, i) => i % 2 === 0 && x === 4596 && Math.abs(path[i + 1] - 1002) < 2)).toBe(true);
    expect(graph.route(from, to, { limit: 900 })).toBeNull();
  });

  it('nie miesza torów z ulicami i nie jedzie pod prąd, gdy obok jest dobra jezdnia', () => {
    const graph = createStreetGraph([{ x: 0, y: 0, streets: [
      ...street(STREET.road, 1, [100, 100], [900, 100]), ...street(STREET.road, -1, [100, 120], [900, 120]), ...street(STREET.tram, 0, [100, 108], [900, 108])
    ] }], 4096);
    expect(graph.snap(500, 109, { reach: 60, dir: [1, 0] }).y).toBe(100);
    expect(graph.snap(500, 109, { reach: 60, dir: [-1, 0] })).toMatchObject({ y: 120, dir: [-1, -0] });
    expect(graph.snap(500, 118, { reach: 60, tram: true }).y).toBe(108);
    expect(graph.snap(500, 900, { reach: 60 })).toBeNull();
  });
});

describe('ruch pojazdu', () => {
  const corner = createStreetGraph([{ x: 0, y: 0, streets: street(STREET.road, 1, [100, 100], [300, 100], [300, 300]) }], 4096);
  const bus = (extra = {}) => createMotion({ x: 200, y: 104, heading: 90, tram: false, graph: corner, mpu: 1, now: 0, ...extra });

  it('jedzie ulicą przez zakręt i staje na nowej pozycji', () => {
    const m = bus();
    expect(m.pose(0).map((v) => Math.round(v))).toEqual([200, 100, 0]);
    m.update(corner, 302, 180, 15_000);
    expect(m.isMoving(15_100)).toBe(true);
    expect(m.speedKmh(16_000)).toBeCloseTo((180 / 15.75) * 3.6, 0);
    const [x, y] = m.pose(15_000 + 15_750 / 2);
    expect(Math.abs(y - 100) < 3 || Math.abs(x - 300) < 3).toBe(true);
    const end = m.pose(60_000);
    expect(end[0]).toBeCloseTo(300, 0);
    expect(end[1]).toBeCloseTo(180, 0);
    expect(end[2]).toBeCloseTo(Math.PI / 2, 1);
    expect(m.isMoving(60_000)).toBe(false);
  });

  it('nie drga od pływającego GPS i nie cofa się o kilka metrów', () => {
    const m = bus();
    m.update(corner, 203, 97, 15_000);
    m.update(corner, 185, 101, 30_000);
    expect(m.isMoving(31_000)).toBe(false);
    expect(m.pose(31_000)[0]).toBeCloseTo(200, 0);
  });

  it('przeskakuje, gdy nowa pozycja jest za daleko', () => {
    const m = bus();
    m.update(corner, 3000, 3000, 15_000);
    expect(m.isMoving(15_001)).toBe(false);
    expect(m.pose(15_001).slice(0, 2).map(Math.round)).toEqual([3000, 3000]);
  });

  it('czeka na sieć ulic, a potem ustawia się na jezdni', () => {
    const m = bus({ graph: null });
    expect(m.isSnapped()).toBe(false);
    m.resnap(corner, 10);
    expect(m.isSnapped()).toBe(true);
    expect(m.pose(10)[1]).toBeCloseTo(100, 5);
  });

  it('ostatni człon tramwaju jest jeszcze przed zakrętem, gdy przód już skręcił', () => {
    const rails = createStreetGraph([{ x: 0, y: 0, streets: street(STREET.tram, 0, [100, 100], [300, 100], [300, 300]) }], 4096);
    const m = createMotion({ x: 280, y: 100, heading: 90, tram: true, graph: rails, mpu: 1, now: 0 });
    m.update(rails, 300, 112, 15_000);
    expect(m.pose(60_000, 4.7, 5.5)[2]).toBeCloseTo(Math.PI / 2, 1);
    expect(m.pose(60_000, 24.3, 5.5)[2]).toBeCloseTo(0, 1);
  });
});

describe('modele pojazdów', () => {
  it.each([['autobus', buildBus], ['drążki', buildPoles], ['kabina', buildTramCab], ['człon', buildTramMiddle]])('%s ma poprawną siatkę', (_name, build) => {
    const { verts, idx } = build();
    expect(verts.every(Number.isFinite)).toBe(true);
    expect(Math.max(...idx)).toBeLessThan(verts.length / 7);
  });

  it('ściany autobusu są oświetlone z zewnątrz', () => {
    const { verts } = buildBus();
    for (let i = 0; i < verts.length; i += 7) {
      const [, y, z, , , ny, nz] = verts.slice(i, i + 7);
      if (Math.abs(ny) > 0.9) expect(Math.sign(ny)).toBe(Math.sign(y));
      if (Math.abs(nz) > 0.9) expect(nz * (z - 1)).toBeGreaterThan(0);
    }
  });
});

it('klucz pojazdu odróżnia GPS od rozkładu, a pozycja wraca do stopni', () => {
  expect(vehicleKey({ data_source: 'gps', feed_id: 'gdansk', vehicle_code: '1067' })).toBe('gps:gdansk:1067');
  expect(vehicleKey({ data_source: 'schedule', feed_id: 'gdansk', trip_id: 't1' })).toBe('plan:gdansk:t1');
  const world = 4096 * 2 ** 14;
  const [x, y] = mapPoint(false, 18.65, 54.35);
  const back = unitsToLngLat(x * world, y * world);
  expect(back[0]).toBeCloseTo(18.65, 8);
  expect(back[1]).toBeCloseTo(54.35, 8);
});
