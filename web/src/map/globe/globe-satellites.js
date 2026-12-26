import { apiJson } from '../../core/api.js';
import { mapTime } from '../map-time.js';
import { createGlobeSatellitesLayer, SATELLITES_MAX_ZOOM } from './globe-satellites-layer.js';

const RING_STEPS = 180;
const RING_REFRESH_MS = 60_000;
const RELOAD_MS = 60 * 60_000;
const RETRY_MS = 60_000;
const ISS_ID = 25544;

/** Satelity na globie: orbity z CelesTrak (jak w Centrum Live), pozycje liczone w przeglądarce. */
export function createGlobeSatellites(map) {
  let math = null;
  let satellites = [];
  let loadedAt = 0;
  let loading = null;
  let active = false;
  let timer = null;
  let selected = null;
  let ringAt = 0;
  let following = false;
  let overlay = null;
  const labels = new Map();

  const layer = createGlobeSatellitesLayer({ onFrame: placeLabels });

  async function load() {
    // Pierwszeństwo przed kafelkami: oddalanie mapy do globu ustawia ich w kolejce dziesiątki.
    const [mod, data] = await Promise.all([import('../../features/live/satellite-math.js'), apiJson('/api/live/satellites', { skipAuthEvent: true, priority: 'high' })]);
    math = mod;
    satellites = mod.parseSatellites(data.satellites);
    loadedAt = Date.now();
    selected = satellites.find((s) => s.id === selected?.id) || satellites.find((s) => s.station) || null;
    ringAt = 0;
  }

  function ensureLoaded() {
    if (loading || Date.now() - loadedAt < RELOAD_MS) return loading;
    loading = load()
      .catch((err) => {
        // Glob działa dalej bez satelitów, a następna próba nie zasypuje serwera zapytaniami.
        loadedAt = Date.now() - RELOAD_MS + RETRY_MS;
        console.warn('Glob: brak danych orbit', err?.message || err);
      })
      .finally(() => { loading = null; });
    return loading;
  }

  function tick() {
    clearTimeout(timer);
    if (!active) return;
    // Z daleka piksel to kilkanaście kilometrów, więc wystarczy jedna klatka na sekundę; w locie za ISS liczy się płynność.
    timer = setTimeout(tick, following || mapTime.rate() > 1 ? 40 : map.getZoom() > 3.5 ? 250 : 1000);
    if (document.hidden || map.getZoom() > SATELLITES_MAX_ZOOM) return;
    ensureLoaded();
    if (!math || !satellites.length) return;
    const now = mapTime.now();
    const items = [];
    for (const sat of satellites) {
      sat.space = math.spacePosition(sat.rec, now);
      if (sat.space) items.push(...sat.space, following && sat.id === ISS_ID ? 3 : sat === selected ? 2 : sat.station ? 1 : 0);
    }
    const data = { items: new Float32Array(items) };
    if (selected && Math.abs(now - ringAt) > RING_REFRESH_MS) {
      ringAt = now.getTime();
      data.ring = new Float32Array(math.orbitRing(selected.rec, now, RING_STEPS).flatMap((p) => [...p, 1]));
    }
    layer.setData(data);
    if (selected) describe(selected, now);
  }

  function labelFor(sat) {
    let el = labels.get(sat.id);
    if (!el) {
      el = document.createElement('div');
      el.className = 'globe-sat-label';
      el.append(document.createElement('strong'), document.createElement('span'));
      el.firstChild.textContent = sat.name;
      overlay.append(el);
      labels.set(sat.id, el);
    }
    return el;
  }

  function describe(sat, now) {
    const p = math.positionAt(sat.rec, now);
    if (!p || !overlay) return;
    const n = (v, step) => (Math.round(v / step) * step).toLocaleString('pl-PL');
    labelFor(sat).lastChild.textContent = `${n(p.altitudeKm, 1)} km · ${n(p.speedKmh, 10)} km/h`;
  }

  function placeLabels(view) {
    if (!overlay) return;
    overlay.hidden = !view;
    if (!view) return;
    for (const [id, el] of labels) {
      const sat = satellites.find((s) => s.id === id);
      const keep = sat && (sat.station || sat === selected);
      if (!keep) {
        el.remove();
        labels.delete(id);
        continue;
      }
      const at = sat.space && view.locate(sat.space);
      el.hidden = !at;
      el.classList.toggle('is-selected', sat === selected);
      // W locie za ISS stacja jest duża, więc podpis staje obok paneli.
      const gap = following && id === ISS_ID ? 66 : 14;
      if (at) el.style.transform = `translate(${Math.round(at.x + gap)}px, ${Math.round(at.y - 10)}px)`;
    }
    for (const sat of satellites) if ((sat.station || sat === selected) && sat.space && !labels.has(sat.id)) labelFor(sat);
  }

  function nearest(point, reach) {
    let best = null;
    let bestDistance = reach;
    for (const sat of satellites) {
      const at = sat.space && layer.locate(sat.space);
      if (!at) continue;
      const d = Math.hypot(at.x - point.x, at.y - point.y);
      if (d < bestDistance) [best, bestDistance] = [sat, d];
    }
    return best;
  }

  function onClick(e) {
    const sat = nearest(e.point, window.matchMedia?.('(pointer: coarse)').matches ? 26 : 14);
    if (!sat || sat === selected) return;
    selected = sat;
    ringAt = 0;
    tick();
  }

  let hovering = false;
  function onMove(e) {
    const over = Boolean(nearest(e.point, 12));
    if (over === hovering) return;
    hovering = over;
    map.getCanvas().style.cursor = over ? 'pointer' : '';
  }

  const iss = () => satellites.find((s) => s.id === ISS_ID);
  mapTime.onChange(() => { if (active) tick(); });

  return {
    layer,

    /** Czeka na orbity; false, gdy nie ma danych ISS. */
    async ready() {
      await ensureLoaded();
      return Boolean(iss());
    },

    stationAt: (date) => (iss() ? math.positionAt(iss().rec, date) : null),

    setFollowing(on) {
      following = on;
      if (on) selected = iss();
      ringAt = 0;
      tick();
    },

    setActive(on) {
      if (on === active) return;
      active = on;
      layer.setActive(on);
      if (on) {
        overlay = document.createElement('div');
        overlay.className = 'globe-sat-overlay';
        map.getCanvasContainer().append(overlay);
        map.on('click', onClick);
        map.on('mousemove', onMove);
        tick();
      } else {
        clearTimeout(timer);
        map.off('click', onClick);
        map.off('mousemove', onMove);
        if (hovering) map.getCanvas().style.cursor = '';
        hovering = false;
        labels.clear();
        overlay?.remove();
        overlay = null;
      }
    }
  };
}
