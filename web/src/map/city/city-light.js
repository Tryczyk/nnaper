const RAD = Math.PI / 180;
/** Niżej światło jest już tylko z nieba; na stale jasnej mapie poniżej tej wysokości wraca zwykłe słońce. */
const LOW_SUN = 6;
// Najdłuższy cień: przy zachodzie cienie ciągnęłyby się przez pół miasta.
const MAX_SHADOW = 6;

const DAY = { sunColor: [0.46, 0.43, 0.38], ambient: [0.54, 0.56, 0.6], haze: [0.74, 0.72, 0.66] };
const LOW = { sunColor: [0.68, 0.38, 0.16], ambient: [0.46, 0.43, 0.49], haze: [0.72, 0.52, 0.42] };
const NIGHT_HAZE = [0.09, 0.09, 0.1];

const DEFAULT_SUN = [-0.52, 0.42, 0.74];

const mix = (a, b, t) => a.map((v, i) => v + (b[i] - v) * t);
const step = (a, b, x) => {
  const t = Math.min(1, Math.max(0, (x - a) / (b - a)));
  return t * t * (3 - 2 * t);
};
const unit = (v) => {
  const l = Math.hypot(...v);
  return v.map((c) => c / l);
};

/** Kolor `top` o kryciu `a` położony na `base`: [r, g, b, krycie]. */
function over(base, top) {
  const a = 1 - (1 - base[3]) * (1 - top[3]);
  if (!a) return [0, 0, 0, 0];
  return [0, 1, 2].map((i) => (top[i] * top[3] + base[i] * base[3] * (1 - top[3])) / a).concat(a);
}

/**
 * Oświetlenie miasta 3D: kierunek słońca (wschód, południe, góra), kolory i cienie.
 * `night` to udział światła latarni, `ground` to barwa kładziona na mapę pod budynkami.
 */
export function cityLight({ altitude, azimuth, mode, followTime, clouds = 0, snow = 0, rain = 0 }) {
  const dull = step(0.6, 1, clouds);
  if (mode === 'dark') {
    return {
      sun: unit(DEFAULT_SUN), shadow: [0, 0], shadowStrength: 0, sunColor: DAY.sunColor, ambient: DAY.ambient, haze: NIGHT_HAZE,
      night: followTime ? 1 - 0.3 * step(-9, -2, altitude) : 1,
      ground: [0.42, 0.46, 0.58, 0.32 * snow], snow: snow * 0.75
    };
  }
  const real = followTime || altitude >= LOW_SUN;
  const alt = real ? altitude : Math.asin(unit(DEFAULT_SUN)[2]) / RAD;
  const c = Math.cos(alt * RAD);
  const sun = real ? [c * Math.sin(azimuth * RAD), -c * Math.cos(azimuth * RAD), Math.max(0.02, Math.sin(alt * RAD))] : unit(DEFAULT_SUN);
  const flat = Math.hypot(sun[0], sun[1]);
  const length = Math.min(MAX_SHADOW, flat / sun[2]);
  const warm = 1 - step(2, 24, alt);
  const up = step(-1, 5, alt);
  const dusk = 1 - step(-2, 7, alt);
  const sunColor = mix(DAY.sunColor, LOW.sunColor, warm).map((v) => v * up * (1 - 0.75 * dull));
  // Śnieg odbija światło, więc zimą cienie są jaśniejsze i mniej fioletowe.
  const ambient = mix(mix(DAY.ambient, LOW.ambient, warm), [0.7, 0.72, 0.75], 0.75 * snow * up).map((v) => v + 0.12 * dull * up - 0.1 * dusk);
  const duskGround = [0.2, 0.13, 0.2, 0.1 * warm * (1 - dull) + 0.38 * dusk];
  return {
    sun: unit(sun),
    shadow: flat ? [(-sun[0] / flat) * length, (-sun[1] / flat) * length] : [0, 0],
    shadowStrength: 0.42 * up * (1 - 0.8 * dull),
    sunColor,
    ambient,
    haze: mix(DAY.haze, LOW.haze, warm * (1 - dull)).map((v) => v * (1 - 0.35 * dusk)),
    night: 0.4 * dusk,
    // Mokre ulice i trawniki są ciemniejsze.
    ground: over(over([0.95, 0.96, 0.99, 0.5 * snow], [0.16, 0.2, 0.27, 0.12 * step(0, 0.3, rain) + 0.14 * rain]), duskGround),
    snow: snow * 0.9
  };
}
