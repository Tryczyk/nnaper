import { createCameraFollow } from '../camera-follow.js';

const ZOOM = 19.2;
const PITCH = 68;

/** Lot kamerą za autobusem albo tramwajem, z paskiem u dołu ekranu do zakończenia. */
export function createVehicleFollow(map, vehicles) {
  let key = null;
  let bar = null;
  let limits = null;

  /** Lot potrzebuje bliższej kamery niż zwykła mapa. */
  function raiseLimits() {
    if (limits) return;
    limits = { zoom: map.getMaxZoom(), pitch: map.getMaxPitch() };
    map.setMaxZoom(Math.max(limits.zoom, ZOOM + 0.5));
    map.setMaxPitch(Math.max(limits.pitch, PITCH));
    map.on('moveend', restoreLimits);
  }

  // Limity wracają dopiero, gdy kamera sama się w nich zmieści: wcześniej mapa skoczyłaby pod palcem.
  function restoreLimits() {
    if (follow.isActive() || map.getZoom() > limits.zoom) return;
    if (map.getPitch() > limits.pitch) {
      map.easeTo({ pitch: limits.pitch, duration: 300 });
      return;
    }
    map.off('moveend', restoreLimits);
    map.setMaxZoom(limits.zoom);
    map.setMaxPitch(limits.pitch);
    limits = null;
  }

  const follow = createCameraFollow(map, {
    arriveMs: 2200,
    legMs: () => 1000,
    // Żeby warstwy na żywo nie pobierały danych po każdym odcinku lotu.
    eventData: { nnaperFollow: true },
    cameraIn(ms) {
      const at = vehicles.locate(key, ms);
      return at && { center: at.lngLat, bearing: at.bearing, pitch: PITCH, zoom: ZOOM };
    },
    onChange() {
      if (follow.isActive()) return;
      key = null;
      vehicles.highlight(null);
      bar?.remove();
      bar = null;
    }
  });

  function describe() {
    const at = key && vehicles.locate(key);
    if (!at || !bar) return;
    const { route, headsign, vehicle_kind: kind } = at.props;
    const text = `${kind || 'Pojazd'} ${route || ''}${headsign ? ` → ${headsign}` : ''} · ${at.speedKmh < 2 ? 'stoi' : `${Math.round(at.speedKmh)} km/h`}`;
    if (bar.firstChild.textContent !== text) bar.firstChild.textContent = text;
  }

  vehicles.onActiveChange((on) => { if (!on) follow.stop(); });
  setInterval(describe, 1000);

  return {
    isFollowing: (k) => follow.isActive() && key === k,
    stop: () => follow.stop(),
    start(next) {
      follow.stop();
      if (!vehicles.locate(next)) return false;
      key = next;
      vehicles.highlight(key);
      bar = document.createElement('div');
      bar.className = 'vehicle-follow';
      const label = document.createElement('span');
      const end = document.createElement('button');
      end.type = 'button';
      end.textContent = 'Zakończ lot';
      end.addEventListener('click', () => {
        follow.stop();
        map.easeTo({ zoom: 17, pitch: 55, duration: 900 });
      });
      bar.append(label, end);
      map.getContainer().append(bar);
      raiseLimits();
      follow.start();
      describe();
      return follow.isActive();
    }
  };
}
