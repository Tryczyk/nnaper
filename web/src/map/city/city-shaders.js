export const HEAD = `#version 300 es
precision highp float;
precision highp int;
`;

/** Wspólne światło: dzień to słońce i niebo, noc to łuna latarni przy ziemi. */
export const LIGHT = `
uniform float u_night;
uniform vec3 u_sun;
uniform vec3 u_haze;
uniform vec3 u_sunColor;
uniform vec3 u_ambient;
uniform float u_snow;
vec3 shade(vec3 base, vec3 n, float z) {
  // Śnieg leży na tym, co patrzy w górę.
  base = mix(base, vec3(0.90, 0.93, 0.98), u_snow * smoothstep(0.25, 0.75, n.z));
  float sun = max(dot(n, u_sun), 0.0);
  float sky = 0.5 + 0.5 * n.z;
  vec3 day = base * (u_ambient + 0.10 * sky + u_sunColor * sun);
  day *= mix(0.80, 1.0, smoothstep(0.0, 5.0, z + n.z * 6.0));
  float glow = exp(-max(z, 0.0) / 9.0) * (1.0 - 0.75 * max(n.z, 0.0));
  vec3 night = base * (vec3(0.085, 0.09, 0.125) + 0.05 * sky + vec3(0.62, 0.43, 0.24) * glow);
  return mix(day, night, u_night);
}
vec3 haze(vec3 c, float depth) {
  return mix(c, u_haze, 0.7 * smoothstep(1.7, 4.0, depth));
}
`;

export const BUILDING_VS = `${HEAD}
layout(location = 0) in vec4 a_pos;
layout(location = 1) in vec4 a_normal;
layout(location = 2) in vec2 a_uv;
layout(location = 3) in vec4 a_color;
layout(location = 4) in vec2 a_kind;
uniform mat4 u_matrix;
uniform float u_grow;
uniform float u_center;
out vec2 v_uv;
out vec3 v_color;
out vec3 v_normal;
out float v_z;
out float v_depth;
flat out int v_material;
flat out int v_seed;
flat out float v_floors;
void main() {
  float z = a_pos.z / 20.0;
  v_uv = a_uv / 64.0;
  v_color = a_color.rgb;
  v_normal = normalize(a_normal.xyz);
  v_z = z;
  v_material = int(a_kind.x + 0.5);
  v_floors = a_kind.y;
  v_seed = int(a_pos.w + 0.5);
  gl_Position = u_matrix * vec4(a_pos.xy / 4.0, z * u_grow, 1.0);
  v_depth = gl_Position.w / u_center;
}`;

export const BUILDING_FS = `${HEAD}
${LIGHT}
in vec2 v_uv;
in vec3 v_color;
in vec3 v_normal;
in float v_z;
in float v_depth;
flat in int v_material;
flat in int v_seed;
flat in float v_floors;
out vec4 fragColor;

float rand(ivec2 c, int seed) {
  uint h = uint(c.x) * 374761393u ^ uint(c.y) * 668265263u ^ uint(seed) * 1274126177u;
  h = (h ^ (h >> 13)) * 1274126177u;
  return float((h ^ (h >> 16)) & 65535u) / 65535.0;
}
float box(vec2 f, vec2 lo, vec2 hi, vec2 w) {
  vec2 a = smoothstep(lo - w, lo + w, f) * (1.0 - smoothstep(hi - w, hi + w, f));
  return a.x * a.y;
}

void main() {
  vec3 base = v_color;
  vec3 glow = vec3(0.0);
  vec2 fw = fwidth(v_uv);
  float blur = max(fw.x, fw.y);

  if (v_material == 5) {
    // Dachówka: rzędy w poprzek spadku, z daleka gładki kolor.
    float rows = abs(fract(v_uv.y * 2.4) - 0.5) * 2.0;
    float keep = 1.0 - smoothstep(0.12, 0.3, fw.y);
    base *= 1.0 - 0.16 * keep * smoothstep(0.55, 1.0, rows);
    base *= 0.94 + 0.12 * rand(ivec2(floor(v_uv * vec2(0.35, 0.5))), v_seed);
  } else if (v_material == 6) {
    base *= 0.95 + 0.08 * rand(ivec2(floor(v_uv * 0.18)), v_seed);
  } else {
    ivec2 cell = ivec2(floor(v_uv));
    vec2 f = fract(v_uv);
    vec2 w = max(fw * 0.7, vec2(0.001));
    float detail = 1.0 - smoothstep(0.35, 0.9, blur);
    vec2 lo = vec2(0.30, 0.26);
    vec2 hi = vec2(0.70, 0.80);
    float coverage = 0.21;
    float lit = 0.36;
    if (v_material == 1) { lo = vec2(0.16, 0.30); hi = vec2(0.84, 0.80); coverage = 0.34; lit = 0.42; }
    if (v_material == 2) { lo = vec2(0.05, 0.22); hi = vec2(0.95, 0.92); coverage = 0.62; lit = 0.20; }
    if (v_material == 3) { lo = vec2(0.36, 0.16); hi = vec2(0.64, 0.86); coverage = 0.18; lit = 0.05; }
    if (v_material == 4) { lo = vec2(0.10, 0.56); hi = vec2(0.90, 0.78); coverage = 0.14; lit = 0.14; }
    float inside = step(v_uv.y, v_floors) * step(0.0, v_uv.y);
    float frame = box(f, lo - vec2(0.05, 0.035), hi + vec2(0.05, 0.035), w) * inside;
    float glass = box(f, lo, hi, w) * inside;
    float r = rand(cell, v_seed);

    if (v_material == 1) {
      // Bloki: co kilka osi pas balkonów w innym odcieniu.
      float strip = step(0.72, rand(ivec2(cell.x, 0), v_seed & 255));
      base *= 1.0 - 0.14 * strip * box(f, vec2(0.0, 0.0), vec2(1.0, 0.30), w) * detail;
    }
    // Gzyms pod dachem i cokół porządkują elewację.
    base *= 1.0 - 0.10 * smoothstep(v_floors - 0.16, v_floors - 0.08, v_uv.y) * step(v_uv.y, v_floors);

    vec3 pane = mix(vec3(0.24, 0.27, 0.31), vec3(0.46, 0.53, 0.60), 0.35 * r + 0.25 * (1.0 - f.y));
    vec3 crisp = mix(mix(base, base * 1.08, frame), pane, glass);
    vec3 soft = mix(base, vec3(0.33, 0.36, 0.40), coverage * inside);
    float on = step(r, lit) * glass;
    vec3 lamp = mix(vec3(1.0, 0.70, 0.36), vec3(1.0, 0.88, 0.66), rand(cell.yx + 7, v_seed)) * (0.55 + 0.45 * rand(cell + 19, v_seed));
    glow = u_night * mix(vec3(0.85, 0.62, 0.36) * coverage * lit * inside * 0.9, lamp * on, detail);
    base = mix(soft, crisp, detail);
  }
  vec3 color = shade(base, normalize(v_normal), v_z) + glow;
  fragColor = vec4(haze(color, v_depth), 1.0);
}`;

/** Rzut budynku na ziemię wzdłuż promieni słońca. */
export const SHADOW_VS = `${HEAD}
layout(location = 0) in vec4 a_pos;
uniform mat4 u_matrix;
uniform vec2 u_offset;
uniform float u_grow;
void main() {
  gl_Position = u_matrix * vec4(a_pos.xy / 4.0 + u_offset * (a_pos.z / 20.0 * u_grow), 0.0, 1.0);
}`;

export const SHADOW_FS = `${HEAD}
out vec4 fragColor;
void main() { fragColor = vec4(1.0); }`;

export const COMPOSITE_VS = `${HEAD}
out vec2 v_uv;
void main() {
  vec2 p = vec2(gl_VertexID == 1 ? 3.0 : -1.0, gl_VertexID == 2 ? 3.0 : -1.0);
  v_uv = p * 0.5 + 0.5;
  gl_Position = vec4(p, 0.0, 1.0);
}`;

export const COMPOSITE_FS = `${HEAD}
uniform sampler2D u_shadow;
uniform vec2 u_texel;
uniform float u_strength;
uniform vec4 u_ground;
in vec2 v_uv;
out vec4 fragColor;
void main() {
  float s = texture(u_shadow, v_uv + u_texel * vec2(0.6, 0.6)).r + texture(u_shadow, v_uv + u_texel * vec2(-0.6, 0.6)).r
          + texture(u_shadow, v_uv + u_texel * vec2(0.6, -0.6)).r + texture(u_shadow, v_uv + u_texel * vec2(-0.6, -0.6)).r;
  float a = s * 0.25 * u_strength;
  // Najpierw barwa zmierzchu lub śniegu na całej mapie, na niej cienie budynków.
  fragColor = vec4(mix(u_ground.rgb * u_ground.a, vec3(0.10, 0.11, 0.17), a), mix(u_ground.a, 1.0, a));
}`;

/** Plamy na ziemi: cienie drzew (dzień) i krąg światła latarni (noc). */
export const BLOB_VS = `${HEAD}
layout(location = 0) in vec2 a_corner;
layout(location = 1) in vec4 a_item;
uniform mat4 u_matrix;
uniform vec2 u_offset;
uniform float u_radius;
uniform float u_scale;
out vec2 v_p;
void main() {
  float size = u_radius > 0.0 ? u_radius : a_item.z * 0.36;
  vec2 at = a_item.xy + u_offset * (u_radius > 0.0 ? 0.0 : a_item.z * 0.55);
  v_p = a_corner;
  gl_Position = u_matrix * vec4(at + a_corner * size * u_scale, 0.0, 1.0);
}`;

export const BLOB_FS = `${HEAD}
uniform vec3 u_color;
in vec2 v_p;
out vec4 fragColor;
void main() {
  float d = 1.0 - min(1.0, length(v_p));
  fragColor = vec4(u_color * (d * d * (3.0 - 2.0 * d)), 0.0);
}`;

export const TREE_VS = `${HEAD}
layout(location = 0) in vec2 a_corner;
layout(location = 1) in vec4 a_item;
uniform mat4 u_matrix;
uniform vec3 u_right;
uniform vec3 u_up;
uniform float u_scale;
uniform float u_grow;
uniform float u_center;
uniform float u_top;
out vec2 v_uv;
out float v_z;
out float v_depth;
out float v_tone;
void main() {
  float h = a_item.z * u_grow;
  vec3 at;
  if (u_top > 0.5) {
    at = vec3(a_item.xy + a_corner * h * 0.36 * u_scale, h * 0.6);
  } else {
    vec3 along = u_right * (a_corner.x * 0.5) + u_up * (a_corner.y * 0.5 + 0.5);
    at = vec3(a_item.xy + along.xy * h * u_scale, along.z * h);
  }
  v_uv = vec2((a_corner.x * 0.48 + 0.5 + a_item.w + 2.0 * step(0.5, u_top)) * 0.25, 0.5 - a_corner.y * 0.48);
  v_z = (a_corner.y * 0.5 + 0.5) * a_item.z;
  v_tone = 0.86 + 0.28 * fract(a_item.x * 0.37 + a_item.y * 0.73);
  gl_Position = u_matrix * vec4(at, 1.0);
  v_depth = gl_Position.w / u_center;
}`;

export const TREE_FS = `${HEAD}
${LIGHT}
uniform sampler2D u_atlas;
in vec2 v_uv;
in float v_z;
in float v_depth;
in float v_tone;
out vec4 fragColor;
void main() {
  vec4 t = texture(u_atlas, v_uv);
  if (t.a < 0.28) discard;
  vec3 c = shade(t.rgb / t.a * v_tone, vec3(0.0, 0.45, 0.8), v_z);
  fragColor = vec4(haze(c, v_depth), 1.0);
}`;

export const CAR_VS = `${HEAD}
layout(location = 0) in vec4 a_pos;
layout(location = 1) in vec3 a_normal;
layout(location = 2) in vec3 a_item;
layout(location = 3) in vec3 a_color;
uniform mat4 u_matrix;
uniform float u_scale;
uniform float u_center;
out vec3 v_color;
out vec3 v_normal;
out float v_z;
out float v_depth;
void main() {
  float c = cos(a_item.z);
  float s = sin(a_item.z);
  mat2 r = mat2(c, s, -s, c);
  v_normal = vec3(r * a_normal.xy, a_normal.z);
  v_color = mix(a_color / 255.0, vec3(0.16, 0.18, 0.21), a_pos.w);
  v_z = a_pos.z;
  gl_Position = u_matrix * vec4(a_item.xy + r * a_pos.xy * u_scale, a_pos.z, 1.0);
  v_depth = gl_Position.w / u_center;
}`;

export const CAR_FS = `${HEAD}
${LIGHT}
in vec3 v_color;
in vec3 v_normal;
in float v_z;
in float v_depth;
out vec4 fragColor;
void main() { fragColor = vec4(haze(shade(v_color, v_normal, v_z + 1.5), v_depth), 1.0); }`;

/** Świecąca głowica latarni. */
export const LAMP_VS = `${HEAD}
layout(location = 0) in vec2 a_corner;
layout(location = 1) in vec4 a_item;
uniform mat4 u_matrix;
uniform vec2 u_viewport;
uniform float u_size;
out vec2 v_p;
void main() {
  v_p = a_corner;
  gl_Position = u_matrix * vec4(a_item.xy, 7.0, 1.0);
  gl_Position.xy += a_corner * u_size / u_viewport * gl_Position.w;
}`;

export const LAMP_FS = `${HEAD}
in vec2 v_p;
out vec4 fragColor;
void main() {
  float d = 1.0 - min(1.0, length(v_p));
  fragColor = vec4(vec3(1.0, 0.86, 0.62) * d * d * 1.5, 0.0);
}`;
