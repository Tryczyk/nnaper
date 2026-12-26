import { compileProgram } from './globe-gl.js';

/** Promień z ekranu przecięty z Ziemią; `day` to 1 po stronie dziennej i 0 w nocy. */
const HIT = `
uniform vec3 u_cam;
uniform vec3 u_sun;
uniform float u_strength;
in vec3 v_ray;
out vec4 color;
const float PI = 3.14159265;
vec3 g_dir;
vec3 g_near;
float g_along;
float g_dist2;
void castRay() {
  g_dir = normalize(v_ray);
  g_along = -dot(u_cam, g_dir);
  g_near = u_cam + g_dir * g_along;
  g_dist2 = dot(g_near, g_near);
}
vec2 lonLat(vec3 p) { return vec2(atan(p.x, p.z), asin(clamp(p.y, -1.0, 1.0))); }
`;

// Dwa mieszania: strona dzienna rozjaśnia ciemną mapę (cel × (1 + kolor)), a nocna przyciemnia jasną (cel × kolor).
const TERMINATOR_FS = `${HIT}
uniform float u_brighten;
void main() {
  castRay();
  if (g_along <= 0.0 || g_dist2 >= 1.0) discard;
  float mu = dot(g_near - g_dir * sqrt(1.0 - g_dist2), u_sun);
  float day = smoothstep(-0.10, 0.12, mu);
  float dusk = exp(-pow((mu - 0.01) / 0.055, 2.0));
  if (u_brighten > 0.5) {
    color = vec4((vec3(0.72, 0.86, 1.0) * day + vec3(0.55, 0.22, 0.05) * dusk) * u_strength, 0.0);
  } else {
    vec3 shade = mix(vec3(0.10, 0.13, 0.26), vec3(1.0), day) * mix(vec3(1.0), vec3(1.0, 0.84, 0.72), dusk);
    color = vec4(mix(vec3(1.0), shade, u_strength), 1.0);
  }
}`;

const CLOUDS_FS = `${HIT}
uniform sampler2D u_clouds;
uniform vec2 u_light;
void main() {
  castRay();
  if (g_along <= 0.0 || g_dist2 >= 1.0) discard;
  vec3 p = g_near - g_dir * sqrt(1.0 - g_dist2);
  vec2 at = lonLat(p);
  float cold = textureLod(u_clouds, vec2(at.x / (2.0 * PI) + 0.5, 0.5 - at.y / PI), 0.0).r;
  // Podczerwień pokazuje temperaturę: ku biegunom także zimny ląd jest jasny, więc próg rośnie.
  float polar = pow(abs(at.y) / 1.2, 2.0);
  float low = 0.40 + 0.15 * polar;
  float a = smoothstep(low, low + 0.40, cold);
  a *= 1.0 - (at.y > 0.0 ? smoothstep(1.13, 1.23, at.y) : smoothstep(0.98, 1.10, -at.y));
  float mu = dot(p, u_sun);
  float day = smoothstep(-0.10, 0.18, mu);
  vec3 lit = mix(vec3(0.30, 0.36, 0.50) * u_light.x, vec3(0.95, 0.97, 1.0) * u_light.y, day);
  lit = mix(lit, vec3(1.0, 0.70, 0.50) * u_light.y, 0.45 * exp(-pow((mu - 0.05) / 0.07, 2.0)));
  a *= u_strength * mix(0.55, 0.88, day);
  color = vec4(lit * a, a);
}`;

// Zorza: sześć cienkich powłok 100–350 km nad Ziemią, zielonych u dołu i fioletowych u góry.
const AURORA_FS = `${HIT}
uniform sampler2D u_aurora;
float glow(vec3 p) {
  vec3 n = normalize(p);
  float night = 1.0 - smoothstep(-0.18, 0.02, dot(n, u_sun));
  if (night <= 0.0) return 0.0;
  vec2 at = lonLat(n);
  float chance = textureLod(u_aurora, vec2(at.x / (2.0 * PI) + 0.5 / 360.0, 0.5 - at.y / PI), 0.0).r * 2.55;
  float folds = 0.62 + 0.38 * sin(at.x * 64.0 + 5.0 * sin(at.x * 19.0 + at.y * 31.0));
  return smoothstep(0.03, 0.55, chance) * folds * night;
}
void main() {
  castRay();
  if (g_along <= 0.0 || g_dist2 >= 1.12) discard;
  vec3 sum = vec3(0.0);
  for (int i = 0; i < 6; i++) {
    float h = float(i) / 5.0;
    float r = 1.016 + 0.040 * h;
    float s2 = r * r - g_dist2;
    if (s2 <= 0.0) continue;
    float s = sqrt(s2);
    float light = glow(g_near - g_dir * s);
    // Powłoka za Ziemią wystaje nad jej krawędź.
    if (g_dist2 > 1.0) light += glow(g_near + g_dir * s);
    vec3 tint = mix(vec3(0.16, 1.0, 0.50), vec3(0.62, 0.20, 0.85), smoothstep(0.25, 1.0, h));
    sum += tint * light * (1.0 - 0.55 * h) * min(3.5, r / s);
  }
  color = vec4(sum * 0.30 * u_strength, 0.0);
}`;

function texture(gl, wrapT) {
  const tex = gl.createTexture();
  gl.bindTexture(gl.TEXTURE_2D, tex);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.REPEAT);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, wrapT);
  gl.pixelStorei(gl.UNPACK_FLIP_Y_WEBGL, false);
  gl.pixelStorei(gl.UNPACK_PREMULTIPLY_ALPHA_WEBGL, false);
  gl.pixelStorei(gl.UNPACK_ALIGNMENT, 1);
  return tex;
}

/** Granica dnia i nocy, chmury i zorza rysowane na kuli jednym trójkątem na cały ekran każde. */
export function createEarthPasses(gl, skyVertexShader) {
  const terminator = compileProgram(gl, skyVertexShader, TERMINATOR_FS);
  let clouds = null;
  let aurora = null;

  function draw({ program, u }, view, strength, setup) {
    gl.useProgram(program);
    gl.uniformMatrix3fv(u.u_rays, false, view.cam.rays);
    gl.uniform3fv(u.u_cam, view.cam.position);
    gl.uniform3fv(u.u_sun, view.sun);
    gl.uniform1f(u.u_strength, strength);
    setup?.(u);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
  }

  function useTexture(tex, location) {
    gl.activeTexture(gl.TEXTURE0);
    gl.bindTexture(gl.TEXTURE_2D, tex);
    gl.uniform1i(location, 0);
  }

  return {
    setClouds(image) {
      clouds ||= { pass: compileProgram(gl, skyVertexShader, CLOUDS_FS), tex: texture(gl, gl.CLAMP_TO_EDGE) };
      gl.bindTexture(gl.TEXTURE_2D, clouds.tex);
      gl.pixelStorei(gl.UNPACK_FLIP_Y_WEBGL, false);
      gl.texImage2D(gl.TEXTURE_2D, 0, gl.R8, gl.RED, gl.UNSIGNED_BYTE, image);
    },

    setAurora(grid, width, height) {
      aurora ||= { pass: compileProgram(gl, skyVertexShader, AURORA_FS), tex: texture(gl, gl.CLAMP_TO_EDGE) };
      gl.bindTexture(gl.TEXTURE_2D, aurora.tex);
      gl.pixelStorei(gl.UNPACK_ALIGNMENT, 1);
      gl.texImage2D(gl.TEXTURE_2D, 0, gl.R8, width, height, 0, gl.RED, gl.UNSIGNED_BYTE, grid);
    },

    drawTerminator(view, brighten, strength) {
      gl.blendFunc(brighten ? gl.DST_COLOR : gl.ZERO, brighten ? gl.ONE : gl.SRC_COLOR);
      draw(terminator, view, strength, (u) => gl.uniform1f(u.u_brighten, brighten ? 1 : 0));
      gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
    },

    /** @param {[number, number]} light jasność chmur w nocy i w dzień */
    drawClouds(view, light, strength) {
      if (!clouds) return;
      draw(clouds.pass, view, strength, (u) => {
        useTexture(clouds.tex, u.u_clouds);
        gl.uniform2fv(u.u_light, light);
      });
    },

    drawAurora(view, strength) {
      if (aurora) draw(aurora.pass, view, strength, (u) => useTexture(aurora.tex, u.u_aurora));
    }
  };
}
