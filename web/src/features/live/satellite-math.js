import {
  degreesLat, degreesLong, degreesToRadians, eciToEcf, eciToGeodetic, ecfToLookAngles, gstime, jday,
  json2satrec, propagate, radiansToDegrees, sunPos
} from 'satellite.js';

const KM_PER_AU = 149597870.7;
const EARTH_RADIUS_KM = 6378;
const STEP_MS = 20_000;
const MIN_ELEVATION = 10; // niżej zasłaniają domy i drzewa
const DARK_SUN_ELEVATION = -6;

export const SPACE_STATIONS = { 25544: 'ISS', 48274: 'Tiangong' };

export function satelliteName(omm) {
  const station = SPACE_STATIONS[omm.NORAD_CAT_ID];
  if (station) return station;
  const name = String(omm.OBJECT_NAME || omm.NORAD_CAT_ID);
  return /\bR\/B\b/.test(name) ? `Człon rakiety ${name.replace(/\s*R\/B.*/, '')}` : name;
}

export function parseSatellites(list) {
  return (Array.isArray(list) ? list : []).flatMap((omm) => {
    try {
      const rec = json2satrec(omm);
      return rec.error ? [] : [{ id: omm.NORAD_CAT_ID, name: satelliteName(omm), station: Boolean(SPACE_STATIONS[omm.NORAD_CAT_ID]), rec }];
    } catch {
      return [];
    }
  });
}

/** Punkt na Ziemi pod satelitą, wysokość i prędkość; null, gdy orbity nie da się policzyć. */
export function positionAt(rec, date) {
  const pv = propagate(rec, date);
  if (!pv?.position) return null;
  const geo = eciToGeodetic(pv.position, gstime(date));
  const lat = degreesLat(geo.latitude);
  const lon = degreesLong(geo.longitude);
  if (!Number.isFinite(lat) || !Number.isFinite(lon)) return null;
  const { x, y, z } = pv.velocity;
  return { lat, lon, altitudeKm: geo.height, speedKmh: Math.hypot(x, y, z) * 3600 };
}

function toGlobe(eci, gmst) {
  const { x, y, z } = eciToEcf(eci, gmst);
  return [y / EARTH_RADIUS_KM, z / EARTH_RADIUS_KM, x / EARTH_RADIUS_KM];
}

/** Miejsce w przestrzeni w promieniach Ziemi, w układzie globu mapy (y: biegun północny, z: 0°E). */
export function spacePosition(rec, date) {
  const pos = propagate(rec, date)?.position;
  return pos && Number.isFinite(pos.x) ? toGlobe(pos, gstime(date)) : null;
}

/** Jedno pełne okrążenie jako zamknięta orbita, widziana w chwili `date`. */
export function orbitRing(rec, date, steps) {
  const periodMs = ((2 * Math.PI) / rec.no) * 60_000;
  const gmst = gstime(date);
  const ring = [];
  for (let i = 0; i <= steps; i++) {
    const pos = propagate(rec, new Date(date.getTime() + (i / steps) * periodMs))?.position;
    if (pos && Number.isFinite(pos.x)) ring.push(toGlobe(pos, gmst));
  }
  return ring;
}

/** Ślad na Ziemi jako MultiLineString, przerwany na 180. południku. */
export function groundTrack(rec, date, { beforeMin = 10, afterMin = 95 } = {}) {
  const lines = [[]];
  let prev = null;
  for (let m = -beforeMin; m <= afterMin; m++) {
    const p = positionAt(rec, new Date(date.getTime() + m * 60_000));
    if (!p) continue;
    if (prev !== null && Math.abs(p.lon - prev) > 180) lines.push([]);
    lines.at(-1).push([p.lon, p.lat]);
    prev = p.lon;
  }
  return { type: 'MultiLineString', coordinates: lines.filter((l) => l.length > 1) };
}

function sunEci(date) {
  const [x, y, z] = sunPos(jday(date)).rsun;
  return { x: x * KM_PER_AU, y: y * KM_PER_AU, z: z * KM_PER_AU };
}

/** Cień Ziemi jako walec: półcień trwa dla niskich orbit kilka sekund, więc go pomijamy. */
function inEarthShadow(sun, sat) {
  const along = (sat.x * sun.x + sat.y * sun.y + sat.z * sun.z) / Math.hypot(sun.x, sun.y, sun.z);
  return along < 0 && Math.hypot(sat.x, sat.y, sat.z) ** 2 - along ** 2 < EARTH_RADIUS_KM ** 2;
}

function look(observer, eci, gmst) {
  const a = ecfToLookAngles(observer, eciToEcf(eci, gmst));
  return { elevation: radiansToDegrees(a.elevation), azimuth: (radiansToDegrees(a.azimuth) + 360) % 360 };
}

/**
 * Przeloty co najmniej 10° nad horyzontem. `visibleFrom` jest ustawione, gdy satelitę widać gołym okiem:
 * oświetla go Słońce, a u obserwatora jest ciemno.
 */
export function findPasses(rec, { lat, lon }, from, hours = 48) {
  const observer = { latitude: degreesToRadians(lat), longitude: degreesToRadians(lon), height: 0.1 };
  const passes = [];
  let cur = null;
  const end = from.getTime() + hours * 3_600_000;
  for (let t = from.getTime(); t <= end; t += STEP_MS) {
    const date = new Date(t);
    const pos = propagate(rec, date)?.position;
    if (!pos) break;
    const gmst = gstime(date);
    const { elevation, azimuth } = look(observer, pos, gmst);
    if (elevation < MIN_ELEVATION) {
      if (cur) passes.push(cur);
      cur = null;
      continue;
    }
    cur ??= { start: date, startAzimuth: azimuth, maxElevation: 0, visibleFrom: null, visibleTo: null };
    cur.end = date;
    cur.endAzimuth = azimuth;
    if (elevation > cur.maxElevation) Object.assign(cur, { maxElevation: elevation, maxAt: date });
    const sun = sunEci(date);
    if (look(observer, sun, gmst).elevation < DARK_SUN_ELEVATION && !inEarthShadow(sun, pos)) {
      cur.visibleFrom ??= date;
      cur.visibleTo = date;
    }
  }
  if (cur) passes.push(cur);
  return passes;
}
