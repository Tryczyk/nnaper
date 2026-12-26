import { readString, writeString } from '../../core/storage.js';
import { mapTime } from '../map-time.js';
import { createGlobeFollow } from './globe-follow.js';
import { globeFitZoom } from './globe-math.js';
import { createGlobeQuakes } from './globe-quakes.js';
import { createGlobeSatellites } from './globe-satellites.js';
import { createGlobeSkyLayer } from './globe-sky-layer.js';
import { createGlobeWeatherData } from './globe-weather-data.js';

const FLAT_MIN_ZOOM = 1;
// Na wąskim telefonie cała kula mieści się dopiero poniżej zbliżenia 1.
const GLOBE_MIN_ZOOM = -1;
/** Poniżej tego zbliżenia widać krzywiznę Ziemi, więc wyłączenie globu wraca do poprzedniego miejsca. */
const FAR_ZOOM = 5;
const FIRST_LABEL_LAYER = 'Teren i Woda/Nazwy akwenów';
const SHOW_KEY = { clouds: 'nnaper_globe_clouds', aurora: 'nnaper_globe_aurora', quakes: 'nnaper_globe_quakes' };
export const FAST_RATE = 30;

/** Widok globu: rzut kuli z MapLibre, a na nim kosmos, dzień i noc, chmury, zorza, trzęsienia ziemi i satelity. */
export function createGlobeView(map, { overlay, onChange }) {
  const data = createGlobeWeatherData({
    onClouds: (clouds) => sky.setWeather({ clouds }),
    onAurora: (forecast) => {
      aurora = forecast;
      sky.setWeather({ aurora: forecast });
      onChange();
    }
  });
  const sky = createGlobeSkyLayer({
    onWeatherNeeded: (need) => {
      if (need.clouds) data.needClouds();
      if (need.aurora) data.needAurora();
    }
  });
  const satellites = createGlobeSatellites(map);
  const follow = createGlobeFollow(map, {
    positionAt: (date) => satellites.stationAt(date),
    onChange: () => {
      satellites.setFollowing(follow.isActive());
      if (!follow.isActive() && mapTime.rate() > 1) mapTime.reset();
      onChange();
    }
  });
  const quakes = createGlobeQuakes(map, { overlay, onChange });
  const show = Object.fromEntries(Object.entries(SHOW_KEY).map(([what, key]) => [what, readString(key, 'on') !== 'off']));
  let aurora = null;
  let active = false;
  let mode = 'dark';
  let cameraBefore = null;
  let beforeFollow = null;

  const syncSky = () => {
    sky.configure({ active, mode, show });
    quakes.setActive(active && show.quakes);
  };
  mapTime.onChange(() => { if (active) map.triggerRepaint(); });

  function fitGlobe(center, duration) {
    const { clientWidth: width, clientHeight: height } = map.getCanvas();
    const lat = Math.max(-50, Math.min(50, center.lat));
    map.flyTo({ center: [center.lng, lat], zoom: globeFitZoom({ width, height, lat, fov: map.getVerticalFieldOfView() }), pitch: 0, bearing: 0, duration });
  }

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
      follow.stop();
      active = on;
      map.setProjection({ type: on ? 'globe' : 'mercator' });
      map.setMinZoom(on ? GLOBE_MIN_ZOOM : FLAT_MIN_ZOOM);
      syncSky();
      satellites.setActive(on);
      const center = map.getCenter();
      if (on) {
        cameraBefore = moveCamera ? { center, zoom: map.getZoom(), pitch: map.getPitch(), bearing: map.getBearing() } : null;
        if (moveCamera) fitGlobe({ lng: center.lng, lat: center.lat * 0.72 }, 2600);
      } else if (moveCamera && cameraBefore && map.getZoom() < FAR_ZOOM) {
        map.flyTo({ ...cameraBefore, duration: 2200 });
        cameraBefore = null;
      }
    },

    isShown: (what) => show[what],
    setShown(what, on) {
      show[what] = on;
      writeString(SHOW_KEY[what], on ? 'on' : 'off');
      syncSky();
      onChange();
    },
    aurora: () => aurora,
    quakes,

    isFollowing: () => follow.isActive(),
    /** Lot za ISS; false, gdy orbity jeszcze się nie wczytały. */
    async setFollowing(on) {
      if (on) {
        if (!(await satellites.ready()) || !active) return false;
        beforeFollow = map.getCenter();
        follow.start();
      } else if (follow.isActive()) {
        follow.stop();
        fitGlobe({ lng: map.getCenter().lng, lat: beforeFollow?.lat ?? 40 }, 2200);
      }
      return follow.isActive() === on;
    },
    setFast(on) {
      if (on) mapTime.setRate(FAST_RATE);
      else mapTime.reset();
      follow.restartLeg();
    }
  };
}
