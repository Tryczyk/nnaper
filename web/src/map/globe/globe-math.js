const RAD = Math.PI / 180;

/** Punkt na kuli o promieniu 1 w układzie globu MapLibre (x: 90°E, y: biegun północny, z: 0°E). */
export function toUnit(lon, lat) {
  const c = Math.cos(lat * RAD);
  return [Math.sin(lon * RAD) * c, Math.sin(lat * RAD), Math.cos(lon * RAD) * c];
}

/**
 * Kamera odczytana z macierzy globu: położenie (w promieniach Ziemi) i macierz `rays`,
 * która zamienia punkt ekranu (-1..1) na kierunek patrzenia. Null, gdy macierzy nie da się odwrócić.
 */
export function cameraFromMatrix(m) {
  const rows = [0, 1, 3].map((r) => [m[r], m[4 + r], m[8 + r]]);
  const t = [m[12], m[13], m[15]];
  const cross = (a, b) => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]];
  const cols = [cross(rows[1], rows[2]), cross(rows[2], rows[0]), cross(rows[0], rows[1])];
  const det = rows[0][0] * cols[0][0] + rows[0][1] * cols[0][1] + rows[0][2] * cols[0][2];
  if (!Number.isFinite(det) || det === 0) return null;
  const rays = cols.flatMap((c) => c.map((v) => v / det));
  const position = [0, 1, 2].map((i) => -(rays[i] * t[0] + rays[3 + i] * t[1] + rays[6 + i] * t[2]));
  return { position, rays };
}

/** Czy kula o promieniu 1 zasłania punkt `p` przed kamerą. */
export function isBehindGlobe(cam, p) {
  const d = [p[0] - cam[0], p[1] - cam[1], p[2] - cam[2]];
  const dd = d[0] * d[0] + d[1] * d[1] + d[2] * d[2];
  const t = -(cam[0] * d[0] + cam[1] * d[1] + cam[2] * d[2]) / dd;
  if (t <= 0 || t >= 1) return false;
  return Math.hypot(cam[0] + d[0] * t, cam[1] + d[1] * t, cam[2] + d[2] * t) < 1;
}

/** Punkt na ekranie w pikselach albo null, gdy leży za kamerą. */
export function projectToScreen(m, p, width, height) {
  const w = m[3] * p[0] + m[7] * p[1] + m[11] * p[2] + m[15];
  if (w <= 0) return null;
  const x = (m[0] * p[0] + m[4] * p[1] + m[8] * p[2] + m[12]) / w;
  const y = (m[1] * p[0] + m[5] * p[1] + m[9] * p[2] + m[13]) / w;
  return { x: ((x + 1) / 2) * width, y: ((1 - y) / 2) * height };
}

/** Zbliżenie, przy którym cały glob zajmuje `share` krótszego boku ekranu. */
export function globeFitZoom({ width, height, lat, fov = 36.87, share = 0.86 }) {
  const distance = height / 2 / Math.tan((fov * RAD) / 2);
  const a = (Math.min(width, height) * share) / 2 / distance;
  const radius = a * distance * (a + Math.sqrt(a * a + 1));
  return Math.log2((radius * 2 * Math.PI * Math.cos(lat * RAD)) / 512);
}

/** Mnożnik wielkości kropek i satelitów: na małym globie (telefon) nie mogą go zasłonić. */
export function globeItemScale(zoom, lat) {
  const radius = (512 * 2 ** zoom) / (2 * Math.PI * Math.cos(lat * RAD));
  return Math.min(1.1, Math.max(0.55, radius / 420));
}

export function hash(a, b = 0) {
  let h = Math.imul(a, 374761393) ^ Math.imul(b + 1, 668265263);
  h = Math.imul(h ^ (h >>> 13), 1274126177);
  return ((h ^ (h >>> 16)) >>> 0) / 4294967296;
}

/** Miasta z pliku `city-lights.bin` i mniejsze światła wokół nich: [x, y, z, jasność] na punkt. */
export function buildCityLights(buffer) {
  const view = new DataView(buffer);
  const out = [];
  for (let i = 0; i + 6 <= view.byteLength; i += 6) {
    const lon = view.getInt16(i, true) / 180;
    const lat = view.getInt16(i + 2, true) / 360;
    const rank = view.getUint8(i + 4);
    out.push(...toUnit(lon, lat), Math.max(0.35, 1.15 - rank * 0.12));
    const around = Math.max(1, 9 - rank);
    for (let k = 0; k < around; k++) {
      const angle = hash(i, k * 3) * Math.PI * 2;
      const reach = 0.25 + hash(i, k * 3 + 1) ** 2 * 2.2;
      const x = lon + (Math.cos(angle) * reach) / Math.max(0.2, Math.cos(lat * RAD));
      out.push(...toUnit(x, lat + Math.sin(angle) * reach), 0.16 + hash(i, k * 3 + 2) * 0.3);
    }
  }
  return new Float32Array(out);
}

/** Gwiazdy równomiernie na sferze niebieskiej: [x, y, z, jasność]. */
export function buildStars(count) {
  const out = new Float32Array(count * 4);
  for (let i = 0; i < count; i++) {
    const y = hash(i, 11) * 2 - 1;
    const a = hash(i, 12) * Math.PI * 2;
    const r = Math.sqrt(1 - y * y);
    out.set([Math.cos(a) * r, y, Math.sin(a) * r, 0.3 + 0.7 * hash(i, 13) ** 4], i * 4);
  }
  return out;
}
