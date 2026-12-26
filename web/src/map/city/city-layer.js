import { CITY_LAYER_ID, CITY_MIN_ZOOM } from '../basemap-theme.js';
import { cityLight } from './city-light.js';
import { EXTENT, VERTEX_BYTES } from './city-mesh.js';
import {
  BLOB_FS, BLOB_VS, BUILDING_FS, BUILDING_VS, CAR_FS, CAR_VS, COMPOSITE_FS, COMPOSITE_VS,
  LAMP_FS, LAMP_VS, SHADOW_FS, SHADOW_VS, TREE_FS, TREE_VS
} from './city-shaders.js';
import { drawTreeAtlas } from './tree-atlas.js';

const TILE_ZOOM = 14;
const RETRY_MS = 15000;
const GROW_MS = 450;
// Klatka dłuższa niż ~30 ms przez pół sekundy ruchu oznacza, że karta nie nadąża.
const SLOW_FRAME_MS = 30;
const SLOW_FRAMES = 20;
const EARTH_M = 40075016.686;

const QUAD = new Float32Array([-1, -1, 1, -1, -1, 1, 1, 1]);

function smoothstep(a, b, x) {
  const t = Math.min(1, Math.max(0, (x - a) / (b - a)));
  return t * t * (3 - 2 * t);
}

/** main * przesunięcie(tx, ty) * skala(sx, sx, sz), liczone w podwójnej precyzji. */
export function tileMatrix(main, tx, ty, sx, sz) {
  const out = new Float32Array(16);
  for (let r = 0; r < 4; r++) {
    out[r] = main[r] * sx;
    out[4 + r] = main[4 + r] * sx;
    out[8 + r] = main[8 + r] * sz;
    out[12 + r] = main[r] * tx + main[4 + r] * ty + main[12 + r];
  }
  return out;
}

/** Czy bryła kafelka (z budynkami do 120 m) może być widoczna. */
export function isTileVisible(m) {
  const outside = [0, 0, 0, 0, 0];
  for (let i = 0; i < 8; i++) {
    const x = i & 1 ? EXTENT : 0;
    const y = i & 2 ? EXTENT : 0;
    const z = i & 4 ? 120 : 0;
    const cx = m[0] * x + m[4] * y + m[8] * z + m[12];
    const cy = m[1] * x + m[5] * y + m[9] * z + m[13];
    const cw = m[3] * x + m[7] * y + m[11] * z + m[15];
    if (cx < -cw) outside[0]++;
    if (cx > cw) outside[1]++;
    if (cy < -cw) outside[2]++;
    if (cy > cw) outside[3]++;
    if (cw <= 0) outside[4]++;
  }
  return !outside.includes(8);
}

function buildCar() {
  const verts = [];
  const idx = [];
  const add = (x0, x1, y0, y1, z0, z1, glass) => {
    const faces = [
      [[x1, y0], [x1, y1], [1, 0]], [[x0, y1], [x0, y0], [-1, 0]], [[x1, y1], [x0, y1], [0, 1]], [[x0, y0], [x1, y0], [0, -1]]
    ];
    const quad = (pts, n, g) => {
      const f = verts.length / 7;
      for (const p of pts) verts.push(p[0], p[1], p[2], g, n[0], n[1], n[2]);
      idx.push(f, f + 1, f + 2, f, f + 2, f + 3);
    };
    for (const [a, b, n] of faces) quad([[...a, z0], [...b, z0], [...b, z1], [...a, z1]], [n[0], n[1], 0], glass);
    quad([[x0, y0, z1], [x1, y0, z1], [x1, y1, z1], [x0, y1, z1]], [0, 0, 1], 0);
  };
  add(-2.15, 2.15, -0.88, 0.88, 0.25, 0.9, 0);
  add(-1.5, 0.85, -0.76, 0.76, 0.9, 1.45, 1);
  return { verts: new Float32Array(verts), idx: new Uint16Array(idx) };
}

/**
 * Warstwa MapLibre rysująca miasto 3D. Geometrię liczy worker, karta graficzna dostaje gotowe bufory,
 * a nieruchoma mapa nie kosztuje nic: klatki powstają tylko przy ruchu albo dojściu nowego kafelka.
 */
export function createCityLayer({ sources, lowPower = false, vehicles = null, onUnavailable } = {}) {
  const cacheSize = lowPower ? 8 : 20;
  const maxParallel = 2;
  const tiles = new Map();
  let map = null;
  let gl = null;
  let worker = null;
  let programs = null;
  let shared = null;
  let shadow = null;
  let active = false;
  let night = false;
  let light = cityLight({ altitude: 0, azimuth: 0, mode: 'light', followTime: false });
  // 0 = wszystko, 1 = mniej kafelków i bez cieni drzew, 2 = bez cieni, aut i drzew.
  let economy = 0;
  let slowness = 0;
  let lastFrameAt = 0;
  let frame = null;
  let center = 1;
  let streetTiles = '';
  let retryTimer = null;

  function compile(vs, fs) {
    const program = gl.createProgram();
    for (const [type, src] of [[gl.VERTEX_SHADER, vs], [gl.FRAGMENT_SHADER, fs]]) {
      const s = gl.createShader(type);
      gl.shaderSource(s, src);
      gl.compileShader(s);
      if (!gl.getShaderParameter(s, gl.COMPILE_STATUS) && !gl.isContextLost()) throw new Error(gl.getShaderInfoLog(s) || 'shader');
      gl.attachShader(program, s);
    }
    gl.linkProgram(program);
    if (!gl.getProgramParameter(program, gl.LINK_STATUS) && !gl.isContextLost()) throw new Error(gl.getProgramInfoLog(program) || 'program');
    const u = {};
    const count = gl.getProgramParameter(program, gl.ACTIVE_UNIFORMS) || 0;
    for (let i = 0; i < count; i++) {
      const { name } = gl.getActiveUniform(program, i);
      u[name] = gl.getUniformLocation(program, name);
    }
    return { program, u };
  }

  function buffer(data, target = gl.ARRAY_BUFFER) {
    const b = gl.createBuffer();
    gl.bindBuffer(target, b);
    gl.bufferData(target, data, gl.STATIC_DRAW);
    return b;
  }

  function attrib(index, size, type, normalized, stride, offset, divisor = 0) {
    gl.enableVertexAttribArray(index);
    gl.vertexAttribPointer(index, size, type, normalized, stride, offset);
    if (divisor) gl.vertexAttribDivisor(index, divisor);
  }

  function initShared() {
    programs = {
      building: compile(BUILDING_VS, BUILDING_FS),
      shadow: compile(SHADOW_VS, SHADOW_FS),
      composite: compile(COMPOSITE_VS, COMPOSITE_FS),
      blob: compile(BLOB_VS, BLOB_FS),
      tree: compile(TREE_VS, TREE_FS),
      car: compile(CAR_VS, CAR_FS),
      lamp: compile(LAMP_VS, LAMP_FS)
    };
    gl.bindVertexArray(null);
    const car = buildCar();
    shared = { quad: buffer(QUAD), carVerts: buffer(car.verts), carIndex: buffer(car.idx, gl.ELEMENT_ARRAY_BUFFER), carCount: car.idx.length, empty: gl.createVertexArray(), atlas: gl.createTexture() };
    const atlas = drawTreeAtlas();
    gl.bindTexture(gl.TEXTURE_2D, shared.atlas);
    gl.pixelStorei(gl.UNPACK_PREMULTIPLY_ALPHA_WEBGL, true);
    if (atlas) gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, atlas);
    gl.pixelStorei(gl.UNPACK_PREMULTIPLY_ALPHA_WEBGL, false);
    gl.generateMipmap(gl.TEXTURE_2D);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR_MIPMAP_LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    vehicles?.init({ gl, compile, buffer, attrib, quad: shared.quad });
  }

  function uploadTile(entry, tile) {
    const buffers = [];
    const vao = (setup) => {
      const v = gl.createVertexArray();
      gl.bindVertexArray(v);
      setup();
      gl.bindVertexArray(null);
      return v;
    };
    const own = (data, target) => {
      const b = buffer(data, target);
      buffers.push(b);
      return b;
    };
    const gpu = { buffers, vaos: [], indexCount: tile.indices.length };
    if (gpu.indexCount) {
      gpu.building = vao(() => {
        own(tile.vertices);
        attrib(0, 4, gl.SHORT, false, VERTEX_BYTES, 0);
        attrib(1, 4, gl.BYTE, true, VERTEX_BYTES, 8);
        attrib(2, 2, gl.UNSIGNED_SHORT, false, VERTEX_BYTES, 12);
        attrib(3, 4, gl.UNSIGNED_BYTE, true, VERTEX_BYTES, 16);
        attrib(4, 2, gl.UNSIGNED_BYTE, false, VERTEX_BYTES, 20);
        own(tile.indices, gl.ELEMENT_ARRAY_BUFFER);
      });
      gpu.vaos.push(gpu.building);
    }
    const instanced = (data, stride) => {
      if (!data.length) return null;
      const v = vao(() => {
        gl.bindBuffer(gl.ARRAY_BUFFER, shared.quad);
        attrib(0, 2, gl.FLOAT, false, 8, 0);
        own(data);
        attrib(1, Math.min(4, stride), gl.FLOAT, false, stride * 4, 0, 1);
      });
      gpu.vaos.push(v);
      return v;
    };
    gpu.trees = instanced(tile.trees, 4);
    gpu.treeCount = tile.trees.length / 4;
    gpu.lamps = instanced(tile.lamps, 2);
    gpu.lampCount = tile.lamps.length / 2;
    if (tile.cars.length) {
      gpu.cars = vao(() => {
        gl.bindBuffer(gl.ARRAY_BUFFER, shared.carVerts);
        attrib(0, 4, gl.FLOAT, false, 28, 0);
        attrib(1, 3, gl.FLOAT, false, 28, 16);
        own(tile.cars);
        attrib(2, 3, gl.FLOAT, false, 24, 0, 1);
        attrib(3, 3, gl.FLOAT, false, 24, 12, 1);
        gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, shared.carIndex);
      });
      gpu.vaos.push(gpu.cars);
      gpu.carCount = tile.cars.length / 6;
    }
    entry.gpu = gpu;
  }

  function freeTile(entry) {
    if (!entry.gpu || !gl) return;
    entry.gpu.vaos.forEach((v) => gl.deleteVertexArray(v));
    entry.gpu.buffers.forEach((b) => gl.deleteBuffer(b));
    entry.gpu = null;
  }

  function onWorkerMessage({ data }) {
    const entry = tiles.get(data.key);
    if (!entry || entry.state !== 'loading') return;
    if (data.error) {
      if (data.error === 'aborted') tiles.delete(data.key);
      else {
        entry.state = 'error';
        entry.retryAt = Date.now() + RETRY_MS;
        clearTimeout(retryTimer);
        retryTimer = setTimeout(() => map?.triggerRepaint(), RETRY_MS + 50);
      }
    } else {
      entry.state = 'ready';
      entry.data = data.tile;
      entry.metersPerUnit = data.metersPerUnit;
      entry.streets = data.tile.streets;
    }
    map?.triggerRepaint();
  }

  function startWorker() {
    if (worker) return;
    worker = new Worker(new URL('./city-worker.js', import.meta.url), { type: 'module' });
    worker.onmessage = onWorkerMessage;
    worker.onerror = (e) => {
      console.warn('Miasto 3D: worker nie działa', e.message || '');
      active = false;
      onUnavailable?.();
    };
    worker.postMessage({ type: 'init', ...sources });
  }

  /** Kafelki w kadrze, od najbliższych środka ekranu. */
  function visibleTiles(main) {
    const n = 2 ** TILE_ZOOM;
    const size = 1 / n;
    const b = map.getBounds();
    const tx = (lng) => Math.floor(((lng + 180) / 360) * n);
    const ty = (lat) => Math.floor(((1 - Math.asinh(Math.tan((lat * Math.PI) / 180)) / Math.PI) / 2) * n);
    const c = map.getCenter();
    const ccx = ((c.lng + 180) / 360) * n;
    const ccy = ((1 - Math.asinh(Math.tan((c.lat * Math.PI) / 180)) / Math.PI) / 2) * n;
    const metersToMercator = 1 / (EARTH_M * Math.cos((c.lat * Math.PI) / 180));
    const reach = 4;
    const list = [];
    for (let y = Math.max(ty(b.getNorth()), Math.floor(ccy) - reach); y <= Math.min(ty(b.getSouth()), Math.floor(ccy) + reach); y++) {
      for (let x = Math.max(tx(b.getWest()), Math.floor(ccx) - reach); x <= Math.min(tx(b.getEast()), Math.floor(ccx) + reach); x++) {
        if (y < 0 || y >= n) continue;
        const matrix = tileMatrix(main, x * size, y * size, size / EXTENT, metersToMercator);
        if (!isTileVisible(matrix)) continue;
        const dx = Math.max(x - ccx, 0, ccx - x - 1);
        const dy = Math.max(y - ccy, 0, ccy - y - 1);
        list.push({ key: `${x}/${y}`, x: ((x % n) + n) % n, y, matrix, distance: Math.hypot(dx, dy) });
      }
    }
    list.sort((a, b2) => a.distance - b2.distance);
    return list.slice(0, lowPower || economy ? 4 : 9);
  }

  /** Na słabej karcie rezygnujemy po kolei z ozdób, zamiast pozwolić mapie się zacinać. */
  function watchSpeed() {
    const now = performance.now();
    const dt = now - lastFrameAt;
    lastFrameAt = now;
    // Dłuższa przerwa to postój mapy albo karta w tle, nie wolne rysowanie. Pojazdy na stojącej mapie
    // same proszą o rzadsze klatki.
    if (!frame || dt > 400 || !map.isMoving()) return;
    slowness = Math.max(0, slowness + (dt > SLOW_FRAME_MS ? 1 : -1));
    if (slowness < SLOW_FRAMES || economy === 2) return;
    economy++;
    slowness = 0;
  }

  function requestTiles(wanted) {
    const now = Date.now();
    const keys = new Set(wanted.map((t) => t.key));
    let loading = 0;
    for (const [key, e] of tiles) {
      if (e.state !== 'loading') continue;
      if (keys.has(key)) loading++;
      else {
        worker.postMessage({ type: 'cancel', key });
        tiles.delete(key);
      }
    }
    for (const t of wanted) {
      const e = tiles.get(t.key);
      if (e && !(e.state === 'error' && e.retryAt <= now)) continue;
      if (loading >= maxParallel) break;
      tiles.set(t.key, { state: 'loading' });
      worker.postMessage({ type: 'tile', key: t.key, z: TILE_ZOOM, x: t.x, y: t.y });
      loading++;
    }
  }

  function prune(keep) {
    if (tiles.size <= cacheSize) return;
    for (const [key, e] of tiles) {
      if (tiles.size <= cacheSize) return;
      if (keep.has(key) || e.state === 'loading') continue;
      freeTile(e);
      tiles.delete(key);
    }
  }

  function shareStreets(wanted) {
    const ready = wanted.filter((t) => tiles.get(t.key)?.state === 'ready');
    const keys = ready.map((t) => t.key).sort().join();
    if (keys === streetTiles) return;
    streetTiles = keys;
    vehicles.setTiles(ready.map(({ key, x, y }) => ({ x, y, streets: tiles.get(key).streets })));
  }

  function prepareFrame(args) {
    frame = null;
    if (!active || !worker) return;
    const zoom = map.getZoom();
    if (zoom < CITY_MIN_ZOOM - 0.4) return;
    const wanted = visibleTiles(args.defaultProjectionData.mainMatrix);
    requestTiles(wanted);
    if (vehicles) shareStreets(wanted);
    const grow = smoothstep(CITY_MIN_ZOOM, CITY_MIN_ZOOM + 0.6, zoom);
    if (grow <= 0) return;
    const now = performance.now();
    const draw = [];
    let uploads = 0;
    let animating = false;
    for (const t of wanted) {
      const e = tiles.get(t.key);
      if (e?.state !== 'ready') continue;
      if (!e.gpu) {
        // Jeden kafelek na klatkę: wysłanie danych do karty nie może zatrzymać przesuwania mapy.
        if (uploads++) { animating = true; continue; }
        uploadTile(e, e.data);
        e.data = null;
        e.born = now;
      }
      // Ostatnio używane na koniec, więc `prune` usuwa najdawniej oglądane.
      tiles.delete(t.key);
      tiles.set(t.key, e);
      const age = Math.min(1, (now - e.born) / GROW_MS);
      if (age < 1) animating = true;
      draw.push({ ...t, gpu: e.gpu, unit: 1 / e.metersPerUnit, grow: Math.max(0.001, grow * smoothstep(0, 1, age)) });
    }
    prune(new Set(wanted.map((t) => t.key)));
    if (animating) map.triggerRepaint();
    if (!draw.length) return;
    const pitch = (map.getPitch() * Math.PI) / 180;
    const bearing = (map.getBearing() * Math.PI) / 180;
    frame = {
      draw,
      zoom,
      pitch,
      right: [Math.cos(bearing), Math.sin(bearing), 0],
      up: [Math.sin(bearing) * Math.cos(pitch), -Math.cos(bearing) * Math.cos(pitch), Math.sin(pitch)]
    };
  }

  function ensureShadowTarget() {
    const w = Math.max(1, gl.drawingBufferWidth >> 1);
    const h = Math.max(1, gl.drawingBufferHeight >> 1);
    if (shadow && shadow.w === w && shadow.h === h) return;
    if (!shadow) shadow = { fbo: gl.createFramebuffer(), tex: gl.createTexture() };
    shadow.w = w;
    shadow.h = h;
    gl.bindTexture(gl.TEXTURE_2D, shadow.tex);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.R8, w, h, 0, gl.RED, gl.UNSIGNED_BYTE, null);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    gl.bindFramebuffer(gl.FRAMEBUFFER, shadow.fbo);
    gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, shadow.tex, 0);
  }

  function drawShadows() {
    ensureShadowTarget();
    gl.bindFramebuffer(gl.FRAMEBUFFER, shadow.fbo);
    gl.viewport(0, 0, shadow.w, shadow.h);
    gl.disable(gl.SCISSOR_TEST);
    gl.disable(gl.DEPTH_TEST);
    gl.disable(gl.STENCIL_TEST);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.BLEND);
    gl.colorMask(true, true, true, true);
    gl.clearColor(0, 0, 0, 0);
    gl.clear(gl.COLOR_BUFFER_BIT);
    const { u, program } = programs.shadow;
    gl.useProgram(program);
    for (const t of frame.draw) {
      if (!t.gpu.building || t.distance > 1.2) continue;
      gl.uniformMatrix4fv(u.u_matrix, false, t.matrix);
      gl.uniform2f(u.u_offset, light.shadow[0] * t.unit, light.shadow[1] * t.unit);
      gl.uniform1f(u.u_grow, t.grow);
      gl.bindVertexArray(t.gpu.building);
      gl.drawElements(gl.TRIANGLES, t.gpu.indexCount, gl.UNSIGNED_INT, 0);
    }
    if (frame.zoom > 15.4 && !economy) {
      const b = programs.blob;
      gl.useProgram(b.program);
      gl.enable(gl.BLEND);
      gl.blendEquation(gl.MAX);
      gl.uniform3f(b.u.u_color, 0.75, 0.75, 0.75);
      gl.uniform1f(b.u.u_radius, 0);
      for (const t of frame.draw) {
        if (!t.gpu.trees || t.distance > 0.8) continue;
        gl.uniformMatrix4fv(b.u.u_matrix, false, t.matrix);
        gl.uniform1f(b.u.u_scale, t.unit);
        gl.uniform2f(b.u.u_offset, light.shadow[0] * t.unit, light.shadow[1] * t.unit);
        gl.bindVertexArray(t.gpu.trees);
        gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, t.gpu.treeCount);
      }
      gl.blendEquation(gl.FUNC_ADD);
    }
    gl.bindVertexArray(null);
  }

  const castsShadows = () => light.shadowStrength > 0.02 && economy < 2;

  function useLit(p) {
    gl.useProgram(p.program);
    gl.uniform1f(p.u.u_night, light.night);
    gl.uniform3fv(p.u.u_sun, light.sun);
    gl.uniform3fv(p.u.u_haze, light.haze);
    gl.uniform3fv(p.u.u_sunColor, light.sunColor);
    gl.uniform3fv(p.u.u_ambient, light.ambient);
    gl.uniform1f(p.u.u_snow, light.snow);
    gl.uniform1f(p.u.u_center, center);
  }

  function drawScene() {
    const near = frame.draw.filter((t) => t.distance < 0.8);
    gl.disable(gl.CULL_FACE);
    gl.disable(gl.STENCIL_TEST);
    gl.enable(gl.BLEND);
    gl.blendEquation(gl.FUNC_ADD);
    gl.activeTexture(gl.TEXTURE0);

    const hasShadows = castsShadows();
    if (hasShadows || light.ground[3] > 0.01) {
      const { program, u } = programs.composite;
      gl.disable(gl.DEPTH_TEST);
      gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
      gl.useProgram(program);
      gl.bindTexture(gl.TEXTURE_2D, hasShadows ? shadow.tex : null);
      gl.uniform1i(u.u_shadow, 0);
      gl.uniform2f(u.u_texel, hasShadows ? 1 / shadow.w : 0, hasShadows ? 1 / shadow.h : 0);
      gl.uniform1f(u.u_strength, hasShadows ? light.shadowStrength : 0);
      gl.uniform4fv(u.u_ground, light.ground);
      gl.bindVertexArray(shared.empty);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    }
    if (night) {
      const { program, u } = programs.blob;
      gl.disable(gl.DEPTH_TEST);
      gl.blendFunc(gl.ONE, gl.ONE);
      gl.useProgram(program);
      gl.uniform3f(u.u_color, 0.34, 0.245, 0.135);
      gl.uniform2f(u.u_offset, 0, 0);
      gl.uniform1f(u.u_radius, 21);
      for (const t of frame.draw) {
        if (!t.gpu.lamps) continue;
        gl.uniformMatrix4fv(u.u_matrix, false, t.matrix);
        gl.uniform1f(u.u_scale, t.unit);
        gl.bindVertexArray(t.gpu.lamps);
        gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, t.gpu.lampCount);
      }
    }

    gl.enable(gl.DEPTH_TEST);
    gl.depthFunc(gl.LEQUAL);
    gl.depthMask(true);
    gl.disable(gl.BLEND);
    useLit(programs.building);
    for (const t of frame.draw) {
      if (!t.gpu.building) continue;
      gl.uniformMatrix4fv(programs.building.u.u_matrix, false, t.matrix);
      gl.uniform1f(programs.building.u.u_grow, t.grow);
      gl.bindVertexArray(t.gpu.building);
      gl.drawElements(gl.TRIANGLES, t.gpu.indexCount, gl.UNSIGNED_INT, 0);
    }

    if (frame.zoom > 15.9 && economy < 2) {
      useLit(programs.car);
      for (const t of near) {
        if (!t.gpu.cars) continue;
        gl.uniformMatrix4fv(programs.car.u.u_matrix, false, t.matrix);
        gl.uniform1f(programs.car.u.u_scale, t.unit);
        gl.bindVertexArray(t.gpu.cars);
        gl.drawElementsInstanced(gl.TRIANGLES, shared.carCount, gl.UNSIGNED_SHORT, 0, t.gpu.carCount);
      }
    }
    if (frame.zoom > 15.2 && economy < 2) {
      const { u } = programs.tree;
      useLit(programs.tree);
      gl.bindTexture(gl.TEXTURE_2D, shared.atlas);
      gl.uniform1i(u.u_atlas, 0);
      gl.uniform3fv(u.u_right, frame.right);
      gl.uniform3fv(u.u_up, frame.up);
      gl.uniform1f(u.u_top, frame.pitch < 0.45 ? 1 : 0);
      for (const t of near) {
        if (!t.gpu.trees) continue;
        gl.uniformMatrix4fv(u.u_matrix, false, t.matrix);
        gl.uniform1f(u.u_scale, t.unit);
        gl.uniform1f(u.u_grow, t.grow);
        gl.bindVertexArray(t.gpu.trees);
        gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, t.gpu.treeCount);
      }
    }
    if (night) {
      const { program, u } = programs.lamp;
      gl.useProgram(program);
      gl.enable(gl.BLEND);
      gl.blendFunc(gl.ONE, gl.ONE);
      gl.depthMask(false);
      gl.uniform2f(u.u_viewport, gl.drawingBufferWidth, gl.drawingBufferHeight);
      gl.uniform1f(u.u_size, (3 + 5 * smoothstep(15, 18, frame.zoom)) * (window.devicePixelRatio || 1));
      for (const t of frame.draw) {
        if (!t.gpu.lamps) continue;
        gl.uniformMatrix4fv(u.u_matrix, false, t.matrix);
        gl.bindVertexArray(t.gpu.lamps);
        gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, t.gpu.lampCount);
      }
      gl.depthMask(true);
    }
    gl.bindVertexArray(null);
  }

  return {
    id: CITY_LAYER_ID,
    type: 'custom',
    renderingMode: '3d',

    onAdd(m, context) {
      map = m;
      gl = context;
      vehicles?.onAdd(m);
      if (typeof WebGL2RenderingContext === 'undefined' || !(gl instanceof WebGL2RenderingContext)) {
        gl = null;
        onUnavailable?.();
        return;
      }
      try {
        initShared();
      } catch (err) {
        console.warn('Miasto 3D: karta graficzna odrzuciła shadery', err);
        gl = null;
        onUnavailable?.();
      }
    },

    onRemove() {
      clearTimeout(retryTimer);
      vehicles?.onRemove();
      worker?.terminate();
      worker = null;
      for (const e of tiles.values()) freeTile(e);
      tiles.clear();
      frame = null;
      shadow = null;
      shared = null;
      programs = null;
      gl = null;
    },

    prerender(_gl, args) {
      if (!gl || !programs) return;
      watchSpeed();
      center = (0.5 / Math.tan(args.fov / 2)) * map.getCanvas().clientHeight;
      prepareFrame(args);
      if (frame && castsShadows()) drawShadows();
    },

    render(_gl, args) {
      if (!gl || !programs) return;
      if (frame) drawScene();
      vehicles?.draw({ main: args.defaultProjectionData.mainMatrix, tileMatrix, light, useLit });
    },

    /** Włącza miasto w planie jasnym lub ciemnym; w widoku satelitarnym nie zajmuje pamięci ani łącza. */
    configure({ enabled, nightMode }) {
      active = Boolean(enabled && gl);
      night = Boolean(nightMode);
      vehicles?.setActive(active);
      if (active) startWorker();
      else {
        worker?.terminate();
        worker = null;
        for (const e of tiles.values()) freeTile(e);
        tiles.clear();
        streetTiles = '';
        frame = null;
      }
      map?.triggerRepaint();
    },

    /** @param {ReturnType<typeof cityLight>} next */
    setLight(next) {
      light = next;
      if (active) map?.triggerRepaint();
    },

    isAvailable: () => Boolean(gl && programs),

    stats: () => ({
      economy,
      tiles: tiles.size,
      drawn: frame?.draw.length || 0,
      triangles: frame ? frame.draw.reduce((s, t) => s + t.gpu.indexCount / 3, 0) : 0
    })
  };
}
