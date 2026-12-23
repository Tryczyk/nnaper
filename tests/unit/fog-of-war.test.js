import { describe, it, expect, vi, beforeEach } from 'vitest';

vi.mock('../../web/src/features/auth/session.js', () => ({
  getActiveProfileId: vi.fn(() => 'prof-1'),
  isAuthenticated: vi.fn(() => true)
}));

vi.mock('../../web/src/core/api.js', () => ({
  absoluteApiUrl: (p) => `http://localhost:8080${p}`,
  apiJson: vi.fn(async () => ({
    total_area_km2: 12.5,
    route_area_km2: 8.2,
    enclosed_area_km2: 4.3
  }))
}));

import { createFogOfWarController } from '../../web/src/map/fog-of-war.js';

function createMockMap() {
  const sources = new Map();
  const layers = new Map();
  return {
    sources,
    layers,
    getSource: (id) => sources.get(id),
    addSource: (id, def) => sources.set(id, { ...def, setTiles: vi.fn() }),
    removeSource: (id) => sources.delete(id),
    getLayer: (id) => layers.get(id),
    addLayer: (def) => layers.set(def.id, { ...def, layout: { visibility: 'visible' } }),
    removeLayer: (id) => layers.delete(id),
    setLayoutProperty: (id, prop, val) => {
      const l = layers.get(id);
      if (l) l.layout[prop] = val;
    }
  };
}

describe('createFogOfWarController (MVT 25m discovery)', () => {
  beforeEach(() => {
    document.body.innerHTML = `
      <button id="btn-toggle-fog"></button>
      <div id="fog-discovery-stats" style="display:none"></div>
    `;
  });

  it('adds vector MVT source and fill/edge layers and falls back to days=all when >360 days selected', async () => {
    const map = createMockMap();
    const manyDays = Array.from({ length: 400 }, (_, i) => `2025-01-${String((i % 28) + 1).padStart(2, '0')}`);
    const ctrl = createFogOfWarController(map, { getActiveSelectedDays: () => manyDays });

    ctrl.toggle(true);
    expect(ctrl.isActive()).toBe(true);
    const src = map.getSource('nnaper-fog-source');
    expect(src?.type).toBe('vector');
    expect(src.tiles[0]).toContain('/api/fog/tiles/{z}/{x}/{y}.pbf');
    expect(src.tiles[0]).toContain('days=all');
    expect(map.getLayer('nnaper-fog-fill-layer')?.type).toBe('fill');
    expect(map.getLayer('nnaper-fog-edge-layer')?.type).toBe('line');

    await Promise.resolve();
    await Promise.resolve();
    expect(document.getElementById('fog-discovery-stats').textContent).toContain('12.50 km²');

    ctrl.toggle(false);
    expect(map.getLayer('nnaper-fog-fill-layer').layout.visibility).toBe('none');
    expect(document.getElementById('fog-discovery-stats').style.display).toBe('none');
  });
});
