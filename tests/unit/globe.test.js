import { readFileSync } from 'node:fs';
import { beforeEach, describe, expect, it } from 'vitest';
import { orbitRing, parseSatellites, positionAt, spacePosition } from '../../web/src/features/live/satellite-math.js';
import { getBasemapMode, storeBasemapMode, storeGlobeWanted } from '../../web/src/map/basemap-state.js';
import { buildCityLights, buildStars, cameraFromMatrix, globeFitZoom, isBehindGlobe, projectToScreen, toUnit } from '../../web/src/map/globe/globe-math.js';

// Kamera w odległości 4 promieni nad punktem 0°N 0°E, ognisko 2, ekran kwadratowy (kolumny jak w WebGL).
const DISTANCE = 4;
const MATRIX = [2, 0, 0, 0, 0, 2, 0, 0, 0, 0, -1, -1, 0, 0, 0, DISTANCE];

describe('geometria globu', () => {
  it('odczytuje kamerę z macierzy', () => {
    const cam = cameraFromMatrix(MATRIX);
    cam.position.forEach((v, i) => expect(v).toBeCloseTo([0, 0, DISTANCE][i], 6));
    // Środek ekranu patrzy prosto na Ziemię.
    const center = [0, 1, 2].map((i) => cam.rays[6 + i]);
    expect(center[0]).toBeCloseTo(0, 6);
    expect(center[1]).toBeCloseTo(0, 6);
    expect(center[2]).toBeLessThan(0);
    expect(cameraFromMatrix(new Array(16).fill(0))).toBeNull();
  });

  it('wie, które punkty zasłania Ziemia', () => {
    const cam = [0, 0, DISTANCE];
    expect(isBehindGlobe(cam, toUnit(0, 0).map((v) => v * 1.07))).toBe(false);
    expect(isBehindGlobe(cam, toUnit(180, 0).map((v) => v * 1.07))).toBe(true);
    // Satelita tuż za krawędzią, ale wysoko, nadal jest widoczny.
    expect(isBehindGlobe(cam, toUnit(100, 0).map((v) => v * 2))).toBe(false);
  });

  it('rzutuje wschód w prawo, a północ w górę', () => {
    const at = (lon, lat) => projectToScreen(MATRIX, toUnit(lon, lat), 1000, 1000);
    expect(at(0, 0)).toEqual({ x: 500, y: 500 });
    expect(at(30, 0).x).toBeGreaterThan(500);
    expect(at(0, 30).y).toBeLessThan(500);
    expect(projectToScreen(MATRIX, [0, 0, 9], 1000, 1000)).toBeNull();
  });

  it('dobiera zbliżenie tak, żeby cały glob zmieścił się na ekranie', () => {
    for (const [width, height] of [[1600, 900], [375, 812]]) {
      const lat = 39;
      const zoom = globeFitZoom({ width, height, lat });
      const radius = (512 * 2 ** zoom) / (2 * Math.PI * Math.cos((lat * Math.PI) / 180));
      const d = height / 2 / Math.tan((36.87 * Math.PI) / 360);
      const seen = (d * radius) / Math.sqrt((d + radius) ** 2 - radius ** 2);
      expect((2 * seen) / Math.min(width, height)).toBeCloseTo(0.86, 3);
    }
  });

  it('światła miast i gwiazdy leżą na sferze', () => {
    const raw = readFileSync('web/src/map/globe/city-lights.bin');
    const lights = buildCityLights(raw.buffer.slice(raw.byteOffset, raw.byteOffset + raw.byteLength));
    expect(lights.length / 4).toBeGreaterThan(4000);
    for (const points of [lights, buildStars(50)]) {
      for (let i = 0; i < points.length; i += 4) {
        const r = Math.hypot(points[i], points[i + 1], points[i + 2]);
        if (Math.abs(r - 1) > 1e-5) throw new Error(`punkt ${i / 4} poza sferą: ${r}`);
      }
    }
  });
});

describe('satelity w przestrzeni', () => {
  const [iss] = parseSatellites([{
    OBJECT_NAME: 'ISS (ZARYA)', OBJECT_ID: '1998-067A', EPOCH: '2026-12-24T12:00:00.000000', MEAN_MOTION: 15.5, ECCENTRICITY: 0.0005,
    INCLINATION: 51.64, RA_OF_ASC_NODE: 120, ARG_OF_PERICENTER: 80, MEAN_ANOMALY: 40, EPHEMERIS_TYPE: 0, CLASSIFICATION_TYPE: 'U',
    NORAD_CAT_ID: 25544, ELEMENT_SET_NO: 999, REV_AT_EPOCH: 1, BSTAR: 0.0001, MEAN_MOTION_DOT: 0.0001, MEAN_MOTION_DDOT: 0
  }]);
  const now = new Date('2026-12-24T13:00:00Z');

  it('stoi nad tym samym miejscem, które pokazuje zwykła mapa', () => {
    const p = spacePosition(iss.rec, now);
    const ground = positionAt(iss.rec, now);
    const r = Math.hypot(...p);
    expect(r).toBeGreaterThan(1.05);
    expect(r).toBeLessThan(1.08);
    const unit = toUnit(ground.lon, ground.lat);
    // Różnica do 0,2° to spłaszczenie Ziemi, którego kula nie pokazuje.
    expect(p.reduce((s, v, i) => s + (v / r) * unit[i], 0)).toBeGreaterThan(Math.cos((0.25 * Math.PI) / 180));
  });

  it('orbita zamyka się po jednym okrążeniu', () => {
    const ring = orbitRing(iss.rec, now, 90);
    expect(ring).toHaveLength(91);
    expect(Math.hypot(...ring[0].map((v, i) => v - ring[90][i]))).toBeLessThan(0.02);
  });
});

describe('wygląd globu', () => {
  beforeEach(() => {
    localStorage.clear();
    storeGlobeWanted(false);
  });

  it('jest osobny od wyglądu zwykłej mapy i domyślnie ciemny', () => {
    expect(getBasemapMode()).toBe('satellite');
    storeGlobeWanted(true);
    expect(getBasemapMode()).toBe('dark');
    storeBasemapMode('light');
    storeGlobeWanted(false);
    expect(getBasemapMode()).toBe('satellite');
    storeGlobeWanted(true);
    expect(getBasemapMode()).toBe('light');
  });
});
