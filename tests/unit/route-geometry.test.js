import { describe, expect, it } from 'vitest';
import {
  assignPointColor,
  buildPlannedRouteGpx,
  createCirclePolygon,
  inlineRoutePlaceLabel,
  normalizePointTypes,
  parseInlinePhotonFeature,
  ROUTE_SEGMENT_COLORS
} from '../../web/src/features/routing/route-geometry.js';

describe('routing/route-geometry', () => {
  it('creates closed avoid-zone circle polygon around coordinates', () => {
    const ring = createCirclePolygon(18.64, 54.35, 300, 12);
    expect(ring.length).toBe(13);
    expect(ring[0][0]).toBeCloseTo(ring[12][0], 6);
    expect(ring[0][1]).toBeCloseTo(ring[12][1], 6);
  });

  it('formats inline place labels and parses Photon features', () => {
    expect(inlineRoutePlaceLabel({ street: 'Długa', housenumber: '12', city: 'Gdańsk', country: 'Polska' }))
      .toBe('Długa 12, Gdańsk, Polska');
    const parsed = parseInlinePhotonFeature({
      geometry: { coordinates: [18.65, 54.35] },
      properties: { name: 'Ratusz', city: 'Gdańsk' }
    });
    expect(parsed.lon).toBe(18.65);
    expect(parsed.lat).toBe(54.35);
    expect(parsed.display_name).toContain('Gdańsk');
  });

  it('assigns distinct sequential colors and normalizes stop types', () => {
    const seq = { value: 0 };
    const p1 = { place: {} };
    const p2 = { place: {} };
    const p3 = { place: {} };
    const c1 = assignPointColor(p1, null, null, seq);
    const c2 = assignPointColor(p2, p1, null, seq);
    expect(c1).toBe(ROUTE_SEGMENT_COLORS[0]);
    expect(c2).not.toBe(c1);

    const list = [p1, p2, p3];
    normalizePointTypes(list);
    expect(list.map((p) => p.type)).toEqual(['start', 'stop', 'destination']);
  });

  it('serializes GPX document with waypoints and trackpoints', () => {
    const xml = buildPlannedRouteGpx({
      distanceKm: 12.4,
      durationMin: 18,
      stops: [{ lat: 54.35, lon: 18.64, name: 'Start & Co' }],
      points: [
        { lat: 54.35, lon: 18.64, timestamp: '2026-12-18T10:00:00Z' },
        { lat: 54.36, lon: 18.65, timestamp: '2026-12-18T10:05:00Z' }
      ]
    });
    expect(xml).toContain('<gpx version="1.1"');
    expect(xml).toContain('Start &amp; Co');
    expect(xml).toContain('<trkpt lat="54.350000" lon="18.640000">');
  });
});
