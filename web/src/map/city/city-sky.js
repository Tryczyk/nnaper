import { readString, writeString } from '../../core/storage.js';
import { mapTime } from '../map-time.js';
import { sunAt } from '../sun.js';
import { cityLight } from './city-light.js';
import { CLEAR, createCityWeather, weatherEffects } from './city-weather.js';
import { createWeatherOverlay } from './weather-overlay.js';

const WEATHER_KEY = 'nnaper_city_weather';
/** Z większej wysokości deszcz i śnieg wyglądałyby jak szum na mapie. */
const OVERLAY_MIN_ZOOM = 14.5;
const REFRESH_MS = 60_000;

/** Słońce i pogoda miasta 3D: pilnuje godziny, położenia mapy i prognozy. */
export function createCitySky(map, { city, lowPower, getState, onAltitude, onChange }) {
  let weatherOn = readString(WEATHER_KEY, 'on') !== 'off';
  let lastLight = '';
  let lastOverlay = '';
  const overlay = createWeatherOverlay(map, { lowPower });
  const weather = createCityWeather({ onChange: () => { refresh(); onChange(); } });

  function refresh() {
    const { active, mode, followTime } = getState();
    const center = map.getCenter();
    const sun = sunAt(mapTime.now(), center.lng, center.lat);
    // Zmiana wyglądu z jasnego na ciemny wywoła `refresh` jeszcze raz, już z nowym wyglądem.
    if (followTime && onAltitude(sun.altitude)) return;
    const near = active && map.getZoom() >= OVERLAY_MIN_ZOOM;
    if (near && weatherOn && !document.hidden) weather.need(center);
    const effects = weatherOn && active ? weatherEffects(weather.at(mapTime.now())) : CLEAR;
    if (active) {
      const light = cityLight({ ...sun, mode, followTime, ...effects });
      const key = JSON.stringify(light, (_k, v) => (typeof v === 'number' ? Math.round(v * 500) : v));
      if (key !== lastLight) {
        lastLight = key;
        city.setLight(light);
      }
    }
    const next = near ? { ...effects, night: mode === 'dark' } : null;
    const key = JSON.stringify([next, Math.round(map.getPitch())]);
    if (key === lastOverlay) return;
    lastOverlay = key;
    overlay.set(next);
  }

  map.on('moveend', refresh);
  mapTime.onChange(refresh);
  setInterval(() => { if (!document.hidden) refresh(); }, REFRESH_MS);
  document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(); });

  return {
    refresh,
    isWeatherOn: () => weatherOn,
    setWeatherOn(on) {
      weatherOn = on;
      writeString(WEATHER_KEY, on ? 'on' : 'off');
      refresh();
      onChange();
    },
    /** Pogoda wybranej godziny; null, zanim przyjdzie prognoza. */
    current: () => weather.at(mapTime.now())
  };
}
