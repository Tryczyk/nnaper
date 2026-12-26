import { globeFitZoom } from './globe-math.js';
import { createGlobeSatellites } from './globe-satellites.js';
import { createGlobeSkyLayer } from './globe-sky-layer.js';

const FLAT_MIN_ZOOM = 1;
// Na wąskim telefonie cała kula mieści się dopiero poniżej zbliżenia 1.
const GLOBE_MIN_ZOOM = -1;
/** Poniżej tego zbliżenia widać krzywiznę Ziemi, więc wyłączenie globu wraca do poprzedniego miejsca. */
const FAR_ZOOM = 5;
// Na jasnej mapie mocna poświata wybielałaby krawędź globu.
const RIM = { satellite: 0.8, light: 0.35, dark: 1 };
const FIRST_LABEL_LAYER = 'Teren i Woda/Nazwy akwenów';

/** Widok globu: rzut kuli z MapLibre, a wokół niego kosmos, światła miast i satelity. */
export function createGlobeView(map) {
  const sky = createGlobeSkyLayer();
  const satellites = createGlobeSatellites(map);
  let active = false;
  let mode = 'dark';
  let cameraBefore = null;

  const syncSky = () => sky.configure({ active, showCities: mode === 'dark', rim: RIM[mode] });

  return {
    addLayers() {
      if (!map.getLayer(sky.id)) map.addLayer(sky, map.getLayer(FIRST_LABEL_LAYER) ? FIRST_LABEL_LAYER : undefined);
      if (!map.getLayer(satellites.layer.id)) map.addLayer(satellites.layer);
    },

    setMode(next) {
      mode = next;
      syncSky();
    },

    setActive(on, { moveCamera }) {
      if (on === active) return;
      active = on;
      map.setProjection({ type: on ? 'globe' : 'mercator' });
      map.setMinZoom(on ? GLOBE_MIN_ZOOM : FLAT_MIN_ZOOM);
      syncSky();
      satellites.setActive(on);
      const center = map.getCenter();
      if (on) {
        cameraBefore = moveCamera ? { center, zoom: map.getZoom(), pitch: map.getPitch(), bearing: map.getBearing() } : null;
        if (!moveCamera) return;
        const { clientWidth: width, clientHeight: height } = map.getCanvas();
        const lat = Math.max(-50, Math.min(50, center.lat * 0.72));
        map.flyTo({ center: [center.lng, lat], zoom: globeFitZoom({ width, height, lat, fov: map.getVerticalFieldOfView() }), pitch: 0, bearing: 0, duration: 2600 });
      } else if (moveCamera && cameraBefore && map.getZoom() < FAR_ZOOM) {
        map.flyTo({ ...cameraBefore, duration: 2200 });
        cameraBefore = null;
      }
    }
  };
}
