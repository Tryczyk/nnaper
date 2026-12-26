import { mapPoint } from '../anim-overlay.js';
import { cameraFromMatrix } from '../globe/globe-math.js';

const RAD = Math.PI / 180;
const METERS_PER_DEGREE = 111_320;
/** Długość smugi w próbkach i odstęp między nimi. */
const TRAIL = 10;
const SAMPLE_S = 0.09;
const PIXELS_PER_MS = 4.6;
const PIXELS_PER_PARTICLE = 420;
const MAX_PARTICLES = 2600;
const FADES = [0.95, 0.6, 0.28];
const EDGE = 30;

/** Górne granice siły wiatru w m/s: słaby, umiarkowany, dość silny, silny, wichura. */
export const WIND_STEPS = [4, 8, 13, 20];
export const WIND_COLORS = {
  dark: ['#6a93b8', '#7fc8ee', '#e2f5ff', '#ffcf70', '#ff7657'],
  light: ['#7f93aa', '#3d7db3', '#1c4b98', '#bd5c06', '#b01030']
};

const stepOf = (ms) => {
  let i = 0;
  while (i < WIND_STEPS.length && ms >= WIND_STEPS[i]) i++;
  return i;
};

/** Ile smug potrzeba: tyle samo na centymetr kwadratowy ekranu na całej mapie i na małym globie. */
export function particleCount(view, focal, lowPower) {
  let area = view.width * view.height;
  if (view.globe) {
    const distance = Math.hypot(...view.cam);
    const radius = focal / Math.sqrt(Math.max(0.01, distance * distance - 1));
    area = Math.min(area, Math.PI * radius * radius);
  }
  return Math.round(Math.min(MAX_PARTICLES, area / PIXELS_PER_PARTICLE) * (lowPower ? 0.55 : 1));
}

/** Smugi płynące z wiatrem; pamiętają ostatnie położenia na Ziemi, więc nie rozmazują się przy ruchu mapy. */
export function createWindParticles(map, { lowPower = false } = {}) {
  let field = null;
  let colors = WIND_COLORS.dark;
  let count = 0;
  let globe = null;
  let head = 0;
  let sinceSample = 0;
  let opacity = 1;

  const lon = new Float64Array(MAX_PARTICLES);
  const lat = new Float64Array(MAX_PARTICLES);
  const life = new Float32Array(MAX_PARTICLES);
  const filled = new Uint8Array(MAX_PARTICLES);
  const dying = new Uint8Array(MAX_PARTICLES);
  const tone = new Uint8Array(MAX_PARTICLES);
  const trail = new Float64Array(MAX_PARTICLES * TRAIL * 3);
  const screen = new Float32Array(MAX_PARTICLES * TRAIL * 2);
  const wind = [0, 0];
  const at = [0, 0];

  function remember(i) {
    const p = mapPoint(globe, lon[i], lat[i]);
    trail.set(p, (i * TRAIL + head) * 3);
  }

  /** Losowe miejsce na widocznym kawałku Ziemi; false, gdy trafiło w kosmos albo w niebo nad horyzontem. */
  function spawn(i, view, rays) {
    const x = Math.random() * view.width;
    const y = Math.random() * view.height;
    if (view.globe) {
      const sx = (x / view.width) * 2 - 1;
      const sy = 1 - (y / view.height) * 2;
      const d = [0, 1, 2].map((k) => rays[k] * sx + rays[3 + k] * sy + rays[6 + k]);
      const l = Math.hypot(...d);
      const along = -(view.cam[0] * d[0] + view.cam[1] * d[1] + view.cam[2] * d[2]) / l;
      const near = d.map((v, k) => view.cam[k] + (v / l) * along);
      const gap = near[0] ** 2 + near[1] ** 2 + near[2] ** 2;
      if (along <= 0 || gap >= 1) return false;
      const back = Math.sqrt(1 - gap);
      const p = near.map((v, k) => v - (d[k] / l) * back);
      lon[i] = Math.atan2(p[0], p[2]) / RAD;
      lat[i] = Math.asin(Math.max(-1, Math.min(1, p[1]))) / RAD;
    } else {
      const p = map.unproject([x, y]);
      lon[i] = p.lng;
      lat[i] = p.lat;
    }
    if (Math.abs(lat[i]) > (view.globe ? 88 : 84)) return false;
    life[i] = 1.4 + Math.random() * 2.6;
    filled[i] = 1;
    dying[i] = 0;
    remember(i);
    return true;
  }

  function advance(view, dt, rays) {
    sinceSample += dt;
    const sample = sinceSample >= SAMPLE_S;
    if (sample) {
      sinceSample %= SAMPLE_S;
      head = (head + 1) % TRAIL;
    }
    const metres = PIXELS_PER_MS * view.metersPerPixel * dt;
    for (let i = 0; i < count; i++) {
      if (!filled[i]) {
        spawn(i, view, rays);
        continue;
      }
      if (sample && !dying[i] && filled[i] < TRAIL) filled[i]++;
      // Stary ślad nie znika nagle: przód staje, a ogon go dogania.
      if (sample && dying[i] && --filled[i] === 0) continue;
      life[i] -= dt;
      if (life[i] <= 0) dying[i] = 1;
      if (!dying[i]) {
        field.at(lon[i], lat[i], wind);
        tone[i] = stepOf(Math.hypot(wind[0], wind[1]));
        lat[i] += (wind[1] * metres) / METERS_PER_DEGREE;
        lon[i] += (wind[0] * metres) / (METERS_PER_DEGREE * Math.max(0.05, Math.cos(lat[i] * RAD)));
        if (Math.abs(lat[i]) > 88.5) dying[i] = 1;
      }
      remember(i);
    }
  }

  function draw(ctx, view) {
    for (let i = 0; i < count; i++) {
      for (let j = 0; j < filled[i]; j++) {
        const k = (i * TRAIL + ((head - j + TRAIL) % TRAIL)) * 3;
        const s = (i * TRAIL + j) * 2;
        const seen = view.project(trail[k], trail[k + 1], trail[k + 2], at);
        screen[s] = seen ? at[0] : NaN;
        screen[s + 1] = at[1];
      }
      const x = screen[i * TRAIL * 2];
      const y = screen[i * TRAIL * 2 + 1];
      if (filled[i] && !(x > -EDGE && y > -EDGE && x < view.width + EDGE && y < view.height + EDGE)) dying[i] = 1;
    }
    const part = Math.ceil((TRAIL - 1) / FADES.length);
    ctx.lineCap = 'round';
    for (let c = 0; c < colors.length; c++) {
      ctx.strokeStyle = colors[c];
      ctx.lineWidth = c < 1 ? 1.1 : c < 3 ? 1.5 : 2;
      for (let f = 0; f < FADES.length; f++) {
        ctx.globalAlpha = FADES[f] * opacity;
        ctx.beginPath();
        for (let i = 0; i < count; i++) {
          if (tone[i] !== c) continue;
          const end = Math.min(filled[i] - 1, (f + 1) * part);
          let pen = false;
          for (let j = f * part; j <= end; j++) {
            const s = (i * TRAIL + j) * 2;
            const x = screen[s];
            if (x !== x) { pen = false; continue; }
            if (pen) ctx.lineTo(x, screen[s + 1]);
            else ctx.moveTo(x, screen[s + 1]);
            pen = true;
          }
        }
        ctx.stroke();
      }
    }
  }

  return {
    setField(next) { field = next; },
    setColors(next) { colors = next; },

    paint(ctx, view, dt) {
      // Prognoza ma jeden punkt na 100 km, więc nad pojedynczą ulicą nic nie mówi.
      opacity = Math.min(1, Math.max(0, 13 - view.zoom));
      if (!field || opacity <= 0) return false;
      if (globe !== view.globe) {
        globe = view.globe;
        filled.fill(0);
      }
      const focal = view.height / 2 / Math.tan((map.getVerticalFieldOfView() * RAD) / 2);
      const next = particleCount(view, focal, lowPower);
      if (next < count) filled.fill(0, next, count);
      count = next;
      const rays = globe ? cameraFromMatrix(view.matrix)?.rays : null;
      if (dt > 0) advance(view, dt, rays);
      else {
        // Ograniczony ruch w systemie: nieruchome smugi zamiast animacji.
        filled.fill(0);
        for (let i = 0; i < TRAIL + 1; i++) advance(view, SAMPLE_S, rays);
      }
      draw(ctx, view);
      return true;
    }
  };
}
