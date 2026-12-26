import { mapPoint } from '../anim-overlay.js';
import { createStreetGraph } from './street-graph.js';
import { buildBus, buildPoles, buildTramCab, buildTramMiddle, liveryOf } from './vehicle-mesh.js';
import { createMotion } from './vehicle-motion.js';
import { PATCH_FS, PATCH_VS, VEHICLE_FS, VEHICLE_VS } from './vehicle-shaders.js';

/** Od tego zbliżenia modele 3D zastępują ikony. */
export const VEHICLE_MIN_ZOOM = 15.6;
const EXTENT = 4096;
const WORLD = EXTENT * 2 ** 14;
const EARTH_M = 40075016.686;
const FORGET_MS = 40_000;
const MAX_LABELS = 70;
const FLOATS = 8;
/** Człony tramwaju: przód, środek i tył jako odległość środka członu od czoła. */
const TRAM_PARTS = [4.7, 14.5, 24.3];

const metersPerUnit = (lat) => (EARTH_M * Math.cos((lat * Math.PI) / 180)) / WORLD;

export const vehicleKey = (props) => [props.data_source === 'gps' ? 'gps' : 'plan', props.feed_id || props.operator, props.vehicle_code || props.trip_id || ''].join(':');

export function unitsToLngLat(x, y) {
  const lat = (Math.atan(Math.sinh(Math.PI * (1 - (2 * y) / WORLD))) * 180) / Math.PI;
  return [(x / WORLD) * 360 - 180, lat];
}

/** Z daleka model w prawdziwej wielkości byłby kreską, więc jest powiększony. */
export function vehicleScale(zoom) {
  const t = Math.min(1, Math.max(0, (zoom - VEHICLE_MIN_ZOOM) / 1.7));
  return 1 + 1.1 * (1 - t * t * (3 - 2 * t));
}

/**
 * Autobusy i tramwaje na żywo w mieście 3D. Rysuje je warstwa miasta, więc zasłaniają je budynki i mają to samo światło.
 * Nieruchoma mapa odświeża się tylko wtedy, gdy w kadrze coś jedzie.
 */
export function createCityVehicles({ lowPower = false } = {}) {
  const vehicles = new Map();
  const listeners = new Set();
  const frameListeners = new Set();
  const labels = new Map();
  let map = null;
  let gpu = null;
  let active = false;
  let tiles = [];
  let graph = null;
  let graphTimer = null;
  let repaintTimer = null;
  let overlay = null;
  let highlighted = null;
  let lastDraw = 0;

  function rebuildGraph() {
    clearTimeout(graphTimer);
    if (!vehicles.size || !tiles.length) {
      graph = null;
      return;
    }
    // Poza klatką: kilkadziesiąt tysięcy odcinków nie może przyciąć przesuwania mapy.
    graphTimer = setTimeout(() => {
      graph = createStreetGraph(tiles, EXTENT);
      const now = performance.now();
      for (const v of vehicles.values()) v.motion.resnap(graph, now);
      map?.triggerRepaint();
    }, 60);
  }

  function setGroup(group, features) {
    const now = performance.now();
    const had = vehicles.size;
    for (const f of features || []) {
      const [lon, lat] = f.geometry?.coordinates || [];
      if (!Number.isFinite(lon) || !Number.isFinite(lat)) continue;
      const p = f.properties || {};
      const key = vehicleKey(p);
      const [mx, my] = mapPoint(false, lon, lat);
      const x = mx * WORLD;
      const y = my * WORLD;
      const known = vehicles.get(key);
      if (known) {
        known.props = p;
        known.seenAt = now;
        known.motion.update(graph, x, y, now);
        continue;
      }
      const tram = p.vehicle_kind === 'Tramwaj';
      vehicles.set(key, {
        key, group, props: p, tram, trolley: p.vehicle_kind === 'Trolejbus', livery: liveryOf(p.operator), seenAt: now, screen: null,
        motion: createMotion({ x, y, heading: p.heading, tram, graph, mpu: metersPerUnit(lat), now })
      });
    }
    for (const [key, v] of vehicles) if (v.group === group && (!features || now - v.seenAt > FORGET_MS)) vehicles.delete(key);
    if (!vehicles.size) clearLabels();
    if (Boolean(had) !== Boolean(vehicles.size) || (!graph && vehicles.size)) rebuildGraph();
    if (active) map?.triggerRepaint();
  }

  function clearLabels() {
    labels.forEach((el) => el.remove());
    labels.clear();
    overlay?.remove();
    overlay = null;
  }

  function placeLabels(shown) {
    if (!overlay) {
      overlay = document.createElement('div');
      overlay.className = 'vehicle-labels';
      map.getCanvasContainer().append(overlay);
    }
    const keep = new Set();
    for (const v of shown.sort((a, b) => a.screen.w - b.screen.w).slice(0, MAX_LABELS)) {
      if (!v.props.route) continue;
      keep.add(v.key);
      let el = labels.get(v.key);
      if (!el) {
        el = document.createElement('div');
        el.className = `vehicle-label${v.props.data_source === 'gps' ? '' : ' is-planned'}`;
        overlay.append(el);
        labels.set(v.key, el);
      }
      if (el.textContent !== String(v.props.route)) el.textContent = v.props.route;
      el.classList.toggle('is-selected', v.key === highlighted);
      el.style.transform = `translate(${v.screen.x.toFixed(1)}px, ${v.screen.y.toFixed(1)}px) translate(-50%, -100%)`;
    }
    for (const [key, el] of labels) {
      if (keep.has(key)) continue;
      el.remove();
      labels.delete(key);
    }
  }

  function init({ gl, compile, buffer, attrib, quad }) {
    const batch = (mesh) => {
      const instances = gl.createBuffer();
      const instanceAttribs = () => {
        gl.bindBuffer(gl.ARRAY_BUFFER, instances);
        attrib(2, 4, gl.FLOAT, false, FLOATS * 4, 0, 1);
        attrib(3, 4, gl.FLOAT, false, FLOATS * 4, 16, 1);
      };
      const body = gl.createVertexArray();
      gl.bindVertexArray(body);
      buffer(mesh.verts);
      attrib(0, 4, gl.FLOAT, false, 28, 0);
      attrib(1, 3, gl.FLOAT, false, 28, 16);
      instanceAttribs();
      buffer(mesh.idx, gl.ELEMENT_ARRAY_BUFFER);
      const patch = gl.createVertexArray();
      gl.bindVertexArray(patch);
      gl.bindBuffer(gl.ARRAY_BUFFER, quad);
      attrib(0, 2, gl.FLOAT, false, 8, 0);
      instanceAttribs();
      gl.bindVertexArray(null);
      return { instances, body, patch, indexCount: mesh.idx.length, data: [], count: 0 };
    };
    gpu = {
      gl,
      program: compile(VEHICLE_VS, VEHICLE_FS),
      patch: compile(PATCH_VS, PATCH_FS),
      bus: batch(buildBus()),
      poles: batch(buildPoles()),
      cab: batch(buildTramCab()),
      middle: batch(buildTramMiddle())
    };
  }

  /** Ustawia pojazdy w kadrze względem środka mapy; zwraca te widoczne. */
  function arrange(matrix, center, now, zoom) {
    const size = vehicleScale(zoom);
    const { clientWidth: width, clientHeight: height } = map.getCanvas();
    const batches = [gpu.bus, gpu.poles, gpu.cab, gpu.middle];
    batches.forEach((b) => { b.data.length = 0; });
    const shown = [];
    let moving = false;
    for (const v of vehicles.values()) {
      const mid = v.motion.pose(now, v.tram ? TRAM_PARTS[1] * size : 0);
      const x = (mid[0] - center.x) * center.mpu;
      const y = (mid[1] - center.y) * center.mpu;
      const z = (v.tram ? 5.2 : 3.9) * size;
      const w = matrix[3] * x + matrix[7] * y + matrix[11] * z + matrix[15];
      const sx = (((matrix[0] * x + matrix[4] * y + matrix[8] * z + matrix[12]) / w + 1) / 2) * width;
      const sy = ((1 - (matrix[1] * x + matrix[5] * y + matrix[9] * z + matrix[13]) / w) / 2) * height;
      if (w <= 0 || sx < -120 || sy < -120 || sx > width + 120 || sy > height + 120) { v.screen = null; continue; }
      v.screen = { x: sx, y: sy, w };
      shown.push(v);
      moving ||= v.motion.isMoving(now);
      const add = (batch, p, turned) => batch.data.push((p[0] - center.x) * center.mpu, (p[1] - center.y) * center.mpu, turned ? p[2] + Math.PI : p[2], size, ...v.livery, turned ? 1 : 0);
      if (!v.tram) {
        add(gpu.bus, mid);
        if (v.trolley) add(gpu.poles, mid);
        continue;
      }
      add(gpu.cab, v.motion.pose(now, TRAM_PARTS[0] * size, 5.5));
      add(gpu.middle, mid);
      add(gpu.cab, v.motion.pose(now, TRAM_PARTS[2] * size, 5.5), true);
    }
    const { gl } = gpu;
    for (const b of batches) {
      b.count = b.data.length / FLOATS;
      if (!b.count) continue;
      gl.bindBuffer(gl.ARRAY_BUFFER, b.instances);
      gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(b.data), gl.DYNAMIC_DRAW);
    }
    return { shown, moving };
  }

  function drawPatches(matrix, light) {
    const { gl, patch } = gpu;
    const { u } = patch;
    gl.useProgram(patch.program);
    gl.uniformMatrix4fv(u.u_matrix, false, matrix);
    gl.enable(gl.BLEND);
    gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
    gl.depthMask(false);
    const pass = (batch, box) => {
      if (!batch.count) return;
      gl.uniform4f(u.u_box, ...box);
      gl.bindVertexArray(batch.patch);
      gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, batch.count);
    };
    gl.uniform4f(u.u_color, 0.03, 0.03, 0.05, 0.55);
    gl.uniform1f(u.u_beam, 0);
    gl.uniform1f(u.u_frontOnly, 0);
    gl.uniform2f(u.u_offset, light.shadow[0] * 0.7, light.shadow[1] * 0.7);
    pass(gpu.bus, [0, 0, 6.7, 1.95]);
    pass(gpu.cab, [0, 0, 5.3, 1.85]);
    pass(gpu.middle, [0, 0, 5.3, 1.85]);
    if (light.night > 0.3) {
      gl.uniform4f(u.u_color, 0.62 * light.night, 0.56 * light.night, 0.42 * light.night, 0);
      gl.uniform1f(u.u_beam, 1);
      gl.uniform1f(u.u_frontOnly, 1);
      gl.uniform2f(u.u_offset, 0, 0);
      pass(gpu.bus, [13, 0, 8, 4]);
      pass(gpu.cab, [12, 0, 8, 4]);
    }
    gl.depthMask(true);
    gl.disable(gl.BLEND);
  }

  const drawable = () => active && gpu && vehicles.size > 0 && map.getZoom() >= VEHICLE_MIN_ZOOM;

  return {
    init,
    onAdd(m) { map = m; },
    onRemove() {
      gpu = null;
      clearTimeout(repaintTimer);
      clearTimeout(graphTimer);
      clearLabels();
    },

    /** Ulice z wczytanych kafelków miasta. */
    setTiles(next) {
      tiles = next;
      rebuildGraph();
    },

    setActive(on) {
      if (on === active) return;
      active = on;
      if (!on) {
        clearLabels();
        tiles = [];
        graph = null;
      }
      listeners.forEach((fn) => fn(active));
    },
    isActive: () => active,
    onActiveChange(fn) {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },

    setGroup,

    /** @param {{main: Float64Array, tileMatrix: Function, light: object, useLit: Function}} args */
    draw({ main, tileMatrix, light, useLit }) {
      if (!drawable()) {
        if (labels.size) clearLabels();
        for (const v of vehicles.values()) v.screen = null;
        return;
      }
      const now = performance.now();
      const { lng, lat } = map.getCenter();
      const [cx, cy] = mapPoint(false, lng, lat);
      const mpu = metersPerUnit(lat);
      const matrix = tileMatrix(main, cx, cy, 1 / (mpu * WORLD), 1 / (mpu * WORLD));
      const dt = Math.min(0.2, (now - lastDraw) / 1000);
      lastDraw = now;
      for (const v of vehicles.values()) v.motion.drift(dt);
      const { shown, moving } = arrange(matrix, { x: cx * WORLD, y: cy * WORLD, mpu }, now, map.getZoom());
      if (shown.length) {
        const { gl, program } = gpu;
        gl.disable(gl.CULL_FACE);
        gl.disable(gl.STENCIL_TEST);
        gl.enable(gl.DEPTH_TEST);
        gl.depthFunc(gl.LEQUAL);
        drawPatches(matrix, light);
        useLit(program);
        gl.uniformMatrix4fv(program.u.u_matrix, false, matrix);
        for (const b of [gpu.bus, gpu.poles, gpu.cab, gpu.middle]) {
          if (!b.count) continue;
          gl.bindVertexArray(b.body);
          gl.drawElementsInstanced(gl.TRIANGLES, b.indexCount, gl.UNSIGNED_SHORT, 0, b.count);
        }
        gl.bindVertexArray(null);
      }
      placeLabels(shown);
      frameListeners.forEach((fn) => fn());
      clearTimeout(repaintTimer);
      if (moving && !map.isMoving()) repaintTimer = setTimeout(() => map?.triggerRepaint(), lowPower ? 60 : 28);
    },

    /** Pojazd pod palcem lub kursorem: model albo jego podpis. */
    hit(point, reach = 26) {
      let best = null;
      let bestDistance = reach;
      if (!drawable()) return null;
      for (const v of vehicles.values()) {
        if (!v.screen) continue;
        const d = Math.hypot(v.screen.x - point.x, v.screen.y - point.y);
        if (d < bestDistance) [best, bestDistance] = [v, d];
      }
      return best && { key: best.key, props: best.props, coords: this.locate(best.key).lngLat };
    },

    /** Gdzie pojazd będzie za `ms` milisekund; null, gdy zniknął z danych. */
    locate(key, ms = 0) {
      const v = vehicles.get(key);
      if (!v) return null;
      const now = performance.now();
      const [x, y, angle] = v.motion.pose(now + ms, v.tram ? TRAM_PARTS[1] : 0, v.tram ? 12 : 6);
      return { lngLat: unitsToLngLat(x, y), bearing: (angle * 180) / Math.PI + 90, speedKmh: v.motion.speedKmh(now), props: v.props };
    },

    highlight(key) { highlighted = key; },
    onFrame(fn) {
      frameListeners.add(fn);
      return () => frameListeners.delete(fn);
    },
    stats: () => ({ vehicles: vehicles.size, streets: graph?.size || 0, snapped: [...vehicles.values()].filter((v) => v.motion.isSnapped()).length })
  };
}
