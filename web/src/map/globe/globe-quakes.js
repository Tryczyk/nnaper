import maplibregl from 'maplibre-gl';
import { apiJson } from '../../core/api.js';
import { events, EVENTS } from '../../core/events.js';
import { mapPoint } from '../anim-overlay.js';
import { refreshing } from '../refreshing.js';
import { globeItemScale } from './globe-math.js';

const HOUR = 3_600_000;
const PULSE_MS = 2600;
const SIDES = { N: 'pn.', S: 'pd.', E: 'wsch.', W: 'zach.' };

/** „2 km SSE of Ridgely” → „2 km na pd.-pd.-wsch. od Ridgely” */
export function placeText(place) {
  const m = /^(\d+) km ([NSEW]{1,3}) of (.+)$/.exec(place || '');
  return m ? `${m[1]} km na ${[...m[2]].map((c) => SIDES[c]).join('-')} od ${m[3]}` : place || 'nieznane miejsce';
}

export function ageText(ms) {
  const minutes = Math.max(0, Math.round(ms / 60_000));
  if (minutes < 60) return `${minutes} min temu`;
  if (minutes < 48 * 60) return `${Math.round(minutes / 60)} godz. temu`;
  return `${Math.round(minutes / 1440)} dni temu`;
}

const magText = (mag) => mag.toLocaleString('pl-PL', { minimumFractionDigits: 1, maximumFractionDigits: 1 });
/** Koło rośnie z siłą: skala jest logarytmiczna, więc stopień więcej to 32 razy więcej energii. */
export const quakeRadius = (mag) => 2.5 + 1.1 * Math.max(0, mag - 2) ** 1.55;
const colorOf = (age) => (age < 3 * HOUR ? '255,72,60' : age < 24 * HOUR ? '255,140,40' : '250,204,60');

function popupContent(q, now) {
  const box = document.createElement('div');
  box.className = 'poi-click-card';
  const line = (cls, text) => {
    const el = document.createElement('div');
    el.className = cls;
    el.textContent = text;
    box.append(el);
  };
  line('poi-click-cat', 'Trzęsienie ziemi (USGS)');
  line('poi-click-title', `Siła ${magText(q.mag)}`);
  line('quake-line', placeText(q.place));
  line('quake-line', `Głębokość ${Math.round(q.depth_km)} km`);
  line('quake-line', `${new Date(q.at).toLocaleString('pl-PL', { day: 'numeric', month: 'long', hour: '2-digit', minute: '2-digit' })} (${ageText(now - q.at)})`);
  if (q.tsunami) line('quake-line', 'Sprawdzano ryzyko tsunami');
  return box;
}

/** Trzęsienia ziemi na globie: pulsujące koła z ostatniej doby i spokojne z całego tygodnia. */
export function createGlobeQuakes(map, { overlay, onChange }) {
  let quakes = [];
  let on = false;
  let timer = null;
  let popup = null;
  let hovering = false;
  const at = [0, 0];

  const need = refreshing(5 * 60_000, async () => {
    const data = await apiJson('/api/live/quakes', { skipAuthEvent: true });
    // Najsłabsze na wierzchu, bo inaczej zniknęłyby pod dużymi kołami.
    quakes = data.quakes.map((q) => ({ ...q, at: Date.parse(q.time), unit: mapPoint(true, q.lon, q.lat), flat: mapPoint(false, q.lon, q.lat), x: NaN, y: NaN, r: 0 }))
      .sort((a, b) => b.mag - a.mag);
    onChange();
  }, 'trzęsienia ziemi');

  const painter = {
    paint(ctx, view, dt, now) {
      const time = Date.now();
      const scale = view.globe ? Math.max(0.75, globeItemScale(view.zoom, view.center.lat)) : 1.1;
      let drawn = false;
      ctx.lineWidth = 1.5;
      quakes.forEach((q, i) => {
        const seen = view.project(...(view.globe ? q.unit : q.flat), at);
        q.x = seen ? at[0] : NaN;
        q.y = at[1];
        q.r = quakeRadius(q.mag) * scale;
        if (!seen || q.x < -60 || q.y < -60 || q.x > view.width + 60 || q.y > view.height + 60) return;
        drawn = true;
        const age = time - q.at;
        const color = colorOf(age);
        const circle = (r) => { ctx.beginPath(); ctx.arc(q.x, q.y, r, 0, 6.2832); };
        if (dt > 0 && age < 24 * HOUR) {
          const t = (now / PULSE_MS + i * 0.37) % 1;
          circle(q.r * (1 + 2.2 * t));
          ctx.strokeStyle = `rgba(${color},${(0.85 * (1 - t) ** 1.5).toFixed(3)})`;
          ctx.stroke();
        }
        circle(q.r);
        ctx.fillStyle = `rgba(${color},${age < 24 * HOUR ? 0.65 : 0.3})`;
        ctx.fill();
        ctx.strokeStyle = `rgba(${color},0.95)`;
        ctx.stroke();
      });
      return drawn;
    }
  };

  function nearest(point, reach) {
    let best = null;
    let bestDistance = Infinity;
    for (const q of quakes) {
      const d = Math.hypot(q.x - point.x, q.y - point.y);
      if (d < Math.max(reach, q.r) && d < bestDistance) [best, bestDistance] = [q, d];
    }
    return best;
  }

  function open(q) {
    events.emit(EVENTS.MAP_POPUP_OPENED, 'quakes');
    popup?.remove();
    popup = new maplibregl.Popup({ closeButton: true, closeOnClick: true, maxWidth: '300px', offset: 10, className: 'nnaper-poi-click-popup' })
      .setLngLat([q.lon, q.lat]).setDOMContent(popupContent(q, Date.now())).addTo(map);
  }

  function onClick(e) {
    if (e._nnaperPopupHandled) return;
    const q = nearest(e.point, window.matchMedia?.('(pointer: coarse)').matches ? 20 : 10);
    if (!q) return;
    e._nnaperPopupHandled = true;
    open(q);
  }

  function onMove(e) {
    const over = Boolean(nearest(e.point, 8));
    if (over === hovering) return;
    hovering = over;
    map.getCanvas().style.cursor = over ? 'pointer' : '';
  }

  events.on(EVENTS.MAP_POPUP_OPENED, (owner) => { if (owner !== 'quakes') popup?.remove(); });

  const strongest = () => quakes.find((q) => Date.now() - q.at < 24 * HOUR) || null;

  return {
    setActive(next) {
      if (next === on) return;
      on = next;
      clearInterval(timer);
      overlay.toggle(painter, on);
      if (on) {
        need();
        timer = setInterval(() => { if (!document.hidden) need(); }, 60_000);
        map.on('click', onClick);
        map.on('mousemove', onMove);
      } else {
        map.off('click', onClick);
        map.off('mousemove', onMove);
        if (hovering) map.getCanvas().style.cursor = '';
        hovering = false;
        popup?.remove();
      }
    },

    /** Najsilniejszy wstrząs doby słowami; pusty, zanim przyjdą dane. */
    summary() {
      const q = strongest();
      return q ? `Najsilniejsze od wczoraj: ${magText(q.mag)}, ${placeText(q.place)}` : '';
    },

    showStrongest() {
      const q = strongest();
      if (!q) return;
      map.flyTo({ center: [q.lon, q.lat], zoom: 3, duration: 2200 });
      open(q);
    }
  };
}
