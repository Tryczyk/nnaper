import fs from 'node:fs';
import path from 'node:path';
import { describe, it, expect } from 'vitest';
import { buildMapStyle } from '../../web/src/map/layers.js';

const EXPECTED_STACKS = ['Overpass Regular', 'Overpass SemiBold', 'Overpass Bold'];

describe('MapLibre self-hosted Overpass glyphs and label style (z10-z16)', () => {
  it('uses local /glyphs/ endpoint without fonts.openmaptiles.org or YG Droge', () => {
    const style = buildMapStyle();
    expect(style.glyphs).toContain('/glyphs/{fontstack}/{range}.pbf');
    expect(style.glyphs).not.toContain('openmaptiles');

    const symbolLayersWithText = style.layers.filter(
      (layer) => layer.type === 'symbol' && layer.layout?.['text-font']
    );
    expect(symbolLayersWithText.length).toBeGreaterThanOrEqual(3);

    for (const layer of symbolLayersWithText) {
      const fonts = layer.layout['text-font'];
      expect(Array.isArray(fonts)).toBe(true);
      for (const fontName of fonts) {
        expect(fontName).not.toContain('YG Droge');
        expect(EXPECTED_STACKS).toContain(fontName);
      }
      expect(layer.paint['text-halo-width']).toBeGreaterThanOrEqual(2.2);
    }
  });

  it('ships all 256 SDF PBF ranges including 0-255, 256-511 and 8192-8447 for every Overpass weight', () => {
    const glyphsRoot = path.resolve(process.cwd(), 'glyphs');
    for (const stack of EXPECTED_STACKS) {
      const stackDir = path.join(glyphsRoot, stack);
      expect(fs.existsSync(stackDir)).toBe(true);
      const files = fs.readdirSync(stackDir).filter((f) => f.endsWith('.pbf'));
      expect(files.length).toBe(256);

      for (const criticalRange of ['0-255.pbf', '256-511.pbf', '8192-8447.pbf']) {
        const rangePath = path.join(stackDir, criticalRange);
        expect(fs.existsSync(rangePath)).toBe(true);
        const stat = fs.statSync(rangePath);
        expect(stat.size).toBeGreaterThan(20000);
      }
    }
  });
});
