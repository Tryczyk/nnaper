import { beginOverlay, compileProgram, createPoints, HORIZON } from './globe-gl.js';
import { cameraFromMatrix, globeItemScale, isBehindGlobe, projectToScreen } from './globe-math.js';

export const GLOBE_SATELLITES_LAYER_ID = 'base-globe-satellites';

/** Powyżej tego zbliżenia kamera schodzi pod orbity, więc satelity znikają. */
export const SATELLITES_MAX_ZOOM = 5.5;

const SAT_VS = `
layout(location = 0) in vec4 a_item;
uniform mat4 u_matrix;
uniform float u_ratio;
uniform float u_fade;
${HORIZON}
out float v_alpha;
flat out float v_kind;
void main() {
  gl_Position = u_matrix * vec4(a_item.xyz, 1.0);
  gl_Position.z = 0.0;
  v_kind = a_item.w;
  v_alpha = u_fade * visibleFrom(a_item.xyz);
  gl_PointSize = (a_item.w > 2.5 ? 150.0 : a_item.w > 1.5 ? 44.0 : a_item.w > 0.5 ? 38.0 : 23.0) * u_ratio;
}`;

// Sylwetka satelity: kadłub i dwa skrzydła paneli słonecznych, obrócona o 45 stopni.
const SAT_FS = `
in float v_alpha;
flat in float v_kind;
out vec4 color;
float box(vec2 p, vec2 b) {
  vec2 d = abs(p) - b;
  float w = fwidth(p.x);
  return 1.0 - smoothstep(-w, w, max(d.x, d.y));
}
void main() {
  if (v_alpha < 0.01) discard;
  vec2 q = gl_PointCoord * 2.0 - 1.0;
  if (v_kind > 2.5) {
    // ISS z bliska: kratownica w poprzek lotu, cztery pary złotych paneli, moduły wzdłuż i białe radiatory.
    vec2 a = abs(q);
    float truss = box(q, vec2(0.80, 0.020));
    float panels = 0.0;
    for (int i = 0; i < 2; i++) panels = max(panels, box(vec2(a.x - (i == 0 ? 0.50 : 0.72), a.y - 0.25), vec2(0.075, 0.20)));
    float ribs = 0.72 + 0.28 * step(0.18, abs(fract(q.y * 13.0) - 0.5) * 2.0);
    float modules = max(box(q + vec2(0.0, 0.05), vec2(0.045, 0.30)), box(q + vec2(0.0, 0.22), vec2(0.15, 0.035)));
    float radiators = box(vec2(a.x - 0.20, q.y - 0.10), vec2(0.045, 0.10));
    vec3 c3 = vec3(0.86, 0.58, 0.24) * ribs * panels;
    c3 = mix(c3, vec3(0.70, 0.74, 0.80), truss);
    c3 = mix(c3, vec3(0.93, 0.95, 0.98), max(modules, radiators));
    float solid = max(max(truss, panels), max(modules, radiators));
    color = vec4(c3 * solid, solid) * v_alpha;
    return;
  }
  vec2 p = vec2(q.x + q.y, q.y - q.x) * 0.7071;
  float body = box(p, vec2(0.13, 0.19));
  float wings = max(box(vec2(abs(p.x) - 0.44, p.y), vec2(0.22, 0.15)), box(p, vec2(0.3, 0.035)));
  vec3 tint = v_kind > 1.5 ? vec3(1.0, 0.86, 0.45) : v_kind > 0.5 ? vec3(0.5, 0.95, 1.0) : vec3(0.62, 0.80, 1.0);
  float glow = pow(max(0.0, 1.0 - length(q)), 2.2) * (v_kind > 0.5 ? 0.6 : 0.4);
  float shape = max(body, wings);
  float a = max(shape * (v_kind > 0.5 ? 1.0 : 0.85), glow * 0.8);
  vec3 c = mix(tint * glow, mix(tint, vec3(1.0), body), shape);
  // Ciemna obwódka: na jasnej mapie i na pustyni jasna sylwetka zlałaby się z tłem.
  float shade = 0.55 * max(box(p, vec2(0.22, 0.28)), box(vec2(abs(p.x) - 0.44, p.y), vec2(0.30, 0.23)));
  a = max(a, shade);
  color = vec4(c * mix(1.0, a, shape), a) * v_alpha;
}`;

const RING_VS = `
layout(location = 0) in vec4 a_item;
uniform mat4 u_matrix;
${HORIZON}
out float v_alpha;
void main() {
  gl_Position = u_matrix * vec4(a_item.xyz, 1.0);
  gl_Position.z = 0.0;
  v_alpha = visibleFrom(a_item.xyz) * a_item.w;
}`;

const RING_FS = `
uniform vec3 u_tint;
uniform float u_fade;
in float v_alpha;
out vec4 color;
void main() { color = vec4(u_tint, 1.0) * v_alpha * u_fade; }`;

/**
 * Satelity w przestrzeni wokół globu, na prawdziwej wysokości. Pozycje podaje kontroler;
 * warstwa tylko rysuje i przekazuje macierz potrzebną do podpisów i klikania.
 */
export function createGlobeSatellitesLayer({ onFrame }) {
  let map = null;
  let gl = null;
  let programs = null;
  let points = null;
  let ring = null;
  let view = null;
  let active = false;
  let pending = { items: null, ring: null };

  function upload() {
    if (pending.items) {
      gl.bindBuffer(gl.ARRAY_BUFFER, points.buffer);
      gl.bufferData(gl.ARRAY_BUFFER, pending.items, gl.DYNAMIC_DRAW);
      points.count = pending.items.length / 4;
    }
    if (pending.ring) {
      gl.bindBuffer(gl.ARRAY_BUFFER, ring.buffer);
      gl.bufferData(gl.ARRAY_BUFFER, pending.ring, gl.DYNAMIC_DRAW);
      ring.count = pending.ring.length / 4;
    }
    pending = { items: null, ring: null };
  }

  return {
    id: GLOBE_SATELLITES_LAYER_ID,
    type: 'custom',
    renderingMode: '2d',

    onAdd(m, context) {
      map = m;
      if (!(typeof WebGL2RenderingContext !== 'undefined' && context instanceof WebGL2RenderingContext)) return;
      gl = context;
      try {
        programs = { sat: compileProgram(gl, SAT_VS, SAT_FS), ring: compileProgram(gl, RING_VS, RING_FS) };
        points = createPoints(gl, new Float32Array(0), gl.DYNAMIC_DRAW);
        ring = createPoints(gl, new Float32Array(0), gl.DYNAMIC_DRAW);
      } catch (err) {
        console.warn('Glob: karta graficzna odrzuciła shadery satelitów', err);
        programs = null;
      }
    },

    onRemove() {
      gl = null;
      programs = null;
      view = null;
    },

    render(_gl, args) {
      const { mainMatrix, projectionTransition } = args.defaultProjectionData;
      const fade = Math.min(1, Math.max(0, SATELLITES_MAX_ZOOM - map.getZoom())) * projectionTransition;
      const cam = active && programs && fade > 0 ? cameraFromMatrix(mainMatrix) : null;
      if (!cam) {
        view = null;
        onFrame(null);
        return;
      }
      upload();
      view = { matrix: Float64Array.from(mainMatrix), cam: cam.position };
      beginOverlay(gl);
      if (ring.count > 1) {
        const { program, u } = programs.ring;
        gl.useProgram(program);
        gl.uniformMatrix4fv(u.u_matrix, false, mainMatrix);
        gl.uniform3fv(u.u_cam, cam.position);
        gl.uniform3f(u.u_tint, 0.45, 0.85, 1);
        gl.uniform1f(u.u_fade, fade * 0.6);
        gl.bindVertexArray(ring.vao);
        gl.drawArrays(gl.LINE_STRIP, 0, ring.count);
      }
      if (points.count) {
        const { program, u } = programs.sat;
        gl.useProgram(program);
        gl.uniformMatrix4fv(u.u_matrix, false, mainMatrix);
        gl.uniform3fv(u.u_cam, cam.position);
        gl.uniform1f(u.u_ratio, map.getPixelRatio() * globeItemScale(map.getZoom(), map.getCenter().lat));
        gl.uniform1f(u.u_fade, fade);
        gl.bindVertexArray(points.vao);
        gl.drawArrays(gl.POINTS, 0, points.count);
      }
      gl.bindVertexArray(null);
      onFrame(this);
    },

    setActive(on) {
      active = on;
      map?.triggerRepaint();
    },

    /** @param {{items?: Float32Array, ring?: Float32Array}} data [x, y, z, rodzaj] i [x, y, z, krycie] */
    setData(data) {
      pending = { ...pending, ...data };
      map?.triggerRepaint();
    },

    /** Położenie na ekranie w pikselach CSS; null, gdy satelitę zasłania Ziemia. */
    locate(p) {
      if (!view || isBehindGlobe(view.cam, p)) return null;
      const canvas = map.getCanvas();
      return projectToScreen(view.matrix, p, canvas.clientWidth, canvas.clientHeight);
    }
  };
}
