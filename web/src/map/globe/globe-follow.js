import { mapTime } from '../map-time.js';

const ARRIVE_MS = 3200;
const FOLLOW_PITCH = 58;
// Promień globu na ekranie w pikselach: stacja jest blisko, a krzywizna Ziemi nadal widoczna.
const GLOBE_RADIUS = 1900;
/** Odcinki lotu: w przyspieszeniu krótsze, bo prosta na mapie szybciej odbiega od orbity. */
const legMs = () => (mapTime.rate() > 1 ? 3000 : 10_000);

const linear = (t) => t;
const smooth = (t) => t * t * (3 - 2 * t);

export function courseBetween(a, b) {
  const rad = Math.PI / 180;
  const dLon = (b.lon - a.lon) * rad;
  const y = Math.sin(dLon) * Math.cos(b.lat * rad);
  const x = Math.cos(a.lat * rad) * Math.sin(b.lat * rad) - Math.sin(a.lat * rad) * Math.cos(b.lat * rad) * Math.cos(dLon);
  return (Math.atan2(y, x) / rad + 360) % 360;
}

/** Zbliżenie, przy którym glob ma zawsze tę samą wielkość, niezależnie od szerokości geograficznej. */
export const followZoom = (lat) => Math.log2((GLOBE_RADIUS * 2 * Math.PI * Math.cos((lat * Math.PI) / 180)) / 512);

/** Kamera lecąca za satelitą. Ruch mapy przez użytkownika kończy lot. */
export function createGlobeFollow(map, { positionAt, onChange }) {
  let active = false;
  let leg = 0;

  function fly(duration, easing) {
    const id = ++leg;
    const at = mapTime.now().getTime() + duration * mapTime.rate();
    const p = positionAt(new Date(at));
    const ahead = positionAt(new Date(at + 20_000));
    if (!p || !ahead) {
      stop();
      return;
    }
    // Najkrótsza droga także przez 180. południk.
    const from = map.getCenter().lng;
    const lng = from + ((((p.lon - from + 180) % 360) + 360) % 360) - 180;
    map.easeTo({ center: [lng, p.lat], zoom: followZoom(p.lat), bearing: courseBetween(p, ahead), pitch: FOLLOW_PITCH, duration, easing, essential: true });
    const until = performance.now() + duration;
    map.once('moveend', () => {
      if (!active || id !== leg) return;
      // Ruch skończony przed czasem przerwał użytkownik: kolejny odcinek wyrwałby mu mapę spod palca.
      if (performance.now() < until - 100) stop();
      else fly(legMs(), linear);
    });
  }

  // Zdarzenie z palca, myszy lub klawiatury ma `originalEvent`, a ruch kamery z programu nie.
  function onUserMove(e) {
    if (e.originalEvent) stop();
  }

  function stop() {
    if (!active) return;
    active = false;
    leg++;
    map.off('movestart', onUserMove);
    map.off('dragstart', onUserMove);
    map.off('wheel', onUserMove);
    onChange();
  }

  return {
    isActive: () => active,

    start() {
      if (active) return;
      active = true;
      fly(ARRIVE_MS, smooth);
      if (!active) return;
      map.on('movestart', onUserMove);
      map.on('dragstart', onUserMove);
      map.on('wheel', onUserMove);
      onChange();
    },

    /** Po zmianie tempa zegara kamera musi od razu przejść na nową prędkość. */
    restartLeg() {
      if (active) fly(legMs(), linear);
    },

    stop
  };
}
