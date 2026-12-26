import { apiJson } from '../../core/api.js';

const REFRESH_MS = 20 * 60_000;
const RETRY_MS = 60_000;
const HOUR = 3600;

const clamp01 = (v) => Math.min(1, Math.max(0, v));

/** Pogoda dla podanej chwili; null, gdy prognoza jej nie obejmuje. */
export function weatherAt(hourly, date) {
  const t = date.getTime() / 1000;
  const times = hourly?.time;
  if (!times?.length || t < times[0] || t > times[times.length - 1]) return null;
  // Opad jest sumą z godziny kończącej się o podanym czasie, reszta to wartości chwilowe.
  const during = times.findIndex((v) => v >= t);
  const nearest = during > 0 && t - times[during - 1] < HOUR / 2 ? during - 1 : during;
  const at = (key, i) => hourly[key]?.[i] ?? null;
  return {
    temp: at('temperature_2m', nearest),
    code: at('weather_code', nearest),
    clouds: at('cloud_cover', nearest),
    visibility: at('visibility', nearest),
    snowDepth: at('snow_depth', nearest),
    windKmh: at('wind_speed_10m', nearest),
    windFrom: at('wind_direction_10m', nearest),
    precip: at('precipitation', during),
    snowfall: at('snowfall', during)
  };
}

export const CLEAR = Object.freeze({ rain: 0, snowing: 0, fog: 0, clouds: 0, snow: 0, windKmh: 0, windFrom: 0 });

/** Siła efektów 0–1; `snow` to śnieg leżący na ziemi, a `snowing` padający. */
export function weatherEffects(w) {
  if (!w) return CLEAR;
  const snowing = w.snowfall > 0 ? clamp01(0.25 + w.snowfall / 1.5) : 0;
  // 1 cm świeżego śniegu to ok. 1,4 mm wody, reszta opadu jest deszczem.
  const rainMm = Math.max(0, (w.precip || 0) - (w.snowfall || 0) * 1.43);
  const rain = rainMm >= 0.1 ? clamp01(0.2 + rainMm / 5) : 0;
  const isFog = w.code === 45 || w.code === 48;
  const thick = w.visibility === null ? 0 : clamp01(1 - w.visibility / 2500);
  return {
    rain,
    snowing,
    fog: isFog ? Math.max(0.6, thick) : thick * 0.8,
    clouds: clamp01((w.clouds || 0) / 100),
    snow: clamp01((w.snowDepth || 0) / 0.06),
    windKmh: w.windKmh || 0,
    windFrom: w.windFrom || 0
  };
}

/** Prognoza dla okolicy środka mapy, pobierana dopiero po przejściu do innego kwadratu 0,1°. */
export function createCityWeather({ onChange }) {
  let key = '';
  let hourly = null;
  let next = 0;

  return {
    need({ lat, lng }) {
      const wrapped = ((((lng + 180) % 360) + 360) % 360) - 180;
      const wanted = `lat=${lat.toFixed(1)}&lon=${wrapped.toFixed(1)}`;
      if (wanted === key && Date.now() < next) return;
      if (wanted !== key) hourly = null;
      key = wanted;
      next = Date.now() + RETRY_MS;
      apiJson(`/api/live/point-weather?${wanted}`, { skipAuthEvent: true })
        .then((data) => {
          if (key !== wanted) return;
          hourly = data.hourly;
          next = Date.now() + REFRESH_MS;
          onChange();
        })
        .catch((err) => console.warn('Miasto 3D: brak pogody', err?.message || err));
    },
    at: (date) => weatherAt(hourly, date)
  };
}
