const FRAME_MS = 1000 / 30;

/**
 * Deszcz, śnieg i mgła na osobnym płótnie nad mapą. Mapa pod spodem stoi w miejscu,
 * więc padający śnieg nie zmusza karty do rysowania całego miasta od nowa.
 */
export function createWeatherOverlay(map, { lowPower = false } = {}) {
  const still = window.matchMedia?.('(prefers-reduced-motion: reduce)');
  let root = null;
  let canvas = null;
  let ctx = null;
  let raf = 0;
  let last = 0;
  let state = null;
  let drops = [];

  function mount() {
    root = document.createElement('div');
    root.className = 'city-weather';
    root.setAttribute('aria-hidden', 'true');
    canvas = document.createElement('canvas');
    root.append(canvas);
    // Tuż nad obrazem mapy, a pod znacznikami i dymkami.
    map.getCanvas().after(root);
    ctx = canvas.getContext('2d');
    resize();
    map.on('resize', resize);
  }

  function resize() {
    if (!canvas) return;
    const { clientWidth, clientHeight } = map.getCanvas();
    canvas.width = clientWidth;
    canvas.height = clientHeight;
    populate();
    if (still?.matches && state) draw(0);
  }

  function populate() {
    if (!state || !canvas) return;
    const strength = Math.max(state.rain, state.snowing);
    const area = Math.min(1.6, (canvas.width * canvas.height) / 1_300_000);
    const count = strength ? Math.round((70 + 330 * strength) * area * (lowPower ? 0.6 : 1)) : 0;
    while (drops.length < count) {
      const depth = Math.random();
      drops.push({ x: Math.random(), y: Math.random(), depth, phase: Math.random() * 6.28, snow: false });
    }
    drops.length = count;
    const flakes = state.snowing ? (state.rain ? 0.5 : 1) : 0;
    drops.forEach((d, i) => { d.snow = i < count * flakes; });
  }

  function draw(dt) {
    const { width, height } = canvas;
    ctx.clearRect(0, 0, width, height);
    // Wiatr niesie opad w swoją stronę także po obróceniu mapy.
    const blow = ((state.windFrom + 180 - map.getBearing()) * Math.PI) / 180;
    const drift = Math.sin(blow) * Math.min(1, state.windKmh / 50);
    const now = performance.now() / 1000;
    ctx.beginPath();
    for (const d of drops) {
      if (d.snow) continue;
      const speed = 900 + 600 * d.depth;
      d.y += (speed * dt) / height;
      d.x += (speed * drift * 0.5 * dt) / width;
      const length = 14 + 20 * d.depth;
      const x = d.x * width;
      const y = d.y * height;
      ctx.moveTo(x, y);
      ctx.lineTo(x - length * drift * 0.5, y - length);
    }
    ctx.strokeStyle = state.night ? 'rgba(175,195,230,0.42)' : 'rgba(58,76,106,0.55)';
    ctx.lineWidth = 1.3;
    ctx.stroke();
    ctx.beginPath();
    for (const d of drops) {
      if (!d.snow) continue;
      const speed = 45 + 75 * d.depth;
      d.y += (speed * dt) / height;
      d.x += ((speed * drift * 1.4 + Math.sin(now + d.phase) * 14) * dt) / width;
      const r = 1 + 1.7 * d.depth;
      const x = d.x * width;
      const y = d.y * height;
      ctx.moveTo(x + r, y);
      ctx.arc(x, y, r, 0, 6.29);
    }
    ctx.fillStyle = 'rgba(255,255,255,0.88)';
    if (!state.night) {
      // Białe płatki na jasnej mapie widać dopiero z cieniem.
      ctx.strokeStyle = 'rgba(90,110,140,0.35)';
      ctx.stroke();
    }
    ctx.fill();
    for (const d of drops) {
      d.x -= Math.floor(d.x);
      if (d.y > 1.03) {
        d.y = -0.03;
        d.x = Math.random();
      }
    }
  }

  function loop(at) {
    raf = requestAnimationFrame(loop);
    if (at - last < FRAME_MS - 2) return;
    const dt = Math.min(0.1, (at - last) / 1000);
    last = at;
    draw(dt);
  }

  function unmount() {
    cancelAnimationFrame(raf);
    raf = 0;
    map.off('resize', resize);
    root?.remove();
    root = null;
    canvas = null;
    ctx = null;
    drops = [];
  }

  return {
    /** @param {null | {rain: number, snowing: number, fog: number, windKmh: number, windFrom: number, night: boolean}} next */
    set(next) {
      const falling = next && (next.rain > 0 || next.snowing > 0);
      state = next;
      if (!next || (!falling && next.fog < 0.02)) {
        if (root) unmount();
        return;
      }
      if (!root) mount();
      const tone = next.night ? '38,42,52' : '214,219,224';
      // Mgła gęstnieje ku horyzontowi; patrząc prosto w dół jest wszędzie taka sama.
      const far = next.fog * (0.55 + 0.4 * Math.min(1, map.getPitch() / 50));
      root.style.background = next.fog < 0.02 ? '' : `linear-gradient(rgba(${tone},${far.toFixed(2)}), rgba(${tone},${(next.fog * 0.5).toFixed(2)}) 75%)`;
      populate();
      if (!falling || still?.matches) {
        cancelAnimationFrame(raf);
        raf = 0;
        draw(0);
      } else if (!raf) {
        last = performance.now();
        raf = requestAnimationFrame(loop);
      }
    }
  };
}
