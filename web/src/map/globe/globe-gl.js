export function compileProgram(gl, vs, fs) {
  const program = gl.createProgram();
  for (const [type, src] of [[gl.VERTEX_SHADER, vs], [gl.FRAGMENT_SHADER, fs]]) {
    const s = gl.createShader(type);
    gl.shaderSource(s, `#version 300 es\nprecision highp float;\n${src}`);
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

/** Bufor z wierzchołkami vec4 i gotowym VAO. */
export function createPoints(gl, data, usage = gl.STATIC_DRAW) {
  const buffer = gl.createBuffer();
  const vao = gl.createVertexArray();
  gl.bindVertexArray(vao);
  gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
  gl.bufferData(gl.ARRAY_BUFFER, data, usage);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 16, 0);
  gl.bindVertexArray(null);
  return { buffer, vao, count: data.length / 4 };
}

/** Rysowanie na gotowej mapie: bez głębi i szablonu, z mieszaniem kolorów. */
export function beginOverlay(gl) {
  gl.disable(gl.DEPTH_TEST);
  gl.disable(gl.STENCIL_TEST);
  gl.disable(gl.CULL_FACE);
  gl.enable(gl.BLEND);
  gl.blendEquation(gl.FUNC_ADD);
  gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
}

/** Wspólna widoczność: 0, gdy Ziemia zasłania punkt. */
export const HORIZON = `
uniform vec3 u_cam;
float visibleFrom(vec3 p) {
  vec3 d = p - u_cam;
  float t = -dot(u_cam, d) / dot(d, d);
  if (t <= 0.0 || t >= 1.0) return 1.0;
  return smoothstep(0.997, 1.003, length(u_cam + d * t));
}
`;
