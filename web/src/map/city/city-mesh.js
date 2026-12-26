/**
 * Geometria miasta 3D z jednego kafelka z14 (schemat OpenMapTiles). Czyste funkcje bez DOM i WebGL:
 * liczy je worker, a testy uruchamiają wprost.
 *
 * Układ: x, y w jednostkach kafelka (0..4096, y w dół), wysokość w metrach.
 */
import earcut from 'earcut';
import { classifyRings } from '@mapbox/vector-tile';
import { ROAD_WIDTH_M } from '../basemap-theme.js';
import { packStreet, STREET } from './street-graph.js';

export const EXTENT = 4096;
/** Mnożniki zapisu współrzędnych jako liczb całkowitych (shader dzieli przez te same wartości). */
export const XY_SCALE = 4;
export const Z_SCALE = 20;
export const UV_SCALE = 64;
export const VERTEX_BYTES = 24;

export const MATERIAL = Object.freeze({ plaster: 0, block: 1, office: 2, brick: 3, hall: 4, roofTile: 5, roofFlat: 6 });

const TILE_BUFFER = 64;
const MAX_TREES = 9000;
const MAX_CARS = 2200;
const MAX_LAMPS = 1600;
const FLOOR_M = 3.2;

const PLASTER = [[226, 214, 190], [235, 226, 205], [219, 196, 160], [224, 205, 196], [214, 209, 199], [205, 190, 168], [231, 219, 180], [198, 186, 176]];
const BLOCK = [[222, 219, 212], [208, 208, 204], [229, 221, 201], [203, 211, 214], [226, 212, 196]];
const OFFICE = [[150, 158, 164], [176, 178, 178], [132, 140, 148]];
const HALL = [[186, 188, 188], [170, 176, 180], [200, 194, 184]];
const BRICK = [[164, 92, 72], [152, 84, 68], [172, 104, 80]];
const TILE = [[186, 92, 62], [172, 82, 58], [196, 108, 74], [150, 74, 58], [128, 78, 66]];
const FLAT = [[150, 147, 141], [136, 134, 130], [164, 160, 152], [122, 122, 122]];
const CARS = [[232, 232, 230], [40, 42, 46], [120, 124, 130], [178, 182, 186], [52, 74, 112], [140, 38, 34], [84, 92, 84], [206, 204, 196]];

const NAMED_COLORS = {
  white: [240, 238, 232], black: [48, 46, 46], gray: [140, 140, 138], grey: [140, 140, 138], red: [170, 70, 56], brown: [128, 88, 66],
  yellow: [226, 200, 120], orange: [214, 140, 84], beige: [226, 214, 188], green: [120, 144, 108], blue: [110, 138, 170], silver: [188, 190, 192]
};

/** Szybki, powtarzalny szum: ten sam budynek wygląda tak samo po każdym wczytaniu. */
export function hash(a, b = 0) {
  let h = Math.imul(a | 0, 374761393) ^ Math.imul(b | 0, 668265263);
  h = Math.imul(h ^ (h >>> 13), 1274126177);
  return ((h ^ (h >>> 16)) >>> 0) / 4294967296;
}

export function parseColor(value) {
  const s = String(value || '').trim().toLowerCase();
  if (NAMED_COLORS[s]) return NAMED_COLORS[s];
  const m = /^#?([0-9a-f]{6}|[0-9a-f]{3})$/.exec(s);
  if (!m) return null;
  const hex = m[1].length === 3 ? [...m[1]].map((c) => c + c).join('') : m[1];
  const n = parseInt(hex, 16);
  // Kolory z OSM bywają jaskrawe; lekkie przygaszenie trzyma je w jednej palecie z resztą miasta.
  const rgb = [n >> 16, (n >> 8) & 255, n & 255];
  const grey = (rgb[0] + rgb[1] + rgb[2]) / 3;
  return rgb.map((c) => Math.round(Math.min(236, Math.max(36, c * 0.78 + grey * 0.22))));
}

export function signedArea(ring) {
  let s = 0;
  for (let i = 0, j = ring.length - 1; i < ring.length; j = i++) s += (ring[j].x - ring[i].x) * (ring[i].y + ring[j].y);
  return s / 2;
}

/** Usuwa punkt domykający, powtórzenia i punkty leżące na prostej. */
function cleanRing(ring) {
  const pts = [];
  for (const p of ring) {
    const last = pts[pts.length - 1];
    if (!last || last.x !== p.x || last.y !== p.y) pts.push({ x: p.x, y: p.y });
  }
  if (pts.length > 1 && pts[0].x === pts[pts.length - 1].x && pts[0].y === pts[pts.length - 1].y) pts.pop();
  if (pts.length < 4) return pts;
  return pts.filter((p, i) => {
    const a = pts[(i + pts.length - 1) % pts.length];
    const b = pts[(i + 1) % pts.length];
    return Math.abs((p.x - a.x) * (b.y - p.y) - (p.y - a.y) * (b.x - p.x)) > 0.5;
  });
}

/** Część wielokąta po stronie n·p >= c. */
function clipHalfPlane(ring, nx, ny, c) {
  const out = [];
  for (let i = 0; i < ring.length; i++) {
    const a = ring[i];
    const b = ring[(i + 1) % ring.length];
    const da = nx * a.x + ny * a.y - c;
    const db = nx * b.x + ny * b.y - c;
    if (da >= 0) out.push(a);
    if ((da > 0 && db < 0) || (da < 0 && db > 0)) {
      const t = da / (da - db);
      out.push({ x: a.x + (b.x - a.x) * t, y: a.y + (b.y - a.y) * t });
    }
  }
  return out;
}

function clipToTile(ring) {
  let r = clipHalfPlane(ring, 1, 0, 0);
  if (r.length) r = clipHalfPlane(r, -1, 0, -EXTENT);
  if (r.length) r = clipHalfPlane(r, 0, 1, 0);
  if (r.length) r = clipHalfPlane(r, 0, -1, -EXTENT);
  return r;
}

/**
 * Budynek na granicy kafelków trafia do dokładnie jednego z nich, a za duży na margines kafelka jest dzielony.
 * @returns {'own'|'skip'|'clip'}
 */
export function tileOwnership(b) {
  let clip = false;
  for (const [lo, hi] of [[b.minX, b.maxX], [b.minY, b.maxY]]) {
    if (hi <= 0 || lo >= EXTENT) return 'skip';
    const overLow = lo < 0;
    const overHigh = hi > EXTENT;
    if (!overLow && !overHigh) continue;
    if (overLow && overHigh) { clip = true; continue; }
    const outside = overLow ? -lo : hi - EXTENT;
    const inside = overLow ? hi : EXTENT - lo;
    if (outside >= TILE_BUFFER - 1) {
      if (inside < TILE_BUFFER - 1) return 'skip';
      clip = true;
    } else if (inside < TILE_BUFFER - 1 && (outside > inside || (outside === inside && overLow))) {
      return 'skip';
    }
  }
  return clip ? 'clip' : 'own';
}

function bounds(ring) {
  const b = { minX: Infinity, minY: Infinity, maxX: -Infinity, maxY: -Infinity };
  for (const p of ring) {
    if (p.x < b.minX) b.minX = p.x;
    if (p.x > b.maxX) b.maxX = p.x;
    if (p.y < b.minY) b.minY = p.y;
    if (p.y > b.maxY) b.maxY = p.y;
  }
  return b;
}

/** Najmniejszy prostokąt oparty o któryś z boków: daje kierunek kalenicy i szerokość budynku. */
export function orientedBox(ring) {
  let best = null;
  for (let i = 0; i < ring.length; i++) {
    const a = ring[i];
    const b = ring[(i + 1) % ring.length];
    const len = Math.hypot(b.x - a.x, b.y - a.y);
    if (len < 1) continue;
    const ux = (b.x - a.x) / len;
    const uy = (b.y - a.y) / len;
    let minU = Infinity, maxU = -Infinity, minV = Infinity, maxV = -Infinity;
    for (const p of ring) {
      const u = p.x * ux + p.y * uy;
      const v = -p.x * uy + p.y * ux;
      if (u < minU) minU = u;
      if (u > maxU) maxU = u;
      if (v < minV) minV = v;
      if (v > maxV) maxV = v;
    }
    const w = maxU - minU;
    const h = maxV - minV;
    if (!best || w * h < best.area) {
      best = w >= h
        ? { area: w * h, length: w, width: h, nx: -uy, ny: ux, mid: (minV + maxV) / 2 }
        : { area: w * h, length: h, width: w, nx: ux, ny: uy, mid: (minU + maxU) / 2 };
    }
  }
  return best;
}

/** Obrys odsunięty do środka o `d`; null, gdy kształt by się zapadł. */
export function insetRing(ring, d) {
  const n = ring.length;
  const out = [];
  const sign = signedArea(ring) > 0 ? 1 : -1;
  for (let i = 0; i < n; i++) {
    const a = ring[(i + n - 1) % n];
    const p = ring[i];
    const b = ring[(i + 1) % n];
    const l1 = Math.hypot(p.x - a.x, p.y - a.y);
    const l2 = Math.hypot(b.x - p.x, b.y - p.y);
    if (l1 < 0.01 || l2 < 0.01) return null;
    const n1x = (sign * -(p.y - a.y)) / l1;
    const n1y = (sign * (p.x - a.x)) / l1;
    const n2x = (sign * -(b.y - p.y)) / l2;
    const n2y = (sign * (b.x - p.x)) / l2;
    const k = 1 + n1x * n2x + n1y * n2y;
    if (k < 0.25) return null;
    out.push({ x: p.x + ((n1x + n2x) * d) / k, y: p.y + ((n1y + n2y) * d) / k });
  }
  for (let i = 0; i < n; i++) {
    const j = (i + 1) % n;
    if ((ring[j].x - ring[i].x) * (out[j].x - out[i].x) + (ring[j].y - ring[i].y) * (out[j].y - out[i].y) <= 0) return null;
  }
  const area = signedArea(out) * sign;
  return area > 0 && area < signedArea(ring) * sign ? out : null;
}

/** Rosnący bufor wierzchołków i indeksów (bez pośrednich tablic obiektów). */
class MeshWriter {
  constructor() {
    this.capacity = 4096;
    this.count = 0;
    this.buffer = new ArrayBuffer(this.capacity * VERTEX_BYTES);
    this.view = new DataView(this.buffer);
    this.indices = new Uint32Array(8192);
    this.indexCount = 0;
  }

  vertex(x, y, z, nx, ny, nz, material, u, v, color, seed, floors) {
    if (this.count === this.capacity) {
      this.capacity *= 2;
      const next = new ArrayBuffer(this.capacity * VERTEX_BYTES);
      new Uint8Array(next).set(new Uint8Array(this.buffer));
      this.buffer = next;
      this.view = new DataView(next);
    }
    const d = this.view;
    const o = this.count * VERTEX_BYTES;
    d.setInt16(o, Math.round(x * XY_SCALE), true);
    d.setInt16(o + 2, Math.round(y * XY_SCALE), true);
    d.setUint16(o + 4, Math.min(32767, Math.max(0, Math.round(z * Z_SCALE))), true);
    d.setUint16(o + 6, seed & 65535, true);
    d.setInt8(o + 8, Math.round(nx * 127));
    d.setInt8(o + 9, Math.round(ny * 127));
    d.setInt8(o + 10, Math.round(nz * 127));
    d.setInt8(o + 11, 0);
    d.setUint16(o + 12, Math.min(65535, Math.round(u * UV_SCALE)), true);
    d.setUint16(o + 14, Math.min(65535, Math.round(v * UV_SCALE)), true);
    d.setUint8(o + 16, color[0]);
    d.setUint8(o + 17, color[1]);
    d.setUint8(o + 18, color[2]);
    d.setUint8(o + 19, 255);
    d.setUint8(o + 20, material);
    d.setUint8(o + 21, Math.min(255, floors));
    d.setUint16(o + 22, 0, true);
    return this.count++;
  }

  triangle(a, b, c) {
    if (this.indexCount + 3 > this.indices.length) {
      const next = new Uint32Array(this.indices.length * 2);
      next.set(this.indices);
      this.indices = next;
    }
    this.indices[this.indexCount++] = a;
    this.indices[this.indexCount++] = b;
    this.indices[this.indexCount++] = c;
  }

  finish() {
    return { vertices: this.buffer.slice(0, this.count * VERTEX_BYTES), indices: this.indices.slice(0, this.indexCount) };
  }
}

function pick(list, r) {
  return list[Math.min(list.length - 1, Math.floor(r * list.length))];
}

function onTileEdge(a, b) {
  return (a.x === b.x && (a.x === 0 || a.x === EXTENT)) || (a.y === b.y && (a.y === 0 || a.y === EXTENT));
}

/** Ściany; `topAt` podaje wysokość górnej krawędzi (szczyty dachów dwuspadowych). */
function addWalls(mesh, ring, style, base, topAt, mpu, skipEdge, courtyard = false) {
  // Ściany dziedzińca patrzą do środka otworu, zewnętrzne na zewnątrz obrysu.
  const sign = (signedArea(ring) > 0) === courtyard ? -1 : 1;
  const bay = style.material === MATERIAL.brick ? 4.6 : style.material === MATERIAL.hall ? 5.5 : style.material === MATERIAL.office ? 2.4 : 2.8;
  for (let i = 0; i < ring.length; i++) {
    const a = ring[i];
    const b = ring[(i + 1) % ring.length];
    if (skipEdge?.(a, b)) continue;
    const len = Math.hypot(b.x - a.x, b.y - a.y);
    if (len < 0.3) continue;
    const nx = (sign * (b.y - a.y)) / len;
    const ny = (sign * -(b.x - a.x)) / len;
    const cols = Math.floor((len * mpu) / bay);
    const za = topAt(a);
    const zb = topAt(b);
    const wall = Math.max(0.5, style.eave - base);
    const v = (z) => ((z - base) / wall) * style.floors;
    // Na każdej ścianie inne okna świecą w nocy.
    const seed = (style.seed + i * 977) & 65535;
    const put = (p, z, u) => mesh.vertex(p.x, p.y, z, nx, ny, 0, style.material, u, v(z), style.wall, seed, style.floors);
    const v0 = put(a, base, 0);
    const v1 = put(b, base, cols);
    const v2 = put(b, zb, cols);
    const v3 = put(a, za, 0);
    mesh.triangle(v0, v1, v2);
    mesh.triangle(v0, v2, v3);
  }
}

function addCap(mesh, rings, zAt, normal, material, color, seed, mpu) {
  const flat = [];
  const holes = [];
  const pts = [];
  rings.forEach((ring, i) => {
    if (i) holes.push(pts.length);
    for (const p of ring) {
      flat.push(p.x, p.y);
      pts.push(p);
    }
  });
  const tris = earcut(flat, holes);
  if (!tris.length) return;
  // u i v dachu to metry w poprzek i wzdłuż spadku: z nich shader rysuje rzędy dachówek.
  const hx = normal[0];
  const hy = normal[1];
  const hl = Math.hypot(hx, hy) || 1;
  let minU = Infinity, minV = Infinity;
  for (const p of pts) {
    minU = Math.min(minU, (-p.x * hy + p.y * hx) / hl);
    minV = Math.min(minV, (p.x * hx + p.y * hy) / hl);
  }
  const first = mesh.count;
  for (const p of pts) {
    mesh.vertex(p.x, p.y, zAt(p), normal[0], normal[1], normal[2], material,
      ((-p.x * hy + p.y * hx) / hl - minU) * mpu, ((p.x * hx + p.y * hy) / hl - minV) * mpu, color, seed, 0);
  }
  for (let i = 0; i < tris.length; i += 3) mesh.triangle(first + tris[i], first + tris[i + 1], first + tris[i + 2]);
}

function gableRoof(mesh, ring, box, style, base, rise, mpu, skipEdge) {
  const half = box.width / 2;
  const topAt = (p) => style.eave + rise * Math.max(0, 1 - Math.abs(p.x * box.nx + p.y * box.ny - box.mid) / half);
  const slope = Math.hypot(rise, half * mpu);
  for (const side of [1, -1]) {
    const part = cleanRing(clipHalfPlane(ring, side * box.nx, side * box.ny, side * box.mid));
    if (part.length < 3) continue;
    const onRidge = (p) => Math.abs(p.x * box.nx + p.y * box.ny - box.mid) < 0.05;
    addWalls(mesh, part, style, base, topAt, mpu, (a, b) => (onRidge(a) && onRidge(b)) || skipEdge?.(a, b));
    addCap(mesh, [part], topAt, [(side * box.nx * rise) / slope, (side * box.ny * rise) / slope, (half * mpu) / slope], MATERIAL.roofTile, style.roof, style.seed, mpu);
  }
}

/** Dach spadzisty z każdej strony, płaski na środku; pasuje do budynków w kształcie L i U. */
function hipRoof(mesh, ring, style, base, mpu, skipEdge) {
  for (const depth of [5.5, 4, 2.8, 1.8]) {
    const inner = insetRing(ring, depth / mpu);
    if (!inner) continue;
    const rise = depth * 0.85;
    addWalls(mesh, ring, style, base, () => style.eave, mpu, skipEdge);
    const sign = signedArea(ring) > 0 ? 1 : -1;
    const slope = Math.hypot(rise, depth);
    for (let i = 0; i < ring.length; i++) {
      const j = (i + 1) % ring.length;
      const len = Math.hypot(ring[j].x - ring[i].x, ring[j].y - ring[i].y);
      if (len < 0.3) continue;
      const nx = (((sign * (ring[j].y - ring[i].y)) / len) * rise) / slope;
      const ny = (((sign * -(ring[j].x - ring[i].x)) / len) * rise) / slope;
      const nz = depth / slope;
      const put = (p, z, u, v) => mesh.vertex(p.x, p.y, z, nx, ny, nz, MATERIAL.roofTile, u, v, style.roof, style.seed, 0);
      const a = put(ring[i], style.eave, 0, 0);
      const b = put(ring[j], style.eave, len * mpu, 0);
      const c = put(inner[j], style.eave + rise, len * mpu, slope);
      const d = put(inner[i], style.eave + rise, 0, slope);
      mesh.triangle(a, b, c);
      mesh.triangle(a, c, d);
    }
    addCap(mesh, [inner], () => style.eave + rise, [0, 0, 1], MATERIAL.roofTile, style.roof.map((c) => Math.round(c * 0.92)), style.seed, mpu);
    return true;
  }
  return false;
}

/** Dobór wyglądu: OSM w kafelkach podaje obrys, wysokość i czasem kolor, reszta wynika z proporcji budynku. */
export function classifyBuilding({ areaM2, widthM, lengthM, height, church, zone, holes }) {
  if (church) return { material: MATERIAL.brick, roof: holes ? 'flat' : 'steep' };
  if (zone === 'industrial' && areaM2 > 260) return { material: MATERIAL.hall, roof: 'flat' };
  if (areaM2 > 2200 && height < 14) return { material: MATERIAL.hall, roof: 'flat' };
  if (height > 34) return { material: areaM2 > 700 ? MATERIAL.block : MATERIAL.office, roof: 'flat' };
  if (height > 21) return { material: MATERIAL.block, roof: 'flat' };
  const slab = lengthM > 38 && widthM > 9 && widthM < 17 && height > 10;
  if (slab && zone !== 'old') return { material: MATERIAL.block, roof: 'flat' };
  if (areaM2 > 1600) return { material: zone === 'commercial' ? MATERIAL.office : MATERIAL.plaster, roof: 'flat' };
  return { material: MATERIAL.plaster, roof: holes ? 'flat' : 'pitched' };
}

function addBuilding(mesh, rings, info, mpu) {
  const outer = rings[0];
  const box = orientedBox(outer);
  if (!box) return;
  const areaM2 = Math.abs(signedArea(outer)) * mpu * mpu;
  if (areaM2 < 6) return;
  const { base, church, zone, colour, clipped } = info;
  const height = Math.max(base + 2.4, info.height);
  const holes = rings.length > 1;
  const seed = Math.floor(hash(info.keyX, info.keyY) * 65535);
  const r1 = hash(seed, 1);
  const r2 = hash(seed, 2);
  const kind = classifyBuilding({ areaM2, widthM: box.width * mpu, lengthM: box.length * mpu, height, church, zone, holes });
  const palette = [PLASTER, BLOCK, OFFICE, BRICK, HALL][kind.material];
  const widthM = box.width * mpu;
  const fill = Math.abs(signedArea(outer)) / Math.max(1, box.area);
  const pitched = kind.roof !== 'flat' && base < 0.5 && height > 2.8 && !clipped;
  const gable = pitched && widthM < (church ? 34 : 17) && fill > (church ? 0.45 : 0.72);
  let rise = 0;
  if (gable) rise = Math.min(widthM * (church ? 0.62 : 0.4), church ? 16 : 6.5, height * 0.6);
  const eave = pitched ? Math.max(base + 2.4, height - (gable ? rise * 0.6 : 2.5)) : height;
  const style = {
    material: kind.material,
    wall: colour || pick(palette, r1),
    roof: kind.roof === 'flat' ? pick(FLAT, r2) : pick(TILE, r2),
    eave,
    floors: Math.max(1, Math.round((eave - base) / (church ? 7 : kind.material === MATERIAL.hall ? 4.5 : FLOOR_M))),
    seed
  };
  const skipEdge = clipped ? onTileEdge : null;

  if (gable) {
    gableRoof(mesh, outer, box, style, base, rise, mpu, skipEdge);
    return;
  }
  if (pitched && hipRoof(mesh, outer, style, base, mpu, skipEdge)) return;
  rings.forEach((ring, i) => addWalls(mesh, ring, style, base, () => eave, mpu, skipEdge, i > 0));
  addCap(mesh, rings, () => eave, [0, 0, 1], MATERIAL.roofFlat, pick(FLAT, r2), seed, mpu);
}

/** Siatka zajętości: drzewa i auta nie mogą stać w budynku, na jezdni ani w wodzie. */
class OccupancyGrid {
  constructor(size = 1024) {
    this.size = size;
    this.k = size / EXTENT;
    this.cells = new Uint8Array(size * size);
  }

  fill(rings, bit) {
    const { size, k, cells } = this;
    let minY = Infinity, maxY = -Infinity;
    for (const p of rings[0]) {
      minY = Math.min(minY, p.y);
      maxY = Math.max(maxY, p.y);
    }
    const y0 = Math.max(0, Math.floor(minY * k));
    const y1 = Math.min(size - 1, Math.ceil(maxY * k));
    const xs = [];
    for (let gy = y0; gy <= y1; gy++) {
      const y = (gy + 0.5) / k;
      xs.length = 0;
      for (const ring of rings) {
        for (let i = 0, j = ring.length - 1; i < ring.length; j = i++) {
          const a = ring[i];
          const b = ring[j];
          if ((a.y > y) !== (b.y > y)) xs.push(a.x + ((y - a.y) * (b.x - a.x)) / (b.y - a.y));
        }
      }
      xs.sort((a, b) => a - b);
      for (let i = 0; i + 1 < xs.length; i += 2) {
        const x0 = Math.max(0, Math.round(xs[i] * k));
        const x1 = Math.min(size - 1, Math.round(xs[i + 1] * k));
        for (let gx = x0; gx <= x1; gx++) cells[gy * size + gx] |= bit;
      }
    }
  }

  stroke(line, radius, bit) {
    const { size, k, cells } = this;
    const r = Math.max(0, Math.round(radius * k));
    walkLine(line, 1 / k, 0, (x, y) => {
      const cx = Math.round(x * k);
      const cy = Math.round(y * k);
      for (let gy = Math.max(0, cy - r); gy <= Math.min(size - 1, cy + r); gy++) {
        for (let gx = Math.max(0, cx - r); gx <= Math.min(size - 1, cx + r); gx++) cells[gy * size + gx] |= bit;
      }
    });
  }

  at(x, y) {
    if (x < 0 || y < 0 || x >= EXTENT || y >= EXTENT) return 255;
    return this.cells[Math.floor(y * this.k) * this.size + Math.floor(x * this.k)];
  }
}

const OCC = { building: 1, road: 2, water: 4 };

/** Wywołuje fn(x, y, kierunekX, kierunekY, numer) co `step` jednostek. */
function walkLine(line, step, start, fn) {
  let next = start;
  let done = 0;
  let index = 0;
  for (let i = 1; i < line.length; i++) {
    const a = line[i - 1];
    const b = line[i];
    const len = Math.hypot(b.x - a.x, b.y - a.y);
    if (len === 0) continue;
    const dx = (b.x - a.x) / len;
    const dy = (b.y - a.y) / len;
    while (next <= done + len) {
      const t = next - done;
      fn(a.x + dx * t, a.y + dy * t, dx, dy, index++);
      next += step;
    }
    done += len;
  }
}

function eachFeature(layer, fn) {
  if (!layer) return;
  for (let i = 0; i < layer.length; i++) fn(layer.feature(i));
}

function scatterTrees(rings, spacing, chance, grid, mpu, out, coniferShare) {
  const b = bounds(rings[0]);
  const step = spacing / mpu;
  const x0 = Math.floor(Math.max(0, b.minX) / step);
  const x1 = Math.ceil(Math.min(EXTENT, b.maxX) / step);
  const y0 = Math.floor(Math.max(0, b.minY) / step);
  const y1 = Math.ceil(Math.min(EXTENT, b.maxY) / step);
  for (let gy = y0; gy <= y1; gy++) {
    for (let gx = x0; gx <= x1; gx++) {
      if (out.length >= MAX_TREES * 4) return;
      const r = hash(gx * 7919 + 13, gy * 104729 + 7);
      if (r > chance) continue;
      const x = (gx + hash(gx, gy + 5000)) * step;
      const y = (gy + hash(gx + 5000, gy)) * step;
      if (grid.at(x, y) || !insideRings(rings, x, y)) continue;
      const conifer = hash(gx + 31, gy + 77) < coniferShare ? 1 : 0;
      out.push(x, y, 7 + hash(gx + 9, gy + 3) * 8, conifer);
    }
  }
}

function insideRings(rings, x, y) {
  let inside = false;
  for (const ring of rings) {
    for (let i = 0, j = ring.length - 1; i < ring.length; j = i++) {
      const a = ring[i];
      const b = ring[j];
      if ((a.y > y) !== (b.y > y) && x < ((b.x - a.x) * (y - a.y)) / (b.y - a.y) + a.x) inside = !inside;
    }
  }
  return inside;
}

const LIT_ROADS = new Set(['motorway', 'trunk', 'primary', 'secondary', 'tertiary', 'minor', 'service']);

/**
 * @param {Record<string, any>} layers warstwy z VectorTile
 * @param {number} metersPerUnit długość jednostki kafelka w metrach na tej szerokości geograficznej
 */
export function buildCityTile(layers, metersPerUnit) {
  const mpu = metersPerUnit;
  const mesh = new MeshWriter();
  const grid = new OccupancyGrid();
  const trees = [];
  const cars = [];
  const lamps = [];

  const churches = [];
  eachFeature(layers.poi, (f) => {
    if (f.properties.class !== 'place_of_worship') return;
    for (const part of f.loadGeometry()) for (const p of part) churches.push(p);
  });

  const zones = [];
  eachFeature(layers.landuse, (f) => {
    const c = f.properties.class;
    const zone = c === 'industrial' || c === 'railway' || c === 'garages' ? 'industrial' : c === 'commercial' || c === 'retail' ? 'commercial' : null;
    if (!zone) return;
    for (const rings of classifyRings(f.loadGeometry())) zones.push({ zone, rings, b: bounds(rings[0]) });
  });
  const zoneAt = (x, y) => zones.find((z) => x >= z.b.minX && x <= z.b.maxX && y >= z.b.minY && y <= z.b.maxY && insideRings(z.rings, x, y))?.zone || null;

  eachFeature(layers.water, (f) => {
    if (f.properties.brunnel === 'tunnel') return;
    for (const rings of classifyRings(f.loadGeometry())) grid.fill(rings, OCC.water);
  });

  let buildings = 0;
  eachFeature(layers.building, (f) => {
    const props = f.properties;
    if (props.hide_3d) return;
    const height = Number(props.render_height) || 6;
    const base = Number(props.render_min_height) || 0;
    const colour = parseColor(props.colour);
    for (const polygon of classifyRings(f.loadGeometry())) {
      let rings = polygon.map(cleanRing).filter((r) => r.length >= 3);
      if (!rings.length) continue;
      const b = bounds(rings[0]);
      const owner = tileOwnership(b);
      if (base < 3) grid.fill(rings, OCC.building);
      if (owner === 'skip') continue;
      const clipped = owner === 'clip';
      if (clipped) {
        rings = rings.map((r) => cleanRing(clipToTile(r))).filter((r) => r.length >= 3);
        if (!rings.length) continue;
      }
      const cx = (b.minX + b.maxX) / 2;
      const cy = (b.minY + b.maxY) / 2;
      const reach = 6 / mpu;
      const church = (b.maxX - b.minX) * mpu > 12 && churches.some((p) => p.x > b.minX - reach && p.x < b.maxX + reach && p.y > b.minY - reach && p.y < b.maxY + reach && insideRings(rings, p.x, p.y));
      addBuilding(mesh, rings, { height, base, colour, church, clipped, zone: zoneAt(cx, cy), keyX: Math.round(cx), keyY: Math.round(cy) }, mpu);
      buildings++;
    }
  });

  const roads = [];
  const streets = [];
  eachFeature(layers.transportation, (f) => {
    const { class: cls, subclass, brunnel, ramp, oneway } = f.properties;
    const tram = cls === 'transit' && subclass === 'tram';
    if (f.type === 2 && (tram || LIT_ROADS.has(cls))) {
      const kind = tram ? STREET.tram : cls === 'service' ? STREET.service : STREET.road;
      for (const line of f.loadGeometry()) packStreet(streets, line, kind, tram ? 0 : Number(oneway) || 0, EXTENT);
    }
    // Deptaki mają latarnie, ale nie mają samochodów.
    const walk = cls === 'path' && subclass === 'pedestrian';
    if (f.type !== 2 || brunnel === 'tunnel' || !(walk || LIT_ROADS.has(cls))) return;
    const width = (ramp ? ROAD_WIDTH_M.ramp : ROAD_WIDTH_M[cls]) || 5;
    for (const line of f.loadGeometry()) {
      roads.push({ cls, width, line, walk, bridge: brunnel === 'bridge' });
      grid.stroke(line, (width / 2 + 0.6) / mpu, OCC.road);
    }
  });

  roads.forEach(({ cls, width, line, walk, bridge }, index) => {
    const inTile = (x, y) => x >= 0 && y >= 0 && x < EXTENT && y < EXTENT;
    if (cls !== 'service') {
      const side = (width / 2 + 1.2) / mpu;
      walkLine(line, 34 / mpu, 12 / mpu, (x, y, dx, dy, i) => {
        const s = i % 2 ? 1 : -1;
        const px = x - dy * side * s;
        const py = y + dx * side * s;
        if (lamps.length < MAX_LAMPS * 2 && inTile(px, py) && !(grid.at(px, py) & OCC.building)) lamps.push(px, py);
      });
    }
    if (walk) return;
    const parking = cls === 'minor' || cls === 'service' || cls === 'tertiary';
    const step = parking ? 6.4 : 30;
    const offset = (parking ? Math.max(1.4, width / 2 - 0.9) : width / 4) / mpu;
    walkLine(line, step / mpu, 5 / mpu, (x, y, dx, dy, i) => {
      if (cars.length >= MAX_CARS * 6 || !inTile(x, y)) return;
      const r = hash(index * 131 + i, i * 17 + index);
      if (r > (parking ? 0.34 : 0.42)) return;
      const s = hash(i, index) > 0.5 ? 1 : -1;
      const px = x - dy * offset * s;
      const py = y + dx * offset * s;
      if (grid.at(px, py) & (OCC.building | OCC.water) && !bridge) return;
      const c = pick(CARS, hash(index + 3, i + 11));
      cars.push(px, py, Math.atan2(dy * -s, dx * -s), c[0], c[1], c[2]);
    });
    if (cls === 'minor' || cls === 'tertiary' || cls === 'secondary') {
      const treeSide = (width / 2 + 3) / mpu;
      walkLine(line, 15 / mpu, 7 / mpu, (x, y, dx, dy, i) => {
        if (trees.length >= MAX_TREES * 4 || hash(index + 91, i * 7) > 0.34) return;
        const s = hash(i + 4, index * 3) > 0.5 ? 1 : -1;
        const px = x - dy * treeSide * s;
        const py = y + dx * treeSide * s;
        if (grid.at(px, py) === 0) trees.push(px, py, 6 + hash(i, index + 8) * 5, 0);
      });
    }
  });

  eachFeature(layers.landcover, (f) => {
    const { class: cls, subclass } = f.properties;
    const wood = cls === 'wood';
    if (!wood && cls !== 'grass') return;
    if (subclass === 'flowerbed' || subclass === 'allotments') return;
    const lush = subclass === 'park' || subclass === 'garden' || subclass === 'scrub';
    for (const rings of classifyRings(f.loadGeometry())) {
      scatterTrees(rings, wood ? 8.5 : 13, wood ? 0.86 : lush ? 0.34 : 0.16, grid, mpu, trees, wood ? 0.4 : 0.08);
    }
  });

  const { vertices, indices } = mesh.finish();
  return {
    vertices,
    indices,
    trees: new Float32Array(trees),
    cars: new Float32Array(cars),
    lamps: new Float32Array(lamps),
    streets: new Int16Array(streets),
    buildings
  };
}
