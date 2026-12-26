/** Metry toru za pojazdem: tyle potrzebują ostatnie człony tramwaju na zakręcie. */
const TAIL_M = 45;
const SNAP_M = 28;
const LANE_M = 1.7;
const MAX_SPEED = 28;
/** Zaległy odczyt nadrabiamy bez pędzenia: autobus w mieście nie jeździ szybciej niż ok. 60 km/h. */
const CITY_SPEED = 17;
const JITTER_M = 6;
const MIN_LEG_MS = 6000;
const MAX_LEG_MS = 26_000;
/** GPS trafia czasem na sąsiedni tor albo przecznicę, do których nie da się dojechać; wtedy próbujemy następnych. */
const TRIES = 6;

const cumulate = (pts) => {
  const cum = [0];
  for (let i = 2; i < pts.length; i += 2) cum.push(cum[cum.length - 1] + Math.hypot(pts[i] - pts[i - 2], pts[i + 1] - pts[i - 1]));
  return cum;
};

/** Punkt na łamanej w odległości `s` od początku; przed początkiem i za końcem przedłuża ją prosto. */
export function along(path, cum, s) {
  let i = 1;
  while (i < cum.length - 1 && cum[i] < s) i++;
  const span = cum[i] - cum[i - 1] || 1;
  const t = (s - cum[i - 1]) / span;
  const k = i * 2;
  return [path[k - 2] + (path[k] - path[k - 2]) * t, path[k - 1] + (path[k + 1] - path[k - 1]) * t];
}

/** Łamana bez powtórzonych punktów, bo z nich nie da się odczytać kierunku. */
function clean(pts) {
  const out = [pts[0], pts[1]];
  for (let i = 2; i < pts.length; i += 2) {
    if (Math.hypot(pts[i] - out[out.length - 2], pts[i + 1] - out[out.length - 1]) > 0.5) out.push(pts[i], pts[i + 1]);
  }
  return out;
}

/** Kierunek [wschód, południe] z azymutu; zero w danych miast oznacza zwykle „nie wiadomo”. */
const fromHeading = (deg) => (Number(deg) ? [Math.sin((deg * Math.PI) / 180), -Math.cos((deg * Math.PI) / 180)] : null);

/**
 * Ruch pojazdu między rzadkimi odczytami GPS: jedzie po ulicach do ostatniej znanej pozycji tyle czasu,
 * ile minęło między odczytami. Wszystkie odległości `mpu` to metry na jednostkę sieci ulic.
 */
export function createMotion({ x, y, heading, tram, graph, mpu, now }) {
  let path;
  let cum;
  let from;
  let to;
  let startAt = now;
  let duration = 1;
  let fix = [x, y];
  let fixAt = now;
  let lane = 0;
  let laneNow = 0;
  let snapped = false;

  function stand(px, py, dir) {
    const back = 5 / mpu;
    path = [px - dir[0] * back, py - dir[1] * back, px, py];
    cum = cumulate(path);
    from = to = cum[1];
  }

  function place(g, dir) {
    const hit = g?.snap(fix[0], fix[1], { tram, dir, reach: SNAP_M / mpu });
    snapped = Boolean(hit);
    if (hit) stand(hit.x, hit.y, hit.dir);
    else stand(fix[0], fix[1], dir || [1, 0]);
    lane = laneNow = hit?.twoWay && !tram ? LANE_M / mpu : 0;
  }

  const progress = (t) => from + (to - from) * Math.min(1, Math.max(0, (t - startAt) / duration));
  const direction = (s) => {
    const a = along(path, cum, s - 1 / mpu);
    const b = along(path, cum, s + 0.5 / mpu);
    const l = Math.hypot(b[0] - a[0], b[1] - a[1]) || 1;
    return [(b[0] - a[0]) / l, (b[1] - a[1]) / l];
  };

  place(graph, fromHeading(heading));

  return {
    isSnapped: () => snapped,
    /** Sieć ulic doszła później niż pojazd: stojący przeskakuje z surowej pozycji na ulicę. */
    resnap(g, t) {
      if (!snapped && t >= startAt + duration) place(g, direction(to));
    },
    isMoving: (t) => to > from && t < startAt + duration,
    speedKmh: (t) => (t < startAt + duration ? (((to - from) * mpu) / duration) * 3600 : 0),

    /** Nowy odczyt pozycji. */
    update(g, nx, ny, t) {
      if (Math.hypot(nx - fix[0], ny - fix[1]) * mpu < 1) return;
      const waited = t - fixAt;
      const step = [nx - fix[0], ny - fix[1]];
      fix = [nx, ny];
      fixAt = t;
      const s = progress(t);
      const here = along(path, cum, s);
      const facing = direction(s);
      const straight = Math.hypot(nx - here[0], ny - here[1]) * mpu;
      const stepLength = Math.hypot(...step);
      const dir = stepLength * mpu > JITTER_M ? step.map((v) => v / stepLength) : facing;
      const leg = Math.min(MAX_LEG_MS, Math.max(MIN_LEG_MS, waited * 1.05));
      if (straight / (leg / 1000) > MAX_SPEED) {
        place(g, dir);
        startAt = t;
        return;
      }
      const targets = g?.candidates(nx, ny, { tram, dir, reach: SNAP_M / mpu }).slice(0, TRIES) || [];
      const start = targets.length ? g.snap(here[0], here[1], { tram, dir: facing, reach: SNAP_M / mpu }) : null;
      let target = targets[0];
      let next = null;
      for (const candidate of start ? targets : []) {
        next = g.route(start, candidate, { limit: (straight * 1.8 + 60) / mpu, uTurn: 80 / mpu });
        if (!next) continue;
        target = candidate;
        break;
      }
      if (next) next = clean([...here, ...next.slice(2)]);
      else next = clean([...here, target?.x ?? nx, target?.y ?? ny]);
      if (next.length < 4) return;
      const length = cumulate(next).at(-1) * mpu;
      const ahead = (next[2] - next[0]) * facing[0] + (next[3] - next[1]) * facing[1];
      // GPS stojącego pojazdu pływa; cofnięcie o kilka metrów to nie jazda.
      if (length < JITTER_M || (ahead < 0 && straight < 35)) return;
      const tail = [];
      const first = Math.max(0, s - TAIL_M / mpu);
      tail.push(...along(path, cum, first));
      for (let i = 0; i < cum.length; i++) if (cum[i] > first && cum[i] < s) tail.push(path[i * 2], path[i * 2 + 1]);
      path = clean([...tail, ...next]);
      cum = cumulate(path);
      to = cum.at(-1);
      from = to - cumulate(next).at(-1);
      startAt = t;
      duration = Math.min(Math.max(leg, (length / CITY_SPEED) * 1000), leg * 1.6);
      snapped = Boolean(target);
      lane = target?.twoWay && !tram ? LANE_M / mpu : 0;
    },

    /** Zjazd na prawy pas albo na środek jezdni jednokierunkowej, bez przeskoku. */
    drift(dt) { laneNow += (lane - laneNow) * Math.min(1, dt * 0.9); },

    /**
     * Człon pojazdu stojący na dwóch osiach: środek [x, y] i kąt od wschodu ku południu.
     * `behind` to odległość członu za przodem pojazdu, `axles` rozstaw osi, w metrach.
     */
    pose(t, behind = 0, axles = 6) {
      const s = progress(t) - behind / mpu;
      const a = along(path, cum, s - axles / 2 / mpu);
      const b = along(path, cum, s + axles / 2 / mpu);
      const angle = Math.atan2(b[1] - a[1], b[0] - a[0]);
      return [(a[0] + b[0]) / 2 - Math.sin(angle) * laneNow, (a[1] + b[1]) / 2 + Math.cos(angle) * laneNow, angle];
    }
  };
}
