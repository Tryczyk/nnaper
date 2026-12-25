// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { isTileVisible, tileMatrix } from '../../web/src/map/city/city-layer.js';
import { buildCityTile, EXTENT, MATERIAL, VERTEX_BYTES, Z_SCALE } from '../../web/src/map/city/city-mesh.js';

const MPU = 0.35;
const pt = ([x, y]) => ({ x, y });
const feature = (type, properties, rings) => ({ type, properties, extent: EXTENT, loadGeometry: () => rings.map((r) => r.map(pt)) });
const layer = (features) => ({ length: features.length, extent: EXTENT, feature: (i) => features[i] });
const square = (x, y, w, h = w) => [[x, y], [x + w, y], [x + w, y + h], [x, y + h], [x, y]];

function read(tile) {
  const v = new DataView(tile.vertices);
  const list = [];
  for (let o = 0; o < tile.vertices.byteLength; o += VERTEX_BYTES) {
    list.push({ x: v.getInt16(o, true) / 4, y: v.getInt16(o + 2, true) / 4, z: v.getUint16(o + 4, true) / Z_SCALE, n: [v.getInt8(o + 8), v.getInt8(o + 9), v.getInt8(o + 10)], material: v.getUint8(o + 20) });
  }
  return list;
}

describe('geometria miasta 3D', () => {
  it('stawia budynek o podanej wysokości z poprawnymi indeksami', () => {
    const tile = buildCityTile({ building: layer([feature(3, { render_height: 30 }, [square(1000, 1000, 100)])]) }, MPU);
    const verts = read(tile);
    expect(tile.buildings).toBe(1);
    expect(tile.indices.length % 3).toBe(0);
    expect(Math.max(...tile.indices)).toBeLessThan(verts.length);
    expect(Math.min(...verts.map((p) => p.z))).toBe(0);
    expect(Math.max(...verts.map((p) => p.z))).toBeCloseTo(30, 0);
  });

  it('ściany zewnętrzne patrzą na zewnątrz, a ściany dziedzińca do środka', () => {
    const hole = square(1040, 1040, 120).reverse();
    const tile = buildCityTile({ building: layer([feature(3, { render_height: 24 }, [square(1000, 1000, 200), hole])]) }, MPU);
    const walls = read(tile).filter((p) => p.material < MATERIAL.roofTile && p.n[2] === 0);
    const facing = (x) => walls.filter((p) => p.x === x && p.n[0] !== 0 && p.n[1] === 0).map((p) => Math.sign(p.n[0]));
    expect(new Set(facing(1000))).toEqual(new Set([-1]));
    expect(new Set(facing(1200))).toEqual(new Set([1]));
    expect(new Set(facing(1040))).toEqual(new Set([1]));
    expect(new Set(facing(1160))).toEqual(new Set([-1]));
  });

  it('budynek na granicy kafelków pojawia się tylko raz', () => {
    const at = (dx) => buildCityTile({ building: layer([feature(3, { render_height: 12 }, [square(EXTENT - 30 + dx, 500, 40)])]) }, MPU).buildings;
    expect(at(0) + at(-EXTENT)).toBe(1);
  });

  it('daje ten sam wynik za każdym razem, a deptak ma latarnie bez aut', () => {
    const line = [[[200, 200], [3000, 200]]];
    const walk = { transportation: layer([feature(2, { class: 'path', subclass: 'pedestrian' }, line)]) };
    const road = { transportation: layer([feature(2, { class: 'minor' }, line)]) };
    const a = buildCityTile(road, MPU);
    expect(a.cars.length).toBeGreaterThan(0);
    expect(buildCityTile(road, MPU).cars).toEqual(a.cars);
    const w = buildCityTile(walk, MPU);
    expect(w.lamps.length).toBeGreaterThan(0);
    expect(w.cars.length).toBe(0);
  });

  it('pusty kafelek nie sprawia kłopotu', () => {
    const tile = buildCityTile({}, MPU);
    expect(tile.indices.length).toBe(0);
    expect(tile.trees.length).toBe(0);
  });
});

describe('widoczność kafelków', () => {
  // Rzut z góry: kafelek 0/0 wypełnia ekran, jeden kafelek = 2 jednostki ekranu.
  const top = [2, 0, 0, 0, 0, -2, 0, 0, 0, 0, 0, 0, -1, 1, 0, 1];

  it('odrzuca kafelki poza ekranem', () => {
    expect(isTileVisible(tileMatrix(top, 0, 0, 1 / EXTENT, 1))).toBe(true);
    expect(isTileVisible(tileMatrix(top, 2, 0, 1 / EXTENT, 1))).toBe(false);
    expect(isTileVisible(tileMatrix(top, 0, -2, 1 / EXTENT, 1))).toBe(false);
  });
});
