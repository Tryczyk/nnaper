import { createCameraFollow } from '../camera-follow.js';
import { mapTime } from '../map-time.js';

const FOLLOW_PITCH = 58;
// Promień globu na ekranie w pikselach: stacja jest blisko, a krzywizna Ziemi nadal widoczna.
const GLOBE_RADIUS = 1900;

export function courseBetween(a, b) {
  const rad = Math.PI / 180;
  const dLon = (b.lon - a.lon) * rad;
  const y = Math.sin(dLon) * Math.cos(b.lat * rad);
  const x = Math.cos(a.lat * rad) * Math.sin(b.lat * rad) - Math.sin(a.lat * rad) * Math.cos(b.lat * rad) * Math.cos(dLon);
  return (Math.atan2(y, x) / rad + 360) % 360;
}

/** Zbliżenie, przy którym glob ma zawsze tę samą wielkość, niezależnie od szerokości geograficznej. */
export const followZoom = (lat) => Math.log2((GLOBE_RADIUS * 2 * Math.PI * Math.cos((lat * Math.PI) / 180)) / 512);

/** Kamera lecąca za satelitą według zegara mapy. */
export function createGlobeFollow(map, { positionAt, onChange }) {
  return createCameraFollow(map, {
    arriveMs: 3200,
    // W przyspieszeniu odcinki są krótsze, bo prosta na mapie szybciej odbiega od orbity.
    legMs: () => (mapTime.rate() > 1 ? 3000 : 10_000),
    onChange,
    cameraIn(ms) {
      const at = mapTime.now().getTime() + ms * mapTime.rate();
      const p = positionAt(new Date(at));
      const ahead = positionAt(new Date(at + 20_000));
      return p && ahead && { center: [p.lon, p.lat], zoom: followZoom(p.lat), bearing: courseBetween(p, ahead), pitch: FOLLOW_PITCH };
    }
  });
}
