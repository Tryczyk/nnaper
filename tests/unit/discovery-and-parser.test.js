import { describe, expect, it } from 'vitest';
import {
  clampPercent,
  formatDistance,
  formatPercent,
  isValidBbox,
  isValidCentroid,
  renderIndexingBanner,
  renderResultRow
} from '../../web/src/features/discovery/discovery-ui.js';
import {
  buildNmeaFilterParams,
  classifyFileBatchType,
  detectMatchingPreset,
  FILTER_PRESETS
} from '../../web/src/features/parser/nmea-filters.js';

describe('discovery/discovery-ui', () => {
  it('clamps and formats percentages and distances', () => {
    expect(clampPercent(-5)).toBe(0);
    expect(clampPercent(150)).toBe(100);
    expect(formatPercent(42.346)).toBe('42.35%');
    expect(formatDistance(850)).toBe('850 m');
    expect(formatDistance(2450)).toBe('2.45 km');
  });

  it('validates bboxes and centroids', () => {
    expect(isValidBbox([18.5, 54.3, 18.7, 54.4])).toBe(true);
    expect(isValidBbox([0, 0, 0, 0])).toBe(false);
    expect(isValidCentroid({ lon: 18.6, lat: 54.35 })).toBe(true);
    expect(isValidCentroid({ lon: 200, lat: 54.35 })).toBe(false);
  });

  it('escapes unit names in rendered rows and emits no inline onerror', () => {
    const html = renderResultRow({
      unit_id: 1,
      level: 'city',
      name: '<script>alert(1)</script>',
      coverage_pct: 50,
      covered_meters: 1000,
      total_meters: 2000,
      flag_url: 'https://upload.wikimedia.org/flag.svg'
    });
    expect(html).not.toContain('<script>');
    expect(html).not.toContain('onerror=');
    expect(html).toContain('&lt;script&gt;');
  });

  it('shows indexing banner when dataset indexing is in progress', () => {
    const el = document.createElement('div');
    renderIndexingBanner(el, { indexing_in_progress: true });
    expect(el.style.display).toBe('flex');
    expect(el.textContent).toContain('indeksowanie');
    renderIndexingBanner(el, { indexing_in_progress: false });
    expect(el.style.display).toBe('none');
  });
});

describe('parser/nmea-filters', () => {
  it('detects matching presets and serializes URL params', () => {
    expect(detectMatchingPreset(FILTER_PRESETS.recommended)).toBe('recommended');
    expect(detectMatchingPreset(FILTER_PRESETS.aviation)).toBe('aviation');
    expect(detectMatchingPreset({ ...FILTER_PRESETS.recommended, max_speed_kmh: 999 })).toBe('custom');

    const params = buildNmeaFilterParams(FILTER_PRESETS.strict);
    expect(params.get('min_satellites')).toBe('6');
    expect(params.get('max_hdop')).toBe('2.5');
  });

  it('classifies homogeneous and mixed file batches accurately', () => {
    expect(classifyFileBatchType(['a.nmea', 'b.txt', 'c.log'])).toMatchObject({ ok: true, kind: 'nmea' });
    expect(classifyFileBatchType(['a.csv'])).toMatchObject({ ok: true, kind: 'csv' });
    expect(classifyFileBatchType(['a.gpx'])).toMatchObject({ ok: true, kind: 'gpx' });
    expect(classifyFileBatchType(['a.nmea', 'b.csv']).ok).toBe(false);
  });
});
