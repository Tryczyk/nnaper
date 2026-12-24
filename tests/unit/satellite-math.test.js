import { describe, expect, it } from 'vitest';
import { findPasses, groundTrack, parseSatellites, positionAt, satelliteName } from '../../web/src/features/live/satellite-math.js';
import { lightningFrames, lightningTileUrl } from '../../web/src/features/live/live-lightning.js';

const ISS = {
  OBJECT_NAME: 'ISS (ZARYA)', OBJECT_ID: '1998-067A', EPOCH: '2026-06-21T12:00:00.000000', MEAN_MOTION: 15.49, ECCENTRICITY: 0.0005,
  INCLINATION: 51.63, RA_OF_ASC_NODE: 180, ARG_OF_PERICENTER: 90, MEAN_ANOMALY: 10, EPHEMERIS_TYPE: 0, CLASSIFICATION_TYPE: 'U',
  NORAD_CAT_ID: 25544, ELEMENT_SET_NO: 999, REV_AT_EPOCH: 1, BSTAR: 0.0001, MEAN_MOTION_DOT: 0.0001, MEAN_MOTION_DDOT: 0
};
const at = new Date('2026-06-21T12:00:00Z');

describe('live/satellite-math', () => {
  it('names stations and rocket bodies, and skips broken entries', () => {
    expect(satelliteName(ISS)).toBe('ISS');
    expect(satelliteName({ OBJECT_NAME: 'SL-16 R/B', NORAD_CAT_ID: 1 })).toBe('Człon rakiety SL-16');
    expect(parseSatellites([ISS, null, {}])).toHaveLength(1);
  });

  it('puts the ISS on a plausible orbit', () => {
    const [{ rec }] = parseSatellites([ISS]);
    const p = positionAt(rec, at);
    expect(p.altitudeKm).toBeGreaterThan(380);
    expect(p.altitudeKm).toBeLessThan(450);
    expect(p.speedKmh).toBeGreaterThan(27000);
    expect(p.speedKmh).toBeLessThan(28500);
    for (const line of groundTrack(rec, at).coordinates) {
      for (let i = 1; i < line.length; i++) expect(Math.abs(line[i][0] - line[i - 1][0])).toBeLessThan(180);
    }
  });

  it('finds passes: a few minutes long, above 10 degrees, visible only in the dark', () => {
    const [{ rec }] = parseSatellites([ISS]);
    const passes = findPasses(rec, { lat: 54.35, lon: 18.65 }, at, 48);
    expect(passes.length).toBeGreaterThan(4);
    for (const p of passes) {
      expect(p.maxElevation).toBeGreaterThanOrEqual(10);
      expect(p.end - p.start).toBeLessThan(8 * 60_000);
      if (p.visibleFrom) expect([20, 21, 22, 23, 0, 1, 2]).toContain(p.visibleFrom.getUTCHours());
    }
    expect(passes.some((p) => p.visibleFrom)).toBe(true);
  });
});

describe('live/lightning', () => {
  it('asks for published five-minute frames, the newest one strongest', () => {
    const frames = lightningFrames(Date.UTC(2026, 6, 1, 12, 7, 30));
    expect(frames.map((f) => f.time.toISOString())).toEqual(['2026-07-01T11:50:00.000Z', '2026-07-01T11:45:00.000Z', '2026-07-01T11:40:00.000Z']);
    expect(frames[0].opacity).toBeGreaterThan(frames[2].opacity);
    expect(lightningTileUrl(frames[0].time)).toContain('&bbox={bbox-epsg-3857}');
  });
});
