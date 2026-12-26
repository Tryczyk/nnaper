const RAD = Math.PI / 180;
const FROM = ['z północy', 'z północnego wschodu', 'ze wschodu', 'z południowego wschodu', 'z południa', 'z południowego zachodu', 'z zachodu', 'z północnego zachodu'];

const bytes = (text) => new Int8Array(Uint8Array.from(atob(text), (c) => c.charCodeAt(0)).buffer);

/** Siatka wiatru z serwera; `at` wygładza ją między punktami i zapisuje do `out` [na wschód, na północ] w m/s. */
export function createWindField({ cols, rows, step, u, v, valid_at: validAt }) {
  const us = bytes(u);
  const vs = bytes(v);
  if (us.length !== cols * rows || vs.length !== us.length) throw new Error('niepełna siatka wiatru');
  return {
    validAt: new Date(validAt),
    at(lon, lat, out) {
      const x = ((((lon % 360) + 360) % 360) / 360) * cols;
      const y = Math.min(rows - 1, Math.max(0, ((90 - lat) / 180) * (rows - 1)));
      const x0 = Math.floor(x) % cols;
      const y0 = Math.min(rows - 2, Math.floor(y));
      const x1 = (x0 + 1) % cols;
      const fx = x - Math.floor(x);
      const fy = y - y0;
      const a = y0 * cols;
      const b = a + cols;
      const blend = (g) => ((g[a + x0] * (1 - fx) + g[a + x1] * fx) * (1 - fy) + (g[b + x0] * (1 - fx) + g[b + x1] * fx) * fy) * step;
      out[0] = blend(us);
      out[1] = blend(vs);
      return out;
    }
  };
}

/** „23 km/h z zachodu” */
export function windText([u, v]) {
  const kmh = Math.round(Math.hypot(u, v) * 3.6);
  if (kmh < 2) return 'cisza';
  const from = (Math.atan2(-u, -v) / RAD + 360) % 360;
  return `${kmh} km/h ${FROM[Math.round(from / 45) % 8]}`;
}
