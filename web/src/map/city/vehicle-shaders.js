import { HEAD, LIGHT } from './city-shaders.js';

const PLACE = `
layout(location = 2) in vec4 a_at;
layout(location = 3) in vec4 a_look;
uniform mat4 u_matrix;
vec2 turn(vec2 p) {
  float c = cos(a_at.z);
  float s = sin(a_at.z);
  return vec2(c * p.x - s * p.y, s * p.x + c * p.y);
}
`;

/** `a_at`: położenie, kąt, skala; `a_look`: kolor malowania i 1 dla tylnego członu. */
export const VEHICLE_VS = `${HEAD}
layout(location = 0) in vec4 a_pos;
layout(location = 1) in vec3 a_normal;
${PLACE}
uniform float u_center;
out vec3 v_normal;
out vec3 v_paint;
out float v_z;
out float v_depth;
flat out int v_material;
void main() {
  v_normal = vec3(turn(a_normal.xy), a_normal.z);
  v_paint = a_look.rgb;
  v_z = a_pos.z;
  int material = int(a_pos.w + 0.5);
  // Tylny człon tramwaju to odwrócona kabina: zamiast reflektorów ma światła pozycyjne.
  v_material = material == 3 && a_look.w > 0.5 ? 4 : material;
  gl_Position = u_matrix * vec4(a_at.xy + turn(a_pos.xy * a_at.w), a_pos.z * a_at.w, 1.0);
  v_depth = gl_Position.w / u_center;
}`;

export const VEHICLE_FS = `${HEAD}
${LIGHT}
in vec3 v_normal;
in vec3 v_paint;
in float v_z;
in float v_depth;
flat in int v_material;
out vec4 fragColor;
void main() {
  vec3 base = v_paint;
  vec3 glow = vec3(0.0);
  if (v_material == 1) {
    base = vec3(0.17, 0.21, 0.26);
    glow = vec3(0.86, 0.72, 0.48) * 0.8 * u_night;
  } else if (v_material == 2) {
    base = vec3(0.09, 0.09, 0.10);
  } else if (v_material == 3) {
    base = vec3(0.92, 0.93, 0.90);
    glow = vec3(1.0, 0.96, 0.84) * u_night;
  } else if (v_material == 4) {
    base = vec3(0.62, 0.05, 0.05);
    glow = vec3(0.95, 0.08, 0.05) * u_night;
  } else if (v_material == 5) {
    base = vec3(0.84, 0.85, 0.86);
  } else if (v_material == 6) {
    base = vec3(0.10, 0.08, 0.05);
    glow = vec3(1.0, 0.62, 0.12) * 0.75;
  }
  fragColor = vec4(haze(shade(base, normalize(v_normal), v_z + 1.5) + glow, v_depth), 1.0);
}`;

/** Plama na jezdni pod pojazdem: cień albo światło reflektorów. `u_box`: środek i połowy boków w metrach. */
export const PATCH_VS = `${HEAD}
layout(location = 0) in vec2 a_corner;
${PLACE}
uniform vec4 u_box;
uniform vec2 u_offset;
uniform float u_frontOnly;
out vec2 v_p;
out float v_on;
void main() {
  v_p = a_corner;
  v_on = 1.0 - u_frontOnly * a_look.w;
  gl_Position = u_matrix * vec4(a_at.xy + u_offset + turn((u_box.xy + a_corner * u_box.zw) * a_at.w), 0.12, 1.0);
}`;

export const PATCH_FS = `${HEAD}
uniform vec4 u_color;
uniform float u_beam;
in vec2 v_p;
in float v_on;
out vec4 fragColor;
void main() {
  vec2 d = abs(v_p);
  float edge = (1.0 - smoothstep(0.72, 1.0, d.x)) * (1.0 - smoothstep(0.6, 1.0, d.y));
  float beam = max(0.0, 1.0 - length(vec2(v_p.x * 0.5 + 0.5, v_p.y)));
  float a = mix(edge, beam * beam, u_beam) * v_on;
  fragColor = u_color * a;
}`;
