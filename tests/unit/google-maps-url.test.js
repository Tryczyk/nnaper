import { describe, expect, it } from 'vitest';
import {
  buildGoogleMapsRouteUrl,
  parseCoordPair,
  parseGoogleMapsRouteUrl
} from '../../web/src/features/routing/google-maps-url.js';

describe('routing/google-maps-url', () => {
  it('parses valid coordinate pairs and rejects out-of-range coordinates', () => {
    expect(parseCoordPair('54.3520, 18.6466')).toEqual({ lat: 54.352, lon: 18.6466 });
    expect(parseCoordPair('95.0, 18.0')).toBeNull();
    expect(parseCoordPair('abc, def')).toBeNull();
  });

  it('parses Google Maps /dir/ URL with path stops', () => {
    const stops = parseGoogleMapsRouteUrl(
      'https://www.google.com/maps/dir/54.352,18.6466/54.4416,18.5601/54.5189,18.5305/@54.43,18.58,11z'
    );
    expect(stops).toHaveLength(3);
    expect(stops[0].lat).toBeCloseTo(54.352, 3);
    expect(stops[2].lon).toBeCloseTo(18.5305, 3);
  });

  it('parses Google Maps query-based dir URL', () => {
    const stops = parseGoogleMapsRouteUrl(
      'https://www.google.com/maps/dir/?api=1&origin=54.352,18.6466&waypoints=54.4416,18.5601&destination=54.5189,18.5305'
    );
    expect(stops).toHaveLength(3);
  });

  it('builds a valid Google Maps directions URL for places', () => {
    const url = buildGoogleMapsRouteUrl([
      { lat: 54.352, lon: 18.6466 },
      { lat: 54.4416, lon: 18.5601 },
      { lat: 54.5189, lon: 18.5305 }
    ]);
    expect(url).toBe('https://www.google.com/maps/dir/54.352,18.6466/54.4416,18.5601/54.5189,18.5305');
  });

  it('injects road-snapped shaping waypoints from route polyline so Google Maps follows the exact detour', () => {
    // Detoured Gdynia -> Kartuzy -> Gdańsk polyline (>> 600m per leg)
    const poly = [
      [18.5305, 54.5189],
      [18.4200, 54.4600],
      [18.3000, 54.3900],
      [18.2000, 54.3340],
      [18.3500, 54.3400],
      [18.5000, 54.3480],
      [18.6466, 54.3520]
    ];
    const url = buildGoogleMapsRouteUrl(
      [
        { lat: 54.5189, lon: 18.5305 },
        { lat: 54.352, lon: 18.6466 }
      ],
      { coordinates: poly }
    );
    const parsed = parseGoogleMapsRouteUrl(url);
    expect(parsed.length).toBeGreaterThan(2);
    expect(parsed.length).toBeLessThanOrEqual(10);
    expect(parsed[0].lat).toBeCloseTo(54.5189, 3);
    expect(parsed[parsed.length - 1].lat).toBeCloseTo(54.352, 3);
    // Must include at least one western detour shaping point near Kartuzy (lon < 18.45)
    expect(parsed.some((p) => p.lon < 18.45)).toBe(true);
  });

  it('builds a Google Maps loop URL from a single-start recreational auto-route polyline', () => {
    const loop = [
      [18.6000, 54.3800],
      [18.6500, 54.4100],
      [18.6800, 54.3800],
      [18.6500, 54.3500],
      [18.6000, 54.3800]
    ];
    const url = buildGoogleMapsRouteUrl([{ lat: 54.38, lon: 18.6 }], { coordinates: loop });
    const parsed = parseGoogleMapsRouteUrl(url);
    expect(parsed.length).toBeGreaterThanOrEqual(4);
    expect(parsed[0].lat).toBeCloseTo(54.38, 3);
    expect(parsed[parsed.length - 1].lat).toBeCloseTo(54.38, 3);
  });

  it('builds a shaped Google Maps URL for an open (non-loop) recreational route', () => {
    const openPoly = [
      [18.6000, 54.3500],
      [18.5800, 54.3800],
      [18.5500, 54.4100],
      [18.5300, 54.4500],
      [18.5305, 54.5189]
    ];
    const url = buildGoogleMapsRouteUrl(
      [
        { lat: 54.35, lon: 18.6 },
        { lat: 54.5189, lon: 18.5305 }
      ],
      { coordinates: openPoly }
    );
    const parsed = parseGoogleMapsRouteUrl(url);
    expect(parsed.length).toBeGreaterThan(2);
    expect(parsed[0].lat).toBeCloseTo(54.35, 3);
    expect(parsed[parsed.length - 1].lat).toBeCloseTo(54.5189, 3);
  });
});
