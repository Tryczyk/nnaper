import { describe, expect, it } from 'vitest';
import {
  computePolygonAreaSqMeters,
  computePolylineDistanceMeters,
  createBoundedMap,
  escapeXml,
  formatAreaPL,
  formatCoord,
  formatDistancePL,
  formatLatLon,
  formatMapHash,
  haversineKm,
  haversineMeters,
  parseMapHash,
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

  it('computes polyline distance and spherical polygon area accurately', () => {
    const poly = [
      [18.6466, 54.352],
      [18.662, 54.352],
      [18.662, 54.361],
      [18.6466, 54.361]
    ];
    // ~1.0 km E-W x ~1.0 km N-S rectangle at 54.35N => ~1.0 km² = 1_000_000 m²
    const dist = computePolylineDistanceMeters(poly);
    expect(dist).toBeGreaterThan(2900);
    expect(dist).toBeLessThan(3100);

    const area = computePolygonAreaSqMeters(poly);
    expect(area).toBeGreaterThan(950000);
    expect(area).toBeLessThan(1050000);

    expect(computePolylineDistanceMeters([[18.6, 54.3]])).toBe(0);
    expect(computePolygonAreaSqMeters([[18.6, 54.3], [18.7, 54.3]])).toBe(0);
  });

  it('formats Polish distances and areas across scales', () => {
    expect(formatDistancePL(450)).toBe('450 m');
    expect(formatDistancePL(2450)).toBe('2,45 km');
    expect(formatDistancePL(42300)).toBe('42,3 km');
    expect(formatAreaPL(4250)).toBe('4250 m²');
    expect(formatAreaPL(35000)).toBe('3,50 ha');
    expect(formatAreaPL(2500000)).toBe('2,50 km²');
  });

  it('parses and formats URL map camera hashes with validation', () => {
    expect(parseMapHash('#13.50/54.35200/18.64660')).toEqual({
      zoom: 13.5,
      lat: 54.352,
      lng: 18.6466,
      bearing: 0,
      pitch: 0
    });
    expect(parseMapHash('#11.00/52.23/21.01/-30/45')).toEqual({
      zoom: 11,
      lat: 52.23,
      lng: 21.01,
      bearing: -30,
      pitch: 45
    });
    expect(parseMapHash('')).toBeNull();
    expect(parseMapHash('#invalid/54/18')).toBeNull();
    expect(parseMapHash('#99/54/18')).toBeNull();
    expect(parseMapHash('#10/95/18')).toBeNull();

    expect(formatMapHash({ zoom: 13, lat: 54.352, lng: 18.6466 })).toBe('#13.00/54.35200/18.64660');
    expect(formatMapHash({ zoom: 9.5, lat: 52.23, lng: 21.01, bearing: 45, pitch: 30 })).toBe('#9.50/52.2300/21.0100/45/30');
    expect(formatMapHash({ zoom: Number.NaN, lat: 54, lng: 18 })).toBe('');
  });
});
