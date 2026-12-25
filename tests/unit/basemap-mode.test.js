import { beforeEach, describe, expect, it } from 'vitest';
import { mergeLayerStyle, resetLayerStyle, savedLayerStyle } from '../../web/src/map/basemap-state.js';
import { applyStyleDiff, placeGroundLayers } from '../../web/src/map/basemap-mode.js';
import { SATELLITE_LAYER_ID } from '../../web/src/map/basemap-theme.js';
import { buildMapStyle } from '../../web/src/map/layers.js';

/** Minimalna mapa: pamięta style warstw i ich kolejność, a tyle wystarcza do porównań. */
function fakeMap(style) {
  const layers = structuredClone(style.layers);
  const find = (id) => layers.find((l) => l.id === id);
  const set = (kind) => (id, key, value) => {
    const l = find(id);
    l[kind] ||= {};
    if (value === null) delete l[kind][key];
    else l[kind][key] = value;
    calls.count++;
  };
  const calls = { count: 0 };
  return {
    layers,
    calls,
    getLayer: find,
    getPaintProperty: (id, key) => find(id).paint?.[key],
    getLayoutProperty: (id, key) => find(id).layout?.[key],
    setPaintProperty: set('paint'),
    setLayoutProperty: set('layout'),
    setLayerZoomRange: (id, min, max) => {
      Object.assign(find(id), { minzoom: min, maxzoom: max });
      calls.count++;
    },
    moveLayer: (id, before) => {
      const [l] = layers.splice(layers.findIndex((x) => x.id === id), 1);
      layers.splice(layers.findIndex((x) => x.id === before), 0, l);
    }
  };
}

const paintOf = (layers) => Object.fromEntries(layers.map((l) => [l.id, { p: l.paint || {}, min: l.minzoom ?? 0, max: l.maxzoom ?? 24 }]));

describe('wygląd mapy', () => {
  beforeEach(() => localStorage.clear());

  it('ma te same warstwy w tej samej kolejności w każdym wyglądzie', () => {
    const ids = (mode) => buildMapStyle(mode).layers.map((l) => l.id);
    expect(ids('light')).toEqual(ids('satellite'));
    expect(ids('dark')).toEqual(ids('satellite'));
  });

  it('w planie jasnym i ciemnym nie pobiera zdjęć satelitarnych', () => {
    const visibility = (mode) => buildMapStyle(mode).layers.find((l) => l.id === SATELLITE_LAYER_ID).layout?.visibility;
    expect(visibility('satellite')).not.toBe('none');
    expect(visibility('light')).toBe('none');
    expect(visibility('dark')).toBe('none');
  });

  it.each([['light'], ['dark']])('po przełączeniu na %s i z powrotem satelita wygląda jak wcześniej', (mode) => {
    const map = fakeMap(buildMapStyle('satellite'));
    applyStyleDiff(map, buildMapStyle(mode));
    const expected = buildMapStyle(mode).layers;
    for (const l of expected) for (const [k, v] of Object.entries(l.paint || {})) expect(map.getPaintProperty(l.id, k)).toEqual(v);
    applyStyleDiff(map, buildMapStyle('satellite'), buildMapStyle(mode));
    const original = paintOf(buildMapStyle('satellite').layers);
    const now = paintOf(map.layers);
    for (const [id, o] of Object.entries(original)) {
      expect(now[id].min).toBe(o.min);
      expect(now[id].max).toBe(o.max);
      expect(now[id].p).toMatchObject(o.p);
      // Właściwość dodana przez plan nie może zostać na zdjęciach satelitarnych.
      expect([id, Object.keys(now[id].p).filter((k) => !(k in o.p))]).toEqual([id, []]);
    }
  });

  it('nie dotyka mapy, gdy wygląd się nie zmienił', () => {
    const map = fakeMap(buildMapStyle('dark'));
    applyStyleDiff(map, buildMapStyle('dark'));
    expect(map.calls.count).toBe(0);
  });

  it('chowa napisy z ziemi pod miastem 3D i odkłada je na miejsce', () => {
    const style = buildMapStyle('light');
    const map = fakeMap(style);
    const before = map.layers.map((l) => l.id);
    placeGroundLayers(map, style, 'Budynki/Bryły 3D', true);
    const at = (id) => map.layers.findIndex((l) => l.id === id);
    expect(at('Granice i Etykiety/Nazwy ulic')).toBeLessThan(at('Budynki/Bryły 3D'));
    expect(at('Granice i Etykiety/Miasta')).toBeGreaterThan(at('Budynki/Bryły 3D'));
    placeGroundLayers(map, style, 'Budynki/Bryły 3D', false);
    expect(map.layers.map((l) => l.id)).toEqual(before);
  });
});

describe('własne style dla każdego wyglądu', () => {
  const road = 'Drogi/Szybkiego ruchu/Autostrady';

  it('kolor z satelity nie przechodzi na plan, a widoczność tak', () => {
    const saved = { color: '#ff0000', visibility: 'none' };
    expect(savedLayerStyle(saved, road, 'dark')).toEqual({ visibility: 'none' });
    expect(savedLayerStyle(saved, road, 'satellite')).toBe(saved);
    expect(savedLayerStyle(saved, 'nnaper-fog-fill-layer', 'dark')).toBe(saved);
  });

  it('zapisuje i zeruje tylko bieżący wygląd', () => {
    const a = mergeLayerStyle({ color: '#ff0000' }, road, { color: '#00ff00', visibility: 'visible' }, 'light');
    expect(a).toEqual({ color: '#ff0000', visibility: 'visible', light: { color: '#00ff00' } });
    expect(resetLayerStyle(a, road, 'light')).toEqual({ color: '#ff0000', visibility: 'visible' });
    expect(resetLayerStyle(a, road, 'satellite')).toEqual({ light: { color: '#00ff00' } });
    expect(resetLayerStyle({ color: '#1' }, 'nnaper-fog-fill-layer', 'dark')).toBeNull();
  });
});
