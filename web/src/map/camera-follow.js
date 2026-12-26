const linear = (t) => t;
const smooth = (t) => t * t * (3 - 2 * t);

/**
 * Kamera lecąca za czymś, co się rusza. Ruch mapy przez użytkownika kończy lot.
 * @param {{cameraIn: (ms: number) => object | null, arriveMs: number, legMs: () => number, onChange: () => void, eventData?: object}} options
 *   `cameraIn` podaje ustawienie kamery za `ms` milisekund, a null kończy lot
 */
export function createCameraFollow(map, { cameraIn, arriveMs, legMs, onChange, eventData }) {
  let active = false;
  let leg = 0;

  function fly(duration, easing) {
    const id = ++leg;
    const camera = cameraIn(duration);
    if (!camera) {
      stop();
      return;
    }
    // Najkrótsza droga także przez 180. południk.
    const from = map.getCenter().lng;
    const [lng, lat] = camera.center;
    const center = [from + ((((lng - from + 180) % 360) + 360) % 360) - 180, lat];
    map.easeTo({ ...camera, center, duration, easing, essential: true }, eventData);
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
      fly(arriveMs, smooth);
      if (!active) return;
      map.on('movestart', onUserMove);
      map.on('dragstart', onUserMove);
      map.on('wheel', onUserMove);
      onChange();
    },

    /** Po zmianie tempa kamera musi od razu przejść na nową prędkość. */
    restartLeg() {
      if (active) fly(legMs(), linear);
    },

    stop
  };
}
