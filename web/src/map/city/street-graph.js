export const STREET = { road: 0, service: 1, tram: 2 };

const CELL = 128;
/** Uproszczone kafelki gubią wspólne punkty ulic, więc koniec linii łączymy z odcinkiem leżącym tak blisko. */
const JOIN = 5;
const WRONG_WAY = 3;
const SERVICE_COST = 1.6;

/** Ulica z kafelka przycięta do jego granic: [rodzaj, kierunek, liczba punktów, x, y, …]. */
export function packStreet(out, line, kind, oneway, extent) {
  let run = [];
  const flush = () => {
    if (run.length >= 4) out.push(kind, oneway, run.length / 2, ...run);
    run = [];
  };
  for (let i = 1; i < line.length; i++) {
    const a = line[i - 1];
    const b = line[i];
    const dx = b.x - a.x;
    const dy = b.y - a.y;
    let t0 = 0;
    let t1 = 1;
    for (const [p, q] of [[-dx, a.x], [dx, extent - a.x], [-dy, a.y], [dy, extent - a.y]]) {
      if (p === 0) { if (q < 0) t1 = -1; }
      else if (p < 0) t0 = Math.max(t0, q / p);
      else t1 = Math.min(t1, q / p);
    }
    if (t0 >= t1) { flush(); continue; }
    if (!run.length || t0 > 0) {
      flush();
      run.push(Math.round(a.x + dx * t0), Math.round(a.y + dy * t0));
    }
    run.push(Math.round(a.x + dx * t1), Math.round(a.y + dy * t1));
    if (t1 < 1) flush();
  }
  flush();
}

/**
 * Sieć ulic i torów z kilku kafelków. Współrzędne to jednostki kafelków liczone od początku świata
 * (`x * extent + punkt`), więc sąsiednie kafelki łączą się bez przeliczania.
 * @param {{x: number, y: number, streets: ArrayLike<number>}[]} tiles
 */
export function createStreetGraph(tiles, extent) {
  const nodeAt = new Map();
  const nx = [];
  const ny = [];
  const links = [];
  const segs = [];
  const cells = new Map();

  function node(x, y) {
    const key = x * 1e8 + y;
    let id = nodeAt.get(key);
    if (id === undefined) {
      id = nx.length;
      nodeAt.set(key, id);
      nx.push(x);
      ny.push(y);
      links.push([]);
    }
    return id;
  }

  const weight = (seg, forward) => (seg.kind === STREET.service ? SERVICE_COST : 1) * (seg.oneway && (seg.oneway > 0) !== forward ? WRONG_WAY : 1);

  function addSegment(a, b, kind, oneway) {
    if (a === b) return;
    const length = Math.hypot(nx[b] - nx[a], ny[b] - ny[a]);
    const seg = { a, b, kind, oneway, length };
    const id = segs.push(seg) - 1;
    links[a].push([b, length * weight(seg, true), kind]);
    links[b].push([a, length * weight(seg, false), kind]);
    const x0 = Math.floor(Math.min(nx[a], nx[b]) / CELL);
    const x1 = Math.floor(Math.max(nx[a], nx[b]) / CELL);
    const y0 = Math.floor(Math.min(ny[a], ny[b]) / CELL);
    const y1 = Math.floor(Math.max(ny[a], ny[b]) / CELL);
    for (let cy = y0; cy <= y1; cy++) {
      for (let cx = x0; cx <= x1; cx++) {
        const key = cx * 1e6 + cy;
        const list = cells.get(key);
        if (list) list.push(id);
        else cells.set(key, [id]);
      }
    }
  }

  function near(x, y, reach, fn) {
    const seen = new Set();
    for (let cy = Math.floor((y - reach) / CELL); cy <= Math.floor((y + reach) / CELL); cy++) {
      for (let cx = Math.floor((x - reach) / CELL); cx <= Math.floor((x + reach) / CELL); cx++) {
        for (const id of cells.get(cx * 1e6 + cy) || []) {
          if (seen.has(id)) continue;
          seen.add(id);
          const s = segs[id];
          const dx = nx[s.b] - nx[s.a];
          const dy = ny[s.b] - ny[s.a];
          const t = Math.min(1, Math.max(0, ((x - nx[s.a]) * dx + (y - ny[s.a]) * dy) / (s.length * s.length)));
          const px = nx[s.a] + dx * t;
          const py = ny[s.a] + dy * t;
          const d = Math.hypot(x - px, y - py);
          if (d <= reach) fn(s, d, px, py, dx / s.length, dy / s.length);
        }
      }
    }
  }

  const ends = new Set();
  for (const { x, y, streets } of tiles) {
    const ox = x * extent;
    const oy = y * extent;
    for (let i = 0; i < streets.length;) {
      const kind = streets[i];
      const oneway = streets[i + 1];
      const count = streets[i + 2];
      let before = -1;
      for (let k = 0; k < count; k++) {
        const id = node(ox + streets[i + 3 + k * 2], oy + streets[i + 4 + k * 2]);
        if (before >= 0) addSegment(before, id, kind, oneway);
        if (k === 0 || k === count - 1) ends.add(id);
        before = id;
      }
      i += 3 + count * 2;
    }
  }
  for (const id of ends) {
    if (!links[id].length) continue;
    const tram = links[id][0][2] === STREET.tram;
    const joins = [];
    near(nx[id], ny[id], JOIN, (s, d) => {
      if (s.a !== id && s.b !== id && (s.kind === STREET.tram) === tram) joins.push([s, d]);
    });
    for (const [s] of joins) {
      const toA = Math.hypot(nx[s.a] - nx[id], ny[s.a] - ny[id]);
      const toB = Math.hypot(nx[s.b] - nx[id], ny[s.b] - ny[id]);
      links[id].push([s.a, toA * weight(s, false), s.kind], [s.b, toB * weight(s, true), s.kind]);
      links[s.a].push([id, toA * weight(s, true), s.kind]);
      links[s.b].push([id, toB * weight(s, false), s.kind]);
    }
  }

  return {
    size: segs.length,

    /**
     * Najbliższe ulice (albo tory), od najlepszej. `dir` to spodziewany kierunek jazdy [dx, dy]; pod prąd wybieramy
     * tylko w ostateczności. Każdy wynik to punkt na ulicy i kierunek ruchu po niej.
     */
    candidates(x, y, { tram = false, dir = null, reach }) {
      const found = [];
      near(x, y, reach, (seg, d, px, py, dx, dy) => {
        if ((seg.kind === STREET.tram) !== tram) return;
        let sign = seg.oneway || 1;
        let cost = d * (seg.kind === STREET.service ? 1.4 : 1);
        if (dir) {
          const along = dir[0] * dx + dir[1] * dy;
          if (!seg.oneway) sign = along < 0 ? -1 : 1;
          else if (along * sign < -0.2) cost += reach;
          // Przecznica bywa bliżej niż ulica, którą pojazd naprawdę jedzie.
          cost += (1 - Math.abs(along)) * reach * 0.4;
        }
        found.push({ seg, cost, d, x: px, y: py, dir: [dx * sign, dy * sign], twoWay: !seg.oneway });
      });
      return found.sort((a, b) => a.cost - b.cost);
    },

    snap(x, y, options) { return this.candidates(x, y, options)[0] || null; },

    /** Droga po ulicach między dwoma wynikami `snap`: [x, y, …] albo null, gdy dłuższa niż `limit`. */
    route(from, to, { limit, uTurn = 0 }) {
      if (from.seg === to.seg) return [from.x, from.y, to.x, to.y];
      const tram = from.seg.kind === STREET.tram;
      const cost = new Map();
      const prev = new Map();
      const done = new Set();
      const open = new Set();
      const leave = (id, forward) => {
        const dx = nx[id] - from.x;
        const dy = ny[id] - from.y;
        const back = dx * from.dir[0] + dy * from.dir[1] < 0 ? uTurn : 0;
        const c = Math.hypot(dx, dy) * weight(from.seg, forward) + back;
        if (c < (cost.get(id) ?? Infinity)) { cost.set(id, c); open.add(id); }
      };
      leave(from.seg.a, false);
      leave(from.seg.b, true);
      const arrive = (id) => {
        if (id !== to.seg.a && id !== to.seg.b) return Infinity;
        return Math.hypot(nx[id] - to.x, ny[id] - to.y) * weight(to.seg, id === to.seg.a);
      };
      let best = limit;
      let last = -1;
      while (open.size) {
        let id = -1;
        let c = Infinity;
        for (const o of open) if (cost.get(o) < c) [id, c] = [o, cost.get(o)];
        open.delete(id);
        if (c >= best) break;
        done.add(id);
        const total = c + arrive(id);
        if (total < best) [best, last] = [total, id];
        for (const [next, step, kind] of links[id]) {
          if (done.has(next) || (kind === STREET.tram) !== tram) continue;
          const through = c + step;
          if (through < best && through < (cost.get(next) ?? Infinity)) {
            cost.set(next, through);
            prev.set(next, id);
            open.add(next);
          }
        }
      }
      if (last < 0) return null;
      const out = [to.y, to.x];
      for (let id = last; id !== undefined; id = prev.get(id)) out.push(ny[id], nx[id]);
      out.push(from.y, from.x);
      return out.reverse();
    }
  };
}
