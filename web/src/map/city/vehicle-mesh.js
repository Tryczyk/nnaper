/** Materiały: malowanie, szyba, ciemne części, światło przednie, tylne, jasny dach, wyświetlacz linii. */
const M = { paint: 0, glass: 1, dark: 2, head: 3, tail: 4, roof: 5, sign: 6 };

/** Przód patrzy w +x, prawa strona to +y (na mapie oś y biegnie na południe). Wymiary w metrach. */
function createMesh() {
  const verts = [];
  const idx = [];
  function face(pts, mat) {
    const [a, b, c] = pts;
    const u = [b[0] - a[0], b[1] - a[1], b[2] - a[2]];
    const v = [c[0] - a[0], c[1] - a[1], c[2] - a[2]];
    const n = [u[1] * v[2] - u[2] * v[1], u[2] * v[0] - u[0] * v[2], u[0] * v[1] - u[1] * v[0]];
    const l = Math.hypot(...n) || 1;
    const f = verts.length / 7;
    for (const p of pts) verts.push(...p, mat, n[0] / l, n[1] / l, n[2] / l);
    for (let i = 2; i < pts.length; i++) idx.push(f, f + i - 1, f + i);
  }
  const mesh = {
    face,
    box(x0, x1, y0, y1, z0, z1, mat) {
      face([[x1, y0, z0], [x1, y1, z0], [x1, y1, z1], [x1, y0, z1]], mat);
      face([[x0, y1, z0], [x0, y0, z0], [x0, y0, z1], [x0, y1, z1]], mat);
      face([[x1, y1, z0], [x0, y1, z0], [x0, y1, z1], [x1, y1, z1]], mat);
      face([[x0, y0, z0], [x1, y0, z0], [x1, y0, z1], [x0, y0, z1]], mat);
      face([[x0, y0, z1], [x1, y0, z1], [x1, y1, z1], [x0, y1, z1]], mat);
    },
    /** Prostokąt na boku: `side` +1 to prawa ściana, -1 lewa. */
    side(side, y, x0, x1, z0, z1, mat) {
      const p = [[x1, y * side, z0], [x0, y * side, z0], [x0, y * side, z1], [x1, y * side, z1]];
      face(side > 0 ? p : p.reverse(), mat);
    },
    /** Prostokąt na przodzie (`dir` +1) albo z tyłu. */
    end(dir, x, y0, y1, z0, z1, mat) {
      const p = [[x, y0, z0], [x, y1, z0], [x, y1, z1], [x, y0, z1]];
      face(dir > 0 ? p : p.reverse(), mat);
    },
    /** Pudło o przekroju ze ściętymi krawędziami dachu; `cuts` to kolejne [x, zwężenie]. */
    hull(cuts, w, z0, zWall, zTop, roofW) {
      const ring = ([x, k]) => [[x, w * k, z0], [x, w * k, zWall], [x, roofW * k, zTop], [x, -roofW * k, zTop], [x, -w * k, zWall], [x, -w * k, z0]];
      for (let i = 1; i < cuts.length; i++) {
        const a = ring(cuts[i - 1]);
        const b = ring(cuts[i]);
        for (let j = 0; j < 5; j++) face([b[j], a[j], a[j + 1], b[j + 1]], j === 0 || j === 4 ? M.paint : M.roof);
      }
      face([...ring(cuts.at(-1))].reverse(), M.paint);
      face(ring(cuts[0]), M.paint);
    },
    wheel(x, w, r) {
      for (const side of [1, -1]) {
        const pts = [];
        for (let i = 0; i < 8; i++) {
          const a = (i / 8) * Math.PI * 2 * -side;
          pts.push([x + Math.cos(a) * r, w * side, r + Math.sin(a) * r]);
        }
        face(pts, M.dark);
      }
    },
    finish: () => ({ verts: new Float32Array(verts), idx: new Uint16Array(idx) })
  };
  return mesh;
}

function windows(m, side, w, from, to, z0, z1, pitch) {
  for (let x = from; x + pitch * 0.5 < to; x += pitch) m.side(side, w, x + 0.06, Math.min(to, x + pitch) - 0.06, z0, z1, M.glass);
}

export function buildBus() {
  const m = createMesh();
  const w = 1.275;
  m.hull([[-6, 1], [6, 1]], w, 0.32, 2.8, 3.05, 1.12);
  windows(m, -1, w + 0.012, -5.6, 5.5, 1.3, 2.5, 1.58);
  windows(m, 1, w + 0.012, -5.6, 5.5, 1.3, 2.5, 1.58);
  for (const x of [-3.9, 0.1, 4.6]) m.side(1, w + 0.02, x, x + 1.15, 0.42, 2.5, M.glass);
  m.end(1, 6.012, -1.16, 1.16, 1.05, 2.45, M.glass);
  m.end(1, 6.014, -0.85, 0.85, 2.52, 2.78, M.sign);
  m.end(-1, -6.012, -0.95, 0.95, 1.6, 2.4, M.glass);
  for (const s of [-1, 1]) {
    m.end(1, 6.016, Math.min(s * 0.7, s * 1.1), Math.max(s * 0.7, s * 1.1), 0.62, 0.82, M.head);
    m.end(-1, -6.016, Math.min(s * 0.95, s * 1.15), Math.max(s * 0.95, s * 1.15), 0.8, 1.25, M.tail);
  }
  for (const x of [3.35, -2.75]) m.wheel(x, w + 0.016, 0.5);
  m.box(-3.4, -0.6, -0.8, 0.8, 3.05, 3.3, M.roof);
  return m.finish();
}

/** Dwa drążki trolejbusu sięgające do sieci. */
export function buildPoles() {
  const m = createMesh();
  for (const y of [-0.3, 0.3]) {
    const t = 0.05;
    const a = [-1.2, y, 3.3];
    const b = [-6.4, y, 5.6];
    m.face([[a[0], y - t, a[2]], [a[0], y + t, a[2]], [b[0], y + t, b[2]], [b[0], y - t, b[2]]], M.dark);
    m.face([[a[0], y, a[2] - t], [b[0], y, b[2] - t], [b[0], y, b[2] + t], [a[0], y, a[2] + t]], M.dark);
  }
  return m.finish();
}

const TRAM_W = 1.2;

/** Człon z kabiną; tylny człon tramwaju to ten sam model obrócony o 180 stopni. */
export function buildTramCab() {
  const m = createMesh();
  m.hull([[-4.6, 1], [3.5, 1], [4.7, 0.78]], TRAM_W, 0.3, 2.9, 3.35, 0.95);
  for (const s of [-1, 1]) {
    windows(m, s, TRAM_W + 0.012, -4.3, 3.2, 1.25, 2.55, 1.5);
    m.side(s, TRAM_W + 0.02, -1.3, 0.1, 0.42, 2.55, M.glass);
    m.end(1, 4.72, Math.min(s * 0.5, s * 0.85), Math.max(s * 0.5, s * 0.85), 0.75, 0.98, M.head);
  }
  m.end(1, 4.715, -0.82, 0.82, 1.25, 2.6, M.glass);
  m.end(1, 4.718, -0.55, 0.55, 2.68, 2.88, M.sign);
  m.box(-3.4, 1.6, -0.7, 0.7, 3.35, 3.6, M.roof);
  m.box(-3, 2.2, -1.02, 1.02, 0.08, 0.3, M.dark);
  return m.finish();
}

export function buildTramMiddle() {
  const m = createMesh();
  m.hull([[-4.6, 1], [4.6, 1]], TRAM_W, 0.3, 2.9, 3.35, 0.95);
  for (const s of [-1, 1]) {
    windows(m, s, TRAM_W + 0.012, -4.3, 4.3, 1.25, 2.55, 1.43);
    for (const x of [-2.4, 1]) m.side(s, TRAM_W + 0.02, x, x + 1.4, 0.42, 2.55, M.glass);
  }
  // Harmonijki do sąsiednich członów i pantograf.
  m.box(-5.1, -4.6, -1.05, 1.05, 0.4, 3.2, M.dark);
  m.box(4.6, 5.1, -1.05, 1.05, 0.4, 3.2, M.dark);
  m.box(-2, 2, -0.7, 0.7, 3.35, 3.55, M.roof);
  m.face([[0.9, -0.08, 3.5], [0.9, 0.08, 3.5], [-0.5, 0.08, 4.5], [-0.5, -0.08, 4.5]], M.dark);
  m.face([[-0.5, -0.08, 4.5], [-0.5, 0.08, 4.5], [0.7, 0.08, 5.3], [0.7, -0.08, 5.3]], M.dark);
  m.box(0.6, 0.8, -0.8, 0.8, 5.27, 5.35, M.dark);
  m.box(-3, 3, -1.02, 1.02, 0.08, 0.3, M.dark);
  return m.finish();
}

// Barwy taborów w przybliżeniu; reszta sieci dostaje czerwony.
const LIVERIES = [
  [/gdynia/i, [0.1, 0.42, 0.66]], [/krak/i, [0.12, 0.38, 0.72]], [/pozna/i, [0.16, 0.5, 0.27]], [/szczecin/i, [0.12, 0.27, 0.58]],
  [/toru/i, [0.13, 0.33, 0.68]], [/lublin/i, [0.2, 0.52, 0.3]], [/legnic/i, [0.85, 0.6, 0.12]], [/bydgoszcz/i, [0.78, 0.2, 0.16]]
];
const DEFAULT_LIVERY = [0.76, 0.13, 0.13];

export const liveryOf = (operator) => LIVERIES.find(([re]) => re.test(operator || ''))?.[1] || DEFAULT_LIVERY;
