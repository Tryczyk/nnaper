import { describe, expect, it } from 'vitest';
import {
  cleanAndSanitizeSpeeds,
  computeRouteStats,
  generateCsvString,
  generateGeoJsonString,
  generateGpxString,
  generateHtmlString,
  generateKmlString,
  safeJsonForScript,
  splitIntoContiguousSegments
} from '../../web/src/features/export/formatters.js';

const samplePoints = [
  { lat: 54.352, lon: 18.6466, speed_kmh: 50, altitude: 12, timestamp: '2026-05-10T10:00:00Z' },
  { lat: 54.353, lon: 18.6476, speed_kmh: 55, altitude: 13, timestamp: '2026-05-10T10:00:10Z' },
  { lat: 54.354, lon: 18.6486, speed_kmh: 60, altitude: 14, timestamp: '2026-05-10T10:00:20Z' }
];

describe('export/formatters', () => {
  it('escapes script breakout payloads in safeJsonForScript', () => {
    const out = safeJsonForScript({ title: '</script><script>alert(1)</script>' });
    expect(out).not.toContain('</script>');
    expect(out).toContain('\\u003c/script\\u003e');
  });

  it('generates valid GPX, CSV, GeoJSON, KML, and HTML safely', () => {
    const pts = cleanAndSanitizeSpeeds(samplePoints);
    const segs = splitIntoContiguousSegments(pts);
    const stats = computeRouteStats(pts, segs);

    expect(stats.totalDistanceKm).toBeGreaterThan(0.2);
    expect(stats.maxSpeedKmh).toBe(60);

    const gpx = generateGpxString(pts, segs, 'Test <Route> & "1"');
    expect(gpx).toContain('<gpx version="1.1"');
    expect(gpx).toContain('Test &lt;Route&gt; &amp; &quot;1&quot;');

    const csv = generateCsvString([{ ...pts[0], timestamp: '=HYPERLINK("evil")' }]);
    expect(csv).toContain("'=HYPERLINK");

    const geojson = JSON.parse(generateGeoJsonString(pts, segs, stats, 'Test'));
    expect(geojson.type).toBe('FeatureCollection');
    expect(geojson.features.length).toBeGreaterThan(0);

    const kml = generateKmlString(pts, segs, 'Test <KML>', {});
    expect(kml).toContain('<kml xmlns=');
    expect(kml).toContain('Test &lt;KML&gt;');

    const html = generateHtmlString(pts, segs, stats, '</script><img onerror=1>', 'Dzień', {});
    expect(html).not.toContain('</script><img');
    expect(html).toContain('leaflet@1.9.4');
  });
});
