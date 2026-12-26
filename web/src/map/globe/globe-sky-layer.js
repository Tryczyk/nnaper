import cityLightsUrl from './city-lights.bin?url';
import { mapTime } from '../map-time.js';
import { subsolarPoint } from '../sun.js';
import { createEarthPasses } from './globe-earth-passes.js';
import { beginOverlay, compileProgram, createPoints } from './globe-gl.js';
import { buildCityLights, buildStars, cameraFromMatrix, globeItemScale, toUnit } from './globe-math.js';

export const GLOBE_SKY_LAYER_ID = 'base-globe-sky';

// Wygląd na mapie ciemnej, satelitarnej i jasnej: siła poświaty, rozjaśnianie dnia zamiast przyciemniania nocy,
// siła cienia oraz jasność chmur w nocy i w dzień. Na jasnej mapie mocna poświata wybielałaby krawędź globu.
const LOOK = {
  dark: { rim: 1, brighten: true, shade: 1, clouds: [1.1, 0.8] },
  satellite: { rim: 0.8, brighten: false, shade: 0.92, clouds: [0.7, 1] },
  light: { rim: 0.35, brighten: false, shade: 0.72, clouds: [0.7, 1] }
};

const fadeOut = (zoom, end, length) => Math.min(1, Math.max(0, (end - zoom) / length));

const SKY_VS = `
uniform mat3 u_rays;
out vec3 v_ray;
void main() {
  vec2 p = vec2(gl_VertexID == 1 ? 3.0 : -1.0, gl_VertexID == 2 ? 3.0 : -1.0);
  v_ray = u_rays * vec3(p, 1.0);
  gl_Position = vec4(p, 0.0, 1.0);
}`;

// Poświata: niebieska, a od strony Słońca jaśniejsza i liliowa. Samo Słońce widać, gdy nie zasłania go Ziemia.
const SKY_FS = `
uniform vec3 u_cam;
uniform vec3 u_light;
uniform float u_strength;
in vec3 v_ray;
out vec4 color;
void main() {
  vec3 d = normalize(v_ray);
  float along = -dot(u_cam, d);
  vec3 nearest = u_cam + d * along;
  float dist = along > 0.0 ? length(nearest) : 9.0;
  float side = smoothstep(-0.75, 0.9, dot(normalize(nearest), u_light));
  vec3 tint = mix(vec3(0.17, 0.36, 0.86), vec3(0.66, 0.60, 1.0), side);
  float power = mix(0.55, 1.0, side);
  float edge = fwidth(dist);
  float outside = smoothstep(1.0 - edge, 1.0 + edge, dist);
  float gap = max(dist - 1.0, 0.0);
  vec3 halo = tint * power * (0.50 * exp(-gap / 0.010) + 0.34 * exp(-gap / 0.045) + 0.11 * exp(-gap / 0.16));
  float slope = sqrt(max(0.0, 1.0 - min(dist, 1.0) * min(dist, 1.0)));
  float rim = pow(1.0 - slope, 2.4);
  vec3 inner = tint * power * (0.50 * rim + 0.34 * pow(1.0 - slope, 14.0));
  float toSun = max(dot(d, u_light), 0.0);
  vec3 sun = vec3(1.0, 0.93, 0.80) * (smoothstep(0.99990, 0.99994, toSun) + 0.55 * pow(toSun, 9000.0) + 0.16 * pow(toSun, 500.0));
  vec3 space = vec3(0.008, 0.012, 0.028) + halo + sun;
  color = mix(vec4(inner, rim * 0.3) * u_strength, vec4(space, 1.0), outside);
}`;

const STAR_VS = `
layout(location = 0) in vec4 a_star;
uniform mat4 u_matrix;
uniform vec3 u_cam;
uniform float u_ratio;
out float v_light;
void main() {
  // Gwiazda jest nieskończenie daleko: liczy się tylko kierunek.
  gl_Position = u_matrix * vec4(a_star.xyz, 0.0);
  gl_Position.z = 0.0;
  float along = -dot(u_cam, a_star.xyz);
  float dist = length(u_cam + a_star.xyz * along);
  v_light = a_star.w * (along > 0.0 ? smoothstep(1.0, 1.12, dist) : 1.0);
  gl_PointSize = (1.5 + 1.6 * a_star.w) * u_ratio;
}`;

const CITY_VS = `
layout(location = 0) in vec4 a_star;
uniform mat4 u_matrix;
uniform vec3 u_cam;
uniform float u_ratio;
uniform float u_strength;
uniform vec3 u_sun;
out float v_light;
void main() {
  gl_Position = u_matrix * vec4(a_star.xyz, 1.0);
  gl_Position.z = 0.0;
  // Punkt kuli widać, gdy leży po stronie kamery; przy krawędzi światła się zagęszczają i jaśnieją.
  float facing = dot(a_star.xyz, u_cam) - 1.0;
  float night = 1.0 - smoothstep(-0.10, 0.03, dot(a_star.xyz, u_sun));
  v_light = min(1.0, a_star.w * u_strength * night * step(0.0, facing) * (1.0 + 0.8 * exp(-facing * 6.0)));
  gl_PointSize = (1.1 + 2.1 * a_star.w) * u_ratio;
}`;

const POINT_FS = `
uniform vec3 u_tint;
in float v_light;
out vec4 color;
void main() {
  float a = v_light * (1.0 - smoothstep(0.55, 1.0, length(gl_PointCoord * 2.0 - 1.0)));
  color = vec4(u_tint * a, a * 0.6);
}`;

/** Kosmos wokół globu, a na nim dzień i noc, chmury, światła miast i zorza. Rysuje się tylko z daleka. */
export function createGlobeSkyLayer({ onWeatherNeeded }) {
  let map = null;
  let gl = null;
  let programs = null;
  let stars = null;
  let cities = null;
  let citiesRequested = false;
  let active = false;
  let look = LOOK.dark;
  let earth = null;
  let show = { clouds: true, aurora: true };
  // Dane, które przyszły, zanim warstwa trafiła na mapę.
  let waiting = {};

  async function loadCities() {
    citiesRequested = true;
    try {
      const res = await fetch(cityLightsUrl);
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = buildCityLights(await res.arrayBuffer());
      if (!gl) return;
      cities = createPoints(gl, data);
      map.triggerRepaint();
    } catch (err) {
      citiesRequested = false;
      console.warn('Glob: brak świateł miast', err);
    }
  }

  function applyWeather() {
    if (!earth) return;
    if (waiting.clouds) earth.setClouds(waiting.clouds);
    if (waiting.aurora) earth.setAurora(waiting.aurora.grid, 360, 181);
    waiting = {};
  }

  function drawPoints({ program, u }, points, { matrix, cam, sun }, tint, strength) {
    const ratio = map.getPixelRatio();
    gl.useProgram(program);
    gl.uniformMatrix4fv(u.u_matrix, false, matrix);
    gl.uniform3fv(u.u_cam, cam.position);
    gl.uniform1f(u.u_ratio, ratio * (points === cities ? globeItemScale(map.getZoom(), map.getCenter().lat) : 1));
    if (u.u_strength) gl.uniform1f(u.u_strength, strength);
    if (u.u_sun) gl.uniform3fv(u.u_sun, sun);
    gl.uniform3fv(u.u_tint, tint);
    gl.bindVertexArray(points.vao);
    gl.drawArrays(gl.POINTS, 0, points.count);
  }

  return {
    id: GLOBE_SKY_LAYER_ID,
    type: 'custom',
    renderingMode: '2d',

    onAdd(m, context) {
      map = m;
      if (!(typeof WebGL2RenderingContext !== 'undefined' && context instanceof WebGL2RenderingContext)) return;
      gl = context;
      try {
        programs = { sky: compileProgram(gl, SKY_VS, SKY_FS), star: compileProgram(gl, STAR_VS, POINT_FS), city: compileProgram(gl, CITY_VS, POINT_FS) };
        stars = createPoints(gl, buildStars(1400));
        programs.empty = gl.createVertexArray();
        earth = createEarthPasses(gl, SKY_VS);
      } catch (err) {
        console.warn('Glob: karta graficzna odrzuciła shadery', err);
        programs = null;
      }
    },

    onRemove() {
      gl = null;
      programs = null;
      earth = null;
      cities = null;
      citiesRequested = false;
    },

    render(_gl, args) {
      const { mainMatrix, projectionTransition } = args.defaultProjectionData;
      const fade = active && programs ? projectionTransition : 0;
      if (fade <= 0) return;
      const zoom = map.getZoom();
      if (zoom > 8) return;
      const cam = cameraFromMatrix(mainMatrix);
      if (!cam) return;
      if (!citiesRequested) loadCities();
      const cloudFade = show.clouds ? fadeOut(zoom, 5.5, 1.5) : 0;
      const auroraFade = show.aurora && look !== LOOK.light ? fadeOut(zoom, 5.5, 1.5) : 0;
      onWeatherNeeded({ clouds: cloudFade > 0, aurora: auroraFade > 0 });
      const at = subsolarPoint(mapTime.now());
      const view = { matrix: mainMatrix, cam, sun: toUnit(at.lon, at.lat) };

      applyWeather();
      beginOverlay(gl);
      const { program, u } = programs.sky;
      gl.useProgram(program);
      gl.uniformMatrix3fv(u.u_rays, false, cam.rays);
      gl.uniform3fv(u.u_cam, cam.position);
      gl.uniform3fv(u.u_light, view.sun);
      gl.uniform1f(u.u_strength, fadeOut(zoom, 8, 2) * look.rim);
      gl.bindVertexArray(programs.empty);
      gl.drawArrays(gl.TRIANGLES, 0, 3);

      // Z bliska mapa ma być czytelna o każdej porze, więc cień nocy znika przed zbliżeniem na region.
      const shade = fadeOut(zoom, 6.5, 2) * look.shade;
      if (shade > 0) earth.drawTerminator(view, look.brighten, shade);
      if (cloudFade > 0) earth.drawClouds(view, look.clouds, cloudFade);
      drawPoints(programs.star, stars, view, [1, 0.96, 0.88], 1);
      const cityFade = fadeOut(zoom, 6, 1.5);
      if (cities && cityFade > 0) drawPoints(programs.city, cities, view, [1, 0.85, 0.6], cityFade);
      if (auroraFade > 0) {
        gl.bindVertexArray(programs.empty);
        earth.drawAurora(view, auroraFade);
      }
      gl.bindVertexArray(null);
    },

    configure(options) {
      active = Boolean(options.active);
      look = LOOK[options.mode];
      show = options.show;
      map?.triggerRepaint();
    },

    /** @param {{clouds?: ImageBitmap, aurora?: {grid: Uint8Array}}} data */
    setWeather(data) {
      waiting = { ...waiting, ...data };
      map?.triggerRepaint();
    }
  };
}
