import { describe, expect, it } from 'vitest';
import { buildShareGeoJson, extractShareToken } from '../../web/src/features/auth/share-viewer.js';
import { buildPrivacyAndShareSectionsHtml } from '../../web/src/features/auth/privacy-share-ui.js';

describe('share viewer helpers', () => {
  it('extracts ?share= token and ignores ?token= query param', () => {
    expect(extractShareToken('?share=abc123XYZ')).toBe('abc123XYZ');
    expect(extractShareToken('?token=secret123&foo=bar')).toBe('');
    expect(extractShareToken('')).toBe('');
  });

  it('builds GeoJSON LineString features from valid segments only', () => {
    const fc = buildShareGeoJson([
      [[14.5, 53.4], [14.51, 53.41]],
      [[14.52, 53.42]], // single-point segment filtered out
      null
    ]);
    expect(fc.type).toBe('FeatureCollection');
    expect(fc.features).toHaveLength(1);
    expect(fc.features[0].geometry.type).toBe('LineString');
    expect(fc.features[0].geometry.coordinates).toHaveLength(2);
  });

  it('renders settings sections markup with privacy zones and share controls', () => {
    const html = buildPrivacyAndShareSectionsHtml();
    expect(html).toContain('settings-privacy-zones-section');
    expect(html).toContain('settings-share-links-section');
    expect(html).toContain('btn-add-privacy-zone');
    expect(html).toContain('btn-create-share-link');
  });
});
