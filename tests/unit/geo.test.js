import { describe, expect, it } from 'vitest';
import {
  createBoundedMap,
  escapeXml,
  formatCoord,
  formatLatLon,
  haversineKm,
  haversineMeters,
  sanitizeCsvCell,
  sanitizeDatesTree
} from '../../web/src/core/geo.js';

describe('core/geo', () => {
  it('computes haversine distance accurately', () => {
    const dGdanskGdynia = haversineKm(54.352, 18.6466, 54.5189, 18.5305);
    expect(dGdanskGdynia).toBeGreaterThan(19);
    expect(dGdanskGdynia).toBeLessThan(21);
    expect(haversineMeters(54.352, 18.6466, 54.352, 18.6466)).toBe(0);
  });

  it('formats global coordinates with N/S and E/W hemispheres', () => {
    expect(formatCoord(54.352, true, 4)).toBe('54.3520°N');
    expect(formatCoord(-33.8688, true, 4)).toBe('33.8688°S');
    expect(formatCoord(18.6466, false, 4)).toBe('18.6466°E');
    expect(formatCoord(-74.006, false, 4)).toBe('74.0060°W');
    expect(formatCoord(Number.NaN, true)).toBe('--');
    expect(formatLatLon(-33.8688, 151.2093, 2)).toBe('33.87°S, 151.21°E');
  });

  it('sanitizes dates tree strictly', () => {
    const clean = sanitizeDatesTree({
      '2026': { '05': ['10', 'bad', '01'], '99': ['01'] },
      badYear: { '01': ['01'] }
    });
    expect(clean).toEqual({ '2026': { '05': ['10', '01'] } });
  });

  it('escapes XML and prevents CSV formula injection while keeping pure numbers', () => {
    expect(escapeXml('<tag attr="x">&\'')).toBe('&lt;tag attr=&quot;x&quot;&gt;&amp;&apos;');
    expect(sanitizeCsvCell('=CMD()')).toBe("'=CMD()");
    expect(sanitizeCsvCell('+1+2')).toBe("'+1+2");
    expect(sanitizeCsvCell('-CMD()')).toBe("'-CMD()");
    expect(sanitizeCsvCell('-5')).toBe('-5');
    expect(sanitizeCsvCell('@SUM(A1)')).toBe("'@SUM(A1)");
    expect(sanitizeCsvCell('normal, "quoted"')).toBe('"normal, ""quoted"""');
  });

  it('evicts oldest keys in bounded map', () => {
    const map = createBoundedMap(2);
    map.set('a', 1);
    map.set('b', 2);
    map.set('c', 3);
    expect(map.size).toBe(2);
    expect(map.has('a')).toBe(false);
    expect(map.get('b')).toBe(2);
    expect(map.get('c')).toBe(3);
  });
});
