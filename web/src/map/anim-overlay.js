import { cameraFromMatrix, toUnit } from './globe/globe-math.js';

const PROBE_ID = 'base-anim-probe';
const FRAME_MS = 1000 / 30;
const EARTH_M = 40075016.686;
const RAD = Math.PI / 180;

/** Położenie w układzie, w którym MapLibre rysuje mapę: kula o promieniu 1 albo płaski kwadrat 0..1. */
export function mapPoint(globe, lon, lat) {
  if (globe) return toUnit(lon, lat);
  return [(lon + 180) / 360, (1 - Math.asinh(Math.tan(lat * RAD)) / Math.PI) / 2, 0];
}

/**
 * Widok jednej klatki. `project` zapisuje do `out` piksele CSS; false, gdy punkt jest za kamerą
 * albo po niewidocznej stronie kuli.
 */
export function createView({ matrix, globe, width, height, center, zoom }) {
  const m = matrix;
  const cam = globe ? cameraFromMatrix(m)?.position : null;
  if (globe && !cam) return null;
  return {
    matrix: m,
    globe,
    width,
    height,
    center,
    zoom,
    cam,
    metersPerPixel: (EARTH_M * Math.cos(center.lat * RAD)) / (512 * 2 ** zoom),
    project(x, y, z, out) {
      if (cam && x * cam[0] + y * cam[1] + z * cam[2] < 1) return false;
      const w = m[3] * x + m[7] * y + m[11] * z + m[15];
      if (w <= 0) return false;
      out[0] = (((m[0] * x + m[4] * y + m[8] * z + m[12]) / w + 1) / 2) * width;
      out[1] = ((1 - (m[1] * x + m[5] * y + m[9] * z + m[13]) / w) / 2) * height;
      return true;
    }
  };
}

/**
 * Płótno nad mapą dla ruchomych ozdób (wiatr, trzęsienia ziemi). Gdy mapa stoi, karta nie rysuje jej
 * od nowa: porusza się tylko to płótno, 30 razy na sekundę. Gdy mapa jedzie, rysujemy razem z nią.
 */
export function createAnimOverlay(map) {
  const still = window.matchMedia?.('(prefers-reduced-motion: reduce)');
  const painters = new Set();
  let canvas = null;
  let ctx = null;
  let raf = 0;
  let last = 0;
  let camera = null;
  let dirty = false;

  // Warstwa niczego nie rysuje, tylko podgląda macierz kamery (publiczne API nie daje jej inaczej).
  const probe = {
    id: PROBE_ID,
    type: 'custom',
    renderingMode: '2d',
    render(_gl, args) {
      const data = args.defaultProjectionData;
      camera = { matrix: Float64Array.from(data.mainMatrix), globe: data.projectionTransition > 0 };
      if (map.isMoving() || still?.matches) paint(performance.now());
    }
  };

  function resize() {
    const { clientWidth, clientHeight } = map.getCanvas();
    const ratio = Math.min(2, window.devicePixelRatio || 1);
    canvas.width = Math.round(clientWidth * ratio);
    canvas.height = Math.round(clientHeight * ratio);
    ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
  }

  function mount() {
    canvas = document.createElement('canvas');
    canvas.className = 'map-anim';
    canvas.setAttribute('aria-hidden', 'true');
    map.getCanvas().after(canvas);
    ctx = canvas.getContext('2d');
    resize();
    map.on('resize', resize);
    if (!map.getLayer(PROBE_ID)) map.addLayer(probe);
    raf = requestAnimationFrame(loop);
  }

  function unmount() {
    cancelAnimationFrame(raf);
    map.off('resize', resize);
    if (map.getLayer(PROBE_ID)) map.removeLayer(PROBE_ID);
    canvas.remove();
    canvas = null;
    ctx = null;
    camera = null;
  }

  function paint(now) {
    if (!ctx || !camera) return;
    const { clientWidth: width, clientHeight: height } = map.getCanvas();
    const view = createView({ ...camera, width, height, center: map.getCenter(), zoom: map.getZoom() });
    if (!view) return;
    const dt = still?.matches ? 0 : Math.min(0.1, (now - last) / 1000);
    last = now;
    if (dirty) ctx.clearRect(0, 0, width, height);
    dirty = false;
    ctx.globalAlpha = 1;
    for (const painter of painters) if (painter.paint(ctx, view, dt, now)) dirty = true;
  }

  function loop(now) {
    raf = requestAnimationFrame(loop);
    if (map.isMoving() || still?.matches || now - last < FRAME_MS - 2) return;
    paint(now);
  }

  return {
    /** @param {{paint: (ctx, view, dt: number, now: number) => boolean}} painter `paint` zwraca, czy coś narysował */
    toggle(painter, on) {
      if (on === painters.has(painter)) return;
      if (on) painters.add(painter);
      else painters.delete(painter);
      if (painters.size && !canvas) mount();
      else if (!painters.size && canvas) unmount();
      if (canvas) paint(performance.now());
    }
  };
}
