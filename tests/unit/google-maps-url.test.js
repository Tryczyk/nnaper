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
});
