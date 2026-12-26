const RAD = Math.PI / 180;
const J2000 = Date.UTC(2000, 0, 1, 12);

/** Punkt, nad którym Słońce świeci pionowo (błąd poniżej 0,1°, bez refrakcji). */
export function subsolarPoint(date) {
  const n = (date.getTime() - J2000) / 86_400_000;
  const g = (357.528 + 0.9856003 * n) * RAD;
  const ecliptic = (280.46 + 0.9856474 * n + 1.915 * Math.sin(g) + 0.02 * Math.sin(2 * g)) * RAD;
  const tilt = 23.439 * RAD;
  const ascension = Math.atan2(Math.cos(tilt) * Math.sin(ecliptic), Math.cos(ecliptic)) / RAD;
  const lon = ascension - (280.46062 + 360.98564737 * n);
  return { lat: Math.asin(Math.sin(tilt) * Math.sin(ecliptic)) / RAD, lon: ((((lon + 180) % 360) + 360) % 360) - 180 };
}

/** Wysokość Słońca nad horyzontem i azymut (od północy, zgodnie z zegarem) w stopniach. */
export function sunAt(date, lon, lat) {
  const s = subsolarPoint(date);
  const h = (lon - s.lon) * RAD;
  const [phi, dec] = [lat * RAD, s.lat * RAD];
  const up = Math.sin(phi) * Math.sin(dec) + Math.cos(phi) * Math.cos(dec) * Math.cos(h);
  const east = -Math.cos(dec) * Math.sin(h);
  const north = Math.sin(dec) * Math.cos(phi) - Math.cos(dec) * Math.cos(h) * Math.sin(phi);
  return { altitude: Math.asin(up) / RAD, azimuth: (Math.atan2(east, north) / RAD + 360) % 360 };
}

// Górny brzeg tarczy Słońca na horyzoncie, z uwzględnieniem załamania światła.
const HORIZON_ALTITUDE = -0.833;
const STEP_MS = 10 * 60_000;

/** Wschód i zachód w dobie zaczynającej się o `midnight`; null, gdy Słońce danego dnia nie przecina horyzontu. */
export function sunTimes(midnight, lon, lat) {
  const start = midnight.getTime();
  const altitude = (t) => sunAt(new Date(t), lon, lat).altitude - HORIZON_ALTITUDE;
  const out = { sunrise: null, sunset: null };
  let before = altitude(start);
  for (let t = start + STEP_MS; t <= start + 86_400_000; t += STEP_MS) {
    const now = altitude(t);
    if (before < 0 !== now < 0) out[now >= 0 ? 'sunrise' : 'sunset'] = new Date(t - STEP_MS + (STEP_MS * before) / (before - now));
    before = now;
  }
  return out;
}
